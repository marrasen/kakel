package view

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/icon"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/keys"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/themes"
	"github.com/marrasen/kakel/words"
)

// The Settings pane: everything kakel keeps about how it behaves, in
// tabs, each a column of sections. A switch or a choice takes effect
// as it is made; a line typed is kept with the Save beside it, which
// lights once it differs from what is kept, and says what is wrong with
// it there. The pane shows what the program publishes, and leaves alone
// a line being typed.

// updateChoices are the update setting's choices, as Settings lists
// them and writes them.
var updateChoices = []struct{ title, value string }{
	{"Tell me", settings.UpdatesNotify}, {"Install them", settings.UpdatesInstall}, {"Off", settings.UpdatesOff},
}

// launcherFilesChoices are where files from the launcher or the tray
// open, as Settings lists them and writes them.
var launcherFilesChoices = []struct{ title, value string }{
	{"New tab", settings.LauncherFilesTab}, {"Beside", settings.LauncherFilesBeside}, {"New window", settings.LauncherFilesWindow},
}

// settingsTabs are the pane's tabs, in order, and their icons.
var settingsTabs = []struct {
	title string
	icon  *icon.Icon
}{
	{"General", icon.Settings},
	{"Appearance", icon.Palette},
	{"Terminal", icon.SquareTerminal},
	{app.SettingsTabShortcuts, icon.Keyboard},
	{"Notifications", icon.Bell},
	{"Files", icon.Folder},
	{app.SettingsTabNetwork, icon.Network},
}

// settingsWidth is the widest the pane's sections grow, so a wide window
// keeps its lines short enough to read.
const settingsWidth = 720

// The room in the pane: around a tab's sections, between sections,
// between a section's rows, under a heading, between a setting's title
// and what it does, between a setting's words and its control, and
// between buttons.
var (
	settingsPad      = theme.Insets("kakel.settings.pad", geom.Insets{Left: 28, Right: 28, Top: 20, Bottom: 28})
	settingsSections = theme.Length("kakel.settings.sections", 22)
	settingsRows     = theme.Length("kakel.settings.rows", 16)
	// settingsRowPad is the room round a row on a card, and
	// settingsCardPad the card's own; settingsTablePad a table's.
	settingsRowPad   = theme.Insets("kakel.settings.row.pad", geom.Insets{Left: 16, Right: 14, Top: 10, Bottom: 10})
	settingsCardPad  = theme.Insets("kakel.settings.card.pad", geom.Insets{})
	settingsTablePad = theme.Insets("kakel.settings.table.pad", geom.Insets{Left: 16, Right: 14, Top: 12, Bottom: 12})
	settingsHeading  = theme.Length("kakel.settings.heading", 8)
	settingsDetail   = theme.Length("kakel.settings.detail", 3)
	settingsControl  = theme.Length("kakel.settings.control", 24)
	settingsButtons  = theme.Length("kakel.settings.buttons", 8)
)

// settingsPane is the Settings pane.
type settingsPane struct {
	w    *Window
	tabs *widget.Tabs

	// General.
	autostart, tray, folders, titleBar, beta *widget.Switch
	foldersRow, installRow                   *maybeShown
	launcher                                 *savedLine
	launcherFiles                            *widget.Segmented
	// wordStops are the characters Ctrl+Left and Ctrl+Right stop at in
	// text fields, and wordReset brings back gunim's own.
	wordStops *savedLine
	wordReset *widget.Button
	updates   *widget.Dropdown

	// Appearance.
	theme, font *widget.Dropdown
	themeNames  []string
	fontNames   []string
	size        *widget.NumberField

	// Terminal.
	termProgram *savedLine
	known       *widget.Dropdown
	pasteCheck  *widget.Switch

	// Notifications.
	iface         *widget.Checkbox
	sounds, rings []*widget.Checkbox

	// shortcuts is the Shortcuts tab, and network the Network tab.
	shortcuts *shortcutsPane
	network   *networkTab
	// asked is the last request for a tab that was taken up.
	asked uint64

	// st is the state last shown, which the controls send from.
	st app.State
}

