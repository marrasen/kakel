package netmember

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

type pubKey = ed25519.PublicKey

// lostHome is a network that lost every laptop and desktop, and its hub: only
// the box, a server, is left. shared is a machine the laptop shared.
type lostHome struct {
	*hubHome
	box    *Member
	shared string
	// sheet is what the paper says.
	sheet network.Sheet
}

func newLostHome(t *testing.T) *lostHome {
	t.Helper()
	h := &lostHome{hubHome: newHubHome(t), shared: network.NewID()}
	h.box = join(t, h.laptop, h.admin, network.RoleServer, "box")
	h.box.SetHubAt(h.oldAddr(), h.old.at)
	share(t, h.laptop, h.shared, "picard")
	h.syncAll()
	syncOK(t, h.box)
	facts, err := h.laptop.SheetFacts()
	if err != nil {
		t.Fatal(err)
	}
	facts.Hosts = []string{"127.0.0.1"}
	if h.sheet, _, err = network.ReadSheet(network.Sheet{SheetFacts: facts, Code: h.code}.Text()); err != nil {
		t.Fatal(err)
	}
	return h
}

// rescue starts a recovery with code on a new computer.
func rescue(t *testing.T, code network.RecoveryCode) *Rescue {
	t.Helper()
	r, err := NewRescue(t.TempDir(), "fresh", code, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Stop() })
	return r
}

// rescueHub starts the hub of r in the old one's place.
func (h *lostHome) rescueHub(r *Rescue) *ownHub {
	h.t.Helper()
	_ = h.old.srv.Close()
	srv, err := relay.NewNetworkServer(h.t.TempDir())
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = srv.Close() })
	if err := srv.Gather(r.Gathering()); err != nil {
		h.t.Fatal(err)
	}
	if _, err := srv.StartHub(h.old.at[0], h.sheet.Door); err != nil {
		h.t.Fatal(err)
	}
	return &ownHub{t: h.t, srv: srv}
}

// signs has the user of r keep all but who, and sign with o as the hub.
func (h *lostHome) signs(r *Rescue, o *ownHub, who ...*Member) *Member {
	h.t.Helper()
	m, err := h.trySign(r, o, who...)
	if err != nil {
		h.t.Fatal(err)
	}
	o.m = m
	o.found(h.old.at[0])
	return m
}

func (h *lostHome) trySign(r *Rescue, o *ownHub, who ...*Member) (*Member, error) {
	h.t.Helper()
	old, ok := r.Old(h.sheet.SheetFacts)
	if !ok {
		h.t.Fatal("the copy names no hub")
	}
	look, err := r.Look(ctxOf(h.t), old.Address)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, m := range who {
		look.Drop(m.Info.Device)
	}
	o.m = &Member{Info: Info{Device: r.Member().Info.Device}}
	m, _, err := r.Sign(ctxOf(h.t), RescueSign{Look: look, Admin: adminKey(h.t), Old: old.Address, Hub: o.entry(h.sheet.Port), Door: h.sheet.Door})
	return m, err
}

// isBack checks the network that fresh took back.
func (h *lostHome) isBack(fresh *Member, gone ...*Member) {
	h.t.Helper()
	r := roster(h.t, fresh)
	if d, ok := r.Device(fresh.Info.Device); !ok || d.Role != network.RoleAdmin {
		h.t.Fatal("the new computer isn't in the network as a desktop")
	}
	for _, m := range gone {
		if _, in := r.Device(m.Info.Device); in {
			h.t.Errorf("%s is in the network still", m.Info.DeviceName)
		}
	}
	if fresh.Info.Name != "Home" || fresh.Info.Recovering {
		h.t.Errorf("the network is called %q, and recovering is %v", fresh.Info.Name, fresh.Info.Recovering)
	}
	if n, _ := nameOf(h.t, fresh, h.shared); n != "picard" {
		h.t.Errorf("the shared machine is called %q", n)
	}
	code, ok := fresh.NewCode()
	if !ok || code == h.code || !r.IsRecoveryKey(code.AdminKey().Public().(pubKey)) {
		h.t.Error("there is no new recovery code to show")
	}
	if !fresh.CanRecover() {
		h.t.Error("the new computer doesn't keep what the next recovery needs")
	}
	if found, err := Find(filepath.Dir(filepath.Dir(fresh.Dir))); err != nil || found == nil || found.Info.Device != fresh.Info.Device {
		h.t.Errorf("after a restart this computer is in no network: %v", err)
	}
}

// Every laptop and desktop is lost, and the hub, and a server is left: the
// sheet alone brings the network back, with the server in it.
func TestRecoverFromAServerThatIsLeft(t *testing.T) {
	h := newLostHome(t)
	r := rescue(t, h.sheet.Code)
	o := h.rescueHub(r)
	if _, err := r.Look(ctxOf(t), ""); !errors.Is(err, ErrNothingYet) {
		t.Fatalf("a list of nothing: %v", err)
	}
	if asksNew(t, h.box) {
		t.Fatal("the box took something from a hub that has nothing")
	}
	st := r.State()
	if !st.Found || st.Name != "Home" || len(st.From) != 1 || st.From[0].Name != "box" || !st.From[0].Whole || st.Closed != 0 || st.Records == 0 {
		t.Fatalf("after the box called: %+v", st)
	}
	// It calls again meanwhile, and sends nothing twice.
	asksNew(t, h.box)
	if again := r.State(); again.From[0].Records != st.From[0].Records {
		t.Errorf("the same copy came twice: %+v", again)
	}
	fresh := h.signs(r, o, h.laptop, h.desktop)
	h.isBack(fresh, h.laptop, h.desktop)
	if len(roster(t, fresh).Relays) != 1 {
		t.Error("the dead hub is in the network still")
	}

	// The box follows with no question, though nobody else answers.
	if !asksNew(t, h.box) {
		t.Fatal("the box didn't take the recovered network")
	}
	syncOK(t, h.box)
	if n, _ := nameOf(t, h.box, h.shared); n != "picard" {
		t.Errorf("on the box the machine is called %q", n)
	}
	if !h.box.CanRecover() {
		t.Error("the box doesn't keep what the next recovery needs")
	}
	if !bytes.Equal(roster(t, h.box).Hash(), roster(t, fresh).Hash()) {
		t.Error("the box and the new computer are apart")
	}
	// The lost laptop can't come in again.
	h.laptop.SetHubAt(roster(t, h.laptop).Relays[0].Address, h.old.at)
	if _, err := h.laptop.AskNewHubs(ctxOf(t)); err == nil && !h.laptop.Removed() {
		t.Error("the lost laptop is in still")
	}
}

