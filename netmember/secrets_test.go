package netmember

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// ringOf is what m opens, with the error that keeps it from sealing.
func (h *secretsHome) ringOf(m *Member) (network.SecretsRing, error) {
	h.t.Helper()
	return m.SecretsKeys(h.u(m))
}

// seals is the key m seals with.
func (h *secretsHome) seals(m *Member) network.NumberedKey {
	h.t.Helper()
	ring, err := h.ringOf(m)
	if err != nil {
		h.t.Fatalf("%s can't seal: %v", m.Info.DeviceName, err)
	}
	return ring[0]
}

func (h *secretsHome) must(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

// Nothing about the secrets is in the network before somebody turns syncing on,
// and all of it is gone when the last one turns it off. Turned on again it goes
// on from the number it had, and the key from before goes along.
func TestSyncingTurnedOnAndOff(t *testing.T) {
	h := newSecretsHome(t)
	for _, sr := range h.copyOf(h.laptop) {
		if bytes.Contains(sr.Data, []byte(`"secrets"`)) {
			t.Fatal("the roster names the secrets before syncing is on")
		}
	}
	if _, err := h.ringOf(h.laptop); !errors.Is(err, ErrSecretsOff) {
		t.Errorf("keys with syncing off: %v", err)
	}
	h.on(h.desktop)
	first := h.seals(h.laptop)
	if h.seals(h.desktop) != first {
		t.Error("the two have different keys")
	}
	if _, err := h.ringOf(h.third); !errors.Is(err, ErrNotReader) {
		t.Errorf("the third is told %v", err)
	}
	version := roster(t, h.laptop).Version
	h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
	h.must(h.third.TurnOffSecrets(ctxOf(t), h.u(h.third)))
	if v := roster(t, h.laptop).Version; v != version {
		t.Errorf("turned on twice, and off where it was off, signs %d versions", v-version)
	}
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	if ring, err := h.ringOf(h.laptop); !errors.Is(err, ErrNotReader) || len(ring) != 1 {
		t.Errorf("turned off it opens %d keys, and is told %v", len(ring), err)
	}
	h.sync()
	if ring, err := h.ringOf(h.desktop); !errors.Is(err, ErrSecretsDue) || len(ring) != 1 {
		t.Errorf("the other, with a new key due, opens %d keys, and is told %v", len(ring), err)
	}
	did, err := h.desktop.MendSecrets(ctxOf(t), h.u(h.desktop))
	if !did || err != nil {
		t.Fatalf("the new key: %v, %v", did, err)
	}
	second := h.seals(h.desktop)
	h.sync()
	if ring, _ := h.ringOf(h.laptop); slices.Contains(ring, second) {
		t.Error("turned off, the laptop opens the key made after")
	}
	h.must(h.desktop.TurnOffSecrets(ctxOf(t), h.u(h.desktop)))
	if roster(t, h.desktop).Secrets != nil {
		t.Error("the last one turned it off, and the roster names the secrets still")
	}
	h.must(h.desktop.TurnOnSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()))
	again := h.seals(h.desktop)
	if again.Epoch <= second.Epoch {
		t.Errorf("turned on again it has key %d, after %d", again.Epoch, second.Epoch)
	}
	if ring := network.SecretsKeysOf([]*network.Roster{roster(t, h.desktop)}, h.code.BoxKey()); !slices.Contains(ring, first) || !slices.Contains(ring, second) {
		t.Error("the recovery code doesn't open what was sealed before it was turned off")
	}
}

// copyOf are the versions m holds.
func (h *secretsHome) copyOf(m *Member) []network.SignedRoster {
	h.t.Helper()
	rs, err := m.Store.Rosters(0)
	h.must(err)
	return rs
}

// Two turn it on at the same moment: one is first, and the other is told to ask.
func TestTwoTurnSyncingOnAtOnce(t *testing.T) {
	h := newSecretsHome(t)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	who := []*Member{h.laptop, h.desktop}
	for i, m := range who {
		u := h.u(m)
		wg.Go(func() { errs[i] = m.TurnOnSecrets(ctxOf(t), u, m.SecretsNow()) })
	}
	wg.Wait()
	if errs[0] != nil {
		slices.Reverse(errs)
		slices.Reverse(who)
	}
	if errs[0] != nil || !errors.Is(errs[1], ErrSecretsOn) {
		t.Fatalf("they are told %v", errs)
	}
	h.sync()
	h.use()
	h.noLockout("turned on by two")
	if a := who[0].SecretsNow(); !a.Here || len(a.Readers) != 1 {
		t.Errorf("the first sees %+v", a)
	}
	if b := who[1].SecretsNow(); !b.On || b.Here {
		t.Errorf("the second sees %+v", b)
	}
}

