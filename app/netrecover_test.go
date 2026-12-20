package app

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// lostAll is a network that lost its laptop, which was the hub, and a desktop:
// a server is left, and what is on paper. file is a backup that the desktop
// saved before.
type lostAll struct {
	l           netLaptop
	desk, box   *app
	sheet, file string
}

func loseAll(t *testing.T) *lostAll {
	t.Helper()
	quickNewHub(t)
	a, b, c := recoverLookAgain, recoverHubAgain, recoverAskAgain
	recoverLookAgain, recoverHubAgain, recoverAskAgain = time.Second, 200*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { recoverLookAgain, recoverHubAgain, recoverAskAgain = a, b, c })
	w := &lostAll{l: startHubLaptop(t), desk: netApp(t), box: netApp(t)}
	w.l.joined(t, w.desk, network.RoleAdmin)
	w.l.joined(t, w.box, network.RoleServer, w.desk)
	synced := func(x *app) bool {
		h := x.net.relays[w.l.addr]
		return h != nil && h.synced && len(x.net.roster.Devices) == 3 && x.net.m.CanRecover()
	}
	waitAll(t, "both to have synced", func() bool { return synced(w.desk) && synced(w.box) }, w.desk, w.box)
	facts, err := w.l.m.SheetFacts()
	if err != nil {
		t.Fatal(err)
	}
	w.sheet = network.Sheet{SheetFacts: facts, Code: w.l.code}.Text()
	w.file = filepath.Join(t.TempDir(), "home.kakelbackup")
	w.desk.handle(NetworkBackup{Path: w.file})
	waitAll(t, "the backup", func() bool { return lastSaid(w.desk, "Backup saved").Title != "" }, w.desk, w.box)
	if s := w.desk.st.Network.SheetAge; s.BackupOld || !strings.Contains(s.Backup, "just now") {
		t.Errorf("after a backup the page says %+v", s)
	}
	return w
}

// die has the hub and the desktop go for good.
func (w *lostAll) die(t *testing.T) {
	t.Helper()
	_ = w.l.srv.Close()
	w.desk.net.stop()
	waitAll(t, "the box to lose the hub", func() bool { w.box.showNetwork(); return !w.box.st.Network.Reached }, w.box)
}

// fresh is a new computer.
func (w *lostAll) fresh(t *testing.T) *app {
	t.Helper()
	a := netApp(t)
	t.Cleanup(a.hubClose)
	return a
}

// signs has the user of a go on, untick the two computers that are lost, and
// recover the network.
func (w *lostAll) signs(t *testing.T, a *app, all ...*app) {
	t.Helper()
	a.handle(NetworkRecoverGo{})
	waitAll(t, "the list", func() bool { return len(a.st.Asks) > 0 || a.st.Network.Problem != "" }, append(all, a)...)
	if len(a.st.Asks) == 0 {
		t.Fatalf("no list: %s", a.st.Network.Problem)
	}
	q := a.st.Asks[0]
	if q.Title != "Who stays in Home?" || !strings.Contains(q.part().Text, "Untick each computer that is lost") {
		t.Errorf("the list asks %q: %q", q.Title, q.part().Text)
	}
	lost := []string{w.l.m.Info.Device, w.desk.net.info.Device}
	if r := q.row(lost[0]); !strings.HasPrefix(r.Label, "laptop") || !r.Ticked {
		t.Errorf("the lost laptop is listed as %+v", r)
	}
	a.handle(asIs(q, "", lost, nil))
	answer(t, a, "No secrets yet", true)
	waitAll(t, "the network back", func() bool { return a.st.Network.Sheet != nil || a.st.Network.Problem != "" }, append(all, a)...)
	if p := a.st.Network.Problem; p != "" {
		t.Fatalf("it wasn't recovered: %s", p)
	}
}

// isBack checks the network that a took back, and its new sheet.
func (w *lostAll) isBack(t *testing.T, a *app) {
	t.Helper()
	n := a.st.Network
	if !n.In || !n.Admin || n.Name != "Home" || n.Recover.On {
		t.Fatalf("recovered, it is shown as %+v", n)
	}
	if n.Hub == nil || !n.Hub.Runs || !a.hub.srv.Owned() || !a.hubKept().On || a.hubKept().Recover {
		t.Fatalf("the hub here is %+v, kept %+v", n.Hub, a.hubKept())
	}
	s, bad, err := network.ReadSheet(n.Sheet.Text)
	was, _, _ := network.ReadSheet(w.sheet)
	if err != nil || len(bad) > 0 || s.Code == w.l.code || s.Port != was.Port || string(s.Door) != string(was.Door) || n.Sheet.First || n.Sheet.Again {
		t.Errorf("the new sheet is %+v, %v, %v", n.Sheet, bad, err)
	}
	for _, id := range []string{w.l.m.Info.Device, w.desk.net.info.Device} {
		if _, in := a.net.roster.Device(id); in {
			t.Errorf("%s is in the network still", id)
		}
	}
	if _, err := a.secrets.Secret(a.net.info.AdminItem); err != nil {
		t.Errorf("the admin key isn't kept: %v", err)
	}
}

