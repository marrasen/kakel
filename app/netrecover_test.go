package app

import (
	"crypto/ed25519"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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

// port is the hub's, as the paper says it.
func (w *lostAll) port(t *testing.T) int {
	t.Helper()
	s, _, err := network.ReadSheet(w.sheet)
	if err != nil {
		t.Fatal(err)
	}
	return s.Port
}

// die has the hub and the desktop go for good.
func (w *lostAll) die(t *testing.T) {
	t.Helper()
	_ = w.l.srv.Close()
	w.desk.net.stop()
	waitAllFor(t, losesHubWithin, "the box to lose the hub", func() bool { w.box.showNetwork(); return !w.box.st.Network.Reached }, w.box)
}

// recoverPass is the passphrase of the secrets typed on the Recover form,
// where a computer has none yet.
const recoverPass = "four words robin chose"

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
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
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
		return !left && a.net.sheetAge.Old == "" && a.net.sheetAge.Right
	}, a, w.box)
	if s := a.net.sheetAge; !s.BackupOld || !strings.Contains(s.Backup, "no backup file yet") {
		t.Errorf("of a backup it says %+v", s)
	}
}

// A server that handed over its copy goes to the new hub as soon as that is
// signed, and not once it looks for a new hub the next time, which its user
// waited up to half a minute for.
func TestAServerIsBackOnceTheRecoveryIsSigned(t *testing.T) {
	w := loseAll(t)
	for _, st := range w.box.net.stays {
		// It looks for a new hub by itself no more, only when told to below.
		st.searched.Store(time.Now().Add(time.Hour).UnixNano())
	}
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the hub that recovers", func() bool { return a.hub.srv != nil }, a, w.box)
	asked := make(chan struct{})
	go func() {
		defer close(asked)
		w.box.netAskNewHubs(w.box.net.ctx, w.box.net.m)
	}()
	waitAll(t, "all of the server's copy", func() bool {
		select {
		case <-asked:
		default:
			return false
		}
		r := a.st.Network.Recover
		return r.Kakels == 1 && r.From[0].Done
	}, a, w.box)
	w.signs(t, a, w.box)
	waitAll(t, "the server at the new hub", func() bool {
		w.box.showNetwork()
		return sameRoster(a, w.box) && w.box.st.Network.Reached
	}, a, w.box)
}

