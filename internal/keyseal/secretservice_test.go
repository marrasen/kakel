//go:build linux

package keyseal

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"

	"github.com/marrasen/kakel/internal/sealbox"
)

// fakeKeyring is a Secret Service with one collection, on a session bus of the
// test's own. The entries are in items, by ID. Lost, it has none of them. The
// bus calls it on goroutines of its own, beside the test's: mu guards items and
// lost.
type fakeKeyring struct {
	conn  *dbus.Conn
	mu    sync.Mutex
	items map[string][]byte
	lost  bool
}

// key is what the keyring holds for id, nil for nothing, and count how many
// keys it holds.
func (s *fakeKeyring) key(id string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.items[id]
}

func (s *fakeKeyring) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items)
}

// loses has the keyring lose every key.
func (s *fakeKeyring) loses() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lost = true
}

func itemAt(id string) dbus.ObjectPath {
	return dbus.ObjectPath("/item/" + strings.ReplaceAll(id, "-", "_"))
}

func (s *fakeKeyring) OpenSession(string, dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	return dbus.MakeVariant(""), "/session", nil
}

func (s *fakeKeyring) SearchItems(at map[string]string) ([]dbus.ObjectPath, []dbus.ObjectPath, *dbus.Error) {
	id := at["kakel-network-key"]
	s.mu.Lock()
	_, ok := s.items[id]
	ok = ok && !s.lost
	s.mu.Unlock()
	if ok {
		return []dbus.ObjectPath{itemAt(id)}, nil, nil
	}
	return nil, nil, nil
}

func (s *fakeKeyring) ReadAlias(string) (dbus.ObjectPath, *dbus.Error) { return "/coll", nil }

func (s *fakeKeyring) Unlock(x []dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	return x, "/", nil
}

// put has the keyring hold key for id.
func (s *fakeKeyring) put(id string, key []byte) {
	s.mu.Lock()
	s.items[id] = key
	s.mu.Unlock()
	_ = s.conn.Export(&fakeItem{s, id}, itemAt(id), ssItem)
}

type fakeCollection struct{ s *fakeKeyring }

func (c fakeCollection) CreateItem(props map[string]dbus.Variant, sec ssSecret, _ bool) (dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	id := props[ssItem+".Attributes"].Value().(map[string]string)["kakel-network-key"]
	c.s.put(id, sec.Value)
	return itemAt(id), "/", nil
}

type fakeItem struct {
	s  *fakeKeyring
	id string
}

func (i *fakeItem) GetSecret(sess dbus.ObjectPath) (ssSecret, *dbus.Error) {
	return ssSecret{Session: sess, Parameters: []byte{}, Value: i.s.key(i.id)}, nil
}

func (i *fakeItem) Delete() (dbus.ObjectPath, *dbus.Error) {
	i.s.mu.Lock()
	delete(i.s.items, i.id)
	i.s.mu.Unlock()
	return "/", nil
}

// withFakeKeyring has kakel seal with a fakeKeyring until the test ends.
func withFakeKeyring(t *testing.T) *fakeKeyring {
	t.Helper()
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address", "--address=unix:path="+filepath.Join(t.TempDir(), "bus"))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr, _ := bufio.NewReader(out).ReadString('\n')
	addr = strings.TrimSpace(addr)
	c, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	s := &fakeKeyring{conn: c, items: map[string][]byte{}}
	_ = c.Export(s, ssPath, ssService)
	_ = c.Export(fakeCollection{s}, "/coll", ssCollection)
	if _, err := c.RequestName(ssName, 0); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	was := Off
	Off = false
	t.Cleanup(func() { Off = was })
	return s
}

// reads fails unless the secret at path opens as want, sealed as how.
func reads(t *testing.T, path, id, want string, how How) {
	t.Helper()
	if b, got, err := Read(path, id); err != nil || string(b) != want || got != how {
		t.Errorf("it holds %q, kept as %v (%v), not %q as %v", b, got, err, want, how)
	}
}

