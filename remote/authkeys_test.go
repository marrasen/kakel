package remote

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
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

var block = AuthBlock{Network: "n1", Name: "Home", Lines: []string{
	"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOqYLvL0QOBpn1xRmq7qhP9qWnYCi1l8k6s3oBzVbJ9d kakel:laptop",
}}

// The block goes at the end of a file that has none, and lines of the
// user's around it are kept byte for byte.
func TestTheBlockKeepsTheUsersLines(t *testing.T) {
	own := "# mine\r\nssh-rsa AAAA mine@old\r\n"
	got := string(block.WithBlock([]byte(own)))
	if !strings.HasPrefix(got, own) {
		t.Fatalf("the user's lines changed:\n%q", got)
	}
	if !strings.Contains(got, block.Lines[0]+"\r\n") {
		t.Fatalf("the block's lines don't take the file's line ends:\n%q", got)
	}
	// Written again: the same file.
	if again := string(block.WithBlock([]byte(got))); again != got {
		t.Fatalf("written twice it changed:\n%q\n%q", got, again)
	}
	// The user adds a line after it; a new block keeps it.
	after := got + "ssh-ed25519 AAAA mine@new\r\n"
	two := block
	two.Lines = append([]string{"ssh-ed25519 AAAAother kakel:desktop"}, block.Lines...)
	next := string(two.WithBlock([]byte(after)))
	if !strings.HasPrefix(next, own) || !strings.HasSuffix(next, "mine@new\r\n") || !strings.Contains(next, "kakel:desktop") {
		t.Fatalf("a new block:\n%q", next)
	}
	// No lines: the block goes, and the user's lines stay.
	none := AuthBlock{Network: "n1"}
	if left := string(none.WithBlock([]byte(next))); left != own+"ssh-ed25519 AAAA mine@new\r\n" {
		t.Fatalf("without lines, left %q", left)
	}
	// Another network's block is left alone.
	other := AuthBlock{Network: "n2", Lines: []string{"ssh-ed25519 AAAAx kakel:far"}}
	both := other.WithBlock([]byte(got))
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
	if _, err := os.Stat(file + ".kakel-new"); !os.IsNotExist(err) {
		t.Errorf("the file written beside it is left: %v", err)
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