func newSettingsPane(w *Window) *settingsPane {
	p := &settingsPane{w: w}
	p.shortcuts = newShortcutsPane(w)
	w.shortcuts = p.shortcuts
	p.network = newNetworkTab(w)
	pages := []gunim.Node{p.general(), p.appearance(), p.terminal(), p.shortcuts, p.notifications(), p.files(), p.network.node}
	titles := make([]string, len(settingsTabs))
	icons := make([]*icon.Icon, len(settingsTabs))
	for i, t := range settingsTabs {
		titles[i], icons[i] = t.title, t.icon
	}
	p.tabs = widget.NewTabs(titles, pages...)
	p.tabs.Icons = icons
	p.tabs.OnChange = func(i int, _ *gunim.UI) gunim.Intent {
		if settingsTabs[i].title == app.SettingsTabNetwork {
			// The firewall may have changed while the page was away.
			return app.NetworkShown{}
		}
		return nil
	}
	return p
}

// settingsPage is one tab's sections, scrolling, no wider than
// settingsWidth.
func settingsPage(sections ...gunim.Node) gunim.Node {
	col := widget.Column(sections...)
	col.Cross, col.Gap = widget.CrossStretch, settingsSections
	pad := widget.NewPad(widget.NewSized(col, settingsWidth, 0))
	pad.Padding = settingsPad
	row := widget.Row(pad)
	row.Justify = widget.JustifyCenter
	return widget.NewScroll(row)
}

// settingsSection is a heading and its rows, on a card, with a rule
// between each row and the next.
func settingsSection(title string, rows ...gunim.Node) gunim.Node {
	col := widget.Column(ruled(rows)...)
	col.Cross = widget.CrossStretch
	card := widget.NewCard(col)
	card.Padding = settingsCardPad
	return headed(title, card)
}

// settingsTable is a heading and its rows on a card, as a table: no
// rules, the rows close together.
func settingsTable(title string, rows ...gunim.Node) gunim.Node {
	col := widget.Column(rows...)
	col.Cross, col.Gap = widget.CrossStretch, settingsRows
	card := widget.NewCard(col)
	card.Padding = settingsTablePad
	return headed(title, card)
}

// headed is body under a heading.
func headed(title string, body gunim.Node) gunim.Node {
	h := widget.NewLabel(title)
	h.Face = widget.BoldFont
	all := widget.Column(h, body)
	all.Cross, all.Gap = widget.CrossStretch, settingsHeading
	return all
}

// ruled are rows, each in its room on a card, with a rule between each
// and the next. A row shown only where it applies carries the rule on
// its far side from its neighbour, so a hidden one leaves no rule
// behind.
func ruled(rows []gunim.Node) []gunim.Node {
	out := make([]gunim.Node, len(rows))
	for i, r := range rows {
		var sides widget.Sides
		m, maybe := r.(*maybeShown)
		switch {
		case maybe && i == 0:
			sides = widget.EdgeBottom
		case maybe:
			sides = widget.EdgeTop
		case i > 0:
			if _, after := rows[i-1].(*maybeShown); !after || i-1 > 0 {
				sides = widget.EdgeTop
			}
		}
		if maybe {
			m.child = rowBox(m.child, sides)
			out[i] = m
			continue
		}
		out[i] = rowBox(r, sides)
	}
	return out
}

// rowBox is a setting's row in its room, a rule on sides.
func rowBox(n gunim.Node, sides widget.Sides) gunim.Node {
	b := widget.NewBox(n)
	b.Padding = settingsRowPad
	if sides != 0 {
		b.Edge, b.Sides = widget.DividerInk, sides
	}
	return b
}

// settingRow is a setting's line: its title, with what it does under it
// in the faint ink, and its control at the right.
func settingRow(title, detail string, control gunim.Node) gunim.Node {
	t := widget.NewLabel(title)
	left := []gunim.Node{t}
	if detail != "" {
		// A size down from the title, so what it does reads as the
		// title's note and runs further before it wraps.
		d := faintLabel(detail)
		d.Size = widget.CaptionSize
		left = append(left, d)
	}
	text := widget.Column(left...)
	text.Cross, text.Gap = widget.CrossStretch, settingsDetail
	if control == nil {
		return text
	}
	// Where the row runs short, the title stands above its control
	// rather than breaking a letter to a line.
	r := widget.NewLabelled(text, control)
	r.Gap = settingsControl
	return r
}

// faintLabel is a line in the faint ink, as what a setting does is said.
func faintLabel(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Color = look.Faint
	return l
}

