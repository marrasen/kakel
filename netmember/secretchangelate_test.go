package netmember

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The third is removed, and the list is on the laptop and the desktop. Then a
// fourth computer joins, and is let in to the secrets: its own roster versions
// begin at its join, after the removal, so none of them names the third. The
// list is to be on every computer that syncs the secrets (#577, point 1), and
// the fourth's settling must not write the removal off the others' copies.
func TestAComputerThatJoinedAfterTheRemovalHasTheList(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.listOf(p.laptop, p.removeThird())
	p.round(p.laptop, p.desktop)
	if got := p.listOf(p.desktop, network.SecretChange{}); got.List == nil || len(got.List.Undone(noneGone)) != 1 {
		t.Fatalf("the desktop has no list: %+v", got.List)
	}

	fourth, admin4 := joinAdmin(t, p.laptop, p.admin, "fourth")
	fourth.SetHubAt(p.oldAddr(), p.old.at)
	vault4 := newVault(t)
	u4 := Unlocked{Admin: admin4, Vault: vault4}
	syncOK(t, fourth)
	_, err := fourth.AskSecrets(ctxOf(t), u4, fourth.SecretsNow())
	p.must(err)
	vk, err := fourth.VaultKeyOf(u4)
	p.must(err)
	p.must(p.laptop.GiveSecrets(ctxOf(t), p.u(p.laptop), fourth.Info.Device, vk))
	p.sync()
	syncOK(t, fourth)
	_, err = fourth.MendSecrets(ctxOf(t), u4)
	p.must(err)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	p.must(err)
	signer, err := ssh.NewSignerFromKey(priv)
	p.must(err)
	path := filepath.Join(t.TempDir(), secrets.Name)
	v4, err := secrets.Create(path, signer, "")
	p.must(err)
	v4.KeepHereAt(filepath.Join(filepath.Dir(path), secrets.HereName))

	settle4 := func() ListReport {
		rep, err := fourth.SettleSecretsList(u4, v4, network.SecretChange{})
		p.must(err)
		syncOK(t, fourth)
		return rep.List
	}
	for range 3 {
		settle4()
		p.round(p.laptop, p.desktop)
	}
	if got := settle4(); got.List == nil || len(got.List.Undone(noneGone)) != 1 {
		t.Errorf("the fourth, which joined after the removal, has no list: %+v", got.List)
	}
	for _, m := range []*Member{p.laptop, p.desktop} {
		if got := p.listOf(m, network.SecretChange{}); got.List == nil || len(got.List.Undone(noneGone)) != 1 {
			t.Errorf("%s lost the list once the fourth settled: %+v", m.Info.DeviceName, got.List)
		}
	}
	// It settles: nobody writes the list again and again.
	sent := 0
	for range 3 {
		rep, err := fourth.SettleSecretsList(u4, v4, network.SecretChange{})
		p.must(err)
		sent += rep.Sent
		syncOK(t, fourth)
		for _, m := range []*Member{p.laptop, p.desktop} {
			sent += p.settle(m).Sent
			p.syncPaced(m)
		}
	}
	if sent != 0 {
		t.Errorf("the list is written %d times over three rounds after it settled", sent)
	}
}
