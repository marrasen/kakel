package app

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// A kakel saved and connected before the network, by its address and
// key as today, joins the network as a server. The laptop that saved it
// joins too, and is asked once; after the yes the saved kakel is gone
// from servers.json and its card stands in its place: the same name, the
// same folder, the kept tunnel and the reconnect at start, and the
// window open on it connected again through the network, its tab shown
// again and no new shell made there. The Window Log says what moved.
func TestASavedKakelMovesToItsCardAfterOneYes(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&lockedWriter{w: io.MultiWriter(&logged, testWriter{t})})
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	saved := b.book.Hosts()[0]
	id := machines.ID(saved.ID)
	// As the user keeps it: in a folder, with a tunnel, connected to
	// again as kakel starts.
	must(t, b.settings.EditMachineFolders(func(f *settings.MachineFolders) error {
		at := makeFolders(f, []string{"Home lab"})
		if f.In == nil {
			f.In = map[string]string{}
		}
		f.In[saved.ID] = at
		return nil
	}))
	must(t, b.settings.KeepTunnel(settings.SavedTunnel{Host: saved.Name, HostID: saved.ID, Kind: "local", Listen: "127.0.0.1:2", Target: "x:2"}, 10))
	b.reconnectAtStart()
	must(t, b.keepReconnect())
	if got := b.settings.Reconnect(); !slices.Equal(got, []string{saved.ID}) {
		t.Fatalf("kept to connect again %v", got)
	}
	b.reloadAfterMove()

	l := startNetLaptop(t)
	a.networkAt, b.networkAt = netTemp(t), netTemp(t)
	b.secretsAt = filepath.Join(testhome.Dir(t), "secrets.json")
	vaultKey(t)
	l.joined(t, a, network.RoleServer, b)
	l.joined(t, b, network.RoleAdmin, a)
	q := waitAsk(t, "Move these kakels into your network?", b, a)
	if len(q.Ticks) != 1 || !strings.HasPrefix(q.Ticks[0], "Move "+saved.Name+" to its card") || !q.Ticked[0] {
		t.Fatalf("the offer is %+v", q)
	}
	if hosts := b.book.Hosts(); len(hosts) != 1 {
		t.Fatalf("something moved before the yes: %+v", hosts)
	}
	b.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"yes"}})
	card := machines.NetID(a.net.info.Device)
	waitAll(t, "the kakel moved, and connected again through the network", func() bool {
		return len(b.book.Own()) == 0 && b.machines.Get(card).Window != nil &&
			slices.ContainsFunc(b.st.Panes, func(p Pane) bool { return p.Machine == card && p.Kind == KindTerminal })
	}, a, b)
	if n := b.machines.Name(card); n != saved.Name {
		t.Errorf("the card is called %q, want %q as it was saved", n, saved.Name)
	}
	if d, ok := device(b, "server"); !ok || d.Name != saved.Name {
		t.Errorf("Settings › Network lists the server as %+v", d)
	}
	f := b.settings.MachineFolders()
	if got := folderPath(f, f.In[string(card)]); !slices.Equal(got, []string{"Home lab"}) {
		t.Errorf("the card is in the folder %v, want Home lab", got)
	}
	if tun := b.settings.Tunnels(); len(tun) != 1 || tun[0].HostID != string(card) {
		t.Errorf("the tunnel is kept on %+v, want %s", tun, card)
	}
	if m, err := b.machineNow(saved.Name, string(card)); err != nil || m != card {
		t.Errorf("the kept tunnel's machine is %q, %v", m, err)
	}
	must(t, b.keepReconnect())
	if got := b.settings.Reconnect(); !slices.Equal(got, []string{string(card)}) {
		t.Errorf("kept to connect again %v, want the card", got)
	}
	if slices.ContainsFunc(b.st.Panes, func(p Pane) bool { return p.Machine == id }) {
		t.Errorf("a pane is still on the saved kakel: %+v", b.st.Panes)
	}
	if n := len(a.st.Panes); n != 1 {
		t.Errorf("moving made a shell there: it has %d panes", n)
	}
	raw, err := os.ReadFile(filepath.Join(b.net.m.Dir, hereName))
	must(t, err)
	var here hereFile
	must(t, json.Unmarshal(raw, &here))
	if k := here.Kakels[a.net.info.Device]; k.Name != saved.Name {
		t.Errorf("here.json keeps %+v", here.Kakels)
	}
	waitAll(t, "the Window Log to say it", func() bool { return strings.Contains(loggedNow(&logged), "moved the saved kakel "+saved.Name) }, a, b)
	if line := loggedNow(&logged); !strings.Contains(line, "in Home lab, 1 kept tunnels") {
		t.Errorf("the Window Log says:\n%s", line)
	}
}

