package view

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/gunim/geom"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// Pictures, moving, of History as its item goes with a value shown, is
// forgotten, and hides; and of rows that say a passphrase changed, or say
// nothing where what changed isn't known. Run on a private X server:
//
//	DISPLAY=:93 KAKEL_SHOTS=/tmp/shots go test ./view -run TestShotsSecretHistoryGoes
func TestShotsSecretHistoryGoes(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the pictures to")
	}
	shown := func() []app.SecretEarlier {
		e := hsEarlier(4, true)
		e[0].Changed = []secrets.Field{secrets.FieldValue, secrets.FieldNotes, secrets.FieldLogins}
		e[0].Notes, e[0].Logins = "made-up notes", []string{"example.org"}
		e[1].Changed = []secrets.Field{secrets.FieldName, secrets.FieldUser}
		e[2].Changed = nil
		e[3].Kind, e[3].Changed = secrets.SSHKey, []secrets.Field{secrets.FieldPassphrase}
		return e
	}
	shots := []struct {
		name string
		do   func(t *testing.T, win *Window, publish func(app.State))
	}{
		{"x1-removed-with-a-value-shown", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, shown())
			settle()
			publish(hsState(nil))
		}},
		{"x2-forgotten", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, shown())
			settle()
			publish(hsState(rvPage(nil)))
		}},
		{"x0-rows", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, shown())
		}},
		{"x3-hide", func(t *testing.T, win *Window, publish func(app.State)) {
			hsOpen(t, win, publish, shown())
			settle()
			publish(hsState(rvPage(hsEarlier(4, false))))
		}},
	}
	for _, s := range shots {
		size := geom.Sz(1000, 760)
		win, _, publish := windowStageOf(t, size)
		s.do(t, win, publish)
		for i := range 12 {
			frames(1)
			ssWrite(t, filepath.Join(dir, "frames", fmt.Sprintf("%s-%02d.png", s.name, i)), size)
		}
		settle()
		ssWrite(t, filepath.Join(dir, s.name+".png"), size)
	}
}
