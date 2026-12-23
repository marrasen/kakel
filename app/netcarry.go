package app

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/marrasen/kakel/agentsock"
	"github.com/marrasen/kakel/internal/keyfile"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/serve"
)

// Keys while no laptop is open, carried (#357, layer 4 of
// review/network-plan.md).
//
// Ticked in Settings › Network for one of the user's kakels, a private
// key file of this kakel is carried there: read here, opened with its
// passphrase, and sent inside the SSH connection between the two kakels
// (serve's carry-key@kakel), so the relay carrying the stream sees none
// of it. The kakel it goes to seals it in a vault of its own, which its
// own device key opens, so it signs in with the key with every laptop
// closed and nothing typed. The vault is kept in the network's folder,
// which goes when the kakel leaves the network. Its agent socket lists
// the key and signs only SSH sign-ins with it.
//
// The network's keys record lists the keys carried to each kakel. A
// kakel removed from the network is asked to take them out first, if it
// can be reached; either way they leave the list, and the user is told
// the key should be replaced: the kakel may have kept a copy.

// NetworkCarry carries the private key file File, whose public key has
// Fingerprint, to the kakel Device, or takes the key with Fingerprint
// out of it again.
type NetworkCarry struct {
	Device, File, Fingerprint string
	On                        bool
}

// NetCarryKakel is one of the other kakels, with the keys that may be,
// or are, carried to it.
type NetCarryKakel struct {
	Device, Name string
	Keys         []NetCarryKey
}

// NetCarryKey is one key as carried to one kakel, or not.
type NetCarryKey struct {
	Fingerprint, Type, Comment string
	// File is the private key file here, "" for a key carried from
	// another kakel.
	File    string
	Carried bool
	// Busy says it is being carried or taken out now, and Want which:
	// true while it is carried, false while it is taken out. The tick
	// shows Want while Busy, so it doesn't flick back until it is done.
	Busy, Want bool
}

