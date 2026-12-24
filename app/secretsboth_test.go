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
