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
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/secrets"
)

// Pictures of syncing the secrets (#474), in the Secrets pane and in
// Settings › Network, dark, light and narrow, each with frames of the move to
// it, for looking at beside the drawings (mockups-474). Run on a private X
// server:
//
//	DISPLAY=:57 KAKEL_SHOTS=/tmp/shots go test ./view -run TestShotsSecretsSync
//
// KAKEL_SHOTS_ONLY names the start of those to take, as 07. Names are made
// up, and no password is shown.

const (
	ssDesktop = "robin-desktop"
	ssLaptop  = "robin-laptop"
)

// ssNames are the made-up secrets: a name, who it signs in as, and "note"
// for a note.
var ssNames = [][3]string{
	{"Alarm system"}, {"Allotment", "robin"}, {"Bank", "robin"}, {"Bike insurance", "robin"}, {"Boat club", "robin"},
	{"build", "ci"}, {"cabin", "robin"}, {"Camera at the door", "admin"}, {"Car rental", "robin"}, {"Choir", "robin"},
	{"Cloud folder", "robin@example.com"}, {"Company portal", "robin"}, {"Dentist", "robin"}, {"Electricity", "robin"},
	{"Fishing licence", "", "note"}, {"GitHub", "robin"}, {"Gym", "robin"}, {"House papers", "", "note"},
	{"Mail", "robin@example.com"}, {"nas", "admin"}, {"Office door", ""}, {"Old router", "admin"}, {"Router at home", "admin"},
	{"Travel card", "robin"}, {"web", "deploy"}, {"Wi-Fi at home", "", "note"},
}

