package netmember

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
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

// The third is removed, and the list is on the laptop and the desktop. Then
// the desktop holds only the newest roster version, as a computer recovered
// from a sheet made after the removal does: none of its versions names the
// third. It keeps the removal, as one from before its versions, says so, and
// doesn't write it off the laptop's list; the record comes to rest.
func TestAComputerWhoseVersionsBeginAfterARemovalKeepsIt(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.listOf(p.laptop, p.removeThird())
	p.round(p.laptop, p.desktop)
	if got := p.listOf(p.desktop, network.SecretChange{}); got.List == nil || len(got.List.Undone(noneGone)) != 1 {
		t.Fatalf("the desktop has no list: %+v", got.List)
	}
	// The desktop as recovered: its versions begin at the newest, and it
	// remembers no list. Its user said yes to how the secrets are synced as
	// it was recovered: to the version it begins with. A sync fills in the
	// versions before from the hub, so they go again before each settling.
	forget := func() {
		t.Helper()
		dir := filepath.Join(p.desktop.Dir, storeDir, "roster")
		names, err := os.ReadDir(dir)
		p.must(err)
		for _, n := range names[:len(names)-1] {
			p.must(os.Remove(filepath.Join(dir, n.Name())))
		}
		hist, err := p.desktop.Store.History()
		p.must(err)
		if len(hist) != 1 || hist[0].Version == 1 {
			t.Fatalf("the desktop's versions: %d", len(hist))
		}
		_, err = p.desktop.changeYeses(func(was secretsYeses) secretsYeses { return append(was, yesTo(hist[0])) })
		p.must(err)
	}
	forget()
	p.desktop.secretsList = network.SecretChange{}
	desktop := func() ListReport {
		t.Helper()
		syncOK(t, p.desktop)
		forget()
		rep := p.settle(p.desktop)
		syncOK(t, p.desktop)
		return rep.List
	}
	third := p.third.Info.Device
	sent := 0
	var got ListReport
	for i := range 6 {
		rep := p.settle(p.laptop)
		syncOK(t, p.laptop)
		got = desktop()
		if i >= 3 {
			sent += rep.Sent
		}
	}
	if got.List == nil || len(got.List.Undone(noneGone)) != 1 {
		t.Errorf("the desktop lost the removal: %+v", got.List)
	}
	if !slices.Contains(got.Earlier, third) {
		t.Errorf("the desktop doesn't say the removal is from before its versions: %v", got.Earlier)
	}
	if got := p.listOf(p.laptop, network.SecretChange{}); got.List == nil || len(got.List.Undone(noneGone)) != 1 {
		t.Errorf("the laptop lost the removal: %+v", got.List)
	} else if len(got.Earlier) != 0 {
		t.Errorf("the laptop, whose versions go back to the first, says %v is from before them", got.Earlier)
	}
	for range 3 {
		sent += p.settle(p.laptop).Sent
		syncOK(t, p.laptop)
		syncOK(t, p.desktop)
		forget()
		sent += p.settle(p.desktop).Sent
		syncOK(t, p.desktop)
	}
	if sent != 0 {
		t.Errorf("the list is written %d times in the rounds after it settled", sent)
	}
}