// Nobody is left but a backup file: that and the code bring the network back.
func TestRecoverWithTheBackupAlone(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecoverOpen{Path: w.file})
	waitFor(t, a, "the file", func() bool { return a.st.Network.Recover.File != "" })
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.l.code.String()})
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
	refused("a worn code", "no recovery code in that", NetworkRecover{Passphrase: recoverPass, Code: strings.Replace(w.sheet, code[:4], "XXXX", 1)})
	s, _, _ := network.ReadSheet(w.sheet)
	door := network.DoorKeyLetters(s.Door)
	refused("a worn door key", "line “Door key” can't be read", NetworkRecover{Passphrase: recoverPass, Code: strings.Replace(w.sheet, door, door[:9], 1)})
	refused("the code alone", "Type the UDP port and the door key", NetworkRecover{Passphrase: recoverPass, Code: code})
	refused("a port that is none", "number from 1 to 65535", NetworkRecover{Passphrase: recoverPass, Code: code, Port: "x"})
	refused("a door key that is none", "not a door key", NetworkRecover{Passphrase: recoverPass, Code: code, Port: "24873", Door: "ABC"})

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
	refused("another sheet's code", "doesn't open it", NetworkRecover{Passphrase: recoverPass, Code: other.String()})
	// A sheet saved as a file fills the field.
	saved := filepath.Join(t.TempDir(), "sheet.txt")
	if err := os.WriteFile(saved, []byte(w.sheet), 0o600); err != nil {
		t.Fatal(err)
	}
	a.handle(NetworkRecoverOpen{Path: saved})
	waitFor(t, a, "the sheet read", func() bool { return a.st.Network.Recover.Fills == 1 })
	if a.st.Network.Recover.Fill.Code != w.sheet {
		t.Errorf("the file fills in %q", a.st.Network.Recover.Fill.Code)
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
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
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
	// The passphrase isn't kept: the secrets are made by then.
	typed := NetworkRecover{Code: w.sheet}
	a.handle(NetworkRecoverStop{})
	waitFor(t, a, "it to be given up", func() bool { return !a.st.Network.Recover.On && a.st.Network.Busy == "" })
	if a.hub.srv != nil {
		t.Error("given up, its hub runs")
	}
	if r := a.st.Network.Recover; r.Fill != typed || r.Fills == 0 {
		t.Errorf("after Cancel the form has %+v: the whole sheet is typed again", r.Fill)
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
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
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
	waitFor(t, b, "its hub's folder to go", func() bool { _, err := os.Stat(b.hubDirOr()); return os.IsNotExist(err) })
}

// kakel stops between the note that its hub goes on and the signing: nothing is
// left of that hub, and another recovery starts.
func TestAHubOfNoRecoveryIsLeftBehind(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the server's copy", func() bool { return a.st.Network.Recover.Ready }, a, w.box)
	a.recoverHubOn(true)
	if k := loadHubKept(a.hubDirOr()); !k.On || !k.Recover {
		t.Fatalf("before it is signed, the hub is kept as %+v", k)
	}
	a.net.recover.stop()
	a.hubClose()
	b := wokenUp(t, a)
	waitFor(t, b, "that it was stopped", func() bool { return lastSaid(b, "The recovery was stopped").Title != "" })
	if s := lastSaid(b, "The recovery was stopped").Body; s != "Nothing was signed, so nothing changed. Start again in Settings › Network, Recover a network." {
		t.Errorf("it says %q", s)
	}
	waitFor(t, b, "its hub's folder to go", func() bool { _, err := os.Stat(b.hubDirOr()); return os.IsNotExist(err) && b.net.busy == "" })
	b.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the server's copy again", func() bool { return b.st.Network.Recover.Ready || b.st.Network.Problem != "" }, b, w.box)
	if p := b.st.Network.Problem; p != "" {
		t.Errorf("another recovery: %s", p)
	}
}

// kakel dies right after it signed, before the hub has its network: the next
// start goes on as the hub, and shows the new sheet.
func TestARecoverySignedGoesOn(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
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
	a.recoverHubOn(true)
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
	if k := loadHubKept(b.hubDirOr()); !k.On || k.Recover {
		t.Errorf("the network's hub is kept as %+v", k)
	}
}

// The hub still runs, as on a server, and all laptops are lost: the new
// computer reads the network from it, and needs no hub of its own.
func TestRecoverThroughAHubThatStillRuns(t *testing.T) {
	w := loseAll(t)
	w.desk.net.stop()
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the hub's copy", func() bool { return a.st.Network.Recover.On || a.st.Network.Problem != "" }, a, w.box)
	if r := a.st.Network.Recover; r.Through != "the hub at 127.0.0.1" || !r.Ready || r.Port != 0 || a.hub.srv != nil {
		t.Fatalf("it shows %+v: %s", r, a.st.Network.Problem)
	}
	w.signs(t, a, w.box)
	if n := a.st.Network; !n.In || !n.Admin || n.Hub != nil || n.Name != "Home" {
		t.Errorf("recovered, it is shown as %+v", n)
	}
	waitAll(t, "the folder of the hub that isn't needed to go", func() bool { _, err := os.Stat(a.hubDirOr()); return os.IsNotExist(err) }, a, w.box)
	waitAll(t, "the server to follow", func() bool { return sameRoster(a, w.box) }, a, w.box)
	// The old sheet is used up, and a living hub says so.
	b := w.fresh(t)
	b.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the old sheet refused", func() bool { return b.st.Network.Recover.Warn != "" || b.st.Network.Problem != "" }, a, b, w.box)
	if r := b.st.Network.Recover; r.Warn != "A hub answers at 127.0.0.1:"+strconv.Itoa(w.port(t))+", but it can't help: it doesn't know this recovery sheet. There may be a newer one." || r.Ready || r.Through != "" {
		t.Errorf("an old sheet: %+v", r)
	}
}

// An old sheet, and nobody but a server that knows the new one: the server
// gives nothing, and says that the sheet was replaced.
func TestAReplacedSheetIsSaid(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the server's copy", func() bool { r := a.st.Network.Recover; return len(r.From) == 1 && r.From[0].Done }, a, w.box)
	w.signs(t, a, w.box)
	waitAll(t, "the server at the new hub", func() bool { return sameRoster(a, w.box) }, a, w.box)
	a.net.stop()
	a.hubClose()
	b := w.fresh(t)
	b.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	// It lost two hubs in a row, so it may be half a minute until it tries again.
	waitAllFor(t, 2*time.Minute, "the server to say so", func() bool { return b.st.Network.Recover.Warn != "" }, b, w.box)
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
	waitFor(t, desk, "the sheet saved", func() bool { return lastSaid(desk, "Recovery sheet saved").Title != "" })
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

// thiefSigns has the stolen laptop sign a version, which no hub ever saw.
func (w *lostAll) thiefSigns(t *testing.T, edit func(r *network.Roster)) {
	t.Helper()
	was, err := w.l.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	next := was.Next()
	edit(&next)
	sr, _, err := network.Sign(next, w.l.admin)
	if err == nil {
		err = w.l.m.Store.PutRoster(sr)
	}
	if err != nil {
		t.Fatal(err)
	}
	w.l.m.SetHubAt(w.l.addr, []string{net.JoinHostPort("127.0.0.1", strconv.Itoa(was.Relays[0].Hub.Port))})
}

// The thief's copy says that the hub is at a name of theirs. The paper says
// another: that is signed, and the list says so, and what the network says.
func TestTheSheetSignsNoThiefsAddress(t *testing.T) {
	w := loseAll(t)
	w.thiefSigns(t, func(r *network.Roster) {
		// The usual hub: one on a laptop or desktop.
		r.Relays[0].Hub.Hosts, r.Relays[0].Hub.Device = []string{"thief.example"}, w.desk.net.info.Device
	})
	w.die(t)
	w.box.net.stop()
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitFor(t, a, "the hub", func() bool { return a.hub.srv != nil })
	if _, err := w.l.m.AskNewHubs(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, "the thief's copy", func() bool { r := a.st.Network.Recover; return len(r.From) == 1 && r.From[0].Done })
	a.handle(NetworkRecoverGo{})
	waitFor(t, a, "the list", func() bool { return len(a.st.Asks) > 0 })
	q := a.st.Asks[0]
	here := q.row("hub here")
	if want := "It takes the place of the hub on " + a.kakelCalled(w.desk.net.info.Device) + ", at 127.0.0.1, UDP port " + strconv.Itoa(w.port(t)) +
		"."; here.Detail != want || here.Warn != "The network says thief.example, which isn't what your sheet says, so it isn't used."+
		" Did you move the hub there? Then Cancel, and change the address in the sheet that you typed." || !here.Ticked || !here.Fixed || here.Label != "This computer, as the hub" {
		t.Errorf("the list says of the hub here %+v, not %q", here, want)
	}
	a.handle(asIs(q, "", []string{w.l.m.Info.Device, w.desk.net.info.Device}, nil))
	waitFor(t, a, "the network back", func() bool { return a.st.Network.Sheet != nil || a.st.Network.Problem != "" })
	if p := a.st.Network.Problem; p != "" {
		t.Fatal(p)
	}
	if rls := a.net.roster.Relays; len(rls) != 1 || !slices.Equal(rls[0].Hub.Hosts, []string{"127.0.0.1"}) || rls[0].Hub.Port != w.port(t) {
		t.Errorf("the sheet signed the hubs %+v", rls)
	}
	if strings.Contains(a.st.Network.Sheet.Text, "thief.example") {
		t.Errorf("the new sheet says the thief's address:\n%s", a.st.Network.Sheet.Text)
	}
}

// The code and a backup alone: the hub's address comes from the file, and the
// list says that, with the address.
func TestAnAddressFromTheCopyIsSaid(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecoverOpen{Path: w.file})
	waitFor(t, a, "the file", func() bool { return a.st.Network.Recover.File != "" })
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.l.code.String()})
	waitFor(t, a, "its copy", func() bool { return a.st.Network.Recover.Ready && a.hub.srv != nil })
	if r := a.st.Network.Recover; r.Door != "" {
		t.Errorf("it asks to check a door key that nobody typed: %+v", r)
	}
	a.handle(NetworkRecoverGo{})
	waitFor(t, a, "the list", func() bool { return len(a.st.Asks) > 0 })
	if r := a.st.Asks[0].row("hub here"); !strings.Contains(r.Detail, "at 127.0.0.1, UDP port "+strconv.Itoa(w.port(t))+".") ||
		r.Warn != "The address is from the copy of the network, as your sheet says none: check that it is yours." {
		t.Errorf("the list says of the hub here %+v", r)
	}
}

