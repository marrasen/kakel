//go:build js && wasm && demo

package main

import (
	"context"
	"strings"
	"sync"
	"syscall/js"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"

	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/screen"
)

// A build for the tests has window.kakelGuest on the page, to ask what it
// shows. It tells nothing the page does not show.
func init() {
	shells = screen.NewShells()
	var mu sync.Mutex
	var now guestview.State
	told = func(st guestview.State) {
		mu.Lock()
		defer mu.Unlock()
		now = st
	}
	var c gunim.Client
	opens = func(w *gunim.Window) { c = w.Client() }
	js.Global().Set("kakelGuest", js.ValueOf(map[string]any{
		// state is the page, and what it says.
		"state": js.FuncOf(func(js.Value, []js.Value) any {
			mu.Lock()
			defer mu.Unlock()
			panes := []any{}
			for _, p := range now.Panes {
				panes = append(panes, p.ID)
			}
			shown := []any{}
			for _, id := range now.Layout.Shown(0) {
				shown = append(shown, id)
			}
			return map[string]any{
				"page": int(now.Page), "lost": now.Lost, "busy": now.Busy, "over": now.Over.Title, "trouble": now.Trouble,
				"host": now.HostName, "canType": now.CanType, "panes": panes, "shown": shown,
				"theme": now.Theme.Name, "why": now.Why, "files": int(now.Files), "kakel": int(now.Kakel),
			}
		}),
		// screen is what is on a pane's screen, a line each.
		"screen": js.FuncOf(func(_ js.Value, a []js.Value) any {
			sh := shells.Get(a[0].String())
			if sh == nil {
				return nil
			}
			s, ok := screenText(sh)
			if !ok {
				return nil
			}
			return s
		}),
		// value is a promise of the value a screen reader reads of the part
		// it calls name, as "2/6" of a PIN's pad, or of null where there is
		// none.
		"value": js.FuncOf(func(_ js.Value, a []js.Value) any {
			name := a[0].String()
			return promise(func() (any, error) {
				tree, err := c.Access(context.Background())
				if err != nil {
					return nil, err
				}
				if n := named(tree.Root, name); n != nil {
					return n.Value, nil
				}
				return nil, nil
			})
		}),
		// at is a promise of where the part a screen reader calls name is,
		// its middle in CSS pixels, or of null where there is none.
		"at": js.FuncOf(func(_ js.Value, a []js.Value) any {
			name := a[0].String()
			return promise(func() (any, error) {
				tree, err := c.Access(context.Background())
				if err != nil {
					return nil, err
				}
				if n := named(tree.Root, name); n != nil {
					at := n.Bounds.Center()
					return []any{at.X, at.Y}, nil
				}
				return nil, nil
			})
		}),
		// atAfter is a promise of where the first part a screen reader
		// calls name after one it calls first is, in its reading order, as
		// New terminal under a computer's name: its middle in CSS pixels,
		// or null where there is none.
		"atAfter": js.FuncOf(func(_ js.Value, a []js.Value) any {
			first, name := a[0].String(), a[1].String()
			return promise(func() (any, error) {
				tree, err := c.Access(context.Background())
				if err != nil {
					return nil, err
				}
				seen := false
				var found *access.Node
				var walk func(n *access.Node)
				walk = func(n *access.Node) {
					if found != nil || n.Bounds.Size().W <= 1 {
						return
					}
					if seen && n.Name == name {
						found = n
						return
					}
					seen = seen || n.Name == first
					for _, k := range n.Children {
						walk(k)
					}
				}
				walk(tree.Root)
				if found == nil {
					return nil, nil
				}
				at := found.Bounds.Center()
				return []any{at.X, at.Y}, nil
			})
		}),
		// focused is a promise of the role of the part that has the
		// keyboard, as a screen reader names it, and its height in CSS
		// pixels, or of null for none.
		"focused": js.FuncOf(func(js.Value, []js.Value) any {
			return promise(func() (any, error) {
				tree, err := c.Access(context.Background())
				if err != nil {
					return nil, err
				}
				if n := focusedIn(tree.Root); n != nil {
					return []any{n.Role.String(), n.Bounds.Size().H}, nil
				}
				return nil, nil
			})
		}),
		// count is a promise of how many parts a screen reader calls name,
		// with some room.
		"count": js.FuncOf(func(_ js.Value, a []js.Value) any {
			name := a[0].String()
			return promise(func() (any, error) {
				tree, err := c.Access(context.Background())
				if err != nil {
					return nil, err
				}
				return countNamed(tree.Root, name), nil
			})
		}),
		// tabAt is a promise of where the tab of a pane called name is, its
		// middle in CSS pixels, or of null where there is none.
		"tabAt": js.FuncOf(func(_ js.Value, a []js.Value) any {
			name := a[0].String()
			return promise(func() (any, error) {
				tree, err := c.Access(context.Background())
				if err != nil {
					return nil, err
				}
				if n := tabNamed(tree.Root, name); n != nil {
					at := n.Bounds.Center()
					return []any{at.X, at.Y}, nil
				}
				return nil, nil
			})
		}),
		// groups is a promise of the page's bars of tabs, each the names of
		// its tabs, without what a tab says besides.
		"groups": js.FuncOf(func(js.Value, []js.Value) any {
			return promise(func() (any, error) {
				tree, err := c.Access(context.Background())
				if err != nil {
					return nil, err
				}
				return tabLists(tree.Root, nil), nil
			})
		}),
		// said is a promise of all a screen reader reads on the page, a
		// line each, in its order: each part's role, name and value.
		"said": js.FuncOf(func(js.Value, []js.Value) any {
			return promise(func() (any, error) {
				tree, err := c.Access(context.Background())
				if err != nil {
					return nil, err
				}
				var out []any
				saidIn(tree.Root, &out)
				return out, nil
			})
		}),
		// wakes counts the times the page heard that the connection may be
		// back.
		"wakes": js.FuncOf(func(js.Value, []js.Value) any { return wakes.Load() }),
		// size is a pane's columns and rows.
		"size": js.FuncOf(func(_ js.Value, a []js.Value) any {
			sh := shells.Get(a[0].String())
			if sh == nil {
				return nil
			}
			size := sh.T.Size()
			return []any{size.Cols, size.Rows}
		}),
	}))
}

