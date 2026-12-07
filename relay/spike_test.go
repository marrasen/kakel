//go:build !js

package relay

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/serve"
)

// Spike for #265: what a browser guest (guestconn, as the web client
// uses it) gets from an ordinary serve share, of the kind app/shares.go
// runs, reached at relay/s/<id>/ with a LinkDoor and a one-time link.
func TestSpikeSavedShareAtSlashS(t *testing.T) {
	for _, tc := range []struct {
		name  string
		share serve.Share
		scope *serve.Scope
		view  bool
	}{
		{"plain saved share, no view", serve.Share{ID: "s1", Ask: true}, &serve.Scope{Panes: []string{"p1", "p3"}, Type: true}, false},
		{"saved share, Named, with view", serve.Share{ID: "s1", Ask: true, Named: true}, &serve.Scope{Panes: []string{"p1", "p3"}, Type: true}, true},
		{"everything as a share, nil scope, with view", serve.Share{ID: "everything", Ask: true, Named: true}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, u, bundle := sharing(t)
			id := NewShareID()
			l := servedShare(t, u, id, bundle)
			asked := make(chan string, 4)
			srv, err := serve.Listen(serve.Config{
				Addr: "127.0.0.1:0", HostKey: newKey(t), Allowed: &serve.Allowed{}, OnError: func(error) {},
				Listeners: []net.Listener{serve.LinkDoor(l, tc.share.ID)}, Shares: []serve.Share{tc.share},
				Opens:    func() serve.Snapshot { return serve.Snapshot{Window: "kakel", Run: "r1"} },
				ScopeFor: func(*serve.Client) *serve.Scope { return tc.scope },
				Ask: func(_ context.Context, c *serve.Client) bool {
					n, _ := c.Guest()
					asked <- n
					return true
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = srv.Close() })
			// Two windows, as the app's servedLayout says them.
			srv.SetLayout([]serve.WindowLayout{
				{Window: 1, Root: &serve.Node{ID: "#1", Kind: serve.NodeGroup, Front: "p1", Kids: []*serve.Node{{ID: "p1", Kind: serve.NodeItem}, {ID: "p2", Kind: serve.NodeItem}}}},
				{Window: 2, Root: &serve.Node{ID: "#2", Kind: serve.NodeGroup, Front: "p3", Kids: []*serve.Node{{ID: "p3", Kind: serve.NodeItem}}}},
			})
			if tc.view {
				srv.SetShareView(tc.share.ID, serve.ShareView{Host: "anna", Panes: []serve.PaneView{
					{ID: "p1", Title: "one", Kind: "terminal"}, {ID: "p2", Title: "two", Kind: "terminal"}, {ID: "p3", Title: "three", Kind: "terminal"}}})
			}
			secret, err := srv.NewLink(tc.share.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			link, err := NewShareLink(u, id, secret.String())
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("link: %s", link)
			opened, err := ParseShareLink(link.String())
			if err != nil {
				t.Fatal(err)
			}
			got, err := guestconn.ParseSecret(opened.Secret)
			if err != nil {
				t.Fatal(err)
			}
			key, _ := guestconn.NewKey()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			s, err := guestconn.Dial(ctx, func(ctx context.Context) (net.Conn, error) { return JoinShare(ctx, opened, Dialer{}) },
				guestconn.Options{Secret: got, Key: key})
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			defer func() { _ = s.Close() }()
			t.Logf("phase after dial: %v", s.View().Phase)
			if s.View().Phase == guestconn.PhaseJoin {
				if err := s.Join(ctx, "bob", "Firefox on Linux"); err != nil {
					t.Fatalf("join: %v", err)
				}
			}
			select {
			case n := <-asked:
				t.Logf("host asked about %q", n)
			case <-ctx.Done():
				t.Fatal("never asked")
			}
			deadline := time.Now().Add(5 * time.Second)
			for s.View().Phase != guestconn.PhaseIn && time.Now().Before(deadline) {
				select {
				case <-s.Changed():
				case <-time.After(100 * time.Millisecond):
				}
			}
			time.Sleep(300 * time.Millisecond)
			v := s.View()
			var root serve.Node
			_ = json.Unmarshal(v.State.Layout, &root)
			ids := []string{}
			for _, p := range v.State.Panes {
				ids = append(ids, p.ID)
			}
			items := []string{}
			for _, k := range root.Kids {
				items = append(items, k.ID)
			}
			t.Logf("phase %v host %q panes %v layout(window 0 only) items %v", v.Phase, v.State.HostName, ids, items)
			c := srv.Clients()
			if len(c) == 1 {
				t.Logf("client share %q via %q", c[0].Share(), c[0].Via())
			}
		})
	}
}