// With nobody left at all, the backup file alone does.
func TestRecoverFromABackupFile(t *testing.T) {
	h := newLostHome(t)
	if _, _, ok := h.laptop.LastBackup(); ok {
		t.Error("a backup is said to be made")
	}
	file, err := h.laptop.Backup()
	if err == nil {
		err = h.laptop.BackupSaved()
	}
	if err != nil {
		t.Fatal(err)
	}
	if made, old, ok := h.laptop.LastBackup(); !ok || old || time.Since(made.At) > time.Minute {
		t.Errorf("the last backup: %+v %v %v", made, old, ok)
	}
	r := rescue(t, h.sheet.Code)
	if err := r.TakeFile(file); err != nil {
		t.Fatal(err)
	}
	if st := r.State(); !st.Found || len(st.From) != 1 || !st.From[0].File || time.Since(st.From[0].Made) > time.Minute || st.Name != "Home" {
		t.Fatalf("after the file: %+v", st)
	}
	o := h.rescueHub(r)
	fresh := h.signs(r, o, h.laptop, h.desktop, h.box)
	h.isBack(fresh, h.laptop, h.desktop, h.box)
	// The old file opens with the old sheet only.
	code, _ := fresh.NewCode()
	if err := rescue(t, code).TakeFile(file); !errors.Is(err, ErrNotMySheet) {
		t.Errorf("the old file with the new sheet: %v", err)
	}
}

// A backup of before, and a server that went on after it: what the server
// knows counts, whichever comes first.
func TestAnOldBackupGivesWayToAKakel(t *testing.T) {
	for _, fileFirst := range []bool{true, false} {
		h := newLostHome(t)
		file, err := h.laptop.Backup()
		if err != nil {
			t.Fatal(err)
		}
		share(t, h.laptop, h.shared, "riker")
		other := network.NewID()
		share(t, h.laptop, other, "troi")
		syncOK(t, h.laptop)
		removeOK(t, h.laptop, h.desktop, h.admin)
		syncOK(t, h.box)
		r := rescue(t, h.sheet.Code)
		o := h.rescueHub(r)
		if !fileFirst {
			asksNew(t, h.box)
		}
		if err := r.TakeFile(file); err != nil {
			t.Fatal(err)
		}
		if fileFirst {
			asksNew(t, h.box)
		}
		fresh := h.signs(r, o, h.laptop)
		if _, in := roster(t, fresh).Device(h.desktop.Info.Device); in {
			t.Errorf("file first %v: the desktop, removed since the backup, is in again", fileFirst)
		}
		for id, want := range map[string]string{h.shared: "riker", other: "troi"} {
			if n, _ := nameOf(t, fresh, id); n != want {
				t.Errorf("file first %v: a machine is called %q, want %q", fileFirst, n, want)
			}
		}
	}
}

// Two that are left hold different copies, changed apart while neither heard of
// the other: the later edit counts, whoever calls first, and both follow.
func TestRecoverFromTwoDifferentCopies(t *testing.T) {
	for _, boxFirst := range []bool{true, false} {
		h := newLostHome(t)
		// The hub is dead already as they edit. The desktop saved three times,
		// the laptop once, after it.
		_ = h.old.srv.Close()
		for _, n := range []string{"a", "b", "c"} {
			share(t, h.desktop, h.shared, n)
		}
		time.Sleep(5 * time.Millisecond)
		share(t, h.laptop, h.shared, "last")
		only := network.NewID()
		share(t, h.desktop, only, "only here")
		r := rescue(t, h.sheet.Code)
		o := h.rescueHub(r)
		order := []*Member{h.laptop, h.desktop, h.box}
		if !boxFirst {
			slices.Reverse(order)
		}
		for _, m := range order {
			asksNew(t, m)
		}
		if st := r.State(); len(st.From) != 3 {
			t.Fatalf("%d gave a copy", len(st.From))
		}
		fresh := h.signs(r, o)
		for _, m := range order {
			asksNew(t, m)
			syncOK(t, m)
		}
		syncOK(t, fresh)
		for _, m := range append(order, fresh) {
			syncOK(t, m)
			if n, _ := nameOf(t, m, h.shared); n != "last" {
				t.Errorf("box first %v: on %s the machine is called %q", boxFirst, m.Info.DeviceName, n)
			}
			if n, _ := nameOf(t, m, only); n != "only here" {
				t.Errorf("box first %v: on %s the other machine is called %q", boxFirst, m.Info.DeviceName, n)
			}
		}
	}
}