// Every laptop and desktop is lost, and a server is left. A new computer takes
// the sheet, as it is on paper: the server comes to it by itself, and the
// network is back, with the server in it.
func TestRecoverWithTheSheetAlone(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Code: w.sheet})
	waitAll(t, "the server's copy", func() bool { return a.st.Network.Recover.Kakels == 1 }, a, w.box)
	r := a.st.Network.Recover
	if !r.On || !r.Ready || r.Name != "Home" || r.Port != w.box.net.roster.Relays[0].Hub.Port || r.Problem != "" || r.Through != "" {
		t.Errorf("waiting, it shows %+v", r)
	}
	if a.net.m != nil || a.hub.srv.Owned() || a.hubKept().On {
		t.Error("something changed before its user signed")
	}
	waitAll(t, "all of the copy", func() bool { return a.st.Network.Recover.From[0].Done }, a, w.box)
	w.signs(t, a, w.box)
	w.isBack(t, a)
	waitAll(t, "the server at the new hub", func() bool {
		a.showNetwork()
		w.box.showNetwork()
		return sameRoster(a, w.box) && a.st.Network.Reached && w.box.st.Network.Reached
	}, a, w.box)
	if len(w.box.st.Asks) > 0 {
		t.Errorf("the server asks %+v", w.box.st.Asks[0])
	}

	// On paper, it is shown no more, and the page knows what it says.
	a.handle(NetworkCodeSaved{})
	waitAll(t, "what the sheet says to be known", func() bool {
		a.sheetLooked(a.net.m)
		_, left := a.net.m.NewCode()
		return !left && a.net.sheetAge.Old == ""
	}, a, w.box)
	if s := a.net.sheetAge; !s.BackupOld || !strings.Contains(s.Backup, "no backup file yet") {
		t.Errorf("of a backup it says %+v", s)
	}
}

// Nobody is left but a backup file: that and the code bring the network back.
func TestRecoverWithTheBackupAlone(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecoverOpen{Path: w.file})
	waitFor(t, a, "the file", func() bool { return a.st.Network.Recover.File != "" })
	a.handle(NetworkRecover{Code: w.l.code.String()})
	waitFor(t, a, "its copy", func() bool { return a.st.Network.Recover.On || a.st.Network.Problem != "" })
	r := a.st.Network.Recover
	if !r.Ready || r.Kakels != 0 || len(r.From) != 1 || !strings.Contains(r.From[0].Says, "What came later isn't in it") || r.Port == 0 {
		t.Fatalf("with a backup it shows %+v: %s", r, a.st.Network.Problem)
	}
	w.signs(t, a)
	w.isBack(t, a)
}

