package view

import (
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
)

// Phones in Settings › Network: the phones on the network, under Your
// kakels, and Add a phone, a page of its own that slides in from the
// right and back out. The page walks through its steps under an
// indicator whose fill glides along: the name and the tests of each
// relay, one code for each relay, each ticked as the phone reaches it,
// and the start page.

// ntPhone is Add a phone.
const ntPhone = "phone"

// phoneQRSize is the side of a phone's QR code. A config is about 280
// characters: a code of up to 69 modules, 77 with its quiet zone, and
// this gives each 4 pixels, for a camera held in the hand.
var phoneQRSize = theme.Length("kakel.network.phone.qr", 308)

// phoneWordsRoom is the least room the words need beside a code; with
// less they stand under it.
var phoneWordsRoom = theme.Length("kakel.network.phone.words", 220)

// phoneRelayUnder is the room under each relay in the first step.
var phoneRelayUnder = theme.Insets("kakel.network.phone.relay", geom.Insets{Bottom: 14})

const (
	// phoneTickTime is how long the tick takes to draw itself on.
	phoneTickTime = 350 * time.Millisecond
	// phoneRowAfter is how long after Add a phone starts to slide out the
	// phone's row grows in, so it is seen growing.
	phoneRowAfter = 300 * time.Millisecond
)

// phoneList is the Phones section: the phones, each a row that grows in
// as it is added, and Add a phone….
type phoneList struct {
	node gunim.Node
	list *widget.List
	none *widget.Fold
	add  *widget.Button
	// adds folds the button away on a kakel that adds no phones.
	adds *widget.Fold
	who  *widget.Label
}

func newPhoneList() *phoneList {
	l := &phoneList{list: widget.NewList()}
	l.add = widget.NewButton("Add a phone…")
	l.add.Icon = icon.Smartphone
	l.add.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneAdd{} }
	l.adds = widget.NewFold(buttons(l.add), false)
	l.none = widget.NewFold(faintLabel("No phone is in your network yet."), false)
	l.who = faintLabel("")
	l.who.Fades = true
	l.node = section("Phones", "Phones reach chosen services on your kakels through the WireGuard app, with no kakel on the phone.",
		l.adds, l.list, l.none, l.who)
	return l
}

// show shows the phones in n. A kakel that can't sign the roster, as a
// server, only reads them.
func (l *phoneList) show(n app.NetworkState, u *gunim.UI) {
	l.adds.SetOpen(n.Admin, u)
	l.add.Disabled, l.add.Why = n.Busy != "", n.Busy
	l.none.SetOpen(len(n.Phones) == 0, u)
	l.who.Text = "A phone gets its own key and is a member like your kakels: it shows here, and you can remove it. " +
		"It reaches only the addresses you give it below, nothing else on your kakels."
	if !n.Admin {
		l.who.Text = "A laptop or desktop in the network adds phones. This kakel only lists them."
	}
	widget.Sync(l.list, u, n.Phones, func(p app.NetPhone) widget.Key { return widget.Key(p.ID) },
		func(p app.NetPhone) *phoneRow { r := newPhoneRow(); r.show(p); return r },
		func(r *phoneRow, p app.NetPhone, _ *gunim.UI) { r.show(p) })
}

// phoneRow is one phone: its icon, its name, and who keeps its key.
type phoneRow struct {
	held
	name, about *widget.Label
}

func newPhoneRow() *phoneRow {
	r := &phoneRow{name: widget.NewLabel(""), about: faintLabel("")}
	r.name.Fades, r.about.Fades = true, true
	r.about.Size = widget.CaptionSize
	text := widget.Column(r.name, r.about)
	text.Cross = widget.CrossStretch
	row := widget.Row(widget.NewIcon(icon.Smartphone, "phone"), text).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	r.node = row
	return r
}

