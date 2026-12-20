package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/kakel/netmember"
)

// This computer is the hub after the recovery, and its folder can't be put in
// its place, as while another program has a file of it open. Its user clicks
// Cancel, or Next. Once the folder is free kakel ends the recovery by itself, as
// it says: the hub here serves the network then, and the server that is left
// comes to it.
func TestAHubWhoseFolderWasHeldServesAfterCancel(t *testing.T) {
	for _, then := range []string{"next", "cancel", "cancel and restart"} {
		t.Run(then, func(t *testing.T) {
			w := loseAll(t)
			w.die(t)
			a := w.fresh(t)
			a.handle(NetworkRecover{Code: w.sheet})
			waitAll(t, "the server's copy", func() bool { r := a.st.Network.Recover; return len(r.From) == 1 && r.From[0].Done }, a, w.box)
			// In the way of the folder: something that can't be removed.
			to := filepath.Join(filepath.Dir(a.net.recover.r.Member().Dir), w.l.m.Info.Network)
			stuck := filepath.Join(to, "held")
			if err := os.MkdirAll(stuck, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(stuck, "open"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(stuck, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })
			a.handle(NetworkRecoverGo{})
			waitAll(t, "the list", func() bool { return len(a.st.Asks) > 0 }, a, w.box)
			a.handle(asIs(a.st.Asks[0], "", []string{w.l.m.Info.Device, w.desk.net.info.Device}, nil))
			answer(t, a, "No secrets yet", true)
			waitAll(t, "that the folder is held", func() bool { return a.st.Network.Problem != "" }, a, w.box)
			if p := a.st.Network.Problem; !strings.Contains(p, "What was signed is kept") {
				t.Fatalf("it says %q", p)
			}
			if netmember.HowRescue(a.networkAt) != netmember.RescueTaken {
				t.Fatal("it isn't taken for one that stands")
			}
			free := func() {
				if err := os.Chmod(stuck, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			switch then {
			case "next":
				free()
				a.handle(NetworkRecoverGo{})
			case "cancel", "cancel and restart":
				a.handle(NetworkRecoverStop{})
				waitAll(t, "that kakel goes on by itself", func() bool { return strings.Contains(a.st.Network.Problem, "kakel goes on by itself") }, a, w.box)
				if then == "cancel and restart" {
					a.hubClose()
					free()
					a = wokenUp(t, a)
					t.Cleanup(a.hubClose)
				} else {
					free()
				}
			}
			waitAll(t, "the network back", func() bool { return a.st.Network.Sheet != nil }, a, w.box)
			t.Logf("said: %q", lastSaid(a, "Home is recovered").Body)
			if !a.hub.srv.Owned() {
				t.Error("the hub here has no network: it turns every computer away")
			}
			waitAll(t, "the server at the new hub", func() bool {
				a.showNetwork()
				w.box.showNetwork()
				return sameRoster(a, w.box) && a.st.Network.Reached && w.box.st.Network.Reached
			}, a, w.box)
			if then != "cancel and restart" {
				// There the secrets are locked still.
				w.isBack(t, a)
			}
		})
	}
}
