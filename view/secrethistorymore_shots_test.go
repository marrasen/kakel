package view

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// More pictures of History (#517), moving: locked with a value shown, opened
// again, long names, looking, empty, and a key's earlier passphrase.
// Run on a private X server:
//
//	DISPLAY=:93 KAKEL_SHOTS=/tmp/shots go test ./view -run TestShotsSecretHistoryMore
//
// Names and values are made up.
func TestShotsSecretHistoryMore(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the pictures to")
	}
	long := strings.Repeat("Shared build server for the whole team ", 3)
	shots := []struct {
		name string
		do   func(t *testing.T, win *Window, publish func(app.State))
	}{
		{"r1-locked-with-a-value-shown", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, hsEarlier(3, true))
			settle()
			st := hsState(nil)
			st.Secrets.Open = false
			publish(st)
		}},
		{"r2-opened-again-after-back", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, hsEarlier(3, true))
			settle()
			win.secrets.back(lastUI)
			publish(hsState(nil))
			settle()
			win.secrets.openHistory(hsItem(win, "GitHub"), lastUI)
			publish(hsState(rvPage(hsEarlier(3, false))))
		}},
		{"r3-long-names", func(t *testing.T, win *Window, publish func(app.State)) {
			e := hsEarlier(3, true)
			for i := range e {
				e[i].Name, e[i].User = long, "robin.someone.with.a.long.address@example.org"
			}
			e[0].Value = strings.Repeat("a-long-recovery-code ", 20)
			hsOpen(t, win, publish, e)
		}},
		{"r4-looking-then-read", func(t *testing.T, win *Window, publish func(app.State)) {
			publish(hsState(nil))
			settle()
			win.secrets.openHistory(hsItem(win, "GitHub"), lastUI)
			for range 10 {
				frames(1)
			}
			publish(hsState(rvPage(hsEarlier(4, false))))
		}},
		{"r5-empty", func(t *testing.T, win *Window, publish func(app.State)) {
			publish(hsState(nil))
			settle()
			win.secrets.openHistory(hsItem(win, "GitHub"), lastUI)
			publish(hsState(rvPage(nil)))
		}},
		{"r6-passphrase-of-a-key", func(t *testing.T, win *Window, publish func(app.State)) {
			publish(hsState(nil))
			settle()
			win.secrets.openHistory(hsItem(win, "GitHub"), lastUI)
			e := []app.SecretEarlier{
				{ID: "k1", At: hsAt, From: ssLaptop, Name: "GitHub", Kind: secrets.SSHKey, Shown: true, Empty: true},
				{ID: "p1", At: hsAt.Add(-48 * time.Hour), From: ssDesktop, Name: "id_work", Kind: secrets.Passphrase, NoPutBack: true},
			}
			publish(hsState(&app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.SSHKey, Read: true, Earlier: e}))
		}},
	}
	for _, v := range []struct {
		name  string
		size  geom.Size
		light bool
	}{{"dark", geom.Sz(1000, 760), false}, {"light", geom.Sz(1000, 760), true}, {"narrow", geom.Sz(420, 800), false}} {
		for _, s := range shots {
			if !strings.HasPrefix(s.name, os.Getenv("KAKEL_SHOTS_ONLY")) {
				continue
			}
			win, _, publish := windowStageOf(t, v.size)
			if v.light {
				smLightShots(t, win)
			}
			s.do(t, win, publish)
			for i := range 8 {
				frames(2)
				ssWrite(t, filepath.Join(dir, "frames", fmt.Sprintf("%s-%s-%d.png", s.name, v.name, i)), v.size)
			}
			settle()
			settle()
			ssWrite(t, filepath.Join(dir, s.name+"-"+v.name+".png"), v.size)
		}
	}
}
