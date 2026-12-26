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
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/agentsock"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/words"
)

// Your SSH agent across the user's network (#356): layer 3 of
// review/network-plan.md.
//
// Layer 2, the public keys that kakel wrote into authorized_keys on each
// shared machine, is gone, and must not come back: a shared machine may be a
// friend's, a customer's or a borrowed account, and kakel changes nothing on it
// by itself. A key used on several computers is synced in Secrets instead.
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
	// NetworkKeysOff takes the keys that an earlier kakel wrote into
	// authorized_keys off the shared machines Machines, one after the other:
	// it connects to each as a click on its card does.
	NetworkKeysOff struct{ Machines []machines.ID }
)

// NetKeys are the SSH keys lent and carried in Settings › Network.
type NetKeys struct {
	// Lend are this kakel's SSH keys, with how each is lent, and Carry
	// the other kakels with the keys carried to each (#357).
	Lend  []NetLendKey
	Carry []NetCarryKakel
	// Old are the shared machines, which an earlier kakel may have put keys
	// on.
	Old []NetOldKeys
}

// NetOldKeys is a shared machine that may hold keys an earlier kakel put there.
type NetOldKeys struct {
	ID   machines.ID
	Name string
	// State is "" for not looked at, "waiting", "working", "off" or
	// "failed", and Says says it in words. When is when they came off.
	State, Says string
	When        time.Time
}

// oldKeys is how taking the keys off one machine stands.
type oldKeys struct{ state, says string }

// authKeysBody is the authkeys record: what is carried to each kakel. Older
// kakels keep public keys for the shared machines in it too, which stay in
// Unknown.
type authKeysBody struct {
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
	// auth is the authkeys record as last read.
	auth authKeysBody
	// old is how taking an earlier kakel's keys off each machine stands,
	// next those still to do, and working says that one is on its way.
	old     map[machines.ID]oldKeys
	next    []machines.ID
	working bool
	// sock serves the agent socket, while this kakel serves its
	// network, srv, and from the socket for the shells opened from
	// each kakel, by device ID.
	sock *agentsock.Server
	srv  *serve.Server
	from map[string]*agentsock.Server
	// opening is the key of the kakel a shell is being opened for now,
	// nil for none: set on the program's goroutine while it opens.
	opening ssh.PublicKey
}

// handleNetworkKeys carries out an intent about the keys, and reports
// whether in was one.
func (a *app) handleNetworkKeys(in any) bool {
	switch in := in.(type) {
	case NetworkForwardAgent:
		a.netForwardAgent(in.Device, in.On)
	case NetworkKeysOff:
		a.netOldKeysOff(in.Machines)
	default:
		return false
	}
	return true
}

// netOldKeysOff takes an earlier kakel's keys off ids, after those asked for
// before.
func (a *app) netOldKeysOff(ids []machines.ID) {
	if a.net.keys.old == nil {
		a.net.keys.old = map[machines.ID]oldKeys{}
	}
	for _, id := range ids {
		if _, ok := a.netsh.machines[string(id)]; !ok {
			continue
		}
		if s := a.net.keys.old[id].state; s == "waiting" || s == "working" {
			continue
		}
		a.net.keys.old[id] = oldKeys{state: "waiting", says: "Waits for its turn"}
		a.net.keys.next = append(a.net.keys.next, id)
	}
	a.netOldKeysNext()
}

// netOldKeysNext takes them off the next machine, unless one is on its way:
// one at a time, as each may ask for a password.
func (a *app) netOldKeysNext() {
	defer a.showNetwork()
	if a.net.keys.working || len(a.net.keys.next) == 0 {
		return
	}
	id := a.net.keys.next[0]
	a.net.keys.next = a.net.keys.next[1:]
	name, in := a.machines.Name(id), a.net.info.Network
	a.net.keys.working = true
	a.net.keys.old[id] = oldKeys{state: "working", says: "Signing in to look for kakel's keys…"}
	done := func(gone remote.AuthKeysGone, err error) {
		a.net.keys.working = false
		a.netKeysWent(id, name, in, gone, err)
		a.netOldKeysNext()
	}
	had := a.machines.Get(id).Conn != nil
	look := func(err error) {
		c := a.machines.Get(id).Conn
		if err == nil && c == nil {
			err = errors.New("it isn't connected")
		}
		if err != nil {
			done(remote.AuthKeysGone{}, err)
			return
		}
		go func() {
			gone, err := a.takeOldKeysOff(c, name, in)
			a.toLoop(func() {
				if !had && a.machines.Get(id).Conn == c && !a.panesOn(id) {
					// Connected for this alone.
					_ = a.disconnect(id)
				}
				done(gone, err)
			})
		}()
	}
	if had {
		look(nil)
		return
	}
	if err := a.connectThen(ConnectTo{Server: id, Only: true}, look); err != nil {
		done(remote.AuthKeysGone{}, err)
	}
}

