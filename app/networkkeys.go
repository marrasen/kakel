package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/agentsock"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// SSH keys across the user's network (#356), layers 2 and 3 of
// review/network-plan.md.
//
// Layer 2, your public keys on your servers: an admin kakel keeps one
// marked block in ~/.ssh/authorized_keys on each shared machine (and in
// administrators_authorized_keys on Windows), holding the device keys of
// the admin kakels, the public keys listed in Settings › Network, and
// the device key of each server kakel ticked for that machine. It is
// written whenever the roster, the list or the shared machines change,
// so a kakel added signs in with no key copied by hand, and a kakel
// removed loses its line at once. Lines outside the block are never
// touched. A kakel signs in to a shared machine with its device key
// first.
//
// Layer 3, your agent follows you: a kakel's card has Forward agent,
// set on each kakel by hand and never taken from a record. With it on,
// a window on that kakel carries this kakel's SSH agent there. The far
// kakel gives the shells it holds a stable SSH_AUTH_SOCK (agentsock): a
// shell opened from one of the user's kakels reaches that kakel's agent
// while it forwards one, and otherwise the agent of the kakel that
// forwarded last. Both ends filter it to sign only SSH sign-ins.

// Intents for the keys.
type (
	// NetworkForwardAgent turns Forward agent on or off for the kakel
	// Device: a window on it carries this kakel's SSH agent there.
	NetworkForwardAgent struct {
		Device string
		On     bool
	}
	// NetworkAddKey lists the SSH public key Line, as authorized_keys
	// writes one, to put on the shared machines.
	NetworkAddKey struct{ Line string }
	// NetworkRemoveKey takes the listed key with Fingerprint off the
	// list, and off the shared machines.
	NetworkRemoveKey struct{ Fingerprint string }
	// NetworkTickServer lets the server kakel Device in to the shared
	// machine Machine with its device key, or no longer.
	NetworkTickServer struct {
		Machine machines.ID
		Device  string
		On      bool
	}
	// NetworkWriteKeys writes the keys to the shared machines again now.
	NetworkWriteKeys struct{}
	// NetworkKeysSignIn connects to the shared machine Machine, asking what
	// that needs, so that the keys can be written there.
	NetworkKeysSignIn struct{ Machine machines.ID }
)

// NetKeys is Settings › Network's keys: the public keys listed, and
// what each shared machine was last written.
type NetKeys struct {
	Listed   []NetListedKey
	Machines []NetKeysMachine
	// Servers are the server kakels, which may be ticked per machine.
	Servers []NetDevice
	// Lend are this kakel's SSH keys, with how each is lent, and Carry
	// the other kakels with the keys carried to each (#357).
	Lend  []NetLendKey
	Carry []NetCarryKakel
}

// NetListedKey is one public key listed for the shared machines.
type NetListedKey struct {
	Line, Fingerprint, Comment, Type string
}

// NetKeysMachine is what one shared machine holds of the keys.
type NetKeysMachine struct {
	ID   machines.ID
	Name string
	// State is "written", "writing", "waiting", "failed", or "asks" where
	// the user must sign in once; Says says it in words, and When is when it was last written.
	State, Says string
	When        time.Time
	// Servers are the server kakels ticked for it, by device ID.
	Servers []string
}

// authKeysBody is the authkeys record: the public keys listed in
// Settings › Network, and the server kakels ticked per shared machine.
type authKeysBody struct {
	Keys []string `json:"keys,omitempty"`
	// Servers are the server kakels ticked for each shared machine, by
	// its record ID, by device ID.
	Servers map[string][]string `json:"servers,omitempty"`
	// Carried are the private keys carried into each kakel's vault, by
	// device ID (#357): fingerprints and names only, never the keys.
	Carried map[string][]carriedRec `json:"carried,omitempty"`
	// Unknown holds what a newer kakel wrote that this one does not
	// know, written back as it came.
	Unknown jsontext.Value `json:",embed"`
}

// authKeysRec is the record ID of the network's one authkeys record:
// the same on every kakel.
func authKeysRec(networkID string) string {
	sum := sha256.Sum256([]byte("kakel authorized keys\x00" + networkID))
	return hex.EncodeToString(sum[:16])
}

// netKeysHere is the program's hold on the keys.
type netKeysHere struct {
	// auth is the authkeys record as last read, rec its ID ("" for
	// none read yet).
	auth authKeysBody
	// sock serves the agent socket, while this kakel serves its
	// network, srv, and from the socket for the shells opened from
	// each kakel, by device ID.
	sock *agentsock.Server
	srv  *serve.Server
	from map[string]*agentsock.Server
	// opening is the key of the kakel a shell is being opened for now,
	// nil for none: set on the program's goroutine while it opens.
	opening ssh.PublicKey
	// machines are what each shared machine was last written, by ID,
	// and clearing those being removed, whose block is being taken off
	// them first, and which nothing writes to meanwhile.
	machines map[machines.ID]*authWrite
	clearing map[machines.ID]bool
	// due is the timer that writes the keys soon, retry the one that
	// writes those that failed again.
	due, retry *time.Timer
}