func (r *phoneRow) show(p app.NetPhone) {
	r.name.Text = p.Name
	switch {
	case p.CutShort:
		r.about.Text = "Adding it was cut short. kakel takes it off again once every relay answers and your secrets are unlocked"
	case !p.Known:
		r.about.Text = "Its name hasn't reached this kakel yet"
	case p.Here:
		r.about.Text = "Its key is in this kakel's secrets"
	case p.KeptBy != "":
		r.about.Text = "Its key is in " + p.KeptBy + "'s secrets"
	default:
		r.about.Text = "The kakel that kept its key is gone"
	}
}

// phonePage is Add a phone, one step shown at a time.
func (t *networkTab) phonePage() gunim.Node {
	steps := widget.NewSteps()
	step := -1
	var page phoneStepPage
	var pages *widget.Pages
	t.sync = func(n app.NetworkState, u *gunim.UI) {
		add := n.PhoneAdd
		if add == nil {
			return
		}
		items := make([]widget.StepItem, len(add.Steps))
		for i, s := range add.Steps {
			items[i] = widget.StepItem{Label: s.Label, Done: s.Done}
		}
		steps.SetItems(items, u)
		steps.SetCurrent(add.Step, u)
		if add.Step == step {
			page.show(n, u)
			return
		}
		from := geom.Pt(1, 0)
		if add.Step < step {
			from = geom.Pt(-1, 0)
		}
		step = add.Step
		switch {
		case step == 0:
			page = t.phoneNamePage(n)
		case add.Code.Start:
			page = t.phoneStartPage()
		default:
			page = t.phoneCodePage(step)
		}
		page.show(n, nil)
		if pages == nil {
			return
		}
		pages.Show(page.node, from, u)
		if u != nil {
			u.FocusFirstLaidOut(page.first)
		}
	}
	t.sync(t.st, nil)
	pages = widget.NewPages(page.node)
	pages.InTurn, pages.GlideHeight = true, true
	return ntColumn(ntHead("Add a phone"), steps, pages)
}

// phoneStepPage is the page of one step: what it shows, how it takes the
// state, and what takes the keyboard as it comes in.
type phoneStepPage struct {
	node  gunim.Node
	show  func(n app.NetworkState, u *gunim.UI)
	first gunim.Node
}

// phoneNamePage is the first step: the phone's name, and how each
// relay's tunnel answers.
func (t *networkTab) phoneNamePage(n app.NetworkState) phoneStepPage {
	name := ntField("Name, as pixel")
	name.SetText("phone", nil)
	name.Select(0, len("phone"))
	list := widget.NewList()
	next := widget.NewButton("Show the code")
	next.Kind, next.Icon = widget.ButtonPrimary, icon.QrCode
	commit := func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneNext{Name: name.Text()} }
	next.OnClick = commit
	name.Keys = enterKeys(func(u *gunim.UI) {
		if !next.Disabled {
			u.Send(next, commit(u))
		}
	})
	again := widget.NewButton("Try again")
	again.Icon = icon.RefreshCw
	again.Tooltip = "Try every relay's tunnel again"
	again.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneTry{} }
	cancel := widget.NewButton("Cancel")
	cancel.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	note := newFormNote()
	label := widget.NewLabel("What do you call the phone?")
	label.Face = widget.BoldFont
	col := ntColumn(label, name,
		faintLabel("Meanwhile kakel tries each relay's tunnel, as the phone will use it."),
		list, note.fold, buttons(next, again, cancel))
	return phoneStepPage{node: col, first: name, show: func(n app.NetworkState, u *gunim.UI) {
		add := n.PhoneAdd
		widget.Sync(list, u, add.Relays, func(r app.NetPhoneRelay) widget.Key { return widget.Key(r.Address) },
			func(r app.NetPhoneRelay) *phoneRelayRow {
				row := newPhoneRelayRow(r)
				row.show(r, n.Busy, nil)
				return row
			},
			func(row *phoneRelayRow, r app.NetPhoneRelay, u *gunim.UI) { row.show(r, n.Busy, u) })
		next.Disabled, next.Why = add.Why != "" || n.Busy != "", add.Why
		again.Disabled, again.Why = !add.Again || n.Busy != "", "Every relay is fine, or still being tried"
		if n.Busy != "" {
			next.Why, again.Why = n.Busy, n.Busy
		}
		note.show(ntPhone, n, u)
		if u != nil {
			u.Invalidate()
		}
	}}
}

