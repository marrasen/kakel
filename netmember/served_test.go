package netmember

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// hostSigner is a new ed25519 host key.
func hostSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A kakel's device record names its old host key with a signature that
// proves it holds the key. A kakel that writes another's host key into
// its own record, as a stolen server could, can't sign for it, and the
// claim is dropped. A real one is kept.
func TestAServeKeyIsKeptOnlyWithProof(t *testing.T) {
	laptop, desktop, server, _ := threeKakels(t)
	ctx := ctxOf(t)
	host := hostSigner(t)
	if err := desktop.SetServed(ctx, host, "ABCD-EFGH"); err != nil {
		t.Fatal(err)
	}
	// The server writes the desktop's host key, signed with a key of its
	// own, and the desktop's code hash.
	sig, err := ServeProof(hostSigner(t), server.Info.Network, server.Info.Device, server.Keys.Device.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	server.Info.ServeKey, server.Info.ServeSig, server.Info.CodeHash = desktop.Info.ServeKey, sig, ""
	if err := server.PushName(ctx); err != nil {
		t.Fatal(err)
	}
	syncOK(t, laptop)
	served := laptop.Served()
	if s := served[desktop.Info.Device]; s.ServeKey != strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host.PublicKey()))) ||
		s.CodeHash != CodeHash(laptop.Info.Network, desktop.Info.Device, "ABCD-EFGH") {
		t.Fatalf("the desktop's claim: %+v", s)
	}
	if s, ok := served[server.Info.Device]; ok {
		t.Fatalf("the server's false claim is kept: %+v", s)
	}

	// The desktop's own signature, copied into the server's record, is
	// dropped too: it was made for the desktop.
	server.Info.ServeKey, server.Info.ServeSig = desktop.Info.ServeKey, desktop.Info.ServeSig
	if err := server.PushName(ctx); err != nil {
		t.Fatal(err)
	}
	syncOK(t, laptop)
	if s, ok := laptop.Served()[server.Info.Device]; ok {
		t.Fatalf("a copied signature is kept: %+v", s)
	}
}

// The code hash is salted with the network and the device, so one code
// hashes apart on two kakels, and is slow, so trying every code takes
// years: at least 10 ms here, where a quick hash takes a microsecond.
func TestTheCodeHashIsSaltedAndSlow(t *testing.T) {
	a := CodeHash("net", "dev-a", "ABCD-EFGH")
	if a == "" || a != CodeHash("net", "dev-a", " ABCD-EFGH ") {
		t.Fatalf("the hash %q isn't steady", a)
	}
	if a == CodeHash("net", "dev-b", "ABCD-EFGH") || a == CodeHash("other", "dev-a", "ABCD-EFGH") {
		t.Fatal("the hash isn't salted with the network and the device")
	}
	if a == CodeHash("net", "dev-a", "ABCD-EFGX") {
		t.Fatal("two codes hash the same")
	}
	if CodeHash("net", "dev-a", "") != "" {
		t.Fatal("no code hashes to something")
	}
	start := time.Now()
	CodeHash("net", "dev-a", "WXYZ-STUV")
	if took := time.Since(start); took < 10*time.Millisecond {
		t.Fatalf("the hash took %v: too quick to stand up to trying every code", took)
	}
}

// A proof made for the device this kakel was before its keys were
// replaced holds no longer, so the same host key and code are signed
// again, for the device it is now.
func TestAStaleServeProofIsMadeAgain(t *testing.T) {
	laptop, desktop, _, _ := threeKakels(t)
	ctx := ctxOf(t)
	host := hostSigner(t)
	if err := desktop.SetServed(ctx, host, "ABCD-EFGH"); err != nil {
		t.Fatal(err)
	}
	stale, err := ServeProof(host, desktop.Info.Network, "the-device-it-was", desktop.Keys.Device.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	desktop.Info.ServeSig = stale
	if err := desktop.SetServed(ctx, host, "ABCD-EFGH"); err != nil {
		t.Fatal(err)
	}
	if desktop.Info.ServeSig == stale {
		t.Fatal("the stale proof was kept")
	}
	syncOK(t, laptop)
	if s := laptop.Served()[desktop.Info.Device]; s.ServeKey == "" {
		t.Fatalf("the desktop's claim, signed again, is dropped: %+v", s)
	}
}
