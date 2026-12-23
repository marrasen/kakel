package netmember

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/sshtest"
	"github.com/marrasen/kakel/secrets"
)

// SSH keys synced with their passphrases (#516, review/ssh-keys-sync.md):
// rows 30 to 33 of review/secrets-versions.md.

// keyFile is a key file locked with pass in PEM's old way, which opens at
// once: the plays make many.
func keyFile(t testing.TB, pass string) []byte {
	t.Helper()
	raw, _ := sshtest.KeyFile{Kind: "ecdsa256", PEM: true, Pass: pass}.Make(t)
	return raw
}

// relocked is raw, locked with pass in PEM's old way, locked anew with next:
// the same key, as Change Passphrase makes it, but at once.
func relocked(t testing.TB, raw []byte, pass, next string) []byte {
	t.Helper()
	b, _ := pem.Decode(raw)
	der := b.Bytes
	if pass != "" {
		var err error
		//nolint:staticcheck // the old PEM encryption, which opens at once
		if der, err = x509.DecryptPEMBlock(b, []byte(pass)); err != nil {
			t.Fatal(err)
		}
	}
	out := &pem.Block{Type: b.Type, Bytes: der}
	if next != "" {
		var err error
		//nolint:staticcheck // the old PEM encryption, which opens at once
		if out, err = x509.EncryptPEMBlock(rand.Reader, b.Type, der, []byte(next), x509.PEMCipherAES256); err != nil {
			t.Fatal(err)
		}
	}
	return pem.EncodeToMemory(out)
}

// putKey keeps a new SSH key named name in m's vault, locked with pass.
func (p *secretsPlay) putKey(m *Member, name, pass string) (secrets.Item, []byte) {
	p.t.Helper()
	raw := keyFile(p.t, pass)
	it, err := p.vault(m).PutSSHKey(secrets.Item{Name: name}, raw, pass)
	p.must(err)
	return it, raw
}

// changeKey locks m's SSH key named name anew with pass.
func (p *secretsPlay) changeKey(m *Member, name, pass string) {
	p.t.Helper()
	it, ok := p.item(m, name)
	if !ok || it.Kind != secrets.SSHKey {
		p.t.Fatalf("%s has no SSH key %s", m.Info.DeviceName, name)
	}
	_, err := p.vault(m).PutSSHKey(it.Item, relocked(p.t, it.Key, it.Value, pass), pass)
	p.must(err)
}

// pairsHold checks that each SSH key on each of ms opens with its passphrase,
// and is the key that passphrase was given with, as pubOf says, where it says.
func (p *secretsPlay) pairsHold(pubOf map[string]string, ms ...*Member) {
	p.t.Helper()
	for _, m := range ms {
		all, err := p.vault(m).Everything()
		p.must(err)
		for _, e := range all {
			if e.Kind != secrets.SSHKey {
				continue
			}
			s, err := secrets.OpenKey(e.Key, e.Value)
			if err != nil {
				p.t.Errorf("%s's SSH key %s doesn't open with its passphrase: %v", m.Info.DeviceName, e.Name, err)
				continue
			}
			line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
			if want, ok := pubOf[e.Value]; ok && want != line {
				p.t.Errorf("%s's SSH key %s has another key than its passphrase came with", m.Info.DeviceName, e.Name)
			}
			if e.Public != line {
				p.t.Errorf("%s's SSH key %s says another public key than it holds", m.Info.DeviceName, e.Name)
			}
		}
	}
}

// Row 30: an SSH key made on one computer comes to the others, its key file
// byte for byte with its passphrase, as one item.
func TestAnSSHKeySyncsWithItsPassphrase(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	it, raw := p.putKey(p.laptop, "id_work", "strong words")
	p.round()
	p.same([]string{"id_work=strong words"}, p.all()...)
	for _, m := range p.all() {
		got, ok := p.item(m, "id_work")
		if !ok || got.Kind != secrets.SSHKey || !bytes.Equal(got.Key, raw) || got.Public != it.Public || got.File != "" {
			t.Errorf("%s has %+v", m.Info.DeviceName, got.Item)
		}
	}
	p.pairsHold(nil, p.all()...)
	// Settled again, nothing moves.
	for _, m := range p.all() {
		if rep := p.settle(m); rep.Sent != 0 || rep.Changed != 0 {
			t.Errorf("%s settles again: %+v", m.Info.DeviceName, rep)
		}
	}
}