// buttons is a row of buttons, from the left.
func buttons(bs ...gunim.Node) gunim.Node {
	r := widget.Row(bs...)
	r.Gap = settingsButtons
	return r
}

// settingButton is a button that runs the window's command id.
func (p *settingsPane) settingButton(label, id string) *widget.Button {
	b := widget.NewButton(label)
	b.OnClick = func(u *gunim.UI) gunim.Intent { p.w.run(id, u); return nil }
	return b
}

// send sends in from the pane.
func (p *settingsPane) send(in gunim.Intent, u *gunim.UI) { u.Send(p.tabs, in) }

// savedLine is a line typed and kept with the Save beside it: the field,
// the button, a line that says what is wrong with it, and what is kept.
type savedLine struct {
	field *widget.TextField
	save  *widget.Button
	note  *widget.Label
	kept  string
	// check says what is wrong with a line, or "".
	check func(s string) string
	node  gunim.Node
}

// newSavedLine makes a line kept by keep, the intent its text makes.
func (p *settingsPane) newSavedLine(placeholder string, width float32, check func(string) string, keep func(string) gunim.Intent) *savedLine {
	l := &savedLine{field: widget.NewTextField(), save: widget.NewButton("Save"), note: widget.NewLabel(""), check: check}
	l.field.Placeholder = placeholder
	l.note.Color = widget.ToastErrorInk
	l.save.Disabled = true
	commit := func(u *gunim.UI) {
		s := strings.TrimSpace(l.field.Text())
		if l.check != nil {
			if why := l.check(s); why != "" {
				l.note.Text = why
				u.Invalidate()
				return
			}
		}
		l.note.Text = ""
		l.kept = s
		l.save.Disabled = true
		p.send(keep(s), u)
		u.Invalidate()
	}
	l.save.OnClick = func(u *gunim.UI) gunim.Intent { commit(u); return nil }
	l.field.OnChange = func(s string, u *gunim.UI) gunim.Intent {
		l.save.Disabled = strings.TrimSpace(s) == l.kept
		l.note.Text = ""
		u.Invalidate()
		return nil
	}
	l.field.Keys = func(k gi.KeyPress, u *gunim.UI) bool {
		if k.Key != gi.KeyEnter || k.Mods != 0 {
			return false
		}
		commit(u)
		return true
	}
	row := widget.Row(widget.NewSized(l.field, width, 0), l.save)
	row.Cross, row.Gap = widget.CrossCenter, settingsButtons
	col := widget.Column(row, l.note)
	col.Cross, col.Gap = widget.CrossEnd, settingsDetail
	l.node = col
	return l
}

// show shows s as what is kept. A line the user has changed and not yet
// saved keeps what they typed.
func (l *savedLine) show(s string, _ *gunim.UI) {
	was, text := l.kept, strings.TrimSpace(l.field.Text())
	l.kept = s
	if text == was || text == s {
		if l.field.Text() != s {
			l.field.SetText(s, nil)
		}
		l.save.Disabled = true
		return
	}
	l.save.Disabled = false
}