// authWrite is one shared machine's block, as last written or tried.
type authWrite struct {
	// sum is of the lines last written, "" for none, and tried of the
	// lines last tried.
	sum, tried string
	when       time.Time
	// busy says a write is on its way, again that another is wanted
	// after it, and after what is to run once it is in: a clear of the
	// block, which must not be written back by a write still on its way.
	busy, again bool
	after       []func()
	err         string
	note        string
	// asks says that err is a sign-in that needs the user.
	asks bool
	// failed counts the writes that failed since one last worked.
	failed int
}

// wait is how long after a write that failed the next is tried: longer each
// time, as a machine that is off, or away with the network it is on, isn't
// back in five minutes. One that needs the user is not tried by itself: it is
// written as the user connects to it.
func (w *authWrite) wait() time.Duration {
	switch {
	case w.asks:
		return math.MaxInt64
	case w.failed <= 1:
		return authRetry
	case w.failed == 2:
		return 3 * authRetry
	case w.failed == 3:
		return 12 * authRetry
	}
	return 72 * authRetry
}

// authDelay is how long after a change the keys are written, so a burst
// of changes writes once; authRetry how long until a machine that
// couldn't be written is tried again.
var (
	authDelay = 2 * time.Second
	authRetry = 5 * time.Minute
)

// handleNetworkKeys carries out an intent about the keys, and reports
// whether in was one.
func (a *app) handleNetworkKeys(in any) bool {
	switch in := in.(type) {
	case NetworkForwardAgent:
		a.netForwardAgent(in.Device, in.On)
	case NetworkAddKey:
		a.netAddKey(in.Line)
	case NetworkRemoveKey:
		a.netRemoveKey(in.Fingerprint)
	case NetworkTickServer:
		a.netTickServer(in.Machine, in.Device, in.On)
	case NetworkWriteKeys:
		for _, w := range a.net.keys.machines {
			w.sum, w.tried, w.failed = "", "", 0
		}
		a.netAuthWrite()
	case NetworkKeysSignIn:
		a.netKeysSignIn(in.Machine)
	default:
		return false
	}
	return true
}

// netKeysSignIn connects to the shared machine id as the user would, with
// its questions. The keys are written as it connects (netAuthConnected), and
// the connection is closed again when nothing else uses it.
func (a *app) netKeysSignIn(id machines.ID) {
	if _, ok := a.netsh.machines[string(id)]; !ok {
		return
	}
	had := a.machines.Get(id).Conn
	if had != nil {
		a.netAuthConnected(id)
		return
	}
	if err := a.connectThen(ConnectTo{Server: id, Only: true}, func(err error) {
		w := a.net.keys.machines[id]
		c := a.machines.Get(id).Conn
		if err != nil || c == nil || w == nil {
			return
		}
		var closes func()
		closes = func() {
			if w.busy {
				w.after = append(w.after, closes)
				return
			}
			if a.machines.Get(id).Conn == c && !a.panesOn(id) {
				_ = a.disconnect(id)
			}
		}
		closes()
	}); err != nil {
		a.failed("Couldn't sign in to "+a.machines.Name(id), err.Error())
	}
}

// netAuthConnected writes the keys to the machine id, just connected to, when
// they couldn't be written before: the user has answered what that needed.
func (a *app) netAuthConnected(id machines.ID) {
	w := a.net.keys.machines[id]
	sm, ok := a.netsh.machines[string(id)]
	if ok && w != nil && w.busy {
		// It may be failing on a connection of its own just now.
		w.after = append(w.after, func() {
			if a.machines.Get(id).Conn != nil {
				a.netAuthConnected(id)
			}
		})
		return
	}
	if !ok || w == nil || w.err == "" || a.net.keys.clearing[id] || !a.netAdmin() || a.net.roster == nil {
		return
	}
	lines := a.netAuthLines(sm)
	w.tried = sumLines(lines)
	a.netAuthWriteOne(sm, lines, w)
	a.showNetwork()
}

// ---- Layer 3: the agent ----

// netForwards reports whether Forward agent is on for the kakel device.
func (a *app) netForwards(device string) bool {
	return a.netsh.here.Kakels[device].ForwardAgent
}

// netForwardAgent turns Forward agent on or off for the kakel device,
// kept in here.json, and carries the agent to a window open on it now,
// or stops.
func (a *app) netForwardAgent(device string, on bool) {
	if a.net.cur.Load() == nil {
		a.failed("Couldn't change Forward agent", errNotInNetwork.Error())
		return
	}
	if a.netsh.here.Kakels == nil {
		a.netsh.here.Kakels = map[string]hereKakel{}
	}
	k := a.netsh.here.Kakels[device]
	k.ForwardAgent = on
	if k == (hereKakel{}) {
		delete(a.netsh.here.Kakels, device)
	} else {
		a.netsh.here.Kakels[device] = k
	}
	name := a.netDeviceName(device)
	if err := a.saveHere(); err != nil {
		a.failed("Couldn't keep Forward agent for "+name, err.Error())
		log.Printf("network: keep Forward agent for %s: %v", name, err)
	}
	if on {
		log.Printf("network: Forward agent is on for %s: windows on it carry this kakel's SSH agent", name)
	} else {
		log.Printf("network: Forward agent is off for %s", name)
	}
	mw := a.machines.Get(machines.NetID(device)).Window
	if mw == nil || mw.Serve == nil {
		return
	}
	win := mw.Serve
	go func() {
		var err error
		if on {
			err = win.ForwardAgent(remote.DialAgent, agentRefused(name))
		} else {
			err = win.StopAgent()
		}
		if err != nil {
			log.Printf("network: Forward agent for %s: %v", name, err)
			a.toLoop(func() { a.failed("Couldn't change Forward agent for "+name, err.Error()) })
		}
	}()
}