// What is typed wrong, or isn't enough, is said, and changes nothing.
func TestAWrongSheetIsSaid(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	logged := logInto(t)
	refused := func(what, want string, in NetworkRecover) {
		t.Helper()
		before := a.st.Network.Problems
		a.handle(in)
		waitFor(t, a, what, func() bool { return a.st.Network.Problems > before })
		n := a.st.Network
		if n.Form != "recover" || !strings.Contains(n.Problem, want) || n.Recover.On || a.hub.srv != nil {
			t.Errorf("%s: %q", what, n.Problem)
		}
		if !strings.Contains(logged.String(), n.Problem) {
			t.Errorf("%s isn't logged", what)
		}
	}
	code := w.l.code.String()
	refused("nothing", "no recovery code in that", NetworkRecover{})
	refused("a worn code", "no recovery code in that", NetworkRecover{Code: strings.Replace(w.sheet, code[:4], "XXXX", 1)})
	s, _, _ := network.ReadSheet(w.sheet)
	door := network.DoorKeyLetters(s.Door)
	refused("a worn door key", "line “Door key” can't be read", NetworkRecover{Code: strings.Replace(w.sheet, door, door[:9], 1)})
	refused("the code alone", "Type the UDP port and the door key", NetworkRecover{Code: code})
	refused("a port that is none", "number from 1 to 65535", NetworkRecover{Code: code, Port: "x"})
	refused("a door key that is none", "not a door key", NetworkRecover{Code: code, Port: "24873", Door: "ABC"})

	// A file that is neither, and a backup of another network.
	junk := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(junk, []byte("milk, bread"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := a.st.Network.Problems
	a.handle(NetworkRecoverOpen{Path: junk})
	waitFor(t, a, "the file refused", func() bool { return a.st.Network.Problems > before })
	if p := a.st.Network.Problem; !strings.Contains(p, "notes.txt is no recovery sheet, and no backup file") {
		t.Errorf("a file that is neither: %q", p)
	}
	a.handle(NetworkRecoverOpen{Path: w.file})
	waitFor(t, a, "the file", func() bool { return a.st.Network.Recover.File != "" })
	other, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	refused("another sheet's code", "doesn't open it", NetworkRecover{Code: other.String()})
	// A sheet saved as a file fills the field.
	saved := filepath.Join(t.TempDir(), "sheet.txt")
	if err := os.WriteFile(saved, []byte(w.sheet), 0o600); err != nil {
		t.Fatal(err)
	}
	a.handle(NetworkRecoverOpen{Path: saved})
	waitFor(t, a, "the sheet read", func() bool { return a.st.Network.Recover.Fills == 1 })
	if a.st.Network.Recover.Sheet != w.sheet {
		t.Errorf("the file fills in %q", a.st.Network.Recover.Sheet)
	}
	if netmember.Rescuing(a.networkAt) {
		t.Error("something of a refused recovery is left")
	}
}

// Nobody comes, its port is taken at first, and it is given up: nothing is
// left of it.
func TestARecoveryIsGivenUp(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	w.box.net.stop()
	s, _, _ := network.ReadSheet(w.sheet)
	held, err := net.ListenPacket("udp", ":"+strconv.Itoa(s.Port))
	if err != nil {
		t.Fatal(err)
	}
	a := w.fresh(t)
	a.handle(NetworkRecover{Code: w.sheet})
	waitFor(t, a, "the port to be taken", func() bool { return a.st.Network.Recover.Problem != "" })
	if p := a.st.Network.Recover.Problem; !strings.Contains(p, "in use by another program") || !strings.Contains(p, "tries again by itself") {
		t.Errorf("with its port taken it says %q", p)
	}
	_ = held.Close()
	waitFor(t, a, "the hub", func() bool { return a.hub.srv != nil })
	if r := a.st.Network.Recover; r.Problem != "" || r.Ready || r.Kakels != 0 {
		t.Errorf("with nobody left it shows %+v", r)
	}
	a.handle(NetworkRecoverGo{})
	if p := a.st.Network.Problem; !strings.Contains(p, "no copy of the network was found yet") && !strings.Contains(p, "No copy of the network was found yet") {
		t.Errorf("going on with nothing says %q", p)
	}
	a.handle(NetworkRecoverStop{})
	if a.hub.srv != nil || a.st.Network.Recover.On {
		t.Error("given up, its hub runs")
	}
	if _, err := os.Stat(a.hubDirOr()); !os.IsNotExist(err) {
		t.Errorf("given up, its hub's folder is left: %v", err)
	}
}

// kakel is closed while it waits, with a copy taken: at the next start it says
// that nothing changed, and nothing is left.
func TestARecoveryCutShortIsSaid(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Code: w.sheet})
	waitAll(t, "the server's copy", func() bool { return a.st.Network.Recover.Ready }, a, w.box)
	a.net.recover.stop()
	a.hubClose()
	if !netmember.Rescuing(a.networkAt) {
		t.Fatal("nothing is kept of a recovery under way")
	}
	b := wokenUp(t, a)
	waitFor(t, b, "that it was stopped", func() bool { return lastSaid(b, "The recovery was stopped").Title != "" })
	if netmember.Rescuing(b.networkAt) || b.net.m != nil || b.hub.srv != nil {
		t.Error("something of it is left")
	}
	if _, err := os.Stat(b.hubDirOr()); !os.IsNotExist(err) {
		t.Errorf("its hub's folder is left: %v", err)
	}
}