func (p *settingsPane) general() gunim.Node {
	p.autostart = widget.NewSwitch("")
	p.autostart.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { p.send(app.ToggleAutostart{}, u); return nil }
	p.tray = widget.NewSwitch("")
	p.tray.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { p.send(app.ToggleTray{}, u); return nil }
	p.folders = widget.NewSwitch("")
	p.folders.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { p.send(app.ToggleFolders{}, u); return nil }
	p.titleBar = widget.NewSwitch("")
	p.titleBar.OnChange = func(on bool, u *gunim.UI) gunim.Intent {
		in := app.SaveLook{Sounds: p.st.Sounds, Rings: p.st.Rings, SystemTitleBar: on}
		p.send(in, u)
		return nil
	}
	p.launcher = p.newSavedLine(app.DefaultLauncherKey, 180, func(s string) string {
		if s == "" || strings.EqualFold(s, "none") {
			return ""
		}
		if _, err := app.LauncherHotKey(s); err != nil {
			return words.UpperFirst(err.Error()) + "."
		}
		return ""
	}, func(s string) gunim.Intent { return app.SetLauncherKey{Key: s} })
	where := make([]string, len(launcherFilesChoices))
	for i, c := range launcherFilesChoices {
		where[i] = c.title
	}
	p.launcherFiles = widget.NewSegmented(where...)
	p.launcherFiles.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		return app.SetLauncherFiles{Where: launcherFilesChoices[max(0, min(i, len(launcherFilesChoices)-1))].value}
	}
	p.wordStops = p.newSavedLine("spaces only", 240, nil, func(s string) gunim.Intent { return app.SetWordStops{Stops: s} })
	p.wordReset = widget.NewButton("Reset")
	p.wordReset.OnClick = func(u *gunim.UI) gunim.Intent { p.send(app.SetWordStops{Reset: true}, u); return nil }
	stops := widget.Row(p.wordStops.node, p.wordReset)
	stops.Cross, stops.Gap = widget.CrossStart, settingsButtons
	titles := make([]string, len(updateChoices))
	for i, c := range updateChoices {
		titles[i] = c.title
	}
	p.updates = widget.NewDropdown(widget.Labels(titles...))
	p.updates.Label = "New releases"
	p.updates.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		p.send(app.SetUpdates{What: updateChoices[max(0, min(i, len(updateChoices)-1))].value}, u)
		return nil
	}
	p.beta = widget.NewSwitch("")
	p.beta.OnChange = func(on bool, u *gunim.UI) gunim.Intent { p.send(app.SetBeta{On: on}, u); return nil }
	about := widget.NewButton("About kakel…")
	about.OnClick = func(u *gunim.UI) gunim.Intent { p.send(app.ShowAbout{}, u); return nil }
	install := p.settingButton("Install kakel…", "app.install")
	p.installRow = &maybeShown{child: settingRow("Install kakel", "For you alone, with a Start menu entry. Starting with the computer, updates and opening folders are for the installed kakel.", install)}
	p.foldersRow = &maybeShown{child: settingRow("Default file manager", "Folders and drives opened anywhere, and Win+E, open in kakel's file manager in place of File Explorer.", p.folders)}
	rows := []gunim.Node{
		p.installRow,
		settingRow("Start with the computer", "Into the tray, with no window.", p.autostart),
		settingRow("Show kakel in the tray", "Closing the last window leaves kakel there, with its launcher key.", p.tray),
	}
	rows = append(rows, p.foldersRow)
	return settingsPage(
		settingsSection("Startup", rows...),
		settingsSection("Launcher",
			settingRow("Launcher key", "Opens the launcher from any program. Super is the Windows key; none takes no key.", p.launcher.node),
			settingRow("Files open in", "Files from the launcher or the tray. Beside splits the last pane you used, if it is a file manager.", p.launcherFiles)),
		settingsSection("Windows",
			settingRow("Use the system's title bar", "The title bar your window manager draws, with its own buttons, for the windows opened from now on.", p.titleBar)),
		settingsSection("Typing",
			settingRow("Word stops", "Where Ctrl+Left, Ctrl+Right and Ctrl+Backspace stop in text fields, as well as at spaces. Empty stops at spaces only.", stops)),
		settingsSection("Updates",
			settingRow("New releases", "Installed, an update starts the next time kakel does.", p.updates),
			settingRow("Beta releases", "Take betas too: what comes next, sooner, and less tried.", p.beta),
			settingRow("About kakel", "The version, what each release changed, and a check for updates.", about)),
	)
}

func (p *settingsPane) appearance() gunim.Node {
	p.theme = widget.NewDropdown(widget.Labels(""))
	p.theme.Label = "Theme"
	p.theme.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(p.themeNames) {
			p.send(app.PickTheme{Name: p.themeNames[i]}, u)
		}
		return nil
	}
	p.font = widget.NewDropdown(widget.Labels(""))
	p.font.Label = "Font"
	p.font.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		if i < len(p.fontNames) {
			p.send(app.PickFont{Name: p.fontNames[i]}, u)
		}
		return nil
	}
	p.size = widget.NewNumberField(float64(app.MinFontSize), float64(app.MaxFontSize))
	p.size.Suffix = " px"
	p.size.OnChange = func(v float64, u *gunim.UI) gunim.Intent { return app.SetFontSize{Size: float32(v)} }
	reset := widget.NewButton("Reset")
	reset.OnClick = func(u *gunim.UI) gunim.Intent { p.send(app.FontSize{}, u); return nil }
	size := widget.Row(widget.NewSized(p.size, 110, 0), reset)
	size.Cross, size.Gap = widget.CrossCenter, settingsButtons
	return settingsPage(
		settingsSection("Theme",
			settingRow("Theme", "The colours of the windows and of the terminals in them.", p.theme),
			settingRow("Edit theme", "How this theme moves and looks, the cursor too, tried in a preview before you save.", p.settingButton("Edit Theme…", "view.editTheme"))),
		settingsSection("Terminal text",
			settingRow("Font", "The monospaced families installed, and those kakel carries.", p.font),
			settingRow("Size", "Ctrl and the wheel, or Ctrl+= and Ctrl+-, change it too.", size)),
	)
}