// agentRefused logs what this kakel's agent refused the kakel called
// name, which asked for it over a forwarded channel.
func agentRefused(name string) func(string) {
	return func(what string) {
		log.Printf("network: this kakel's SSH agent refused %s, asked by %s: a forwarded agent signs only SSH sign-ins", what, name)
	}
}

// toLoop runs f on the program's goroutine, unless the program ends.
func (a *app) toLoop(f func()) {
	select {
	case a.events <- f:
	case <-a.ctx.Done():
	}
}

// netCarryAgent carries this kakel's agent to the window just reached on
// the kakel called name, as Forward agent says. It runs on the
// goroutine that reached it.
func (a *app) netCarryAgent(win *serve.Window, name string, say func(string)) {
	if err := win.ForwardAgent(remote.DialAgent, agentRefused(name)); err != nil {
		say("the SSH agent could not be carried: " + err.Error())
		log.Printf("network: carry the SSH agent to %s: %v", name, err)
		a.toLoop(func() { a.failed("Couldn't carry the SSH agent to "+name, err.Error()) })
		return
	}
	say("the SSH agent is carried there")
}

// agentSockPath is where this kakel's agent socket is, "" where it has
// no private folder.
func (a *app) agentSockPath() string {
	root, err := a.networkRoot()
	if err != nil {
		return ""
	}
	return agentsock.Path(root)
}

// netAgentEnv is what a shell started here is given for the agent: the
// agent socket, for a shell the holder keeps on a kakel in a network or
// joining one, or for any shell on a kakel in a network with no agent of
// its own while the socket listens (Everything on). A held shell outlives the connection that brought an agent,
// and may have started before the network was joined, so its socket is
// a stable path, answering once a kakel forwards. Otherwise nothing,
// and the shell keeps this computer's own agent.
//
// A shell opened for another of the user's kakels gets the socket kept
// for that kakel, which reaches its agent first while it forwards one,
// and the agent of the kakel that forwarded last otherwise: the plan's
// rule for whose agent answers.
func (a *app) netAgentEnv(held bool) []string {
	in := a.net.cur.Load() != nil
	switch {
	case held && (in || a.net.m != nil):
	case in && !agentsock.HasOwn() && a.net.keys.sock != nil:
		// Only while it listens: a socket nothing answers on makes ssh
		// say "Error connecting to agent" before it goes on.
	default:
		return nil
	}
	if p := a.netAgentFromPath(a.net.keys.opening); p != "" {
		return []string{"SSH_AUTH_SOCK=" + p}
	}
	if p := a.agentSockPath(); p != "" {
		return []string{"SSH_AUTH_SOCK=" + p}
	}
	return nil
}

// openingFor says the shells opened from now until the func it returns
// is called are for the kakel signed in with key, nil for none. Called
// on the program's goroutine, around an open.
func (a *app) openingFor(key ssh.PublicKey) func() {
	was := a.net.keys.opening
	a.net.keys.opening = key
	return func() { a.net.keys.opening = was }
}

// noteOpenedFor notes the pane id was opened for another window, from
// the kakel signed in with from, nil for none known.
func (a *app) noteOpenedFor(id string, from ssh.PublicKey) {
	a.openedFor[id] = true
	a.keepOpenerName(from)
	if from == nil {
		return
	}
	if a.openedFrom == nil {
		a.openedFrom = map[string]ssh.PublicKey{}
	}
	a.openedFrom[id] = from
}

// netDeviceOfKey is the kakel of the network signed in with key, "" for
// none.
func (a *app) netDeviceOfKey(key ssh.PublicKey) (network.Device, bool) {
	r := a.net.roster
	if r == nil || key == nil {
		return network.Device{}, false
	}
	want := string(key.Marshal())
	for _, d := range r.Devices {
		if pk, err := ssh.NewPublicKey(d.DeviceKey); err == nil && string(pk.Marshal()) == want {
			return d, true
		}
	}
	return network.Device{}, false
}

// netAgentFromPath is the socket for shells opened from the kakel
// signed in with key, opened now if it isn't yet, "" when key is no
// kakel of the network or the socket can't be opened.
func (a *app) netAgentFromPath(key ssh.PublicKey) string {
	d, ok := a.netDeviceOfKey(key)
	if !ok || d.ID == a.net.info.Device {
		return ""
	}
	if s := a.net.keys.from[d.ID]; s != nil {
		return s.Addr()
	}
	return a.netAgentServeFrom(d)
}