// phoneRelayRow is a relay in the first step: what it is called, and its
// lines, each fading from trying to its answer with its icon.
type phoneRelayRow struct {
	held
	name                *widget.Label
	says, outside, here *phoneLine
	// ask folds open where the relay's own address is private, or the
	// network holds a public name for it: now says which one phones use,
	// host is the field for another, and wrong what is wrong with it.
	ask   *widget.Fold
	now   *widget.Label
	nowIn *widget.Fold
	host  *widget.TextField
	use   *widget.Button
	wrong *formNote
	gave  string
	addr  string
}

func newPhoneRelayRow(rl app.NetPhoneRelay) *phoneRelayRow {
	r := &phoneRelayRow{name: widget.NewLabel(rl.Name), says: newPhoneLine(), outside: newPhoneLine(), here: newPhoneLine(),
		host: ntField("Public name or address, as home.example.net"), use: widget.NewButton("Use it"), wrong: newFormNote(), addr: rl.Address}
	r.name.Face, r.name.Fades = widget.BoldFont, true
	commit := func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneHost{Relay: r.addr, Host: r.host.Text()} }
	r.use.OnClick = commit
	r.host.Keys = enterKeys(func(u *gunim.UI) {
		if !r.use.Disabled {
			u.Send(r.use, commit(u))
		}
	})
	line := widget.Row(r.host, r.use).Grow(r.host, 1)
	line.Cross, line.Gap = widget.CrossCenter, settingsButtons
	r.now = widget.NewLabel("")
	r.now.Fades = true
	r.nowIn = widget.NewFold(r.now, false)
	ask := widget.Column(r.nowIn, line, r.wrong.fold)
	ask.Cross, ask.Gap = widget.CrossStretch, settingsDetail
	r.ask = widget.NewFold(ask, false)
	col := widget.Column(r.name, r.says.fold, r.ask, r.outside.fold, r.here.fold)
	col.Cross, col.Gap = widget.CrossStretch, settingsDetail
	r.node = under(col, phoneRelayUnder)
	return r
}

func (r *phoneRelayRow) show(rl app.NetPhoneRelay, busy string, u *gunim.UI) {
	r.name.Text = rl.Name
	r.says.show(rl.Says, u)
	r.outside.show(rl.Outside, u)
	r.here.show(rl.Here, u)
	if rl.Host != r.gave {
		r.gave = rl.Host
		if r.host.Text() == "" {
			r.host.SetText(rl.Host, u)
		}
	}
	if rl.HostSays != "" {
		r.now.Text = rl.HostSays
	}
	r.nowIn.SetOpen(rl.HostSays != "", u)
	why := busy
	if why == "" {
		why = rl.HostWaits
	}
	r.use.Disabled, r.use.Why = why != "", why
	r.wrong.show("host", app.NetworkState{Problem: rl.HostProblem, Form: "host", Problems: rl.HostProblems}, u)
	r.ask.SetOpen(rl.AskHost, u)
}

// phoneLine is one line of a relay's: an icon for its tone, which draws
// itself on as the tone comes, and its words, which fade.
type phoneLine struct {
	fold *widget.Fold
	// marks has one icon for each tone, and shows one at a time.
	marks *widget.Pages
	says  *widget.Label
	tone  string
}

func newPhoneLine() *phoneLine {
	l := &phoneLine{says: widget.NewLabel(""), marks: widget.NewPages(phoneMark(""))}
	l.says.Fades = true
	row := widget.Row(l.marks, l.says).Grow(l.says, 1)
	row.Cross, row.Gap = widget.CrossStart, settingsButtons
	l.fold = widget.NewFold(row, false)
	return l
}

// phoneMark is the icon of a line's tone.
func phoneMark(tone string) *widget.Icon {
	var ic *widget.Icon
	switch tone {
	case "good":
		ic = widget.NewIcon(icon.Check, "good")
		ic.Color = widget.ToastSuccessInk
	case "bad":
		ic = widget.NewIcon(icon.X, "problem")
		ic.Color = widget.FieldErrorInk
	case "unsure":
		ic = widget.NewIcon(icon.Info, "note")
		ic.Color = widget.ToastWarningInk
	default:
		ic = widget.NewIcon(icon.LoaderCircle, "")
		ic.Color, ic.Spin = look.Faint, true
	}
	return ic
}