// Each in the list has who let it in and when, also the one that a stolen laptop
// let in.
func TestTheListSaysWhoLetEachIn(t *testing.T) {
	w := loseAll(t)
	keys, err := netmember.NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	line := keys.Line(network.RoleServer)
	w.thiefSigns(t, func(r *network.Roster) { r.Devices = append(r.Devices, line) })
	w.die(t)
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitAll(t, "the hub", func() bool { return a.hub.srv != nil }, a, w.box)
	if _, err := w.l.m.AskNewHubs(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the thief's copy", func() bool {
		r := a.st.Network.Recover
		return len(r.From) == 2 && r.From[0].Done && r.From[1].Done
	}, a, w.box)
	a.handle(NetworkRecoverGo{})
	waitAll(t, "the list", func() bool { return len(a.st.Asks) > 0 }, a, w.box)
	q := a.st.Asks[0]
	laptop := a.kakelCalled(w.l.m.Info.Device)
	for id, want := range map[string]string{
		line.ID:                "Let in by " + laptop + " at ",
		w.box.net.info.Device:  "Let in by " + laptop + " at ",
		w.desk.net.info.Device: "Let in by " + laptop + " at ",
		w.l.m.Info.Device:      "In the network since it was made.",
	} {
		if r := q.row(id); !r.Ticked || !strings.HasPrefix(r.Detail, want) {
			t.Errorf("%s is listed as %+v, not %q", r.Label, r, want)
		}
	}
	if !strings.Contains(q.part().Text, "Untick too what a lost computer let in or added, if you don't know it.") {
		t.Errorf("the list says %q", q.part().Text)
	}
}

// Nobody has come: the page shows the port and the door key as they were typed,
// to check them against the paper.
func TestWhatWasTypedIsShownToCheck(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	w.box.net.stop()
	a := w.fresh(t)
	s, _, _ := network.ReadSheet(w.sheet)
	door := network.DoorKeyLetters(s.Door)
	in := NetworkRecover{Passphrase: recoverPass, Code: w.l.code.String(), Host: "127.0.0.1", Port: strconv.Itoa(s.Port), Door: strings.ToLower(door)}
	a.handle(in)
	waitFor(t, a, "the hub", func() bool { return a.hub.srv != nil })
	if r := a.st.Network.Recover; r.Port != s.Port || r.Door != door || r.Kakels != 0 {
		t.Errorf("it shows port %d, door key %q", r.Port, r.Door)
	}
	a.handle(NetworkRecoverStop{})
	waitFor(t, a, "it to be given up", func() bool { return !a.st.Network.Recover.On && a.st.Network.Busy == "" })
	if want := in; func() bool { want.Passphrase = ""; return a.st.Network.Recover.Fill != want }() {
		t.Errorf("after Cancel the form has %+v", a.st.Network.Recover.Fill)
	}
	// Back from the form, it is empty again.
	a.handle(NetworkRecoverStop{})
	if got := a.st.Network.Recover.Fill; got != (NetworkRecover{}) {
		t.Errorf("after Back the form has %+v", got)
	}
}

// kakel starts while the hub is dead, and doesn't know what the sheet says: the
// page doesn't say that it is right.
func TestAnUnknownSheetIsntSaidToBeRight(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	if !w.desk.net.m.Sheet().Unknown {
		t.Fatal("the desktop knows the sheet")
	}
	b := wokenUp(t, w.desk)
	b.showNetwork()
	if b.st.Network.SheetAge.Right {
		t.Error("the page says that the sheet is right, and kakel doesn't know what it says")
	}
	// For a network with only a relay, what an older kakel's sheet lacks is
	// another thing.
	if s := sheetOldWords(netmember.SheetAge{Unknown: true}, false); s != "kakel doesn't know what your recovery sheet says. "+
		"One from an older kakel lacks the hub's address and fingerprint, which a new computer needs to find your network." {
		t.Errorf("for a network with only a relay: %q", s)
	}
	if s := sheetOldWords(netmember.SheetAge{Old: []network.SheetFact{network.SheetAddress}}, false); s != "Your recovery sheet is old: the hub's address or fingerprint has changed." {
		t.Errorf("for a network with only a relay: %q", s)
	}
}

// A backup is open, and the hub that answers is another network's, or none's:
// the recovery goes on, and says so. One that the user may untick stays only as
// long as they leave it ticked.
func TestABackupGoesOnPastAHubThatCantHelp(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	w.box.net.stop()
	s, _, _ := network.ReadSheet(w.sheet)
	srv, err := relay.NewNetworkServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.StartHub("127.0.0.1:"+strconv.Itoa(s.Port), s.Door); err != nil {
		t.Fatal(err)
	}
	a := w.fresh(t)
	a.handle(NetworkRecoverOpen{Path: w.file})
	waitFor(t, a, "the file", func() bool { return a.st.Network.Recover.File != "" })
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitFor(t, a, "its copy", func() bool { return a.st.Network.Recover.On || a.st.Network.Problem != "" })
	r := a.st.Network.Recover
	if !r.Ready || r.Through != "" || !strings.HasPrefix(r.Warn, "A hub answers at 127.0.0.1:"+strconv.Itoa(s.Port)+", but it can't help: ") {
		t.Fatalf("with a backup open it shows %+v: %s", r, a.st.Network.Problem)
	}
	_ = srv.Close()
	waitFor(t, a, "the hub", func() bool { return a.hub.srv != nil })
	w.signs(t, a)
	w.isBack(t, a)
}