// ssItems are the secrets, synced where sync is, with those named in here
// kept on this computer only, and more added.
func ssItems(sync bool, here []string, more ...string) []app.SecretItem {
	var out []app.SecretItem
	for _, n := range ssNames {
		it := app.SecretItem{ID: n[0], Name: n[0], User: n[1], Kind: secrets.Password}
		if n[2] != "" {
			it.Kind = secrets.Note
		}
		it.Here = slices.Contains(here, it.ID)
		it.Synced = sync && !it.Here
		out = append(out, it)
	}
	for _, m := range more {
		out = append(out, app.SecretItem{ID: m, Name: m, User: "robin", Kind: secrets.Password, Synced: sync})
	}
	slices.SortStableFunc(out, func(a, b app.SecretItem) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// withKeys is items with two SSH keys among them, one that doesn't sign in.
func withKeys(items []app.SecretItem) []app.SecretItem {
	bad := skItem("id_cabin")
	bad.Fingerprint, bad.KeyType, bad.Trouble = "SHA256:c2Vw7kLp7xQ2dKq1m8sYw1LkP0xZrB7nHc3JdE6uGa9", "RSA", "Its passphrase doesn't open the key."
	out := append(slices.Clone(items), skItem("id_work"), bad)
	slices.SortStableFunc(out, func(a, b app.SecretItem) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// ssShot is one picture: the state, and what is done in the window after it.
type ssShot struct {
	name string
	st   func() app.State
	// then is done in the window once the state is shown, as a click.
	then func(w *Window, u *gunim.UI)
	// high is the narrow window's height, where it is taller.
	high float32
	// menu opens the row's menu, drawn over the picture.
	menu bool
}

const (
	ssOff     = "A change on one comes to the others. Servers can't read them."
	ssInStep  = "The same on robin-laptop. Checked today at 14:02."
	ssHasThem = "Has the same ones. Checked today at 14:02."
	ssServer  = "A server: it can't read them."
)

// ssSecrets is the Secrets pane with sync as given.
func ssSecrets(sy app.SecretsSync, items []app.SecretItem) func() app.State {
	return func() app.State {
		sy.Shown = true
		sy.Count = len(items)
		return app.State{Panes: []app.Pane{{ID: "p1", Title: "Secrets", Kind: app.KindSecrets}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
			Focus: "p1", Secrets: app.Secrets{Exists: true, Open: true, LockAfter: 15 * time.Minute, Items: items, Sync: sy,
				Keys: []app.SecretKey{{Name: "~/.ssh/id_ed25519", Note: "on this computer", Fingerprint: "SHA256:Qm4vT8sYw1LkP0xZrB7nHc3JdE6uGa9FfXo2iKtVyMs"}}}}
	}
}

// ssNetwork is Settings › Network with sync as given.
func ssNetwork(sy app.SecretsSync, laptop bool) func() app.State {
	return func() app.State {
		st := phonesState()
		sy.Shown = true
		st.Network.Name = "Home"
		st.Network.Devices = []app.NetDevice{{ID: "d1", Name: ssDesktop, Role: "admin", Fingerprint: "SHA256:8dKq1m…", This: true, Online: true}}
		if laptop {
			st.Network.Devices = append(st.Network.Devices, app.NetDevice{ID: "d2", Name: ssLaptop, Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", Online: true})
		}
		st.Network.Devices = append(st.Network.Devices, app.NetDevice{ID: "d3", Name: "cabin", Role: "server", Fingerprint: "SHA256:c2Vw7k…", Online: true})
		st.Network.Secrets = sy
		return st
	}
}

func ssAsk(q app.Ask) func(*Window, *gunim.UI) {
	return func(w *Window, u *gunim.UI) { w.openDialog(askDialog(q, w), u) }
}

func ssShots() []ssShot {
	on := app.SecretsSync{On: true, Syncs: true, Line: ssInStep, Tone: "good", Others: []string{ssLaptop},
		Kakels: []app.SecretsKakel{{Name: ssLaptop, Says: ssHasThem, Tone: "good"}, {Name: "cabin", Says: ssServer, Server: true}}}
	here := []string{"Company portal", "Office door"}
	synced := ssItems(true, here)
	twice := ssItems(true, nil, "GitHub (robin-laptop)", "Router at home (robin-laptop)")
	merged := on
	merged.Line = "The same as on robin-desktop. Checked today at 14:02."
	merged.News = []app.SecretsNews{{Kind: app.NewsTwice, Text: "31 added here, 2 kept twice", Button: "Show"}}
	merged.Twice = []string{"GitHub", "GitHub (robin-laptop)", "Router at home", "Router at home (robin-laptop)"}
	split := on
	split.News = []app.SecretsNews{{Kind: app.NewsTwice, Text: "GitHub was changed on two computers. Both are kept.", Button: "Show"}}
	split.Twice = []string{"GitHub", "GitHub (robin-laptop)"}
	change := &app.SecretsChange{Device: ssLaptop, Ticked: 3, Total: 26, Items: []app.ChangeItem{
		{ID: "build", Name: "build", About: "ci on build.example.com", Server: true},
		{ID: "cabin", Name: "cabin", About: "robin on cabin · changed today at 15:12", Server: true, Ticked: true},
		{ID: "nas", Name: "nas", About: "admin on 10.0.0.30", Server: true},
		{ID: "web", Name: "web", About: "deploy on web.example.com · changed today at 15:20", Server: true, Ticked: true},
		{ID: "Allotment", Name: "Allotment", About: "robin · ticked by you", Ticked: true},
		{ID: "Bank", Name: "Bank", About: "robin"}, {ID: "Bike insurance", Name: "Bike insurance", About: "robin"},
		{ID: "Boat club", Name: "Boat club", About: "robin"}, {ID: "Cloud folder", Name: "Cloud folder", About: "robin@example.com"}}}
	alone := app.SecretsSync{On: true, Syncs: true, Line: "Only this computer has them now.",
		Kakels: []app.SecretsKakel{{Name: "cabin", Says: ssServer, Server: true}}}
	later := alone
	later.Change = change
	later.News = []app.SecretsNews{{Kind: app.NewsChange, Text: "robin-laptop could read 26 of these. 3 are ticked off.", Button: "Show"}}
	keysLater := later
	keysChange := *change
	keysChange.Total += 2
	keysChange.Items = append([]app.ChangeItem{
		{ID: "id_work", Name: "id_work", About: "Make a new key, put it on the servers that take this one, and take this one off them.", Key: true},
		{ID: "id_cabin", Name: "id_cabin", About: "Make a new key, put it on the servers that take this one, and take this one off them.", Key: true}},
		change.Items...)
	keysLater.Change = &keysChange
	now := time.Now()
	deleted := on
	deleted.Listed = 1
	deleted.Deleted = []app.DeletedItem{
		{Record: "r1", Name: "Old router", From: ssLaptop, Gone: now.Add(-3 * 24 * time.Hour), Ends: now.Add(27*24*time.Hour + time.Hour)},
		{Record: "r2", Name: "Old phone", Here: true, From: ssDesktop, Gone: now.Add(-8 * 24 * time.Hour), Ends: now.Add(22*24*time.Hour + time.Hour)},
		{Record: "r3", Name: "GitHub (robin-laptop)", Here: true, From: ssDesktop, Gone: now.Add(-9 * 24 * time.Hour), Ends: now.Add(21*24*time.Hour + time.Hour)}}
	locked := app.SecretsSync{On: true, Syncs: true, Locked: true, Line: "Locked. Unlock to get what changed on robin-laptop."}
	away := on
	away.Line, away.Tone = "Can't reach robin-laptop now. It had the same ones yesterday at 18:40. Changes made here go there once it is back.", ""
	away.Kakels = []app.SecretsKakel{{Name: ssLaptop, Says: "Can't be reached now. It had the same ones yesterday at 18:40."},
		{Name: "robin-office", Says: "It doesn't have them. To give them to it, turn this on there, in Settings › Network. If it has no such switch, update kakel there.", Tone: "unsure"},
		{Name: "cabin", Says: ssServer, Server: true}}
	plain := ssItems(false, nil)
	return []ssShot{
		{name: "01-secrets-off", st: ssSecrets(app.SecretsSync{Line: ssOff}, plain)},
		{name: "02-network-off", st: ssNetwork(app.SecretsSync{Line: ssOff}, true)},
		{name: "03-turn-on-question", st: ssSecrets(app.SecretsSync{Line: ssOff}, plain), then: ssAsk(app.Ask{
			Title: "Keep passwords, notes and SSH keys the same?", Yes: "Turn On", Wide: true,
			Text: "What you save, change or remove on one then comes to the others.",
			Facts: []app.AskFact{{Label: "Gets them", Name: ssLaptop, Note: "Turn this on there too, then say yes here."},
				{Label: "Can't read them", Name: "cabin", Note: "It is a server."},
				{Label: "Opens them too", Name: "Your recovery sheet", Note: "Keep the paper where only you find it."}}})},
		{name: "04-on-nobody-else-yet", st: ssSecrets(app.SecretsSync{On: true, Syncs: true, Line: "Only this computer has them so far. Turn this on in Secrets on robin-laptop too."}, ssItems(true, nil))},
		{name: "05-laptop-before", st: ssSecrets(app.SecretsSync{Line: "robin-desktop has this on. Turn it on here to have the same ones on both."}, plain)},
		{name: "06-laptop-waits", st: ssSecrets(app.SecretsSync{On: true, Line: "Waiting for your yes on robin-desktop. Its secrets must be unlocked.", Tone: "busy"}, plain)},
		{name: "07-give-question", st: ssSecrets(app.SecretsSync{On: true, Syncs: true, Line: "Only this computer has them so far. Turn this on in Secrets on robin-laptop too."}, ssItems(true, nil)), then: ssAsk(app.Ask{
			Title: "Give robin-laptop your secrets?", Yes: "Allow", No: "Refuse", Careful: true, Wide: true,
			Text: "It gets your 26 passwords, notes and SSH keys, and this computer gets those saved there.\n\nIf you didn't just do this on robin-laptop, choose Refuse, and remove it from your network."})},
		{name: "08-laptop-after-a-no", st: ssSecrets(app.SecretsSync{Line: "robin-desktop refused. Turn this on to ask again.", Tone: "unsure"}, plain)},
		{name: "09-shows-words", st: ssSecrets(app.SecretsSync{On: true, Line: "Waiting for your yes on robin-desktop. Pick these words there:", Tone: "busy", Words: "anchor lemon quiet stone"}, plain)},
		{name: "10-pick-words", st: ssSecrets(app.SecretsSync{On: true, Syncs: true, Line: "Only this computer has them so far. Turn this on in Secrets on robin-laptop too."}, ssItems(true, nil)), then: ssAsk(app.Ask{
			Title: "Give robin-laptop your secrets?", Yes: "Allow", No: "Refuse", Careful: true,
			Text:  "It gets your 26 passwords, notes and SSH keys, and this computer gets those saved there. Which four words does robin-laptop show? If it shows others, choose Refuse: somebody else may be asking in its name.",
			Words: []string{"window maple seven harbour", "anchor lemon quiet stone", "paper river candle north"}})},
		{name: "11-first-merge", st: ssSecrets(merged, twice)},
		{name: "12-kept-twice-in-the-list", st: ssSecrets(merged, twice), then: func(w *Window, u *gunim.UI) {
			ssClick(w.secrets.strip.news[1].button)
		}},
		{name: "13-secrets-on", st: ssSecrets(on, synced)},
		{name: "13b-type-into-a-terminal", st: func() app.State {
			st := ssSecrets(on, synced)()
			st.Secrets.TypeInto, st.Secrets.TypeIntoTitle = "p9", "robin@cabin: ~/src/kakel/view"
			return st
		}},
		{name: "14-network-on", st: ssNetwork(on, true), high: 960},
		{name: "15-on-but-locked", st: func() app.State {
			st := ssSecrets(locked, nil)()
			st.Secrets.Open = false
			return st
		}},
		{name: "16-item-and-its-menu", st: ssSecrets(on, synced), menu: true, then: func(w *Window, u *gunim.UI) {
			w.secrets.table.SetCursor("GitHub", u)
		}},
		{name: "17-this-computer-only-question", st: ssSecrets(on, synced), then: func(w *Window, u *gunim.UI) {
			w.keepHereDialog(synced[slices.IndexFunc(synced, func(it app.SecretItem) bool { return it.ID == "GitHub" })], []string{ssLaptop}, u)
		}},
		{name: "17b-this-computer-only-ticked", st: ssSecrets(on, synced), then: func(w *Window, u *gunim.UI) {
			w.keepHereDialog(synced[slices.IndexFunc(synced, func(it app.SecretItem) bool { return it.ID == "GitHub" })], []string{ssLaptop}, u)
			settle()
			walkNodes(w.dialog.Body, func(n gunim.Node) {
				if c, ok := n.(*widget.Checkbox); ok {
					ssClick(c)
				}
			})
		}},
		{name: "18-remove-question", st: ssSecrets(on, synced), then: func(w *Window, u *gunim.UI) {
			w.confirmRemoveSecret(synced[slices.IndexFunc(synced, func(it app.SecretItem) bool { return it.ID == "Old router" })], u)
		}},
		{name: "18b-remove-kept-question", st: ssSecrets(on, synced), then: func(w *Window, u *gunim.UI) {
			w.confirmRemoveSecret(synced[slices.IndexFunc(synced, func(it app.SecretItem) bool { return it.ID == "Office door" })], u)
		}},
		{name: "19-recently-deleted", st: ssSecrets(deleted, synced), then: func(w *Window, u *gunim.UI) { ssClick(w.secrets.recent) }},
		{name: "22-two-changes", st: ssSecrets(split, ssItems(true, here, "GitHub (robin-laptop)"))},
		{name: "24-first-use-question", st: ssSecrets(on, synced), then: ssAsk(app.Ask{
			Title: "Use the password nas on this computer?", Yes: "Connect", Careful: true, Wide: true,
			Text: "It is the first time here. It goes to the computer that answers at this address now.",
			Facts: []app.AskFact{{Label: "Goes to", Name: "admin@10.0.0.30", Note: "Away from home, this can be somebody else's computer."},
				{Label: "Saved on", Name: ssDesktop}}})},
		{name: "25-after-a-computer-is-removed", st: ssNetwork(alone, false), then: ssAsk(app.Ask{Title: "robin-laptop is removed from Home", Yes: "Show", No: "Close", Wide: true,
			Text: "It could read your 26 passwords, notes and SSH keys. If it was stolen or lost, or you don't know who has it now, somebody else may read them too. Change the important ones." +
				"\n\nIf it only broke, and nobody else can have it, there is nothing to change: tick All of them are changed in the list.\n\nSecrets keeps the list until you are done."})},
		{name: "26-change-these", st: ssSecrets(later, synced), then: func(w *Window, u *gunim.UI) { ssClick(w.secrets.strip.news[2].button) }},
		{name: "27-change-these-later", st: ssSecrets(later, synced)},
		{name: "28-turn-off-question", st: ssSecrets(on, synced), then: ssAsk(app.Ask{
			Title: "Turn it off on this computer?", Yes: "Turn Off", Wide: true,
			Text: "Your 26 passwords, notes and SSH keys stay here, and robin-laptop keeps its copies. What you change on one no longer reaches the other."})},
		{name: "30-cant-reach-the-others", st: ssSecrets(away, synced)},
		{name: "31-network-trouble", st: ssNetwork(away, true), high: 960},
		{name: "33-ssh-keys", st: ssSecrets(on, withKeys(synced)), then: func(w *Window, u *gunim.UI) {
			w.secrets.table.SetCursor(secretKey(skItem("id_cabin")), u)
		}},
		{name: "34-add-ssh-key", st: ssSecrets(on, synced), then: func(w *Window, u *gunim.UI) { ssClick(w.secrets.addSSH) }},
		{name: "35-ssh-key-edit", st: ssSecrets(on, withKeys(synced)), then: func(w *Window, u *gunim.UI) {
			it := skItem("id_cabin")
			it.Trouble = "Its passphrase doesn't open the key."
			w.sshKeyForm(it, u)
		}},
		{name: "36-ssh-key-menu", st: ssSecrets(on, withKeys(synced)), menu: true, then: func(w *Window, u *gunim.UI) {
			w.secrets.table.SetCursor(secretKey(skItem("id_work")), u)
		}},
		{name: "38-add-ssh-key-working", st: ssSecrets(on, synced), then: func(w *Window, u *gunim.UI) {
			ssClick(w.secrets.addSSH)
			settle()
			sendKeyForm(w, u, "~/.ssh/id_work", "words")
		}},
		{name: "39-add-ssh-key-why", st: ssSecrets(on, synced), then: func(w *Window, u *gunim.UI) {
			ssClick(w.secrets.addSSH)
			settle()
			sendKeyForm(w, u, "~/.ssh/id_wrok", "words")
			settle()
			w.keyFormAnswered(app.KeyForm{Seq: w.keyForm.seq, Why: "There is no file there."}, u)
		}},
		{name: "37-change-ssh-keys-first", st: ssSecrets(keysLater, withKeys(synced)), then: func(w *Window, u *gunim.UI) { ssClick(w.secrets.strip.news[2].button) }},
		{name: "32-recover-asks-the-passphrase", st: func() app.State {
			return app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
				Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1, Network: app.NetworkState{Recover: app.NetRecover{Pass: true}}}
		}, high: 960, then: func(w *Window, u *gunim.UI) { w.settings.network.pick(ntRecover, u) }},
	}
}

// sendKeyForm types what is given in the open key form's fields, in turn, and
// presses its OK.
func sendKeyForm(w *Window, u *gunim.UI, typed ...string) {
	d := w.dialog
	for i, f := range fieldsOf(d) {
		if i < len(typed) {
			f.SetText(typed[i], u)
		}
	}
	u.Send(d, d.OnAccept(u))
}

// ssClick clicks the node n, wherever it is in the window.
func ssClick(n gunim.Node) {
	at, ok := lastUI.Bounds(n)
	if !ok {
		return
	}
	click(at.Center(), gi.ButtonPrimary)
}

func TestShotsSecretsSync(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the pictures to")
	}
	for _, v := range []struct {
		name  string
		size  geom.Size
		light bool
	}{{"dark", geom.Sz(1000, 760), false}, {"light", geom.Sz(1000, 760), true}, {"narrow", geom.Sz(420, 800), false}} {
		for _, s := range ssShots() {
			if !strings.HasPrefix(s.name, os.Getenv("KAKEL_SHOTS_ONLY")) {
				continue
			}
			size := v.size
			if v.name == "narrow" && s.high > 0 {
				size.H = s.high
			}
			win, _, publish := windowStageOf(t, size)
			if v.light {
				smLightShots(t, win)
			}
			st := s.st()
			// What it moves from: the same, with sync as it was before.
			before := st
			before.Secrets.Sync, before.Network.Secrets = app.SecretsSync{}, app.SecretsSync{}
			publish(before)
			settle()
			publish(st)
			if s.then != nil {
				// At rest, so a click lands where it is meant to: the move
				// is what the click does.
				settle()
				s.then(win, lastUI)
			}
			// Frames of the move, then where it comes to rest.
			for i := range 4 {
				frames(3)
				ssWrite(t, filepath.Join(dir, "frames", fmt.Sprintf("%s-%s-%d.png", s.name, v.name, i)), size)
			}
			settle()
			settle()
			if s.menu {
				ssWriteMenu(t, win, filepath.Join(dir, s.name+"-"+v.name+".png"), size)
				continue
			}
			ssWrite(t, filepath.Join(dir, s.name+"-"+v.name+".png"), size)
		}
	}
}

// ssWrite writes the window's picture to path.
func ssWrite(t *testing.T, path string, size geom.Size) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := gunimtest.Pixels(t, lastWindow)
	gunimtest.WritePNG(t, path, img.SubImage(image.Rect(0, 0, int(size.W), int(size.H))))
}

// smLightShots puts win in the light look.
func smLightShots(t *testing.T, win *Window) {
	t.Helper()
	t.Setenv("KAKEL_SHOTS_LIGHT", "1")
	lightShots(t, win)
}

// ssWriteMenu writes the window's picture with the row's menu open over it:
// the menu is a popup, a window of its own, so it is opened here in one the
// test can read, with the pane's own items, and drawn above its button.
func ssWriteMenu(t *testing.T, win *Window, path string, size geom.Size) {
	t.Helper()
	b := win.secrets.more
	b.SetOpen(true, lastUI)
	m := widget.NewMenu(win.secrets.moreItems(win.secrets.cursorItem()))
	m.Highlight(4)
	pop := lastUI.OpenPopup(b, m, gunim.PopupOptions{Max: geom.Sz(360, 480)})
	settle()
	img := gunimtest.Pixels(t, lastWindow)
	for range 40 {
		frames(1)
		pop.Tick()
	}
	px, err := pop.Offscreen().Pixels()
	if err != nil {
		t.Fatal(err)
	}
	at, _ := lastUI.Bounds(b)
	margin := int(widget.MenuMargin.Get(lastUI.Theme()))
	to := image.Pt(int(at.Max.X)-px.Bounds().Dx()+margin, int(at.Min.Y)-px.Bounds().Dy()+margin-6)
	draw.Draw(img, px.Bounds().Add(to), px, image.Point{}, draw.Over)
	gunimtest.WritePNG(t, path, img.SubImage(image.Rect(0, 0, int(size.W), int(size.H))))
}

// TestShotsSecretsNarrowing writes frames of the Secrets pane as its window
// narrows from wide to narrow and back: the labels fold, User or key and Kind
// fade and go, and Show, Edit and Remove fold into More, as the room asks.
// Then frames of each step alone, the window going at once from 1000 px to
// 732, 560 and 420, and pictures of the pane at rest at each.
func TestShotsSecretsNarrowing(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the pictures to")
	}
	on := ssOn()
	_, _, publish := windowStageOf(t, geom.Sz(1000, 760))
	publish(ssSecrets(on, ssItems(true, []string{"Company portal", "Office door"}))())
	settle()
	i := 0
	shot := func(w float32) {
		lastWindow.Offscreen().Resize(geom.Sz(w, 760))
		frames(2)
		ssWrite(t, filepath.Join(dir, "frames", fmt.Sprintf("33-narrowing-%02d.png", i)), geom.Sz(1000, 760))
		i++
	}
	for w := float32(1000); w >= 420; w -= 40 {
		shot(w)
	}
	for w := float32(460); w <= 1000; w += 90 {
		shot(w)
	}
	settle()
	for _, w := range []float32{1000, 732, 560, 420} {
		lastWindow.Offscreen().Resize(geom.Sz(w, 760))
		for j := range 6 {
			frames(3)
			ssWrite(t, filepath.Join(dir, "frames", fmt.Sprintf("34-to-%d-%d.png", int(w), j)), geom.Sz(w, 760))
		}
		settle()
		ssWrite(t, filepath.Join(dir, fmt.Sprintf("34-at-%d.png", int(w))), geom.Sz(w, 760))
	}
}

// TestShotsKeyFormAnswerFoldsTheBarAway writes each frame of the Add SSH Key form
// as its answer comes, for looking at the line with the bar folding away.
// KAKEL_SHOTS names the folder, DISPLAY a private X server.
func TestShotsKeyFormAnswerFoldsTheBarAway(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the pictures to")
	}
	size := geom.Sz(1000, 760)
	win, _, publish := windowStageOf(t, size)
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
	ssWrite(t, filepath.Join(dir, "keyform-0-working.png"), size)
	st.Secrets.KeyForm = app.KeyForm{Seq: sent[0].Seq, Why: "There is no file there."}
	publish(st)
	for i := range 12 {
		frames(1)
		ssWrite(t, filepath.Join(dir, fmt.Sprintf("keyform-%02d.png", i+1)), size)
	}
}
