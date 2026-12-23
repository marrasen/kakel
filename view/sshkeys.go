package view

import (
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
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

// addSSHKeyDialog asks for a key file to keep in the secrets with its
// passphrase: one the secrets keep for that file already comes with it, so
// the field may stay empty.
func (w *Window) addSSHKeyDialog(st app.Secrets, u *gunim.UI) {
	path, pass := widget.NewTextField(), widget.NewTextField()
	path.Placeholder = "~/.ssh/id_ed25519"
	completesPaths(path)
	pass.Secret, pass.Placeholder = true, "Saved already, or none"
	about := "The key file and its passphrase are kept as one. The file stays where it is."
	if st.Sync.Syncs {
		about = "The key file and its passphrase are kept as one, and go to your other computers, which sign in with it. The file stays where it is."
	}
	form := widget.NewForm().Add("", widget.NewLabel(about)).Add("File", path).Add("Passphrase", pass)
	var here *widget.Checkbox
	if st.Sync.Syncs {
		here = widget.NewCheckbox("Keep on this computer only")
		form.Add("", here)
	}
	d := widget.NewDialog("Add SSH Key")
	d.Body = form
	d.SetButtons("Add", "Cancel")
	d.Check = func() string {
		if strings.TrimSpace(path.Text()) == "" {
			return "Enter a file"
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent {
		return app.AddSSHKey{Path: path.Text(), Passphrase: pass.Text(), Here: here != nil && here.Checked()}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// sshKeyForm changes an SSH key: its name, and its passphrase, which locks
// the key anew. The passphrase isn't shown: Show and Copy do that.
func (w *Window) sshKeyForm(it app.SecretItem, u *gunim.UI) {
	name, pass, again := widget.NewTextField(), widget.NewTextField(), widget.NewTextField()
	name.SetText(it.Name, nil)
	pass.Secret, again.Secret = true, true
	pass.Placeholder = "Unchanged"
	none := widget.NewCheckbox("No passphrase")
	// Ticked, the passphrase fields take nothing.
	none.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
		if on {
			pass.SetText("", nil)
			again.SetText("", nil)
		}
		pass.Disabled, again.Disabled = on, on
		u.Invalidate()
		return nil
	}
	print := widget.NewLabel(strings.TrimSpace(it.KeyType + " " + it.Fingerprint))
	print.Color = widget.Placeholder
	form := widget.NewForm()
	if it.Trouble != "" {
		why := widget.NewLabel(it.Trouble)
		why.Color = widget.FieldErrorInk
		form.Add("", why)
	}
	form.Add("Name", name).Add("Key", print).Add("New passphrase", pass).Add("Confirm", again).Add("", none)
	elsewhere := widget.NewLabel("A copy of the file elsewhere, as in ~/.ssh, keeps its old passphrase.")
	elsewhere.Color, elsewhere.Size = widget.Placeholder, widget.CaptionSize
	form.Add("", elsewhere)
	d := widget.NewDialog("Edit " + it.Name)
	d.Body = form
	d.SetButtons("Save", "Cancel")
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
		return app.ChangeSSHKey{ID: it.ID, Name: strings.TrimSpace(name.Text()), Was: it.Sum, NewPassphrase: pass.Text(), NoPassphrase: none.Checked()}
	}
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// saveSSHKeyDialog asks where to write an SSH key's file, still locked with
// its passphrase: never over a file that is there.
func (w *Window) saveSSHKeyDialog(it app.SecretItem, u *gunim.UI) {
	path := widget.NewTextField()
	path.Placeholder = "~/.ssh/id_" + strings.ToLower(strings.ReplaceAll(it.KeyType, "-", ""))
	completesPaths(path)
	d := widget.NewDialog("Save " + it.Name + " as File")
	d.Body = widget.NewForm().
		Add("", widget.NewLabel("The key file is written locked with its passphrase, for this user alone to read. A file that is there isn't written over.")).
		Add("File", path)
	d.SetButtons("Save", "Cancel")
	d.Check = func() string {
		if strings.TrimSpace(path.Text()) == "" {
			return "Enter a file"
		}
		return ""
	}
	d.OnAccept = func(u *gunim.UI) gunim.Intent { return app.SaveSSHKeyAs{ID: it.ID, Path: path.Text()} }
	d.OnDismiss = widget.Sends(app.DialogClosed{})
	w.openDialog(d, u)
}

// isSSHKey says whether it is an SSH key of the secrets.
func isSSHKey(it app.SecretItem) bool { return it.Kind == secrets.SSHKey }
