package view

import (
	"fmt"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/themes"
)

// Mockups of Secrets in the app (#474), for the owner to say yes or no to.
// Nothing here works: each picture is made of gunim's widgets in kakel's own
// Secrets pane or Settings › Network, from made-up state. Run, on a private
// Xvfb:
//
//	DISPLAY=:57 KAKEL_MOCKS=$PWD/mockups-474 go test ./view -run TestMockSecretsSync
//
// Each is written dark, light and in a narrow window. KAKEL_MOCKS_ONLY names
// the start of those to draw, as 07. Names, addresses and secrets are made up,
// and no password is shown.

const (
	smDesktop = "robin-desktop"
	smLaptop  = "robin-laptop"
	smHereToo = "this computer only"
	smSwitch  = "Keep passwords and notes the same on my laptops and desktops"
)

// smBarPad is the room in the bar over a page.
var smBarPad = theme.Insets("kakel.mock.secrets.bar", geom.Insets{Left: 4, Right: 12, Top: 4, Bottom: 4})

// smStripPad is the room round what stands over a list, in line with the bars.
var smStripPad = theme.Insets("kakel.mock.secrets.strip", geom.Insets{Left: 12, Right: 12, Top: 10, Bottom: 10})

// smNames are the made-up secrets on robin-desktop: a name, who it signs in
// as, and "note" for a note.
var smNames = [][3]string{
	{"Alarm system"}, {"Allotment", "robin"}, {"Bank", "robin"}, {"Bike insurance", "robin"}, {"Boat club", "robin"},
	{"build", "ci"}, {"cabin", "robin"}, {"Camera at the door", "admin"}, {"Choir", "robin"}, {"Cloud folder", "robin@example.com"},
	{"Company portal", "robin"}, {"Dentist", "robin"}, {"Electricity", "robin"}, {"Fishing licence", "", "note"}, {"Gas meter", "", "note"},
	{"GitHub", "robin"}, {"Gym", "robin"}, {"Holiday house", "", "note"}, {"House papers", "", "note"}, {"Internet provider", "robin"},
	{"Library card", "", "note"}, {"Mail", "robin@example.com"}, {"nas", "admin"}, {"Newspaper", "robin"}, {"Old router", "admin"},
	{"Online shop", "robin"}, {"Parents' Wi-Fi", "", "note"}, {"Parking", "robin"}, {"Pension", "robin"}, {"Phone company", "robin"},
	{"Printer", "admin"}, {"Recipes", "robin"}, {"Router at home", "admin"}, {"School", "robin"}, {"Serial numbers", "", "note"},
	{"Solar panels", "robin"}, {"Tax office", "robin"}, {"Train tickets", "robin"}, {"TV", "robin"}, {"Vet", "robin"},
	{"web", "deploy"}, {"Wi-Fi at home", "", "note"},
}

