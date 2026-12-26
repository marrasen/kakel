package view

import (
	"slices"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// A network that can't be read has a page of its own, with Try again and Set aside…,
// and no way past them to another network: not the steps, nor a form that was picked
// before. What to do when the keys are lost for good stands there also when the
// keyring may only be locked.
func TestANetworkThatCantBeReadOffersNoOther(t *testing.T) {
	st := stepsOf(app.StepShare)
	tab, publish := stepsWindow(t, st)
	tab.mode = ntJoin
	st.Network.Unread, st.Network.UnreadKeyring = "The key that opens it is not in the system keyring.", true
	publish(st)
	settle()
	var names []string
	walkNodes(tab.pages, func(n gunim.Node) {
		if b, ok := n.(*widget.Button); ok {
			names = append(names, b.Label)
		}
	})
	if !slices.Equal(names, []string{"Try again", "Set aside…"}) {
		t.Errorf("the buttons are %q", names)
	}
	if !slices.Contains(labelsIn(tab.pages), asideWords) {
		t.Error("nothing is said to somebody whose keys are lost")
	}
	// Read again, it is gone.
	st.Network.Unread, st.Network.UnreadKeyring, st.Network.Steps = "", false, nil
	publish(st)
	settle()
	if tab.shown == ntUnread {
		t.Error("the page stays")
	}
}

// labelsIn are the texts of the labels under n.
func labelsIn(n gunim.Node) (out []string) {
	walkNodes(n, func(n gunim.Node) {
		if l, ok := n.(*widget.Label); ok {
			out = append(out, l.Text)
		}
	})
	return out
}

// A recovery that was signed and waits is said on the page of a kakel in no network,
// with the way on: Create and Join wait until it is done or set aside, and say why.
func TestAWaitingRecoveryIsSaidBeforeCreateAndJoin(t *testing.T) {
	st := stepsOf(app.StepShare)
	st.Network = app.NetworkState{Kept: "The system keyring is locked.", KeptKeyring: true}
	tab, publish := stepsWindow(t, st)
	publish(st)
	settle()
	buttons := func() map[string]*widget.Button {
		out := map[string]*widget.Button{}
		walkNodes(tab.pages, func(n gunim.Node) {
			if b, ok := n.(*widget.Button); ok {
				out[b.Label] = b
			}
		})
		return out
	}
	bs := buttons()
	for _, n := range []string{"Create a network", "Join a network"} {
		if b := bs[n]; b == nil || !b.Disabled || b.Why == "" {
			t.Errorf("%s: %+v", n, b)
		}
	}
	for _, n := range []string{"Recover a network", "Try again", "Set aside…"} {
		if b := bs[n]; b == nil || b.Disabled {
			t.Errorf("%s: %+v", n, b)
		}
	}
	if !slices.Contains(labelsIn(tab.pages), st.Network.Kept) {
		t.Error("the page doesn't say what it waits for")
	}
	st.Network = app.NetworkState{}
	publish(st)
	settle()
	for _, n := range []string{"Create a network", "Join a network"} {
		if b := buttons()[n]; b.Disabled {
			t.Errorf("%s is off still", n)
		}
	}
}
