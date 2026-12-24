package app

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Two computers ask at once whether to give the laptop the secrets. One answer
// is enough: the other question closes by itself, and a line there says that
// it is done (#577, 6). The computer that answered says nothing of the sort.
func TestOneAnswerClosesTheOtherQuestionWithALine(t *testing.T) {
	desk, office, lap := syncTrio(t)
	all := []*app{desk, office, lap}
	lap.handle(SecretsSyncOn{})
	waitAll(t, "both asked", func() bool {
		desk.secretsLook()
		office.secretsLook()
		return asksAbout(desk, lap).ID != 0 && asksAbout(office, lap).ID != 0 && lap.st.Secrets.Sync.Words != ""
	}, all...)
	desk.handle(rightWords(asksAbout(desk, lap), lap))
	waitAll(t, "the office closes its question", func() bool { office.secretsLook(); return asksAbout(office, lap).ID == 0 }, all...)
	name := lap.net.info.DeviceName
	// The question may close before the roster that lets the laptop in is
	// here, and the line comes with that.
	waitAll(t, "the office to say how it ended", func() bool {
		office.secretsLook()
		return lastSaid(office, name+" gets your secrets").Title != ""
	}, all...)
	if n := lastSaid(office, name+" gets your secrets"); !strings.HasPrefix(n.Title, "Done: ") || !strings.Contains(n.Body, "Another of your computers let it in") {
		t.Errorf("the office says %+v", office.st.Notices)
	}
	if n := lastSaid(desk, name+" gets your secrets"); n.Title != "" {
		t.Errorf("the desktop, which answered, says %+v", n)
	}
}

// "Done: … gets your secrets" is said only of the key that was asked about, and
// nothing is said while what decides it isn't here: the ask goes from the
// synced list before the roster that lets the computer in comes (#577, 6). A
// question nothing decides is said to be over, in words true either way.
func TestDoneIsSaidOnlyOnceTheRosterLetsItIn(t *testing.T) {
	desk, office, lap := syncTrio(t)
	all := []*app{desk, office, lap}
	lap.handle(SecretsSyncOn{})
	waitAll(t, "both asked", func() bool {
		desk.secretsLook()
		office.secretsLook()
		return asksAbout(desk, lap).ID != 0 && asksAbout(office, lap).ID != 0 && lap.st.Secrets.Sync.Words != ""
	}, all...)
	desk.handle(rightWords(asksAbout(desk, lap), lap))
	me := lap.net.info.Device
	var key []byte
	waitAll(t, "the office to hold the laptop's key", func() bool {
		for _, rd := range office.net.roster.SecretsReaders() {
			if rd.Device == me {
				key = rd.Vault.Key
			}
		}
		return key != nil
	}, all...)
	name := lap.net.info.DeviceName
	said := func() string { return office.st.Notices[len(office.st.Notices)-1].Title }
	before := said()
	// Asked with a key the roster doesn't let in, as the roster that does
	// isn't here yet: nothing is said.
	other := append([]byte(nil), key...)
	other[0] ^= 0xff
	g := &giveAsked{device: me, name: name, vault: other, id: "no-such-question", since: time.Now()}
	office.sync.deciding = []*giveAsked{g}
	office.secretsDecided(office.net.m)
	if said() != before || len(office.sync.deciding) != 1 {
		t.Fatalf("with nothing decided, the office says %q", said())
	}
	// Nothing came: it is over, either way.
	g.since = time.Now().Add(-secretsDecideWait)
	office.secretsDecided(office.net.m)
	if said() != name+" doesn't ask here any more" || len(office.sync.deciding) != 0 {
		t.Errorf("after the wait, the office says %q", said())
	}
	// Let in with its key: done.
	office.sync.deciding = []*giveAsked{{device: me, name: name, vault: key, id: "no-such-question", since: time.Now()}}
	office.secretsDecided(office.net.m)
	if said() != "Done: "+name+" gets your secrets" {
		t.Errorf("let in, the office says %q", said())
	}
}

// Refused on another computer: once that computer's no is here, the question
// closed here says so, and not that it is done.
func TestARefusalElsewhereIsSaidOnceItIsHere(t *testing.T) {
	desk, office, lap := syncTrio(t)
	all := []*app{desk, office, lap}
	lap.handle(SecretsSyncOn{})
	waitAll(t, "both asked", func() bool {
		desk.secretsLook()
		office.secretsLook()
		return asksAbout(desk, lap).ID != 0 && asksAbout(office, lap).ID != 0
	}, all...)
	desk.handle(AskAnswered{ID: asksAbout(desk, lap).ID, Yes: false})
	name := lap.net.info.DeviceName
	waitAll(t, "the office to say it was refused", func() bool {
		office.secretsLook()
		return slices.ContainsFunc(office.st.Notices, func(n Notice) bool {
			return n.Title == name+" doesn't ask any more" && n.Body == "Another of your computers refused it."
		})
	}, all...)
	if n := lastSaid(office, name+" gets your secrets"); n.Title != "" {
		t.Errorf("refused, the office says %+v", n)
	}
}