// carriedRec is one key the keys record lists as carried to a kakel.
type carriedRec struct {
	Print   string `json:"print"`
	Type    string `json:"type,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// carryHere is a kakel's hold on the keys carried into its vault, and on
// those it is carrying to others.
type carryHere struct {
	// mu is held around each use of the vault, which is open only for
	// as long as that use.
	mu sync.Mutex
	// keys are the public keys carried here, for the agent sockets'
	// goroutines to read.
	keys atomic.Pointer[[]carriedPub]
	// admins are the device keys of the network's admin kakels, which
	// may carry keys here, with their names, for serve's goroutines.
	admins atomic.Pointer[map[string]string]
	// busy are the keys being carried or taken out now, by device and
	// fingerprint, each true while carried and false while taken out, on
	// the program's goroutine.
	busy map[string]bool
}

// carriedPub is one key carried here.
type carriedPub struct {
	pub     ssh.PublicKey
	comment string
}

// carriedName is the vault of carried keys, in the network's folder.
const carriedName = "carried.vault"

// carryWait is how long a kakel has to take a carried key in or out.
var carryWait = 30 * time.Second

// ---- The kakel keeping carried keys ----

// carriedVault opens this kakel's vault of carried keys with its device
// key, made now when there is none and create says to. The caller holds
// the carry lock and locks the vault again when done.
func carriedVault(m *netmember.Member, create bool) (*secrets.Vault, error) {
	signer, err := m.DeviceSigner()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(m.Dir, carriedName)
	v, err := secrets.Open(path)
	if err != nil {
		return nil, err
	}
	if !v.Exists() {
		if !create {
			return nil, nil
		}
		return secrets.Create(path, signer, "")
	}
	if err := v.Unlock([]ssh.Signer{signer}); err != nil {
		return nil, err
	}
	return v, nil
}

// netCarryTake lists the keys carried into m's vault, as this kakel
// takes m as its network.
func (a *app) netCarryTake(m *netmember.Member) {
	go func() {
		if err := a.carriedRead(m); err != nil {
			log.Printf("network: the keys carried here: %v", err)
		}
	}()
}

// carriedRead reads the public keys of the keys carried into m's vault.
func (a *app) carriedRead(m *netmember.Member) error {
	c := &a.net.carry
	c.mu.Lock()
	defer c.mu.Unlock()
	v, err := carriedVault(m, false)
	if err != nil || v == nil {
		empty := []carriedPub{}
		c.keys.Store(&empty)
		return err
	}
	defer v.Lock()
	items, err := v.Items()
	if err != nil {
		return err
	}
	var out []carriedPub
	for _, it := range items {
		if it.Kind != secrets.CarriedKey {
			continue
		}
		pk, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(it.Public))
		if err != nil {
			continue
		}
		out = append(out, carriedPub{pub: pk, comment: comment})
	}
	c.keys.Store(&out)
	return nil
}

// carriedList are the keys carried here.
func (a *app) carriedList() []carriedPub {
	if p := a.net.carry.keys.Load(); p != nil {
		return *p
	}
	return nil
}

// carriedKey is the key carried here with the public key pub.
func (a *app) carriedKey(pub ssh.PublicKey) (carriedPub, bool) {
	want := pub.Marshal()
	for _, c := range a.carriedList() {
		if bytes.Equal(c.pub.Marshal(), want) {
			return c, true
		}
	}
	return carriedPub{}, false
}

// carriedSign signs data, an SSH sign-in, with the key carried here
// whose public key is pub, flags picking the RSA hash. The vault is open
// only while it signs. It runs off the program's goroutine.
func (a *app) carriedSign(pub ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	if !agentsock.SignIn(data) {
		return nil, agentsock.ErrRefused
	}
	m := a.net.cur.Load()
	if m == nil {
		return nil, errNotInNetwork
	}
	c := &a.net.carry
	c.mu.Lock()
	defer c.mu.Unlock()
	v, err := carriedVault(m, false)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, errors.New("no key is carried here")
	}
	defer v.Lock()
	print := ssh.FingerprintSHA256(pub)
	items, err := v.Items()
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.Kind != secrets.CarriedKey || it.User != print {
			continue
		}
		pem, err := v.Secret(it.ID)
		if err != nil {
			return nil, err
		}
		s, err := ssh.ParsePrivateKey([]byte(pem))
		if err != nil {
			return nil, fmt.Errorf("the key carried here doesn't read: %w", err)
		}
		if !bytes.Equal(s.PublicKey().Marshal(), pub.Marshal()) {
			return nil, errors.New("the key carried here is not the one listed")
		}
		return signWithFlags(s, data, flags)
	}
	return nil, errors.New("that key is not carried here")
}

// carryFor is serve's way for client c to carry a key here, or take it
// out: only an admin kakel of the network may. It runs on serve's
// goroutines.
func (a *app) carryFor(c *serve.Client, op string, key []byte, print, comment string) error {
	m := a.net.cur.Load()
	var who ssh.PublicKey
	if c != nil {
		who = c.Key()
	}
	admins := a.net.carry.admins.Load()
	name, admin := "", false
	if admins != nil && who != nil {
		name, admin = (*admins)[string(who.Marshal())]
	}
	if m == nil || who == nil || !admin || !a.portLetsIn(who.Marshal()) || !m.LetsIn(who.Marshal()) {
		log.Printf("network: refused a key carried here by %s: only a laptop or desktop of this kakel's network carries keys here", clientAddr(c))
		return errors.New("only a laptop or desktop of this kakel's network carries keys here")
	}
	switch op {
	case serve.CarryPut:
		return a.carryPut(m, name, key, print, comment)
	case serve.CarryDrop:
		return a.carryDrop(m, name, print)
	}
	return fmt.Errorf("%q is nothing this kakel does with a key", op)
}

// carryPut seals key, called comment, carried here by the kakel called
// by, in the vault.
func (a *app) carryPut(m *netmember.Member, by string, key []byte, print, comment string) error {
	raw, err := ssh.ParseRawPrivateKey(key)
	if err != nil {
		log.Printf("network: a key %s carried here doesn't read: %v", by, err)
		return errors.New("the key carried doesn't read, or still has its passphrase")
	}
	s, err := ssh.NewSignerFromKey(raw)
	if err != nil {
		return err
	}
	pub := s.PublicKey()
	if got := ssh.FingerprintSHA256(pub); got != print {
		log.Printf("network: refused a key %s carried here: it is %s, not %s as it said", by, got, print)
		return errors.New("the key carried is not the one named")
	}
	comment = strings.Join(strings.Fields(comment), " ")
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
	if comment != "" {
		line += " " + comment
	}
	c := &a.net.carry
	c.mu.Lock()
	v, err := carriedVault(m, true)
	if err != nil {
		c.mu.Unlock()
		log.Printf("network: open the vault of carried keys: %v", err)
		return fmt.Errorf("this kakel couldn't open its vault: %w", err)
	}
	it := secrets.Item{Name: "Carried SSH key " + sshKeyName(pub, comment), Kind: secrets.CarriedKey, User: print, Public: line}
	if items, err := v.Items(); err == nil {
		for _, have := range items {
			if have.Kind == secrets.CarriedKey && have.User == print {
				it.ID = have.ID
			}
		}
	}
	_, err = v.Put(it, string(key))
	v.Lock()
	c.mu.Unlock()
	if err != nil {
		log.Printf("network: keep the key %s carried here by %s: %v", print, by, err)
		return fmt.Errorf("this kakel couldn't keep the key: %w", err)
	}
	log.Printf("network: %s carried the key %s here, sealed in this kakel's vault", by, print)
	return a.carriedRead(m)
}

// carryDrop takes the key with fingerprint print out of the vault, for
// the kakel called by. A key not there is out already.
func (a *app) carryDrop(m *netmember.Member, by, print string) error {
	c := &a.net.carry
	c.mu.Lock()
	v, err := carriedVault(m, false)
	if err != nil || v == nil {
		c.mu.Unlock()
		if err != nil {
			return fmt.Errorf("this kakel couldn't open its vault: %w", err)
		}
		return nil
	}
	var gone []string
	if items, err := v.Items(); err == nil {
		for _, it := range items {
			if it.Kind == secrets.CarriedKey && it.User == print {
				gone = append(gone, it.ID)
			}
		}
	}
	for _, id := range gone {
		if err = v.Remove(id); err != nil {
			break
		}
	}
	v.Lock()
	c.mu.Unlock()
	if err != nil {
		log.Printf("network: take the key %s out of this kakel's vault, for %s: %v", print, by, err)
		return fmt.Errorf("this kakel couldn't take the key out: %w", err)
	}
	log.Printf("network: %s took the key %s out of this kakel's vault", by, print)
	return a.carriedRead(m)
}

// netCarryAdmins notes the device keys of the roster's admin kakels, for
// serve's goroutines: only those may carry keys here.
func (a *app) netCarryAdmins() {
	out := map[string]string{}
	if r := a.net.roster; r != nil {
		for _, d := range r.Devices {
			if d.Role != network.RoleAdmin {
				continue
			}
			if pk, err := ssh.NewPublicKey(d.DeviceKey); err == nil {
				out[string(pk.Marshal())] = a.netKakelName(d)
			}
		}
	}
	a.net.carry.admins.Store(&out)
}

// ---- The admin kakel carrying keys ----

// netCarry carries a key to a kakel, or takes it out again, as in says.
func (a *app) netCarry(in NetworkCarry) {
	what := "Couldn't carry the key"
	if !in.On {
		what = "Couldn't take the key out"
	}
	r := a.net.roster
	switch {
	case a.net.cur.Load() == nil || r == nil:
		a.failed(what, errNotInNetwork.Error())
		a.showNetwork()
		return
	case !a.netAdmin():
		a.failed(what, "Only a laptop or desktop in your network carries keys to your kakels.")
		a.showNetwork()
		return
	case in.Device == a.net.info.Device:
		a.failed(what, "This kakel holds its own keys already.")
		a.showNetwork()
		return
	}
	d, ok := r.Device(in.Device)
	if !ok {
		a.failed(what, "That kakel isn't in your network any more.")
		a.showNetwork()
		return
	}
	name := a.netKakelName(d)
	busy := in.Device + "\x00" + in.Fingerprint
	if _, on := a.net.carry.busy[busy]; on {
		a.showNetwork()
		return
	}
	sign, through, err := a.netReach(in.Device)
	if err != nil {
		a.failed(what+" to "+name, capital(err.Error()))
		a.showNetwork()
		return
	}
	if a.net.carry.busy == nil {
		a.net.carry.busy = map[string]bool{}
	}
	a.net.carry.busy[busy] = in.On
	a.showNetwork()
	file, print, on := in.File, in.Fingerprint, in.On
	go func() {
		var rec carriedRec
		var err error
		if on {
			rec, err = a.carryTo(sign, through, name, file, print)
		} else {
			err = carryOut(a.ctx, sign, through, name, print)
		}
		a.toLoop(func() {
			delete(a.net.carry.busy, busy)
			if err != nil {
				if on {
					a.failed("Couldn't carry the key to "+name, capital(err.Error()))
				} else {
					a.failed("Couldn't take the key out of "+name, capital(err.Error())+" "+capital(name)+" still holds it.")
				}
				a.showNetwork()
				return
			}
			a.netCarriedListed(in.Device, rec, print, on)
		})
	}()
}

// carryTo reads the private key file, opened with its passphrase, and
// carries it to the kakel called name, reached as sign and through say.
// It runs off the program's goroutine.
func (a *app) carryTo(sign *remote.DeviceSignIn, through func(ctx context.Context) (net.Conn, error), name, file, print string) (carriedRec, error) {
	raw, err := keyfile.Read(file, keyfile.Wait)
	if err != nil {
		return carriedRec{}, err
	}
	defer clear(raw)
	key, err := ssh.ParseRawPrivateKey(raw)
	var locked *ssh.PassphraseMissingError
	if errors.As(err, &locked) {
		pass := make(chan string, 1)
		pub := remote.PublicOfKeyFile(file)
		a.toLoop(func() { pass <- a.passphraseInHand(file, pub) })
		p := <-pass
		if p == "" {
			ans, aerr := a.ask(a.ctx, Ask{
				Title: "Passphrase for " + filepath.Base(file), Text: "Carrying the key to " + name + " needs its passphrase, once. " + capital(name) + " keeps it in its own vault, without the passphrase.",
				Prompts: []string{"Passphrase"}, Secret: []bool{true}, Yes: "Carry", Icon: "key-round",
			})
			if aerr != nil {
				return carriedRec{}, errors.New("no passphrase was given")
			}
			p = firstAnswer(ans)
		}
		key, err = ssh.ParseRawPrivateKeyWithPassphrase(raw, []byte(p))
	}
	if err != nil {
		return carriedRec{}, fmt.Errorf("read %s: %w", file, err)
	}
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return carriedRec{}, err
	}
	pub := s.PublicKey()
	if got := ssh.FingerprintSHA256(pub); got != print {
		return carriedRec{}, fmt.Errorf("%s is now the key %s, not %s: look for your keys again", file, got, print)
	}
	_, comment, _ := publicOfFile(file)
	if comment == "" {
		comment = filepath.Base(file)
	}
	block, err := ssh.MarshalPrivateKey(key, comment)
	if err != nil {
		return carriedRec{}, err
	}
	text := pem.EncodeToMemory(block)
	defer clear(text)
	err = carryOver(a.ctx, sign, through, name, func(win *serve.Window) error { return win.CarryKey(serve.CarryPut, text, print, comment) })
	if err != nil {
		return carriedRec{}, err
	}
	log.Printf("network: carried the key %s (%s) to %s, sealed in its vault", comment, print, name)
	return carriedRec{Print: print, Type: pub.Type(), Comment: comment}, nil
}

// carryOut asks the kakel called name to take the key print out of its
// vault.
func carryOut(ctx context.Context, sign *remote.DeviceSignIn, through func(ctx context.Context) (net.Conn, error), name, print string) error {
	err := carryOver(ctx, sign, through, name, func(win *serve.Window) error { return win.CarryKey(serve.CarryDrop, nil, print, "") })
	if err == nil {
		log.Printf("network: took the key %s out of %s's vault", print, name)
	}
	return err
}

// carryOver reaches the kakel called name, signed in with this kakel's
// device key and checked by the host key the roster pins, and does do on
// the connection.
func carryOver(ctx context.Context, sign *remote.DeviceSignIn, through func(ctx context.Context) (net.Conn, error), name string, do func(win *serve.Window) error) error {
	ctx, cancel := context.WithTimeout(ctx, carryWait)
	defer cancel()
	l := &portLink{shown: name}
	l.signWith(sign, through)
	defer l.close()
	win, err := l.window(ctx)
	if err != nil {
		return fmt.Errorf("%s can't be reached: %w", name, err)
	}
	return do(win)
}

// netCarriedListed lists the key print as carried to the kakel device,
// or no longer, in the network's keys record.
func (a *app) netCarriedListed(device string, rec carriedRec, print string, on bool) {
	body := a.net.keys.auth
	carried := map[string][]carriedRec{}
	for k, v := range body.Carried {
		carried[k] = slices.Clone(v)
	}
	list := slices.DeleteFunc(carried[device], func(c carriedRec) bool { return c.Print == print })
	if on {
		list = append(list, rec)
	}
	if len(list) == 0 {
		delete(carried, device)
	} else {
		carried[device] = list
	}
	body.Carried = carried
	name := a.netDeviceName(device)
	if on {
		a.netWriteAuthRecord("list the key carried to "+name, body)
	} else {
		a.netWriteAuthRecord("take the key off "+name+"'s list", body)
	}
}

// netCarryState is Settings › Network's carried keys: each other kakel,
// with this kakel's key files and the keys carried to it.
func (a *app) netCarryState() []NetCarryKakel {
	r := a.net.roster
	if r == nil {
		return nil
	}
	var files []NetLendKey
	for _, k := range a.net.lend.have {
		if k.Here && k.File != "" {
			files = append(files, k)
		}
	}
	var out []NetCarryKakel
	for _, d := range r.Devices {
		if d.ID == a.net.info.Device {
			continue
		}
		k := NetCarryKakel{Device: d.ID, Name: a.netKakelName(d)}
		carried := a.net.keys.auth.Carried[d.ID]
		seen := map[string]bool{}
		for _, f := range files {
			seen[f.Fingerprint] = true
			want, busy := a.net.carry.busy[d.ID+"\x00"+f.Fingerprint]
			k.Keys = append(k.Keys, NetCarryKey{Fingerprint: f.Fingerprint, Type: f.Type, Comment: f.Comment, File: f.File,
				Carried: slices.ContainsFunc(carried, func(c carriedRec) bool { return c.Print == f.Fingerprint }),
				Busy:    busy, Want: want})
		}
		for _, c := range carried {
			if !seen[c.Print] {
				want, busy := a.net.carry.busy[d.ID+"\x00"+c.Print]
				k.Keys = append(k.Keys, NetCarryKey{Fingerprint: c.Print, Type: c.Type, Comment: c.Comment, Carried: true,
					Busy: busy, Want: want})
			}
		}
		out = append(out, k)
	}
	slices.SortFunc(out, func(x, y NetCarryKakel) int { return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)) })
	return out
}

// carriedWords names the keys carried to a kakel, as the remove question
// and the notice after say them.
func carriedWords(keys []carriedRec) string {
	var names []string
	for _, k := range keys {
		n := k.Comment
		if n == "" {
			n = strings.TrimPrefix(k.Type, "ssh-") + " key"
		}
		names = append(names, n+" ("+k.Print+")")
	}
	return strings.Join(names, ", ")
}

// netCarriedGone takes the keys carried to the kakel device, just
// removed and called name, off the list, and tells the user to replace
// them: it may have kept a copy.
func (a *app) netCarriedGone(device, name string) {
	keys := a.net.keys.auth.Carried[device]
	if len(keys) == 0 {
		return
	}
	body := a.net.keys.auth
	carried := map[string][]carriedRec{}
	for k, v := range body.Carried {
		if k != device {
			carried[k] = slices.Clone(v)
		}
	}
	body.Carried = carried
	a.netWriteAuthRecord("take "+name+"'s carried keys off the list", body)
	one := len(keys) == 1
	key, it := "These keys were", "them"
	if one {
		key, it = "This key was", "it"
	}
	a.post(Notice{Title: "Replace the keys " + name + " carried", Kind: NoticeFailed,
		Body: fmt.Sprintf("%s carried to %s: %s. %s may have kept a copy, so replace %s: make a new key, "+
			"put its public key where the old one is (GitHub, your servers), and take the old one off.", key, name, carriedWords(keys), capital(name), it)})
}