func (p *settingsPane) terminal() gunim.Node {
	p.termProgram = p.newSavedLine("kakel", 180, nil, func(s string) gunim.Intent { return app.SetTermProgram{Called: s} })
	p.known = widget.NewDropdown(widget.Labels(append([]string{"kakel"}, app.KnownTerminals...)...))
	p.known.Label = "Known terminals"
	p.known.OnChange = func(i int, u *gunim.UI) gunim.Intent {
		called := ""
		if i > 0 && i-1 < len(app.KnownTerminals) {
			called = app.KnownTerminals[i-1]
		}
		p.termProgram.field.SetText(called, nil)
		p.termProgram.kept = called
		p.termProgram.save.Disabled = true
		p.send(app.SetTermProgram{Called: called}, u)
		return nil
	}
	p.pasteCheck = widget.NewSwitch("")
	p.pasteCheck.OnChange = func(on bool, u *gunim.UI) gunim.Intent { p.send(app.SetPasteCheck{On: on}, u); return nil }
	return settingsPage(
		settingsSection("Terminal identity",
			settingRow("TERM_PROGRAM", "What programs are told the terminal is called. Blank says kakel. Another name can turn on features such as images, and can bring sequences that show as text. For new panes.", p.termProgram.node),
			settingRow("Known terminals", "", p.known)),
		settingsSection("Pasting",
			settingRow("Show before pasting", "Text of more than one line, or over 5 KB, opens in an editor first, to change before it goes in.", p.pasteCheck)),
	)
}

func (p *settingsPane) notifications() gunim.Node {
	cell := func(n gunim.Node, width float32) gunim.Node { return widget.NewSized(n, width, 0) }
	row := func(name gunim.Node, sound, ring gunim.Node) gunim.Node {
		r := widget.Row(name, cell(sound, settingsCheck), cell(ring, settingsCheck)).Grow(name, 1)
		r.Cross = widget.CrossCenter
		return r
	}
	save := func(u *gunim.UI) {
		in := app.SaveLook{SystemTitleBar: p.st.SystemTitleBar}
		in.Sounds.Interface = p.iface.Checked()
		for i, r := range alertRows {
			*r.field(&in.Sounds) = p.sounds[i].Checked()
			*r.field(&in.Rings) = p.rings[i].Checked()
		}
		p.send(in, u)
	}
	check := func(tip string) *widget.Checkbox {
		c := widget.NewCheckbox("")
		c.Tooltip = tip
		c.OnChange = func(_ bool, u *gunim.UI) gunim.Intent { save(u); return nil }
		return c
	}
	rows := []gunim.Node{row(widget.NewLabel(""), faintLabel("Sound"), faintLabel("Rings"))}
	p.iface = check("Sound: buttons, menus and switches")
	rows = append(rows, row(widget.NewLabel("Buttons, menus and switches"), p.iface, widget.NewLabel("")))
	for _, r := range alertRows {
		snd, rng := check("Sound: "+r.title), check("Rings: "+r.title)
		p.sounds, p.rings = append(p.sounds, snd), append(p.rings, rng)
		rows = append(rows, row(widget.NewLabel(r.title), snd, rng))
	}
	return settingsPage(
		settingsTable("What kakel tells you of",
			append([]gunim.Node{faintLabel("A sound, and rings that spread out from the window, for each kind of event.")}, rows...)...),
	)
}

// serveAtStart are the choices of what kakel does as it starts when
// remote access was on as it last closed.
var serveAtStart = []struct{ title, value string }{
	{"Ask", settings.ServeAsk}, {"Turn on", settings.ServeAlways}, {"Stay off", settings.ServeNever},
}

