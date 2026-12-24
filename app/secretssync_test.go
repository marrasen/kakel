package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// syncPair is a desktop that runs the hub and a laptop in its network, each
// with its secrets open, the desktop holding a password, and syncing off.
func syncPair(t *testing.T) (desk, lap *app) {
	t.Helper()
	desk, lap, _ = hubAndLaptop(t)
	for _, a := range []*app{desk, lap} {
		a.showVault()
		waitAll(t, "the secrets open", func() bool { return a.st.Secrets.Open }, desk, lap)
	}
	putNow(t, desk, PutSecret{Name: "Bank", User: "robin", Kind: secrets.Password, Value: "correct horse"})
	waitAll(t, "the password saved", func() bool { return hasItem(desk, "Bank") }, desk, lap)
	return desk, lap
}

// hasItem says whether a lists an item called name.
func hasItem(a *app, name string) bool {
	return slices.ContainsFunc(a.st.Secrets.Items, func(it SecretItem) bool { return it.Name == name })
}

// itemOf is the item called name on a.
func itemOf(t *testing.T, a *app, name string) SecretItem {
	t.Helper()
	i := slices.IndexFunc(a.st.Secrets.Items, func(it SecretItem) bool { return it.Name == name })
	if i < 0 {
		t.Fatalf("no %s among %+v", name, a.st.Secrets.Items)
	}
	return a.st.Secrets.Items[i]
}

// answerAsk answers the question title on a, once it is there, running what
// apps post meanwhile.
func answerAsk(t *testing.T, title string, ans AskAnswered, a *app, others ...*app) Ask {
	t.Helper()
	q := waitAsk(t, title, a, others...)
	ans.ID = q.ID
	a.handle(ans)
	return q
}

// turnOn turns syncing on on the desktop, as its user says yes.
func turnOn(t *testing.T, desk, lap *app) {
	t.Helper()
	desk.handle(SecretsSyncOn{})
	q := answerAsk(t, "Keep passwords, notes and SSH keys the same?", AskAnswered{Yes: true}, desk, lap)
	if q.Yes != "Turn On" || !slices.ContainsFunc(q.Facts, func(f AskFact) bool { return f.Name == "Your recovery sheet" }) {
		t.Errorf("the question is %+v", q)
	}
	waitAll(t, "syncing on on the desktop", func() bool { return desk.st.Secrets.Sync.Syncs }, desk, lap)
}

// laptopHears waits for the laptop's switch to say that the desktop has
// syncing on, as its user would before clicking it.
func laptopHears(t *testing.T, desk, lap *app) {
	t.Helper()
	waitAll(t, "the laptop to hear of it", func() bool {
		lap.secretsLook()
		return strings.Contains(lap.st.Secrets.Sync.Line, "has this on")
	}, desk, lap)
}

// The desktop turns syncing on, the laptop asks, and the desktop's user says
// yes: the password saved on the desktop is on the laptop, and the line on
// each says that they have the same ones.
func TestAPasswordSavedOnTheDesktopComesToTheLaptopOnceItSaysYes(t *testing.T) {
	desk, lap := syncPair(t)
	if s := desk.st.Secrets.Sync; !s.Shown || s.On || !strings.Contains(s.Line, "A change on one comes to the others") {
		t.Fatalf("before, the desktop's switch says %+v", s)
	}
	turnOn(t, desk, lap)
	laptopHears(t, desk, lap)
	lap.handle(SecretsSyncOn{})
	waitAll(t, "the laptop to ask", func() bool { return strings.HasPrefix(lap.st.Secrets.Sync.Line, "Waiting for your yes") }, desk, lap)
	if lap.st.Secrets.Sync.Tone != "busy" {
		t.Errorf("the laptop's line is %+v", lap.st.Secrets.Sync)
	}
	q := waitAsk(t, "Give "+lap.net.info.DeviceName+" your secrets?", desk, lap)
	if q.Yes != "Allow" || q.No != "Refuse" || !q.Careful {
		t.Errorf("the question is %+v", q)
	}
	ans := AskAnswered{ID: q.ID, Yes: true}
	if len(q.Words) > 0 {
		ans.Answers = []string{lap.st.Secrets.Sync.Words}
	}
	desk.handle(ans)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("laptop: %+v\nnotices %+v\ndesktop: %+v\nnotices %+v", lap.st.Secrets.Sync, lap.st.Notices, desk.st.Secrets.Sync, desk.st.Notices)
		}
	})
	waitAll(t, "the password on the laptop", func() bool { return hasItem(lap, "Bank") }, desk, lap)
	waitAll(t, "the laptop to say so", func() bool {
		lap.secretsLook()
		return lap.st.Secrets.Sync.Syncs && lap.st.Secrets.Sync.Tone == "good"
	}, desk, lap)
	if it := itemOf(t, lap, "Bank"); !it.Synced || it.User != "robin" {
		t.Errorf("on the laptop it is %+v", it)
	}
}

