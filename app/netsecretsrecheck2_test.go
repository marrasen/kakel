package app

import (
	"strings"
	"testing"
)

// The laptop, the only one let in to the synced secrets, is removed with the
// recovery sheet on the desktop. The desktop's secrets are open, and lack its admin
// key, as after a restored backup. The question must not say that they aren't open,
// nor to try again and unlock them: that leads to the same question each time.
func TestTheSheetSaysTrulyWhyNobodyIsLetIn(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	if err := lap.net.m.TurnOnSecrets(t.Context(), unlockedOf(t, lap, false)); err != nil {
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
	const title = "Go on without your synced passwords and notes?"
	waitAll(t, "the question whether to go on", func() bool { return askedTo(desk, title).ID != 0 }, desk, lap)
	if a := askedTo(desk, title); !v.Locked() && strings.Contains(a.Text, "its own secrets aren't open") {
		t.Errorf("the secrets are open, and it says: %s", a.Text)
	}
}
