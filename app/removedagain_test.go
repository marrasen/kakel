package app

import (
	"slices"
	"testing"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// The notice that this kakel was removed goes once it has joined again
// (#577, 8).
func TestTheRemovedNoticeGoesOnceInAgain(t *testing.T) {
	quickNewHub(t)
	l := startHubLaptop(t)
	a := netApp(t)
	l.joined(t, a, network.RoleAdmin)
	waitFor(t, a, "the hub", func() bool { a.showNetwork(); return a.st.Network.Reached })
	if _, err := l.m.Remove(t.Context(), netmember.RemoveRequest{Device: a.net.info.Device, Admin: l.admin}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the notice", func() bool {
		return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Key == netRemovedKey && !n.Close })
	})
	// In again, with the secrets it had: nothing is asked about them.
	inv := l.invite(t, network.RoleAdmin)
	waitFor(t, a, "out", func() bool { return a.net.m == nil && !a.net.leaving })
	a.handle(NetworkJoin{Invite: inv.Link})
	waitFor(t, a, "the join", func() bool { return a.st.Network.Joining })
	e, ok, err := l.enrolment(t.Context(), inv.Invite.ID())
	if err != nil || !ok {
		t.Fatalf("no enrolment: %v, %v", ok, err)
	}
	if err := l.approve(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the notice taken away", func() bool {
		return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Key == netRemovedKey && n.Close })
	})
}