// Two make the key that is due at the same moment, over and over: there is one
// key, each has it, and no number is used twice.
func TestTwoMakeTheKeyThatIsDueAtOnce(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop, h.third)
	h.must(h.third.TurnOffSecrets(ctxOf(t), h.u(h.third)))
	h.sync()
	var wg sync.WaitGroup
	did, errs := make([]bool, 2), make([]error, 2)
	for i, m := range []*Member{h.laptop, h.desktop} {
		u := h.u(m)
		wg.Go(func() { did[i], errs[i] = m.MendSecrets(ctxOf(t), u) })
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || did[0] == did[1] {
		t.Fatalf("they did %v, %v", did, errs)
	}
	h.sync()
	if a, b := h.seals(h.laptop), h.seals(h.desktop); a != b || a.Epoch != h.used[0].Epoch+1 {
		t.Errorf("they seal with keys %d and %d, the same: %v", a.Epoch, b.Epoch, a == b)
	}
	h.use()
	h.noLockout("made by two")
}

// A network that went two ways may have two keys with one number: whoever reads
// both sides gets both.
func TestTwoKeysWithOneNumber(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	held := roster(t, h.laptop)
	// Two new keys with one number, on two sides.
	side := func(m *Member, key ed25519.PrivateKey) (network.SignedRoster, network.NumberedKey) {
		var k network.SecretsKey
		sr := signedBy(t, held, key, func(r *network.Roster) {
			ring, err := m.SecretsKeys(h.u(m))
			h.must(err)
			k, err = network.NewSecrets(r, r.SecretsReaders(), ring, 0)
			h.must(err)
		})
		return sr, network.NumberedKey{Epoch: held.Secrets.Epoch + 1, Key: k}
	}
	a, keyA := side(h.laptop, h.admin)
	b, keyB := side(h.desktop, h.admin2)
	ra, rb := opened(t, a), opened(t, b)
	ring := network.SecretsKeysOf([]*network.Roster{held, ra, rb}, h.code.BoxKey())
	if !slices.Contains(ring, keyA) || !slices.Contains(ring, keyB) || len(ring.Of(keyA.Epoch)) != 2 {
		t.Errorf("of two keys with one number the code opens %d", len(ring.Of(keyA.Epoch)))
	}
}

// One that joined before there were vault keys asks. Both screens show the same
// four words, and a yes lets it in. It needs a yes from one that is let in.
func TestAskedWithFourWords(t *testing.T) {
	h := newSecretsHome(t)
	if _, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()); !errors.Is(err, ErrSecretsOff) {
		t.Errorf("asked with syncing off: %v", err)
	}
	h.on()
	h.sync()
	words, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow())
	h.must(err)
	if len(strings.Fields(words)) != 4 {
		t.Fatalf("the words are %q", words)
	}
	if again, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()); again != words || err != nil {
		t.Errorf("asked again the words are %q, %v", again, err)
	}
	h.sync()
	if asks := h.third.SecretsAsks(); len(asks) != 0 {
		t.Error("one that isn't let in is asked")
	}
	asks := h.laptop.SecretsAsks()
	if len(asks) != 1 || asks[0].Device != h.desktop.Info.Device || asks[0].Words() != words || asks[0].Known || asks[0].Another {
		t.Fatalf("the laptop is asked %+v", asks)
	}
	if err := h.third.GiveSecrets(ctxOf(t), h.u(h.third), asks[0].Device, asks[0].Vault); !errors.Is(err, ErrNotReader) {
		t.Errorf("one that isn't let in lets another in: %v", err)
	}
	h.must(h.laptop.GiveSecrets(ctxOf(t), h.u(h.laptop), asks[0].Device, asks[0].Vault))
	h.sync()
	if h.seals(h.desktop) != h.seals(h.laptop) {
		t.Error("they seal with different keys")
	}
	if len(h.laptop.SecretsAsks()) != 0 {
		t.Error("the question stands after the yes")
	}
	if _, err := h.desktop.MendSecrets(ctxOf(t), h.u(h.desktop)); err != nil || h.desktop.Told().SecretsAsk != nil {
		t.Errorf("the desktop asks still: %v", err)
	}
	// Taken back, it is gone.
	_, err = h.third.AskSecrets(ctxOf(t), h.u(h.third), h.third.SecretsNow())
	h.must(err)
	h.sync()
	if len(h.laptop.SecretsAsks()) != 1 {
		t.Error("the third's question didn't come")
	}
	h.must(h.third.StopAsking(ctxOf(t)))
	h.sync()
	if len(h.laptop.SecretsAsks()) != 0 {
		t.Error("the question stands after it was taken back")
	}
}

