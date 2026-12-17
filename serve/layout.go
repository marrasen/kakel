package serve

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
)

// WindowLayout is how one window of the served kakel has its panes: the
// splits and tabs, so a client can arrange its own like the host's.
type WindowLayout struct {
	// Window numbers it. A scoped client is told its windows numbered
	// afresh from 0, in the order they come.
	Window int `json:"window"`
	// Root is the window's tree, nil while it holds nothing.
	Root *Node `json:"root,omitempty"`
	// Room is how large the window's panes are laid out, and Cell how
	// large a terminal's cell is there, both in the host's logical
	// pixels, zero where it has not said.
	Room Size `json:"room,omitzero"`
	Cell Size `json:"cell,omitzero"`
	// Title is what the window is called, as its user or a layout it was
	// opened from names it, "" for none: what a client calls it among the
	// others. A guest of a share is told GuestTitle in its place.
	Title string `json:"title,omitempty"`
	// GuestTitle is what a guest of a share may hear the window called: the
	// layout's name, and never one its user gave the window itself.
	GuestTitle string `json:"-"`
	// Name is what the window is called always, and no other window there
	// with it: its Title, or "Window" and a number. It stays the same
	// while the window is there, and where the host brings its windows
	// back, as kakel starts again. It is "" from an older build, and for a
	// window with Mirror, which shows one of another kakel's. A guest
	// of a share is told neither.
	Name   string `json:"name,omitempty"`
	Mirror bool   `json:"mirror,omitempty"`
	// By is what the last client to arrange the window called that arrangement, "" for none.
	By string `json:"by,omitempty"`
}

// Size is a width and a height, in the host's logical pixels.
type Size struct {
	W float32 `json:"w"`
	H float32 `json:"h"`
}

// Node is one part of a window's tree: a pane, a split or a group of
// tabs. Its JSON is the same as gunim's dock.Node, so a client builds a
// dock from it as it is.
type Node struct {
	// ID is the pane's ID for an item, and a name of the layout's own,
	// as "#3", for a split or a group.
	ID   string   `json:"id"`
	Kind NodeKind `json:"kind"`
	// Share is a split's first node's share of the room, more than 0
	// and less than 1; 0 reads as a half.
	Share float32 `json:"share,omitempty"`
	// Front is the ID of a group's tab in front.
	Front string `json:"front,omitempty"`
	// Kids are a split's two nodes, or a group's tabs, in order.
	Kids []*Node `json:"kids,omitempty"`
}

// NodeKind is what a Node is, in dock's words.
type NodeKind string

// The kinds of Node.
const (
	NodeItem   NodeKind = "item"
	NodeRow    NodeKind = "row"
	NodeColumn NodeKind = "column"
	NodeGroup  NodeKind = "group"
)

// pruned is n with only the panes keep keeps, and what that leaves
// empty taken out: a split with one side left is that side, a group
// with no tab is gone and one whose front tab went has its first in
// front. names numbers the splits and groups afresh, so the names say
// nothing of how many there were.
func (n *Node) pruned(keep func(pane string) bool, names *int) *Node {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case NodeItem:
		if !keep(n.ID) {
			return nil
		}
		return &Node{ID: n.ID, Kind: NodeItem}
	case NodeGroup:
		out := &Node{Kind: NodeGroup}
		for _, k := range n.Kids {
			if k := k.pruned(keep, names); k != nil {
				out.Kids = append(out.Kids, k)
			}
		}
		if len(out.Kids) == 0 {
			return nil
		}
		out.Front = out.Kids[0].ID
		for _, k := range out.Kids {
			if k.ID == n.Front {
				out.Front = n.Front
			}
		}
		*names++
		out.ID = "#" + strconv.Itoa(*names)
		return out
	case NodeRow, NodeColumn:
		var kids []*Node
		for _, k := range n.Kids {
			if k := k.pruned(keep, names); k != nil {
				kids = append(kids, k)
			}
		}
		switch len(kids) {
		case 0:
			return nil
		case 1:
			return kids[0]
		}
		*names++
		return &Node{ID: "#" + strconv.Itoa(*names), Kind: n.Kind, Share: n.Share, Kids: kids}
	}
	// A kind this end does not know says nothing it can pass on.
	return nil
}

// layoutFor is layout as a client held to sc may see it: only the
// windows with its panes in, numbered afresh, with only its panes in
// them. nil sc sees it all, but unless own, that is one of the user's
// kakels let in by its key, with GuestTitle in place of what the user
// calls the windows.
func layoutFor(sc *Scope, own bool, layout []WindowLayout) []WindowLayout {
	if sc == nil {
		if own {
			return layout
		}
		layout = slices.Clone(layout)
		for i := range layout {
			w := &layout[i]
			w.Title, w.Name, w.Mirror = w.GuestTitle, "", false
		}
		return layout
	}
	out := []WindowLayout{}
	for _, w := range layout {
		names := 0
		root := w.Root.pruned(sc.has, &names)
		if root == nil {
			continue
		}
		out = append(out, WindowLayout{Window: len(out), Root: root, Room: w.Room, Cell: w.Cell, Title: w.GuestTitle})
	}
	return out
}

// errLayout is a layout that is not one, or too large to take.
var errLayout = errors.New("serve: that layout cannot be taken")

// readLayout reads a layout the other end sent, and checks it is none
// too large or deep.
func readLayout(raw string) ([]WindowLayout, error) {
	if len(raw) > mostLayout {
		return nil, errLayout
	}
	var out []WindowLayout
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, errLayout
	}
	count := 0
	for _, w := range out {
		if !sound(w.Root, 0, &count) {
			return nil, errLayout
		}
	}
	return out, nil
}

// sound reports whether a tree is none too large or deep, and its
// names none too long.
func sound(n *Node, depth int, count *int) bool {
	if n == nil {
		return true
	}
	*count++
	if *count > mostNodes || depth > mostDepth || len(n.ID) > mostID || len(n.Front) > mostID {
		return false
	}
	for _, k := range n.Kids {
		if !sound(k, depth+1, count) {
			return false
		}
	}
	return true
}

// Pruned is root with only the panes keep keeps, and what that leaves
// empty taken out, for a window that offers only some of its panes to
// another kakel. Its splits and groups are named afresh.
func Pruned(root *Node, keep func(pane string) bool) *Node {
	names := 0
	return root.pruned(keep, &names)
}
