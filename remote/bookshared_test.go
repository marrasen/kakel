package remote

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/sshtest"
)

// fakeShared records what the Book hands it.
type fakeShared struct {
	put, removed []Host
	fail         error
}

func (f *fakeShared) PutShared(h Host) error {
	if f.fail != nil {
		return f.fail
	}
	f.put = append(f.put, h)
	return nil
}

func (f *fakeShared) RemoveShared(h Host) error {
	if f.fail != nil {
		return f.fail
	}
	f.removed = append(f.removed, h)
	return nil
}

// A shared machine stands in the book beside the file's, is found by
// name and ID, routes, and is changed through its writer, never in
// servers.json.
func TestSharedMachinesStandBesideTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), BookFile)
	b, err := LoadBook(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Put(Host{Name: "web", Address: "web.example"}, ""); err != nil {
		t.Fatal(err)
	}
	w := &fakeShared{}
	b.SetShared([]Host{
		{ID: SharedPrefix + "j", Name: "jump", Address: "jump.example"},
		{ID: SharedPrefix + "p", Name: "picard", Address: "picard.example", Via: SharedPrefix + "j"},
		{ID: SharedPrefix + "n", Name: "nas", Address: "nas.lan", Via: KakelViaPrefix + "dev1"},
	}, w)
	if got := b.Names(); len(got) != 4 || got[0] != "jump" || got[3] != "web" {
		t.Errorf("the names are %v, want all four by name", got)
	}
	if h, ok := b.Lookup("PICARD"); !ok || h.ID != SharedPrefix+"p" {
		t.Errorf("Lookup picard = %+v, %v", h, ok)
	}
	if name, ok := b.NameOf(SharedPrefix + "p"); !ok || name != "picard" {
		t.Errorf("NameOf = %q, %v", name, ok)
	}
	route, err := b.RouteID(SharedPrefix + "p")
	if err != nil || len(route) != 2 || route[0].Name != "jump" {
		t.Errorf("the route to picard is %+v, %v", route, err)
	}
	route, err = b.RouteID(SharedPrefix + "n")
	if err != nil || len(route) != 2 || route[0].ID != KakelViaPrefix+"dev1" || !route[0].Window {
		t.Errorf("the route to nas is %+v, %v; want through the kakel, as a window", route, err)
	}

	// Renamed: through the writer, and the file never names it.
	if err := b.Put(Host{Name: "picard2", Address: "picard.example", Via: SharedPrefix + "j"}, "picard"); err != nil {
		t.Fatal(err)
	}
	if len(w.put) != 1 || w.put[0].ID != SharedPrefix+"p" || w.put[0].Name != "picard2" {
		t.Errorf("the writer got %+v", w.put)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("picard")) || bytes.Contains(raw, []byte(SharedPrefix)) {
		t.Errorf("servers.json names a shared machine:\n%s", raw)
	}

	// A shared machine is reached only through a shared one or a kakel.
	if err := b.Put(Host{Name: "picard2", Address: "picard.example", Via: b.Own()[0].ID}, "picard2"); err == nil {
		t.Error("a shared machine was saved going through one kept on this computer only")
	}
	// One of this kakel's own never goes through a shared one.
	if err := b.Put(Host{Name: "db", Address: "db.example", Via: SharedPrefix + "j"}, ""); err == nil {
		t.Error("a machine of this kakel's own was saved going through a shared one")
	}
	// No two machines share a name across both.
	if err := b.Put(Host{Name: "Jump", Address: "x.example"}, ""); err == nil {
		t.Error("a machine was saved under a shared one's name")
	}
	// What a shared machine goes through has to stay.
	if err := b.RemoveID(SharedPrefix + "j"); err == nil {
		t.Error("jump was removed while picard goes through it")
	}
	if err := b.RemoveID(SharedPrefix + "n"); err != nil || len(w.removed) != 1 {
		t.Errorf("removing nas: %v, the writer got %+v", err, w.removed)
	}
	// A writer that fails leaves the book as it was.
	w.fail = errors.New("no")
	if err := b.Put(Host{Name: "picard3", Address: "picard.example", Via: SharedPrefix + "j"}, "picard2"); err == nil {
		t.Error("a failed write was taken")
	}
	if _, ok := b.Lookup("picard2"); !ok {
		t.Error("a failed write changed the book")
	}
	// Leaving the network takes them all away.
	b.SetShared(nil, nil)
	if got := b.Names(); len(got) != 1 {
		t.Errorf("after leaving the names are %v", got)
	}
}

// fakeKeys are host keys kept for all.
type fakeKeys struct {
	known   map[string][]ssh.PublicKey
	learned []ssh.PublicKey
}

