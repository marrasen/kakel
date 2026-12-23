package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// The page of SSH keys in the secrets (#516).

// skItem is an SSH key as the list has it.
func skItem(name string) app.SecretItem {
	return app.SecretItem{ID: name, Name: name, Kind: secrets.SSHKey, Synced: true, KeyType: "ED25519",
		Fingerprint: "SHA256:Qm4vT8sYw1LkP0xZrB7nHc3JdE6uGa9FfXo2iKtVyMs", Sum: "sum of " + name}
}

// fieldsOf are the dialog's text fields, in the order the form has them.
func fieldsOf(d *widget.Dialog) []*widget.TextField {
	var out []*widget.TextField
	walkNodes(d.Body, func(n gunim.Node) {
		if f, ok := n.(*widget.TextField); ok {
			out = append(out, f)
		}
	})
	return out
}

// field is the dialog's text field at, as fieldsOf counts them.
func field(t *testing.T, d *widget.Dialog, at int) *widget.TextField {
	t.Helper()
	f := fieldsOf(d)
	if at >= len(f) {
		t.Fatalf("the dialog has %d fields", len(f))
	}
	return f[at]
}

// An SSH key's row has its badge, its fingerprint for what it is, and SSH
// key for its kind; one that doesn't sign in here says so where it is kept.
func TestAnSSHKeysRowHasItsBadgeAndFingerprint(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	bad := skItem("id_old")
	bad.Trouble = "Its passphrase doesn't open the key."
	items := append(ssItems(true, nil), skItem("id_work"), bad)
	publish(ssSecrets(ssOn(), items)())
	settle()
	r := win.secrets.table.Row(secretKey(skItem("id_work")))
	if r.Icon != sshKeyIcon || r.IconInk == nil || !slices.Equal(r.Cells, []string{"id_work", skItem("").Fingerprint, "SSH key", ""}) {
		t.Errorf("the row is %+v", r)
	}
	if r := win.secrets.table.Row(secretKey(bad)); r.Cells[3] != "Doesn't sign in here" {
		t.Errorf("the row that doesn't sign in is %+v", r)
	}
	// A password's row has no badge.
	if r := win.secrets.table.Row("GitHub"); r.Icon != nil {
		t.Errorf("a password's row has %v", r.Icon)
	}
}