// A refusal reaches the laptop, which says so, and asks no more.
func TestARefusedLaptopSaysSoAndStopsAsking(t *testing.T) {
	desk, lap := syncPair(t)
	turnOn(t, desk, lap)
	laptopHears(t, desk, lap)
	lap.handle(SecretsSyncOn{})
	answerAsk(t, "Give "+lap.net.info.DeviceName+" your secrets?", AskAnswered{Yes: false}, desk, lap)
	waitAll(t, "the laptop told", func() bool {
		lap.secretsLook()
		return strings.Contains(lap.st.Secrets.Sync.Line, "refused")
	}, desk, lap)
	if s := lap.st.Secrets.Sync; s.On || s.Tone != "unsure" || hasItem(lap, "Bank") {
		t.Errorf("refused, the laptop says %+v, and has the password: %v", s, hasItem(lap, "Bank"))
	}
	// Its question taken back, it still says so, also read again after a
	// restart.
	waitAll(t, "the question taken back", func() bool { lap.secretsLook(); return lap.net.m.Told().SecretsAsk == nil }, desk, lap)
	for range 5 {
		lap.secretsLook()
		pump(desk, lap)
		time.Sleep(50 * time.Millisecond)
	}
	lap.sync.writes.wg.Wait()
	lap.sync.local, lap.sync.read = secretsLocal{}, false
	lap.secretsLook()
	waitAll(t, "a look", func() bool { return !lap.sync.looking }, desk, lap)
	if line := lap.st.Secrets.Sync.Line; !strings.Contains(line, " refused.") {
		t.Errorf("a while after, the laptop says %q", line)
	}
}

// Turned off on the desktop, after a question that says what stays, it is
// off there, and the password stays.
func TestTurningItOffAsksAndKeepsThePasswords(t *testing.T) {
	desk, lap := syncPair(t)
	turnOn(t, desk, lap)
	desk.handle(SecretsSyncOff{})
	q := answerAsk(t, "Turn it off on this computer?", AskAnswered{Yes: true}, desk, lap)
	if q.Yes != "Turn Off" || !strings.Contains(q.Text, "stay here") {
		t.Errorf("the question is %+v", q)
	}
	waitAll(t, "it off", func() bool { desk.secretsLook(); return !desk.st.Secrets.Sync.On }, desk, lap)
	if !hasItem(desk, "Bank") {
		t.Error("the password went with it")
	}
}

// A password removed where the secrets sync is under Recently deleted, and
// Put Back brings it back.
func TestARemovedPasswordIsPutBackFromRecentlyDeleted(t *testing.T) {
	desk, lap := syncPair(t)
	turnOn(t, desk, lap)
	waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
	desk.handle(RemoveSecret{ID: itemOf(t, desk, "Bank").ID})
	waitAll(t, "it gone", func() bool { return !hasItem(desk, "Bank") }, desk, lap)
	desk.handle(ShowRecentlyDeleted{})
	waitAll(t, "it listed", func() bool { return len(desk.st.Secrets.Sync.Deleted) == 1 }, desk, lap)
	d := desk.st.Secrets.Sync.Deleted[0]
	if d.Name != "Bank" || !d.Here || d.Ends.Sub(d.Gone) < 29*24*60*60*1e9 {
		t.Errorf("Recently deleted lists %+v", d)
	}
	desk.handle(PutSecretBack{Record: d.Record})
	waitAll(t, "it back, and said", func() bool {
		return hasItem(desk, "Bank") && lastSaid(desk, "is back").Title == "Bank is back"
	}, desk, lap)
}

// Kept on this computer only, a synced password is out of the sync, and its
// Where says so; Sync again brings it back in.
func TestAPasswordKeptOnThisComputerOnlyAndLetSyncAgain(t *testing.T) {
	desk, lap := syncPair(t)
	turnOn(t, desk, lap)
	waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
	desk.handle(KeepSecretHere{ID: itemOf(t, desk, "Bank").ID, OthersKeep: true})
	waitAll(t, "it kept here, and said", func() bool {
		return hasItem(desk, "Bank") && itemOf(t, desk, "Bank").Here && lastSaid(desk, "on this computer only").Title == "Bank is kept on this computer only"
	}, desk, lap)
	if it := itemOf(t, desk, "Bank"); it.Synced {
		t.Errorf("kept here, it is %+v", it)
	}
	desk.handle(LetSecretSync{ID: itemOf(t, desk, "Bank").ID})
	waitAll(t, "it synced again", func() bool { return hasItem(desk, "Bank") && itemOf(t, desk, "Bank").Synced }, desk, lap)
}

// syncedPair is syncPair with syncing on on both, the password on the laptop.
func syncedPair(t *testing.T) (desk, lap *app) {
	t.Helper()
	desk, lap = syncPair(t)
	turnOn(t, desk, lap)
	laptopHears(t, desk, lap)
	lap.handle(SecretsSyncOn{})
	q := waitAsk(t, "Give "+lap.net.info.DeviceName+" your secrets?", desk, lap)
	ans := AskAnswered{ID: q.ID, Yes: true}
	if len(q.Words) > 0 {
		ans.Answers = []string{lap.st.Secrets.Sync.Words}
	}
	desk.handle(ans)
	waitAll(t, "the password on the laptop", func() bool { return hasItem(lap, "Bank") }, desk, lap)
	return desk, lap
}

