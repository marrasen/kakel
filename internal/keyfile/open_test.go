package keyfile

import (
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"testing"

	"github.com/marrasen/kakel/internal/sshtest"
)

// A wrong passphrase of a file in PEM's old format is said to be one, also
// where the noise it opens to has padding that looks right, which about one
// in 256 does.
func TestAWrongPassphraseIsAlwaysSaidToBeOne(t *testing.T) {
	for _, kind := range []string{"rsa", "ecdsa384"} {
		raw, _ := sshtest.KeyFile{Kind: kind, PEM: true, Pass: "a long passphrase"}.Make(t)
		block, _ := pem.Decode(raw)
		noise := 0
		for i := 0; noise < 4 && i < 20000; i++ {
			pass := fmt.Appendf(nil, "wrong %d", i)
			if _, err := x509.DecryptPEMBlock(block, pass); err != nil { //nolint:staticcheck // Old key files are still about.
				continue
			}
			noise++
			if _, err := Open(raw, pass); !errors.Is(err, x509.IncorrectPasswordError) {
				t.Errorf("%s, opened with %q: %v", kind, pass, err)
			}
		}
		if noise == 0 {
			t.Fatalf("%s: no wrong passphrase passed for padding", kind)
		}
		if _, err := OpenSigner(raw, []byte("a long passphrase")); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

// A key opened with its own passphrase that kakel can't use isn't one with a
// wrong passphrase: asking again would never end.
func TestAKeyKakelCantReadIsNotAWrongPassphrase(t *testing.T) {
	// A sequence of one number, as no key is.
	block, err := x509.EncryptPEMBlock(rand.Reader, "EC PRIVATE KEY", []byte{0x30, 3, 2, 1, 7}, []byte("right"), x509.PEMCipherAES128) //nolint:staticcheck // As above.
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(pem.EncodeToMemory(block), []byte("right")); err == nil || errors.Is(err, x509.IncorrectPasswordError) {
		t.Fatalf("%v", err)
	}
}