// A question that couldn't be written, as the computer lacked the network's data
// key just then, isn't kept as asked: what the computer says it asks is what the
// others are asked, or else its user can ask again. Kept, it waited for a yes that
// nobody was ever asked for (#519).
func TestAQuestionNotWrittenIsNotAsked(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	h.sync()
	// The desktop loses its data keys for a while, as one put back in the network
	// before anybody gave it the key.
	keys, aside := filepath.Join(h.desktop.Dir, storeDir, "keys"), filepath.Join(t.TempDir(), "keys")
	h.must(os.Rename(keys, aside))
	h.must(os.Mkdir(keys, 0o700))
	if _, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()); !errors.Is(err, network.ErrNoKey) {
		t.Fatalf("asked without the data key: %v", err)
	}
	h.must(os.Remove(keys))
	h.must(os.Rename(aside, keys))
	h.sync()
	if h.desktop.Told().SecretsAsk == nil {
		return
	}
	if asks := h.laptop.SecretsAsks(); len(asks) != 1 || asks[0].Device != h.desktop.Info.Device {
		t.Fatalf("the desktop says that it asks, and the laptop is asked %+v", asks)
	}
}

// A join brings the vault key, so the yes that lets a computer in to the network
// may let it in to the secrets. Said no to then, its question later needs no
// words, unless it comes with another key.
func TestAJoinBringsItsVaultKey(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	admins := map[*Member]ed25519.PrivateKey{}
	joins := func(name string, vault *ecdh.PrivateKey) (*Member, network.Enrolment) {
		admin := adminKey(t)
		inv, err := h.laptop.Invite(ctxOf(t), network.RoleAdmin, time.Now())
		h.must(err)
		req := JoinRequest{Link: inv.Link, DeviceName: name, Admin: admin.Public().(ed25519.PublicKey), AdminItem: "a"}
		if vault != nil {
			req.Vault, req.VaultItem = vault.PublicKey(), "v"
		}
		m, err := Join(ctxOf(t), t.TempDir(), req, time.Now())
		h.must(err)
		admins[m] = admin
		m.SetHubAt(h.oldAddr(), h.old.at)
		e, ok, err := h.laptop.Enrolment(ctxOf(t), inv.Invite.ID(), time.Now())
		if !ok || err != nil {
			t.Fatal(ok, err)
		}
		return m, e
	}
	in := func(m *Member) {
		if ok, err := m.Approved(ctxOf(t)); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	first, second := newVault(t), newVault(t)
	m, e := joins("with", first)
	h.must(h.laptop.ApproveWithSecrets(ctxOf(t), e, h.u(h.laptop)))
	in(m)
	if ring, err := m.SecretsKeys(Unlocked{Vault: first}); err != nil || ring[0] != h.seals(h.laptop) || m.Info.VaultItem != "v" {
		t.Errorf("let in with the join it is told %v", err)
	}

	m, e = joins("without", second)
	h.must(h.laptop.Approve(ctxOf(t), e, h.admin))
	in(m)
	if _, err := m.SecretsKeys(Unlocked{Vault: second}); !errors.Is(err, ErrNotReader) {
		t.Errorf("let in to the network alone it is told %v", err)
	}
	_, err := m.AskSecrets(ctxOf(t), Unlocked{Admin: admins[m], Vault: second}, m.SecretsNow())
	h.must(err)
	h.sync()
	if a := h.laptop.SecretsAsks(); len(a) != 1 || !a[0].Known || a[0].Another {
		t.Fatalf("its question is %+v", a)
	}
	_, err = m.AskSecrets(ctxOf(t), Unlocked{Admin: admins[m], Vault: newVault(t)}, m.SecretsNow())
	h.must(err)
	h.sync()
	if a := h.laptop.SecretsAsks(); len(a) != 1 || a[0].Known || !a[0].Another {
		t.Fatalf("with another key its question is %+v", a)
	}

	_, e = joins("older", nil)
	version := roster(t, h.laptop).Version
	if err := h.laptop.ApproveWithSecrets(ctxOf(t), e, h.u(h.laptop)); !errors.Is(err, ErrNoVaultKey) || roster(t, h.laptop).Version != version {
		t.Errorf("one with no vault key is let in to the secrets: %v", err)
	}
}

// A computer is removed by one that can't open the secrets: the next that can,
// and is unlocked, makes the new key. The one removed reads nothing made after,
// with all it has and all it is given later.
func TestARemovedComputerReadsNothingAfter(t *testing.T) {
	for _, by := range []string{"one let in", "one not let in", "one let in and locked", "the sheet"} {
		t.Run(by, func(t *testing.T) {
			h := newSecretsHome(t)
			h.on(h.desktop)
			stolen, before := h.desktop, h.seals(h.desktop)
			m, req := h.laptop, RemoveRequest{Device: stolen.Info.Device, Admin: h.admin}
			code := h.code
			switch by {
			case "one let in":
				req.Vault = h.has[m][0]
			case "one not let in":
				m, req.Admin = h.third, h.admin3
			case "the sheet":
				req.Admin, req.Code, req.Look = nil, &h.code, shownTo(t, m)
			}
			out, err := m.Remove(ctxOf(t), req)
			h.must(err)
			if req.Code != nil {
				code = out.Code
				h.codes = append(h.codes, code)
			}
			h.sync()
			due := by == "one not let in" || by == "one let in and locked"
			if now := h.laptop.SecretsNow(); now.Due != due || len(now.Readers) != 1 {
				t.Errorf("after the removal it stands %+v", now)
			}
			if got := roster(t, h.laptop).Secrets.Readers; len(got) != 1 {
				t.Errorf("the roster has %d lines for the secrets", len(got))
			}
			if _, err := h.ringOf(h.laptop); due != errors.Is(err, ErrSecretsDue) {
				t.Errorf("the laptop is told %v", err)
			}
			if did, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop)); did != due || err != nil {
				t.Errorf("the new key was made: %v, %v", did, err)
			}
			h.sync()
			after := h.seals(h.laptop)
			if after == before || after.Epoch != before.Epoch+1 {
				t.Fatalf("the key is %d, after %d", after.Epoch, before.Epoch)
			}
			h.use()
			// All that was ever signed, and all its keys.
			var rs []*network.Roster
			for _, sr := range h.copyOf(h.laptop) {
				rs = append(rs, opened(t, sr))
			}
			with := append(slices.Clone(h.has[stolen]), stolen.Keys.Box)
			if ring := network.SecretsKeysOf(rs, with...); !slices.Contains(ring, before) || slices.Contains(ring, after) {
				t.Error("the stolen computer opens what it shouldn't, or not what it had")
			}
			if ring := network.SecretsKeysOf(rs, code.BoxKey()); !slices.Contains(ring, before) || !slices.Contains(ring, after) {
				t.Error("the recovery code doesn't open all of it")
			}
			if by == "the sheet" {
				if ring := network.SecretsKeysOf(rs, h.code.BoxKey()); slices.Contains(ring, after) {
					t.Error("the old recovery code opens the key made after")
				}
			}
			h.desktop = h.third // The one removed is out of the checks.
			h.noLockout("after the removal")
		})
	}
}