// aliveScene is a list with a hub on a box of its own, and a relay.
func aliveScene(hub, box, rest bool) (lives, other network.Relay, look netmember.SheetLook) {
	lives = network.Relay{Address: "hub", Pin: []byte("a"), Hub: &network.Hub{Device: "box", Port: 5, Hosts: []string{"home.example.net"}}}
	other = network.Relay{Address: "relay.example.net:7443", Pin: []byte("b")}
	return lives, other, netmember.SheetLook{Top: &network.Roster{}, Rows: []netmember.SheetRow{
		{ID: "box", Kind: netmember.SheetKakel, In: true, Keep: box},
		{ID: "hub", Kind: netmember.SheetHub, Hub: lives, In: true, Keep: hub},
		{ID: other.Address, Kind: netmember.SheetHub, Hub: other, In: true, Keep: rest}}}
}

// The hub that still runs is the user's to keep: unticked, this computer takes
// its place, where the list says. It goes by what the list said, whatever runs
// by the time it is signed.
func TestAHubUntickedGivesItsPlace(t *testing.T) {
	lives, other, _ := aliveScene(true, true, true)
	for _, c := range []struct {
		name            string
		hub, box, relay bool
		alive           []network.Relay
		here            bool
	}{
		{"no hub runs", true, true, true, nil, true},
		{"all kept", true, true, true, []network.Relay{lives, other}, false},
		{"another runs", false, true, true, []network.Relay{lives, other}, false},
		{"unticked", false, true, false, []network.Relay{lives, other}, true},
		{"its computer unticked", true, false, false, []network.Relay{lives, other}, true},
		{"the other is silent", false, true, true, []network.Relay{lives}, true},
	} {
		_, _, look := aliveScene(c.hub, c.box, c.relay)
		as := recoverAs{old: lives, alive: c.alive}
		here, old := as.signs(look)
		if here != c.here || here && old != "hub" || !here && old != "" {
			t.Errorf("%s: here %v, in place of %q", c.name, here, old)
		}
	}
}

// The row of each hub and relay that runs says what the sheet signs, whether it
// is ticked or not, and why one has to stay.
func TestTheRowsSayWhatIsSigned(t *testing.T) {
	a := netApp(t)
	lives, other, look := aliveScene(true, true, true)
	as := recoverAs{old: lives, hosts: []string{"home.example.net"}, port: 5, alive: []network.Relay{lives}}
	a.net.recover.sheet = network.Sheet{SheetFacts: network.SheetFacts{Port: 5, Door: []byte("door")}}
	says := func(id string) string {
		for _, r := range a.recoverRows(look, as, time.Now()) {
			if r.ID == id {
				return r.Detail
			}
		}
		return ""
	}
	want := func(what, id, want string) {
		t.Helper()
		if got := says(id); got != want {
			t.Errorf("%s: the row says %q, not %q", what, got, want)
		}
	}
	want("no hub here yet", "hub", "It still runs, and stays. It has to stay ticked now: this computer can't be the hub, as the hub here is still starting. Wait a moment, and click Next again.")
	a.hub.problem = "UDP port 5 is in use by another program."
	want("a port taken", "hub", "It still runs, and stays. It has to stay ticked now: this computer can't be the hub, as UDP port 5 is in use by another program.")
	a.hub.problem = ""
	srv, err := relay.NewNetworkServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	a.hub.srv = srv
	defer func() { a.hub.srv = nil }()
	want("one runs", "hub", "It still runs, and stays. Untick it, and this computer becomes the hub, at home.example.net, UDP port 5.")
	want("a relay that is silent", other.Address, "")
	as.alive = append(as.alive, other)
	want("two run", other.Address, "It still runs, and stays. With none of the 2 that still run ticked, this computer becomes the hub, at home.example.net, UDP port 5.")
	as.state.Holding = [][]byte{lives.Pin}
	const holds = "it didn't hand over the names and all else it keeps. An older kakel does that only once this computer is in the network."
	want("it has the names", "hub", "It still runs, and stays. It has to stay ticked now: "+holds+" You can move the hub to this computer afterwards, in Settings › Network.")
	want("beside one that has the names", other.Address, "It still runs, and stays.")
	as.state.Holding = [][]byte{other.Pin}
	want("a relay has the names", other.Address, "It still runs, and stays. It has to stay ticked now: "+holds+" To be rid of it, add another hub afterwards in Settings › Network, and take this one off then.")
	// Not ticked as the list opens, as another side took it off.
	look.Row("hub").Keep = false
	as.alive, as.state.Holding = []network.Relay{lives}, nil
	want("not ticked", "hub", "It still runs. Tick it, and it stays. Leave it unticked, and this computer becomes the hub, at home.example.net, UDP port 5.")
}

// A network with only a relay, which still runs: the sheet has nothing to start
// a hub with here. Its row says that it has to stay, why, and how to be rid of
// it, and so does the page when it is unticked all the same.
func TestARelayAloneHasToStay(t *testing.T) {
	a := netApp(t)
	_, other, look := aliveScene(false, true, true)
	look.Rows = look.Rows[2:]
	as := recoverAs{alive: []network.Relay{other}}
	as.state.Through, as.state.Living = other, as.alive
	a.net.recover.state, a.net.recover.sheet = as.state, network.Sheet{SheetFacts: network.SheetFacts{Relay: other.Address}}
	const why = "this computer can't be the hub, as your sheet has no UDP port and door key for a hub. " +
		"To be rid of the older hub, add another one afterwards in Settings › Network, and take this one off then"
	if d := a.recoverRows(look, as, time.Now())[0].Detail; d != "It still runs, and stays. It has to stay ticked now: "+why+"." {
		t.Errorf("its row says %q", d)
	}
	look.Rows[0].Keep = false
	logged := logInto(t)
	a.recoverWithKey(nil, look, as, false)
	answer(t, a, "No secrets yet", true)
	waitFor(t, a, "the page to say why", func() bool { return a.net.problem != "" })
	if p := a.net.problem; p != capital(why)+". Nothing was signed. Click Next, and keep one ticked that still runs." || !strings.Contains(logged.String(), p) {
		t.Errorf("unticked, the page says %q", p)
	}
}

