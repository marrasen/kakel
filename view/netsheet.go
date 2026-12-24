package view

import (
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/network"
)

// The recovery sheet and the backup file, on Settings › Network
// (app/netsheet.go): the sheet to put on paper, in a panel of its own that any
// page can hold, and how the one on paper stands.

// sheetLabelWidth is how wide the sheet's labels stand before what they say.
var sheetLabelWidth = theme.Length("kakel.network.sheet.label", 130)

// sheetLine is one line of the sheet: what it is, and what it says.
type sheetLine struct {
	held
	says *widget.Label
}

func newSheetLine(l network.SheetLine) *sheetLine {
	r := &sheetLine{says: ntMono(l.Text)}
	r.says.Fades = true
	w := widget.NewLabelled(faintLabel(l.Label), r.says)
	w.LeadWidth, w.Gap = sheetLabelWidth, settingsButtons
	r.node = w
	return r
}

// sheetPanel is the recovery sheet to put on paper: its lines, what it is for,
// Copy, Save as a file…, Save a backup…, and the tick that says it is on paper,
// without which nobody goes on.
type sheetPanel struct {
	node  gunim.Node
	lines *widget.List
	opens *widget.Label
	paper *widget.Checkbox
}

// newSheetPanel is the panel in the window w. onPaper is told as its user says
// that they have it on paper, or that they don't after all.
func newSheetPanel(w *Window, onPaper func(on bool, u *gunim.UI)) *sheetPanel {
	p := &sheetPanel{lines: widget.NewList(), opens: widget.NewLabel(""), paper: widget.NewCheckbox("I have it on paper")}
	p.opens.Fades = true
	copyB := widget.NewButton("Copy")
	copyB.Icon = icon.Copy
	copyB.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkCopy{What: "sheet"} }
	save := widget.NewButton("Save as a file…")
	save.Icon = icon.Save
	save.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkSheetSave{Window: w.winID} }
	p.paper.OnChange = func(on bool, u *gunim.UI) gunim.Intent { onPaper(on, u); return nil }
	p.node = ntColumn(p.lines, buttons(copyB, save), p.opens,
		faintLabel("A backup file holds this computer's copy of the network. Only the recovery code opens it. Keep it away from your computers, as on a USB stick."),
		buttons(backupButton(w)), p.paper)
	return p
}

// backupButton saves a backup file.
func backupButton(w *Window) *widget.Button {
	b := widget.NewButton("Save a backup…")
	b.Icon = icon.Archive
	b.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkBackup{Window: w.winID} }
	return b
}

// show shows the sheet s.
func (p *sheetPanel) show(s *app.NetSheet, u *gunim.UI) {
	if s == nil {
		return
	}
	p.opens.Text = s.Opens
	widget.Sync(p.lines, u, s.Lines, func(l network.SheetLine) widget.Key { return widget.Key(l.Label) }, newSheetLine,
		func(r *sheetLine, l network.SheetLine, u *gunim.UI) {
			r.says.Text = l.Text
			if u != nil {
				u.Invalidate()
			}
		})
}

// sheetPage shows a recovery sheet to put on paper: a network's first, the new
// one after the old one was used up, or one with the same code after what it
// says got old.
func (t *networkTab) sheetPage() gunim.Node {
	s := t.st.Sheet
	if s == nil {
		s = &app.NetSheet{}
	}
	title, about := "Your new recovery sheet", "Print it or write it down, and keep it away from your computers. kakel shows it only this once. Destroy the old sheet: its code is used up."
	switch {
	case s.First:
		title, about = "Your recovery sheet", "This is your way back in. Print it or write it down, and keep it away from your computers. kakel shows it only this once."
	case s.Again:
		about = "The code is the same, and the rest is as your network is now. Print it or write it down, and destroy the old sheet."
	}
	next := widget.NewButton("Next")
	next.Kind = widget.ButtonPrimary
	next.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkCodeSaved{} }
	next.Disabled, next.Why = true, "Print it or write it down first, and say so."
	panel := newSheetPanel(t.w, func(on bool, u *gunim.UI) {
		next.Disabled = !on
		u.Invalidate()
	})
	parts := []gunim.Node{ntHead(title), widget.NewLabel(about), panel.node}
	if s.Elsewhere != "" {
		// The sheet says where the hub is found, and that is the old place.
		elsewhere := widget.NewLabel(s.Elsewhere)
		elsewhere.Color = widget.ToastWarningInk
		parts = append(parts, elsewhere)
	}
	if s.Phones != "" {
		parts = append(parts, widget.NewLabel("Your phones need new codes: "+s.Phones+". Choose Show the codes again… from each one's menu under Phones."))
	}
	// It shrinks out once the old one is removed.
	var removeAt *widget.Fold
	if s.OldDevice != "" {
		remove := widget.NewButton("Remove " + s.Old + " from the network…")
		remove.Kind, remove.Icon = widget.ButtonQuietDanger, icon.Trash2
		remove.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkRemove{Device: s.OldDevice} }
		removeAt = widget.NewFold(ntColumn(faintLabel("Was "+s.Old+" stolen, or is it gone for good? Remove it, and what it knows opens nothing. Later, do it from its card."),
			buttons(remove)), true)
		parts = append(parts, removeAt)
	}
	// What went wrong making the network, as when this computer couldn't keep
	// its copy: the sheet is how to get it back.
	note := newFormNote()
	go1 := []gunim.Node{next}
	if s.Again {
		later := widget.NewButton("Not now")
		later.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkSheetLater{} }
		go1 = append(go1, later)
	}
	panel.show(s, nil)
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		panel.show(n.Sheet, u)
		note.show("create", n, u)
		if removeAt != nil {
			removeAt.SetOpen(n.Sheet != nil && n.Sheet.OldDevice != "", u)
		}
	}
	return ntColumn(append(parts, note.fold, buttons(go1...))...)
}