// The recovery sheet isn't used on a server while the secrets are synced, as it
// would have to open them there. Its user may go on without them.
func TestNoServerOpensTheSecrets(t *testing.T) {
	h := newSecretsHome(t)
	box := join(t, h.laptop, h.admin, network.RoleServer, "box")
	box.SetHubAt(h.oldAddr(), h.old.at)
	h.sync()
	syncOK(t, box)
	// A server can turn nothing on, ask nothing, and be let in by nobody.
	vault := newVault(t)
	if err := box.TurnOnSecrets(ctxOf(t), Unlocked{Admin: adminKey(t), Vault: vault}, box.SecretsNow()); !errors.Is(err, errSecretsRole) {
		t.Errorf("a server turns it on: %v", err)
	}
	h.on()
	syncOK(t, box)
	if _, err := box.AskSecrets(ctxOf(t), Unlocked{Admin: adminKey(t), Vault: vault}, box.SecretsNow()); !errors.Is(err, errSecretsRole) {
		t.Errorf("a server asks: %v", err)
	}
	vk, err := box.VaultKeyOf(Unlocked{Admin: adminKey(t), Vault: vault})
	h.must(err)
	if err := h.laptop.GiveSecrets(ctxOf(t), h.u(h.laptop), box.Info.Device, vk); err == nil {
		t.Error("a server is let in")
	}
	before := roster(t, box).Version
	remove := func(end bool) error {
		_, err := box.Remove(ctxOf(t), RemoveRequest{Device: h.third.Info.Device, Code: &h.code, Look: shownTo(t, box), EndSecrets: end})
		return err
	}
	if err := remove(false); !errors.Is(err, ErrSecretsServer) {
		t.Fatalf("the sheet on a server: %v", err)
	}
	if v := roster(t, box).Version; v != before {
		t.Errorf("refused, it signed %d versions", v-before)
	}
	if _, ok := box.readRotation(); ok {
		t.Error("refused, it kept a new code")
	}
	h.must(remove(true))
	if r := roster(t, box); r.Secrets != nil {
		t.Error("gone on without the secrets, the roster names them still")
	}
	// With syncing off a server's use of the sheet is as it was.
	h2 := newSecretsHome(t)
	box = join(t, h2.laptop, h2.admin, network.RoleServer, "box")
	box.SetHubAt(h2.oldAddr(), h2.old.at)
	h2.sync()
	syncOK(t, box)
	if _, err := box.Remove(ctxOf(t), RemoveRequest{Device: h2.third.Info.Device, Code: &h2.code, Look: shownTo(t, box)}); err != nil {
		t.Errorf("with syncing off a server's sheet fails: %v", err)
	}
}

