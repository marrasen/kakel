package app

import (
	"crypto/ed25519"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// sendingHook is what relay.Sending does in this package's tests, nil for
// nothing. relay.Sending itself is set once, before any test: kakels ask it on
// goroutines of their own, and those of one test may go on into the next.
var sendingHook atomic.Pointer[func(k ed25519.PrivateKey)]

func init() {
	relay.Sending = func(k ed25519.PrivateKey, _ string) error {
		if f := sendingHook.Load(); f != nil {
			(*f)(k)
		}
		return nil
	}
}

// testUnlocked is what a's secrets store gives for who opens the synced secrets.
func testUnlocked(t *testing.T, a *app, make bool) netmember.Unlocked {
	t.Helper()
	v, err := a.vault()
	if err != nil {
		t.Fatal(err)
	}
	u, err := a.netUnlocked(v, make)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// A laptop joins with a vault key of its own, in its secrets store, and nothing
// of the app's lists, shows, copies, types or exports it. The desktop, which
// made the network, gets one when it first needs it. The two then sync with the
// calls that the pages will make. As the laptop leaves, it is out of the synced
// secrets at once, its vault key is gone, and the desktop, whose secrets are
// open, makes a new key without it.
func TestTheVaultKeyFromJoiningToLeaving(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	if lap.net.info.VaultItem == "" || desk.net.info.VaultItem != "" {
		t.Fatalf("the laptop's vault item is %q, and the desktop's %q", lap.net.info.VaultItem, desk.net.info.VaultItem)
	}
	if desk.net.roster.Secrets != nil {
		t.Fatal("joining turned syncing on")
	}
	item := lap.net.info.VaultItem
	lu := testUnlocked(t, lap, false)
	if lu.Vault == nil || lu.Admin == nil {
		t.Fatal("the laptop's store doesn't give its vault key")
	}

	// Nothing reaches it by its ID, or in a list.
	lap.showVault()
	if slices.ContainsFunc(lap.st.Secrets.Items, func(it SecretItem) bool { return it.ID == item || it.Kind == secrets.VaultKey }) {
		t.Error("the list shows it")
	}
	if slices.ContainsFunc(lap.offered(), func(it secrets.Item) bool { return it.ID == item }) {
		t.Error("it is offered to sign in with")
	}
	v, err := lap.vault()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Secret(item); !errors.Is(err, secrets.ErrNoSuchItem) {
		t.Errorf("what the app copies, types, shows and edits with gives it: %v", err)
	}
	all, err := v.Everything()
	if err != nil || slices.ContainsFunc(all, func(e secrets.Export) bool { return strings.HasPrefix(e.Value, "x25519:") }) {
		t.Errorf("the export has it: %v", err)
	}

	du := testUnlocked(t, desk, true)
	if du.Vault == nil || desk.net.info.VaultItem == "" || desk.net.m.Told().VaultItem != desk.net.info.VaultItem {
		t.Fatal("the desktop made no vault key")
	}
	if again := testUnlocked(t, desk, true); !again.Vault.Equal(du.Vault) {
		t.Error("asked again it makes another")
	}
	if err := desk.net.m.TurnOnSecrets(t.Context(), du, desk.net.m.SecretsNow()); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the laptop to hear that syncing is on", func() bool { return lap.net.m.SecretsNow().On }, desk, lap)
	words, err := lap.net.m.AskSecrets(t.Context(), lu, lap.net.m.SecretsNow())
	if err != nil {
		t.Fatal(err)
	}
	if err := desk.net.m.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	asks := desk.net.m.SecretsAsks()
	if len(asks) != 1 || asks[0].Words() != words || !asks[0].Known {
		t.Fatalf("the desktop is asked %+v", asks)
	}
	if err := desk.net.m.GiveSecrets(t.Context(), du, asks[0].Device, asks[0].Vault); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the laptop to be let in", func() bool { return lap.net.m.SecretsNow().Here }, desk, lap)
	if _, err := lap.net.m.SecretsKeys(lu); err != nil {
		t.Errorf("let in, the laptop can't seal: %v", err)
	}

	leaveNow(t, lap)
	waitAll(t, "the laptop out, and the desktop told", func() bool {
		return lastSaid(lap, "Left Home").Title != "" && len(desk.net.m.SecretsNow().Readers) == 1
	}, desk, lap)
	// The desktop's vault is open, so the app makes the new key at once.
	waitAll(t, "the desktop to make a new key without the laptop", func() bool {
		return !desk.net.m.SecretsNow().Due
	}, desk, lap)
	if _, err := v.VaultKeySecret(item); !errors.Is(err, secrets.ErrNoSuchItem) {
		t.Errorf("the laptop left, and its vault key is still in its store: %v", err)
	}
}

// Replace keys in Settings gives the kakel a new vault key with the rest, and
// the old one leaves the store.
func TestReplacingKeysReplacesTheVaultKey(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	lu := testUnlocked(t, lap, false)
	if err := lap.net.m.TurnOnSecrets(t.Context(), lu, lap.net.m.SecretsNow()); err != nil {
		t.Fatal(err)
	}
	before, err := lap.net.m.SecretsKeys(lu)
	if err != nil {
		t.Fatal(err)
	}
	was := lap.net.info
	lap.handle(NetworkReplaceKeys{})
	waitAll(t, "a question", func() bool { return len(lap.st.Asks) > 0 }, desk, lap)
	lap.handle(AskAnswered{ID: lap.st.Asks[0].ID, Yes: true})
	waitAll(t, "the new keys", func() bool { return lap.net.info.Device != was.Device && lap.net.busy == "" }, desk, lap)
	now := testUnlocked(t, lap, false)
	if lap.net.info.VaultItem == was.VaultItem || now.Vault == nil || now.Vault.Equal(lu.Vault) {
		t.Fatal("the vault key is the same")
	}
	ring, err := lap.net.m.SecretsKeys(now)
	if err != nil || len(ring) != 2 || ring[1] != before[0] {
		t.Errorf("with its new vault key it opens %d keys: %v", len(ring), err)
	}
	if was, _ := lap.net.m.SecretsKeys(lu); slices.Contains(was, ring[0]) {
		t.Error("the old vault key opens the new secrets key")
	}
	v, err := lap.vault()
	if err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the old vault key to go", func() bool {
		_, err := v.VaultKeySecret(was.VaultItem)
		return errors.Is(err, secrets.ErrNoSuchItem)
	}, desk, lap)
}