// Through a relay that gives no names before this computer is in, the list says
// why, and what to do.
func TestNoNamesAreExplained(t *testing.T) {
	a := netApp(t)
	look := netmember.SheetLook{Top: &network.Roster{}, Rows: []netmember.SheetRow{{ID: network.NewID(), Kind: netmember.SheetKakel, In: true, Keep: true}}}
	var as recoverAs
	if s := a.recoverListWords(look, as); s != "" {
		t.Errorf("with all its records it says %q", s)
	}
	as.state.Nameless = []string{"relay.example.net:7443"}
	if s := a.recoverListWords(look, as); s != "Some computers have no name here. What runs at relay.example.net:7443 gives the names only once this computer is in the network, "+
		"as an older kakel does. Can't you tell which are lost? Then leave all ticked, and remove the lost ones afterwards, when the names are here. Until then they are in the network still." {
		t.Errorf("it says %q", s)
	}
	a.net.gone = map[string]string{look.Rows[0].ID: "box"}
	if s := a.recoverListWords(look, as); s != "" {
		t.Errorf("with every name here it says %q", s)
	}
}

// A recovery signed here, with a hub that may have taken it, waits, and says so
// once. Another is begun over it only when its user gives it up.
func TestASignedRecoveryIsKept(t *testing.T) {
	w := loseAll(t)
	w.desk.net.stop()
	w.box.net.stop()
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitFor(t, a, "the hub's copy", func() bool { return a.st.Network.Recover.Ready })
	// The hub dies as it takes it, and nobody hears its answer.
	defer netmember.LosePushes(func() { _ = w.l.srv.Close() })()
	a.handle(NetworkRecoverGo{})
	waitFor(t, a, "the list", func() bool { return len(a.st.Asks) > 0 })
	a.handle(asIs(a.st.Asks[0], "", []string{w.l.m.Info.Device, w.desk.net.info.Device}, nil))
	waitAllFor(t, time.Minute, "that the answer was lost", func() bool { return a.st.Network.Problem != "" }, a)
	if p := a.st.Network.Problem; p != "It isn't known whether the hub took the recovery, as its answer was lost. Click Next to ask it again." {
		t.Errorf("it says %q", p)
	}
	item := a.net.recover.item
	before := a.st.Network.Problems
	a.handle(NetworkRecoverGo{})
	waitAllFor(t, time.Minute, "that the hub is silent", func() bool { return a.st.Network.Problems > before }, a)
	if p := a.st.Network.Problem; !strings.HasPrefix(p, "The recovery was signed, and it isn't known whether it was taken: ") ||
		!strings.HasSuffix(p, " doesn't answer. What was signed is kept, with your new recovery sheet. Click Next to ask again.") {
		t.Errorf("it says %q", p)
	}
	if _, err := a.secrets.Secret(item); err != nil {
		t.Errorf("the admin key made for it is gone: %v", err)
	}
	a.handle(NetworkRecoverStop{})
	waitAllFor(t, time.Minute, "that it is asked by itself", func() bool { return strings.Contains(a.st.Network.Problem, "kakel goes on by itself to ask again") }, a)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitFor(t, a, "the question", func() bool {
		if a.net.busy == "" && len(a.st.Asks) == 0 {
			a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
		}
		return len(a.st.Asks) > 0
	})
	q := a.st.Asks[0]
	if q.Title != "Give up the recovery that was signed?" || !q.Danger {
		t.Errorf("it asks %+v", q)
	}
	a.handle(AskAnswered{ID: q.ID, Yes: false})
	if netmember.HowRescue(a.networkAt) != netmember.RescueSigned {
		t.Fatal("a no gave it up")
	}
	waitFor(t, a, "the question again", func() bool {
		if a.net.busy == "" && len(a.st.Asks) == 0 {
			a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
		}
		return len(a.st.Asks) > 0
	})
	waitFor(t, a, "nothing under way", func() bool { return a.net.busy == "" })
	a.handle(AskAnswered{ID: a.st.Asks[0].ID, Yes: true})
	waitFor(t, a, "the new recovery", func() bool { return a.st.Network.Recover.On })
	if netmember.HowRescue(a.networkAt) != netmember.RescueNone {
		t.Error("given up, it is there still")
	}
}

// hubGoesSilent has a recover through the hub that still runs, which stops then,
// with nobody else left. The hub here has its port once it is gone, as on another
// computer.
func (w *lostAll) hubGoesSilent(t *testing.T) *app {
	t.Helper()
	w.desk.net.stop()
	w.box.net.stop()
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitFor(t, a, "the hub's copy", func() bool { return a.st.Network.Recover.Ready })
	_ = w.l.srv.Close()
	return a
}

// list has a go on to the list of who stays, or a question before it.
func list(t *testing.T, a *app) Ask {
	t.Helper()
	a.handle(NetworkRecoverGo{})
	waitAllFor(t, time.Minute, "the list", func() bool { return len(a.st.Asks) > 0 || a.st.Network.Problem != "" }, a)
	if len(a.st.Asks) == 0 {
		t.Fatalf("no list: %s", a.st.Network.Problem)
	}
	return a.st.Asks[0]
}

// The hub that gave the network stops before the list is made. Nobody knows
// whether it stays, so kakel asks, and signs nothing. Once its user says that it
// is gone for good, the list says that this computer takes its place, and that is
// what the sheet signs.
func TestAHubThatStopsIsAskedAbout(t *testing.T) {
	w := loseAll(t)
	a := w.hubGoesSilent(t)
	logged := logInto(t)
	for range 2 {
		q := list(t, a)
		if q.Title != "Your hub doesn't answer" || !slices.Equal(q.Choose, []string{"Try again", "It is gone for good"}) || !q.FirstIsSafe || q.No != "Cancel" {
			t.Fatalf("it asks %+v", q)
		}
		if want := "The hub at 127.0.0.1 doesn't answer now. The network was read there before. Nothing has changed.\n\nOff, or cut off from the network? Turn it on, and try again.\n\n" +
			"Lost or broken, so that it won't run again? Then this computer becomes the hub, and you see who is in the network before anything is signed."; q.Text != want {
			t.Errorf("it says %q", q.Text)
		}
		if !strings.Contains(logged.String(), "The hub at 127.0.0.1 doesn't answer now") {
			t.Error("that isn't logged")
		}
		a.handle(AskAnswered{ID: q.ID, Yes: false})
	}
	// Try again asks the hub again.
	q := list(t, a)
	a.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"Try again"}})
	waitAllFor(t, time.Minute, "it to ask again", func() bool { return len(a.st.Asks) > 0 && a.st.Asks[0].ID != q.ID }, a)
	q = a.st.Asks[0]
	if q.Title != "Your hub doesn't answer" {
		t.Fatalf("tried again, it asks %+v", q)
	}
	a.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"It is gone for good"}})
	waitAllFor(t, time.Minute, "the list", func() bool { return len(a.st.Asks) > 0 && a.st.Asks[0].ID != q.ID }, a)
	q = a.st.Asks[0]
	here := q.row("hub here")
	if q.Title != "Who stays in Home?" || !strings.HasPrefix(here.Detail, "It takes the place of the hub") || !here.Ticked {
		t.Fatalf("after it the list is %q, and says of this computer %+v", q.Title, here)
	}
	if slices.ContainsFunc(q.part().Rows, func(r AskRow) bool { return strings.Contains(r.Detail, "still runs") }) {
		t.Errorf("the list says that something runs: %+v", q.part().Rows)
	}
	a.handle(asIs(q, "", []string{w.l.m.Info.Device, w.desk.net.info.Device}, nil))
	waitAllFor(t, time.Minute, "the network", func() bool { return a.st.Network.Sheet != nil || a.st.Network.Problem != "" }, a)
	if p := a.st.Network.Problem; p != "" {
		t.Fatalf("it wasn't recovered: %s", p)
	}
	w.isBack(t, a)
}