// smItems are the secrets on robin-desktop, or, with few, robin-laptop's own
// before it got the others.
func smItems(few bool, more ...app.SecretItem) []app.SecretItem {
	var out []app.SecretItem
	for i, n := range smNames {
		if few && i%4 != 3 && n[0] != "GitHub" && n[0] != "Router at home" {
			continue
		}
		it := app.SecretItem{ID: n[0], Name: n[0], User: n[1], Kind: secrets.Password}
		if few && n[0] == "Router at home" {
			it.User = "robin"
		}
		if n[2] != "" {
			it.Kind = secrets.Note
		}
		out = append(out, it)
	}
	out = append(out, more...)
	slices.SortStableFunc(out, func(a, b app.SecretItem) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

func smPassword(name, user string) app.SecretItem {
	return app.SecretItem{ID: name, Name: name, User: user, Kind: secrets.Password}
}

// smMerged are both computers' secrets once put together: 42 from the
// desktop, 3 only the laptop had, and 2 kept twice.
func smMerged() []app.SecretItem {
	return smItems(false, append(smLaptops(), smPassword("GitHub (robin-laptop)", "robin"), smPassword("Router at home (robin-laptop)", "robin"))...)
}

// smLaptops are the secrets only robin-laptop had, beside 9 the same as on
// the desktop and 2 that differ: 14 in all.
func smLaptops() []app.SecretItem {
	return []app.SecretItem{smPassword("Car rental", "robin"), smPassword("Office door", ""), smPassword("Travel card", "robin")}
}

// smTidy are those with the two kept twice tidied: 45.
func smTidy() []app.SecretItem {
	return slices.DeleteFunc(smMerged(), func(it app.SecretItem) bool { return strings.HasSuffix(it.Name, "(robin-laptop)") })
}

// smLine is a line of how things stand: a dot or a turning ring, and words.
func smLine(tone, text string) gunim.Node {
	if tone == "busy" {
		return mockSaid("", text)
	}
	s := newStateLine()
	ink, on := look.Faint, false
	switch tone {
	case "good":
		ink, on = widget.ToastSuccessInk, true
	case "unsure":
		ink = widget.ToastWarningInk
	}
	s.show(text, ink, on)
	r := widget.Row(s.dot, s.says).Grow(s.says, 1)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	return r
}

// mockSaid is a line with a mark for its tone, as Add a phone says one.
func mockSaid(tone, text string) gunim.Node {
	l := newPhoneLine()
	l.show(app.NetPhoneLine{Text: text, Tone: tone}, nil)
	return l.fold
}

// smRowSwitch is the switch, with lines under what it is called.
func smRowSwitch(on, off bool, lines ...gunim.Node) gunim.Node {
	sw := widget.NewSwitch("")
	sw.SetChecked(on, nil)
	sw.Disabled = off
	text := widget.Column(append([]gunim.Node{widget.NewLabel(smSwitch)}, lines...)...)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	// In a row even where it is narrow: the words wrap, and the switch stays
	// beside them.
	r := widget.Row(text, sw).Grow(text, 1)
	r.Cross, r.Gap = widget.CrossStart, settingsControl
	return r
}

// smNews is a line that asks for a look, with its button.
func smNews(text, button string) gunim.Node {
	b := widget.NewButton(button)
	b.Small = true
	ic := widget.NewIcon(icon.Info, "")
	ic.Color = widget.ToastWarningInk
	l := widget.NewLabel(text)
	r := widget.Row(ic, l, b).Grow(l, 1)
	r.Cross, r.Gap = widget.CrossCenter, settingsButtons
	return r
}

// smPage is the Secrets pane as it would be.
type smPage struct {
	items  []app.SecretItem
	locked bool
	// strip is the switch and how it stands, and news lines under it.
	strip []gunim.Node
	// here are the items on this computer only.
	here   []string
	cursor string
	find   string
	// only, where set, are the rows shown.
	only []string
	// count is said in the bar in place of how many there are.
	count string
	// more is the row's menu button, once built.
	more *widget.MenuButton
}

// smIcon is a bar's button: with its words, or its icon alone where narrow.
func smIcon(narrow bool, ic *icon.Icon, label string) *widget.Button {
	b := iconButton(ic, label)
	if narrow {
		b.Label, b.Tooltip = "", label
	}
	return b
}

func smBar(title string, big bool, bs ...*widget.Button) gunim.Node {
	b := newButtonBar()
	if big {
		b.label.Size, b.label.Color = widget.DialogTitleSize, widget.Ink
	}
	b.label.Text = title
	for _, x := range bs {
		b.shown = append(b.shown, x)
	}
	return b
}

// smPad is room round what stands over a list, and a rule under it.
func smPad(parts ...gunim.Node) gunim.Node {
	col := widget.Column(parts...)
	col.Cross, col.Gap = widget.CrossStretch, widget.DialogGap
	b := widget.NewBox(col)
	b.Padding, b.Edge, b.Sides = smStripPad, widget.DividerInk, widget.EdgeBottom
	return b
}

func (p *smPage) node(narrow bool) gunim.Node {
	byID := map[widget.Key]app.SecretItem{}
	var keys []widget.Key
	for _, it := range p.items {
		byID[widget.Key(it.ID)] = it
		if p.only == nil || slices.Contains(p.only, it.ID) {
			keys = append(keys, widget.Key(it.ID))
		}
	}
	cols := []widget.TableColumn{{Title: "Name"}, {Title: "User or key", Width: 180}, {Title: "Kind", Width: 100}}
	if narrow {
		cols = []widget.TableColumn{{Title: "Name"}, {Title: "User or key", Width: 150}}
	}
	// Where it is kept has a column once one is on this computer only, and
	// takes the user's place in a narrow window.
	if len(p.here) > 0 && narrow {
		cols[1] = widget.TableColumn{Title: "Kept on", Width: 150}
	} else if len(p.here) > 0 {
		cols = append(cols, widget.TableColumn{Title: "Kept on", Width: 150})
	}
	t := widget.NewTable(cols...)
	t.Row = func(k widget.Key) widget.TableRow {
		it := byID[k]
		where := ""
		if slices.Contains(p.here, it.ID) {
			where = smHereToo
		}
		cells := []string{it.Name, secretFor(it), string(it.Kind), where}
		if narrow && len(p.here) > 0 {
			cells = []string{it.Name, where}
		}
		return widget.TableRow{Cells: cells[:len(cols)]}
	}
	if !p.locked {
		t.SetKeys(keys, nil)
		if p.cursor != "" {
			t.SetCursor(widget.Key(p.cursor), nil)
		}
	}
	find := widget.NewTextField()
	find.Placeholder, find.Icon, find.Clearable = "Search", icon.Search, true
	find.SetText(p.find, nil)
	var head, act gunim.Node
	lock := "Auto-lock: 15 minutes"
	if p.locked {
		head, act = smBar("Secrets", true, iconButton(icon.LockOpen, "Unlock")), smBar("Locked", false)
	} else {
		head = smBar("Secrets", true, smIcon(narrow, icon.Plus, "Add Secret"), smIcon(narrow, icon.StickyNote, "Add Note"),
			smIcon(narrow, icon.History, "Recently deleted"), smIcon(narrow, icon.Lock, "Lock"), smIcon(true, icon.Timer, lock))
		p.more = widget.NewMenuButton("", smMenu)
		p.more.Chevron, p.more.Icon, p.more.Tooltip = false, icon.Ellipsis, "More"
		b := newButtonBar()
		b.label.Text = p.count
		if p.count == "" {
			b.label.Text = fmt.Sprintf("%d secrets", len(p.items))
		}
		typ := iconButton(icon.Keyboard, "Type")
		typ.Disabled = true
		b.shown = []gunim.Node{typ, iconButton(icon.Copy, "Copy")}
		if !narrow {
			b.shown = append(b.shown, iconButton(icon.Eye, "Show"), iconButton(icon.Pencil, "Edit"), iconButton(icon.Trash2, "Remove"))
		}
		b.shown = append(b.shown, p.more)
		act = b
	}
	parts := []gunim.Node{head, smPad(p.strip...), find, t, act}
	if !p.locked {
		// What opens them, as it is today.
		parts = append(parts, smBar("What opens them", false, smIcon(narrow, icon.KeyRound, "Add Key"),
			smIcon(narrow, icon.RectangleEllipsis, "Add Passphrase"), smIcon(narrow, icon.Trash2, "Remove")), smKeys(narrow))
	}
	col := widget.Column(parts...).Grow(t, 1)
	col.Cross, col.Gap = widget.CrossStretch, noGap
	return col
}

// smKeys are the keys that open the secrets.
func smKeys(narrow bool) gunim.Node {
	cols := []widget.TableColumn{{Title: "Key"}, {Title: "", Width: 150}, {Title: "Fingerprint", Width: 470}}
	if narrow {
		cols = cols[:2]
	}
	t := widget.NewTable(cols...)
	t.Row = func(widget.Key) widget.TableRow {
		return widget.TableRow{Cells: []string{"~/.ssh/id_ed25519", "on this computer", "SHA256:Qm4vT8sYw1LkP0xZrB7nHc3JdE6uGa9FfXo2iKtVyMs"}[:len(cols)]}
	}
	t.SetKeys([]widget.Key{"k"}, nil)
	return widget.NewSized(t, 0, 66)
}

// smMenu is a row's menu.
var smMenu = []widget.MenuItem{
	{Label: "Type", Icon: icon.Keyboard, Disabled: true},
	{Label: "Copy", Icon: icon.Copy},
	{Label: "Show", Icon: icon.Eye},
	{Label: "Edit…", Icon: icon.Pencil},
	{Label: "Keep on this computer only…", Icon: icon.Monitor, Break: true},
	{Label: "Remove…", Icon: icon.Trash2, Danger: true, Break: true},
}

// smSub is a page over the list, with Back: it slides in from the right.
func smSub(title string, narrow bool, parts ...gunim.Node) gunim.Node {
	back := widget.NewButton("Secrets")
	back.Icon, back.Ghost = icon.ArrowLeft, true
	if narrow {
		back.Label, back.Tooltip = "", "Back to Secrets"
	}
	name := widget.NewLabel(title)
	name.Size, name.MaxLines = widget.DialogTitleSize, 1
	row := widget.Row(back, name).Grow(name, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	bar := widget.NewBox(row)
	bar.Fill, bar.Padding, bar.Edge, bar.Sides = widget.MenuFill, smBarPad, widget.MenuBorder, widget.EdgeBottom
	last := parts[len(parts)-1]
	col := widget.Column(append([]gunim.Node{bar}, parts...)...)
	for _, p := range parts {
		if _, ok := p.(*widget.Scroll); ok {
			last = p
		}
		if _, ok := p.(*widget.Table); ok {
			last = p
		}
	}
	col.Grow(last, 1)
	col.Cross, col.Gap = widget.CrossStretch, noGap
	return col
}

// smCopy is one of two kept copies, with a tick that keeps it.
func smCopy(name, about string) *widget.Checkbox {
	c := widget.NewCheckbox(name)
	c.SetChecked(true, nil)
	c.Detail = about
	show := widget.NewButton("Show")
	show.Small, show.Icon = true, icon.Eye
	c.End = show
	return c
}

// smTwin is a pair on a card.
func smTwin(differs string, a, b *widget.Checkbox) gunim.Node {
	d := widget.NewLabel(differs)
	d.Face = widget.BoldFont
	col := widget.Column(d, a, b)
	col.Cross, col.Gap = widget.CrossStretch, widget.DialogGap
	card := widget.NewCard(col)
	card.Padding = settingsTablePad
	return card
}

func smTwice(narrow bool, cards ...gunim.Node) gunim.Node {
	done := widget.NewButton("Done")
	done.Kind = widget.ButtonPrimary
	parts := []gunim.Node{
		widget.NewLabel("Your computers had two different ones under one name. Ticked stays, and the rest is removed. Not sure which is right? Leave both ticked."),
	}
	parts = append(append(parts, cards...), buttons(done))
	return smSub("Kept twice", narrow, settingsPage(ntColumn(parts...)))
}

// smDeleted are those under Recently deleted.
func smDeleted(narrow, back bool) gunim.Node {
	rows := [][3]string{{"Old router", "on robin-laptop, 17 December", "in 27 days"}, {"Old phone", "here, 12 December", "in 22 days"},
		{"GitHub (robin-laptop)", "here, 11 December", "in 21 days"}, {"Router at home (robin-laptop)", "here, 11 December", "in 21 days"}}
	if back {
		rows = rows[1:]
	}
	cols := []widget.TableColumn{{Title: "Name"}, {Title: "Deleted", Width: 260}, {Title: "Removed for good", Width: 170}}
	if narrow {
		cols = []widget.TableColumn{{Title: "Name"}, {Title: "Removed for good", Width: 140}}
	}
	t := widget.NewTable(cols...)
	var keys []widget.Key
	for _, r := range rows {
		keys = append(keys, widget.Key(r[0]))
	}
	t.Row = func(k widget.Key) widget.TableRow {
		i := slices.IndexFunc(rows, func(r [3]string) bool { return r[0] == string(k) })
		if i < 0 {
			return widget.TableRow{}
		}
		if narrow {
			return widget.TableRow{Cells: []string{rows[i][0], rows[i][2]}}
		}
		return widget.TableRow{Cells: rows[i][:]}
	}
	t.SetKeys(keys, nil)
	t.SetCursor(keys[0], nil)
	count := fmt.Sprintf("%d deleted", len(rows))
	return smSub("Recently deleted", narrow,
		smPad(faintLabel("They stay 30 days, on all your laptops and desktops.")), t,
		smBar(count, false, iconButton(icon.Undo2, "Put Back"), iconButton(icon.Trash2, "Remove…")))
}

// smChange is the list after a computer is removed.
func smChange(narrow bool) gunim.Node {
	row := func(name, about string, done bool) gunim.Node {
		c := widget.NewCheckbox(name)
		c.Detail = about
		c.SetChecked(done, nil)
		if !done {
			b := widget.NewButton("Edit…")
			b.Small, b.Icon = true, icon.Pencil
			c.End = b
		}
		return c
	}
	group := func(title string, rows ...gunim.Node) gunim.Node {
		col := widget.Column(rows...)
		col.Cross, col.Gap = widget.CrossStretch, widget.DialogGap
		card := widget.NewCard(col)
		card.Padding = settingsTablePad
		return headed(title, card)
	}
	all := widget.NewButton("Tick all")
	all.Ghost, all.Small = true, true
	said := faintLabel("3 of 45 ticked off")
	count := widget.Row(said, all).Grow(said, 1)
	count.Cross = widget.CrossCenter
	bar := widget.NewProgressBar()
	bar.SetValue(3.0/45, nil)
	return smSub("robin-laptop could read these", narrow, settingsPage(ntColumn(
		widget.NewLabel("Change the important ones: first where you use them, as on the website, then here with Edit. That ticks them off. Tick one yourself if it doesn't matter."),
		bar, count,
		group("They sign in to your servers",
			row("build", "ci on build.example.com", false),
			row("cabin", "robin on cabin · changed today at 15:12", true),
			row("nas", "admin on 10.0.0.30", false),
			row("web", "deploy on web.example.com · changed today at 15:20", true)),
		group("Other passwords",
			row("Allotment", "robin · ticked by you", true),
			row("Bank", "robin", false),
			row("Bike insurance", "robin", false),
			row("Boat club", "robin", false),
			row("Cloud folder", "robin@example.com", false)))))
}

// smKakel is a computer in the list under Passwords and notes.
func smKakel(ic *icon.Icon, name, says, tone string) gunim.Node {
	about := faintLabel(says)
	about.Size = widget.CaptionSize
	dot := widget.NewStatusDot(look.Faint)
	switch tone {
	case "good":
		dot.Ink, dot.Halo = widget.ToastSuccessInk, true
	case "unsure":
		dot.Ink, about.Color = widget.ToastWarningInk, widget.ToastWarningInk
	}
	text := widget.Column(widget.NewLabel(name), about)
	text.Cross = widget.CrossStretch
	row := widget.Row(widget.NewIcon(ic, ""), text, dot).Grow(text, 1)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	return row
}

// smNetwork is Settings › Network, with the section Passwords and notes.
func smNetwork(laptop, office bool, body ...gunim.Node) gunim.Node {
	line := newStateLine()
	line.show("Reached from outside: robin-laptop, today at 13:20", widget.ToastSuccessInk, true)
	add := widget.NewButton("Add a computer…")
	add.Kind, add.Icon = widget.ButtonPrimary, icon.UserPlus
	list := []gunim.Node{buttons(add)}
	devices := []app.NetDevice{
		{Name: smDesktop, Role: "admin", Fingerprint: "SHA256:8dKq1m…", This: true, Online: true}}
	if laptop {
		devices = append(devices, app.NetDevice{Name: smLaptop, Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", Online: !office})
	}
	if office {
		devices = append(devices, app.NetDevice{Name: "robin-office", Role: "admin", Fingerprint: "SHA256:Zt4nB9…", Online: true})
	}
	devices = append(devices, app.NetDevice{Name: "cabin", Role: "server", Fingerprint: "SHA256:c2Vw7k…", Online: true})
	for _, d := range devices {
		r := newKakelRow()
		r.show(d, nil)
		list = append(list, r)
	}
	phone := widget.NewButton("Add a phone…")
	phone.Icon = icon.Smartphone
	return settingsPage(ntColumn(ntHead("Home"), line.node,
		section("Your kakels", "Each kakel in the network, by the name it gave.", list...),
		section("Passwords and notes", "Those in Secrets. Keys, and the passphrases that open them, stay on each computer.", body...),
		section("Phones", "Phones reach chosen services on your kakels through the WireGuard app.", buttons(phone))))
}

func smAsk(q app.Ask) func(*Window, *gunim.UI) {
	return func(w *Window, u *gunim.UI) { w.openDialog(askDialog(q, w), u) }
}

// smPic is one picture.
type smPic struct {
	name string
	// at is where it is: the page in the Secrets pane, or, with net, in
	// Settings › Network.
	at  func(narrow bool) gunim.Node
	net bool
	// high is the narrow window's height, where it is taller.
	high float32
	// over opens a question or a notice over it.
	over func(*Window, *gunim.UI)
	// menu opens the row's menu of page.
	menu *smPage
}

// smToast is a notice in the window's corner.
func smToast(kind widget.ToastKind, title, body string) func(*Window, *gunim.UI) {
	return func(w *Window, u *gunim.UI) { w.toast(widget.Toast{Kind: kind, Title: title, Body: body}, u) }
}

func smPics() []smPic {
	page := func(p smPage) func(bool) gunim.Node { return p.node }
	const off = "A change on one comes to the others. Servers can't read them."
	desktop := func(strip ...gunim.Node) func(bool) gunim.Node {
		return page(smPage{items: smItems(false), strip: strip, cursor: "Alarm system"})
	}
	laptop := func(strip ...gunim.Node) func(bool) gunim.Node {
		return page(smPage{items: smItems(true, smLaptops()...), strip: strip, cursor: "Bike insurance"})
	}
	const inStep = "The same on robin-laptop. Checked today at 14:02."
	good := func() gunim.Node { return smRowSwitch(true, false, smLine("good", inStep)) }
	here := []string{"Company portal", "Office door"}
	on := func(p smPage) func(bool) gunim.Node {
		return func(narrow bool) gunim.Node {
			p.items, p.here = smTidy(), here
			p.strip = append([]gunim.Node{good()}, p.strip...)
			if p.cursor == "" {
				p.cursor = "Alarm system"
			}
			return p.node(narrow)
		}
	}
	words := ntMono("anchor lemon quiet stone")
	words.Size = widget.HeadingSize
	menu := &smPage{items: smTidy(), here: here, cursor: "GitHub"}
	merged := smRowSwitch(true, false, smLine("good", "The same as on robin-desktop. Checked today at 14:02."))
	give := "Give robin-laptop your secrets?"
	return []smPic{
		{name: "01-secrets-off", at: desktop(smRowSwitch(false, false, faintLabel(off)))},
		{name: "02-network-off", net: true, at: func(bool) gunim.Node { return smNetwork(true, false, smRowSwitch(false, false, faintLabel(off))) }},
		{name: "03-turn-on-question", at: desktop(smRowSwitch(false, false, faintLabel(off))), over: smAsk(app.Ask{
			Title: "Keep passwords and notes the same?", Yes: "Turn On", Wide: true,
			Text: "What you save, change or remove on one then comes to the others.",
			Facts: []app.AskFact{{Label: "Gets them", Name: smLaptop, Note: "Turn this on there too, then say yes here."},
				{Label: "Can't read them", Name: "cabin", Note: "It is a server."},
				{Label: "Opens them too", Name: "Your recovery sheet", Note: "Keep the paper where only you find it."}}})},
		{name: "04-on-nobody-else-yet", at: desktop(smRowSwitch(true, false, smLine("", "Only this computer has them so far. Turn this on in Secrets on robin-laptop too.")))},
		{name: "05-laptop-before", at: laptop(smRowSwitch(false, false, faintLabel("robin-desktop has this on. Turn it on here to have the same ones on both.")))},
		{name: "06-laptop-waits", at: laptop(smRowSwitch(true, false, smLine("busy", "Waiting for your yes on robin-desktop. Its secrets must be unlocked.")))},
		{name: "07-give-question", at: desktop(smRowSwitch(true, false, smLine("", "Only this computer has them so far. Turn this on in Secrets on robin-laptop too."))), over: smAsk(app.Ask{
			Title: give, Yes: "Allow", No: "Refuse", Careful: true, Wide: true,
			Text: "It gets your 42 passwords and notes, and this computer gets those saved there.\n\nIf you didn't just do this on robin-laptop, choose Refuse, and remove it from your network."})},
		{name: "08-laptop-after-a-no", at: laptop(smRowSwitch(false, false, smLine("unsure", "robin-desktop refused. Turn this on to ask again.")))},
		{name: "09-older-computer-shows-words", at: laptop(smRowSwitch(true, false, smLine("busy", "Waiting for your yes on robin-desktop. Pick these words there:"), under(words, belowPad)))},
		{name: "10-older-computer-pick-words", at: desktop(smRowSwitch(true, false, smLine("", "Only this computer has them so far. Turn this on in Secrets on robin-laptop too."))), over: func(w *Window, u *gunim.UI) {
			g := widget.NewRadioGroup(widget.RadioItem{Label: "window maple seven harbour"}, widget.RadioItem{Label: "anchor lemon quiet stone"},
				widget.RadioItem{Label: "paper river candle north"})
			g.SetSelected(1, nil)
			col := widget.Column(widget.NewLabel("It gets your 42 passwords and notes, and this computer gets those saved there. Which words does robin-laptop show?"), g,
				widget.NewLabel("If it shows others, choose Refuse: somebody else may be asking in its name."))
			col.Cross, col.Gap = widget.CrossStretch, widget.FormGap
			d := widget.NewDialog(give)
			d.Body = col
			d.SetButtons("Allow", "Refuse")
			w.openDialog(d, u)
		}},
		{name: "11-first-merge", at: page(smPage{items: smMerged(), cursor: "Alarm system", strip: []gunim.Node{merged, smNews("31 added here, 2 kept twice", "Show")}})},
		{name: "12a-kept-twice-page", at: func(narrow bool) gunim.Node {
			return smTwice(narrow,
				smTwin("The passwords differ", smCopy("GitHub", "robin · from robin-desktop"), smCopy("GitHub (robin-laptop)", "robin · from robin-laptop")),
				smTwin("The user names differ", smCopy("Router at home", "admin · from robin-desktop"), smCopy("Router at home (robin-laptop)", "robin · from robin-laptop")))
		}},
		{name: "12b-kept-twice-in-the-list", at: page(smPage{items: smMerged(), cursor: "GitHub", count: "4 of 47 secrets",
			only:  []string{"GitHub", "GitHub (robin-laptop)", "Router at home", "Router at home (robin-laptop)"},
			strip: []gunim.Node{merged, smNews("2 kept twice. Remove the ones you don't need.", "Show all")}})},
		{name: "13-secrets-on", at: on(smPage{})},
		{name: "14-network-on", net: true, at: func(bool) gunim.Node {
			return smNetwork(true, false, smRowSwitch(true, false),
				smKakel(icon.Laptop, smLaptop, "Has the same ones. Checked today at 14:02.", "good"),
				smKakel(icon.Server, "cabin", "A server: it can't read them.", ""))
		}},
		{name: "15-on-but-locked", at: page(smPage{locked: true, strip: []gunim.Node{smRowSwitch(true, true, smLine("", "Locked. Unlock to get what changed on robin-laptop."))}})},
		{name: "16-item-and-its-menu", menu: menu, at: func(narrow bool) gunim.Node { menu.strip = []gunim.Node{good()}; return menu.node(narrow) }},
		{name: "17-this-computer-only-question", at: on(smPage{cursor: "GitHub"}), over: func(w *Window, u *gunim.UI) {
			col := widget.Column(widget.NewLabel("robin-laptop has a copy. Changes made here no longer reach it."), widget.NewCheckbox("Remove the copy on robin-laptop"))
			col.Cross, col.Gap = widget.CrossStretch, widget.FormGap
			d := widget.NewDialog("Keep GitHub on this computer only?")
			d.Body = col
			d.SetButtons("OK", "Cancel")
			w.openDialog(d, u)
		}},
		{name: "18-remove-question", at: on(smPage{cursor: "Old router"}), over: smAsk(app.Ask{
			Title: "Remove Old router?", Yes: "Remove", Danger: true, Wide: true,
			Text: "It is removed on robin-laptop too. You can put it back for 30 days, under Recently deleted."})},
		{name: "19-recently-deleted", at: func(narrow bool) gunim.Node { return smDeleted(narrow, false) }},
		{name: "20-put-back", at: func(narrow bool) gunim.Node { return smDeleted(narrow, true) },
			over: smToast(widget.ToastSuccess, "Old router is back", "On robin-laptop too.")},
		{name: "21-remove-for-good-question", at: func(narrow bool) gunim.Node { return smDeleted(narrow, false) }, over: smAsk(app.Ask{
			Title: "Remove Old router for good?", Yes: "Remove", Danger: true, Wide: true, Text: "It is removed on robin-laptop too. This can't be undone."})},
		{name: "22-two-changes", at: func(narrow bool) gunim.Node {
			p := smPage{items: append(smTidy(), smPassword("GitHub (robin-laptop)", "robin")), here: here, cursor: "Holiday house",
				strip: []gunim.Node{good(), smNews("GitHub was changed on two computers. Both are kept.", "Show")}}
			slices.SortStableFunc(p.items, func(a, b app.SecretItem) int {
				return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
			})
			return p.node(narrow)
		}},
		{name: "23-two-changes-page", at: func(narrow bool) gunim.Node {
			return smTwice(narrow, smTwin("The passwords differ", smCopy("GitHub", "robin · changed here today at 13:55"),
				smCopy("GitHub (robin-laptop)", "robin · changed on robin-laptop today at 13:40")))
		}},
		{name: "24-first-use-question", at: page(smPage{items: smTidy(), cursor: "nas", strip: []gunim.Node{merged}}), over: smAsk(app.Ask{
			Title: "Use the password nas on this computer?", Yes: "Connect", Careful: true, Wide: true,
			Text: "It is the first time here. It goes to the computer that answers at this address now.",
			Facts: []app.AskFact{{Label: "Goes to", Name: "admin@10.0.0.30", Note: "Away from home, this can be somebody else's computer."},
				{Label: "Saved on", Name: smDesktop}}})},
		{name: "25-after-a-computer-is-removed", net: true, at: func(bool) gunim.Node {
			return smNetwork(false, false, smRowSwitch(true, false, smLine("", "Only this computer has them now.")), smKakel(icon.Server, "cabin", "A server: it can't read them.", ""))
		}, over: smAsk(app.Ask{Title: "robin-laptop is removed from Home", Yes: "Show", No: "Close", Wide: true,
			Text: "It could read your 45 passwords and notes. Change the important ones.\n\nSecrets keeps the list until you are done."})},
		{name: "26-change-these", at: smChange},
		{name: "27-change-these-later", at: page(smPage{items: smTidy(), here: here, cursor: "Alarm system", strip: []gunim.Node{
			smRowSwitch(true, false, smLine("", "Only this computer has them now.")), smNews("robin-laptop could read 45 of these. 3 are ticked off.", "Show")}})},
		{name: "28-turn-off-question", at: on(smPage{}), over: smAsk(app.Ask{
			Title: "Turn it off on this computer?", Yes: "Turn Off", Wide: true,
			Text: "Your 45 passwords and notes stay here, and robin-laptop keeps its copies. What you change on one no longer reaches the other."})},
		{name: "29-note-too-large", at: func(narrow bool) gunim.Node {
			p := smPage{items: smTidy(), here: append([]string{"House papers"}, here...), cursor: "House papers", strip: []gunim.Node{good()}}
			return p.node(narrow)
		}, over: smToast(widget.ToastWarning, "House papers stays on this computer only", "It is 84 KiB. Your other computers get notes of up to 60 KiB.")},
		{name: "30-cant-reach-the-others", at: func(narrow bool) gunim.Node {
			p := smPage{items: smTidy(), here: here, cursor: "Alarm system", strip: []gunim.Node{smRowSwitch(true, false,
				smLine("", "Can't reach robin-laptop now. It had the same ones yesterday at 18:40. Changes made here go there once it is back."))}}
			return p.node(narrow)
		}},
		{name: "31-network-trouble", net: true, high: 960, at: func(bool) gunim.Node {
			return smNetwork(true, true, smRowSwitch(true, false),
				smKakel(icon.Laptop, smLaptop, "Can't be reached now. It had the same ones yesterday at 18:40.", ""),
				smKakel(icon.Laptop, "robin-office", "Its kakel is too old to have them. Update kakel there.", "unsure"),
				smKakel(icon.Server, "cabin", "A server: it can't read them.", ""))
		}},
	}
}

// smState is a window on the Secrets pane, or on Settings › Network.
func smState(net bool) app.State {
	if net {
		st := phonesState()
		st.Network = app.NetworkState{}
		return st
	}
	return app.State{Panes: []app.Pane{{ID: "p1", Title: "Secrets", Kind: app.KindSecrets}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1",
		Secrets: app.Secrets{Exists: true, Open: true, LockAfter: 15 * time.Minute}}
}

func TestMockSecretsSync(t *testing.T) {
	dir := os.Getenv("KAKEL_MOCKS")
	if dir == "" {
		t.Skip("KAKEL_MOCKS names no folder to write the mockups to")
	}
	for _, v := range []struct {
		name   string
		size   geom.Size
		light  bool
		narrow bool
	}{{"dark", geom.Sz(1000, 760), false, false}, {"light", geom.Sz(1000, 760), true, false}, {"narrow", geom.Sz(420, 800), false, true}} {
		// Built anew for each look: a node has one window.
		for _, m := range smPics() {
			if !strings.HasPrefix(m.name, os.Getenv("KAKEL_MOCKS_ONLY")) {
				continue
			}
			size := v.size
			if v.narrow && m.high > 0 {
				size.H = m.high
			}
			win, _, publish := windowStageOf(t, size)
			if v.light {
				smLight(t, win)
			}
			publish(smState(m.net))
			settle()
			if n := m.at(v.narrow); m.net {
				win.settings.network.pages.Show(n, geom.Point{}, lastUI)
			} else {
				lastUI.Remove(win.secrets.col)
				lastUI.Insert(win.secrets, n)
			}
			settle()
			if m.over != nil {
				m.over(win, lastUI)
			}
			var menu *gunim.Popup
			if m.menu != nil {
				menu = smOpenMenu(m.menu.more)
			}
			settle()
			settle()
			img := gunimtest.Pixels(t, lastWindow)
			if menu != nil {
				smDrawMenu(t, img, menu, m.menu.more)
			}
			// The popup's room may reach past the window.
			gunimtest.WritePNG(t, filepath.Join(dir, m.name+"-"+v.name+".png"), img.SubImage(image.Rect(0, 0, int(size.W), int(size.H))))
		}
	}
}

// smLight puts win in the light look.
func smLight(t *testing.T, win *Window) {
	t.Helper()
	light, ok := themes.Named(themes.Built(), "Paper")
	if !ok {
		t.Fatal("there is no light theme")
	}
	made, err := look.Of(light)
	if err != nil {
		t.Fatal(err)
	}
	lastWindow.RegisterTheme(made.Theme)
	if err := lastWindow.Client().SetTheme(made.Name); err != nil {
		t.Fatal(err)
	}
	win.onStage.Use(made.Content)
}

// smOpenMenu opens b's menu in a popup the test can read: the button's own is
// closed to it.
func smOpenMenu(b *widget.MenuButton) *gunim.Popup {
	b.SetOpen(true, lastUI)
	m := widget.NewMenu(smMenu)
	m.Highlight(4)
	return lastUI.OpenPopup(b, m, gunim.PopupOptions{Max: geom.Sz(360, 480)})
}

// smDrawMenu draws the open menu over the window's picture, above its button,
// as a popup is a window of its own.
func smDrawMenu(t *testing.T, img *image.RGBA, menu *gunim.Popup, by gunim.Node) {
	t.Helper()
	for range 40 {
		frames(1)
		menu.Tick()
	}
	px, err := menu.Offscreen().Pixels()
	if err != nil {
		t.Fatal(err)
	}
	at, _ := lastUI.Bounds(by)
	margin := int(widget.MenuMargin.Get(lastUI.Theme()))
	to := image.Pt(int(at.Max.X)-px.Bounds().Dx()+margin, int(at.Min.Y)-px.Bounds().Dy()+margin-6)
	draw.Draw(img, px.Bounds().Add(to), px, image.Point{}, draw.Over)
}