func (l *phoneLine) show(s app.NetPhoneLine, u *gunim.UI) {
	if s.Text != "" {
		l.says.Text = s.Text
		l.says.Color = widget.Ink
		if s.Tone == "" {
			l.says.Color = look.Faint
		}
		if s.Tone != l.tone {
			l.tone = s.Tone
			mark := phoneMark(s.Tone)
			if u != nil && s.Tone != "" {
				mark.DrawOn(phoneTickTime)
			}
			l.marks.Show(mark, geom.Point{}, u)
		}
	}
	l.fold.SetOpen(s.Text != "", u)
	if u != nil {
		u.Invalidate()
	}
}

// numbered is what to do on the phone, a numbered line each, the words
// of all of them starting at one x.
func numbered(does ...*widget.RichText) gunim.Node {
	var cells []gunim.Node
	for i, d := range does {
		cells = append(cells, faintLabel(strconv.Itoa(i+1)+"."), d)
	}
	g := widget.NewGrid([]widget.Track{widget.Auto(), widget.Fr(1)}, cells...)
	g.ColumnGap, g.RowGap = settingsButtons, settingsDetail
	return g
}

// rich is words, with every other part, from the second, in bold.
func rich(parts ...string) *widget.RichText {
	var spans []widget.RichSpan
	for i, p := range parts {
		s := widget.RichSpan{Text: p}
		if i%2 == 1 {
			s.Face = widget.BoldFont
		}
		spans = append(spans, s)
	}
	return widget.NewRichText(spans...)
}

// qrBeside puts a code beside what to do with it, or above it in a pane
// too narrow for both.
func qrBeside(code *widget.QRCode, words ...gunim.Node) gunim.Node {
	l := widget.NewLabelled(widget.Row(code), ntColumn(words...))
	l.LeadWidth, l.BodyRoom = phoneQRSize, phoneWordsRoom
	l.Gap, l.Under = settingsRows, settingsRows
	return l
}

// setPhoneCode has code hold text. A text it can't hold is logged by its
// length, never by what it says: it holds the phone's key.
func setPhoneCode(code *widget.QRCode, text string) {
	if code.Text == text {
		return
	}
	code.Text = text
	if code.Err() != nil {
		log.Printf("network: the phone's config, %d bytes, is too long for a QR code", len(text))
	}
}

// phoneCodePage is the step of one relay's code: the code, what to do
// with it, a line that ticks as the phone gets in, and who can read
// what.
func (t *networkTab) phoneCodePage(step int) phoneStepPage {
	add := t.st.PhoneAdd
	c, name := add.Code, add.Name
	code := widget.NewQRCode("")
	code.Label = "The code for " + c.Relay + "'s tunnel"
	code.Size = phoneQRSize
	wait := newPhoneLine()
	first := rich("On the phone, install ", "WireGuard", " from the Play Store or App Store.")
	if step > 1 {
		first = rich("Open ", "WireGuard", " on the phone again.")
	}
	does := numbered(first,
		rich("Tap ", "+", ", then ", "Scan from QR code", ", and scan this."),
		rich("Name the tunnel ", c.Tunnel, ", and turn it on."))
	next := widget.NewButton("Next")
	next.Kind, next.Icon = widget.ButtonPrimary, icon.ArrowRight
	next.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneNext{Step: step} }
	stop := widget.NewButton("Close")
	stop.Tooltip = "The phone stays in the network"
	stop.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	keep := widget.NewLabel("")
	keep.Fades = true
	carries := widget.NewLabel("")
	carries.Fades = true
	warn := widget.NewFold(under(carries, linkUnder), false)
	keeps := widget.Column(keep, warn)
	keeps.Cross = widget.CrossStretch
	parts := []gunim.Node{
		qrBeside(code, does, wait.fold, faintLabel("Only your kakels' addresses, 10.98.99.0/24, go through the tunnel. The rest of the phone's traffic goes out as before.")),
		keeps,
	}
	if len(add.Steps) > 3 {
		parts = append(parts, faintLabel("Android runs one VPN at a time: turn one tunnel on, and the other goes off. Both tunnels give the phone the same addresses."))
	}
	parts = append(parts, buttons(next, stop))
	return phoneStepPage{node: ntColumn(parts...), first: next, show: func(n app.NetworkState, u *gunim.UI) {
		c := n.PhoneAdd.Code
		setPhoneCode(code, c.Text.Text())
		if c.Reached {
			wait.show(app.NetPhoneLine{Text: name + " reached " + c.Relay, Tone: "good"}, u)
		} else {
			wait.show(app.NetPhoneLine{Text: "Waiting for " + name + " to reach " + c.Relay + "…"}, u)
		}
		keep.Text = phoneKeepWords(name, c)
		if !c.First {
			carries.Text = phoneCarriesWords(name, c)
		}
		warn.SetOpen(!c.First, u)
		if u != nil {
			u.Invalidate()
		}
	}}
}