// The wrong words picked refuse the laptop, and say why.
func TestTheWrongWordsPickedRefuseTheLaptop(t *testing.T) {
	desk, lap := syncPair(t)
	turnOn(t, desk, lap)
	laptopHears(t, desk, lap)
	lap.handle(SecretsSyncOn{})
	q := waitAsk(t, "Give "+lap.net.info.DeviceName+" your secrets?", desk, lap)
	if len(q.Words) == 0 {
		// The desktop let the laptop into the network, so it knows it and
		// asks no words: asked as by one it didn't let in, as a workstation
		// the laptop let in, it does.
		asks := desk.net.m.SecretsAsks()
		if len(asks) != 1 {
			t.Fatalf("the desktop is asked %+v", asks)
		}
		ask := asks[0]
		ask.Known = false
		desk.secretsGiveAsk(desk.ctx, desk.net.m, ask, "unknown")
		waitAll(t, "the question with words", func() bool {
			for _, x := range desk.st.Asks {
				if len(x.Words) > 0 {
					q = x
					return true
				}
			}
			return false
		}, desk, lap)
	}
	if len(q.Words) != 3 || !slices.Contains(q.Words, lap.st.Secrets.Sync.Words) || !strings.Contains(q.Text, "If it shows others, choose Refuse") || q.Yes != "Allow" && q.Yes != "" {
		t.Fatalf("the question is %+v, and the laptop shows %q", q, lap.st.Secrets.Sync.Words)
	}
	wrong := q.Words[slices.IndexFunc(q.Words, func(p string) bool { return p != lap.st.Secrets.Sync.Words })]
	desk.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{wrong}})
	waitAll(t, "the desktop to say so", func() bool {
		return lastSaid(desk, "doesn't get your secrets").Title != ""
	}, desk, lap)
	waitAll(t, "the laptop told", func() bool { lap.secretsLook(); return strings.Contains(lap.st.Secrets.Sync.Line, "refused") }, desk, lap)
}

// A password that came from another computer asks before it is first typed
// here, saying where it goes and where it was saved; a no sends it nowhere,
// and after a yes it asks no more.
func TestAPasswordFromAnotherComputerAsksBeforeItsFirstUseHere(t *testing.T) {
	_, lap := syncedPair(t)
	id := itemOf(t, lap, "Bank").ID
	if _, _, asks := lap.firstUse(id, ""); !asks {
		t.Fatal("the password from the desktop doesn't ask before its first use")
	}
	lap.handle(TypeSecret{ID: id, Into: "p1"})
	q := answerAsk(t, "Use the password Bank on this computer?", AskAnswered{Yes: false}, lap)
	if q.Yes != "Connect" || !q.Careful || len(q.Facts) == 0 || q.Facts[0].Label != "Goes to" {
		t.Errorf("the question is %+v", q)
	}
	if _, _, asks := lap.firstUse(id, ""); !asks {
		t.Error("a no let it be used")
	}
	lap.handle(TypeSecret{ID: id, Into: "p1"})
	answerAsk(t, "Use the password Bank on this computer?", AskAnswered{Yes: true}, lap)
	waitAll(t, "it used", func() bool { _, _, asks := lap.firstUse(id, ""); return !asks }, lap)
	// An item it doesn't know asks: what it is can't be told.
	if _, _, asks := lap.firstUse("nothing like it", ""); !asks {
		t.Error("an unknown item asks nothing")
	}
}

// Removing a computer that could read them lists what it could read, from a
// question that says so; Edit ticks one off, and the list stays after a
// restart until every one is ticked.
func TestARemovedComputerLeavesAListToChangeThatEditTicksOff(t *testing.T) {
	desk, lap := syncedPair(t)
	name := lap.net.info.DeviceName
	q := removeClick(t, desk, lap.net.info.Device)
	desk.handle(asIs(q, "", nil, nil))
	told := answerAsk(t, name+" is removed from Home", AskAnswered{Yes: false}, desk, lap)
	if !strings.Contains(told.Text, "Change the important ones") || told.Yes != "Show" ||
		!strings.Contains(told.Text, "If it was stolen or lost, or you don't know who has it now") || !strings.Contains(told.Text, "If it only broke") {
		t.Errorf("the question is %+v", told)
	}
	c := desk.st.Secrets.Sync.Change
	if c == nil || c.Device != name || c.Total != 1 || c.Ticked != 0 || len(c.Items) != 1 || c.Items[0].Name != "Bank" {
		t.Fatalf("the list is %+v", c)
	}
	if !slices.ContainsFunc(desk.st.Secrets.Sync.News, func(n SecretsNews) bool { return n.Kind == NewsChange }) {
		t.Errorf("no line asks for a look: %+v", desk.st.Secrets.Sync.News)
	}
	// Kept on disk: a kakel started anew has it.
	desk.sync.writes.wg.Wait()
	desk.sync.local, desk.sync.read = secretsLocal{}, false
	desk.secretsSyncShown()
	if c := desk.st.Secrets.Sync.Change; c == nil || c.Total != 1 {
		t.Fatalf("read again, the list is %+v", c)
	}
	putNow(t, desk, PutSecret{ID: c.Items[0].ID, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "battery staple"})
	waitAll(t, "it ticked off, and the list done", func() bool { return desk.st.Secrets.Sync.Change == nil }, desk)
	if n := lastSaid(desk, "ticked off"); n.Title == "" {
		t.Errorf("nothing says the list is done: %+v", desk.st.Notices)
	}
}