// netAgentServeFrom opens the socket for shells opened from the kakel d,
// and returns where it is, "" when it can't be.
func (a *app) netAgentServeFrom(d network.Device) string {
	srv := a.net.keys.srv
	root, err := a.networkRoot()
	if srv == nil || err != nil {
		return ""
	}
	key, err := ssh.NewPublicKey(d.DeviceKey)
	if err != nil {
		return ""
	}
	path := agentsock.PathFrom(root, d.ID)
	ln, err := agentsock.Listen(path)
	if err != nil {
		log.Printf("network: the SSH agent socket for shells opened from %s: %v", a.netKakelName(d), err)
		return ""
	}
	name := a.netKakelName(d)
	open := a.netAgentOpener(srv, key, "a shell opened from "+name)
	if a.net.keys.from == nil {
		a.net.keys.from = map[string]*agentsock.Server{}
	}
	a.net.keys.from[d.ID] = agentsock.ServeFor(ln, open, func(what string) {
		log.Printf("network: the forwarded SSH agent refused %s, asked by a program in a shell opened from %s", what, name)
	})
	return path
}

// netAgentServe opens the agent socket for srv, the server the network's
// kakels come in by, unless it is open already.
func (a *app) netAgentServe(srv *serve.Server) {
	if a.net.keys.sock != nil {
		return
	}
	path := a.agentSockPath()
	if path == "" {
		return
	}
	ln, err := agentsock.Listen(path)
	if err != nil {
		log.Printf("network: the SSH agent socket for your computers' agents: %v", err)
		return
	}
	open := a.netAgentOpener(srv, nil, "this kakel")
	a.net.keys.sock, a.net.keys.srv = agentsock.ServeFor(ln, open, func(what string) {
		log.Printf("network: the forwarded SSH agent refused %s, asked by a program on this kakel", what)
	}), srv
	log.Printf("network: shells held here reach your computers' SSH agent at %s", path)
	// The sockets of shells opened from each kakel, for shells held
	// from before this kakel started again.
	if r := a.net.roster; r != nil {
		for _, d := range r.Devices {
			if d.ID != a.net.info.Device && a.net.keys.from[d.ID] == nil {
				a.netAgentServeFrom(d)
			}
		}
	}
}

// netAgentPrune closes the socket for shells opened from each kakel no
// longer on the roster: no program there reaches any agent through it
// now, and its file goes.
func (a *app) netAgentPrune() {
	r := a.net.roster
	if r == nil {
		return
	}
	var gone []*agentsock.Server
	for dev, s := range a.net.keys.from {
		if _, still := r.Device(dev); !still {
			log.Printf("network: closed the SSH agent socket for shells opened from the kakel %s, taken off the roster", dev)
			gone = append(gone, s)
			delete(a.net.keys.from, dev)
		}
	}
	if len(gone) > 0 {
		go func() {
			for _, s := range gone {
				_ = s.Close()
			}
		}()
	}
}

// netAgentStop closes the agent sockets.
func (a *app) netAgentStop() {
	all := slices.Collect(maps.Values(a.net.keys.from))
	if s := a.net.keys.sock; s != nil {
		all = append(all, s)
	}
	a.net.keys.sock, a.net.keys.srv, a.net.keys.from = nil, nil, nil
	go func() {
		for _, s := range all {
			_ = s.Close()
		}
	}()
}

// ---- Layer 2: your public keys on your servers ----

// readAuthKeys reads the authkeys record from m's copy. The caller holds
// the network's lock.
func readAuthKeys(m *netmember.Member) (authKeysBody, error) {
	var b authKeysBody
	recs, _, err := m.Opened(network.KindAuthKeys)
	if err != nil {
		return b, err
	}
	want := authKeysRec(m.Told().Network)
	for _, r := range recs {
		if r.ID != want {
			continue
		}
		if err := jsonv2.Unmarshal(r.Body, &b); err != nil {
			return authKeysBody{}, fmt.Errorf("the list of keys for your servers: %w", err)
		}
	}
	return b, nil
}

// netWriteAuthRecord writes body as the authkeys record.
func (a *app) netWriteAuthRecord(what string, body authKeysBody) {
	if !a.netAdmin() {
		a.failed("Couldn't "+what, "Only a laptop or desktop in your network changes the keys put on your servers.")
		return
	}
	raw, err := jsonv2.Marshal(body)
	if err != nil {
		a.failed("Couldn't "+what, err.Error())
		return
	}
	a.net.keys.auth = body
	rec := authKeysRec(a.net.info.Network)
	a.netWrite(what, func(m *netmember.Member) error { return m.WriteShared(rec, network.KindAuthKeys, raw) })
	a.netAuthDue()
	a.showNetwork()
}

