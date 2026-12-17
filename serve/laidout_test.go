package serve

import (
	"testing"

	"golang.org/x/crypto/ssh"
)

// A window's layout comes after its first list: until then it has not
// said which windows it has, and none is taken for closed.
func TestAWindowIsNotLaidOutBeforeItSaysSo(t *testing.T) {
	w := &Window{}
	if w.LaidOut() {
		t.Error("nothing said, it is laid out")
	}
	if !w.heard(&ssh.Request{Type: reqLayout, Payload: ssh.Marshal(layoutSaid{JSON: "[]"})}) || !w.LaidOut() {
		t.Error("with no windows said, it is not laid out")
	}
}

// One that arrives after the layout was forgotten is told none until it
// is said again.
func TestAForgottenLayoutIsNotSaidToOneWhoArrives(t *testing.T) {
	v := serveViewed(t, 1, nil, func(s *Server) {
		s.SetLayout(viewLayout())
		s.ForgetLayout()
		s.SetFocus("p3")
	})
	w := v.wins[0]
	// The focus comes after the layout
	waitView(t, "the focus", func() bool { return w.HostIn() == "p3" })
	if w.LaidOut() {
		t.Fatal("it was told the layout that was forgotten")
	}
	v.srv.SetLayout(viewLayout())
	waitView(t, "the layout", func() bool { return w.LaidOut() && sameLayout(w.Layout(), viewLayout()) })
}