// sheetSection is Recovery sheet on the page of a network: whether the one on
// paper is as the network is, a new one with the same code, and how old the
// last backup file is.
type sheetSection struct {
	fold   *widget.Fold
	says   *widget.Label
	again  *widget.Button
	form   *widget.Fold
	typed  *widget.TextArea
	make   *widget.Button
	note   *formNote
	backup *widget.Label
	save   *widget.Button
	st     app.NetworkState
}

func newSheetSection(w *Window) *sheetSection {
	s := &sheetSection{says: widget.NewLabel(""), backup: widget.NewLabel(""), note: newFormNote(), save: backupButton(w)}
	s.says.Fades, s.backup.Fades = true, true
	s.again = widget.NewButton("Make a new sheet…")
	s.again.Icon = icon.FileText
	s.typed = widget.NewTextArea()
	s.typed.Placeholder, s.typed.Rows, s.typed.MaxRows = "Your recovery sheet, or its code", 2, 7
	s.typed.OnChange = func(_ string, u *gunim.UI) gunim.Intent { s.ready(u); return nil }
	s.make = widget.NewButton("Show the new sheet")
	s.make.Kind = widget.ButtonPrimary
	s.make.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkSheetAgain{Sheet: s.typed.Text()} }
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(u *gunim.UI) gunim.Intent {
		s.form.SetOpen(false, u)
		s.typed.SetText("", u)
		return nil
	}
	s.again.OnClick = func(u *gunim.UI) gunim.Intent {
		s.form.SetOpen(true, u)
		u.Focus(s.typed)
		return nil
	}
	s.form = widget.NewFold(under(ntColumn(
		faintLabel("kakel doesn't keep the code: it is only on paper. Type it, and the new sheet has the same code."),
		s.typed, s.note.fold, buttons(s.make, cancel)), linkUnder), false)
	s.fold = widget.NewFold(section("Recovery sheet", "Your way back in, if every laptop and desktop is lost.",
		s.says, folded(buttons(s.again), s.form), s.backup, buttons(s.save)), false)
	return s
}

func (s *sheetSection) show(n app.NetworkState, u *gunim.UI) {
	s.st = n
	s.fold.SetOpen(n.Admin, u)
	s.says.Text, s.says.Color = n.SheetAge.Old, widget.ToastWarningInk
	if n.SheetAge.Old == "" {
		s.says.Text, s.says.Color = "kakel doesn't know yet whether your recovery sheet is right.", look.Faint
		if n.SheetAge.Right {
			s.says.Text = "What your recovery sheet says is as your network is now."
		}
	}
	s.backup.Text, s.backup.Color = n.SheetAge.Backup, look.Faint
	if n.SheetAge.BackupOld {
		s.backup.Color = widget.ToastWarningInk
	}
	s.save.Disabled, s.save.Why = n.Busy != "", n.Busy
	s.note.show("sheet", app.NetworkState{Form: n.Form, Problem: n.Problem, Problems: n.Problems}, u)
	s.ready(u)
}

// ready lets the new sheet be shown once there is something typed.
func (s *sheetSection) ready(u *gunim.UI) {
	s.make.Disabled, s.make.Why = strings.TrimSpace(s.typed.Text()) == "", "Paste or type your recovery sheet first."
	if u != nil {
		u.Invalidate()
	}
}
