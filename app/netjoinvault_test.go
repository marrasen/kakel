package app

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// vaultKeyGone reports whether the vault key item id is out of a's secrets.
func vaultKeyGone(t *testing.T, a *app, id string) bool {
	t.Helper()
	v, err := a.vault()
	must(t, err)
	_, err = v.VaultKeySecret(id)
	if err != nil && !errors.Is(err, secrets.ErrNoSuchItem) {
		t.Fatal(err)
	}
	return err != nil
}

// inTurn does what a test asks of a's network in a turn of the program's own, as
// netStep does, so that none of its syncs runs beside it. A relay that says to
// wait a moment is asked again.
func inTurn(t *testing.T, a *app, do func(ctx context.Context) error) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		err := a.net.mu.DoNow(t.Context(), do)
		if err == nil {
			return
		}
		if relay.AnsweredStatus(err) != http.StatusTooManyRequests || time.Now().After(end) {
			t.Fatal(err)
		}
	}
}

// A laptop that joins in one page comes with a vault key of its own, and the
// words that let it in cover that key: the desktop knows it from then on, asks
// no words when the laptop asks for the synced secrets, and gives them to that
// very key, which the roster then names.
func TestAJoinBringsTheVaultKey(t *testing.T) {
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	item := b.net.info.VaultItem
	if item == "" || b.join.kept.VaultItem != item || vaultKeyGone(t, b, item) {
		t.Fatalf("the join's vault key is %q, noted as %q", item, b.join.kept.VaultItem)
	}
	a.handle(AskAnswered{ID: letInAsked(a).ID, Yes: true, Answers: []string{b.st.Network.Join.Words}})
	waitAll(t, "it to be in", func() bool { return b.st.Network.In }, a, b)
	if b.net.info.VaultItem != item || b.join.kept.VaultItem != "" {
		t.Errorf("in, the vault key is %q, and the join notes %q", b.net.info.VaultItem, b.join.kept.VaultItem)
	}
	bu := testUnlocked(t, b, false)
	if bu.Vault == nil {
		t.Fatal("the laptop's secrets don't give its vault key")
	}
	known := a.net.m.Told().VaultKeys[b.net.info.Device]
	if !slices.Equal(known, bu.Vault.PublicKey().Bytes()) {
		t.Fatalf("the desktop knows %x as the laptop's vault key", known)
	}

	au := testUnlocked(t, a, true)
	inTurn(t, a, func(ctx context.Context) error { return a.net.m.TurnOnSecrets(ctx, au, a.net.m.SecretsNow()) })
	waitAll(t, "the laptop to hear that syncing is on", func() bool { return b.net.m.SecretsNow().On }, a, b)
	inTurn(t, b, func(ctx context.Context) error {
		_, err := b.net.m.AskSecrets(ctx, bu, b.net.m.SecretsNow())
		return err
	})
	inTurn(t, a, func(ctx context.Context) error { return a.net.m.SyncAll(ctx) })
	asks := a.net.m.SecretsAsks()
	if len(asks) != 1 || !asks[0].Known {
		t.Fatalf("the desktop is asked %+v", asks)
	}
	inTurn(t, a, func(ctx context.Context) error { return a.net.m.GiveSecrets(ctx, au, asks[0].Device, asks[0].Vault) })
	waitAll(t, "the laptop to be let in to them", func() bool { return b.net.m.SecretsNow().Here }, a, b)
	r, err := a.net.m.Roster()
	must(t, err)
	rd, in := r.Secrets.Reader(b.net.info.Device)
	if !in || !slices.Equal(rd.Vault.Key, bu.Vault.PublicKey().Bytes()) {
		t.Errorf("the roster names %x for the laptop, in: %v", rd.Vault.Key, in)
	}
}

// Cancel takes the admin key and the vault key made for the join out of the
// secrets, and only those: keys that were there before the join stay.
func TestCancelTakesTheJoinsKeysOut(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	b := joiner(t)
	makeSecrets(t, b)
	v, err := b.vault()
	must(t, err)
	oldVault, err := network.NewVaultKey()
	must(t, err)
	oldVaultItem, err := v.PutVaultKey(encodeVaultKey(oldVault))
	must(t, err)
	admin, err := netmember.NewAdminKey()
	must(t, err)
	oldAdmin, err := v.Put(secrets.Item{Name: "Network admin key: Elsewhere", Kind: secrets.NetworkAdminKey}, encodeAdmin(admin))
	must(t, err)

	b.handle(NetworkJoin{Invite: inviteFrom(t, a, network.RoleAdmin).Link, Use: true})
	waitAll(t, "the question", func() bool { return asksToLetIn(a) && b.st.Network.Joining }, a, b)
	adminItem, vaultItem := b.net.info.AdminItem, b.net.info.VaultItem
	if adminItem == "" || vaultItem == "" || adminItem == oldAdmin.ID || vaultItem == oldVaultItem {
		t.Fatalf("the join's keys are %q and %q", adminItem, vaultItem)
	}
	b.handle(NetworkCancelJoin{})
	waitAll(t, "the question to go", func() bool { return !asksToLetIn(a) && !b.net.leaving }, a, b)
	if _, err := v.Secret(adminItem); !errors.Is(err, secrets.ErrNoSuchItem) {
		t.Errorf("the join's admin key is still in the secrets: %v", err)
	}
	if !vaultKeyGone(t, b, vaultItem) {
		t.Error("the join's vault key is still in the secrets")
	}
	if vaultKeyGone(t, b, oldVaultItem) {
		t.Error("a vault key from before the join went with it")
	}
	if n := adminItems(t, b); n != 1 {
		t.Errorf("%d admin keys, not the one from before the join", n)
	}
	if k := b.join.kept; k.AdminItem != "" || k.VaultItem != "" {
		t.Errorf("the join notes %+v still", k)
	}
	if left := filesLeft(t, b); len(left) != 0 {
		t.Errorf("left of the join: %v", left)
	}
}