// netAddKey lists line, an SSH public key, for the shared machines.
func (a *app) netAddKey(line string) {
	pk, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(line)))
	if err != nil {
		a.failed("Couldn't add the key", "That isn't an SSH public key: paste one line of a .pub file, as ssh-ed25519 AAAA… you@laptop.")
		log.Printf("network: a key to add for your servers didn't read: %v", err)
		return
	}
	if _, ok := pk.(*ssh.Certificate); ok {
		a.failed("Couldn't add the key", "That is a certificate: paste the key itself.")
		return
	}
	clean := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))
	if comment = strings.TrimSpace(comment); comment != "" {
		clean += " " + strings.Join(strings.Fields(comment), " ")
	}
	body := a.net.keys.auth
	print := ssh.FingerprintSHA256(pk)
	for _, have := range body.Keys {
		if keyPrint(have) == print {
			a.failed("Couldn't add the key", "It is listed already.")
			return
		}
	}
	body.Keys = append(slices.Clone(body.Keys), clean)
	log.Printf("network: listed the key %s for your servers", print)
	a.netWriteAuthRecord("add the key", body)
}

// netRemoveKey takes the listed key with fingerprint print off the list.
func (a *app) netRemoveKey(print string) {
	body := a.net.keys.auth
	keys := slices.DeleteFunc(slices.Clone(body.Keys), func(l string) bool { return keyPrint(l) == print })
	if len(keys) == len(body.Keys) {
		return
	}
	body.Keys = keys
	log.Printf("network: took the key %s off the list for your servers", print)
	a.netWriteAuthRecord("remove the key", body)
}

// netTickServer lets the server kakel device in to the shared machine
// id, or no longer.
func (a *app) netTickServer(id machines.ID, device string, on bool) {
	sm, ok := a.netsh.machines[string(id)]
	if !ok {
		a.failed("Couldn't change who signs in to that machine", "It isn't shared with your computers.")
		return
	}
	body := a.net.keys.auth
	servers := map[string][]string{}
	for k, v := range body.Servers {
		servers[k] = slices.Clone(v)
	}
	list := slices.DeleteFunc(servers[sm.Rec], func(d string) bool { return d == device })
	if on {
		list = append(list, device)
	}
	if len(list) == 0 {
		delete(servers, sm.Rec)
	} else {
		servers[sm.Rec] = list
	}
	body.Servers = servers
	how := "no longer signs in to"
	if on {
		how = "signs in to"
	}
	log.Printf("network: the server kakel %s %s %s with its own key", a.netDeviceName(device), how, sm.Body.Name)
	a.netWriteAuthRecord("change who signs in to "+sm.Body.Name, body)
}

// KeyPrint is the SHA256 fingerprint of the SSH public key line, as
// NetListedKey.Fingerprint says it, and "" for a line that is not one.
func KeyPrint(line string) string { return keyPrint(strings.TrimSpace(line)) }

// keyPrint is the fingerprint of an authorized_keys line, "" when it
// doesn't read.
func keyPrint(line string) string {
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(pk)
}

// netAuthLines are the lines the block on the shared machine sm holds:
// the admin kakels' device keys, the keys listed, and the device keys of
// the server kakels ticked for it.
func (a *app) netAuthLines(sm sharedMachine) []string {
	r := a.net.roster
	if r == nil {
		return nil
	}
	ticked := a.net.keys.auth.Servers[sm.Rec]
	var out []string
	for _, d := range r.Devices {
		if d.Role != network.RoleAdmin && !slices.Contains(ticked, d.ID) {
			continue
		}
		pk, err := ssh.NewPublicKey(d.DeviceKey)
		if err != nil {
			continue
		}
		name := strings.Join(strings.Fields(a.netKakelName(d)), "-")
		out = append(out, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))+" kakel:"+name)
	}
	for _, l := range a.net.keys.auth.Keys {
		if keyPrint(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// netAuthDue writes the keys to the shared machines soon.
func (a *app) netAuthDue() {
	if !a.netAdmin() {
		return
	}
	if a.net.keys.due != nil {
		a.net.keys.due.Stop()
	}
	a.net.keys.due = time.AfterFunc(authDelay, func() { a.toLoop(a.netAuthWrite) })
}

// netAuthWrite writes the block to each shared machine whose lines
// changed since it was last written, or that failed.
func (a *app) netAuthWrite() {
	if !a.netAdmin() || a.net.roster == nil {
		return
	}
	if a.net.keys.machines == nil {
		a.net.keys.machines = map[machines.ID]*authWrite{}
	}
	for id := range a.net.keys.machines {
		if _, ok := a.netsh.machines[string(id)]; !ok {
			delete(a.net.keys.machines, id)
		}
	}
	for _, sm := range a.netsh.machines {
		id := machines.ID(sm.ID)
		if a.net.keys.clearing[id] {
			continue
		}
		w := a.net.keys.machines[id]
		if w == nil {
			w = &authWrite{}
			a.net.keys.machines[id] = w
		}
		lines := a.netAuthLines(sm)
		sum := sumLines(lines)
		if sum == w.sum && w.err == "" {
			continue
		}
		if w.err != "" && w.tried == sum && time.Since(w.when) < w.wait() {
			// Failed with these lines a moment ago: tried again by
			// the retry, not by every sync.
			continue
		}
		w.tried = sum
		if w.busy {
			w.again = true
			continue
		}
		a.netAuthWriteOne(sm, lines, w)
	}
	a.netAuthRetry()
	a.showNetwork()
}

// sumLines is a short sum of the lines of a block.
func sumLines(lines []string) string {
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:8])
}

