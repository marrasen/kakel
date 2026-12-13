package remote

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/sshtest"
)

// sftpOn is an SFTP client on a server whose home folder is home.
func sftpOn(t *testing.T, home string) *sftp.Client {
	t.Helper()
	a, b := net.Pipe()
	srv, err := sftp.NewServer(b, sftp.WithServerWorkingDirectory(home))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	c, err := sftp.NewClientPipe(a, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(); _ = srv.Close() })
	return c
}

// withBlock is b.WithBlock(old), which must not fail.
func withBlock(t *testing.T, b AuthBlock, old []byte) []byte {
	t.Helper()
	got, err := b.WithBlock(old)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

var block = AuthBlock{Network: "n1", Name: "Home", Lines: []string{
	"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOqYLvL0QOBpn1xRmq7qhP9qWnYCi1l8k6s3oBzVbJ9d kakel:laptop",
}}

// The block goes at the end of a file that has none, and lines of the
// user's around it are kept byte for byte.
func TestTheBlockKeepsTheUsersLines(t *testing.T) {
	own := "# mine\r\nssh-rsa AAAA mine@old\r\n"
	got := string(withBlock(t, block, []byte(own)))
	if !strings.HasPrefix(got, own) {
		t.Fatalf("the user's lines changed:\n%q", got)
	}
	if !strings.Contains(got, block.Lines[0]+"\r\n") {
		t.Fatalf("the block's lines don't take the file's line ends:\n%q", got)
	}
	// Written again: the same file.
	if again := string(withBlock(t, block, []byte(got))); again != got {
		t.Fatalf("written twice it changed:\n%q\n%q", got, again)
	}
	// The user adds a line after it; a new block keeps it.
	after := got + "ssh-ed25519 AAAA mine@new\r\n"
	two := block
	two.Lines = append([]string{"ssh-ed25519 AAAAother kakel:desktop"}, block.Lines...)
	next := string(withBlock(t, two, []byte(after)))
	if !strings.HasPrefix(next, own) || !strings.HasSuffix(next, "mine@new\r\n") || !strings.Contains(next, "kakel:desktop") {
		t.Fatalf("a new block:\n%q", next)
	}
	// No lines: the block goes, and the user's lines stay.
	none := AuthBlock{Network: "n1"}
	if left := string(withBlock(t, none, []byte(next))); left != own+"ssh-ed25519 AAAA mine@new\r\n" {
		t.Fatalf("without lines, left %q", left)
	}
	// Another network's block is left alone.
	other := AuthBlock{Network: "n2", Lines: []string{"ssh-ed25519 AAAAx kakel:far"}}
	both := withBlock(t, other, []byte(got))
	if !strings.Contains(string(both), block.Lines[0]) || !strings.Contains(string(both), "kakel:far") {
		t.Fatalf("two networks:\n%q", both)
	}
}

// Over SFTP the block lands in ~/.ssh/authorized_keys, made private
// where there was none, and a second write that changes nothing writes
// nothing.
func TestTheBlockIsWrittenOverSFTP(t *testing.T) {
	home := t.TempDir()
	c := sftpOn(t, home)
	changed, note, err := WriteAuthorizedKeys(c, block)
	if err != nil || note != "" || len(changed) != 1 {
		t.Fatalf("first write: %v %q %v", changed, note, err)
	}
	file := filepath.Join(home, ".ssh", "authorized_keys")
	raw, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(raw), block.Lines[0]) {
		t.Fatalf("authorized_keys holds %q, %v", raw, err)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
		t.Errorf("authorized_keys is %v, want 0600", fi.Mode().Perm())
	}
	if left, _ := filepath.Glob(file + ".kakel-*"); len(left) > 0 {
		t.Errorf("the file written beside it is left: %v", left)
	}
	changed, _, err = WriteAuthorizedKeys(c, block)
	if err != nil || len(changed) != 0 {
		t.Fatalf("second write changed %v, %v", changed, err)
	}
	// A kakel removed: its line goes.
	changed, _, err = WriteAuthorizedKeys(c, AuthBlock{Network: "n1"})
	raw, _ = os.ReadFile(file)
	if err != nil || len(changed) != 1 || strings.Contains(string(raw), "kakel:laptop") {
		t.Fatalf("after removing: %v %v %q", changed, err, raw)
	}
}

// A machine shared with your kakels is offered this kakel's device key
// before any other, and one that takes it signs in with no other.
func TestTheDeviceKeyIsOfferedFirst(t *testing.T) {
	s := sshtest.New(t)
	path := sshtest.WriteKey(t)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	device, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	s.Accept(ssh.FingerprintSHA256(device.PublicKey()))
	cfg := keyConfig(t, s, path)
	cfg.First = device
	c, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = c.Close()
	got := s.Offered()
	if len(got) != 1 || got[0] != ssh.FingerprintSHA256(device.PublicKey()) {
		t.Fatalf("offered %v, want the device key alone", got)
	}
}