// The hub stops while its user reads the list, which says that it stays. This
// computer doesn't take its place in silence: nothing is signed, and the page
// says what to do.
func TestAHubThatStopsAfterTheListIsntReplaced(t *testing.T) {
	w := loseAll(t)
	w.desk.net.stop()
	w.box.net.stop()
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitFor(t, a, "the hub's copy", func() bool { return a.st.Network.Recover.Ready })
	q := list(t, a)
	if r := q.row(w.l.addr); !r.Ticked || !strings.HasPrefix(r.Detail, "It still runs, and stays.") {
		t.Fatalf("the hub is listed as %+v", r)
	}
	_ = w.l.srv.Close()
	waitAllFor(t, time.Minute, "the hub here", func() bool {
		if a.hub.srv == nil && a.net.busy == "" {
			a.recoverHub()
		}
		return a.hub.srv != nil
	}, a)
	a.handle(asIs(q, "", nil, nil))
	waitAllFor(t, time.Minute, "that it wasn't signed", func() bool { return a.st.Network.Sheet != nil || a.st.Network.Problem != "" }, a)
	if a.net.m != nil || netmember.HowRescue(a.networkAt) != netmember.RescueUnsigned {
		t.Fatal("the list said that the hub stays, and something else was signed")
	}
	if p := a.st.Network.Problem; !strings.HasSuffix(p, ". Nothing changed. Click Next to see who is in the network, and sign again.") {
		t.Errorf("it says %q", p)
	}
	if q := list(t, a); q.Title != "Your hub doesn't answer" {
		t.Errorf("after that it asks %+v", q)
	}
}

// A hub of an older kakel keeps the names until this computer is in. Unticked all
// the same, its user is told what is lost, and goes back to the list as they left
// it, or leaves it out.
func TestLeavingOutTheNamesIsAsked(t *testing.T) {
	a := netApp(t)
	lives, _, look := aliveScene(false, true, true)
	r := &netmember.Rescue{}
	a.net.recover.r, a.net.info.Name = r, "Home"
	as := recoverAs{alive: []network.Relay{lives}, hosts: []string{"home.example.net"}, port: 5}
	as.state.Holding = [][]byte{lives.Pin}
	a.recoverLeaves(r, look, as)
	q := a.st.Asks[0]
	if q.Title != "Leave it out now?" || !q.Danger || q.No != "Go back to the list" || !strings.Contains(q.Text, "what only it had is lost") ||
		!strings.HasSuffix(q.Text, "\n\nThis computer becomes the hub then, at home.example.net, UDP port 5.") {
		t.Errorf("it asks %+v", q)
	}
	a.handle(AskAnswered{ID: q.ID})
	q = a.st.Asks[0]
	if r := q.row("hub"); q.Title != "Who stays in Home?" || r.Ticked || !strings.Contains(r.Detail, "Tick it now: it didn't hand over the names") {
		t.Errorf("back at the list it is %+v", r)
	}
	a.net.recover.r = nil
}