// netAuthWriteOne writes lines to the shared machine sm: on its
// connection, or one made for it, asking nothing, and closed again.
func (a *app) netAuthWriteOne(sm sharedMachine, lines []string, w *authWrite) {
	id := machines.ID(sm.ID)
	name := sm.Body.Name
	w.busy, w.again = true, false
	block := remote.AuthBlock{Network: a.net.info.Network, Name: netName(a.net.info), Lines: lines}
	authReach(a, id, block, func(changed []string, note string, err error) {
		w.busy = false
		w.when = time.Now()
		after := w.after
		w.after = nil
		defer func() {
			for _, f := range after {
				f()
			}
		}()
		if err != nil {
			w.err, w.note = err.Error(), ""
			w.asks = errors.Is(err, errNoAsking)
			w.failed++
			log.Printf("network: couldn't put your keys on %s: %v", name, err)
			a.netAuthRetry()
		} else {
			w.err, w.note, w.sum, w.asks, w.failed = "", note, sumLines(lines), false, 0
			for _, f := range changed {
				log.Printf("network: wrote your keys to %s on %s: %d lines in kakel's block", f, name, len(lines))
			}
			if note != "" {
				log.Printf("network: %s: %s", name, note)
			}
		}
		if w.again {
			w.again = false
			a.netAuthDue()
		}
		a.showNetwork()
	})
}

// handDelete says where kakel's block is on a machine, for the user to
// take it out by hand.
const handDelete = "It is in ~/.ssh/authorized_keys there, and on Windows for an administrator in C:\\ProgramData\\ssh\\administrators_authorized_keys, " +
	"between kakel's two marker lines: delete those lines by hand."

// authClearTries is how many times a clear of kakel's block is tried
// before kakel gives up, and authClearPause how long it waits between.
var (
	authClearTries = 3
	authClearPause = 3 * time.Second
)

// netAuthClear takes kakel's block off the machine id, called name,
// which kakel no longer keeps the network's keys on: a shared machine
// kept on this computer only. The user's own lines stay. w is the shared
// machine's write, nil for none: a write of it on its way here goes
// first.
func (a *app) netAuthClear(id machines.ID, name string, w *authWrite) {
	a.netAuthClearOn(id, name, w, nil, func(err error) {
		if err != nil {
			a.failed("Couldn't take your network's keys off "+name,
				"kakel's block is still there after "+strconv.Itoa(authClearTries)+" tries: "+err.Error()+". "+handDelete)
		}
	})
}

// netAuthClearOn is netAuthClear, then done with what came of it,
// logged already, on the program's goroutine. A write of w on its way
// is waited for, so it can't put the block back after; a clear that
// fails is tried authClearTries times. gone, when set, is a machine no
// longer in the server list, reached as it was: then a machine like it
// shared again meanwhile has its block written instead, and done isn't
// called.
func (a *app) netAuthClearOn(id machines.ID, name string, w *authWrite, gone *remote.Host, done func(err error)) {
	if w != nil && w.busy {
		w.after = append(w.after, func() { a.netAuthClearOn(id, name, nil, gone, done) })
		return
	}
	block := remote.AuthBlock{Network: a.net.info.Network, Name: netName(a.net.info)}
	try := 0
	var attempt func()
	attempt = func() {
		if gone != nil && a.netAuthBack(*gone) {
			return
		}
		try++
		reach := func(cb func([]string, string, error)) { authReach(a, id, block, cb) }
		if gone != nil {
			reach = func(cb func([]string, string, error)) { authReachGone(a, *gone, block, cb) }
		}
		reach(func(changed []string, note string, err error) {
			if err != nil {
				log.Printf("network: couldn't take your network's keys off %s (try %d of %d): %v", name, try, authClearTries, err)
				if try < authClearTries {
					time.AfterFunc(authClearPause, func() { a.toLoop(attempt) })
					return
				}
				done(err)
				return
			}
			for _, f := range changed {
				log.Printf("network: took kakel's block out of %s on %s, which your computers no longer share", f, name)
			}
			if note != "" {
				log.Printf("network: %s: %s", name, note)
			}
			if gone != nil && a.netAuthBack(*gone) {
				return
			}
			done(nil)
		})
	}
	attempt()
}

// netAuthGone takes kakel's block off a machine whose shared record went
// in a sync, reached as h was: it was removed on another admin kakel,
// which took the block off already, but a write of this kakel's may
// have put it back since. Every admin kakel writes the same block, so
// any may take it off.
func (a *app) netAuthGone(h remote.Host, w *authWrite) {
	a.netAuthClearOn(machines.ID(h.ID), h.Name, w, &h, func(err error) {
		if err != nil {
			log.Printf("network: %s is no longer shared, and kakel's block may still be on it. %s", h.Name, handDelete)
		}
	})
}

// netAuthBack reports whether h, or a machine with its user, address
// and port, is shared again: then its block is written again soon, in
// place of taking it off.
func (a *app) netAuthBack(h remote.Host) bool {
	back := false
	for _, sm := range a.netsh.machines {
		if sm.ID != h.ID && !sameMachine(a.sharedHost(sm), h) {
			continue
		}
		back = true
		if w := a.net.keys.machines[machines.ID(sm.ID)]; w != nil {
			w.sum = ""
		}
	}
	if back {
		log.Printf("network: %s is shared again: kakel writes its block rather than take it off", h.Name)
		a.netAuthDue()
	}
	return back
}