// loggedNow is what was logged into buf, read under the log's lock.
func loggedNow(buf *bytes.Buffer) string {
	var out string
	w := log.Writer()
	if lw, ok := w.(*lockedWriter); ok {
		lw.mu.Lock()
		defer lw.mu.Unlock()
	}
	out = buf.String()
	return out
}

// waitAsk waits for the question title on a, running what apps post.
func waitAsk(t *testing.T, title string, a *app, others ...*app) Ask {
	t.Helper()
	var q Ask
	waitAll(t, "the question "+title, func() bool {
		for _, x := range a.st.Asks {
			if x.Title == title {
				q = x
				return true
			}
		}
		return false
	}, append(others, a)...)
	return q
}

// A saved kakel is matched by key and never by name. A portable copy
// carries the host key of the kakel it was made from, so two devices
// give one: the relay code tells them apart, and where nothing does, it
// stays saved, logged. A kakel whose name matches but whose key doesn't
// is not offered, nor is one claiming a host key it can't sign with.
func TestSavedKakelsMatchByKeyAndCode(t *testing.T) {
	a := netApp(t)
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	must(t, err)
	a.book = book
	a.knownWindowsAt = filepath.Join(testhome.Dir(t), "known_windows")
	key := newHostSigner(t)
	other := newHostSigner(t)
	a.net.info.Network, a.net.info.Device = "net", "me"
	devKeys := map[string]ed25519.PublicKey{}
	a.net.roster = &network.Roster{}
	for _, id := range []string{"installed", "portable", "named", "thief"} {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		must(t, err)
		devKeys[id] = pub
		a.net.roster.Devices = append(a.net.roster.Devices, network.Device{ID: id, DeviceKey: pub})
	}
	a.net.names = map[string]string{"installed": "attic", "portable": "attic", "named": "nas", "thief": "attic"}
	claim := func(dev string, host ssh.Signer, code string) netmember.Served {
		t.Helper()
		sig, err := netmember.ServeProof(host, "net", dev, devKeys[dev])
		must(t, err)
		return netmember.Served{ServeKey: line(host.PublicKey()), ServeSig: sig, CodeHash: netmember.CodeHash("net", dev, code)}
	}
	// The thief writes attic's host key and code hash, with a signature
	// of its own key.
	stolen := claim("thief", other, "")
	stolen.ServeKey = line(key.PublicKey())
	served := map[string]netmember.Served{
		"installed": claim("installed", key, "ABCD-EFGH"),
		"portable":  claim("portable", key, "WXYZ-STUV"),
		"named":     claim("named", other, ""),
		"thief":     stolen,
	}
	put := func(h remote.Host, k ssh.PublicKey) machines.ID {
		t.Helper()
		must(t, a.book.Put(h, ""))
		got, _ := a.book.Lookup(h.Name)
		f, err := os.OpenFile(a.knownWindowsAt, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		must(t, err)
		_, err = f.WriteString(knownhosts.Line([]string{serveAddr(got.ServeAddr())}, k) + "\n")
		must(t, err)
		must(t, f.Close())
		return machines.ID(got.ID)
	}
	byCode := put(remote.Host{Name: "attic", Window: true, Address: "https://relay.example.com/k/secret", Code: "ABCD-EFGH"}, key.PublicKey())
	byAddr := put(remote.Host{Name: "attic lan", Window: true, Address: "192.168.1.20", Port: 7422}, key.PublicKey())
	// Called nas, as a device is, with another key.
	put(remote.Host{Name: "nas", Window: true, Address: "192.168.1.30"}, newHostKey(t))

	var logged bytes.Buffer
	log.SetOutput(&lockedWriter{w: &logged})
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	order, to := a.movesIn(served)
	if !slices.Equal(order, []machines.ID{byCode}) || to[byCode] != "installed" {
		t.Fatalf("the moves are %v %v, want only attic, to the installed kakel", order, to)
	}
	if _, ok := to[byAddr]; ok {
		t.Fatalf("attic lan, by address, matched %s", to[byAddr])
	}
	if s := loggedNow(&logged); !strings.Contains(s, "attic lan has the host key of 2 of your computers") {
		t.Errorf("the Window Log says:\n%s", s)
	}

	// With only the thief's claim, nothing is offered: it can't sign
	// with attic's key.
	order, to = a.movesIn(map[string]netmember.Served{"thief": stolen})
	if len(order) != 0 || len(to) != 0 {
		t.Fatalf("the thief's claim is offered: %v %v", order, to)
	}
	// Nor with attic's own signature copied: it was made for attic.
	copied := served["installed"]
	order, _ = a.movesIn(map[string]netmember.Served{"thief": copied})
	if len(order) != 0 {
		t.Fatalf("a copied signature is offered: %v", order)
	}
	// The real one alone is.
	order, to = a.movesIn(map[string]netmember.Served{"installed": served["installed"]})
	if len(order) != 2 || to[byCode] != "installed" || to[byAddr] != "installed" {
		t.Fatalf("the real claim moves %v %v, want attic and attic lan to the installed kakel", order, to)
	}
}

// line is k as an authorized_keys line.
func line(k ssh.PublicKey) string { return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) }

