package view

import (
	"slices"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// SSH keys in the secrets (#516): a key file and its passphrase as one item,
// added from a file, given a new passphrase, and saved as a file again.

// sshKeyIcon is an SSH key's badge in the list, and on Add SSH Key.
var sshKeyIcon = icon.Key

// sshKeyRow is the row of an SSH key in the list: the key's badge before its
// name, its fingerprint for what it is, and where it is kept, or that it
// doesn't sign in here.
func sshKeyRow(it app.SecretItem) widget.TableRow {
	return widget.TableRow{Cells: []string{it.Name, it.Fingerprint, "SSH key", secretWhere(it)}, Icon: sshKeyIcon, IconInk: &widget.Accent}
}

// keyForms counts the SSH key forms sent: each is answered by its own
// number (app.KeyForm).
var keyForms uint64

// keyForm is an SSH key form waiting for the program's answer: open, with
// what was typed in it, the fields still, and a line saying it works. An
// answer that it couldn't be done says why in the form, which stays open; one
// that it was closes it. A form closed meanwhile is told in a notice.
type keyForm struct {
	seq    uint64
	title  string
	d      *widget.Dialog
	why    *widget.Label
	whyAt  *widget.Fold
	busyAt *widget.Fold
	bar    *widget.ProgressBar
	// still sets the fields still, or lets them be typed in again.
	still  func(bool)
	closed bool
}

// newKeyForm is form with the line saying why it couldn't be done folding in
// over it, and the line saying it works under it.
func newKeyForm(title string, d *widget.Dialog, form *widget.Form, working string, still func(bool)) *keyForm {
	k := &keyForm{title: title, d: d, still: still, why: widget.NewLabel("")}
	k.why.Color, k.why.Fades = widget.FieldErrorInk, true
	k.whyAt = widget.NewFold(under(k.why, keyFormPad), false)
	// Moving only while it waits: a bar folded away draws nothing.
	bar := widget.NewProgressBar()
	k.bar = bar
	says := faintLabel(working)
	busy := widget.Column(says, bar)
	busy.Cross, busy.Gap = widget.CrossStretch, keyFormGap
	k.busyAt = widget.NewFold(under(busy, keyFormPad), false)
	col := widget.Column(k.whyAt, form, k.busyAt)
	col.Cross = widget.CrossStretch
	d.Body = &wideBody{Flex: col, form: form}
	d.StayOpen = true
	return k
}

// keyFormPad is the room round the lines over and under an SSH key form.
var keyFormPad = theme.Insets("kakel.secrets.keyform.pad", geom.Insets{Top: 4, Bottom: 8})

// keyFormGap is the room between the words saying it works and the bar.
var keyFormGap = theme.Length("kakel.secrets.keyform.gap", 6)

// send sends what the form asks, numbered, and has the form wait for the
// answer: still, OK pressed once.
func (k *keyForm) send(u *gunim.UI, ask func(seq uint64) gunim.Intent) gunim.Intent {
	keyForms++
	k.seq = keyForms
	k.still(true)
	k.d.OK().Disabled = true
	k.whyAt.SetOpen(false, u)
	k.bar.Indeterminate = true
	k.busyAt.SetOpen(true, u)
	u.Invalidate()
	return ask(k.seq)
}

// answered takes the program's answer, where it is this form's.
func (w *Window) keyFormAnswered(a app.KeyForm, u *gunim.UI) {
	k := w.keyForm
	if k == nil || k.seq == 0 || a.Seq != k.seq {
		return
	}
	w.keyForm = nil
	// The stripe goes on moving while its line folds away, and stops once
	// out of sight by itself (a bar not painted lets the window rest).
	if k.closed {
		if !a.Done && a.Why != "" {
			w.toast(widget.Toast{Title: k.title, Body: a.Why}, u)
		}
		return
	}
	if a.Done {
		k.d.Close(u)
		return
	}
	k.still(false)
	k.d.OK().Disabled = false
	k.busyAt.SetOpen(false, u)
	k.why.Text = a.Why
	k.whyAt.SetOpen(true, u)
	w.keyForm = k
	k.seq = 0
	u.Invalidate()
}

// openKeyForm opens d, the form k, as the one waiting for answers.
func (w *Window) openKeyForm(k *keyForm, u *gunim.UI) {
	k.d.OnDismiss = func(u *gunim.UI) gunim.Intent {
		// An answer still to come is said in a notice.
		k.closed = true
		if k.seq == 0 && w.keyForm == k {
			w.keyForm = nil
		}
		return app.DialogClosed{}
	}
	w.keyForm = k
	w.openDialog(k.d, u)
}

// addSSHKeyDialog asks for a key file to keep in the secrets with its
// passphrase: one the secrets keep for that file already comes with it, so
// the field may stay empty.
func (w *Window) addSSHKeyDialog(st app.Secrets, u *gunim.UI) {
	path, pass := widget.NewTextField(), widget.NewTextField()
	path.Placeholder = "~/.ssh/id_ed25519"
	completesPaths(path)
	pass.Secret, pass.Placeholder = true, "Optional"
	about := "The key file and its passphrase are kept as one. A passphrase saved for that file comes with it. The file stays where it is."
	if st.Sync.Syncs {
		about = "The key file and its passphrase are kept as one, and go to your other computers, which sign in with it. A passphrase saved for that file comes with it. The file stays where it is."
	}
	form := widget.NewForm().Add("", widget.NewLabel(about)).Add("File", path).Add("Passphrase", pass)
	var here *widget.Checkbox
	if st.Sync.Shown {
		here = widget.NewCheckbox("Keep on this computer only")
		form.Add("", here)
	}
	// The first SSH key, where nothing syncs, makes the vault file one an
	// older kakel refuses (review/ssh-keys-sync.md): said before it is.
	if !st.Sync.On && !slices.ContainsFunc(st.Items, isSSHKey) {
		older := faintLabel("Once your secrets hold an SSH key, an older kakel on this computer can't open them.")
		older.Size = widget.CaptionSize
		form.Add("", older)
	}
	d := widget.NewDialog("Add SSH Key")
	d.SetButtons("Add", "Cancel")
	k := newKeyForm("Couldn't add the SSH key", d, form, "Opening the key…", func(on bool) {
		path.Disabled, pass.Disabled = on, on
		if here != nil {
			here.Disabled = on
		}
	})
	d.Check = func() string {
		if strings.TrimSpace(path.Text()) == "" {
			return "Enter a file"
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		return k.send(u, func(seq uint64) gunim.Intent {
			return app.AddSSHKey{Path: path.Text(), Passphrase: pass.Text(), Here: here != nil && here.Checked(), Seq: seq}
		})
	}
	w.openKeyForm(k, u)
}

// sshKeyForm changes an SSH key: its name, and its passphrase, which locks
// the key anew. The passphrase isn't shown: Show and Copy do that.
func (w *Window) sshKeyForm(it app.SecretItem, u *gunim.UI) {
	name, pass, again := widget.NewTextField(), widget.NewTextField(), widget.NewTextField()
	name.SetText(it.Name, nil)
	pass.Secret, again.Secret = true, true
	pass.Placeholder = "Optional"
	none := widget.NewCheckbox("No passphrase")
	// What no passphrase means, said while it is ticked.
	open := faintLabel("Without one, a file saved with Save as File is a key anybody who gets it can use.")
	open.Size = widget.CaptionSize
	openAt := widget.NewFold(open, false)
	// Ticked, the passphrase fields take nothing.
	none.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
		if on {
			pass.SetText("", nil)
			again.SetText("", nil)
		}
		pass.Disabled, again.Disabled = on, on
		openAt.SetOpen(on, u)
		u.Invalidate()
		return nil
	}
	print := faintLabel(strings.TrimSpace(it.KeyType + " " + it.Fingerprint))
	form := widget.NewForm()
	if it.Trouble != "" {
		// Not in red: Edit doesn't put it right, and the words say what does.
		why := faintLabel(it.Trouble)
		form.Add("", why)
	}
	form.Add("Name", name).Add("Key", print).Add("New passphrase", pass).Add("Confirm", again).Add("", none).Add("", openAt)
	elsewhere := faintLabel("A copy of the file elsewhere, as in ~/.ssh, keeps its old passphrase.")
	elsewhere.Size = widget.CaptionSize
	form.Add("", elsewhere)
	d := widget.NewDialog("Edit " + it.Name)
	d.SetButtons("Save", "Cancel")
	working := "Saving…"
	k := newKeyForm("Couldn't change the SSH key", d, form, working, func(on bool) {
		name.Disabled, none.Disabled = on, on
		pass.Disabled, again.Disabled = on || none.Checked(), on || none.Checked()
	})
	d.Check = func() string {
		switch {
		case strings.TrimSpace(name.Text()) == "":
			return "Enter a name"
		case pass.Text() != again.Text():
			return "Passphrases don't match"
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		return k.send(u, func(seq uint64) gunim.Intent {
			return app.ChangeSSHKey{ID: it.ID, Name: strings.TrimSpace(name.Text()), Was: it.Sum, NewPassphrase: pass.Text(),
				NoPassphrase: none.Checked(), Seq: seq}
		})
	}
	w.openKeyForm(k, u)
}

// saveSSHKeyDialog asks where to write an SSH key's file, still locked with
// its passphrase: never over a file that is there.
func (w *Window) saveSSHKeyDialog(it app.SecretItem, u *gunim.UI) {
	path := widget.NewTextField()
	path.Placeholder = "~/.ssh/id_" + strings.ToLower(strings.ReplaceAll(it.KeyType, "-", ""))
	completesPaths(path)
	form := widget.NewForm().
		Add("", widget.NewLabel("The key file is written locked with its passphrase, for this user alone to read. A file that is there isn't written over.")).
		Add("File", path)
	d := widget.NewDialog("Save " + it.Name + " as File")
	d.SetButtons("Save", "Cancel")
	k := newKeyForm("Couldn't save the key file", d, form, "Saving…", func(on bool) { path.Disabled = on })
	d.Check = func() string {
		if strings.TrimSpace(path.Text()) == "" {
			return "Enter a file"
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		return k.send(u, func(seq uint64) gunim.Intent { return app.SaveSSHKeyAs{ID: it.ID, Path: path.Text(), Seq: seq} })
	}
	w.openKeyForm(k, u)
}

// isSSHKey says whether it is an SSH key of the secrets.
func isSSHKey(it app.SecretItem) bool { return it.Kind == secrets.SSHKey }
