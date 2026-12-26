package netmember

import (
	"crypto/ed25519"
	"errors"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
)

// What the recovery sheet's list says of the synced secrets, and who is let in after
// it.

// The list that the sheet signs says of this computer what becomes of it too
// (promise C). Where none of those let in stays, the sheet lets this one in.
func TestTheListSaysThatThisComputerIsLetIn(t *testing.T) {
	for _, what := range []string{"never let in", "cut off by a thief"} {
		t.Run(what, func(t *testing.T) {
			h := newSecretsHome(t)
			m := h.desktop
			if what == "never let in" {
				h.on()
			} else {
				m = h.laptop
				h.on()
				h.cutOff([]*Member{h.laptop}, true)
				h.sync()
			}
			gone := h.laptop
			if m == h.laptop {
				gone = h.third
			}
			look := shownTo(t, m)
			look.Drop(gone.Info.Device)
			u := h.u(m)
			_, err := m.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code, Admin: m.ownAdmin(u.Admin), Vaults: u.vaults(), IfNobody: m.ownVault(u)})
			h.must(err)
			w, reads := look.Row(m.Info.Device), m.readsIn(roster(t, m))
			if w.Secrets != reads {
				t.Errorf("the row of this computer says that it may open the secrets: %v, and that it loses them: %v. After the sheet it may: %v", w.Secrets, w.SecretsEnd, reads)
			}
		})
	}
}

// The hub's computer, the only one let in, is dead. Another takes the hub over with
// the sheet, with its secrets open, and leaves the dead one out of the list. As in
// a removal with the sheet, either somebody is let in after it, or it is said.
func TestAHubTakenOverLeavesSomebodyLetIn(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	look := shownTo(t, h.desktop)
	look.Drop(h.laptop.Info.Device)
	old, port := h.oldAddr(), h.old.line.Port
	_ = h.old.srv.Close()
	o := hubOf(t, h.desktop)
	o.gather(port)
	err := h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: o.entry(port), Code: &h.code, Look: look, Admin: h.admin2})
	if err != nil {
		t.Logf("it says: %v", err)
		return
	}
	if now := h.desktop.SecretsNow(); now.Orphaned {
		t.Errorf("nobody is let in any more, and nobody was told: %+v", now)
	}
}

// The list was shown, and then another computer was let in to the secrets. The sheet
// signs the list: that one isn't let in after it, and those are whose rows say so.
func TestTheSheetLetsInWhoTheListNames(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	look := shownTo(t, h.laptop)
	h.letIn(h.laptop, h.desktop)
	u := h.u(h.laptop)
	_, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: *look, Code: h.code, Admin: h.laptop.ownAdmin(u.Admin), Vaults: u.vaults(), IfNobody: h.laptop.ownVault(u)})
	h.must(err)
	now := roster(t, h.laptop)
	for _, w := range look.Rows {
		if w.Kind != SheetKakel {
			continue
		}
		if _, reads := now.Secrets.Reader(w.ID); reads != w.Secrets {
			t.Errorf("the row of %s says that it may open the secrets %v, and after the sheet that is %v", w.ID, w.Secrets, reads)
		}
	}
	if h.seals(h.laptop).Epoch <= 1 {
		t.Error("no new key was made")
	}
}

// The network went two ways. On the other side is the laptop, the only one let in,
// and the sheet is used on the desktop without it. The desktop is let in, or its user
// says first that nobody is.
func TestASplitSettledLeavesSomebodyLetIn(t *testing.T) {
	for _, unlocked := range []bool{true, false} {
		h := newSecretsHome(t)
		h.on()
		first := h.seals(h.laptop)
		h.must(h.desktop.Store.PutRoster(signedBy(t, roster(t, h.desktop), h.admin2, func(r *network.Roster) { r.PhoneNames = !r.PhoneNames })))
		h.thiefPush(h.laptop, func(r *network.Roster) ed25519.PrivateKey {
			r.Drop(h.third.Info.Device)
			return h.admin
		})
		look := shownTo(t, h.desktop)
		if !look.Parted {
			t.Fatal("the network didn't go two ways")
		}
		look.Drop(h.laptop.Info.Device)
		u := Unlocked{}
		if unlocked {
			u = h.u(h.desktop)
		}
		_, err := h.desktop.HealSplit(ctxOf(t), h.code, look, u, false)
		if !unlocked {
			if !errors.Is(err, ErrSecretsNobody) || roster(t, h.desktop).Version > look.Top.Version {
				t.Fatalf("with its secrets locked it says %v", err)
			}
			_, err = h.desktop.HealSplit(ctxOf(t), h.code, look, u, true)
		}
		h.must(err)
		if now := h.desktop.SecretsNow(); now.Here != unlocked || now.Orphaned == unlocked {
			t.Errorf("unlocked %v, after it it stands %+v", unlocked, now)
		}
		if ring, err := h.desktop.SecretsKeys(h.u(h.desktop)); unlocked && (err != nil || !slices.Contains(ring, first)) {
			t.Errorf("the desktop opens %d keys: %v", len(ring), err)
		}
	}
}

// The hub taken over with the secrets locked: nothing is done before its user says
// that nobody is to be let in.
func TestAHubTakenOverAsksFirst(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	look := shownTo(t, h.desktop)
	look.Drop(h.laptop.Info.Device)
	old, port := h.oldAddr(), h.old.line.Port
	_ = h.old.srv.Close()
	o := hubOf(t, h.desktop)
	o.gather(port)
	req := TakeOverHub{Old: old, Hub: o.entry(port), Code: &h.code, Look: look}
	if err := h.desktop.TakeOverHub(ctxOf(t), req); !errors.Is(err, ErrSecretsNobody) || roster(t, h.desktop).Version > look.Top.Version {
		t.Fatalf("with its secrets locked it says %v", err)
	}
	u := h.u(h.desktop)
	req.Admin, req.Vault = u.Admin, u.Vault
	h.must(h.desktop.TakeOverHub(ctxOf(t), req))
	if now := h.desktop.SecretsNow(); !now.Here || now.Unagreed || !look.Row(h.desktop.Info.Device).Secrets {
		t.Errorf("with its vault key it stands %+v", now)
	}
}

// A laptop that could open the synced secrets is stolen, and the desktop takes the
// hub over with the sheet, leaving it out. What is sealed after is sealed with a new
// key, which the one left out never had (#475).
func TestAHubTakenOverMakesANewSecretsKey(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop, h.third)
	before := h.seals(h.desktop)
	look := shownTo(t, h.desktop)
	look.Drop(h.laptop.Info.Device)
	old, port := h.oldAddr(), h.old.line.Port
	_ = h.old.srv.Close()
	o := hubOf(t, h.desktop)
	o.gather(port)
	u := h.u(h.desktop)
	h.must(h.desktop.TakeOverHub(ctxOf(t), TakeOverHub{Old: old, Hub: o.entry(port), Code: &h.code, Look: look,
		Admin: u.Admin, Vault: u.Vault, OldVaults: u.Old}))
	r := roster(t, h.desktop)
	if _, in := r.Secrets.Reader(h.laptop.Info.Device); in {
		t.Fatal("the laptop left out may still open the secrets")
	}
	after := h.seals(h.desktop)
	if after.Epoch <= before.Epoch {
		t.Errorf("the desktop seals with key %d after it, as before", after.Epoch)
	}
	if ring, _ := h.ringOf(h.laptop); slices.Contains(ring, after) {
		t.Error("the laptop left out has the new key")
	}
}