// Another computer changes the network just as this one replaces its keys, so it
// signs again. Its new admin key and vault key stay in the secrets store, through
// the syncs after that, and they work.
func TestKeysReplacedAtTheSecondTryStayInTheSecrets(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	if err := lap.net.m.TurnOnSecrets(t.Context(), testUnlocked(t, lap, false), lap.net.m.SecretsNow()); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the desktop to hear", func() bool { return desk.net.roster.Secrets != nil }, desk, lap)
	was, admin := lap.net.info, adminOf(t, desk)
	m, key := lap.net.m, lap.net.m.Keys.Device
	var once sync.Once
	push := func(k ed25519.PrivateKey) {
		if k.Equal(key) && m.Told().NextAdminItem != "" {
			once.Do(func() {
				thiefPushes(t, desk, admin, func(r *network.Roster) {
					r.Phones = append(r.Phones, network.Phone{ID: network.NewID(), WireGuard: slices.Repeat([]byte{9}, 32), Addr: netip.MustParseAddr("10.98.98.9")})
				})
			})
		}
	}
	sendingHook.Store(&push)
	defer sendingHook.Store(nil)
	lap.handle(NetworkReplaceKeys{})
	waitAll(t, "a question", func() bool { return len(lap.st.Asks) > 0 }, desk, lap)
	lap.handle(AskAnswered{ID: lap.st.Asks[0].ID, Yes: true})
	waitAll(t, "the new keys", func() bool { return lap.net.info.Device != was.Device && lap.net.busy == "" }, desk, lap)
	if len(lap.net.roster.Phones) != 1 {
		t.Fatal("nobody changed the network meanwhile")
	}
	// The next syncs clear up what is left over.
	v, err := lap.vault()
	if err != nil {
		t.Fatal(err)
	}
	if err := lap.net.m.SyncAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	lap.netWake()
	waitAll(t, "the old keys to go", func() bool {
		_, adminErr := v.Secret(was.AdminItem)
		_, vaultErr := v.VaultKeySecret(was.VaultItem)
		return errors.Is(adminErr, secrets.ErrNoSuchItem) && errors.Is(vaultErr, secrets.ErrNoSuchItem) && len(lap.net.m.Told().DropAdminItems) == 0
	}, desk, lap)
	now := testUnlocked(t, lap, false)
	if now.Vault == nil || !lap.net.roster.IsAdminKey(now.Admin.Public().(ed25519.PublicKey)) {
		t.Fatal("the new keys aren't in the secrets, or aren't the network's")
	}
	if ring, err := lap.net.m.SecretsKeys(now); err != nil || len(ring) != 2 {
		t.Errorf("with its new vault key it opens %d keys: %v", len(ring), err)
	}
}