// The last computer let in is stolen. The sheet, on one that isn't, removes it,
// and lets its computer in to all there was. Without that the secrets wait for
// the sheet.
func TestTheLastReaderIsStolen(t *testing.T) {
	for _, in := range []bool{true, false} {
		h := newSecretsHome(t)
		h.on()
		before := h.seals(h.laptop)
		look, err := h.desktop.Look(ctxOf(t), "")
		h.must(err)
		look.Drop(h.laptop.Info.Device)
		use := SheetUse{Look: look, Code: h.code}
		if in {
			vk, err := h.desktop.VaultKeyOf(h.u(h.desktop))
			h.must(err)
			use.LetIn = &vk
		} else {
			// Its user is told first that nobody could open them.
			was := roster(t, h.desktop).Version
			if _, err := h.desktop.UseSheet(ctxOf(t), use); !errors.Is(err, ErrSecretsNobody) || roster(t, h.desktop).Version != was {
				t.Fatalf("with nobody left who opens them the sheet says %v", err)
			}
			use.Nobody = true
		}
		out, err := h.desktop.UseSheet(ctxOf(t), use)
		h.must(err)
		ring, err := h.ringOf(h.desktop)
		now := h.desktop.SecretsNow()
		if in {
			if err != nil || !slices.Contains(ring, before) || ring[0] == before || !now.Here || now.Orphaned {
				t.Errorf("let in with the sheet it opens %d keys, %v, and stands %+v", len(ring), err, now)
			}
			continue
		}
		if !now.Orphaned || now.On || len(ring) != 0 {
			t.Errorf("with nobody left it stands %+v, and opens %d keys", now, len(ring))
		}
		if ring := network.SecretsKeysOf([]*network.Roster{roster(t, h.desktop)}, out.Code.BoxKey()); !slices.Contains(ring, before) {
			t.Error("the new sheet doesn't open what is left")
		}
		// Whoever turns it on then starts anew.
		h.must(h.desktop.TurnOnSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow()))
		if ring, err := h.ringOf(h.desktop); err != nil || len(ring) != 1 || ring[0].Key == before.Key {
			t.Errorf("turned on anew it opens %d keys, %v", len(ring), err)
		}
	}
}

// New keys for a computer, by a kakel that gives no new vault key: it is out,
// the others make the new key, and it asks again.
func TestNewKeysWithoutAVaultKey(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	admin := adminKey(t)
	if took, err := h.laptop.ReplaceKeys(ctxOf(t), h.admin, admin, "new"); !took || err != nil {
		t.Fatal(took, err)
	}
	h.admin = admin
	h.sync()
	if a, b := h.laptop.SecretsNow(), h.desktop.SecretsNow(); a.Here || !b.Here || !b.Due {
		t.Fatalf("it stands %+v and %+v", a, b)
	}
	if did, err := h.desktop.MendSecrets(ctxOf(t), h.u(h.desktop)); !did || err != nil {
		t.Fatal(did, err)
	}
	h.sync()
	_, err := h.laptop.AskSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow())
	h.must(err)
	h.sync()
	asks := h.desktop.SecretsAsks()
	if len(asks) != 1 {
		t.Fatalf("it asks %d times", len(asks))
	}
	h.must(h.desktop.GiveSecrets(ctxOf(t), h.u(h.desktop), asks[0].Device, asks[0].Vault))
	h.sync()
	if h.seals(h.laptop) != h.seals(h.desktop) {
		t.Error("they seal with different keys")
	}
}