// Two sides of a network that went two ways: the list says so, and what the
// sheet signs brings both together.
func TestRecoverFromASplit(t *testing.T) {
	h := newLostHome(t)
	was := roster(t, h.laptop)
	_ = h.old.srv.Close()
	sign := func(m *Member, admin ed25519.PrivateKey, edit func(r *network.Roster)) {
		next := was.Next()
		edit(&next)
		sr, _, err := network.Sign(next, admin)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Store.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
	}
	sign(h.laptop, h.admin, func(r *network.Roster) { r.PhoneNames = true })
	sign(h.desktop, h.admin2, func(r *network.Roster) { r.Drop(h.box.Info.Device) })
	r := rescue(t, h.sheet.Code)
	o := h.rescueHub(r)
	asksNew(t, h.laptop)
	asksNew(t, h.desktop)
	old, _ := r.Old(h.sheet.SheetFacts)
	look, err := r.Look(ctxOf(t), old.Address)
	if err != nil || !look.Parted {
		t.Fatalf("the list doesn't say that the network went two ways: %v", err)
	}
	fresh := h.signs(r, o)
	// A side that signed something since waits an hour for the hub that is
	// gone, as that may know that the sheet was replaced.
	for _, m := range []*Member{h.laptop, h.desktop} {
		var wait *forkWaitsError
		if _, err := m.AskNewHubs(ctxOf(t)); !errors.As(err, &wait) {
			t.Errorf("%s didn't wait for the hub that is gone: %v", m.Info.DeviceName, err)
		}
	}
	later := time.Now().Add(ForkWaitLong + time.Minute)
	defer SetNow(func() time.Time { return later })()
	for _, m := range []*Member{h.laptop, h.desktop, h.box} {
		asksNew(t, m)
		if !bytes.Equal(roster(t, m).Hash(), roster(t, fresh).Hash()) {
			t.Errorf("%s stays apart", m.Info.DeviceName)
		}
	}
}

// handsOver gives r the copy c as by's kakel does, and returns how many parts
// were taken.
func handsOver(t *testing.T, r *Rescue, by *Member, c network.Copy) (n int, err error) {
	t.Helper()
	for _, p := range relay.CopyInParts(c) {
		took, err := r.takePart(ctxOf(t), by.Keys.Device.Public().(pubKey), p)
		if err != nil || took.Have {
			return n, err
		}
		n++
	}
	return n, nil
}

// Nobody without the code gets anything from a kept copy, and none but a kakel
// of the network is heard.
func TestAStrangersCopyIsRefused(t *testing.T) {
	h, other := newLostHome(t), newLostHome(t)
	r := rescue(t, h.sheet.Code)
	whole, err := h.box.RecoveryCopy()
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := other.box.RecoveryCopy()
	if err != nil {
		t.Fatal(err)
	}
	for name, try := range map[string]struct {
		by *Member
		c  network.Copy
	}{
		"another network's":       {other.box, theirs},
		"a stranger with the own": {other.box, whole},
		"no roster first":         {h.box, network.Copy{Records: whole.Records}},
		"no vouch":                {h.box, network.Copy{Rosters: whole.Rosters, Keys: whole.Keys}},
	} {
		if _, err := handsOver(t, r, try.by, try.c); err == nil {
			t.Errorf("%s: taken", name)
		}
		if _, err := r.takePart(ctxOf(t), try.by.Keys.Device.Public().(pubKey), relay.HubCopy{Copy: try.c, Chain: true, Sum: try.c.Sum(), Last: true}); err == nil {
			t.Errorf("%s, in one part: taken", name)
		}
	}
	if st := r.State(); st.Found || Rescuing(r.root) {
		t.Fatalf("a stranger's copy is there: %+v", st)
	}
	for epoch, wrapped := range whole.Keys {
		at, _, _ := h.box.Store.RosterOf(epoch)
		if _, err := network.UnwrapDataKey(at, wrapped, h.box.Keys.Box); err == nil {
			t.Error("a data key in the copy opens without the code")
		}
	}
}

// A sheet that was replaced: the kakels left give nothing, and say so.
func TestAReplacedSheetIsToldSo(t *testing.T) {
	h := newLostHome(t)
	file, err := h.laptop.Backup()
	if err != nil {
		t.Fatal(err)
	}
	look, err := h.laptop.Look(ctxOf(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: look, Code: h.code}); err != nil {
		t.Fatal(err)
	}
	if err := h.laptop.BackupSaved(); err != nil {
		t.Fatal(err)
	}
	syncOK(t, h.box)
	if !h.box.CanRecover() {
		t.Fatal("after one sync the box doesn't hold the new code's vouch")
	}
	r := rescue(t, h.sheet.Code)
	h.rescueHub(r)
	if _, err := h.box.AskNewHubs(ctxOf(t)); !errors.Is(err, errOldSheet) {
		t.Errorf("the box says %v", err)
	}
	if st := r.State(); !st.Replaced || st.Found {
		t.Errorf("the recovery with the old sheet: %+v", st)
	}
	// The old file goes with the old sheet, so that opens it.
	if err := r.TakeFile(file); err != nil {
		t.Errorf("the old file with the old sheet: %v", err)
	}
	// One made after needs the new sheet.
	if file, err = h.laptop.Backup(); err != nil {
		t.Fatal(err)
	}
	if err := r.TakeFile(file); !errors.Is(err, ErrNotMySheet) {
		t.Errorf("the new file with the old sheet: %v", err)
	}
	if err := r.TakeFile([]byte("holiday.jpg")); err == nil || strings.HasPrefix(err.Error(), "network:") {
		t.Errorf("any other file: %v", err)
	}
}

// A wrong sheet, as another network's, gets nothing from the kakels left.
func TestAnotherNetworksSheetGetsNothing(t *testing.T) {
	h := newLostHome(t)
	code, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	r := rescue(t, code)
	h.rescueHub(r)
	if _, err := h.box.AskNewHubs(ctxOf(t)); err == nil {
		t.Error("the box has nothing to say of a strange hub")
	}
	if st := r.State(); st.Found || st.Replaced {
		t.Errorf("%+v", st)
	}
}

