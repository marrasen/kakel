package view

import (
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/network"
)

// Recover a network, on Settings › Network (app/netrecover.go): the form that
// takes the recovery sheet, or a backup file with its code, and the page that
// waits for the computers that are left.

// recoverPage takes the recovery sheet. What the sheet doesn't say folds in,
// and so does the relay of an older network.
func (t *networkTab) recoverPage() gunim.Node {
	sheet := widget.NewTextArea()
	sheet.Placeholder, sheet.Rows, sheet.MaxRows = "Your recovery sheet, or its code", 3, 9
	reads := faintLabel("")
	reads.Fades = true
	readsAt := widget.NewFold(under(reads, linkUnder), false)
	host := ntField("Hub address on the sheet, as home.example.net")
	port := ntField("UDP port on the sheet, as 24873")
	door := ntField("Door key on the sheet, 16 letters and digits")
	rest := widget.NewFold(under(ntColumn(host, port, door), linkUnder), false)

	openB := widget.NewButton("Open a file…")
	openB.Icon = icon.FolderOpen
	openB.Tooltip = "The recovery sheet saved as a file, or a backup file"
	openB.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkRecoverOpen{Window: t.w.winID} }
	file := widget.NewLabel("")
	file.Fades = true
	noFile := widget.NewButton("Don't use it")
	noFile.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkRecoverNoFile{} }
	fileAt := widget.NewFold(under(ntColumn(file, buttons(noFile)), linkUnder), false)
	path, pathAt := t.pathField()

	addr := ntField("Where the hub runs, as home.example.net:7443")
	print := ntField("Its fingerprint, SHA256:…")
	old := widget.NewFold(under(ntColumn(
		faintLabel("For a sheet from an older kakel, when the hub still runs. For a hub on UDP alone, give its UDP port here, and its door key above."),
		addr, print), linkUnder), false)
	relayB := widget.NewButton("My hub still runs…")
	relayB.Icon = icon.Server
	relayB.OnClick = func(u *gunim.UI) gunim.Intent {
		old.SetOpen(!old.Open(), u)
		rest.SetOpen(old.Open() || lacks(sheet.Text()), u)
		if old.Open() {
			u.Focus(addr)
		}
		return nil
	}

	// The passphrase of the secrets, where this computer has none: they keep
	// the network's new key. As on Create and Join.
	var ready func(u *gunim.UI)
	pass := newPassPart(&t.recoverPass, &t.recoverAgain, t.st.Recover.Locked, func(u *gunim.UI) { ready(u) })
	passIn := widget.NewFold(under(pass.node, stepOver), t.st.Recover.Pass)

	next := widget.NewButton("Next")
	next.Kind = widget.ButtonPrimary
	commit := func(u *gunim.UI) {
		in := app.NetworkRecover{Code: sheet.Text()}
		if passIn.Open() && !t.st.Recover.Locked {
			if t.recoverPass == "" || t.recoverPass != t.recoverAgain {
				// What is missing is said under Next.
				return
			}
			in.Passphrase = t.recoverPass
		}
		if rest.Open() {
			in.Host, in.Port, in.Door = host.Text(), port.Text(), door.Text()
		}
		if old.Open() {
			in.Relay, in.Fingerprint = addr.Text(), print.Text()
		}
		t.send(in, u)
	}
	next.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	for _, f := range []*widget.TextField{host, port, door, addr, print, pass.one, pass.two} {
		f.Keys = enterKeys(commit)
	}
	back := widget.NewButton("Back")
	back.Icon = icon.ArrowLeft
	back.OnClick = func(u *gunim.UI) gunim.Intent {
		t.recoverPass, t.recoverAgain = "", ""
		t.pick("", u)
		return app.NetworkRecoverStop{}
	}
	// While it looks for the network, Cancel ends that. It comes under what it
	// says it does.
	stop := widget.NewButton("Cancel")
	stop.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkRecoverStop{} }
	stopAt := widget.NewFold(under(buttons(stop), linkUnder), false)
	ready = func(u *gunim.UI) {
		says, part := app.SheetReads(sheet.Text())
		if says != "" {
			reads.Text = says
		}
		readsAt.SetOpen(says != "", u)
		rest.SetOpen(part && t.st.Recover.File == "" || old.Open(), u)
		for _, b := range []*widget.Button{next, openB, noFile, back} {
			b.Disabled, b.Why = t.st.Busy != "", t.st.Busy
		}
		passIn.SetOpen(t.st.Recover.Pass, u)
		why := pass.show(t.st.Recover.Locked, u)
		switch {
		case next.Disabled:
		case strings.TrimSpace(sheet.Text()) == "":
			next.Disabled, next.Why = true, "Paste or type your recovery sheet first. A backup file needs its code too."
		case passIn.Open() && why != "":
			next.Disabled, next.Why = true, why
		}
		if u != nil {
			u.Invalidate()
		}
	}
	sheet.OnChange = func(_ string, u *gunim.UI) gunim.Intent { ready(u); return nil }
	note := newFormNote()
	var fills uint64
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		if r := n.Recover; r.Fills != fills {
			fills = r.Fills
			sheet.SetText(r.Fill.Code, u)
			for f, text := range map[*widget.TextField]string{host: r.Fill.Host, port: r.Fill.Port, door: r.Fill.Door, addr: r.Fill.Relay, print: r.Fill.Fingerprint} {
				f.SetText(text, u)
			}
			old.SetOpen(r.Fill.Relay != "" || r.Fill.Fingerprint != "", u)
		}
		if n.Recover.File != "" {
			file.Text = "Backup file: " + n.Recover.File
		}
		fileAt.SetOpen(n.Recover.File != "", u)
		pathAt.SetOpen(n.Recover.NoDialog, u)
		path.Disabled = n.Busy != ""
		note.show(ntRecover, n, u)
		stopAt.SetOpen(n.Recover.Stops, u)
		stop.Disabled = !n.Recover.Stops
		ready(u)
	}
	return ntColumn(ntHead("Recover a network"),
		widget.NewLabel("For when every laptop and desktop is lost. You need your recovery sheet, and one of these: another computer of the network that still runs, as a server, or a backup file."),
		sheet, foldsAt(readsAt, rest, fileAt, pathAt), buttons(openB, relayB), old, passIn,
		foldsAt(note.fold, stopAt), formButtons(next, back))
}