// takeOldKeysOff takes the keys of the network in off the machine called name,
// over c, and those of any other kakel network there that the user says yes to:
// they may be somebody else's. It runs off the program's goroutine.
func (a *app) takeOldKeysOff(c *remote.Conn, name, in string) (remote.AuthKeysGone, error) {
	remove := func(also ...string) (remote.AuthKeysGone, error) {
		ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
		defer cancel()
		f, err := c.Files(ctx)
		if err != nil {
			return remote.AuthKeysGone{}, err
		}
		defer func() { _ = f.Close() }()
		return removeAuthKeys(f, in, also...)
	}
	gone, err := remove()
	if err != nil {
		return gone, err
	}
	var also []string
	for _, o := range gone.Others {
		if _, err := a.ask(a.ctx, askOtherKeys(name, o)); err == nil {
			also = append(also, o.ID)
		}
	}
	if len(also) == 0 {
		return gone, nil
	}
	more, err := remove(also...)
	if err != nil {
		more.Others = gone.Others
		more.Note = strings.Trim(gone.Note+"; the other network's keys couldn't be taken off: "+err.Error(), "; ")
	}
	for _, f := range gone.Files {
		if !slices.Contains(more.Files, f) {
			more.Files = append(more.Files, f)
		}
	}
	return more, nil
}

// askOtherKeys asks whether to take the keys of the network o off the machine
// called name.
func askOtherKeys(name string, o remote.AuthNetwork) Ask {
	whose := AskFact{Label: "Network", Name: o.Name}
	if len(o.Computers) > 0 {
		whose.Note = "Keys of " + words.And(o.Computers)
	}
	return Ask{Title: "Another network's keys on " + name, Icon: "key-round", Danger: true,
		Text: "authorized_keys there also has keys an earlier kakel wrote for another network. Take them off only if that network was yours. " +
			"They may be somebody else's, whose computers may then no longer sign in.",
		Facts: []AskFact{whose}, Yes: "Take Off", No: "Leave Them"}
}

// removeAuthKeys is remote.RemoveAuthKeys on f. Tests stand in for it, as the
// files of their server are this computer's.
var removeAuthKeys = func(f *remote.Files, network string, also ...string) (remote.AuthKeysGone, error) {
	return remote.RemoveAuthKeys(f.Client(), network, also...)
}

// netKeysWent keeps and says what came of taking them off the machine id, for
// the network in.
func (a *app) netKeysWent(id machines.ID, name, in string, gone remote.AuthKeysGone, err error) {
	if a.net.info.Network != in {
		return
	}
	if err != nil {
		log.Printf("network: couldn't take kakel's keys off %s: %v", name, err)
		a.net.keys.old[id] = oldKeys{state: "failed", says: "Couldn't take kakel's keys off: " + strings.TrimSuffix(err.Error(), ".") + "."}
		return
	}
	says := "kakel had no keys there"
	if len(gone.Files) > 0 {
		says = "Took kakel's keys out of " + strings.Join(gone.Files, " and ")
	}
	if len(gone.Others) > 0 {
		if len(gone.Files) == 0 {
			says = "kakel had no keys of this network there"
		}
		var stay []string
		for _, o := range gone.Others {
			stay = append(stay, o.Name)
		}
		says += ". Keys of another kakel network stay there: " + strings.Join(stay, ", ")
	}
	log.Printf("network: %s: %s", name, says)
	if gone.Note != "" {
		log.Printf("network: %s: %s", name, gone.Note)
		a.net.keys.old[id] = oldKeys{state: "failed", says: says + ", but " + gone.Note + "."}
		return
	}
	a.net.keys.old[id] = oldKeys{state: "off", says: says}
	if _, ok := a.netsh.machines[string(id)]; !ok {
		return
	}
	here := a.netsh.here.Machines[string(id)]
	here.KeysOff = time.Now().Unix()
	a.netshReady()
	a.netsh.here.Machines[string(id)] = here
	if err := a.saveHere(); err != nil {
		log.Printf("network: keep that kakel's keys are off %s: %v", name, err)
	}
}

// oldKeysState are the shared machines with how taking the keys off each
// stands, by name: none once they are off every one, from the next start on.
func (a *app) oldKeysState() []NetOldKeys {
	left := len(a.net.keys.old) > 0
	for id := range a.netsh.machines {
		left = left || a.netsh.here.Machines[id].KeysOff == 0
	}
	if !left {
		return nil
	}
	var out []NetOldKeys
	for _, sm := range a.netsh.machines {
		id := machines.ID(sm.ID)
		o := NetOldKeys{ID: id, Name: sm.Body.Name, Says: "Not looked at"}
		if at := a.netsh.here.Machines[sm.ID].KeysOff; at != 0 {
			o.State, o.Says, o.When = "off", "kakel has no keys there", time.Unix(at, 0)
		}
		if k, ok := a.net.keys.old[id]; ok {
			o.State, o.Says = k.state, k.says
			if k.state != "off" {
				o.When = time.Time{}
			}
		}
		out = append(out, o)
	}
	slices.SortFunc(out, func(x, y NetOldKeys) int {
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out
}

// panesOn reports whether any pane works on machine id.
func (a *app) panesOn(id machines.ID) bool {
	return slices.ContainsFunc(a.st.Panes, func(p Pane) bool { return p.Machine == id })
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

// ---- The authkeys record ----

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
			return authKeysBody{}, fmt.Errorf("the list of keys carried to your computers: %w", err)
		}
	}
	return b, nil
}

// netWriteAuthRecord writes body as the authkeys record.
func (a *app) netWriteAuthRecord(what string, body authKeysBody) {
	if !a.netAdmin() {
		a.failed("Couldn't "+what, "Only a laptop or desktop in your network changes the keys carried to your computers.")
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
	a.showNetwork()
}

// netKeysState is Settings › Network's keys.
func (a *app) netKeysState() NetKeys {
	var k NetKeys
	k.Lend = slices.Clone(a.net.lend.have)
	if a.netAdmin() {
		k.Carry = a.netCarryState()
		k.Old = a.oldKeysState()
	}
	return k
}