func (p *settingsPane) files() gunim.Node {
	var rows []gunim.Node
	if dir, err := conf.Dir(); err == nil {
		for _, f := range []struct{ what, name string }{
			{"Settings", settings.File}, {"Saved servers", remote.BookFile}, {"Themes", themes.File},
			{"Shortcuts", keys.File}, {"Authorized keys", serve.AuthFile}, {"Known kakels", app.KnownWindowsFile},
		} {
			rows = append(rows, settingRow(f.what, "", selectable(filepath.Join(dir, f.name))))
		}
	}
	if key, err := serve.HostKeyPath(); err == nil {
		rows = append(rows, settingRow("Remote access key", "", selectable(key)))
	}
	if key, err := serve.OwnKeyPath(); err == nil {
		rows = append(rows, settingRow("kakel's own key", ownKeySays, selectable(key)))
	}
	rows = append(rows, faintLabel("SSH keys and known_hosts stay in ~/.ssh."))
	var place []gunim.Node
	if own, beside, err := conf.CarriesItsOwn(); err == nil {
		if own {
			place = append(place, faintLabel("Portable: the files are kept beside kakel, in "+beside+". The remote access key and kakel's own key are in there too, and are only as private as that folder."))
		} else if made, err := conf.IsDir(beside); err == nil && !made {
			portable := widget.NewButton("Make Portable")
			portable.OnClick = func(u *gunim.UI) gunim.Intent { p.send(app.MakePortable{}, u); return nil }
			place = append(place, settingRow("Make kakel portable", "Keep the files beside kakel, in "+beside+", so it carries them, as on a USB stick.", portable))
		}
	}
	sections := []gunim.Node{settingsSection("Where kakel keeps its files", rows...)}
	if len(place) > 0 {
		sections = append(sections, settingsSection("Portable", place...))
	}
	sections = append(sections,
		settingsSection("Themes and shortcuts",
			settingRow("Themes", "A file of themes to change, started from the one in use; read again after a change.",
				buttons(p.settingButton("Start the File", "view.themesStart"), p.settingButton("Read Again", "view.themesReload"))),
			settingRow("Shortcuts", "Change them on the Shortcuts tab, or in the file and read it again.",
				buttons(p.settingButton("Start the File", "shortcuts.write"), p.settingButton("Read Again", "shortcuts.reload"))),
			settingRow("Saved servers", "Read again after changing the file.", p.settingButton("Read Again", "server.reload"))),
	)
	return settingsPage(sections...)
}

// show brings the controls up to date with st, leaving a line being
// typed alone.
func (p *settingsPane) show(st app.State, u *gunim.UI) {
	p.st = st
	p.showAsked(st, u)
	p.network.show(st.Network, u)
	setOn := func(s *widget.Switch, on bool) {
		if s.Checked() != on {
			s.SetChecked(on, u)
		}
	}
	// General.
	setOn(p.autostart, st.Update.Autostart)
	p.autostart.Disabled = !st.Update.Installed
	setOn(p.tray, st.InTray)
	setOn(p.folders, st.Update.Folders)
	p.folders.Disabled = !st.Update.Installed
	p.installRow.set(st.Update.Installable && !st.Update.Installed, u)
	p.foldersRow.set(st.Update.FoldersHere, u)
	setOn(p.titleBar, st.SystemTitleBar)
	p.launcher.show(st.LauncherKey, u)
	for i, c := range launcherFilesChoices {
		if c.value == st.LauncherFiles && p.launcherFiles.Selected() != i {
			p.launcherFiles.SetSelected(i, u)
		}
	}
	for i, c := range updateChoices {
		if c.value == st.Update.Updates {
			p.updates.SetSelected(i, nil)
		}
	}
	p.updates.Disabled = !st.Update.Installed
	setOn(p.beta, st.Update.Beta)
	p.beta.Disabled = !st.Update.Installed
	// Appearance.
	if !slices.Equal(st.Themes, p.themeNames) {
		p.themeNames = slices.Clone(st.Themes)
		p.theme.SetItems(widget.Labels(p.themeNames...))
	}
	if i := slices.Index(p.themeNames, st.Theme); i >= 0 {
		p.theme.SetSelected(i, nil)
	}
	if !slices.Equal(st.Fonts, p.fontNames) {
		p.fontNames = slices.Clone(st.Fonts)
		p.font.SetItems(widget.Labels(p.fontNames...))
	}
	for i, name := range p.fontNames {
		if app.FontCommandID(name) == app.FontCommandID(st.Font.Name) {
			p.font.SetSelected(i, nil)
		}
	}
	if !u.HasFocus(p.size) && float32(p.size.Value()) != st.FontSize {
		p.size.SetValue(float64(st.FontSize), u)
	}
	p.wordStops.show(st.WordStops, u)
	p.wordReset.Disabled = st.WordStops == widget.WordStops.Default()
	// Terminal.
	p.termProgram.show(st.TermProgram, u)
	setOn(p.pasteCheck, st.PasteCheck)
	p.known.SetSelected(0, nil)
	if i := slices.Index(app.KnownTerminals, st.TermProgram); i >= 0 {
		p.known.SetSelected(i+1, nil)
	}
	// Notifications.
	p.iface.SetChecked(st.Sounds.Interface, nil)
	for i, r := range alertRows {
		p.sounds[i].SetChecked(*r.field(&st.Sounds), nil)
		p.rings[i].SetChecked(*r.field(&st.Rings), nil)
	}
	u.Invalidate()
}