// lacks reports whether the sheet typed has its code and not the rest.
func lacks(text string) bool {
	_, part := app.SheetReads(text)
	return part
}

// pathField is where the path of a file is typed, for a system with no dialog
// to choose one in, and the fold it comes in.
func (t *networkTab) pathField() (*widget.TextField, *widget.Fold) {
	path := ntField("Where the file is, as /home/robin/kakel backup Home.kakelbackup")
	open := func(*gunim.UI) gunim.Intent {
		if p := strings.TrimSpace(path.Text()); p != "" {
			return app.NetworkRecoverOpen{Path: p}
		}
		return nil
	}
	b := widget.NewButton("Open")
	b.OnClick = open
	path.Keys = enterKeys(func(u *gunim.UI) { u.Send(b, open(u)) })
	return path, widget.NewFold(under(ntColumn(faintLabel("This system has no dialog to choose a file in."), path, buttons(b)), linkUnder), false)
}

// recoverFrom is one line of what came: from whom.
type recoverFrom struct {
	held
	line *stateLine
}

func newRecoverFrom(f app.NetRecoverFrom) *recoverFrom {
	r := &recoverFrom{line: newStateLine()}
	r.show(f, nil)
	r.node = r.line.node
	return r
}

func (r *recoverFrom) show(f app.NetRecoverFrom, u *gunim.UI) {
	if f.Done {
		r.line.show(f.Says, widget.ToastSuccessInk, true)
	} else {
		r.line.show(f.Says, look.Guest, true)
	}
	if u != nil {
		u.Invalidate()
	}
}

