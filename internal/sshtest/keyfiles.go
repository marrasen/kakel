package sshtest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// KeyFile is a private key file of one kind, as ssh-keygen or an older tool
// writes it, for a test of what kakel reads: Kind is "ed25519", "rsa",
// "ecdsa256", "ecdsa384" or "ecdsa521", and PEM says the file is PEM's own
// format (PKCS #1 for RSA, SEC 1 for ECDSA, PKCS #8 for ed25519) rather than
// OpenSSH's. Pass locks it, "" for none.
type KeyFile struct {
	Kind string
	PEM  bool
	Pass string
}

// KeyKinds are the kinds KeyFile makes.
var KeyKinds = []string{"ed25519", "rsa", "ecdsa256", "ecdsa384", "ecdsa521"}

// rsaKeys holds an RSA key made once: making one takes a while.
var rsaKeys struct {
	once sync.Once
	key  *rsa.PrivateKey
}

// Make makes the file, and the key it holds.
func (k KeyFile) Make(t testing.TB) ([]byte, ssh.Signer) {
	t.Helper()
	var priv crypto.Signer
	switch k.Kind {
	case "ed25519":
		_, p, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		priv = p
	case "rsa":
		rsaKeys.once.Do(func() {
			rsaKeys.key, _ = rsa.GenerateKey(rand.Reader, 2048)
		})
		priv = rsaKeys.key
	case "ecdsa256", "ecdsa384", "ecdsa521":
		curve := map[string]elliptic.Curve{"ecdsa256": elliptic.P256(), "ecdsa384": elliptic.P384(), "ecdsa521": elliptic.P521()}[k.Kind]
		p, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		priv = p
	default:
		t.Fatalf("no key of kind %q", k.Kind)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	if !k.PEM {
		var b *pem.Block
		if k.Pass == "" {
			b, err = ssh.MarshalPrivateKey(priv, "robin@example")
		} else {
			b, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "robin@example", []byte(k.Pass))
		}
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(b), s
	}
	var b *pem.Block
	switch p := priv.(type) {
	case *rsa.PrivateKey:
		b = &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(p)}
	case *ecdsa.PrivateKey:
		der, err := x509.MarshalECPrivateKey(p)
		if err != nil {
			t.Fatal(err)
		}
		b = &pem.Block{Type: "EC PRIVATE KEY", Bytes: der}
	default:
		der, err := x509.MarshalPKCS8PrivateKey(p)
		if err != nil {
			t.Fatal(err)
		}
		b = &pem.Block{Type: "PRIVATE KEY", Bytes: der}
	}
	if k.Pass != "" {
		if b.Type == "PRIVATE KEY" {
			// Old PEM encryption is for PKCS #1 and SEC 1 alone: an
			// encrypted PKCS #8 file is one x/crypto doesn't read.
			t.Skip("no encrypted PKCS #8 in x/crypto")
		}
		//nolint:staticcheck // the old PEM encryption, as old files have it
		eb, err := x509.EncryptPEMBlock(rand.Reader, b.Type, b.Bytes, []byte(k.Pass), x509.PEMCipherAES256)
		if err != nil {
			t.Fatal(err)
		}
		b = eb
	}
	return pem.EncodeToMemory(b), s
}

// SecurityKeyFile is an OpenSSH key file of a security key: what an
// ed25519-sk key looks like on disk, a handle whose signing needs the token.
func SecurityKeyFile(t testing.TB) []byte {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	str := func(b []byte) []byte { return append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...) }
	typ := []byte("sk-ssh-ed25519@openssh.com")
	pubBlob := append(append(str(typ), str(pub)...), str([]byte("ssh:"))...)
	priv := binary.BigEndian.AppendUint32(nil, 0x01020304)
	priv = binary.BigEndian.AppendUint32(priv, 0x01020304)
	priv = append(priv, str(typ)...)
	priv = append(priv, str(pub)...)
	priv = append(priv, str([]byte("ssh:"))...)
	priv = append(priv, 0x01)
	priv = append(priv, str([]byte("handle"))...)
	priv = append(priv, str(nil)...)
	priv = append(priv, str([]byte("robin@example"))...)
	for i := byte(1); len(priv)%8 != 0; i++ {
		priv = append(priv, i)
	}
	body := []byte("openssh-key-v1\x00")
	body = append(body, str([]byte("none"))...)
	body = append(body, str([]byte("none"))...)
	body = append(body, str(nil)...)
	body = binary.BigEndian.AppendUint32(body, 1)
	body = append(body, str(pubBlob)...)
	body = append(body, str(priv)...)
	return pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: body})
}
