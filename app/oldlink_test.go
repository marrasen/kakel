package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestlook"
	"github.com/marrasen/kakel/internal/oldlinkhost"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
)

// oldLink shares the rig's terminal p1 as kakel up to v0.12.2-beta.28
// shared a window by a link, through the rig's relay, letting its guest
// come back from elsewhere with lasting. The host lets in whoever asks.
func (r *linkRig) oldLink(lasting bool) hostShare {
	r.t.Helper()
	h, err := new(oldlinkhost.Server).New(oldlinkhost.Config{
		Ask: func(context.Context, oldlinkhost.Request) bool { return true },
		Open: func(id string) (serve.PaneSource, error) {
			if id != "p1" {
				return nil, guestconn.ErrNotShared
			}
			got, err := onApp(r.a, func() (serve.PaneSource, error) { return r.a.terminal("p1"), nil })
			if err != nil {
				return nil, err
			}
			return got, nil
		},
	})
	if err != nil {
		r.t.Fatal(err)
	}
	u, err := relay.ParseURL(r.url)
	if err != nil {
		r.t.Fatal(err)
	}
	zipped, sig, _ := webClient(r.t)()
	client := relay.Client{Relay: u}
	id := relay.NewShareID()
	link, err := relay.NewShareLink(u, id, h.Secret().String())
	if err != nil {
		r.t.Fatal(err)
	}
	reached := make(chan struct{}, 1)
	ln, err := relay.ListenShare(relay.ShareConfig{Relay: u, ID: id, Token: relay.NewToken(), Bundle: relay.BundleHash(zipped),
		Upload: func(ctx context.Context) error { return client.PutBundle(ctx, zipped, string(sig)) },
		OnState: func(err error) {
			if err == nil {
				select {
				case reached <- struct{}{}:
				default:
				}
			}
		}})
	if err != nil {
		r.t.Fatal(err)
	}
	go func() { _ = h.Serve(ln) }()
	r.t.Cleanup(func() {
		h.End(guestconn.ReasonStopped)
		_ = ln.Close()
	})
	r.until("the old link on the relay", func() bool {
		select {
		case <-reached:
			return true
		default:
			return false
		}
	})
	size := r.a.terminal("p1").Size()
	raw, err := guestlook.Layout(dock.NewLayout(true, "p1").Windows[0].Root, func(string) bool { return true })
	if err != nil {
		r.t.Fatal(err)
	}
	if err := h.Publish(guestconn.State{HostName: "Anna", CanType: true, Lasting: lasting, HostIn: "p1", Layout: raw, Theme: r.a.sharedTheme(),
		Panes: []guestconn.Pane{{ID: "p1", Title: "first", Kind: guestconn.KindTerminal, Icon: "terminal", Cols: size.Cols, Rows: size.Rows}}}); err != nil {
		r.t.Fatal(err)
	}
	return hostShare{Link: link.String()}
}

// joinOld joins an old link as Bob, from the question on: the old host
// lets Bob in, and its pane opens here.
func (r *joinRig) joinOld() JoinedShare {
	r.t.Helper()
	q := r.asked("Join a shared window")
	r.do(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"Bob"}})
	r.until("the old host's pane here", func() bool {
		all := r.a.joinedState()
		return len(all) == 1 && all[0].Stands == JoinedIn && slices.ContainsFunc(all[0].Panes, func(p JoinedPane) bool { return p.Here != "" })
	})
	return r.joinedOnly()
}

// A link to a window shared by kakel v0.12.2-beta.28 or before, whose
// window links were a feature of their own, still joins: its pane lands
// here, shows what the host's shows and takes what is typed.
func TestAnOldWindowLinkStillJoins(t *testing.T) {
	r := newJoinRig(t)
	l := r.oldLink(false)
	r.a.front(r.two)
	r.a.publish()
	r.do(JoinShare{Link: l.Link})
	j := r.joinOld()
	if j.Host != "Anna" || !j.CanType {
		t.Errorf("the share joined is %+v", j)
	}
	here := r.hereOf("p1")
	if here == "" {
		t.Fatalf("the old host's pane is not here: %+v", j)
	}
	r.progs["p1"].say("hello from an old host\r\n")
	r.until("the pane here to show it", func() bool {
		sh := r.a.shells.Get(here)
		return sh != nil && strings.Contains(sh.T.Text(), "hello from an old host")
	})
	r.a.terminal(here).Send([]byte("from the guest"))
	r.until("the old host's terminal to be typed into", func() bool { return strings.Contains(r.progs["p1"].sent(), "from the guest") })
}