// newHostSigner is a new ed25519 host key.
func newHostSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	s, err := ssh.NewSignerFromKey(priv)
	must(t, err)
	return s
}

// newHostKey is a new ed25519 host key's public half.
func newHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	k, err := ssh.NewPublicKey(pub)
	must(t, err)
	return k
}

// Nothing moves without the yes: Not Now leaves the saved kakel as it
// was, and it is not asked again while kakel runs.
func TestNotNowMovesNothing(t *testing.T) {
	a, b, keyFile := ownApps(t)
	connectOwn(t, a, b, keyFile, 1)
	saved := b.book.Hosts()[0]
	l := startNetLaptop(t)
	a.networkAt, b.networkAt = netTemp(t), netTemp(t)
	b.secretsAt = filepath.Join(testhome.Dir(t), "secrets.json")
	vaultKey(t)
	l.joined(t, a, network.RoleServer, b)
	l.joined(t, b, network.RoleAdmin, a)
	q := waitAsk(t, "Move these kakels into your network?", b, a)
	b.handle(AskAnswered{ID: q.ID, Yes: false})
	b.netReadShared()
	waitAll(t, "another read", func() bool { return !b.netsh.reading }, a, b)
	if hosts := b.book.Hosts(); len(hosts) != 1 || hosts[0].ID != saved.ID {
		t.Fatalf("Not Now moved it: %+v", hosts)
	}
	if b.machines.Get(machines.ID(saved.ID)).Window == nil {
		t.Fatal("Not Now disconnected it")
	}
	if slices.ContainsFunc(b.st.Asks, func(q Ask) bool { return q.Title == "Move these kakels into your network?" }) {
		t.Fatal("asked again")
	}
}

// vaultKey puts a key where the secrets look first, so an admin kakel's
// join can make its vault on it.
func vaultKey(t *testing.T) {
	t.Helper()
	home, err := os.UserHomeDir()
	must(t, err)
	writeKey(t, filepath.Join(home, ".ssh", "id_ed25519"))
}

