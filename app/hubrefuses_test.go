package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// refusingHub has every move of the hub turned down by the old hub, as one
// whose program was changed does; or, with slow, cut off unanswered, as one
// that is only slow.
func refusingHub(t *testing.T, slow bool) {
	t.Helper()
	was := moveHub
	t.Cleanup(func() { moveHub = was })
	moveHub = func(*netmember.Member, context.Context, ed25519.PrivateKey, string, network.Relay) error {
		if slow {
			return errors.New("couldn't sync with the hub first: no answer in time")
		}
		return &netmember.MoveRefusedError{Err: errors.New("the hub at home said no: not today")}
	}
}

// A hub that answers and turns the move down (#577, 18): kakel says so and
// offers Take over anyway. That takes the recovery sheet, and nothing else; the
// list it signs leaves the old hub unticked. The laptop is the hub then, while
// the old one still answers.
func TestTakeOverAHubThatRefuses(t *testing.T) {
	desk, laps, _ := hubAndKakels(t, 2)
	code := desk.st.Network.Code
	if code == "" {
		t.Fatal("no recovery code to use")
	}
	lap := laps[0]
	refusingHub(t, false)
	said := logged(t)
	lap.handle(NetworkMoveHub{})
	answer(t, lap, "Move the hub here?", true)
	waitFor(t, lap, "Take over anyway", func() bool { return len(lap.st.Asks) > 0 })
	q := lap.st.Asks[0]
	if q.Yes != "Take over anyway" || !strings.Contains(q.Text, "turned the move down: the hub at home said no: not today.") ||
		!strings.Contains(q.Text, "go two ways") || !strings.Contains(q.Text, "phones need new codes") {
		t.Fatalf("asked %q: %q", q.Title, q.Text)
	}
	if !strings.Contains(said.String(), "won't give its place up") {
		t.Error("the refusal isn't logged")
	}
	answer(t, lap, q.Title, true)
	nh := lap.st.Network.NewHub
	if nh == nil || !nh.Anyway {
		t.Fatalf("becoming the hub anyway is shown as %+v: %+v", nh, lap.st.Notices)
	}
	lap.handle(NetworkNewHubGo{Without: true})
	if p := lap.st.Network.Problem; !strings.Contains(p, "only your recovery sheet") {
		t.Fatalf("without the sheet, said %q", p)
	}
	lap.handle(NetworkNewHubGo{Sheet: "Recovery code: " + code})
	waitFor(t, lap, "who stays", func() bool { return len(lap.st.Asks) > 0 })
	list := lap.st.Asks[0]
	rows := list.Later.Rows
	i := slices.IndexFunc(rows, func(r AskRow) bool { return r.ID == desk.net.info.Device })
	if i < 0 || rows[i].Ticked {
		t.Fatalf("the old hub's kakel in the list: %+v", rows)
	}
	var ticked []string
	for _, r := range rows {
		if r.Ticked {
			ticked = append(ticked, r.ID)
		}
	}
	lap.handle(AskAnswered{ID: list.ID, Yes: true, Rows: ticked})
	waitFor(t, lap, "the hub on the laptop", func() bool { return lap.st.Network.Hub != nil && lap.st.Network.Hub.Runs })
	if _, in := lap.net.roster.Device(desk.net.info.Device); in {
		t.Error("unticked, the old hub's kakel is in the network still")
	}
	if lap.st.Network.Code == "" || lap.st.Network.Code == code {
		t.Error("no new sheet after the sheet was used")
	}
}

// A hub that is only slow isn't said to refuse: Take over anyway is offered
// only once the move has failed for hubStallFor while it answers.
func TestASlowHubIsNotSaidToRefuse(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	_ = desk
	refusingHub(t, true)
	lap.handle(NetworkMoveHub{})
	answer(t, lap, "Move the hub here?", true)
	waitFor(t, lap, "the move to fail", func() bool { return lap.net.busy == "" && lap.hub.stuckSince != (time.Time{}) })
	if len(lap.st.Asks) > 0 {
		t.Fatalf("a hub that didn't answer in time is offered as refusing: %+v", lap.st.Asks[0])
	}
	lap.hub.stuckSince = time.Now().Add(-hubStallFor - time.Second)
	lap.handle(NetworkMoveHub{})
	answer(t, lap, "Move the hub here?", true)
	waitFor(t, lap, "Take over anyway", func() bool { return len(lap.st.Asks) > 0 })
	if q := lap.st.Asks[0]; q.Yes != "Take over anyway" || !strings.Contains(q.Text, "hasn't taken the move in 2 minutes") {
		t.Fatalf("asked %q", q.Text)
	}
	// No closes it, and it isn't asked again until Move the hub here… is.
	answer(t, lap, lap.st.Asks[0].Title, false)
	if lap.hubMoveFailed(lap.net.roster.Relays[0], "desk", errors.New("again")) {
		t.Error("asked again after a no")
	}
}

// A hub too old to move (#577, 18) is said to be updated first, and isn't
// offered as one that refuses: Take over anyway comes only once the move has
// failed for hubStallFor while it answers.
func TestAHubTooOldToMoveIsToBeUpdatedFirst(t *testing.T) {
	_, lap, _ := hubAndLaptop(t)
	was := moveHub
	t.Cleanup(func() { moveHub = was })
	moveHub = func(*netmember.Member, context.Context, ed25519.PrivateKey, string, network.Relay) error {
		return &netmember.MoveRefusedError{Err: errors.New("the hub runs an older kakel or kakel-relay, which can't move its place: update it first"), Old: true}
	}
	lap.handle(NetworkMoveHub{})
	answer(t, lap, "Move the hub here?", true)
	waitFor(t, lap, "the move to fail", func() bool { return lap.net.busy == "" && lap.hub.stuckSince != (time.Time{}) })
	if len(lap.st.Asks) > 0 {
		t.Fatalf("a hub too old to move is offered as refusing: %+v", lap.st.Asks[0])
	}
	if n := lap.st.Notices[len(lap.st.Notices)-1]; !strings.Contains(n.Body, "update it first") {
		t.Fatalf("said %+v", n)
	}
	lap.hub.stuckSince = time.Now().Add(-hubStallFor - time.Second)
	lap.handle(NetworkMoveHub{})
	answer(t, lap, "Move the hub here?", true)
	waitFor(t, lap, "Take over anyway", func() bool { return len(lap.st.Asks) > 0 })
	if q := lap.st.Asks[0]; q.Yes != "Take over anyway" || !strings.Contains(q.Text, "hasn't taken the move in 2 minutes") {
		t.Fatalf("asked %q", q.Text)
	}
}
