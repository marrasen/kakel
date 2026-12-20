package serve

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// A pasted key is one line of a public key: not two, not a private key,
// not one with options or a certificate, and not nothing.
func TestParseKeyTakesOnePublicKey(t *testing.T) {
	_, line := aKey(t, "marcus@laptop")
	key, comment, err := ParseKey("\n  " + line + "  \n\n")
	if err != nil || comment != "marcus@laptop" || key == nil {
		t.Fatalf("ParseKey = %v, %q, %v", key, comment, err)
	}
	_, other := aKey(t, "")
	for text, want := range map[string]string{
		"":                  "no key",
		line + "\n" + other: "more than one",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nabc": "private key",
		`from="10.0.0.1" ` + line:                  "does not honour",
		"ssh-ed25519 notbase64":                    "cannot be read",
	} {
		if _, _, err := ParseKey(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseKey(%q) = %v, want %q", text, err, want)
		}
	}
}

// Allow adds a key as one line, once, to a file only its owner reads,
// and Disallow takes it off again, leaving every other line as it was.
func TestAllowAndDisallow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conf", AuthFile)
	_, first := aKey(t, "first@one")
	_, second := aKey(t, "")
	name, err := Allow(path, first)
	if err != nil || name != "first@one" {
		t.Fatalf("Allow = %q, %v", name, err)
	}
	if _, err := Allow(path, first); err == nil || !strings.Contains(err.Error(), "already, as first@one") {
		t.Fatalf("allowed twice: %v", err)
	}
	// A comment of the user's own, with no newline at the end.
	raw, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(raw, []byte("# my laptop")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if name, err = Allow(path, second); err != nil || !strings.HasPrefix(name, "SHA256:") {
		t.Fatalf("Allow with no comment = %q, %v", name, err)
	}
	a, err := LoadAllowed(path)
	if err != nil || a.Len() != 2 {
		t.Fatalf("after adding, the file holds %d keys, %v", a.Len(), err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Errorf("the file's mode is %v", fi.Mode().Perm())
		}
	}

	keys := a.Keys()
	if keys[0].Name != "first@one" || keys[0].Type != "ssh-ed25519" {
		t.Fatalf("the keys are %+v", keys)
	}
	gone, err := Disallow(path, keys[0].Fingerprint)
	if err != nil || gone != "first@one" {
		t.Fatalf("Disallow = %q, %v", gone, err)
	}
	raw, _ = os.ReadFile(path)
	if want := "# my laptop\n" + strings.Fields(second)[0] + " " + strings.Fields(second)[1] + "\n"; string(raw) != want {
		t.Fatalf("after taking one off, the file reads %q, want %q", raw, want)
	}
	if _, err := Disallow(path, keys[0].Fingerprint); err == nil {
		t.Fatal("took off a key that was not there")
	}
}

// A key is named by its comment, so People and the file never
// disagree: Rename writes the comment and leaves every other line.
func TestRenameNamesAKeyInTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), AuthFile)
	_, first := aKey(t, "first@one")
	_, second := aKey(t, "second@two")
	if err := os.WriteFile(path, []byte("# mine\n"+first+"\n"+second), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := LoadAllowed(path)
	if err != nil {
		t.Fatal(err)
	}
	keys := a.Keys()
	if err := Rename(path, keys[1].Fingerprint, "  Anna at home "); err != nil {
		t.Fatal(err)
	}
	if err := Rename(path, keys[0].Fingerprint, "two\nlines"); err == nil {
		t.Error("a name of two lines was written")
	}
	if err := Rename(path, "SHA256:nobody", "x"); err == nil {
		t.Error("a key that is not there was named")
	}
	a, err = LoadAllowed(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Names(); len(got) != 2 || got[0] != "first@one" || got[1] != "Anna at home" {
		t.Errorf("the names are %q", got)
	}
	raw, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(raw), "# mine\n"+first+"\n") || strings.HasSuffix(string(raw), "\n") {
		t.Errorf("the other lines changed: %q", raw)
	}
	if err := Rename(path, keys[1].Fingerprint, ""); err != nil {
		t.Fatal(err)
	}
	a, _ = LoadAllowed(path)
	if got := a.Names(); got[1] != keys[1].Fingerprint {
		t.Errorf("with no name, it is named %q", got[1])
	}
}