// askedTo is a's newest question with that title, zero for none.
func askedTo(a *app, title string) Ask {
	for _, q := range a.st.Asks {
		if q.Title == title {
			return q
		}
	}
	return Ask{}
}

// The recovery sheet used on a server ends syncing, as a server may not open the
// synced secrets. It asks first, names who syncs, and takes a No. After a Yes
// the sheet wins.
func TestTheSheetOnAServerAsksToEndSyncing(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	box := netApp(t)
	netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}.joined(t, box, network.RoleServer, desk, lap)
	all := []*app{desk, lap, box}
	waitAll(t, "all", func() bool { return sameAll(all...) && len(box.net.names) >= 3 }, all...)
	if err := lap.net.m.TurnOnSecrets(t.Context(), testUnlocked(t, lap, false), lap.net.m.SecretsNow()); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the server to hear", func() bool { return box.net.roster.Secrets != nil }, all...)
	thief := lap.net.info.Device
	name := box.kakelCalled(thief)
	removeClick(t, box, thief)
	q := sheetListed(t, box, desk, lap)
	const title = "Turn off syncing for passwords, notes and SSH keys?"
	ask := func() Ask {
		box.handle(asIs(removing(box), desk.st.Network.Code, nil, nil))
		waitAll(t, "the question about syncing", func() bool { return askedTo(box, title).ID != 0 }, all...)
		return askedTo(box, title)
	}
	a := ask()
	if len(a.Facts) != 1 || !strings.Contains(a.Facts[0].Name, name) || !strings.Contains(a.Text, "keeps the copies it has") || !a.Danger {
		t.Errorf("it asks %+v", a)
	}
	box.handle(AskAnswered{ID: a.ID})
	waitAll(t, "the first question to go on", func() bool { r := removing(box); return r.ID == q.ID && r.Busy == "" }, all...)
	if _, in := box.net.roster.Device(thief); !in || box.net.roster.Secrets == nil {
		t.Fatal("a No removed the laptop, or turned syncing off")
	}
	box.handle(AskAnswered{ID: ask().ID, Yes: true})
	isOut(t, thief, box)
	if box.net.roster.Secrets != nil {
		t.Error("syncing is on still")
	}
}

