package app

import (
	"strings"
	"testing"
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
	if n := lastSaid(office, name+" gets your secrets"); !strings.HasPrefix(n.Title, "Done: ") || !strings.Contains(n.Body, "Another of your computers let it in") {
		t.Errorf("the office says %+v", office.st.Notices)
	}
	if n := lastSaid(desk, name+" gets your secrets"); n.Title != "" {
		t.Errorf("the desktop, which answered, says %+v", n)
	}
}

// "Done: … gets your secrets" is said only of the key that was asked about: a
// computer that reads the secrets with one key, and asks again with another,
// as with a new vault, isn't let in with that one yet (#577, 6).
func TestDoneIsSaidOfTheKeyAskedAbout(t *testing.T) {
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
	other := append([]byte(nil), key...)
	other[0] ^= 0xff
	office.secretsAnsweredElsewhere(&giveAsked{device: me, name: name, vault: other})
	if n := office.st.Notices[len(office.st.Notices)-1]; n.Title != name+" doesn't ask any more" {
		t.Errorf("asked with another key, the office says %+v", n)
	}
	office.secretsAnsweredElsewhere(&giveAsked{device: me, name: name, vault: key})
	if n := office.st.Notices[len(office.st.Notices)-1]; n.Title != "Done: "+name+" gets your secrets" {
		t.Errorf("asked with its key, the office says %+v", n)
	}
}
