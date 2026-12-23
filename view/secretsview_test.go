package view

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// The secrets pane narrows its list to what is typed, names a key
// passphrase's key by its whole path, and shows a key's whole
// fingerprint apart from where it is.
func TestTheSecretsPaneFindsAndShowsWholly(t *testing.T) {
	win, _, publish := windowStage(t)
	st := app.State{
		Panes: []app.Pane{{ID: "p1", Title: "Secrets", Kind: app.KindSecrets}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1",
		Secrets: app.Secrets{Exists: true, Open: true,
			Items: []app.SecretItem{{ID: "1", Name: "db", User: "admin", Kind: secrets.Password},
				{ID: "2", Name: "work key", File: "/home/me/work/id_ed25519", Kind: secrets.Password},
				{ID: "3", Name: "mail", Kind: secrets.Password}},
			Keys: []app.SecretKey{{Name: "/home/me/.ssh/id_ed25519", Note: "on this computer", Fingerprint: "SHA256:0123456789abcdefghijklmnopqrstuvwxyzABCDEFG"}}},
	}
	publish(st)
	p := win.secrets
	if p == nil {
		t.Fatal("no secrets pane")
	}
	if row := p.table.Row("2"); row.Cells[1] != "/home/me/work/id_ed25519" {
		t.Fatalf("the key passphrase's row is %q", row.Cells)
	}
	if row := p.keys.Row("SHA256:0123456789abcdefghijklmnopqrstuvwxyzABCDEFG"); row.Cells[1] != "on this computer" || row.Cells[2] != "SHA256:0123456789abcdefghijklmnopqrstuvwxyzABCDEFG" {
		t.Fatalf("the key's row is %q", row.Cells)
	}
	p.find.SetText("wor", nil)
	p.show(st.Secrets, lastUI)
	if k, ok := p.table.Cursor(); !ok || k != "2" {
		t.Fatalf("finding, the cursor is on %q, %v", k, ok)
	}
	if said := p.act.label.Text; !strings.HasPrefix(said, "1 of 3 secrets") {
		t.Fatalf("finding, the count says %q", said)
	}
}

// A secret kept on this computer only says so in its row, and trouble with
// their file folds in under the header and away again.
func TestTheSecretsPaneSaysWhatIsKeptHere(t *testing.T) {
	win, _, publish := windowStage(t)
	st := app.State{
		Panes: []app.Pane{{ID: "p1", Title: "Secrets", Kind: app.KindSecrets}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1",
		Secrets: app.Secrets{Exists: true, Open: true, HereTrouble: "The secrets kept on this computer only can't be read.",
			Items: []app.SecretItem{{ID: "1", Name: "db", Kind: secrets.Password, Here: true},
				{ID: "2", Name: "mail", Kind: secrets.Password}}},
	}
	publish(st)
	p := win.secrets
	if p == nil {
		t.Fatal("no secrets pane")
	}
	if row := p.table.Row(secretKey(st.Secrets.Items[0])); row.Cells[3] != "On this computer only" {
		t.Errorf("the kept one's row is %q", row.Cells)
	}
	if row := p.table.Row("2"); row.Cells[3] != "" {
		t.Errorf("the synced one's row is %q", row.Cells)
	}
	if !p.hereTroubleFold.Open() || p.hereTrouble.Text != st.Secrets.HereTrouble {
		t.Errorf("the trouble isn't shown: %q", p.hereTrouble.Text)
	}
	st.Secrets.HereTrouble = ""
	publish(st)
	if p.hereTroubleFold.Open() {
		t.Error("the trouble stays open once it is gone")
	}
}

// Typed into who a secret is for, a server's name completes.
func TestAServersNameCompletes(t *testing.T) {
	names := []string{"prod-db", "prod-web", "desk"}
	for typed, want := range map[string]string{"de": "sk", "prod-d": "b", "prod": "-", "PROD-W": "eb", "x": ""} {
		if got := restOf(true, names, typed); got != want {
			t.Errorf("%q completes with %q, want %q", typed, got, want)
		}
	}
}

// A secret copied again has its own half minute: the first copy's time
// running out does not clear the second.
func TestACopyAgainHasItsOwnTime(t *testing.T) {
	win, _, publish := windowStage(t)
	st := app.State{Notices: []app.Notice{{ID: 1, Title: "db copied", Clipboard: "hunter2", Forget: true}}}
	publish(st)
	lastWindow.Frame(20 * time.Second)
	st.Notices = append(st.Notices, app.Notice{ID: 2, Title: "db copied", Clipboard: "hunter2", Forget: true})
	publish(st)
	lastWindow.Frame(15 * time.Second)
	if got := lastUI.Clipboard(); got != "hunter2" {
		t.Fatalf("the first copy's time up, the clipboard holds %q", got)
	}
	lastWindow.Frame(20 * time.Second)
	if got := lastUI.Clipboard(); got != "" {
		t.Fatalf("the second copy's time up, the clipboard holds %q", got)
	}
	_ = win
}

// A path on this machine completes as it is typed: a file's name, and a
// folder's with its separator.
func TestAPathCompletes(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"secrets.csv", "second.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "keys"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A link to a folder completes as the folder it leads to.
	if err := os.Symlink(filepath.Join(dir, "keys"), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	for typed, want := range map[string]string{
		filepath.Join(dir, "secr"): "ets.csv",
		filepath.Join(dir, "se"):   "c",
		filepath.Join(dir, "k"):    "eys" + sep,
		filepath.Join(dir, "x"):    "",
		filepath.Join(dir, "lin"):  "ked" + sep,
		dir + sep:                  "",
	} {
		if got := restOfPath(typed); got != want {
			t.Errorf("%q completes with %q, want %q", typed, got, want)
		}
	}
}

// The New SSH Key dialog refuses a path where a key is already, while
// it is open, so what was typed is not lost to a failure after.
func TestANewKeyWhereOneIsStaysOpenSayingSo(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{})
	at := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(at, []byte("a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	win.makeKeyDialog(lastUI)
	var path *widget.TextField
	for _, c := range formRows(formOf(win.dialog.Body)) {
		if f, ok := c.(*widget.TextField); ok && path == nil {
			path = f
		}
	}
	path.SetText(at, nil)
	if said := win.dialog.Check(); !strings.Contains(said, "is already there") {
		t.Fatalf("with a key there, the dialog says %q", said)
	}
	path.SetText(filepath.Join(t.TempDir(), "new_ed25519"), nil)
	if said := win.dialog.Check(); said != "" {
		t.Fatalf("with nothing there, the dialog says %q", said)
	}
	path.SetText(filepath.Join("keys", "new_ed25519"), nil)
	if said := win.dialog.Check(); !strings.Contains(said, "is not a full path") {
		t.Fatalf("with a path that is not full, the dialog says %q", said)
	}
}

// A note is lines of text: Enter in it starts a line, and the dialog
// saves only from its button.
func TestANoteTakesSeveralLines(t *testing.T) {
	win, _, publish := windowStage(t)
	publish(app.State{})
	win.secretForm(secrets.Note, nil, "", lastUI)
	for range 10 {
		lastWindow.Frame(time.Second / 60)
	}
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	var note *widget.TextArea
	for _, n := range formOf(win.dialog.Body).Focusables() {
		if a, ok := n.(*widget.TextArea); ok {
			note = a
		}
	}
	if note == nil {
		t.Fatal("the note is no text area")
	}
	lastUI.Focus(note)
	lastWindow.Input(gi.TextInput{Text: "one"})
	lastWindow.Input(gi.KeyPress{Key: gi.KeyEnter, Time: time.Now()})
	lastWindow.Input(gi.TextInput{Text: "two"})
	lastWindow.Frame(time.Second / 60)
	if note.Text() != "one\ntwo" || len(lastWindow.Client().Intents()) != 0 {
		t.Fatalf("the note reads %q, with %d intents sent", note.Text(), len(lastWindow.Client().Intents()))
	}
}

// A secret that changes where it is kept in place, as Let sync keeps its
// ID, doesn't pop: its row shrinks out as the new one grows in, on every
// frame, and the cursor stays on it.
func TestASecretKeptElsewhereInPlaceMovesToIt(t *testing.T) {
	win, _, publish := windowStage(t)
	st := app.State{
		Panes: []app.Pane{{ID: "p1", Title: "Secrets", Kind: app.KindSecrets}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1",
		Secrets: app.Secrets{Exists: true, Open: true,
			Items: []app.SecretItem{{ID: "1", Name: "db", Kind: secrets.Password, Here: true},
				{ID: "2", Name: "mail", Kind: secrets.Password}}},
	}
	publish(st)
	settle()
	p := win.secrets
	kept := secretKey(st.Secrets.Items[0])
	p.table.SetCursor(kept, lastUI)
	full, ok := p.table.RowRect(kept)
	if !ok {
		t.Fatal("the kept row isn't drawn")
	}
	st.Secrets.Items[0].Here = false
	publish(st)
	synced := secretKey(st.Secrets.Items[0])
	if synced == kept {
		t.Fatal("the row keeps its key")
	}
	var heights []float32
	for range 40 {
		frames(1)
		r, ok := p.table.RowRect(synced)
		if !ok {
			heights = append(heights, 0)
			continue
		}
		heights = append(heights, r.Size().H)
	}
	if heights[0] >= full.Size().H {
		t.Errorf("the new row is whole in the first frame: %v", heights)
	}
	for i := 1; i < len(heights); i++ {
		if heights[i] < heights[i-1]-0.5 {
			t.Errorf("the new row shrinks on its way in: %v", heights)
			break
		}
	}
	if last := heights[len(heights)-1]; last < full.Size().H-0.5 {
		t.Errorf("the new row ends at %v of %v", last, full.Size().H)
	}
	if k, ok := p.table.Cursor(); !ok || k != synced {
		t.Errorf("the cursor is on %q", k)
	}
	if row := p.table.Row(synced); row.Cells[3] != "" {
		t.Errorf("the row says %q", row.Cells)
	}
}

// The line saying that the secrets kept on this computer only are missing
// has an OK that folds in beside it, frame by frame, and dismisses it. One
// saying what still is has none.
func TestTheSecretsNoticeHasAnOKWhereItCanBeDismissed(t *testing.T) {
	win, _, publish := windowStage(t)
	st := app.State{
		Panes: []app.Pane{{ID: "p1", Title: "Secrets", Kind: app.KindSecrets}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1",
		Secrets: app.Secrets{Exists: true, Open: true, HereTrouble: "Can't read the secrets kept on this computer only: see the Window Log",
			Items: []app.SecretItem{{ID: "2", Name: "mail", Kind: secrets.Password}}},
	}
	publish(st)
	settle()
	p := win.secrets
	if p.hereOKFold.Open() {
		t.Error("an OK beside a line that can't be dismissed")
	}
	st.Secrets.HereTrouble, st.Secrets.HereDismiss = "1 secret kept on this computer only is missing: their file, secrets-here.json, was not found", true
	publish(st)
	var widths []float32
	for range 30 {
		frames(1)
		b, ok := lastUI.Bounds(p.hereOKFold)
		if !ok {
			t.Fatal("the OK isn't drawn")
		}
		widths = append(widths, b.Size().W)
	}
	if widths[0] <= 0 || widths[0] >= widths[len(widths)-1] {
		t.Errorf("the OK doesn't fold in: %v", widths)
	}
	ok, _ := lastUI.Bounds(p.hereOK)
	drainIntents()
	click(ok.Center(), gi.ButtonPrimary)
	got := sentIntents()
	if len(got) != 1 {
		t.Fatalf("the OK sent %v", got)
	}
	if _, ok := got[0].(app.DismissSecretsNotice); !ok {
		t.Errorf("the OK sent %T", got[0])
	}
}

// A save that met a change every time opens the form again with what was
// typed, keeps the value it was opened with, says why above the fields,
// and saves again from there.
func TestAFormOpenedAgainKeepsWhatWasTypedAndSaysWhy(t *testing.T) {
	win, _, publish := windowStage(t)
	item := app.SecretItem{ID: "s1", Name: "db", User: "robin", Kind: secrets.Password}
	again := "Not saved yet: your secrets were changed somewhere else each time this was saved. What you typed is still here: save again."
	publish(app.State{Secrets: app.Secrets{Exists: true, Open: true, Items: []app.SecretItem{item},
		Editing: []app.SecretEdit{{Seq: 1, Item: item, Value: "typed", Was: "old", Again: again}}}})
	if win.dialog == nil {
		t.Fatal("no form opened again")
	}
	if win.dialog.Title != "Edit db" {
		t.Errorf("the form is called %q", win.dialog.Title)
	}
	if !slices.Contains(labelsIn(win.dialog.Body), again) {
		t.Error("the form doesn't say why it is open again")
	}
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	in, _ := win.dialog.OnAccept(lastUI).(app.PutSecret)
	if in != (app.PutSecret{ID: "s1", Name: "db", User: "robin", Kind: secrets.Password, Value: "typed", Was: "old"}) {
		t.Errorf("saved again, it sends %#v", in)
	}
	// A new one that couldn't be saved is still Add.
	publish(app.State{Secrets: app.Secrets{Exists: true, Open: true, Items: []app.SecretItem{item},
		Editing: []app.SecretEdit{{Seq: 2, Item: app.SecretItem{Name: "mail", Kind: secrets.Password}, Value: "t2", Again: again}}}})
	if win.dialog == nil || win.dialog.Title != "Add Secret" {
		t.Errorf("a new one opened again is %+v", win.dialog)
	}
}