// Stopped before anything was signed, nothing is left, and it starts anew.
func TestRecoverStoppedBeforeSigning(t *testing.T) {
	h := newLostHome(t)
	file, err := h.laptop.Backup()
	if err != nil {
		t.Fatal(err)
	}
	r := rescue(t, h.code)
	if err := r.TakeFile(file); err != nil {
		t.Fatal(err)
	}
	// kakel dies here, and starts again.
	if err := r.m.Save(); err != nil {
		t.Fatal(err)
	}
	if found, err := Find(r.root); found != nil || err != nil {
		t.Fatalf("a recovery under way is taken for a network: %v", err)
	}
	if !Rescuing(r.root) {
		t.Fatal("the recovery isn't there after a restart")
	}
	m, _, err := ResumeRescue(ctxOf(t), r.root)
	if m != nil || err != nil || Rescuing(r.root) {
		t.Fatalf("nothing was signed, and %v, %v is left", m, err)
	}
	again, err := NewRescue(r.root, "fresh", h.code, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Stop()
	if err := again.TakeFile(file); err != nil {
		t.Fatalf("again: %v", err)
	}
}

// Stopped right after it was signed, with this computer as the hub: it goes on
// from there, with the new code to show, and nobody is asked.
func TestRecoverStoppedAfterSigning(t *testing.T) {
	h := newLostHome(t)
	r := rescue(t, h.sheet.Code)
	o := h.rescueHub(r)
	asksNew(t, h.box)
	old, _ := r.Old(h.sheet.SheetFacts)
	look, err := r.Look(ctxOf(t), old.Address)
	if err != nil {
		t.Fatal(err)
	}
	look.Drop(h.laptop.Info.Device, h.desktop.Info.Device)
	m := r.m
	o.m = m
	me := m.Keys.Line(network.RoleAdmin)
	me.Admin = adminKey(t).Public().(pubKey)
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	use := SheetUse{Look: look, Code: h.code, Old: old.Address, Hub: o.entry(h.sheet.Port), Join: &me}
	tk := &removing{req: RemoveRequest{Code: &use.Code}, before: look.Top}
	next := look.Top.Next()
	if err := use.edit(&next, tk); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.signOff(next, h.code.AdminKey(), look.Top.Version, tk); err != nil {
		t.Fatal(err)
	}
	fresh, _, err := ResumeRescue(ctxOf(t), r.root)
	if err != nil || fresh == nil {
		t.Fatalf("the recovery isn't gone on with: %v", err)
	}
	h.isBack(fresh, h.laptop, h.desktop)
	o.m = fresh
	o.found(h.old.at[0])
	if !asksNew(t, h.box) {
		t.Error("the box doesn't follow")
	}
	syncOK(t, h.box)
	if n, _ := nameOf(t, h.box, h.shared); n != "picard" {
		t.Errorf("on the box the machine is called %q", n)
	}
}

// The hub on a server lives: the sheet alone finds it at its address, and the
// network comes back through it, with no hub on this computer. Cut off as the
// answer is lost, it goes on after.
func TestRecoverThroughAHubThatLives(t *testing.T) {
	for _, lost := range []bool{false, true} {
		h := newLostHome(t)
		r := rescue(t, h.sheet.Code)
		if found, err := r.TakeHub(ctxOf(t), h.sheet.SheetFacts); !found {
			t.Fatalf("the hub wasn't found: %v", err)
		}
		look, err := r.Look(ctxOf(t), "")
		if err != nil {
			t.Fatal(err)
		}
		look.Drop(h.laptop.Info.Device, h.desktop.Info.Device)
		var fresh *Member
		if lost {
			// Signed and given, and kakel dies before it hears so.
			m := r.m
			me := m.Keys.Line(network.RoleAdmin)
			me.Admin = adminKey(t).Public().(pubKey)
			_ = m.Save()
			use := SheetUse{Look: look, Code: h.code, Join: &me}
			tk := &removing{req: RemoveRequest{Code: &use.Code}, before: look.Top}
			next := look.Top.Next()
			if err := use.edit(&next, tk); err != nil {
				t.Fatal(err)
			}
			_, push, err := m.signOff(next, h.code.AdminKey(), look.Top.Version, tk)
			if err != nil {
				t.Fatal(err)
			}
			c := m.clientAs(roster(t, m).Relays[0], h.code.AdminKey())
			_, err = c.PushRosters(ctxOf(t), push)
			c.Close()
			if err != nil {
				t.Fatal(err)
			}
			if r.Stop() {
				t.Error("a recovery that may stand was thrown away")
			}
			if fresh, _, err = ResumeRescue(ctxOf(t), r.root); err != nil || fresh == nil {
				t.Fatalf("the recovery isn't gone on with: %v", err)
			}
		} else if fresh, _, err = r.Sign(ctxOf(t), RescueSign{Look: look, Admin: adminKey(t)}); err != nil {
			t.Fatal(err)
		}
		h.isBack(fresh, h.laptop, h.desktop)
		syncOK(t, fresh)
		syncOK(t, h.box)
		if n, _ := nameOf(t, h.box, h.shared); n != "picard" {
			t.Errorf("on the box the machine is called %q", n)
		}
	}
}

// Signed, and no hub took it: nothing changed. While none answers that isn't
// known, and is said.
func TestRecoverNobodyTook(t *testing.T) {
	h := newLostHome(t)
	r := rescue(t, h.sheet.Code)
	if found, err := r.TakeHub(ctxOf(t), h.sheet.SheetFacts); !found {
		t.Fatal(err)
	}
	look, _ := r.Look(ctxOf(t), "")
	m := r.m
	me := m.Keys.Line(network.RoleAdmin)
	me.Admin = adminKey(t).Public().(pubKey)
	_ = m.Save()
	use := SheetUse{Look: look, Code: h.code, Join: &me}
	tk := &removing{req: RemoveRequest{Code: &use.Code}, before: look.Top}
	next := look.Top.Next()
	if err := use.edit(&next, tk); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.signOff(next, h.code.AdminKey(), look.Top.Version, tk); err != nil {
		t.Fatal(err)
	}
	if got, _, err := ResumeRescue(ctxOf(t), r.root); got != nil || err != nil || Rescuing(r.root) {
		t.Fatalf("no hub took it, and %v, %v", got, err)
	}
}

// signedOnly has r sign look with code, and gives it to nobody: kakel died, or
// the answer was lost. It returns what is to be given.
func signedOnly(t *testing.T, r *Rescue, look SheetLook, code network.RecoveryCode) relay.RosterPush {
	t.Helper()
	m := r.m
	me := m.Keys.Line(network.RoleAdmin)
	me.Admin = adminKey(t).Public().(pubKey)
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	use := SheetUse{Look: look, Code: code, Join: &me}
	tk := &removing{req: RemoveRequest{Code: &use.Code}, before: look.Top}
	next := look.Top.Next()
	if err := use.edit(&next, tk); err != nil {
		t.Fatal(err)
	}
	_, push, err := m.signOff(next, code.AdminKey(), look.Top.Version, tk)
	if err != nil {
		t.Fatal(err)
	}
	return push
}

// The answer was lost, and no hub took it: asked again, it says so, and the list
// can be signed anew.
func TestSignedAgainAfterNobodyTookIt(t *testing.T) {
	h := newLostHome(t)
	r := rescue(t, h.sheet.Code)
	if found, err := r.TakeHub(ctxOf(t), h.sheet.SheetFacts); !found {
		t.Fatal(err)
	}
	look, err := r.Look(ctxOf(t), "")
	if err != nil {
		t.Fatal(err)
	}
	signedOnly(t, r, look, h.code)
	if _, _, err := r.Sign(ctxOf(t), RescueSign{Admin: adminKey(t)}); !errors.Is(err, ErrNobodyTook) {
		t.Fatalf("no hub has it, and kakel answers %v", err)
	}
	if look, err = r.Look(ctxOf(t), ""); err != nil {
		t.Fatal(err)
	}
	look.Drop(h.laptop.Info.Device, h.desktop.Info.Device)
	fresh, _, err := r.Sign(ctxOf(t), RescueSign{Look: look, Admin: adminKey(t)})
	if err != nil {
		t.Fatal(err)
	}
	h.isBack(fresh, h.laptop, h.desktop)
}

// What is signed is known by one hub only, which is silent as kakel starts
// again, and the other never took it: it is waited for, with the only new code,
// and nothing new is begun over it. Told that the silent one was never given it,
// it isn't waited for.
func TestAHubThatMayHaveTakenItIsWaitedFor(t *testing.T) {
	for _, given := range []bool{true, false} {
		home, picard := startDirRelay(t), startDirRelay(t)
		laptop, code, admin := create(t, home.testRelay)
		if err := laptop.AddRelay(ctxOf(t), picard.rl, picard.claim, admin); err != nil {
			t.Fatal(err)
		}
		if err := laptop.SyncAll(ctxOf(t)); err != nil {
			t.Fatal(err)
		}
		r := rescue(t, code)
		if err := r.TakeRelay(ctxOf(t), home.rl, nil); err != nil {
			t.Fatal(err)
		}
		look, err := r.Look(ctxOf(t), "")
		if err != nil {
			t.Fatal(err)
		}
		look.Drop(laptop.Info.Device)
		push := signedOnly(t, r, look, code)
		if given {
			// picard takes it, and kakel dies. home wasn't given it.
			c := r.m.clientAs(picard.rl, code.AdminKey())
			_, err = c.PushRosters(ctxOf(t), push)
			c.Close()
			if err != nil {
				t.Fatal(err)
			}
		} else {
			r.m.noteGiven([]wider{{rl: home.rl}, {rl: picard.rl, err: errors.New("silent")}})
		}
		picard.stop()
		got, _, err := ResumeRescue(ctxOf(t), r.root)
		if got != nil {
			t.Fatal("it is gone on with, with nobody to say so")
		}
		if !given {
			if err != nil || Rescuing(r.root) {
				t.Errorf("the one hub that was given it has nothing, and kakel waits: %v", err)
			}
			continue
		}
		if !errors.Is(err, ErrRescueWaits) || !Rescuing(r.root) || !strings.Contains(err.Error(), picard.rl.Where()) {
			t.Errorf("a relay that may have taken the recovery is silent, and kakel answers %v, with the new code kept: %v", err, Rescuing(r.root))
		}
		if _, err := NewRescue(r.root, "fresh", code, nil); !errors.Is(err, ErrRescueKept) {
			t.Errorf("another recovery throws the only new code away: %v", err)
		}
		if _, err := DropRescue(r.root); err != nil || Rescuing(r.root) {
			t.Errorf("given up by its user, it is there still: %v", err)
		}
		again, err := NewRescue(r.root, "fresh", code, nil)
		if err != nil {
			t.Fatal(err)
		}
		again.Stop()
	}
}

// A kakel of before, or one that joined late, has no vouch: the next sync
// brings it, also one that only asks for what is new.
func TestEachKakelComesToKeepTheVouch(t *testing.T) {
	h := newLostHome(t)
	if !h.box.CanRecover() {
		t.Fatal("the box can't help a recovery after its first sync")
	}
	for _, dir := range []string{"vouch"} {
		if err := os.RemoveAll(filepath.Join(h.box.Dir, storeDir, dir)); err != nil {
			t.Fatal(err)
		}
	}
	box, err := Open(h.box.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if box.CanRecover() {
		t.Fatal("the test's box holds the vouch still")
	}
	if _, err := box.RecoveryCopy(); !errors.Is(err, errNoCopy) {
		t.Errorf("a copy with no vouch: %v", err)
	}
	c, err := box.Client()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, _, err := box.Sync(ctxOf(t), c, 1); err != nil {
		t.Fatal(err)
	}
	if !box.CanRecover() {
		t.Error("a sync doesn't bring the vouch")
	}
}

// What the sheet on paper says is known on every laptop and desktop, and when
// it is old.
func TestTheSheetGetsOld(t *testing.T) {
	h := newHubHome(t)
	if a := h.laptop.Sheet(); !a.Unknown {
		t.Errorf("nobody has the sheet on paper, and it is %+v", a)
	}
	facts, err := h.laptop.SheetFacts()
	if err == nil {
		err = h.laptop.SheetSaved(facts)
	}
	if err != nil {
		t.Fatal(err)
	}
	h.syncAll()
	for _, m := range []*Member{h.laptop, h.desktop} {
		if a := m.Sheet(); a.Unknown || len(a.Old) > 0 {
			t.Errorf("%s: the sheet is %+v", m.Info.DeviceName, a)
		}
	}
	h.desktop.Change(func(i *Info) { i.Name = "Cabin" })
	if a := h.desktop.Sheet(); !slices.Equal(a.Old, []network.SheetFact{network.SheetName}) {
		t.Errorf("after a new name: %+v", a)
	}
	look, _ := h.laptop.Look(ctxOf(t), "")
	if _, err := h.laptop.UseSheet(ctxOf(t), SheetUse{Look: look, Code: h.code}); err != nil {
		t.Fatal(err)
	}
	if a := h.laptop.Sheet(); !a.Unknown {
		t.Errorf("with a new code: %+v", a)
	}
}

// thief has the stolen laptop sign a version with its admin key, which no hub
// ever saw.
func (h *lostHome) thief(edit func(r *network.Roster)) {
	h.t.Helper()
	next := roster(h.t, h.laptop).Next()
	edit(&next)
	sr, _, err := network.Sign(next, h.admin)
	if err == nil {
		err = h.laptop.Store.PutRoster(sr)
	}
	if err != nil {
		h.t.Fatal(err)
	}
}

// The thief starts a new data key and hands it to nobody.
func TestAThiefsNewDataKeyStopsNothing(t *testing.T) {
	for _, thiefFirst := range []bool{true, false} {
		h := newLostHome(t)
		h.thief(func(r *network.Roster) {
			if _, err := network.NewEpoch(r); err != nil {
				t.Fatal(err)
			}
		})
		r := rescue(t, h.sheet.Code)
		o := h.rescueHub(r)
		order := []*Member{h.laptop, h.box}
		if !thiefFirst {
			slices.Reverse(order)
		}
		for _, m := range order {
			if _, err := m.AskNewHubs(ctxOf(t)); err != nil {
				t.Logf("thief first %v: %s: %v", thiefFirst, m.Info.DeviceName, err)
			}
		}
		fresh, err := h.trySign(r, o, h.laptop, h.desktop)
		if err != nil {
			t.Fatalf("thief first %v: the recovery fails: %v", thiefFirst, err)
		}
		o.m = fresh
		o.found(h.old.at[0])
		h.isBack(fresh, h.laptop, h.desktop)
		_, err = h.box.AskNewHubs(ctxOf(t))
		if !bytes.Equal(roster(t, h.box).Hash(), roster(t, fresh).Hash()) {
			t.Errorf("thief first %v: the box doesn't follow: %v", thiefFirst, err)
		}
	}
}

// The thief removed the server that is left, and comes first: it is listed, to
// be put back, and follows.
func TestOneThatAThiefRemovedIsPutBack(t *testing.T) {
	h := newLostHome(t)
	h.thief(func(r *network.Roster) { r.Drop(h.box.Info.Device) })
	r := rescue(t, h.sheet.Code)
	o := h.rescueHub(r)
	asksNew(t, h.laptop)
	if _, err := h.box.AskNewHubs(ctxOf(t)); err != nil {
		t.Logf("the box: %v", err)
	}
	old, _ := r.Old(h.sheet.SheetFacts)
	look, err := r.Look(ctxOf(t), old.Address)
	if err != nil {
		t.Fatal(err)
	}
	row := look.Row(h.box.Info.Device)
	if row == nil {
		t.Fatal("the box isn't listed")
	}
	row.Keep = true
	look.Drop(h.laptop.Info.Device, h.desktop.Info.Device)
	o.m = &Member{Info: Info{Device: r.Member().Info.Device}}
	fresh, _, err := r.Sign(ctxOf(t), RescueSign{Look: look, Admin: adminKey(t), Old: old.Address, Hub: o.entry(h.sheet.Port), Door: h.sheet.Door})
	if err != nil {
		t.Fatal(err)
	}
	o.m = fresh
	o.found(h.old.at[0])
	_, err = h.box.AskNewHubs(ctxOf(t))
	if !bytes.Equal(roster(t, h.box).Hash(), roster(t, fresh).Hash()) {
		t.Errorf("the box doesn't follow: %v", err)
	}
}

// Only a version that the old code itself signed says that the sheet was
// replaced: not a word of somebody who knows the door key, or who holds another
// version, or has an admin key.
func TestAReplacedSheetHasToBeProved(t *testing.T) {
	h := newLostHome(t)
	r := rescue(t, h.sheet.Code)
	h.rescueHub(r)
	asksNew(t, h.box)
	stranger, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	held, err := h.box.Store.Rosters(0)
	if err != nil {
		t.Fatal(err)
	}
	mine, _ := network.NewRecoveryCode()
	next := roster(t, h.box).Next()
	next.RecoveryKey, next.RecoveryBoxKey = mine.AdminKey().Public().(pubKey), mine.BoxKey().PublicKey().Bytes()
	forged, _, err := network.Sign(next, mine.AdminKey())
	if err != nil {
		t.Fatal(err)
	}
	admins, _, err := network.Sign(next, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	shown := false
	for s := range relay.PeekHubs(ctxOf(t), h.old.at[:1], h.sheet.Door) {
		shown = true
		for name, by := range map[string]network.SignedRoster{"nothing": {}, "a version it has": held[len(held)-1], "its own code": forged, "an admin key": admins} {
			c := s.Client(stranger.Device, h.sheet.Door)
			if err := c.SayReplaced(ctxOf(t), by); err == nil || r.State().Replaced {
				t.Errorf("a stranger made kakel say that there is a newer sheet, with %s", name)
			}
			c.Close()
		}
	}
	if !shown {
		t.Fatal("the hub shows nothing")
	}
}

// The disk is full, or locked, as the recovered version is kept: the recovery
// isn't said to stand, and what was signed, with the new code, is there for
// another try.
func TestNothingKeptIsNotRecovered(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder that can't be written needs Unix permissions and a user who is not root")
	}
	for _, through := range []bool{false, true} {
		for _, restart := range []bool{false, true} {
			h := newLostHome(t)
			r := rescue(t, h.sheet.Code)
			var o *ownHub
			if through {
				if found, err := r.TakeHub(ctxOf(t), h.sheet.SheetFacts); !found {
					t.Fatal(err)
				}
			} else {
				o = h.rescueHub(r)
				asksNew(t, h.box)
			}
			dir := filepath.Join(r.m.Dir, storeDir, "roster")
			lock := func(mode os.FileMode) {
				if err := os.Chmod(dir, mode); err != nil {
					t.Fatal(err)
				}
			}
			sign := func() (*Member, error) {
				if !through {
					return h.trySign(r, o, h.laptop, h.desktop)
				}
				look, err := r.Look(ctxOf(t), "")
				if err != nil {
					t.Fatal(err)
				}
				look.Drop(h.laptop.Info.Device, h.desktop.Info.Device)
				m, _, err := r.Sign(ctxOf(t), RescueSign{Look: look, Admin: adminKey(t)})
				return m, err
			}
			lock(0o500)
			m, err := sign()
			lock(0o700)
			if m != nil || !errors.Is(err, ErrNotKept) {
				t.Fatalf("through a hub %v: nothing was kept, and kakel says %v", through, err)
			}
			if r.Stop() {
				t.Fatalf("through a hub %v: the new code was thrown away", through)
			}
			if restart {
				m, _, err = ResumeRescue(ctxOf(t), r.root)
			} else {
				r.ended = false
				m, _, err = r.Sign(ctxOf(t), RescueSign{})
			}
			if err != nil || m == nil {
				t.Fatalf("through a hub %v, after a restart %v: another try fails: %v", through, restart, err)
			}
			h.isBack(m, h.laptop, h.desktop)
			if !through {
				o.m = m
				o.found(h.old.at[0])
				asksNew(t, h.box)
			}
			syncOK(t, m)
			syncOK(t, h.box)
			if n, _ := nameOf(t, h.box, h.shared); n != "picard" {
				t.Errorf("through a hub %v: on the box the machine is called %q", through, n)
			}
		}
	}
}

// kakel stops just as the recovered network took its place: it is a network like
// any other after that.
func TestRecoverStoppedInPlace(t *testing.T) {
	h := newLostHome(t)
	r := rescue(t, h.sheet.Code)
	o := h.rescueHub(r)
	asksNew(t, h.box)
	fresh := h.signs(r, o, h.laptop, h.desktop)
	fresh.Change(func(i *Info) { i.Recovering = true })
	if err := fresh.Save(); err != nil {
		t.Fatal(err)
	}
	found, err := Find(r.root)
	if err != nil || found == nil || found.Info.Recovering || Rescuing(r.root) {
		t.Fatalf("it isn't its network: %v", err)
	}
}

// With a backup file in hand, a hub that answers and can't help is no reason to
// refuse it: it is told of.
func TestAHubThatCantHelpIsPassedOver(t *testing.T) {
	h := newLostHome(t)
	file, err := h.laptop.Backup()
	if err != nil {
		t.Fatal(err)
	}
	_ = h.old.srv.Close()
	srv, err := relay.NewNetworkServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if _, err := srv.StartHub(h.old.at[0], h.sheet.Door); err != nil {
		t.Fatal(err)
	}
	r := rescue(t, h.sheet.Code)
	if err := r.TakeFile(file); err != nil {
		t.Fatal(err)
	}
	if found, err := r.TakeHub(ctxOf(t), h.sheet.SheetFacts); found || err != nil {
		t.Errorf("an empty hub: found %v, %v", found, err)
	}
	if st := r.State(); !st.Found || len(st.Through.Pin) > 0 || !strings.Contains(st.Hub, "can't help") {
		t.Errorf("after a hub that can't help: %+v", st)
	}
}

// posesAsHub starts a hub with what the old hub held at dir, with its
// certificate or without.
func (h *lostHome) posesAsHub(dir string, cert bool) *relay.NetworkServer {
	h.t.Helper()
	to := h.t.TempDir()
	if err := os.CopyFS(to, os.DirFS(dir)); err != nil {
		h.t.Fatal(err)
	}
	if !cert {
		certs, _ := filepath.Glob(filepath.Join(to, "*.pem"))
		for _, c := range certs {
			_ = os.Remove(c)
		}
	}
	srv, err := relay.NewNetworkServer(to)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = srv.Close() })
	if bytes.Equal(srv.Pin(), h.old.line.Pin) != cert {
		h.t.Fatal("the wrong certificate")
	}
	return srv
}

