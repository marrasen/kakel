package app

import (
	"testing"
	"time"
)

// A kakel kept from the last run takes a while to connect. The user goes on to a shell here, and then clicks Open
// Window on that kakel's card while it is still on its way: what they asked for comes to the front, though the keyboard
// moved since the first try began (#509 items 1 and 4 together).
func TestAClickAfterTheUserMovedOnBringsTheKakelToTheFront(t *testing.T) {
	_, srv, desk, id := deskKeeping(t)
	device, _ := id.NetDevice()
	endKakel(t, desk)
	desk = startAgain(t, desk)
	desk.reconnectAtStart()
	must(t, desk.open("", Placement{}))
	if desk.machines.Get(id).Window != nil {
		t.Fatal("connected already, so this shows nothing")
	}
	desk.handle(OpenKakel{Device: device})
	waitAll(t, "its tab", func() bool { return len(runsOn(desk, id)) > 0 && desk.kakelAsked[id] == nil }, srv, desk)
	moment(t, time.Second, srv, desk)
	if got := desk.st.Focus; desk.machineOf(got) != id {
		t.Errorf("the user clicked Open Window, and the keyboard stayed in %s, the tabs %v behind", got, runsOn(desk, id))
	}
}