// authReachTest, when set, stands in for authReach in tests, to see what
// is written where.
var authReachTest func(a *app, id machines.ID, block remote.AuthBlock, done func(changed []string, note string, err error))

// authReach writes block to the machine id: on its connection, or one
// made for this alone, asking nothing and shown nowhere, and closed again. done is called on the
// program's goroutine.
func authReach(a *app, id machines.ID, block remote.AuthBlock, done func(changed []string, note string, err error)) {
	if authReachTest != nil {
		authReachTest(a, id, block, done)
		return
	}
	if c, ok, err := a.connOf(id); ok && err == nil {
		go func() {
			ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
			defer cancel()
			changed, note, err := writeAuthOn(ctx, c, block)
			a.toLoop(func() { done(changed, note, err) })
		}()
		return
	}
	if a.machines.Get(id).Dialing != nil {
		// Its keys are written once the user is in: see netAuthConnected.
		done(nil, "", errors.New("it is being connected to now"))
		return
	}
	dial, err := a.authDial(id)
	if err != nil {
		done(nil, "", err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithValue(a.ctx, noAsking{}, true), time.Minute)
		defer cancel()
		c, closes, err := dial(ctx)
		if err != nil {
			if !errors.Is(err, errNoAsking) {
				err = fmt.Errorf("it can't be reached: %w", err)
			}
			a.toLoop(func() { done(nil, "", err) })
			return
		}
		changed, note, err := writeAuthOn(ctx, c, block)
		closes()
		a.toLoop(func() { done(changed, note, err) })
	}()
}

// authDial makes ready to connect to the machine id for the keys alone. The
// connection is no other's: the user asked for none, so its card shows
// nothing, no pane, tunnel or window opens on it, and nothing that waits for
// the machine is told. dial makes it, off the program's goroutine, from the
// nearest jump host that is connected, and closes closes it and the jump
// hosts it signed in to. A machine behind a kakel that isn't connected to
// can't be reached so, and fails.
func (a *app) authDial(id machines.ID) (dial func(ctx context.Context) (c *remote.Conn, closes func(), err error), err error) {
	if a.book == nil {
		return nil, errors.New("the server list could not be read")
	}
	hosts, err := a.book.RouteID(string(id))
	if err != nil {
		return nil, err
	}
	var (
		hops   []remote.Config
		names  []machines.ID
		shown  []string
		first  func(ctx context.Context, addr string) (net.Conn, error)
		behind = -1
	)
	for k, h := range hosts {
		cfg := a.hostConfig(h)
		// Nothing runs over it but the write.
		cfg.ForwardAgent = false
		cfg.Ask = newAsker(a, id).keeping(&signIns{})
		hops, names, shown = append(hops, cfg), append(names, machines.ID(h.ID)), append(shown, a.machines.Name(machines.ID(h.ID)))
		if !h.Window {
			continue
		}
		if k == len(hosts)-1 {
			return nil, errors.New("it is a kakel, which keeps no keys")
		}
		w := a.machines.Get(machines.ID(h.ID)).Window
		if w == nil {
			return nil, fmt.Errorf("it is reached through %s, which isn't connected now", shown[k])
		}
		behind = k
		first = func(ctx context.Context, addr string) (net.Conn, error) { return w.Serve.DialOn(ctx, "", addr) }
		if host, ok := a.shownDial(machines.ID(hosts[k+1].ID)); ok {
			first = func(ctx context.Context, _ string) (net.Conn, error) { return w.Serve.DialOn(ctx, host, "") }
		}
	}
	start, from := a.machines.HopConnected(names, hops)
	if behind >= 0 && from <= behind {
		start, from = nil, behind+1
	}
	// Held, so it doesn't close under this as what else goes through it goes.
	a.machines.Hold(start)
	return func(ctx context.Context) (*remote.Conn, func(), error) {
		c, made, err := machines.DialFromBy(ctx, start, from, hops, shown, first)
		closes := func() {
			if err == nil && c != start {
				_ = c.Close()
			}
			for _, h := range slices.Backward(made) {
				_ = h.Close()
			}
			a.toLoop(func() { a.machines.Release(start) })
		}
		if err != nil {
			closes()
			return nil, nil, err
		}
		return c, closes, nil
	}, nil
}