// The old vault key opens nothing made after new ones took its place, and its
// item is to be dropped.
func TestTheOldVaultKeyIsDone(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	h.must(h.laptop.SetVaultItem("old vault"))
	old, vault := h.has[h.laptop][0], newVault(t)
	took, err := h.laptop.ReplaceKeysWith(ctxOf(t), KeyReplacement{Unlocked: h.u(h.laptop), Admin: adminKey(t), AdminItem: "new admin", Vault: vault, VaultItem: "new vault"})
	if !took || err != nil {
		t.Fatal(took, err)
	}
	ring, err := h.laptop.SecretsKeys(Unlocked{Vault: vault})
	if err != nil || len(ring) != 2 {
		t.Fatalf("the new one opens %d keys, %v", len(ring), err)
	}
	if was, _ := h.laptop.SecretsKeys(Unlocked{Vault: old}); slices.Contains(was, ring[0]) {
		t.Error("the old one opens the new key")
	}
	if left := h.laptop.TakeLeftovers(); h.laptop.Info.VaultItem != "new vault" || !slices.Contains(left.DropAdminItems, "old vault") {
		t.Errorf("its item is %q, and to drop are %q", h.laptop.Info.VaultItem, left.DropAdminItems)
	}
}

// A thief has a laptop with its secrets locked: its device key and the data key.
// They read none of the secrets, and change nothing of who does. All they can
// do is ask, and that shows another key than the computer had.
func TestAThiefWithALockedLaptop(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	before := roster(t, h.laptop)
	stolen, theirs := h.desktop, newVault(t)
	line, _ := before.Device(stolen.Info.Device)
	vk, err := network.SignVaultKey(stolen.Info.Network, theirs.PublicKey(), line.Admin, stolen.Keys.Device)
	h.must(err)
	for what, with := range map[string][]*ecdh.PrivateKey{"its box key": {stolen.Keys.Box}, "a vault key of their own": {theirs}} {
		if ring, err := stolen.SecretsKeys(Unlocked{Vault: with[0]}); len(ring) != 0 || err == nil {
			t.Errorf("with %s they open %d keys", what, len(ring))
		}
	}
	// Signed with the only key they have.
	c := stolen.clientAs(before.Relays[0], stolen.Keys.Device)
	defer c.Close()
	for what, edit := range map[string]func(r *network.Roster){
		"their vault key": func(r *network.Roster) {
			i := slices.IndexFunc(r.Secrets.Readers, func(x network.SecretsReader) bool { return x.Device == stolen.Info.Device })
			r.Secrets.Readers[i].Vault = vk
		},
		"a new key": func(r *network.Roster) {
			_, err := network.NewSecrets(r, []network.SecretsReader{{Device: stolen.Info.Device, Vault: vk}}, nil, 0)
			h.must(err)
		},
		"none": func(r *network.Roster) { r.Secrets = nil },
	} {
		sr := signedBy(t, before, stolen.Keys.Device, edit)
		if err := func() error {
			_, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: before.Version, Rosters: []network.SignedRoster{sr}})
			return err
		}(); err == nil {
			t.Errorf("the hub takes %s", what)
		}
		if err := h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{sr}); err == nil && roster(t, h.laptop).Version != before.Version {
			t.Errorf("the laptop takes %s", what)
		}
	}
	if err := stolen.GiveSecrets(ctxOf(t), Unlocked{Admin: stolen.Keys.Device, Vault: theirs}, h.third.Info.Device, vk); err == nil {
		t.Error("they let another in")
	}
	h.must(stolen.sayAsk(&VaultAsk{Vault: vk, Nonce: make([]byte, 16), At: time.Now().Unix()}))
	h.sync()
	asks := h.laptop.SecretsAsks()
	if len(asks) != 1 || !asks[0].Another || asks[0].Known {
		t.Errorf("their question is %+v", asks)
	}
}

// What is written to the log, through all of it, names no key, no code, none of
// the words, and no item of the store.
func TestNothingSecretIsLogged(t *testing.T) {
	var mu sync.Mutex
	var out bytes.Buffer
	log.SetOutput(writerFunc(func(b []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return out.Write(b)
	}))
	defer log.SetOutput(os.Stderr)

	h := newSecretsHome(t)
	h.on(h.desktop)
	h.must(h.laptop.SetVaultItem("item-of-the-vault-key"))
	words, err := h.third.AskSecrets(ctxOf(t), h.u(h.third), h.third.SecretsNow())
	h.must(err)
	h.sync()
	// A vault key that opens nothing, a removal while locked, the key made
	// after, a sheet, and new keys.
	broken := Unlocked{Admin: h.admin, Vault: newVault(t)}
	if _, err := h.laptop.SecretsKeys(broken); err == nil {
		t.Error("a key that isn't let in opens")
	}
	_, err = h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.third.Info.Device, Admin: h.admin, Vault: broken.Vault})
	h.must(err)
	did, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
	if err != nil {
		t.Fatal(did, err)
	}
	h.use()
	used, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: *shownTo(t, h.laptop), Code: h.code})
	h.must(err)
	_, err = h.laptop.ReplaceKeysWith(ctxOf(t), KeyReplacement{Unlocked: broken, Admin: adminKey(t), AdminItem: "item-of-the-admin-key", Vault: newVault(t), VaultItem: "item-two"})
	h.must(err)
	h.sync()
	h.use()

	mu.Lock()
	said := out.String()
	mu.Unlock()
	if !strings.Contains(said, "synced secrets") {
		t.Fatalf("nothing was logged about them, so this says nothing:\n%s", said)
	}
	secret := [][]byte{[]byte(words), []byte("item-of-the"), []byte("item-two"), []byte(h.code.String()), []byte(used.Code.String())}
	for _, ks := range h.has {
		for _, k := range ks {
			secret = append(secret, k.Bytes())
		}
	}
	for _, k := range h.used {
		secret = append(secret, k.Key[:])
	}
	for _, s := range secret {
		for _, as := range []string{string(s), hex.EncodeToString(s), base64.StdEncoding.EncodeToString(s), base64.RawURLEncoding.EncodeToString(s)} {
			if strings.Contains(said, as) {
				t.Errorf("the log has %q", as)
			}
		}
	}
	for _, w := range strings.Fields(words) {
		if strings.Contains(said, w+" ") && len(w) > 5 {
			t.Logf("the log has the word %q, which may be chance", w)
		}
	}
}