// showAsked goes to the tab the program was last asked to open, once for
// each time it was asked.
func (p *settingsPane) showAsked(st app.State, u *gunim.UI) {
	if st.SettingsAsked == p.asked {
		return
	}
	p.asked = st.SettingsAsked
	for i, t := range settingsTabs {
		if t.title != st.SettingsTab {
			continue
		}
		p.tabs.SetSelected(i, u)
		// A pane made just now has its keyboard placed as it comes to the front.
		if p.onShortcuts() && u.Presence(p.shortcuts) != gunim.Exiting {
			u.FocusFirstLaidOut(p.shortcuts.focusTarget())
		}
	}
}

// onShortcuts reports whether the Shortcuts tab is the one chosen.
func (p *settingsPane) onShortcuts() bool {
	return settingsTabs[p.tabs.Selected()].title == app.SettingsTabShortcuts
}

// KeyFirst implements [gunim.KeyFirst]: on the Shortcuts tab, typing
// with the keyboard on the tab titles is a search too.
func (p *settingsPane) KeyFirst(e gi.KeyPress, u *gunim.UI) bool {
	return p.onShortcuts() && p.shortcuts.KeyFirst(e, u)
}

// Children implements [gunim.Composite].
func (p *settingsPane) Children() []gunim.Node { return []gunim.Node{p.tabs} }

// Layout implements [gunim.Node].
func (p *settingsPane) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	k := kids.At(0)
	k.Layout(gunim.Tight(c.Max))
	k.Place(geom.Point{})
	return c.Max
}

// Paint implements [gunim.Node].
func (p *settingsPane) Paint(pt *paint.Painter, f gunim.Frame, box geom.Size, kids gunim.Children) {
	pt.RRect(geom.Rect{Max: box.Point()}, 0, paint.Solid(widget.Background.Get(f.Theme)))
	kids.At(0).Paint(pt)
}

// Handle implements [gunim.Handler]: the pane says it has the keyboard,
// as the window's panes do.
func (p *settingsPane) Handle(e gi.Event, u *gunim.UI) bool {
	if _, ok := e.(gi.FocusEntered); ok {
		p.w.entered(p.w.paneOfKind(app.KindSettings), u)
	}
	return false
}

// maybeShown is a row that shows only where it applies: Install kakel
// for a copy that is not installed, and the default file manager where
// folders can open in kakel. Hidden, it takes no room.
type maybeShown struct {
	child gunim.Node
	shown bool
}

// set shows the row or hides it.
func (m *maybeShown) set(on bool, u *gunim.UI) {
	if m.shown == on {
		return
	}
	m.shown = on
	if on {
		u.Insert(m, m.child)
	} else {
		u.Remove(m.child)
	}
}

// Children implements [gunim.Composite].
func (m *maybeShown) Children() []gunim.Node {
	if !m.shown {
		return nil
	}
	return []gunim.Node{m.child}
}

// Layout implements [gunim.Node].
func (m *maybeShown) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	if kids.Len() == 0 {
		return geom.Size{W: c.Min.W}
	}
	k := kids.At(0)
	size := k.Layout(c)
	k.Place(geom.Point{})
	return size
}

// Paint implements [gunim.Node].
func (m *maybeShown) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	for k := range kids.All {
		k.Paint(p)
	}
}