// A file another kakel holds is said in words of their own, which don't say
// where that kakel is: on a shared folder it can be on another computer (#557).
func TestASecretsFileThatIsBusyIsSaidInWordsOfItsOwn(t *testing.T) {
	got := secretsWhy(fmt.Errorf("reading the secrets: %w", secrets.ErrBusy))
	if got != SecretsBusy || strings.Contains(got, "this computer") {
		t.Errorf("it says %q", got)
	}
}

// syncTrio is a desktop that runs the hub and syncs, an office computer it
// let in to the secrets, and a laptop that hears of it, not asking yet.
func syncTrio(t *testing.T) (desk, office, lap *app) {
	t.Helper()
	desk, laps, _ := hubAndKakels(t, 2)
	office, lap = laps[0], laps[1]
	all := []*app{desk, office, lap}
	for _, a := range all {
		a.showVault()
		waitAll(t, "the secrets open", func() bool { return a.st.Secrets.Open }, all...)
	}
	putNow(t, desk, PutSecret{Name: "Bank", User: "robin", Kind: secrets.Password, Value: "correct horse"})
	waitAll(t, "the password saved", func() bool { return hasItem(desk, "Bank") }, all...)
	turnOn(t, desk, office)
	laptopHears(t, desk, office)
	office.handle(SecretsSyncOn{})
	answerAsk(t, "Give "+office.net.info.DeviceName+" your secrets?", AskAnswered{Yes: true}, desk, office, lap)
	waitAll(t, "the password on the office computer", func() bool { return hasItem(office, "Bank") }, all...)
	// Both named: turned on from a look that names the desktop alone, the
	// laptop asks nobody, and says that who may open them changed
	// (TestTurningItOnFromAnOldLookSaysWhoMayOpenThemChanged).
	waitAll(t, "the laptop to hear of both", func() bool {
		lap.secretsLook()
		return strings.Contains(lap.st.Secrets.Sync.Line, " have this on")
	}, all...)
	return desk, office, lap
}

// asksAbout is the question on a whether to give lap the secrets, a zero Ask
// for none.
func asksAbout(a, lap *app) Ask {
	for _, q := range a.st.Asks {
		if q.Title == "Give "+lap.net.info.DeviceName+" your secrets?" {
			return q
		}
	}
	return Ask{}
}

// rightWords is the yes to q, with the words lap shows where it asks for them.
func rightWords(q Ask, lap *app) AskAnswered {
	ans := AskAnswered{ID: q.ID, Yes: true}
	if len(q.Words) > 0 {
		ans.Answers = []string{lap.st.Secrets.Sync.Words}
	}
	return ans
}

// The laptop asks both computers that sync. Once one of them answered, or the
// laptop took its question back, the question on the other closes, and that
// is no answer of its own: the line on each says what came of it.
func TestAQuestionAnsweredOnAnotherComputerCloses(t *testing.T) {
	for _, how := range []string{"refused", "allowed", "taken back"} {
		t.Run(how, func(t *testing.T) {
			desk, office, lap := syncTrio(t)
			all := []*app{desk, office, lap}
			lap.handle(SecretsSyncOn{})
			t.Cleanup(func() {
				if t.Failed() {
					t.Logf("asked: the desktop %v, the office %v; the laptop asks %+v, shows %+v, said %+v",
						asksAbout(desk, lap).ID != 0, asksAbout(office, lap).ID != 0, lap.net.m.Told().SecretsAsk, lap.st.Secrets.Sync, lap.st.Notices)
				}
			})
			waitAll(t, "both asked", func() bool {
				desk.secretsLook()
				office.secretsLook()
				// As its user sees it: the words shown, and the switch
				// to be clicked again.
				s := lap.st.Secrets.Sync
				return asksAbout(desk, lap).ID != 0 && asksAbout(office, lap).ID != 0 && s.Words != "" && s.Busy == ""
			}, all...)
			switch how {
			case "refused":
				office.handle(AskAnswered{ID: asksAbout(office, lap).ID})
			case "allowed":
				office.handle(rightWords(asksAbout(office, lap), lap))
			case "taken back":
				lap.handle(SecretsSyncOff{})
			}
			t.Cleanup(func() {
				if t.Failed() {
					t.Logf("the laptop asks %+v; the desktop hears %+v\noffice said %+v\nlaptop %+v, said %+v", lap.net.m.Told().SecretsAsk, desk.sync.asks, office.st.Notices, lap.st.Secrets.Sync, lap.st.Notices)
				}
			})
			waitAll(t, "the question on the desktop closed", func() bool {
				desk.secretsLook()
				return asksAbout(desk, lap).ID == 0
			}, all...)
			if no := desk.net.m.Told().SecretsNo; len(no) > 0 {
				t.Errorf("the desktop refused, as its question closed: %q", no)
			}
			switch how {
			case "refused":
				waitAll(t, "the laptop told", func() bool { lap.secretsLook(); return strings.Contains(lap.st.Secrets.Sync.Line, " refused.") }, all...)
				if by := lap.st.Secrets.Sync.Line; !strings.HasPrefix(by, office.net.info.DeviceName) {
					t.Errorf("the laptop says %q", by)
				}
			case "allowed":
				waitAll(t, "the password on the laptop", func() bool { return hasItem(lap, "Bank") }, all...)
			}
		})
	}
}

