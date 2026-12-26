package view

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// Pictures of History (#517): the page sliding in, a value folding open and
// away, a new earlier value growing in, Forget History's question, the
// question of Sync with my laptops and desktops, and a long history, dark,
// light and narrow, each with frames of the move. Run on a private X server:
//
//	DISPLAY=:57 KAKEL_SHOTS=/tmp/shots go test ./view -run TestShotsSecretHistory
//
// KAKEL_SHOTS_ONLY names the start of those to take. Names and values are
// made up.
func TestShotsSecretHistory(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the pictures to")
	}
	page := func(earlier []app.SecretEarlier) *app.SecretHistory {
		return &app.SecretHistory{ID: "GitHub", Name: "GitHub", Kind: secrets.Password, Read: true, Earlier: earlier}
	}
	type shot struct {
		name string
		// do brings the window to what is pictured, the move pictured last:
		// frames are taken of what it starts.
		do func(t *testing.T, win *Window, publish func(app.State))
	}
	shots := []shot{
		{"h1-slides-in", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, hsEarlier(4, false))
		}},
		{"h2-value-folds-open", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, hsEarlier(4, false))
			settle()
			publish(hsState(page(hsEarlier(4, true))))
		}},
		{"h3-value-folds-away", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, hsEarlier(4, true))
			settle()
			publish(hsState(page(hsEarlier(4, false))))
		}},
		{"h4-new-grows-in", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, hsEarlier(3, false))
			settle()
			more := append([]app.SecretEarlier{{ID: "new", At: hsAt.Add(90 * 60e9), From: ssDesktop, Name: "GitHub", Kind: secrets.Password}}, hsEarlier(3, false)...)
			publish(hsState(page(more)))
		}},
		{"h5-forget-asks", func(t *testing.T, win *Window, publish func(app.State)) {
			h := hsOpen(t, win, publish, hsEarlier(4, false))
			settle()
			ssClick(h.forget)
		}},
		{"h6-forgotten", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, hsEarlier(4, false))
			settle()
			publish(hsState(page(nil)))
		}},
		{"h7-let-sync-asks", func(t *testing.T, win *Window, publish func(app.State)) {
			publish(hsState(nil))
			settle()
			win.letSyncDialog(hsItem(win, "Office door"), lastUI)
		}},
		{"h8-long", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, hsEarlier(40, false))
		}},
		{"h9-back", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, hsEarlier(4, false))
			settle()
			win.secrets.back(lastUI)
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
			for i := range 6 {
				frames(2)
				ssWrite(t, filepath.Join(dir, "frames", fmt.Sprintf("%s-%s-%d.png", s.name, v.name, i)), v.size)
			}
			settle()
			settle()
			ssWrite(t, filepath.Join(dir, s.name+"-"+v.name+".png"), v.size)
		}
	}
}