// Nobody is let in to the synced secrets any more, and the recovery sheet is used on
// a server. No syncing ends by that, so it doesn't say so: the old ones are lost.
func TestTheSheetOnAServerSaysWhatIsLost(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	box, nas := netApp(t), netApp(t)
	by := netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}
	by.joined(t, box, network.RoleServer, desk, lap)
	by.joined(t, nas, network.RoleServer, desk, lap, box)
	all := []*app{desk, lap, box, nas}
	waitAll(t, "all", func() bool { return sameAll(all...) && len(box.net.names) >= 4 }, all...)
	if err := lap.net.m.TurnOnSecrets(t.Context(), testUnlocked(t, lap, false), lap.net.m.SecretsNow()); err != nil {
		t.Fatal(err)
	}
	thief := lap.net.info.Device
	if _, err := desk.net.m.Remove(t.Context(), netmember.RemoveRequest{Device: thief, Admin: adminOf(t, desk)}); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the server to hear", func() bool {
		return box.net.roster.Secrets != nil && len(box.net.roster.SecretsReaders()) == 0 && !inRosterOf(box, thief)
	}, desk, box, nas)
	removeClick(t, box, nas.net.info.Device)
	sheetListed(t, box, desk, nas)
	box.handle(asIs(removing(box), desk.st.Network.Code, nil, nil))
	const title = "Lose the old synced passwords, notes and SSH keys?"
	waitAll(t, "the question", func() bool { return askedTo(box, title).ID != 0 }, desk, box, nas)
	if a := askedTo(box, title); len(a.Facts) != 0 || !strings.Contains(a.Text, "lost for good") || strings.Contains(a.Text, "Syncing ends") || !a.Danger {
		t.Errorf("it asks %+v", a)
	}
}

func inRosterOf(a *app, id string) bool { _, in := a.net.roster.Device(id); return in }

// The sheet's list says in plain words who loses the synced secrets by it, first of
// all, and says it of no other. The question for it is asked for that alone too.
func TestTheSheetsListSaysWhoLosesTheSecrets(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	lu, du := testUnlocked(t, lap, false), testUnlocked(t, desk, true)
	if err := errors.Join(lap.net.m.TurnOnSecrets(t.Context(), lu, lap.net.m.SecretsNow()), lap.net.m.TurnOffSecrets(t.Context(), lu)); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the desktop to hear", func() bool {
		a, aerr := lap.net.m.Roster()
		b, berr := desk.net.m.Roster()
		return aerr == nil && berr == nil && a.Version == b.Version
	}, desk, lap)
	if err := desk.net.m.TurnOnSecrets(t.Context(), du, desk.net.m.SecretsNow()); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the laptop to hear", func() bool { return lap.net.roster.Secrets != nil }, desk, lap)
	look, err := lap.net.m.Look(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	id := desk.net.info.Device
	rows := lap.sheetRows(look, "", netmember.Now())
	for i, r := range rows {
		if says := strings.Contains(r.Detail, "It loses your synced passwords, notes and SSH keys"); says != (r.ID == id) || says && (i != 0 || !r.Ticked || r.Fixed) {
			t.Errorf("row %d says %+v", i, r)
		}
	}
	signed := false
	lap.sheetListAsk(look, "Who stays?", "Sign", false, func(netmember.SheetLook) { signed = true }, func() {})
	if signed || askedTo(lap, "Who stays?").ID == 0 {
		t.Error("the sheet signs it, and nobody was shown the list")
	}
}

