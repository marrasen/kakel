package netmember

import (
	"testing"
)

// A no to a computer that asks to be let in reaches that computer, which can
// say who refused, and the one that refused isn't asked the same question
// again. To ask again is a new question, which is asked.
func TestARefusalReachesTheComputerThatAsked(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	h.sync()
	_, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow())
	h.must(err)
	h.sync()
	if _, ok := h.desktop.SecretsRefused(); ok {
		t.Fatal("refused before anybody said no")
	}
	asks := h.laptop.SecretsAsks()
	if len(asks) != 1 {
		t.Fatalf("the laptop is asked %+v", asks)
	}
	h.must(h.laptop.RefuseSecrets(ctxOf(t), asks[0]))
	if len(h.laptop.SecretsAsks()) != 0 {
		t.Error("the laptop is asked again after its no")
	}
	h.sync()
	by, ok := h.desktop.SecretsRefused()
	if !ok || by != h.laptop.Info.Device {
		t.Fatalf("the desktop hears %q refused, %v", by, ok)
	}
	if len(h.laptop.SecretsAsks()) != 0 {
		t.Error("the laptop is asked again after a sync")
	}
	// Asking again is a new question.
	h.must(h.desktop.StopAsking(ctxOf(t)))
	_, err = h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow())
	h.must(err)
	h.sync()
	if _, ok := h.desktop.SecretsRefused(); ok {
		t.Error("the new question is refused already")
	}
	if len(h.laptop.SecretsAsks()) != 1 {
		t.Error("the laptop isn't asked the new question")
	}
}

// One computer refuses and another lets in at the same moment: the computer
// that asked takes its question back, as it was refused, and is let in all
// the same. Its user's yes stands, so it syncs, rather than saying it can't
// tell whether its user agreed and syncing none.
func TestARefusalAndAYesAtOnceLeaveTheYes(t *testing.T) {
	h := newSecretsHome(t)
	h.on(h.desktop)
	h.sync()
	_, err := h.third.AskSecrets(ctxOf(t), h.u(h.third), h.third.SecretsNow())
	h.must(err)
	h.sync()
	at := func(m *Member) SecretsAsk {
		t.Helper()
		asks := m.SecretsAsks()
		if len(asks) != 1 {
			t.Fatalf("%s is asked %+v", m.Info.DeviceName, asks)
		}
		return asks[0]
	}
	no, yes := at(h.desktop), at(h.laptop)
	// The third hears of the no, then the yes is given, and the third takes
	// its question back before it has synced the yes.
	h.must(h.desktop.RefuseSecrets(ctxOf(t), no))
	syncOK(t, h.desktop)
	syncOK(t, h.third)
	if by, ok := h.third.SecretsRefused(); !ok || by != h.desktop.Info.Device {
		t.Fatalf("the third hears %q refused, %v", by, ok)
	}
	h.must(h.laptop.GiveSecrets(ctxOf(t), h.u(h.laptop), yes.Device, yes.Vault))
	h.must(h.third.AskRefused(ctxOf(t)))
	h.sync()
	if _, err := h.third.MendSecrets(ctxOf(t), h.u(h.third)); err != nil {
		t.Fatalf("let in, the third says: %v", err)
	}
	if h.seals(h.third) != h.seals(h.laptop) {
		t.Error("the third seals with another key than the laptop")
	}
}