// silentHub listens where the sheet says a hub is, and never answers. A hub that
// is asked waits for it as long as it has.
func silentHub(t *testing.T, port int) {
	t.Helper()
	l, err := net.ListenPacket("udp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
}

// Cancel works while kakel looks for the network, and while it reads who is in
// it: at once, with nothing left, and with what was typed in the form still.
func TestALookIsCancelled(t *testing.T) {
	w := loseAll(t)
	gone := func(a *app, what string, began time.Time) {
		t.Helper()
		if took := time.Since(began); took > 3*time.Second {
			t.Errorf("%s: Cancel took %v", what, took)
		}
		if n := a.st.Network; n.Problem != "" || n.Recover.On || n.Recover.Stops || netmember.Rescuing(a.networkAt) || a.hub.srv != nil {
			t.Errorf("%s: after Cancel it shows %+v, %q", what, n.Recover, n.Problem)
		}
	}
	w.desk.net.stop()
	w.box.net.stop()
	a := w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitFor(t, a, "the hub's copy", func() bool { return a.st.Network.Recover.Ready })
	_ = w.l.srv.Close()
	silentHub(t, w.port(t))
	a.handle(NetworkRecoverGo{})
	waitFor(t, a, "it to read", func() bool { return a.st.Network.Recover.Stops })
	began := time.Now()
	a.handle(NetworkRecoverStop{})
	waitFor(t, a, "it to stop", func() bool { return a.st.Network.Busy == "" })
	gone(a, "reading who is in the network", began)
	if f := a.st.Network.Recover.Fill; f.Code != w.sheet {
		t.Errorf("the form has %+v", f)
	}

	b := w.fresh(t)
	b.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	// Its secrets are made first, with the passphrase typed.
	waitFor(t, b, "it to look", func() bool {
		b.showNetwork()
		n := b.st.Network
		return n.Recover.Stops && n.Busy == "Looking for your network…" || n.Problem != ""
	})
	if p := b.st.Network.Problem; p != "" {
		t.Fatalf("it doesn't look: %s", p)
	}
	began = time.Now()
	b.handle(NetworkRecoverStop{})
	waitFor(t, b, "it to stop", func() bool { return b.st.Network.Busy == "" })
	gone(b, "looking for the network", began)
	if _, err := os.Stat(b.hubDirOr()); !os.IsNotExist(err) {
		t.Errorf("cancelled, its hub's folder is left: %v", err)
	}
	if b.net.recover.r != nil {
		t.Error("cancelled, the recovery goes on")
	}
}

// One recovered before, and its folder couldn't be put in its place: the question
// says that it worked, and not that a hub is asked.
func TestARecoveryThatWorkedIsSaidSo(t *testing.T) {
	a := netApp(t)
	a.recoverKeptAsk(NetworkRecover{}, netmember.RescueTaken)
	if q := a.st.Asks[0]; !strings.Contains(q.Text, "and that worked") || strings.Contains(q.Text, "asks the hub") || !q.Danger {
		t.Errorf("it asks %+v", q)
	}
}

// Computers that another side of the network removed aren't ticked, and the row
// says who did that, and what to do. So does that of what came through one.
func TestARemovedComputerIsListedAsSuch(t *testing.T) {
	a := netApp(t)
	a.net.recover.r = &netmember.Rescue{}
	defer func() { a.net.recover.r = nil }()
	a.net.gone = map[string]string{"thief": "old laptop", "new": "stranger", "box": "box"}
	by := netmember.SheetBy{Known: true, Line: []string{"box"}}
	look := netmember.SheetLook{Top: &network.Roster{}, Parted: true, Rows: []netmember.SheetRow{
		{ID: "box", Kind: netmember.SheetKakel, In: true, Keep: true},
		{ID: "thief", Kind: netmember.SheetKakel, In: true, Off: by, Doubt: "thief"},
		{ID: "new", Kind: netmember.SheetKakel, In: true, Doubt: "thief", LetIn: netmember.SheetBy{Known: true, Line: []string{"thief"}}}}}
	rows := a.sheetRows(look, "", time.Now())
	if rows[0].ID != "thief" || rows[0].Head != "Look at these first" || rows[1].ID != "new" {
		t.Errorf("they don't come first: %+v", rows)
	}
	if rows[0].Ticked || rows[0].Warn != "On the other side of the network it was removed by box. So it isn't ticked: tick it only if you still have it." {
		t.Errorf("the removed one is listed as %+v", rows[0])
	}
	if rows[1].Ticked || rows[1].Detail != "Let in by old laptop, nobody knows when." || rows[1].Warn != "It came or was changed through old laptop, which the other side of the network removed. So it isn't ticked: tick it only if you know it." {
		t.Errorf("what came through it is listed as %+v", rows[1])
	}
	if s := a.sheetListWords(look, ""); !strings.Contains(s, "went two ways, and this list is for both sides. One of them may be the work of a computer that was removed or stolen, so look at who removed whom.") {
		t.Errorf("over the list it says %q", s)
	}
}

// This computer is the hub after the recovery, and its folder can't be put in
// its place, as while another program has a file of it open. Its user clicks
// Cancel, or Next. Once the folder is free kakel ends the recovery by itself, as
// it says: the hub here serves the network then, and the server that is left
// comes to it.
func TestAHubWhoseFolderWasHeldServesAfterCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the folder is held by its rights, which Windows doesn't have")
	}
	for _, then := range []string{"next", "cancel", "cancel and restart"} {
		t.Run(then, func(t *testing.T) {
			w := loseAll(t)
			w.die(t)
			a := w.fresh(t)
			a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
			waitAll(t, "the server's copy", func() bool { r := a.st.Network.Recover; return len(r.From) == 1 && r.From[0].Done }, a, w.box)
			// In the way of the folder: something that can't be removed.
			to := filepath.Join(filepath.Dir(a.net.recover.r.Member().Dir), w.l.m.Info.Network)
			stuck := filepath.Join(to, "held")
			if err := os.MkdirAll(stuck, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(stuck, "open"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(stuck, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })
			a.handle(NetworkRecoverGo{})
			waitAll(t, "the list", func() bool { return len(a.st.Asks) > 0 }, a, w.box)
			a.handle(asIs(a.st.Asks[0], "", []string{w.l.m.Info.Device, w.desk.net.info.Device}, nil))
			waitAll(t, "that the folder is held", func() bool { return a.st.Network.Problem != "" }, a, w.box)
			if p := a.st.Network.Problem; !strings.Contains(p, "What was signed is kept") {
				t.Fatalf("it says %q", p)
			}
			if netmember.HowRescue(a.networkAt) != netmember.RescueTaken {
				t.Fatal("it isn't taken for one that stands")
			}
			free := func() {
				if err := os.Chmod(stuck, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			switch then {
			case "next":
				free()
				a.handle(NetworkRecoverGo{})
			case "cancel", "cancel and restart":
				a.handle(NetworkRecoverStop{})
				waitAll(t, "that kakel goes on by itself", func() bool { return strings.Contains(a.st.Network.Problem, "kakel goes on by itself") }, a, w.box)
				if then == "cancel and restart" {
					a.hubClose()
					free()
					a = wokenUp(t, a)
					t.Cleanup(a.hubClose)
				} else {
					free()
				}
			}
			waitAll(t, "the network back", func() bool { return a.st.Network.Sheet != nil }, a, w.box)
			t.Logf("said: %q", lastSaid(a, "Home is recovered").Body)
			if !a.hub.srv.Owned() {
				t.Error("the hub here has no network: it turns every computer away")
			}
			waitAll(t, "the server at the new hub", func() bool {
				a.showNetwork()
				w.box.showNetwork()
				return sameRoster(a, w.box) && a.st.Network.Reached && w.box.st.Network.Reached
			}, a, w.box)
			if then != "cancel and restart" {
				// There the secrets are locked still.
				w.isBack(t, a)
			}
		})
	}
}

// A home's name with å, ä or ö is taken as the Address step takes it: in the field
// for it, also with the port behind, and on the sheet's line.
func TestRecoverTakesAHomesNameWithOtherLetters(t *testing.T) {
	code, err := network.NewRecoveryCode()
	must(t, err)
	const name, ascii = "hemma.björkås.example", "hemma.xn--bjrks-pra0j.example"
	whole := func(line string) string {
		return "Network: Åsas nät\n" + line + "\nUDP port: 24873\nDoor key: ABCD-EFGH-JKLM-NPQR\nRecovery code: " + code.String()
	}
	for what, in := range map[string]NetworkRecover{
		"the field":           {Code: code.String(), Host: " " + name + " ", Port: "24873", Door: "ABCD-EFGH-JKLM-NPQR"},
		"the field with port": {Code: code.String(), Host: name + ":24873", Door: "ABCD-EFGH-JKLM-NPQR"},
		"the sheet":           {Code: whole("Hub address: " + name)},
		"a name of two":       {Code: whole("hub address: " + name + ", home.example.net\r")},
		"an older sheet":      {Code: "Your home: " + name + ", UDP port 24873\nRecovery code: " + code.String(), Door: "ABCD-EFGH-JKLM-NPQR"},
	} {
		s, err := recoverSheet(in)
		if err != nil || len(s.Hosts) == 0 || s.Hosts[0] != ascii || s.Port != 24873 {
			t.Errorf("%s: %v, port %d, %v", what, s.Hosts, s.Port, err)
		}
	}
	if says, lacks := SheetReads(whole("Hub address: " + name)); lacks || says != "The sheet of Åsas nät. Its hub was at "+name+", UDP port 24873." {
		t.Errorf("the form says %q", says)
	}
	if _, err := recoverSheet(NetworkRecover{Passphrase: recoverPass, Code: code.String(), Host: "hemma björkås"}); err == nil {
		t.Error("what is no name is taken")
	}
}

// handsHalf has a take the sheet, and the server that is left hand it its copy as far
// as the list of who is in the network. What it returns hands the rest over: the names.
func (w *lostAll) handsHalf(t *testing.T) (a *app, rest func()) {
	t.Helper()
	w.box.net.stop()
	whole, err := w.box.net.m.RecoveryCopy()
	must(t, err)
	parts := relay.CopyInParts(whole)
	if len(parts) < 2 {
		t.Fatal("the copy comes in one part")
	}
	a = w.fresh(t)
	a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
	waitFor(t, a, "the recovery to wait", func() bool { return a.net.recover.r != nil && a.net.busy == "" })
	hands := func(p relay.HubCopy) {
		t.Helper()
		_, err := a.net.recover.r.Gathering().Copy(t.Context(), w.box.net.m.Keys.Device.Public().(ed25519.PublicKey), p)
		must(t, err)
	}
	hands(parts[0])
	waitFor(t, a, "Next", func() bool { return a.st.Network.Recover.Ready })
	return a, func() {
		for _, p := range parts[1:] {
			hands(p)
		}
	}
}

// named checks the names in the list of who stays.
func (w *lostAll) named(t *testing.T, q Ask) {
	t.Helper()
	for id, name := range map[string]string{w.l.m.Info.Device: "laptop", w.desk.net.info.Device: w.desk.net.info.DeviceName, w.box.net.info.Device: w.box.net.info.DeviceName} {
		if r := q.row(id); !strings.HasPrefix(r.Label, name) {
			t.Errorf("%s is listed as %+v", name, r)
		}
	}
}

// A copy brings the list of who is in the network first, and what they are called after
// that. Next, clicked in between, waits for the names.
func TestTheListWaitsForTheNames(t *testing.T) {
	w := loseAll(t)
	w.die(t)
	a, rest := w.handsHalf(t)
	a.handle(NetworkRecoverGo{})
	end := time.Now().Add(2 * time.Second)
	waitFor(t, a, "a moment", func() bool { return time.Now().After(end) || len(a.st.Asks) > 0 })
	if len(a.st.Asks) > 0 {
		t.Errorf("without the names it lists %+v", a.st.Asks[0].part().Rows)
	}
	rest()
	waitAllFor(t, time.Minute, "the list", func() bool { return len(a.st.Asks) > 0 }, a)
	w.named(t, a.st.Asks[0])
}

// A server that stops halfway holds the list up no longer than a moment. The names that
// come after all are filled in, and what was unticked stays so.
func TestTheListIsNamedLater(t *testing.T) {
	was := netmember.SettleQuiet(50 * time.Millisecond)
	t.Cleanup(func() { netmember.SettleQuiet(was) })
	w := loseAll(t)
	w.die(t)
	a, rest := w.handsHalf(t)
	q, lost := list(t, a), w.desk.net.info.Device
	if r := q.row(lost); !strings.HasPrefix(r.Label, "kakel ") || !r.Ticked {
		t.Fatalf("before its name is here it is listed as %+v", r)
	}
	ticked := []string{}
	for _, r := range q.part().Rows {
		if r.Ticked && r.ID != lost {
			ticked = append(ticked, r.ID)
		}
	}
	a.handle(AskAnswered{ID: q.ID, Ticking: true, Rows: ticked})
	rest()
	waitFor(t, a, "the names", func() bool { return strings.HasPrefix(a.st.Asks[0].row(lost).Label, w.desk.net.info.DeviceName) })
	now := a.st.Asks[0]
	w.named(t, now)
	if now.ID != q.ID || now.row(lost).Ticked || !now.row(w.l.m.Info.Device).Ticked {
		t.Errorf("named, it lists %+v", now.part().Rows)
	}
}

// A sheet or backup saved in the home folder, as with no dialog to ask where,
// says where it went and to move it off this computer, the one it is there for
// when it is lost. One saved where the user chose says where.
func TestASheetSavedWithNoDialogSaysToMoveIt(t *testing.T) {
	home := savedWhere("/home/robin/kakel backup Home.kakelbackup", true)
	if !strings.Contains(home, "your home folder: /home/robin/kakel backup Home.kakelbackup.") || !strings.Contains(home, "USB stick") {
		t.Errorf("saved with no dialog: %q", home)
	}
	if keepAway(true) != "" || keepAway(false) == "" {
		t.Error("the backup says twice, or never, to keep it elsewhere")
	}
	if got := savedWhere("/media/stick/sheet.txt", false); got != "It is in /media/stick/sheet.txt." {
		t.Errorf("saved where chosen: %q", got)
	}
}
