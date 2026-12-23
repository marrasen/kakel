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
	if sent := sentOf[app.AddSSHKey](); len(sent) != 1 || sent[0] != (app.AddSSHKey{Path: "~/.ssh/id_work", Passphrase: "words"}) {
		t.Errorf("it sends %+v", sent)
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
	if sent := sentOf[app.ChangeSSHKey](); len(sent) != 1 || sent[0] != want {
		t.Errorf("it sends %+v", sent)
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
	if sent := sentOf[app.SaveSSHKeyAs](); len(sent) != 1 || sent[0] != (app.SaveSSHKeyAs{ID: "id_work", Path: "~/keys/id_work"}) {
		t.Errorf("it sends %+v", sent)
	}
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