// authReachGone writes block to h, a machine no longer in the server
// list: on its connection, if it still has one, or a connection made
// for it alone that asks nothing, and closed again. One reached through
// another machine can't be routed now, and fails. done is called on the
// program's goroutine.
func authReachGone(a *app, h remote.Host, block remote.AuthBlock, done func(changed []string, note string, err error)) {
	id := machines.ID(h.ID)
	if authReachTest != nil {
		authReachTest(a, id, block, done)
		return
	}
	c, ok, err := a.connOf(id)
	if !ok || err != nil {
		c = nil
	}
	if c == nil && h.Via != "" {
		done(nil, "", fmt.Errorf("it is reached through %s, and is no longer in the server list to go through", h.Via))
		return
	}
	cfg := a.hostConfig(h)
	// The machine was taken out of the network, maybe as no longer
	// trusted: the connection that takes the block off carries no agent.
	cfg.ForwardAgent = false
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
		defer cancel()
		conn := c
		if conn == nil {
			var err error
			conn, err = remote.Connect(ctx, cfg)
			if err != nil {
				a.toLoop(func() { done(nil, "", fmt.Errorf("it can't be reached: %w", err)) })
				return
			}
			defer func() { _ = conn.Close() }()
		}
		changed, note, err := writeAuthOn(ctx, conn, block)
		a.toLoop(func() { done(changed, note, err) })
	}()
}

// panesOn reports whether any pane works on machine id.
func (a *app) panesOn(id machines.ID) bool {
	for _, p := range a.st.Panes {
		if p.Machine == id {
			return true
		}
	}
	return false
}

// netAuthRetry tries the machines that failed again, each when its wait is
// over: see authWrite.wait.
func (a *app) netAuthRetry() {
	if a.net.keys.retry != nil {
		a.net.keys.retry.Stop()
		a.net.keys.retry = nil
	}
	next := time.Duration(math.MaxInt64)
	for id, w := range a.net.keys.machines {
		if w.err == "" || w.asks || w.busy || a.net.keys.clearing[id] {
			continue
		}
		next = min(next, max(0, w.wait()-time.Since(w.when)))
	}
	if next == math.MaxInt64 {
		return
	}
	a.net.keys.retry = time.AfterFunc(next, func() { a.toLoop(a.netAuthWrite) })
}

// writeAuthOn writes the block to the machine c is connected to, over
// SFTP: see remote.WriteAuthorizedKeys.
func writeAuthOn(ctx context.Context, c *remote.Conn, block remote.AuthBlock) ([]string, string, error) {
	f, err := c.Files(ctx)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = f.Close() }()
	return remote.WriteAuthorizedKeys(f.Client(), block)
}

// netKeysState is Settings › Network's keys.
func (a *app) netKeysState() NetKeys {
	var k NetKeys
	for _, l := range a.net.keys.auth.Keys {
		pk, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(l))
		if err != nil {
			continue
		}
		k.Listed = append(k.Listed, NetListedKey{Line: l, Fingerprint: ssh.FingerprintSHA256(pk), Comment: comment, Type: pk.Type()})
	}
	if r := a.net.roster; r != nil {
		for _, d := range r.Devices {
			if d.Role == network.RoleServer {
				k.Servers = append(k.Servers, NetDevice{ID: d.ID, Name: a.netKakelName(d), Role: string(d.Role)})
			}
		}
		slices.SortFunc(k.Servers, func(x, y NetDevice) int { return strings.Compare(x.Name, y.Name) })
	}
	for _, sm := range a.netsh.machines {
		m := NetKeysMachine{ID: machines.ID(sm.ID), Name: sm.Body.Name, Servers: slices.Clone(a.net.keys.auth.Servers[sm.Rec])}
		w := a.net.keys.machines[m.ID]
		switch {
		case !a.netAdmin():
			m.State, m.Says = "waiting", "Written by your laptops and desktops"
		case w == nil:
			m.State, m.Says = "waiting", "Not written yet"
		case w.busy:
			m.State, m.Says = "writing", "Writing your keys…"
		case w.err != "":
			m.State, m.Says, m.When = "failed", "Couldn't put your keys on it: "+strings.TrimSuffix(w.err, ".")+". kakel tries again by itself.", w.when
			if w.asks {
				m.State, m.Says = "asks", "Your keys aren't on it yet. Sign in once, and kakel puts them there."
				m.When = time.Time{}
			}
		default:
			m.State, m.Says, m.When = "written", "Your keys are on it", w.when
			if w.note != "" {
				m.Says += ". " + w.note
			}
		}
		k.Machines = append(k.Machines, m)
	}
	slices.SortFunc(k.Machines, func(x, y NetKeysMachine) int {
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	k.Lend = slices.Clone(a.net.lend.have)
	if a.netAdmin() {
		k.Carry = a.netCarryState()
	}
	return k
}

// netKeyOn reports whether kakel's block on the shared machine id holds
// this kakel's device key: an admin kakel's is on every shared machine,
// a server kakel's only on those it is ticked for.
func (a *app) netKeyOn(id string) bool {
	if a.net.cur.Load() == nil {
		return false
	}
	if a.net.info.Role == network.RoleAdmin {
		return true
	}
	sm, ok := a.netsh.machines[id]
	return ok && slices.Contains(a.net.keys.auth.Servers[sm.Rec], a.net.info.Device)
}

// deviceSigner is this kakel's device key, for signing in to a shared
// machine first with, nil when it is in no network.
func (a *app) deviceSigner() ssh.Signer {
	m := a.net.cur.Load()
	if m == nil {
		return nil
	}
	s, err := m.DeviceSigner()
	if err != nil {
		log.Printf("network: this kakel's device key: %v", err)
		return nil
	}
	return s
}
