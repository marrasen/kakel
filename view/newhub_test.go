package view

import (
	"strings"
	"testing"

	"github.com/marrasen/kakel/app"
)

// A computer's name keeps its own letters, also first in a sentence.
func TestTheHubsNameKeepsItsLettersOnThePage(t *testing.T) {
	h := newHubElseSection()
	for _, reached := range []bool{true, false} {
		h.show(app.NetworkState{HubElse: &app.NetHubElse{Name: "robin-desktop", Reached: reached}}, nil)
		if got := h.state.says.Text; !strings.HasPrefix(got, "robin-desktop is the hub") {
			t.Errorf("reached %v, the page says %q", reached, got)
		}
	}
}