// A removed computer knows the door key and still holds the roster, the vouch
// and the data key. It poses as "the hub that still runs", with a certificate
// that no roster names.
func TestAHubThatNoRosterNamesIsntTheOneThatRuns(t *testing.T) {
	h := newLostHome(t)
	_ = h.old.srv.Close()
	srv := h.posesAsHub(h.old.dir, false)
	if _, err := srv.StartHub(h.old.at[0], h.sheet.Door); err != nil {
		t.Fatal(err)
	}
	r := rescue(t, h.sheet.Code)
	if found, err := r.TakeHub(ctxOf(t), h.sheet.SheetFacts); found || err != nil {
		t.Errorf("taken for the hub that still runs: %v", err)
	}
	if st := r.State(); st.Found || len(st.Through.Pin) > 0 || st.Hub == "" {
		t.Errorf("after it: %+v", st)
	}
	// The recovery goes on without it.
	_ = srv.Close()
	o := h.rescueHub(r)
	asksNew(t, h.box)
	h.isBack(h.signs(r, o, h.laptop, h.desktop), h.laptop, h.desktop)
}

// The computer removed was the hub: it holds the hub's own certificate, and the
// roster of before, which names it. While nobody says otherwise it counts. Once
// one that knows better comes, it is the hub no more, whoever came first.
func TestARemovedHubGivesWayToTheNewestList(t *testing.T) {
	for _, posesFirst := range []bool{true, false} {
		h := newLostHome(t)
		_ = h.old.srv.Close()
		old := h.posesAsHub(h.old.dir, true)
		at, err := old.StartHub("127.0.0.1:0", h.sheet.Door)
		if err != nil {
			t.Fatal(err)
		}
		// The network went on with another hub, and the box knows.
		next := roster(t, h.box).Next()
		gone := next.Relays[0]
		next.Relays[0] = network.Relay{Address: network.HubAddress(), Pin: bytes.Repeat([]byte{7}, 32),
			Hub: &network.Hub{Device: h.laptop.Info.Device, Port: gone.Hub.Port, Hosts: []string{"127.0.0.1"}}}
		sr, _, err := network.Sign(next, h.admin)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.box.Store.PutRoster(sr); err != nil {
			t.Fatal(err)
		}
		r := rescue(t, h.sheet.Code)
		sheet := h.sheet.SheetFacts
		sheet.Port = int(at.Port())
		poses := func() {
			if found, err := r.TakeHub(ctxOf(t), sheet); !found {
				t.Fatalf("the hub with the old list wasn't read: %v", err)
			}
		}
		calls := func() {
			whole, err := h.box.RecoveryCopy()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := handsOver(t, r, h.box, whole); err != nil {
				t.Fatal(err)
			}
		}
		if posesFirst {
			poses()
			if st := r.State(); !bytes.Equal(st.Through.Pin, gone.Pin) {
				t.Fatalf("with no newer list, the hub doesn't count: %+v", st)
			}
			calls()
		} else {
			calls()
			poses()
		}
		if st := r.State(); len(st.Through.Pin) > 0 {
			t.Errorf("poses first %v: the removed hub is gone through still", posesFirst)
		}
		if now := roster(t, r.Member()); now.Version != next.Version {
			t.Errorf("poses first %v: the older list won", posesFirst)
		}
	}
}

