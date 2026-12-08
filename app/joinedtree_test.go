package app

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/serve"
)

// Arrange like host reads every window of the share, each its own
// branch, side by side, and a host that says one window alone as that.
func TestArrangeLikeHostReadsEveryWindow(t *testing.T) {
	raw := func(n *dock.Node) json.RawMessage {
		b, err := json.Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	one := raw(&dock.Node{ID: "#1", Kind: dock.Group, Front: "p1", Kids: []*dock.Node{{ID: "p1", Kind: dock.Item}, {ID: "p2", Kind: dock.Item}}})
	two := raw(&dock.Node{ID: "p3", Kind: dock.Item})
	root := joinedTree(guestconn.State{Layout: one, Windows: []guestconn.Window{{Layout: one}, {Layout: two}}})
	if root == nil || root.Kind != dock.Row || !slices.Equal(root.Items(), []string{"p1", "p2", "p3"}) {
		t.Fatalf("the tree is %+v", root)
	}
	if root = joinedTree(guestconn.State{Layout: one}); root == nil || !slices.Equal(root.Items(), []string{"p1", "p2"}) {
		t.Errorf("one window alone is %+v", root)
	}
	if root = joinedTree(guestconn.State{}); root != nil {
		t.Errorf("no layout is %+v", root)
	}
}

// Arrange like host, joined by code, reads every window the share gives,
// not only the one the host is in, as the link path does.
func TestArrangeLikeMachineReadsEveryWindow(t *testing.T) {
	one := &serve.Node{ID: "#1", Kind: serve.NodeGroup, Front: "p1", Kids: []*serve.Node{{ID: "p1", Kind: serve.NodeItem}, {ID: "p2", Kind: serve.NodeItem}}}
	two := &serve.Node{ID: "p3", Kind: serve.NodeItem}
	root := shareTree([]serve.WindowLayout{{Window: 0, Root: one}, {Window: 1}, {Window: 2, Root: two}})
	if root == nil || root.Kind != dock.Row || !slices.Equal(root.Items(), []string{"p1", "p2", "p3"}) {
		t.Fatalf("the tree is %+v", root)
	}
	if g := root.Kids[0]; g.Kind != dock.Group || g.Front != "p1" {
		t.Errorf("the first window is %+v", g)
	}
	if root = shareTree([]serve.WindowLayout{{Root: two}}); root == nil || root.Kind != dock.Item || root.ID != "p3" {
		t.Errorf("one window alone is %+v", root)
	}
	if root = shareTree([]serve.WindowLayout{{Window: 0}}); root != nil {
		t.Errorf("no panes is %+v", root)
	}
}