// An end line with spaces around it still ends the block. A start line
// with no end line after it is refused, and the user's lines after it
// are not lost.
func TestABlockWithNoEndIsLeftAlone(t *testing.T) {
	own := "ssh-rsa AAAA mine@old\n"
	written := string(withBlock(t, block, []byte(own)))
	spaced := strings.Replace(written, block.end(), "  "+block.end()+" \t", 1) + "ssh-ed25519 AAAA mine@after\n"
	got := string(withBlock(t, AuthBlock{Network: "n1"}, []byte(spaced)))
	if got != own+"ssh-ed25519 AAAA mine@after\n" {
		t.Fatalf("with spaces around the end line, left %q", got)
	}
	cut := strings.Replace(written, block.end()+"\n", "", 1) + "ssh-ed25519 AAAA mine@after\n"
	if _, err := block.WithBlock([]byte(cut)); !errors.Is(err, ErrNoBlockEnd) {
		t.Fatalf("with no end line, err = %v, want ErrNoBlockEnd", err)
	}
	home := t.TempDir()
	file := filepath.Join(home, ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(cut), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteAuthorizedKeys(sftpOn(t, home), AuthBlock{Network: "n1"}); !errors.Is(err, ErrNoBlockEnd) {
		t.Fatalf("over SFTP, err = %v, want ErrNoBlockEnd", err)
	}
	if raw, _ := os.ReadFile(file); string(raw) != cut {
		t.Fatalf("the file changed:\n%q", raw)
	}
}

// A file larger than kakel reads is left as it is, not written back cut
// short.
func TestALargeFileIsLeftAlone(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("ssh-ed25519 AAAA mine@a-long-line-to-fill-the-file\n", mostAuthKeys/40)
	if err := os.WriteFile(file, []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteAuthorizedKeys(sftpOn(t, home), block); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("err = %v, want one saying it is too large", err)
	}
	if raw, _ := os.ReadFile(file); string(raw) != big {
		t.Fatalf("the file changed: %d bytes, had %d", len(raw), len(big))
	}
}

// Two kakels writing at once never leave the machine without its
// authorized_keys, and the user's lines are always there.
func TestTwoWritersAtOnceKeepTheFile(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	own := "ssh-rsa AAAA mine@old\n"
	if err := os.WriteFile(file, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	c1, c2 := sftpOn(t, home), sftpOn(t, home)
	for round := range 30 {
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, c := range []*sftp.Client{c1, c2} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				b := block
				b.Lines = []string{fmt.Sprintf("ssh-ed25519 AAAA%d%d kakel:writer", round, i)}
				_, _, errs[i] = WriteAuthorizedKeys(c, b)
			}()
		}
		wg.Wait()
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("round %d: authorized_keys is gone: %v (writers said %v)", round, err, errs)
		}
		if !strings.HasPrefix(string(raw), own) {
			t.Fatalf("round %d: the user's lines are lost:\n%q", round, raw)
		}
		if strings.Count(string(raw), "kakel:writer") != 1 {
			t.Fatalf("round %d: want one block line:\n%q", round, raw)
		}
	}
	if left, _ := filepath.Glob(file + ".kakel-*"); len(left) > 0 {
		t.Errorf("files written beside it are left: %v", left)
	}
}

// A link is written through, to the file it names; a Windows machine's
// file is written in place, so it keeps its permissions, and a Unix
// machine's is replaced whole.
func TestLinksAndInPlace(t *testing.T) {
	home := t.TempDir()
	c := sftpOn(t, home)
	real := filepath.Join(home, "keys-real")
	if err := os.WriteFile(real, []byte("ssh-rsa AAAA mine@old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "authorized_keys")
	if err := os.Symlink("keys-real", link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if _, err := writeBlock(c, link, block, false); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was written over: %v %v", fi, err)
	}
	if raw, _ := os.ReadFile(real); !strings.Contains(string(raw), "kakel:laptop") || !strings.HasPrefix(string(raw), "ssh-rsa AAAA mine@old\n") {
		t.Fatalf("the file linked to holds %q", raw)
	}
	before, _ := os.Stat(real)
	if _, err := writeBlock(c, real, AuthBlock{Network: "n1"}, true); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(real)
	if !os.SameFile(before, after) {
		t.Fatal("written in place, the file was replaced")
	}
	if raw, _ := os.ReadFile(real); string(raw) != "ssh-rsa AAAA mine@old\n" {
		t.Fatalf("in place, left %q", raw)
	}
	if _, err := writeBlock(c, real, block, false); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.Stat(real); os.SameFile(after, again) {
		t.Fatal("on Unix, the file was not replaced whole")
	}
}
