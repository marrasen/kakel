//go:build !windows

package secrets

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The app asks PassphraseFor on the window's goroutine (passphraseInHand), so
// it reads nothing of the key file; the public key that finds an SSH key by it
// (KeyPublicOf) is read off that goroutine, the .pub too as a regular file
// alone. A locked PEM key says no public key in the clear, so its .pub is
// what is read: one that is a pipe, as a hung network disk would, is left
// at once.
func TestFindingAKeyByItsFileDoesntStallOnAPubThatDoesntAnswer(t *testing.T) {
	dir := t.TempDir()
	at := filepath.Join(dir, "id_pem")
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	//lint:ignore SA1019 an old locked PEM key, as users have them
	b, err := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(k), []byte("p"), x509.PEMCipherAES128) //nolint:staticcheck
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, pem.EncodeToMemory(b), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(at+".pub", 0o600); err != nil {
		t.Skipf("no fifo here: %v", err)
	}
	t.Cleanup(func() {
		if f, err := os.OpenFile(at+".pub", os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	v, _, _ := aVault(t)
	if _, err := v.Put(Item{Name: "other", Kind: Passphrase, File: filepath.Join(dir, "other")}, "x"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_, _ = v.PassphraseFor(at)
		_, _ = v.PassphraseForKey(at, KeyPublicOf(at))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("still reading a .pub that doesn't answer after 3s: the window would hang with it")
	}
}