// A synced SSH key comes into the list as a row that grows in, frame by
// frame, and its badge with it.
func TestAnSSHKeyThatComesGrowsIn(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	items := ssItems(true, nil)
	publish(ssSecrets(ssOn(), items)())
	settle()
	more := append(slices.Clone(items), skItem("Bakery key"))
	slices.SortStableFunc(more, func(a, b app.SecretItem) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	i := slices.IndexFunc(more, func(it app.SecretItem) bool { return it.ID == "Bakery key" })
	under := secretKey(more[i+1])
	was, _ := win.secrets.table.RowRect(under)
	publish(ssSecrets(ssOn(), more)())
	var ys []float32
	for range 30 {
		frames(1)
		if r, ok := win.secrets.table.RowRect(under); ok {
			ys = append(ys, r.Min.Y)
		}
	}
	if len(ys) == 0 {
		t.Fatal("the row under it isn't drawn")
	}
	end := ys[len(ys)-1]
	if end-was.Min.Y < 10 || !slices.ContainsFunc(ys, func(y float32) bool { return y > was.Min.Y+1 && y < end-1 }) {
		t.Errorf("the key's row doesn't grow in from %v: %v", was.Min.Y, ys)
	}
}

// Add SSH Key asks for the file and its passphrase, which may stay empty, and
// while the secrets sync, whether to keep it on this computer only.
func TestAddSSHKeySendsTheFileAndItsPassphrase(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	publish(ssSecrets(ssOn(), ssItems(true, nil))())
	settle()
	ssClick(win.secrets.addSSH)
	settle()
	d := win.dialog
	if d == nil || d.Title != "Add SSH Key" {
		t.Fatalf("the dialog is %+v", d)
	}
	if why := d.Check(); why != "Enter a file" {
		t.Errorf("empty, it says %q", why)
	}
	field(t, d, 0).SetText("~/.ssh/id_work", lastUI)
	if why := d.Check(); why != "" {
		t.Errorf("with a file, it says %q", why)
	}
	field(t, d, 1).SetText("words", lastUI)
	sentIntents()
	lastUI.Send(d, d.OnAccept(lastUI))
	frames(2)
	sent := sentOf[app.AddSSHKey]()
	if len(sent) != 1 || sent[0].Seq == 0 {
		t.Fatalf("it sends %+v", sent)
	}
	seq := sent[0].Seq
	sent[0].Seq = 0
	if sent[0] != (app.AddSSHKey{Path: "~/.ssh/id_work", Passphrase: "words"}) {
		t.Errorf("it sends %+v", sent)
	}
	waits(t, win, d)
	answered(t, win, publish, ssSecrets(ssOn(), ssItems(true, nil))(), app.KeyForm{Seq: seq, Done: true}, d)
}

// waits fails unless d is open still, waiting for the answer: its fields
// still, OK pressed once, and the line saying it works folded in.
func waits(t *testing.T, win *Window, d *widget.Dialog) {
	t.Helper()
	if win.dialog != d {
		t.Fatal("the form closed before the answer came")
	}
	if !d.OK().Disabled {
		t.Error("OK may be pressed again while it works")
	}
	for _, f := range fieldsOf(d) {
		if !f.Disabled {
			t.Error("a field may be typed in while it works")
		}
	}
	if k := win.keyForm; k == nil || !k.busyAt.Open() || !k.bar.Indeterminate {
		t.Error("nothing says it works")
	}
}

// answered publishes the answer a to the form d, done: d closes.
func answered(t *testing.T, win *Window, publish func(app.State), st app.State, a app.KeyForm, d *widget.Dialog) {
	t.Helper()
	st.Secrets.KeyForm = a
	publish(st)
	settle()
	if win.dialog == d {
		t.Error("the form stays open once it was done")
	}
}

// A key that couldn't be added keeps the form open, with what was typed in
// it, and the reason folding in over it, frame by frame.
func TestAddSSHKeyThatFailsSaysWhyInTheForm(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	st := ssSecrets(ssOn(), ssItems(true, nil))()
	publish(st)
	settle()
	ssClick(win.secrets.addSSH)
	settle()
	d := win.dialog
	field(t, d, 0).SetText("~/.ssh/id_gone", lastUI)
	field(t, d, 1).SetText("words", lastUI)
	sentIntents()
	lastUI.Send(d, d.OnAccept(lastUI))
	frames(2)
	sent := sentOf[app.AddSSHKey]()
	if len(sent) != 1 {
		t.Fatalf("it sends %+v", sent)
	}
	k := win.keyForm
	st.Secrets.KeyForm = app.KeyForm{Seq: sent[0].Seq, Why: "There is no file there."}
	publish(st)
	var shown []float32
	for range 30 {
		frames(1)
		shown = append(shown, k.whyAt.Shown())
	}
	if win.dialog != d {
		t.Fatal("the form closed on a key that couldn't be added")
	}
	if k.why.Text != "There is no file there." || !k.whyAt.Open() {
		t.Errorf("the form says %q, open %v", k.why.Text, k.whyAt.Open())
	}
	if !slices.ContainsFunc(shown, func(f float32) bool { return f > 0.05 && f < 0.95 }) || shown[len(shown)-1] != 1 {
		t.Errorf("the reason doesn't fold in: %v", shown)
	}
	if field(t, d, 0).Text() != "~/.ssh/id_gone" || field(t, d, 1).Text() != "words" || field(t, d, 0).Disabled || d.OK().Disabled {
		t.Error("what was typed isn't kept, or can't be changed")
	}
	if k.busyAt.Open() {
		t.Error("it says it works still")
	}
	// Sent again, the reason folds away while it works.
	sentIntents()
	lastUI.Send(d, d.OnAccept(lastUI))
	frames(2)
	if k.whyAt.Open() {
		t.Error("the reason stays while it is tried again")
	}
}

// An answer for a form closed meanwhile is said in a notice.
func TestAnAnswerForAKeyFormClosedIsANotice(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	st := ssSecrets(ssOn(), ssItems(true, nil))()
	publish(st)
	settle()
	ssClick(win.secrets.addSSH)
	settle()
	d := win.dialog
	field(t, d, 0).SetText("~/.ssh/id_work", lastUI)
	sentIntents()
	lastUI.Send(d, d.OnAccept(lastUI))
	frames(2)
	sent := sentOf[app.AddSSHKey]()
	lastUI.Send(d, d.OnDismiss(lastUI))
	d.Close(lastUI)
	settle()
	had := win.toasts.Len()
	st.Secrets.KeyForm = app.KeyForm{Seq: sent[0].Seq, Why: "There is no file there."}
	publish(st)
	frames(2)
	if win.toasts.Len() != had+1 {
		t.Error("the answer isn't said")
	}
}

// Edit of an SSH key opens its own form: a new passphrase twice, or none,
// with the key's sum as the form saw it; the passphrase isn't in it.
func TestEditOfAnSSHKeyChangesItsPassphrase(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	it := skItem("id_work")
	st := ssSecrets(ssOn(), append(ssItems(true, nil), it))()
	publish(st)
	settle()
	st.Secrets.Editing = []app.SecretEdit{{Seq: 1, Item: it}}
	publish(st)
	settle()
	d := win.dialog
	if d == nil || d.Title != "Edit id_work" {
		t.Fatalf("the dialog is %+v", d)
	}
	pass, again := field(t, d, 1), field(t, d, 2)
	if !pass.Secret || pass.Text() != "" {
		t.Errorf("the passphrase field shows %q, secret %v", pass.Text(), pass.Secret)
	}
	pass.SetText("new words", lastUI)
	if why := d.Check(); why != "Passphrases don't match" {
		t.Errorf("not the same twice, it says %q", why)
	}
	again.SetText("new words", lastUI)
	sentIntents()
	lastUI.Send(d, d.OnAccept(lastUI))
	frames(2)
	want := app.ChangeSSHKey{ID: "id_work", Name: "id_work", Was: "sum of id_work", NewPassphrase: "new words"}
	sent := sentOf[app.ChangeSSHKey]()
	if len(sent) != 1 || sent[0].Seq == 0 {
		t.Fatalf("it sends %+v", sent)
	}
	seq := sent[0].Seq
	sent[0].Seq = 0
	if sent[0] != want {
		t.Errorf("it sends %+v", sent)
	}
	waits(t, win, d)
	st.Secrets.Editing = nil
	answered(t, win, publish, st, app.KeyForm{Seq: seq, Done: true}, d)
}

// Ticking No passphrase in Edit says, folding in, what Save as File then
// writes, and away again as it is unticked.
func TestNoPassphraseInEditSaysWhatSaveAsFileWrites(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	it := skItem("id_work")
	st := ssSecrets(ssOn(), append(ssItems(true, nil), it))()
	publish(st)
	settle()
	st.Secrets.Editing = []app.SecretEdit{{Seq: 1, Item: it}}
	publish(st)
	settle()
	d := win.dialog
	var none *widget.Checkbox
	var fold *widget.Fold
	walkNodes(d.Body, func(n gunim.Node) {
		switch n := n.(type) {
		case *widget.Checkbox:
			none = n
		case *widget.Fold:
			walkNodes(n, func(m gunim.Node) {
				if l, ok := m.(*widget.Label); ok && strings.Contains(l.Text, "anybody who gets it can use") {
					fold = n
				}
			})
		}
	})
	if none == nil || fold == nil || fold.Open() {
		t.Fatalf("no box, or no warning folded away: %v %v", none, fold)
	}
	lastUI.Send(none, none.OnChange(true, lastUI))
	var shown []float32
	for range 30 {
		frames(1)
		shown = append(shown, fold.Shown())
	}
	if !fold.Open() || !slices.ContainsFunc(shown, func(f float32) bool { return f > 0.05 && f < 0.95 }) {
		t.Errorf("the warning doesn't fold in: %v", shown)
	}
	if !field(t, d, 1).Disabled || !field(t, d, 2).Disabled {
		t.Error("the passphrase fields take a passphrase with No passphrase ticked")
	}
	lastUI.Send(none, none.OnChange(false, lastUI))
	settle()
	if fold.Open() {
		t.Error("the warning stays with No passphrase unticked")
	}
}

// The row's menu of an SSH key saves it as a file; a password's has no such
// thing.
func TestTheMenuOfAnSSHKeySavesItAsAFile(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	items := append(ssItems(true, nil), skItem("id_work"))
	publish(ssSecrets(ssOn(), items)())
	settle()
	p := win.secrets
	has := func(it app.SecretItem) bool {
		return slices.ContainsFunc(p.moreItems(it, true), func(m widget.MenuItem) bool { return m.Label == "Save as File…" })
	}
	if !has(skItem("id_work")) || has(items[0]) {
		t.Error("Save as File… is on the wrong menus")
	}
	win.saveSSHKeyDialog(skItem("id_work"), lastUI)
	settle()
	d := win.dialog
	if d == nil || d.Title != "Save id_work as File" {
		t.Fatalf("the dialog is %+v", d)
	}
	field(t, d, 0).SetText("~/keys/id_work", lastUI)
	sentIntents()
	lastUI.Send(d, d.OnAccept(lastUI))
	frames(2)
	sent := sentOf[app.SaveSSHKeyAs]()
	if len(sent) != 1 || sent[0].Seq == 0 {
		t.Fatalf("it sends %+v", sent)
	}
	seq := sent[0].Seq
	sent[0].Seq = 0
	if sent[0] != (app.SaveSSHKeyAs{ID: "id_work", Path: "~/keys/id_work"}) {
		t.Errorf("it sends %+v", sent)
	}
	waits(t, win, d)
	answered(t, win, publish, ssSecrets(ssOn(), items)(), app.KeyForm{Seq: seq, Done: true}, d)
}

// The list of what a removed computer could read has the SSH keys first, in
// a group of their own that folds in frame by frame.
func TestTheChangeListHasTheSSHKeysFirst(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	sy := ssOn()
	sy.Change = &app.SecretsChange{Device: ssLaptop, Total: 2, Items: []app.ChangeItem{
		{ID: "id_work", Name: "id_work", About: "Make a new key, put it on the servers that take this one, and take this one off them.", Key: true},
		{ID: "Bank", Name: "Bank", About: "robin"}}}
	publish(ssSecrets(sy, ssItems(true, nil))())
	settle()
	c := win.secrets.change
	win.secrets.openChange(lastUI)
	settle()
	if !c.keysAt.Open() || !c.othersAt.Open() || c.serversAt.Open() {
		t.Errorf("open: keys %v, servers %v, others %v", c.keysAt.Open(), c.serversAt.Open(), c.othersAt.Open())
	}
	// A key has no Edit…: a new passphrase leaves the key as it was.
	for _, k := range c.keys.Children() {
		if r, ok := k.(*changeRow); ok && r.edit.Open() {
			t.Error("an SSH key on the list has Edit…")
		}
	}
	keysAt, _ := lastUI.Bounds(c.keysAt)
	othersAt, _ := lastUI.Bounds(c.othersAt)
	if keysAt.Min.Y >= othersAt.Min.Y {
		t.Errorf("the keys at %v, the others at %v", keysAt, othersAt)
	}
	// The keys go: their group folds away, a frame at a time.
	sy.Change.Items, sy.Change.Total = sy.Change.Items[1:], 1
	publish(ssSecrets(sy, ssItems(true, nil))())
	var shown []float32
	for range 30 {
		frames(1)
		shown = append(shown, c.keysAt.Shown())
	}
	if !slices.ContainsFunc(shown, func(s float32) bool { return s > 0.05 && s < 0.95 }) || shown[len(shown)-1] != 0 {
		t.Errorf("the group doesn't fold away: %v", shown)
	}
}

// A search finds an SSH key by "ssh", by its type and by its fingerprint.
func TestASearchFindsAnSSHKeyByWhatItIs(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	st := ssSecrets(ssOn(), append(ssItems(true, nil), skItem("Bakery")))()
	publish(st)
	settle()
	p := win.secrets
	for _, find := range []string{"ssh", "ed25519", "Qm4vT8sY"} {
		p.find.SetText(find, nil)
		p.show(st.Secrets, lastUI)
		if k, ok := p.table.Cursor(); !ok || k != secretKey(skItem("Bakery")) {
			t.Errorf("finding %q, the cursor is on %q, %v", find, k, ok)
		}
	}
}

// The line over the list saying what to do of an SSH key has a slot of its
// own: the line about what is kept here doesn't hide it, nor it that one.
func TestTheKeyLineHasASlotOfItsOwn(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	st := ssSecrets(ssOn(), append(ssItems(true, nil), skItem("Bakery")))()
	st.Secrets.HereTrouble = "The secrets kept on this computer only can't be read."
	st.Secrets.KeyTrouble = "Bakery also unlocks your secrets here."
	publish(st)
	settle()
	p := win.secrets
	if !p.hereTroubleFold.Open() || !p.keyTroubleFold.Open() || p.keyTrouble.Text != st.Secrets.KeyTrouble {
		t.Fatalf("here %v, key %v %q", p.hereTroubleFold.Open(), p.keyTroubleFold.Open(), p.keyTrouble.Text)
	}
	st.Secrets.KeyTrouble = ""
	publish(st)
	settle()
	if p.keyTroubleFold.Open() || !p.hereTroubleFold.Open() {
		t.Error("the key line went with the other, or stayed")
	}
}

// As the answer to the Add SSH Key form comes, the line with the working bar
// folds away with its stripe still moving: the stripe never vanishes from an
// empty track while the line is still in sight. Nothing pops (CLAUDE.md).
func TestTheKeyFormsStripeFoldsAwayWithItsLine(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	st := ssSecrets(ssOn(), ssItems(true, nil))()
	publish(st)
	settle()
	ssClick(win.secrets.addSSH)
	settle()
	d := win.dialog
	field(t, d, 0).SetText("~/.ssh/id_gone", lastUI)
	sentIntents()
	lastUI.Send(d, d.OnAccept(lastUI))
	settle()
	sent := sentOf[app.AddSSHKey]()
	if len(sent) != 1 {
		t.Fatalf("it sends %+v", sent)
	}
	k := win.keyForm
	if k.busyAt.Shown() != 1 || !k.bar.Indeterminate {
		t.Fatalf("not working: shown %v, moving %v", k.busyAt.Shown(), k.bar.Indeterminate)
	}
	st.Secrets.KeyForm = app.KeyForm{Seq: sent[0].Seq, Why: "There is no file there."}
	publish(st)
	for i := range 30 {
		frames(1)
		if s := k.busyAt.Shown(); s > 0.2 && !k.bar.Indeterminate {
			t.Fatalf("frame %d: the line is %.0f%% shown and its stripe is gone already", i, s*100)
		}
	}
}