// saidIn adds what a screen reader reads of n and the parts under it with
// some room to out, a line each.
func saidIn(n *access.Node, out *[]any) {
	if n.Bounds.Size().W > 1 && (n.Name != "" || n.Value != "") {
		line := n.Role.String() + ": " + n.Name
		if n.Value != "" {
			line += " = " + n.Value
		}
		*out = append(*out, line)
	}
	for _, k := range n.Children {
		saidIn(k, out)
	}
}

// named is the first part under n with a name, and some room.
func named(n *access.Node, name string) *access.Node {
	if n.Name == name && n.Bounds.Size().W > 1 {
		return n
	}
	for _, k := range n.Children {
		if got := named(k, name); got != nil {
			return got
		}
	}
	return nil
}

// focusedIn is the part under n that has the keyboard, nil for none.
func focusedIn(n *access.Node) *access.Node {
	if n.Focused {
		return n
	}
	for _, k := range n.Children {
		if got := focusedIn(k); got != nil {
			return got
		}
	}
	return nil
}

// tabLists adds the bars of tabs under n, with some room, to out: each
// the names of its tabs, up to what a tab says besides its title.
func tabLists(n *access.Node, out []any) []any {
	if n.Role == access.RoleTabList && n.Bounds.Size().W > 1 {
		tabs := []any{}
		for _, k := range n.Children {
			if k.Role == access.RoleTab {
				name, _, _ := strings.Cut(k.Name, ", ")
				tabs = append(tabs, name)
			}
		}
		return append(out, tabs)
	}
	for _, k := range n.Children {
		out = tabLists(k, out)
	}
	return out
}

// tabNamed is the first tab under n of a pane called name, with some
// room.
func tabNamed(n *access.Node, name string) *access.Node {
	if title, _, _ := strings.Cut(n.Name, ", "); n.Role == access.RoleTab && title == name && n.Bounds.Size().W > 1 {
		return n
	}
	for _, k := range n.Children {
		if got := tabNamed(k, name); got != nil {
			return got
		}
	}
	return nil
}

// countNamed counts the parts under n with a name, and some room.
func countNamed(n *access.Node, name string) int {
	c := 0
	if n.Name == name && n.Bounds.Size().W > 1 {
		c++
	}
	for _, k := range n.Children {
		c += countNamed(k, name)
	}
	return c
}