// phoneKeepWords says who must not see a code, and which relay reads
// what the phone sends.
func phoneKeepWords(name string, c app.NetPhoneCode) string {
	says := "This code is " + name + "'s key: show it to nobody else. The tunnel ends at the relay, which can read what the phone sends."
	if len(c.Others) == 0 {
		// The one relay may be anywhere.
		return says
	}
	first := c.Relay
	if !c.First {
		return says + " " + capitalWord(first) + " is a server you rent."
	}
	says += " " + capitalWord(first) + " is your own box."
	if len(c.Others) == 1 {
		return says + " " + capitalWord(c.Others[0]) + " is a server you rent."
	}
	return says + " " + capitalWord(wordList(c.Others)) + " are servers you rent."
}

// phoneCarriesWords is the warning under a rented relay's code: what
// someone with control of it could open, from the addresses it carries
// now.
func phoneCarriesWords(name string, c app.NetPhoneCode) string {
	says := "Someone with control of " + c.Relay + " could also open the addresses " + c.Relay + " carries as if they were " + name + ". Today " + c.Relay + " carries "
	if len(c.Carries) == 0 {
		return says + "nothing."
	}
	says = strings.TrimSuffix(says, " ") + ": " + wordList(c.Carries) + "."
	if c.SSH {
		says += " SSH stays safe: it signs in end to end."
	}
	return says
}

// wordList is ws in a sentence: "a", "a and b", "a, b and c".
func wordList(ws []string) string {
	if len(ws) < 2 {
		return strings.Join(ws, "")
	}
	return strings.Join(ws[:len(ws)-1], ", ") + " and " + ws[len(ws)-1]
}

// capitalWord is s with a capital first letter.
func capitalWord(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// phoneStartPage is the last step: the start page's link.
func (t *networkTab) phoneStartPage() phoneStepPage {
	code := widget.NewQRCode("")
	code.Label = "The start page's link, as a QR code"
	code.Size = phoneQRSize
	link := ntMono("")
	done := widget.NewButton("Done")
	done.Kind, done.Icon = widget.ButtonPrimary, icon.Check
	done.OnClick = func(u *gunim.UI) gunim.Intent { return app.NetworkPhoneDone{} }
	node := ntColumn(
		qrBeside(code,
			numbered(
				rich("Leave one tunnel turned ", "on", "."),
				rich("Scan this with the phone's ", "camera", ", and open the link."),
				rich("Add the page to the phone's ", "home screen", ", to find it again.")),
			link,
			faintLabel("The start page lists what the phone can open. Chrome says \"Not secure\" beside its address, as it is plain http: "+
				"the tunnel under it is encrypted as far as the relay.")),
		buttons(done))
	return phoneStepPage{node: node, first: done, show: func(n app.NetworkState, u *gunim.UI) {
		text := n.PhoneAdd.Code.Text.Text()
		link.Text = text
		setPhoneCode(code, text)
	}}
}