// Row 31: a new passphrase set on one computer sends the file locked anew
// with it, and every other computer has the pair: the old passphrase is gone
// with the old file.
func TestANewPassphraseGoesWithItsKeyFile(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	raw, s := sshtest.KeyFile{Kind: "ed25519", Pass: "old words"}.Make(t)
	it, err := p.vault(p.laptop).PutSSHKey(secrets.Item{Name: "id_ed25519"}, raw, "old words")
	p.must(err)
	p.round()
	sum, err := p.vault(p.desktop).SSHKeySum(p.itemID(p.desktop, "id_ed25519"))
	p.must(err)
	if _, err := p.vault(p.desktop).ChangeKeyPassphrase(p.itemID(p.desktop, "id_ed25519"), sum, "new words"); err != nil {
		t.Fatal(err)
	}
	p.round()
	p.same([]string{"id_ed25519=new words"}, p.all()...)
	for _, m := range p.all() {
		got, _ := p.item(m, "id_ed25519")
		k, err := secrets.OpenKey(got.Key, "new words")
		if err != nil || !bytes.Equal(k.PublicKey().Marshal(), s.PublicKey().Marshal()) || got.Public != it.Public {
			t.Errorf("%s: the new passphrase doesn't open its key: %v", m.Info.DeviceName, err)
		}
	}
}

// itemID is the ID of m's item named name.
func (p *secretsPlay) itemID(m *Member, name string) string {
	p.t.Helper()
	it, ok := p.item(m, name)
	if !ok {
		p.t.Fatalf("%s has no %s", m.Info.DeviceName, name)
	}
	return it.ID
}

// Row 32: passphrases changed on two computers apart are both kept, as for
// passwords, each with the file it locks: neither locks a key.
func TestTwoPassphrasesSetApartAreBothKeptAndBothOpen(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.putKey(p.laptop, "id_work", "zero")
	p.round()
	p.changeKey(p.laptop, "id_work", "laptop's")
	p.settle(p.laptop)
	p.changeKey(p.desktop, "id_work", "desktop's")
	p.settle(p.desktop)
	p.round()
	got := p.has(p.laptop)
	p.same(got, p.all()...)
	if len(got) != 2 || !slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "=laptop's") }) ||
		!slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "=desktop's") }) {
		t.Errorf("two passphrases apart leave %q", got)
	}
	p.pairsHold(nil, p.all()...)
}

// Row 33: an SSH key kept on this computer only never leaves it: nor its new
// passphrase, nor the file locked with it.
func TestAnSSHKeyKeptHereNeverLeaves(t *testing.T) {
	for _, othersKeep := range []bool{true, false} {
		p := newSecretsPlay(t)
		p.letInAll()
		p.putKey(p.laptop, "id_home", "shared once")
		p.round()
		p.keep(p.laptop, "id_home", othersKeep)
		p.changeKey(p.laptop, "id_home", "kept-here-only")
		kept, _ := p.item(p.laptop, "id_home")
		if !kept.Here {
			t.Fatal("not kept here")
		}
		p.round()
		p.round()
		p.noLeak("kept-here-only", p.desktop, p.third)
		if p.inFileHas(p.laptop, "kept-here-only") {
			t.Error("the kept passphrase is in the laptop's vault file")
		}
		for _, m := range []*Member{p.desktop, p.third} {
			all, _ := p.vault(m).Everything()
			for _, e := range all {
				if bytes.Equal(e.Key, kept.Key) {
					t.Errorf("the file locked with the kept passphrase is on %s", m.Info.DeviceName)
				}
			}
			for _, v := range removedValues(t, p, m) {
				if v == "kept-here-only" {
					t.Errorf("the kept passphrase is in Recently deleted on %s", m.Info.DeviceName)
				}
			}
		}
		p.pairsHold(nil, p.all()...)
	}
}

// A key file over 32 KiB stays on its computer, said as too large, and the
// rest syncs.
func TestAnSSHKeyTooLargeStaysHere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	it, raw := p.putKey(p.laptop, "id_small", "x")
	big := secrets.Export{Item: it, Value: "x", Key: append(bytes.Clone(raw), bytes.Repeat([]byte("\n"), 33<<10)...)}
	if why := WhyNotSynced(big); why != NotSyncedLarge {
		t.Errorf("a key file over 32 KiB: %q", why)
	}
	p.round()
	p.same([]string{"id_small=x"}, p.all()...)
}