// A Refuse on one computer and an Allow on another at the same moment end in
// one state, which each says: the laptop is let in and the computer that
// refused says so, or it is refused and the one that allowed says that it
// asks no more.
func TestARefuseAndAnAllowAtOnceEndInOneState(t *testing.T) {
	desk, office, lap := syncTrio(t)
	all := []*app{desk, office, lap}
	lap.handle(SecretsSyncOn{})
	waitAll(t, "both asked", func() bool {
		desk.secretsLook()
		office.secretsLook()
		return asksAbout(desk, lap).ID != 0 && asksAbout(office, lap).ID != 0 && lap.st.Secrets.Sync.Words != ""
	}, all...)
	office.handle(AskAnswered{ID: asksAbout(office, lap).ID})
	desk.handle(rightWords(asksAbout(desk, lap), lap))
	settled := func() bool {
		for _, a := range all {
			a.secretsLook()
		}
		in := lap.sync.stand.Here && hasItem(lap, "Bank")
		refused := strings.Contains(lap.st.Secrets.Sync.Line, " refused.")
		switch {
		case in:
			return !refused && lastSaid(office, "gets your passwords, notes and SSH keys").Title != ""
		case refused:
			return lastSaid(desk, "no longer asks").Title != "" || lastSaid(desk, "gets your passwords, notes and SSH keys").Title == ""
		}
		return false
	}
	waitAll(t, "one state, said on all", settled, all...)
	// And it stays so.
	for range 10 {
		pump(all...)
		time.Sleep(50 * time.Millisecond)
	}
	if !settled() {
		t.Errorf("it changed again: the laptop in %v, says %q", lap.sync.stand.Here, lap.st.Secrets.Sync.Line)
	}
}

// The list after a removal has what is under Recently deleted too, as the
// computer removed could read it, and a second removal adds to the list
// rather than starting another: what was ticked off stays ticked.
func TestASecondRemovalAddsToTheListWithRecentlyDeletedOnIt(t *testing.T) {
	desk, lap := syncedPair(t)
	putOn(t, desk, secrets.Item{Name: "Old", Kind: secrets.Password}, "o")
	waitAll(t, "it synced", func() bool { return hasItem(desk, "Old") && itemOf(t, desk, "Old").Synced }, desk, lap)
	desk.handle(RemoveSecret{ID: itemOf(t, desk, "Old").ID})
	waitAll(t, "it removed", func() bool { return !hasItem(desk, "Old") }, desk, lap)
	time.Sleep(10 * time.Millisecond)
	desk.secretsCouldRead("robin-laptop")
	answerAsk(t, "robin-laptop is removed from "+netName(desk.net.info), AskAnswered{}, desk, lap)
	names := func() []string {
		var out []string
		if c := desk.st.Secrets.Sync.Change; c != nil {
			for _, it := range c.Items {
				out = append(out, it.Name+"|"+it.About)
			}
		}
		slices.Sort(out)
		return out
	}
	waitAll(t, "Recently deleted on the list", func() bool {
		return slices.ContainsFunc(names(), func(n string) bool { return n == "Old|Recently deleted" })
	}, desk, lap)
	desk.handle(TickSecretChange{ID: itemOf(t, desk, "Bank").ID, On: true})
	putOn(t, desk, secrets.Item{Name: "New", Kind: secrets.Password}, "n")
	waitAll(t, "it saved", func() bool { return hasItem(desk, "New") }, desk, lap)
	desk.secretsCouldRead("robin-office")
	answerAsk(t, "robin-office is removed from "+netName(desk.net.info), AskAnswered{}, desk, lap)
	// New is on it once a settling says which record it is.
	waitAll(t, "New on the list", func() bool {
		desk.secretsSyncShown()
		return slices.ContainsFunc(names(), func(n string) bool { return strings.HasPrefix(n, "New|") })
	}, desk, lap)
	c := desk.st.Secrets.Sync.Change
	if c == nil || c.Device != "robin-laptop and robin-office" || c.Ticked != 1 || c.Total != 3 {
		t.Fatalf("after the second, the list is %+v: %q", c, names())
	}
	if got := names(); !slices.ContainsFunc(got, func(n string) bool { return strings.HasPrefix(n, "New|") }) {
		t.Errorf("the second removal's items aren't on it: %q", got)
	}
}

