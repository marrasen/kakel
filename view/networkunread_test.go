package view

import (
	"slices"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// A network that can't be read has a page of its own, with Try again and no way
// to another network: not the steps, nor a form that was picked before.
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
	if !slices.Equal(names, []string{"Try again"}) {
		t.Errorf("the buttons are %q", names)
	}
	// Read again, it is gone.
	st.Network.Unread, st.Network.UnreadKeyring, st.Network.Steps = "", false, nil
	publish(st)
	settle()
	if tab.shown == ntUnread {
		t.Error("the page stays")
	}
}