// The user's other computers tell when one is let in or out, and its line in the
// sheet's list says who let it in. One that is removed, or has new keys, is told
// as that and nothing more.
func TestWhoOpensTheSecretsIsTold(t *testing.T) {
	h := newSecretsHome(t)
	kinds := func(since *network.Roster) []string {
		var out []string
		for _, n := range h.third.News(since, nil) {
			if n.Kind == NewsSecrets || n.Kind == NewsSecretsOff {
				out = append(out, map[NewsKind]string{NewsSecrets: "in ", NewsSecretsOff: "out "}[n.Kind]+n.Device.ID)
			}
		}
		return out
	}
	start := roster(t, h.third)
	h.on(h.desktop)
	row := shownTo(t, h.third).Row(h.desktop.Info.Device)
	if row == nil || !row.Secrets || len(row.Gave.Line) == 0 || row.Gave.Line[0] != h.laptop.Info.Device {
		t.Errorf("the desktop's row is %+v", row)
	}
	if row := shownTo(t, h.third).Row(h.third.Info.Device); row.Secrets {
		t.Error("the third's row says that it opens them")
	}
	lap, desk := h.laptop.Info.Device, h.desktop.Info.Device
	h.must(h.desktop.TurnOffSecrets(ctxOf(t), h.u(h.desktop)))
	h.sync()
	_, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
	h.must(err)
	h.sync()
	if got, want := kinds(start), []string{"in " + lap, "in " + desk, "out " + desk}; !slices.Equal(got, want) {
		t.Errorf("told is %q, not %q", got, want)
	}
	before := roster(t, h.third)
	vault := newVault(t)
	_, err = h.laptop.ReplaceKeysWith(ctxOf(t), KeyReplacement{Unlocked: h.u(h.laptop), Admin: adminKey(t), Vault: vault})
	h.must(err)
	h.sync()
	if got := kinds(before); len(got) != 0 {
		t.Errorf("with new keys told is %q", got)
	}
}