// What is said of a secret names it, and the Window Log, which keeps what
// was said, doesn't: saved, changed, copied, kept here, synced again,
// removed and put back.
func TestTheWindowLogNamesNoSecret(t *testing.T) {
	desk, lap := syncedPair(t)
	said := logged(t)
	t.Cleanup(func() {
		if t.Failed() {
			for _, n := range desk.st.Notices {
				t.Logf("said %s: %s", n.Title, n.Body)
			}
		}
	})
	id := func() string { return itemOf(t, desk, "Mortgage").ID }
	step := func(in any, toast string) {
		t.Helper()
		if in != nil {
			desk.handle(in)
		}
		waitAll(t, toast, func() bool { return lastSaid(desk, toast).Title != "" }, desk, lap)
		waitAll(t, "the settling done", func() bool { return !desk.sync.looking }, desk, lap)
	}
	step(PutSecret{Name: "Mortgage", User: "robin", Kind: secrets.Password, Value: "m1"}, "Mortgage saved")
	step(PutSecret{ID: id(), Name: "Mortgage", User: "robin", Kind: secrets.Password, Value: "m2", Was: "m1"}, "Mortgage changed")
	step(CopySecret{ID: id()}, "Mortgage copied")
	step(KeepSecretHere{ID: id(), OthersKeep: true}, "Mortgage is kept on this computer only")
	step(LetSecretSync{ID: id()}, "Mortgage syncs with your other computers")
	step(RemoveSecret{ID: id()}, "Mortgage removed")
	desk.handle(ShowRecentlyDeleted{})
	waitAll(t, "it listed", func() bool { return len(desk.st.Secrets.Sync.Deleted) > 0 }, desk, lap)
	step(PutSecretBack{Record: desk.st.Secrets.Sync.Deleted[0].Record}, "Mortgage is back")
	// A zip's password is kept as a secret named after the zip.
	desk.keepZipPassword("Mortgage papers.zip", "in ~/Documents", "z1")
	step(nil, "Mortgage papers.zip saved in the secrets")
	if strings.Contains(said.String(), "Mortgage") {
		t.Errorf("the Window Log names the secret:\n%s", said.String())
	}
}

// A look counts what waits in the outbox off the program's goroutine, so a
// sync that sent it may be taken there first, and the count the look brings
// is stale. The line doesn't say "Syncing" for ever after: a count a sync
// kept after the look began stands.
func TestAStaleCountOfWhatWaitsToGoDoesNotSyncForEver(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "the laptop to say they are the same", func() bool {
		lap.secretsLook()
		return lap.st.Secrets.Sync.Tone == "good"
	}, desk, lap)
	waitAll(t, "the look done, with nothing waiting", func() bool {
		return !lap.sync.looking && lap.net.waiting == 0 && lap.st.Secrets.Sync.Tone == "good"
	}, desk, lap)
	// As a look that counted one before a sync that sent it counted
	// nothing, but was taken after it.
	lap.secretsLooked(lap.net.m, secretsLooked{stand: lap.sync.stand, asks: lap.sync.asks, settled: true, unsent: 1, counts: lap.net.counts - 1})
	lap.secretsSyncShown()
	if lap.st.Secrets.Sync.Tone != "good" || lap.net.waiting != 0 {
		t.Fatalf("the stale count was kept: %d waiting, the line says %+v", lap.net.waiting, lap.st.Secrets.Sync)
	}
}

// Let in, the laptop takes its question back in its device record, on a look,
// and nothing else may come to send it: the look asks for a sync itself, or
// the laptop says "Syncing with …" for ever. Forced here by a question left
// over from before, as a look finds one once the laptop was let in.
func TestAQuestionTakenBackOnALookIsSent(t *testing.T) {
	desk, lap := syncPair(t)
	turnOn(t, desk, lap)
	laptopHears(t, desk, lap)
	lap.handle(SecretsSyncOn{})
	q := waitAsk(t, "Give "+lap.net.info.DeviceName+" your secrets?", desk, lap)
	ask := lap.net.m.Told().SecretsAsk
	if ask == nil {
		t.Fatal("the laptop asks with no question in its device record")
	}
	ans := AskAnswered{ID: q.ID, Yes: true}
	if len(q.Words) > 0 {
		ans.Answers = []string{lap.st.Secrets.Sync.Words}
	}
	desk.handle(ans)
	quiet := func() bool {
		lap.net.mu.Lock()
		defer lap.net.mu.Unlock()
		return lap.net.m.Told().SecretsAsk == nil && lap.net.m.Waiting() == 0 && !lap.sync.looking
	}
	waitAll(t, "the password on the laptop, and nothing waiting", func() bool { return hasItem(lap, "Bank") && quiet() }, desk, lap)
	lap.net.mu.Lock()
	lap.net.m.Change(func(i *netmember.Info) { i.SecretsAsk = ask })
	err := lap.net.m.Save()
	lap.net.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	lap.secretsLook()
	waitAll(t, "the question taken back, and sent", quiet, desk, lap)
	waitAll(t, "the laptop to say they are the same", func() bool { return lap.st.Secrets.Sync.Tone == "good" }, desk, lap)
}