// Two hubs answer with one certificate, as the hub and an old copy of its
// folder do, and the copy has a list of before: both are asked, and the newest
// counts, whichever comes first.
func TestEveryHubThatAnswersIsAsked(t *testing.T) {
	h := newLostHome(t)
	stale := h.posesAsHub(h.old.dir, true)
	removeOK(t, h.laptop, h.desktop, h.admin)
	if _, err := stale.StartHub(strings.Replace(h.old.at[0], "127.0.0.1", "127.0.0.2", 1), h.sheet.Door); err != nil {
		t.Fatal(err)
	}
	r := rescue(t, h.sheet.Code)
	sheet := h.sheet.SheetFacts
	sheet.Hosts = []string{"127.0.0.2", "127.0.0.1"}
	if found, err := r.TakeHub(ctxOf(t), sheet); !found {
		t.Fatal(err)
	}
	if now := roster(t, r.Member()); now.Version != roster(t, h.laptop).Version {
		t.Errorf("version %d counts, and the newest is %d", now.Version, roster(t, h.laptop).Version)
	}
}

// The list says who let each in and when, as far as the copies tell: never that
// it was just now, as this computer heard of it all just now.
func TestTheListOfARecoverySaysWhenItWas(t *testing.T) {
	h := newLostHome(t)
	v := roster(t, h.box).Version
	when := time.Now().Add(-100 * time.Hour).Truncate(time.Second)
	whole, err := h.laptop.RecoveryCopy()
	if err != nil {
		t.Fatal(err)
	}
	if whole.Heard[v] == 0 {
		t.Fatalf("the laptop doesn't say when it heard of version %d: %v", v, whole.Heard)
	}
	for _, heard := range []map[uint64]int64{nil, {v: when.Unix()}, {v: time.Now().Add(1000 * time.Hour).Unix()}} {
		whole.Heard = heard
		r := rescue(t, h.sheet.Code)
		if _, err := handsOver(t, r, h.laptop, whole); err != nil {
			t.Fatal(err)
		}
		list, err := r.m.lookHeld()
		if err != nil {
			t.Fatal(err)
		}
		by := list.Row(h.box.Info.Device).LetIn
		if !list.FromStart || !by.Known || by.ByCode || len(by.Line) == 0 || by.Line[0] != h.laptop.Info.Device {
			t.Errorf("the box came in by %+v", by)
		}
		switch {
		case heard == nil && !by.At.IsZero():
			t.Errorf("nobody says when, and kakel says %v", by.At)
		case heard[v] == when.Unix() && !by.At.Equal(when):
			t.Errorf("it was at %v, and kakel says %v", when, by.At)
		case by.At.After(time.Now()):
			t.Errorf("it is to come: %v", by.At)
		}
	}
}

// A chain too long for what may wait, and more who began one than may wait: the
// oldest goes, and one of the network's comes in all the same.
func TestCopiesThatNeverEndTakeLittle(t *testing.T) {
	h := newLostHome(t)
	r := rescue(t, h.sheet.Code)
	whole, err := h.box.RecoveryCopy()
	if err != nil {
		t.Fatal(err)
	}
	first := relay.CopyInParts(whole)[0]
	first.Chain = false
	for range 3 * mostComing {
		k, err := NewKeys()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.takePart(ctxOf(t), k.Device.Public().(pubKey), first); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.coming) != mostComing || r.State().Found {
		t.Errorf("%d copies wait", len(r.coming))
	}
	if _, err := handsOver(t, r, h.box, whole); err != nil || !r.State().Found {
		t.Errorf("the box isn't heard: %v", err)
	}
}
