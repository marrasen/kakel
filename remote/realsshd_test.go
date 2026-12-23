//go:build !windows

package remote

import (
	"bytes"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// sshdPath is OpenSSH's server, where it is installed.
const sshdPath = "/usr/sbin/sshd"

// realSSHD starts OpenSSH's own sshd as this user, on a loopback port, taking
// only accept and hanging up after tries refused, and stops it when the test
// ends. It reads nothing of the user's: its host key, its authorized keys and
// its config are the test's own, and no session is opened on it.
func realSSHD(t *testing.T, tries int, accept ssh.PublicKey) (port int, hostKey ssh.PublicKey) {
	t.Helper()
	if _, err := os.Stat(sshdPath); err != nil {
		t.Skip("no OpenSSH sshd here")
	}
	if testing.Short() {
		t.Skip("starts OpenSSH's sshd")
	}
	dir := t.TempDir()
	host, priv := newSigner(t)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	hostFile := write("host", pem.EncodeToMemory(block))
	authFile := write("authorized_keys", ssh.MarshalAuthorizedKey(accept))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port = l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cfg := write("sshd_config", fmt.Appendf(nil, `ListenAddress 127.0.0.1:%d
HostKey %s
PidFile none
UsePAM no
StrictModes no
AuthorizedKeysFile %s
PasswordAuthentication no
KbdInteractiveAuthentication no
MaxAuthTries %d
`, port, hostFile, authFile, tries))

	var log bytes.Buffer
	cmd := exec.Command(sshdPath, "-D", "-e", "-f", cfg)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Skipf("sshd doesn't start here: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("sshd said:\n%s", log.String())
		}
	})
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	for deadline := time.Now().Add(5 * time.Second); ; {
		if c, err := net.Dial("tcp", addr); err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Skipf("sshd didn't listen: %s", log.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return port, host.PublicKey()
}

// Against OpenSSH's own sshd, which counts refused keys and shuts out an
// address that failed to sign in too often, as x/crypto's server doesn't
// (PerSourcePenalties): keys past MaxAuthTries get in, each offered once.
func TestKeysPastMaxAuthTriesGetInToOpenSSH(t *testing.T) {
	me, err := currentUser()
	if err != nil {
		t.Skip(err)
	}
	for _, c := range []struct{ tries, keys int }{{6, 12}, {6, 18}, {2, 6}} {
		t.Run(fmt.Sprintf("%d keys, MaxAuthTries %d", c.keys, c.tries), func(t *testing.T) {
			ring := NewRing()
			held := holdKeys(t, ring, c.keys)
			port, hostKey := realSSHD(t, c.tries, held[c.keys-1].PublicKey())
			ask := newTestAsk()
			var said []string
			cfg := Config{
				Host: "127.0.0.1", Port: port, User: me,
				Ask: ask, Ring: ring, NoAgent: true, NoIdentities: true,
				HostKeyCallback: ssh.FixedHostKey(hostKey),
				Saying:          func(s string) { said = append(said, s) },
			}
			conn, err := Connect(t.Context(), cfg)
			if err != nil {
				t.Fatalf("the last of %d keys, MaxAuthTries %d: %v\n%q", c.keys, c.tries, err, said)
			}
			_ = conn.Close()
			if _, pw, _ := ask.asked(); pw != 0 {
				t.Fatalf("a password was asked for %d times while keys were left", pw)
			}
			// The next connection offers that key first, and is let in
			// though sshd has penalised the address meanwhile.
			said = nil
			conn, err = Connect(t.Context(), cfg)
			if err != nil {
				t.Fatalf("connecting again: %v", err)
			}
			_ = conn.Close()
			if slices.ContainsFunc(said, func(s string) bool { return strings.HasPrefix(s, "it hung up") }) {
				t.Fatalf("connecting again went past the key that let it in: %q", said)
			}
		})
	}
}