// A laptop or desktop that doesn't have the secrets is told how to give them
// to it, and, as its kakel may be too old to have the switch, to update it.
func TestAKakelWithoutTheSecretsIsSaidHowToGetThem(t *testing.T) {
	desk, lap := syncPair(t)
	turnOn(t, desk, lap)
	var said string
	for _, k := range desk.secretsKakels(nil) {
		if k.Name == desk.kakelListed(lap.net.info.Device) {
			said = k.Says
		}
	}
	if said != "It doesn't have them. To give them to it, turn this on in Secrets there. If it has no such switch, update kakel there." {
		t.Errorf("of the laptop it says %q", said)
	}
}

// The give question closed as kakel quits is no answer: no refusal is
// written, to go at the next start, and the laptop isn't told it was
// refused.
func TestQuittingWithTheGiveQuestionOpenRefusesNothing(t *testing.T) {
	desk, lap := syncPair(t)
	turnOn(t, desk, lap)
	laptopHears(t, desk, lap)
	lap.handle(SecretsSyncOn{})
	q := waitAsk(t, "Give "+lap.net.info.DeviceName+" your secrets?", desk, lap)
	m := desk.net.m
	was := m.Waiting()
	desk.leave()
	// The prompt window closing, as it does when kakel quits.
	desk.handle(AskAnswered{ID: q.ID})
	for range 20 {
		pump(desk, lap)
		time.Sleep(20 * time.Millisecond)
	}
	if n := m.Waiting(); n != was || len(desk.sync.refusedHere) > 0 {
		t.Errorf("quitting, the desktop wrote a refusal: %d waiting to go, from %d; refused here %v", n, was, desk.sync.refusedHere)
	}
}

// The laptop turns the switch on from a look older than the roster: the
// office was let in meanwhile, so it doesn't ask the two it showed. It says
// that who may open them changed; turned on again, it asks both.
func TestTurningItOnFromAnOldLookSaysWhoMayOpenThemChanged(t *testing.T) {
	desk, laps, _ := hubAndKakels(t, 2)
	office, lap := laps[0], laps[1]
	all := []*app{desk, office, lap}
	for _, a := range all {
		a.showVault()
		waitAll(t, "the secrets open", func() bool { return a.st.Secrets.Open }, all...)
	}
	putNow(t, desk, PutSecret{Name: "Bank", User: "robin", Kind: secrets.Password, Value: "correct horse"})
	turnOn(t, desk, office)
	waitAll(t, "the laptop to hear of the desktop alone", func() bool {
		lap.secretsLook()
		return strings.Contains(lap.st.Secrets.Sync.Line, " has this on")
	}, all...)
	old := lap.sync.stand
	laptopHears(t, desk, office)
	office.handle(SecretsSyncOn{})
	answerAsk(t, "Give "+office.net.info.DeviceName+" your secrets?", AskAnswered{Yes: true}, desk, office, lap)
	waitAll(t, "the password on the office computer", func() bool { return hasItem(office, "Bank") }, all...)
	// The look the laptop's user saw is the old one.
	lap.sync.stand = old
	lap.handle(SecretsSyncOn{})
	waitAll(t, "the laptop says so", func() bool {
		return slices.ContainsFunc(lap.st.Notices, func(n Notice) bool { return n.Title == "Who may open your passwords, notes and SSH keys changed" })
	}, all...)
	if s := lap.st.Secrets.Sync; s.Words != "" || s.Busy != "" {
		t.Errorf("after it, the laptop shows %+v", s)
	}
	waitAll(t, "the laptop's look of both", func() bool {
		lap.secretsLook()
		return strings.Contains(lap.st.Secrets.Sync.Line, " have this on")
	}, all...)
	lap.handle(SecretsSyncOn{})
	waitAll(t, "both asked", func() bool {
		desk.secretsLook()
		office.secretsLook()
		return asksAbout(desk, lap).ID != 0 && asksAbout(office, lap).ID != 0 && lap.st.Secrets.Sync.Words != ""
	}, all...)
}