// A file that would not serve is not added to or rewritten.
func TestABrokenFileIsLeftAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), AuthFile)
	if err := os.WriteFile(path, []byte("ssh-ed25519 cut-in-ha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, line := aKey(t, "x")
	if _, err := Allow(path, line); err == nil {
		t.Fatal("added a key to a file that cannot be read")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "ssh-ed25519 cut-in-ha\n" {
		t.Fatalf("the file became %q", raw)
	}
}

// A server takes a new list of keys from the next connection, and says
// which clients a key no longer listed let in.
func TestSetAllowedChangesWhoGetsIn(t *testing.T) {
	mine, line := aKey(t, "marcus@laptop")
	other, otherLine := aKey(t, "other@desk")
	s := serving(t, line)
	if _, err := connect(t, s, other); err == nil {
		t.Fatal("an unlisted key got in")
	}
	both, err := ParseAllowed([]byte(line+"\n"+otherLine), "the test")
	if err != nil {
		t.Fatal(err)
	}
	s.SetAllowed(both)
	client, err := connect(t, s, other)
	if err != nil {
		t.Fatalf("a key added since could not connect: %v", err)
	}
	defer client.Close()
	waitFor(t, "the client to arrive", func() bool { return len(s.Clients()) == 1 })
	c := s.Clients()[0]
	if !c.AllowedBy(both) {
		t.Fatal("the client is not allowed by the list that let it in")
	}
	justMine, _ := ParseAllowed([]byte(line), "the test")
	if c.AllowedBy(justMine) {
		t.Fatal("the client is allowed by a list without its key")
	}
	if gone := s.SetAllowed(justMine); len(gone) != 1 || gone[0] != c {
		t.Fatalf("taking its key off hung up on %v", gone)
	}
	waitFor(t, "the client to be hung up on", func() bool { return len(s.Clients()) == 0 })
	// One that finished connecting with a key taken off since is not
	// added.
	if _, ok := s.add(&Client{Name: "late", key: c.key}, door{name: "late"}); ok {
		t.Fatal("a client whose key was taken off was added")
	}
	if _, err := connect(t, s, mine); err != nil {
		t.Fatalf("the key still listed could not connect: %v", err)
	}
}

// Rename keeps each line's own ending: a file written on Windows keeps
// its \r\n, and a last line with none gets none.
func TestRenameKeepsLineEndings(t *testing.T) {
	path := filepath.Join(t.TempDir(), AuthFile)
	_, first := aKey(t, "first@one")
	_, second := aKey(t, "second@two")
	body := "# mine\r\n" + first + "\r\n" + second
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := LoadAllowed(path)
	if err != nil {
		t.Fatal(err)
	}
	keys := a.Keys()
	for _, k := range keys {
		if err := Rename(path, k.Fingerprint, "Anna"); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	firstKey := strings.Join(strings.Fields(first)[:2], " ")
	secondKey := strings.Join(strings.Fields(second)[:2], " ")
	want := "# mine\r\n" + firstKey + " Anna\r\n" + secondKey + " Anna"
	if string(raw) != want {
		t.Errorf("written %q, want %q", raw, want)
	}
}

// Plus lists a key in both once, and Picked keeps the keys asked for.
func TestPlusAndPicked(t *testing.T) {
	_, one := aKey(t, "one")
	_, two := aKey(t, "two")
	a, err := ParseAllowed([]byte(one), "a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseAllowed([]byte(one+"\n"+two), "b")
	if err != nil {
		t.Fatal(err)
	}
	both := a.Plus(b)
	if got := both.Names(); len(got) != 2 || got[0] != "one" || got[1] != "two" {
		t.Errorf("Plus named %v", got)
	}
	fp := b.Keys()[1].Fingerprint
	if got := both.Picked(func(f string) bool { return f == fp }).Names(); len(got) != 1 || got[0] != "two" {
		t.Errorf("Picked kept %v", got)
	}
	var none *Allowed
	if none.Picked(func(string) bool { return true }).Len() != 0 || none.Plus(nil).Len() != 0 {
		t.Error("nothing gave keys")
	}
}

// whileSigning is a key that does something as it is asked to sign: the server has said that the key may connect, and
// has not let it in yet.
type whileSigning struct {
	ssh.Signer
	do func()
}

func (w whileSigning) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	w.do()
	return w.Signer.Sign(rand, data)
}

// A caller called something else while it signs in, as once its record comes from the network, is let in by its new
// name. One whose key is taken off meanwhile is not.
func TestAKeyRenamedWhileItSignsInIsLetIn(t *testing.T) {
	key, line := aKey(t, "Kakel 5a3ff085")
	s := serving(t, line)
	renamed, err := ParseAllowed(append(bytes.TrimSpace(ssh.MarshalAuthorizedKey(key.PublicKey())), " robin-desktop\n"...), "the test")
	if err != nil {
		t.Fatal(err)
	}
	client, err := connect(t, s, whileSigning{key, func() { s.SetAllowed(renamed) }})
	if err != nil {
		t.Fatalf("renamed while it signed in, it was refused: %v", err)
	}
	defer client.Close()
	waitFor(t, "the client to arrive", func() bool { return len(s.Clients()) == 1 })
	if got := s.Clients()[0].Name; got != "robin-desktop" {
		t.Errorf("it is in as %q, want its new name", got)
	}
	if late, err := connect(t, s, whileSigning{key, func() { s.SetAllowed(&Allowed{}) }}); err == nil {
		_ = late.Close()
		t.Error("its key was taken off while it signed in, and it got in")
	}
}