// A secret sealed with a key in the keyring opens, is replaced, and stays whole
// when the disk is full. So does one that an older kakel wrote, and one that was
// in a plain file before.
func TestAKeyInTheKeyringKeepsTheSecret(t *testing.T) {
	s := withFakeKeyring(t)
	at := func(n string) string { return filepath.Join(t.TempDir(), n) }
	replaces := func(path, id, with string) {
		t.Helper()
		if how, err := Replace(path, id, []byte(with)); err != nil || how != Keyring {
			t.Errorf("Replace: %v, %v", how, err)
		}
		reads(t, path, id, with, Keyring)
	}
	fails := func(path, id, stays string, how How) {
		t.Helper()
		was := replaceFile
		replaceFile = func(string, []byte, fs.FileMode) error { return errors.New("no space left on device") }
		defer func() { replaceFile = was }()
		if _, err := Replace(path, id, []byte("x")); err == nil {
			t.Error("no error on a full disk")
		}
		reads(t, path, id, stays, how)
	}
	old, key := at("old"), make([]byte, 32)
	key[3] = 7
	s.put("id-old", key)
	nonce, box, err := sealbox.Seal(key, []byte("old secret"), []byte("id-old"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"seal": "keyring", "data": box, "nonce": nonce})
	if err := os.WriteFile(old, body, 0o600); err != nil {
		t.Fatal(err)
	}
	reads(t, old, "id-old", "old secret", Keyring)
	replaces(old, "id-old", "new")
	fails(old, "id-old", "new", Keyring)

	plain := at("plain")
	if err := os.WriteFile(plain, []byte(`{"seal":"plain","data":"b2xk"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	reads(t, plain, "id-plain", "old", Plain)
	fails(plain, "id-plain", "old", Plain)
	if len(s.key("id-plain")) != 0 {
		t.Error("a key is left in the keyring")
	}
	replaces(plain, "id-plain", "y")
	// With sealing turned off later it opens still.
	Off = true
	reads(t, plain, "id-plain", "y", Keyring)
}

// A keyring that has the key no more is told apart from a damaged file.
func TestAKeyTheKeyringLostIsSaid(t *testing.T) {
	s := withFakeKeyring(t)
	path := filepath.Join(t.TempDir(), "keys")
	if how, err := Write(path, "id", []byte("f")); err != nil || how != Keyring {
		t.Fatal(how, err)
	}
	s.loses()
	_, _, err := Read(path, "id")
	if _, ok := errors.AsType[*KeyringError](err); !ok {
		t.Errorf("it says %v", err)
	}
}

// A second file sealed under the same id, as of the same network recovered once
// more after its folder was set aside, leaves the first one's key alone: also
// when it is replaced, and when it is removed.
func TestASecondFileLeavesTheFirstOnesKey(t *testing.T) {
	s := withFakeKeyring(t)
	first, second := filepath.Join(t.TempDir(), "keys"), filepath.Join(t.TempDir(), "keys")
	for path, secret := range map[string]string{first: "the first", second: "the second"} {
		if how, err := Write(path, "id", []byte(secret)); err != nil || how != Keyring {
			t.Fatal(how, err)
		}
	}
	reads(t, first, "id", "the first", Keyring)
	reads(t, second, "id", "the second", Keyring)
	if _, err := Replace(second, "id", []byte("another")); err != nil {
		t.Fatal(err)
	}
	reads(t, second, "id", "another", Keyring)
	if err := Remove(second, "id"); err != nil {
		t.Fatal(err)
	}
	reads(t, first, "id", "the first", Keyring)
	if n := s.count(); n != 1 {
		t.Errorf("the keyring has %d keys left, for one file", n)
	}
}

// A bus that isn't there, as on a server with no desktop, keeps the keys in a
// plain file, and says so in one plain sentence: no D-Bus words.
func TestNoKeyringIsSaidPlainly(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "no-bus"))
	var said strings.Builder
	was := log.Writer()
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(was) })
	wasOff := Off
	Off = false
	t.Cleanup(func() { Off = wasOff })
	noStoreSaid.Store(false)
	// Said once a run, however many keys are kept.
	for _, name := range []string{"keys", "more"} {
		if how, err := Write(filepath.Join(t.TempDir(), name), "id", []byte("f")); err != nil || how != Plain {
			t.Fatal(how, err)
		}
	}
	const line = "No system keyring answered, so kakel keeps its keys in a file only you can read."
	if got := said.String(); strings.Count(got, line) != 1 || strings.Contains(got, "dial") || strings.Contains(got, "no-bus") {
		t.Errorf("it said %q", got)
	}
}
