package netmember

import "testing"

// A client of the network's hub names the kakels a stream goes to, so one
// that breaks says which computer can't be reached (#577, 7).
func TestAHubsClientNamesTheKakels(t *testing.T) {
	h := newHubHome(t)
	syncOK(t, h.laptop)
	c := h.laptop.ClientOf(roster(t, h.laptop).Relays[0])
	defer c.Close()
	if c.Names == nil {
		t.Fatal("the client names no kakel")
	}
	if got, want := c.Names(h.desktop.Info.Device), h.desktop.Info.DeviceName; got != want || want == "" {
		t.Errorf("the desktop is named %q, want %q", got, want)
	}
}