// kakel dies right after it signed, before the hub has its network: the next
// start goes on as the hub, and shows the new sheet.
func TestARecoverySignedGoesOn(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Code: w.sheet})
	waitAll(t, "the server's copy", func() bool { r := a.st.Network.Recover; return len(r.From) == 1 && r.From[0].Done }, a, w.box)
	re := &a.net.recover
	old, _ := re.r.Old(re.sheet.SheetFacts)
	look, err := re.r.Look(a.ctx, old.Address)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	a.hubKeepQuietly(func(k *hubKept) { k.On, k.Recover = true, false })
	if _, _, err := re.r.Sign(a.ctx, netmember.RescueSign{Look: look, Admin: admin, Old: old.Address, Door: re.sheet.Door,
		Hub: network.Relay{Address: network.HubAddress(), Pin: a.hub.srv.Pin(),
			Hub: &network.Hub{Device: re.r.Member().Info.Device, Port: a.hub.port, Hosts: old.Hub.Hosts}}}); err != nil {
		t.Fatal(err)
	}
	re.stop()
	a.hubClose()
	b := wokenUp(t, a)
	waitAll(t, "the hub and the sheet", func() bool {
		b.showNetwork()
		return b.hub.srv != nil && b.hub.srv.Owned() && b.st.Network.Sheet != nil
	}, b, w.box)
	waitAll(t, "the server at the new hub", func() bool { return sameRoster(b, w.box) }, b, w.box)
}

// The hub still runs, as on a server, and all laptops are lost: the new
// computer reads the network from it, and needs no hub of its own.
func TestRecoverThroughAHubThatStillRuns(t *testing.T) {
	w := loseAll(t)
	w.desk.net.stop()
	a := w.fresh(t)
	a.handle(NetworkRecover{Code: w.sheet})
	waitAll(t, "the hub's copy", func() bool { return a.st.Network.Recover.On || a.st.Network.Problem != "" }, a, w.box)
	if r := a.st.Network.Recover; r.Through != "the hub at 127.0.0.1" || !r.Ready || r.Port != 0 || a.hub.srv != nil {
		t.Fatalf("it shows %+v: %s", r, a.st.Network.Problem)
	}
	w.signs(t, a, w.box)
	if n := a.st.Network; !n.In || !n.Admin || n.Hub != nil || n.Name != "Home" {
		t.Errorf("recovered, it is shown as %+v", n)
	}
	waitAll(t, "the server to follow", func() bool { return sameRoster(a, w.box) }, a, w.box)
	// The old sheet is used up, and a living hub says so.
	b := w.fresh(t)
	b.handle(NetworkRecover{Code: w.sheet})
	waitAll(t, "the old sheet refused", func() bool { return b.st.Network.Problem != "" }, a, b, w.box)
	if p := b.st.Network.Problem; !strings.Contains(p, "Is there a newer one?") {
		t.Errorf("an old sheet: %q", p)
	}
}

// An old sheet, and nobody but a server that knows the new one: the server
// gives nothing, and says that the sheet was replaced.
func TestAReplacedSheetIsSaid(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Code: w.sheet})
	waitAll(t, "the server's copy", func() bool { r := a.st.Network.Recover; return len(r.From) == 1 && r.From[0].Done }, a, w.box)
	w.signs(t, a, w.box)
	waitAll(t, "the server at the new hub", func() bool { return sameRoster(a, w.box) }, a, w.box)
	a.net.stop()
	a.hubClose()
	b := w.fresh(t)
	b.handle(NetworkRecover{Code: w.sheet})
	waitAll(t, "the server to say so", func() bool { return b.st.Network.Recover.Warn != "" }, b, w.box)
	if r := b.st.Network.Recover; !strings.Contains(r.Warn, "replaced by a newer one") || r.Ready || r.Kakels != 0 {
		t.Errorf("with an old sheet it shows %+v", r)
	}
	b.handle(NetworkRecoverStop{})
}