// The desktop, the hub, which could read the synced secrets, is stolen. The
// laptop takes the hub over with the recovery sheet, and unticks it under Who
// stays in Home?: it lists what the desktop could read, as Remove from network…
// does (#475).
func TestAHubTakenOverListsWhatTheOneLeftOutCouldRead(t *testing.T) {
	desk, lap := syncedPair(t)
	code, gone := desk.st.Network.Code, desk.net.info.Device
	if code == "" {
		t.Fatal("the test has no recovery code")
	}
	name, before := lap.kakelCalled(gone), lap.net.roster
	desk.hubClose()
	desk.net.stop()
	waitAll(t, "the laptop to lose the hub", func() bool { lap.showNetwork(); return !lap.st.Network.Reached }, lap)
	lap.handle(NetworkNewHub{})
	b, m := lap.hub.becoming, lap.net.m
	sheet, err := network.ParseRecoveryCode(code)
	if b == nil || err != nil {
		t.Fatalf("not becoming the hub: %v", err)
	}
	// As the list is ticked under Who stays in Home?
	lap.sheetLook(m, b.old.Address, func(look netmember.SheetLook, err error) {
		if err != nil {
			t.Error(err)
			return
		}
		look.Drop(gone)
		lap.newHubSheet(b, m, sheet, look)
	})
	told := answerAsk(t, name+" is removed from Home", AskAnswered{Yes: false}, lap)
	if !strings.Contains(told.Text, "Change the important ones") || told.Yes != "Show" {
		t.Errorf("the question is %+v", told)
	}
	c := lap.st.Secrets.Sync.Change
	if c == nil || c.Device != name || !slices.ContainsFunc(c.Items, func(it ChangeItem) bool { return it.Name == "Bank" }) {
		t.Fatalf("the list is %+v", c)
	}
	if _, in := lap.net.roster.Device(gone); in {
		t.Error("the desktop is still in the network")
	}
	at, err := lap.goneWatchPath()
	if err != nil {
		t.Fatal(err)
	}
	waitAll(t, "what was kept before the change to go", func() bool { _, err := os.Stat(at); return errors.Is(err, fs.ErrNotExist) }, lap)

	// Only those it dropped: one removed before, still among the readers
	// this computer last saw, isn't listed again.
	w := goneWatchOf(before, lap.net.info.Device, []string{"removed-before"})
	if got := w.goneIn(lap.net.roster); !slices.Equal(got, []string{gone}) {
		t.Errorf("the takeover dropped %q", got)
	}

	// kakel ended as the change stood, before the list was made: the next
	// start makes it, once.
	waitAll(t, "the answer taken", func() bool { return len(lap.sync.reminding) == 0 }, lap)
	lap.sync.local.List, lap.sync.local.Seen = nil, nil
	lap.watchGone(w)
	lap.goneAfterStart(lap.net.m)
	answerAsk(t, name+" is removed from Home", AskAnswered{Yes: false}, lap)
	if c := lap.st.Secrets.Sync.Change; c == nil || c.Device != name {
		t.Fatalf("after a start, the list is %+v", c)
	}
	waitAll(t, "what was kept before the change to go", func() bool { _, err := os.Stat(at); return errors.Is(err, fs.ErrNotExist) }, lap)
	lap.watchGone(w)
	lap.goneAfterStart(lap.net.m)
	for _, q := range lap.st.Asks {
		if strings.HasSuffix(q.Title, " is removed from Home") {
			t.Errorf("asked again: %+v", q)
		}
	}
}

// On a computer that recovered the network, the synced secrets come after the
// question: the list has what is here, and takes each item as it comes, once a
// settling says which record it is (#475, #577).
func TestTheListTakesTheSecretsAsTheyComeAfterARecovery(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "the records known", func() bool { desk.secretsLook(); return desk.sync.records[itemOf(t, desk, "Bank").ID] != "" }, desk, lap)
	// As if none of them had come yet.
	desk.sync.records = map[string]string{}
	desk.secretsCouldRead("robin-office")
	if c := desk.secretsChangeState(); c != nil {
		t.Fatalf("the list has what didn't come yet: %+v", c)
	}
	answerAsk(t, "robin-office is removed from "+netName(desk.net.info), AskAnswered{}, desk, lap)
	waitAll(t, "the list", func() bool {
		desk.secretsLook()
		c := desk.secretsChangeState()
		return c != nil && slices.ContainsFunc(c.Items, func(it ChangeItem) bool { return it.Name == "Bank" })
	}, desk, lap)
}

// A computer let in to the synced secrets isn't warned about itself: the news
// that it may open them is for the others (#475).
func TestAComputerIsNotWarnedAboutItself(t *testing.T) {
	desk, lap := syncedPair(t)
	me := lap.net.info.Device
	waitAll(t, "the laptop told of the change", func() bool {
		r := lap.net.roster
		if r == nil || r.Secrets == nil {
			return false
		}
		_, in := r.Secrets.Reader(me)
		return in && slices.Equal(lap.net.told, r.Hash())
	}, desk, lap)
	// Both are called the same in a test: told apart by key.
	d, _ := lap.net.roster.Device(me)
	self := lap.kakelTold(me)
	if !strings.Contains(self, startOfKey(d)) {
		t.Fatalf("the laptop is called %q", self)
	}
	for _, n := range lap.st.Notices {
		if strings.HasPrefix(n.Title, self+" may open your synced passwords") {
			t.Errorf("the laptop is told %+v", n)
		}
	}
}