func (k *fakeKeys) Known(host string) []ssh.PublicKey { return k.known[host] }
func (k *fakeKeys) Learned(host string, key ssh.PublicKey) {
	k.learned = append(k.learned, key)
}

func newHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// A key the user's kakels know is taken with no question; another key
// of its type is refused, with no question; a new one goes to the usual
// check, and is kept for all once it passes.
func TestSharedHostKeysAreCheckedFirst(t *testing.T) {
	known, other, fresh := newHostKey(t), newHostKey(t), newHostKey(t)
	keys := &fakeKeys{known: map[string][]ssh.PublicKey{"picard:22": {known}}}
	asked := 0
	local := func(string, net.Addr, ssh.PublicKey) error { asked++; return nil }
	check := sharedCheck(keys, local)
	if err := check("picard:22", nil, known); err != nil || asked != 0 {
		t.Errorf("the known key: %v, asked %d times", err, asked)
	}
	err := check("picard:22", nil, other)
	if !errors.Is(err, ErrSharedKeyChanged) || asked != 0 {
		t.Errorf("a changed key: %v, asked %d times; want refused, unasked", err, asked)
	}
	// A key of a type the kakels know none of is refused too, or a man in
	// the middle would only need to offer another type.
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ssh.NewPublicKey(&ec.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := check("picard:22", nil, ecKey); !errors.Is(err, ErrSharedKeyChanged) || asked != 0 {
		t.Errorf("a key of another type: %v, asked %d times; want refused, unasked", err, asked)
	}
	if err := check("web:22", nil, fresh); err != nil || asked != 1 || len(keys.learned) != 1 {
		t.Errorf("a new host: %v, asked %d, learned %d", err, asked, len(keys.learned))
	}
	refuse := sharedCheck(keys, func(string, net.Addr, ssh.PublicKey) error { return ErrHostKeyRefused })
	if err := refuse("db:22", nil, fresh); err == nil || len(keys.learned) != 1 {
		t.Errorf("a key the user refused: %v, learned %d", err, len(keys.learned))
	}
}

// aSigner is a new host key of the given kind: "ecdsa" or "rsa".
func aSigner(t *testing.T, kind string) ssh.Signer {
	t.Helper()
	var key any
	var err error
	switch kind {
	case "ecdsa":
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case "rsa":
		key, err = rsa.GenerateKey(rand.Reader, 2048)
	}
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A server with two host keys, ECDSA and Ed25519, opens with no question
// on a kakel that knows only its Ed25519 key from another, though
// x/crypto asks for ECDSA first. One that presents no key the kakels know
// is refused, with no question, whatever its type.
func TestSharedHostKeysPickTheKnownType(t *testing.T) {
	ec := aSigner(t, "ecdsa")
	s := sshtest.NewWithKeys(t, ec)
	host, port := s.Host()
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	connect := func(known ...ssh.PublicKey) (*testAsk, error) {
		t.Helper()
		ask := newTestAsk()
		cfg := checkedConfig(t, s, filepath.Join(t.TempDir(), "known_hosts"))
		cfg.Ask = ask
		cfg.SharedKeys = &fakeKeys{known: map[string][]ssh.PublicKey{addr: known}}
		c, err := Connect(t.Context(), cfg)
		if err == nil {
			_ = c.Close()
		}
		return ask, err
	}

	ask, err := connect(s.HostKey())
	if err != nil {
		t.Fatalf("with its Ed25519 key known: %v", err)
	}
	if _, _, keys := ask.asked(); len(keys) != 0 {
		t.Errorf("asked about %+v; the kakels know its key", keys)
	}
	ask, err = connect(ec.PublicKey())
	if err != nil {
		t.Fatalf("with its ECDSA key known: %v", err)
	}
	if _, _, keys := ask.asked(); len(keys) != 0 {
		t.Errorf("asked about %+v; the kakels know its key", keys)
	}

	// Another ECDSA key known: it presents its own, and is refused.
	ask, err = connect(aSigner(t, "ecdsa").PublicKey())
	if !errors.Is(err, ErrSharedKeyChanged) {
		t.Errorf("another ECDSA key known: %v, want refused as changed", err)
	}
	if _, _, keys := ask.asked(); len(keys) != 0 {
		t.Errorf("asked about %+v; a changed key is refused unasked", keys)
	}
	// Only an RSA key known, and it has none: refused, unasked.
	ask, err = connect(aSigner(t, "rsa").PublicKey())
	if !errors.Is(err, ErrSharedKeyChanged) {
		t.Errorf("an RSA key known: %v, want refused as changed", err)
	}
	if _, _, keys := ask.asked(); len(keys) != 0 {
		t.Errorf("asked about %+v; a changed key is refused unasked", keys)
	}
}
