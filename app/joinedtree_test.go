package app

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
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
