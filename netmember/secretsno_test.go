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