type writerFunc func(b []byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// The network was lost, with every computer that could open the secrets. The
// sheet on a new one opens them all.
func TestARecoveryOpensTheSecrets(t *testing.T) {
	for _, in := range []bool{true, false} {
		h := newLostHome(t)
		vault := newVault(t)
		u := Unlocked{Admin: h.admin, Vault: vault}
		if err := h.laptop.TurnOnSecrets(ctxOf(t), u, h.laptop.SecretsNow()); err != nil {
			t.Fatal(err)
		}
		was, err := h.laptop.SecretsKeys(u)
		if err != nil {
			t.Fatal(err)
		}
		syncOK(t, h.box)
		r := rescue(t, h.sheet.Code)
		o := h.rescueHub(r)
		asksNew(t, h.box)
		old, ok := r.Old(h.sheet.SheetFacts)
		if !ok {
			t.Fatal("the copy names no hub")
		}
		look, err := r.Look(ctxOf(t), old.Address)
		if err != nil {
			t.Fatal(err)
		}
		look.Drop(h.laptop.Info.Device, h.desktop.Info.Device)
		// Read before it has joined, as the plan says.
		if ring := network.SecretsKeysOf([]*network.Roster{look.Top}, h.sheet.Code.BoxKey()); !slices.Contains(ring, was[0]) {
			t.Error("the code doesn't open the secrets before the computer joined")
		}
		o.m = &Member{Info: Info{Device: r.Member().Info.Device}}
		fresh := newVault(t)
		req := RescueSign{Look: look, Admin: adminKey(t), Old: old.Address, Hub: o.entry(h.sheet.Port), Door: h.sheet.Door}
		if in {
			req.Vault, req.VaultItem = fresh.PublicKey(), "vault"
		} else {
			if _, _, err := r.Sign(ctxOf(t), req); !errors.Is(err, ErrSecretsNobody) {
				t.Fatalf("with nobody left who opens them the recovery says %v", err)
			}
			req.Nobody = true
		}
		m, out, err := r.Sign(ctxOf(t), req)
		if err != nil {
			t.Fatal(err)
		}
		ring, err := m.SecretsKeys(Unlocked{Vault: fresh})
		if in && (err != nil || !slices.Contains(ring, was[0]) || ring[0] == was[0] || m.Info.VaultItem != "vault") {
			t.Errorf("the new computer opens %d keys, %v", len(ring), err)
		}
		if !in && (len(ring) != 0 || !m.SecretsNow().Orphaned) {
			t.Errorf("not let in, it opens %d keys, and stands %+v", len(ring), m.SecretsNow())
		}
		if ring := network.SecretsKeysOf([]*network.Roster{roster(t, m)}, codeOf(t, m, out).BoxKey()); !slices.Contains(ring, was[0]) {
			t.Error("the new code doesn't open what was sealed before")
		}
	}
}

// codeOf is the new recovery code after a recovery.
func codeOf(t *testing.T, m *Member, out Removal) network.RecoveryCode {
	t.Helper()
	if c, ok := m.NewCode(); ok {
		return c
	}
	return out.Code
}

// What an older kakel doesn't know is carried on, byte for byte the same.
func TestTheSecretsAreReadAsWritten(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	srs := h.copyOf(h.laptop)
	data := srs[len(srs)-1].Data
	var r network.Roster
	h.must(json.Unmarshal(data, &r))
	back, err := json.Marshal(&r)
	h.must(err)
	if !bytes.Equal(back, data) {
		t.Errorf("read and written again the roster differs:\n%s\n%s", data, back)
	}
}

// A thief had a computer that was let in. Before it was removed they made one key,
// with made-up keys from before in it, half of them with the lowest number and half
// with high ones. The next honest key has to have all that the user's computers
// sealed with: who is let in later, and the new recovery sheet, have nothing else.
func TestMadeUpKeysPushOutNoRealOnes(t *testing.T) {
	h := newSecretsHome(t)
	h.must(h.laptop.TurnOnSecrets(ctxOf(t), h.u(h.laptop), h.laptop.SecretsNow()))
	h.must(h.laptop.TurnOffSecrets(ctxOf(t), h.u(h.laptop)))
	h.on(h.third)
	first := h.seals(h.laptop)
	fake := func(n int) (out network.SecretsRing) {
		for i := range n {
			var k network.SecretsKey
			binary.BigEndian.PutUint64(k[8:], uint64(i+1))
			epoch := uint64(1)
			if i%2 == 0 {
				epoch = 1 << 30
			}
			out = append(out, network.NumberedKey{Epoch: epoch, Key: k})
		}
		return out
	}
	if took := h.thiefPush(h.third, func(r *network.Roster) ed25519.PrivateKey {
		_, err := network.NewSecrets(r, r.SecretsReaders(), fake(2048), 0)
		h.must(err)
		return h.admin3
	}); took != 1 {
		t.Fatal("the rules refuse it")
	}
	h.sync()
	h.removedByKey(h.third)
	_, err := h.laptop.MendSecrets(ctxOf(t), h.u(h.laptop))
	h.must(err)
	if ring, err := h.laptop.SecretsKeys(h.u(h.laptop)); err != nil || !slices.Contains(ring, first) {
		t.Fatalf("the laptop itself: %v", err)
	}
	// The desktop is let in now, and has nothing but the newest version.
	h.letIn(h.laptop, h.desktop)
	if ring, err := h.desktop.SecretsKeys(h.u(h.desktop)); err != nil || !slices.Contains(ring, first) {
		t.Errorf("with the thief gone, who is let in opens %d keys, and not the key %d that the laptop sealed with: %v", len(ring), first.Epoch, err)
	}
	// The sheet, and then the next sheet on a computer that has no vault key.
	look := shownTo(t, h.laptop)
	u := h.u(h.laptop)
	out, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code, Vaults: u.vaults(), Admin: h.laptop.ownAdmin(u.Admin)})
	h.must(err)
	if ring := network.SecretsKeysOf([]*network.Roster{roster(t, h.laptop)}, out.Code.BoxKey()); !slices.Contains(ring, first) {
		t.Errorf("the new sheet opens %d keys, and not the key %d", len(ring), first.Epoch)
	}
}
