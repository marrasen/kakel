package netmember

import (
	"strconv"
	"sync"
	"testing"
)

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

// A stream that breaks names the kakel at the other end from a goroutine of
// its own, while the program may change this kakel's Info beside, as a
// rename does (#577, 7): go test -race.
func TestNamingAKakelRacesNoRename(t *testing.T) {
	h := newHubHome(t)
	syncOK(t, h.laptop)
	c := h.laptop.ClientOf(roster(t, h.laptop).Relays[0])
	defer c.Close()
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 50 {
			h.laptop.Change(func(i2 *Info) { i2.DeviceName = "laptop-" + strconv.Itoa(i) })
		}
	})
	for range 50 {
		_ = c.Names(h.desktop.Info.Device)
	}
	wg.Wait()
}