// The laptop, the only one let in to the synced secrets, is removed with the
// recovery sheet. The sheet lets the desktop in, with its secrets unlocked for
// that. With them locked nobody could open the synced ones after it, so it says so
// and asks first: a No removes nobody, and after a Yes the laptop is removed.
func TestTheSheetLetsItsOwnComputerIn(t *testing.T) {
	for _, unlocks := range []bool{true, false} {
		desk, lap, _ := hubAndLaptop(t)
		u := testUnlocked(t, lap, false)
		if err := lap.net.m.TurnOnSecrets(t.Context(), u, lap.net.m.SecretsNow()); err != nil {
			t.Fatal(err)
		}
		before, err := lap.net.m.SecretsKeys(u)
		if err != nil {
			t.Fatal(err)
		}
		waitAll(t, "the desktop to hear", func() bool { return desk.net.roster.Secrets != nil }, desk, lap)
		thief := lap.net.info.Device
		d, _ := desk.net.roster.Device(thief)
		rm := &removal{m: desk.net.m, d: d, name: desk.netKakelName(d), opened: desk.net.roster}
		desk.removalAsk(rm)
		desk.removalSheet(rm, "Why.")
		q := sheetListed(t, desk, lap)
		v, err := desk.vault()
		if err != nil {
			t.Fatal(err)
		}
		if !unlocks {
			v.Lock()
			desk.ring.Lock()
		}
		desk.handle(asIs(q, desk.st.Network.Code, nil, nil))
		if !unlocks {
			other := func() Ask {
				for _, x := range desk.st.Asks {
					if x.ID != q.ID {
						return x
					}
				}
				return Ask{}
			}
			for _, yes := range []bool{false, true} {
				waitAll(t, "the question that unlocks", func() bool { return other().ID != 0 }, desk, lap)
				desk.handle(AskAnswered{ID: other().ID})
				const title = "Go on without your synced passwords, notes and SSH keys?"
				waitAll(t, "the question whether to go on", func() bool { return askedTo(desk, title).ID != 0 }, desk, lap)
				a := askedTo(desk, title)
				if !a.Danger || !strings.Contains(a.Text, "No computer that stays may open them") {
					t.Errorf("it asks %+v", a)
				}
				desk.handle(AskAnswered{ID: a.ID, Yes: yes})
				if yes {
					break
				}
				waitAll(t, "the first question to go on", func() bool { r := removing(desk); return r.ID == q.ID && r.Busy == "" }, desk, lap)
				if _, in := desk.net.roster.Device(thief); !in {
					t.Fatal("a No removed the laptop")
				}
				desk.handle(asIs(removing(desk), desk.st.Network.Code, nil, nil))
			}
		}
		isOut(t, thief, desk)
		if here := desk.net.m.SecretsNow().Here; here != unlocks {
			t.Fatalf("unlocked %v, and the desktop is let in %v", unlocks, here)
		}
		if unlocks {
			if ring, err := desk.net.m.SecretsKeys(testUnlocked(t, desk, false)); err != nil || !slices.Contains(ring, before[0]) {
				t.Errorf("the desktop opens %d keys: %v", len(ring), err)
			}
		}
	}
}

// A vault key that is damaged, or gone from the store, is none: the rest works.
func TestADamagedVaultKey(t *testing.T) {
	k, err := network.NewVaultKey()
	if err != nil {
		t.Fatal(err)
	}
	if back, err := decodeVaultKey(encodeVaultKey(k)); err != nil || !back.Equal(k) {
		t.Errorf("written and read it is another: %v", err)
	}
	for _, bad := range []string{"", "x25519:", "x25519:!", encodeVaultKey(k)[7:], "ed25519:" + encodeVaultKey(k)[7:], encodeVaultKey(k)[:20]} {
		if _, err := decodeVaultKey(bad); err == nil {
			t.Errorf("%q is taken", bad)
		}
	}
}

// The laptop, the only one let in to the synced secrets, is removed with the
// recovery sheet on the desktop. The desktop's secrets are open, and lack its admin
// key, as after a restored backup. The question must not say that they aren't open,
// nor to try again and unlock them: that leads to the same question each time.
func TestTheSheetSaysTrulyWhyNobodyIsLetIn(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	if err := lap.net.m.TurnOnSecrets(t.Context(), testUnlocked(t, lap, false), lap.net.m.SecretsNow()); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the desktop to hear", func() bool { return desk.net.roster.Secrets != nil }, desk, lap)
	d, _ := desk.net.roster.Device(lap.net.info.Device)
	rm := &removal{m: desk.net.m, d: d, name: desk.netKakelName(d), opened: desk.net.roster}
	desk.removalAsk(rm)
	desk.removalSheet(rm, "Why.")
	q := sheetListed(t, desk, lap)
	v, err := desk.vault()
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Remove(desk.net.info.AdminItem); err != nil {
		t.Fatal(err)
	}
	desk.handle(asIs(q, desk.st.Network.Code, nil, nil))
	const title = "Go on without your synced passwords, notes and SSH keys?"
	waitAll(t, "the question whether to go on", func() bool { return askedTo(desk, title).ID != 0 }, desk, lap)
	if a := askedTo(desk, title); !v.Locked() && strings.Contains(a.Text, "its own secrets aren't open") {
		t.Errorf("the secrets are open, and it says: %s", a.Text)
	}
}