// A portable copy and the kakel installed on the same computer keep
// their files in two folders, so they join as two kakels, with two
// device keys, though the copy carries the installed one's host key.
// Each device record tells how it was reached before, and the relay code
// tells the two apart: a saved kakel moves to the portable copy's card
// only when its code is the copy's.
func TestAPortableCopyAndTheInstalledKakelJoinAsTwo(t *testing.T) {
	l := startNetLaptop(t)
	installed, portable, desk := netApp(t), netApp(t), netApp(t)
	keys := testhome.Dir(t)
	for i, x := range []*app{installed, portable} {
		dir := testhome.Dir(t)
		x.serving.hostKey, x.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
		if i == 0 {
			_, err := serve.HostKey(x.serving.hostKey)
			must(t, err)
			raw, err := os.ReadFile(x.serving.hostKey)
			must(t, err)
			must(t, os.WriteFile(filepath.Join(keys, "host_key"), raw, 0o600))
		} else {
			// Make Portable carries the host key.
			raw, err := os.ReadFile(filepath.Join(keys, "host_key"))
			must(t, err)
			must(t, os.WriteFile(x.serving.hostKey, raw, 0o600))
		}
	}
	_, _, err := installed.keepRelayCode(relay.NewCode(), relay.NewToken())
	must(t, err)
	code, _, err := portable.keepRelayCode(relay.NewCode(), relay.NewToken())
	must(t, err)
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	must(t, err)
	desk.book, desk.settings = book, mustSettings(t)
	desk.knownWindowsAt = filepath.Join(testhome.Dir(t), "known_windows")
	must(t, desk.book.Put(remote.Host{Name: "attic", Window: true, Address: "https://relay.example.com/k/secret", Code: code}, ""))
	attic, _ := desk.book.Lookup("attic")
	pub, err := serve.HostKey(portable.serving.hostKey)
	must(t, err)
	must(t, os.WriteFile(desk.knownWindowsAt, []byte(knownhosts.Line([]string{serveAddr(attic.ServeAddr())}, pub.PublicKey())+"\n"), 0o600))

	l.joined(t, installed, network.RoleServer)
	l.joined(t, portable, network.RoleServer, installed)
	vaultKey(t)
	desk.secretsAt = filepath.Join(testhome.Dir(t), "secrets.json")
	l.joined(t, desk, network.RoleAdmin, installed, portable)
	if installed.net.info.Device == portable.net.info.Device {
		t.Fatal("the portable copy joined as the installed kakel")
	}
	var served map[string]netmember.Served
	waitAll(t, "both records to say how each was reached", func() bool {
		desk.netReadShared()
		served = desk.net.m.Served()
		return served[installed.net.info.Device].CodeHash != "" && served[portable.net.info.Device].CodeHash != ""
	}, installed, portable, desk)
	if served[installed.net.info.Device].ServeKey != served[portable.net.info.Device].ServeKey {
		t.Fatalf("the two give different host keys: %+v", served)
	}
	order, to := desk.movesIn(served)
	if len(order) != 1 || to[order[0]] != portable.net.info.Device {
		t.Fatalf("attic moves to %v, want the portable copy %s", to, portable.net.info.Device)
	}
}

// The remove question names a kakel by the name it kept from being
// saved here, as its card does, before its own.
func TestRemovingNamesAKakelByTheNameItKept(t *testing.T) {
	a := netApp(t)
	d := network.Device{ID: "dev", Role: network.RoleServer}
	a.net.names = map[string]string{"dev": "server-1"}
	if got := a.netKakelName(d); got != "server-1" {
		t.Fatalf("named %q, want its own name", got)
	}
	a.netsh.here.Kakels = map[string]hereKakel{"dev": {Name: "attic"}}
	if got := a.netKakelName(d); got != "attic" {
		t.Fatalf("named %q, want the name it kept here", got)
	}
}