// The sheet on paper gets old as the hub's address changes: kakel says so once,
// and shows a new one with the same code to whoever types it.
func TestAnOldSheetIsMadeAnew(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	waitAll(t, "the first sheet", func() bool {
		return desk.st.Network.Sheet != nil && sameRoster(desk, lap) && lap.netSynced1() && desk.netSynced1()
	}, desk, lap)
	s := desk.st.Network.Sheet
	if !s.First || len(s.Lines) != 5 || !strings.Contains(s.Text, "Door key: ") {
		t.Errorf("the first sheet is %+v", s)
	}
	path := filepath.Join(t.TempDir(), "sheet.txt")
	desk.handle(NetworkSheetSave{Path: path})
	if b, err := os.ReadFile(path); err != nil || string(b) != s.Text {
		t.Errorf("saved: %q, %v", b, err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("others can read the sheet saved: %v, %v", st.Mode(), err)
	}
	desk.handle(NetworkCodeSaved{})
	both := []*app{desk, lap}
	old := func(x *app) string { x.sheetLooked(x.net.m); return x.net.sheetAge.Old }
	waitAll(t, "both to know what it says", func() bool { return desk.netSynced1() && old(desk) == "" && old(lap) == "" && desk.net.code == "" }, both...)
	thiefPushes(t, desk, adminOf(t, desk), func(r *network.Roster) { r.Relays[0].Hub.Hosts = []string{"127.0.0.1", "home.example.net"} })
	// The page shows the version the kakel took, a moment after it is stored.
	shows := func(x *app) bool { return len(x.net.roster.Relays[0].Hub.Hosts) == 2 }
	waitAll(t, "both to say that it is old", func() bool {
		return shows(desk) && shows(lap) && strings.Contains(old(desk), "the hub's address has changed") && strings.Contains(old(lap), "the hub's address has changed")
	}, both...)
	for _, x := range both {
		n := 0
		for _, said := range x.st.Notices {
			if said.Title == "Make a new recovery sheet" && strings.Contains(said.Body, "address") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("it was said %d times", n)
		}
	}
	other, _ := network.NewRecoveryCode()
	lap.handle(NetworkSheetAgain{Sheet: other.String()})
	if n := lap.st.Network; n.Form != "sheet" || !strings.Contains(n.Problem, "was replaced") || n.Sheet != nil {
		t.Errorf("another code: %+v", n.Problem)
	}
	lap.handle(NetworkSheetAgain{Sheet: s.Text})
	again := lap.st.Network.Sheet
	if again == nil || !again.Again || !strings.Contains(again.Text, "home.example.net") || again.Lines[len(again.Lines)-1] != s.Lines[len(s.Lines)-1] {
		t.Fatalf("made anew, it is %+v", again)
	}
	lap.handle(NetworkSheetLater{})
	if lap.st.Network.Sheet != nil || old(lap) == "" {
		t.Error("put away, the old one counts as new")
	}
	lap.handle(NetworkSheetAgain{Sheet: s.Text})
	lap.handle(NetworkCodeSaved{})
	if strings.Count(again.Text, "127.0.0.1") != 1 {
		t.Errorf("made anew, it lacks the new address: %s", again.Text)
	}
	waitAll(t, "both to know the new one", func() bool { return old(desk) == "" && old(lap) == "" }, both...)
}

// While somebody may be writing the new sheet down, nobody is told that it
// isn't known. The page says so, and after a while a notice does, once.
func TestASheetNobodyKeptIsSaidLater(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	waitAll(t, "the laptop to know that the sheet isn't kept", func() bool {
		return desk.st.Network.Sheet != nil && lap.netSynced1() && lap.net.sheetAge.Old != ""
	}, desk, lap)
	said := func() (n int) {
		for _, s := range lap.st.Notices {
			if s.Title == "Make a new recovery sheet" {
				n++
			}
		}
		return n
	}
	if said() != 0 {
		t.Error("it was said while the sheet is being written down")
	}
	lap.net.sheetUnknown = time.Now().Add(-sheetGrace)
	for range 2 {
		lap.sheetLooked(lap.net.m)
	}
	if n := said(); n != 1 {
		t.Errorf("after a while it was said %d times", n)
	}
}

// Words of a backup's age, and of a sheet.
func TestSheetWords(t *testing.T) {
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.Local)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{now.Add(-10 * time.Second), "just now"},
		{now.Add(-3 * time.Hour), "today at 15:00"},
		{now.Add(-26 * time.Hour), "on 19 December 16:00, a day ago"},
		{now.AddDate(0, 0, -12), "on 8 December 18:00, 12 days ago"},
		{now.AddDate(0, -5, 0), "on 20 July 18:00, 5 months ago"},
	} {
		if got := backupAge(c.at, now); got != c.want {
			t.Errorf("%s: %q, not %q", c.at, got, c.want)
		}
	}
	if s := sheetOldWords(netmember.SheetAge{Old: []network.SheetFact{network.SheetName, network.SheetPort}}, true); s != "Your recovery sheet is old: the network's name and the hub's UDP port have changed." {
		t.Error(s)
	}
	if got := fileName(`a/b:c "d"`); got != "a-b-c -d-" {
		t.Error(got)
	}
	code, _ := network.NewRecoveryCode()
	if says, lacks := SheetReads(code.String()); !lacks || says == "" {
		t.Errorf("the code alone: %q, %v", says, lacks)
	}
	whole := network.Sheet{Code: code, SheetFacts: network.SheetFacts{Name: "Home", Hosts: []string{"home.example.net"}, Port: 24873, Door: relay.NewDoorKey()}}
	if says, lacks := SheetReads(whole.Text()); lacks || says != "The sheet of Home. Its hub was at home.example.net, UDP port 24873." {
		t.Errorf("a whole sheet: %q, %v", says, lacks)
	}
	if says, _ := SheetReads("KJHG-2345"); says != "" {
		t.Errorf("half a code: %q", says)
	}
}
