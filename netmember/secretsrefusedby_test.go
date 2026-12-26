package netmember

import "testing"

// A refusal is believed only from a kakel that may read the secrets, and so
// is asked: one that can't (a server, a stolen laptop not let in) can't make
// every question end in "<it> refused", though all it needs for one is in
// the asker's device record.
func TestARefusalFromAKakelThatCantReadTheSecretsIsNotBelieved(t *testing.T) {
	h := newSecretsHome(t)
	h.on()
	h.sync()
	_, err := h.desktop.AskSecrets(ctxOf(t), h.u(h.desktop), h.desktop.SecretsNow())
	h.must(err)
	h.sync()
	if asks := h.third.SecretsAsks(); len(asks) != 0 {
		t.Fatalf("the third, not a reader, is asked: %+v", asks)
	}
	// The third writes the refusal itself, from what the desktop's record says.
	var ask *VaultAsk
	for id, b := range h.third.devices() {
		if id == h.desktop.Info.Device {
			ask = b.SecretsAsk
		}
	}
	if ask == nil {
		t.Fatal("the third doesn't see the desktop's question")
	}
	no := ask.refusal(h.third.Told().Network, h.desktop.Info.Device)
	h.third.Change(func(i *Info) { i.SecretsNo = append(i.SecretsNo, no) })
	h.must(h.third.writeDevice())
	h.sync()
	if by, ok := h.desktop.SecretsRefused(); ok {
		t.Errorf("the desktop believes a refusal from %q, which was never asked (third is %q)", by, h.third.Info.Device)
	}
}