// recoveringPage waits for the computers that are left: what came, what to do
// on the router and against the firewall, and what else may help.
func (t *networkTab) recoveringPage() gunim.Node {
	title := ntHead("Recover a network")
	title.Fades = true
	about := widget.NewLabel("")
	about.Fades = true
	wait := newStateLine()
	waitAt := widget.NewFold(wait.node, true)
	from := widget.NewList()
	hub := newStateLine()
	router := widget.NewLabel("")
	router.Fades = true
	problem := widget.NewLabel("")
	problem.Fades, problem.Color = true, widget.ToastWarningInk
	problemAt := widget.NewFold(problem, false)
	hubAt := widget.NewFold(folded(hub.node, router), false)
	warn := widget.NewLabel("")
	warn.Fades, warn.Color = true, widget.ToastWarningInk
	warnAt := widget.NewFold(warn, false)
	// What is typed wrong is why nobody comes, more often than that nobody is
	// left.
	checks := widget.NewList()
	checkAt := widget.NewFold(ntColumn(
		widget.NewLabel("Check these against your sheet first. With one wrong letter nobody finds this computer. To correct it, Cancel: what you typed is still there."),
		checks), false)
	alone := widget.NewFold(faintLabel("The network had only an older hub, with no UDP port, so the computers that are left don't come by themselves. Each has to leave the network afterwards, and be invited again."), false)
	nobody := widget.NewFold(ntColumn(
		faintLabel("Each computer that is left comes by itself, within a minute. It must be on, and have this version of kakel or a newer one: update it first if it doesn't come."),
		faintLabel("None is left? Open a backup file. With neither, nobody can recover the network, as the sheet holds only the key: Cancel, and create a new one.")), false)
	more := widget.NewFold(faintLabel("Are more of your computers left? Wait until they are here too: each may know something the others don't."), false)

	openB := widget.NewButton("Open a backup file…")
	openB.Icon = icon.FolderOpen
	openB.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkRecoverOpen{Window: t.w.winID} }
	path, pathAt := t.pathField()
	next := widget.NewButton("Next")
	next.Kind = widget.ButtonPrimary
	next.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkRecoverGo{} }
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(*gunim.UI) gunim.Intent { return app.NetworkRecoverStop{} }
	note := newFormNote()
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		r := n.Recover
		if !r.On {
			// Over: the page goes as it stands.
			return
		}
		title.Text = "Recover a network"
		if r.Name != "" {
			title.Text = "Recover " + r.Name
		}
		if r.Through != "" {
			about.Text = "Good news: " + r.Through + " still runs, and takes your recovery sheet. Nothing changes until you have seen who is in the network, and said who stays."
		} else {
			about.Text = "This computer takes the place of the hub that is lost, and the computers that are left come to it. Nothing changes until you have seen who is in the network, and said who stays."
		}
		wait.show("Nobody has come yet.", look.Faint, false)
		waitAt.SetOpen(len(r.From) == 0, u)
		widget.Sync(from, u, r.From, func(f app.NetRecoverFrom) widget.Key { return widget.Key(f.ID) }, newRecoverFrom,
			func(l *recoverFrom, f app.NetRecoverFrom, u *gunim.UI) { l.show(f, u) })
		hub.show("The hub here runs", widget.ToastSuccessInk, true)
		if r.Problem != "" {
			hub.show("The hub here doesn't run", widget.ToastWarningInk, false)
		}
		if r.Port != 0 {
			to := "this computer"
			if r.At != "" {
				to += ", " + r.At
			}
			router.Text = "On your router, forward UDP port " + strconv.Itoa(r.Port) + " to " + to + ". Computers at home come without it."
		}
		hubAt.SetOpen(r.Through == "", u)
		if words := strings.TrimSpace(r.Problem + " " + strings.Join(r.Firewall, " ")); words != "" {
			problem.Text = words
		}
		problemAt.SetOpen(r.Through == "" && (r.Problem != "" || len(r.Firewall) > 0), u)
		if r.Warn != "" {
			warn.Text = r.Warn
		}
		warnAt.SetOpen(r.Warn != "", u)
		if r.Through == "" && r.Kakels == 0 && r.Door != "" {
			widget.Sync(checks, u, []network.SheetLine{{Label: "UDP port", Text: strconv.Itoa(r.Port)}, {Label: "Door key", Text: r.Door}},
				func(l network.SheetLine) widget.Key { return widget.Key(l.Label) }, newSheetLine,
				func(x *sheetLine, l network.SheetLine, _ *gunim.UI) { x.says.Text = l.Text })
		}
		checkAt.SetOpen(r.Through == "" && r.Kakels == 0 && r.Door != "" && !r.Alone, u)
		alone.SetOpen(r.Alone, u)
		nobody.SetOpen(r.Through == "" && r.Kakels == 0 && !r.Alone, u)
		more.SetOpen(r.Kakels > 0 && !r.Alone, u)
		pathAt.SetOpen(n.Recover.NoDialog, u)
		path.Disabled = n.Busy != ""
		note.show(ntRecover, n, u)
		for _, b := range []*widget.Button{next, openB, cancel} {
			b.Disabled, b.Why = n.Busy != "", n.Busy
		}
		if r.Stops {
			cancel.Disabled, cancel.Why = false, ""
		}
		if !next.Disabled && !r.Ready {
			next.Disabled, next.Why = true, "Wait until one of your computers has come, or open a backup file."
		}
		if u != nil {
			u.Invalidate()
		}
	}
	return ntColumn(title, about, foldsAt(waitAt, from), foldsAt(warnAt, problemAt), hubAt,
		foldsAt(checkAt, nobody, more, alone), buttons(openB), pathAt, note.fold, formButtons(next, cancel))
}
