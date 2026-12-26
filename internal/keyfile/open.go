package keyfile

import (
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"

	"golang.org/x/crypto/ssh"
)

// Open is the private key of the locked key file raw, opened with pass. A
// wrong passphrase is always x509.IncorrectPasswordError.
//
// PEM's old format has nothing to check a passphrase by but its padding, which
// noise passes about once in 256. ssh sees some of that noise for what it is,
// not all: a wrong passphrase then looks like a file that isn't a key.
func Open(raw, pass []byte) (any, error) {
	key, err := ssh.ParseRawPrivateKeyWithPassphrase(raw, pass)
	if err != nil && opensToNoise(raw, pass) {
		return nil, x509.IncorrectPasswordError
	}
	return key, err
}

// OpenSigner is Open, for signing.
func OpenSigner(raw, pass []byte) (ssh.Signer, error) {
	key, err := Open(raw, pass)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(key)
}

// opensToNoise reports whether raw, in PEM's old format, opens with pass to
// something that is no key of any kind: every kind is one ASN.1 sequence.
func opensToNoise(raw, pass []byte) bool {
	block, _ := pem.Decode(raw)
	if block == nil || !x509.IsEncryptedPEMBlock(block) { //nolint:staticcheck // Old key files are still about.
		return false
	}
	der, err := x509.DecryptPEMBlock(block, pass) //nolint:staticcheck // As above.
	if err != nil {
		return errors.Is(err, x509.IncorrectPasswordError)
	}
	defer clear(der)
	var seq asn1.RawValue
	rest, err := asn1.Unmarshal(der, &seq)
	return err != nil || len(rest) > 0 || seq.Class != asn1.ClassUniversal || seq.Tag != asn1.TagSequence
}
