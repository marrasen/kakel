package oldlinkhost

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/marrasen/kakel/guestconn"
)

// Two windows shared by two links on one server: the host's place in
// window 2 does not wipe where it is in window 1 for window 1's guest.
func TestEachWindowHasItsOwnFocus(t *testing.T) {
	srv := servers.of(t)
	r1 := newRigOn(t, srv, Times{}, "a1", "a2")
	r2 := newRigOn(t, srv, Times{}, "b1")
	r2.h.cfg.Window = 2
	r1.publish(func(st *guestconn.State) { st.HostIn = "a2" })
	s1 := r1.in(newKey(t))
	until(t, "guest 1 sees the host in a2", func() bool { return s1.View().State.HostIn == "a2" })
	r2.publish(func(st *guestconn.State) { st.HostIn = "b1" })
	time.Sleep(500 * time.Millisecond)
	if got := s1.View().State.HostIn; got != "a2" {
		t.Errorf("window 2's host place changed what window 1's guest sees: HostIn %q, want a2", got)
	}
}

// A guest opens the link and closes the tab without joining. Past
// AskAwayFor, the link is still good: for the same guest's tab, with the
// key it kept, and for anyone else.
func TestALinkOpenedButNeverJoinedIsGoodStill(t *testing.T) {
	r := newRig(t, Times{AskAwayFor: 300 * time.Millisecond}, "p1")
	key := newKey(t)
	s, err := r.dial(key)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	time.Sleep(time.Second)
	if st := r.now(); st.Phase != guestconn.PhaseJoin {
		t.Errorf("the host's link stands at phase %d, %q", st.Phase, st.Reason)
	}
	again, err := r.dial(key)
	if err != nil {
		t.Fatalf("the link, opened once and never joined, now says %v", err)
	}
	if got := again.View().Phase; got != guestconn.PhaseJoin {
		t.Errorf("the guest back is at phase %d", got)
	}
	_ = again.Close()
	time.Sleep(time.Second)
	if _, err := r.dial(newKey(t)); err != nil {
		t.Errorf("the link, opened twice and never joined, now says %v to another guest", err)
	}
}

// dialAs is dial with options of the test's own.
func (r *rig) dialAs(o guestconn.Options) (*guestconn.Session, error) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	o.Secret = r.h.Secret()
	s, err := guestconn.Dial(ctx, func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", r.ln.Addr().String())
	}, o)
	if err == nil {
		r.t.Cleanup(func() { _ = s.Close() })
	}
	return s, err
}

// A guest of a Lasting share hands the host a key kept past its tab,
// made from its own and not its own. Another tab comes in by it, and
// gets a key of its own. Once the share is no longer Lasting the kept
// key comes back as nothing, whether it says it was kept or not, and the
// tab's own still does.
func TestAKeyKeptPastTheTab(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	r.publish(func(st *guestconn.State) { st.Lasting = true })
	tab := newKey(t)
	s := r.in(tab)
	until(t, "the guest to see the share is Lasting", func() bool { return s.View().State.Lasting })
	if s.Key() != tab {
		t.Error("a tab in by its own key was given another")
	}
	kept := tab.Lasting()
	if kept == tab {
		t.Fatal("the key kept past the tab is the tab's own")
	}
	var other *guestconn.Session
	until(t, "another tab to come in by the kept key", func() bool {
		var err error
		other, err = r.dialAs(guestconn.Options{Key: kept, Lasting: true})
		return err == nil
	})
	if got := other.Key(); got == kept || got == tab || got == (guestconn.Key{}) {
		t.Error("the tab in by the kept key was given no key of its own")
	}
	_ = other.Close()
	_ = s.Close()

	r.publish(func(st *guestconn.State) { st.Lasting = false })
	for _, lasting := range []bool{true, false} {
		if s, err := r.dialAs(guestconn.Options{Key: kept, Lasting: lasting}); err == nil {
			_ = s.Close()
			t.Errorf("said kept %v, a key kept past the tab came back to a share no longer Lasting", lasting)
		}
	}
	back, err := r.dial(tab)
	if err != nil {
		t.Fatalf("the tab's own key did not come back: %v", err)
	}
	if got := back.View().Phase; got != guestconn.PhaseIn {
		t.Errorf("the tab back is at phase %d", got)
	}
}

// A guest that only watches sets the size too, where the host lets the
// guest set it, and the page is told it does. With the host's size it
// sets nothing.
func TestAWatchingGuestSetsTheSize(t *testing.T) {
	r := newRig(t, Times{}, "p1")
	r.publish(func(st *guestconn.State) { st.CanType = false })
	s := r.in(newKey(t))
	until(t, "the page told it sets sizes", func() bool { st := s.View().State; return st.GuestSizes && !st.CanType })
	s.Shown([]string{"p1"})
	p, err := s.Pane(context.Background(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, p) }()
	p.Fit(100, 30)
	until(t, "the size", func() bool { return r.now().Sizes["p1"] == guestconn.Cells{Cols: 100, Rows: 30} })
	r.publish(func(st *guestconn.State) { st.CanType, st.GuestSizes = false, false })
	until(t, "the size given back", func() bool { _, ok := r.now().Sizes["p1"]; return !ok })
	until(t, "the page told it sets no size", func() bool { return !s.View().State.GuestSizes })
}
