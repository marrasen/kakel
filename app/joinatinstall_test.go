package app

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// kakel -serve -network-join … -install starts the join as it writes the
// unit, and prints the device key where the user is. Given again, the
// same invite carries on with the join waiting; another is said not to
// be used, there and in the log. Once in the network, it says
// -network-join is not needed again, and joins nothing.
func TestJoinAtInstallStartsTheJoin(t *testing.T) {
	l := startNetLaptop(t)
	root := testhome.Dir(t)
	inv := l.invite(t, network.RoleServer)
	var out bytes.Buffer
	if err := joinAtInstall(t.Context(), &out, root, inv.Link); err != nil {
		t.Fatal(err)
	}
	m, err := netmember.Find(root)
	if err != nil || m == nil || m.Joined() || m.Info.Joining == nil {
		t.Fatalf("after the install, the network folder holds %+v, %v", m, err)
	}
	if said := out.String(); !strings.Contains(said, m.Fingerprint()) || !strings.Contains(said, "carries on waiting") {
		t.Fatalf("the install printed %q", said)
	}
	out.Reset()
	if err := joinAtInstall(t.Context(), &out, root, inv.Link); err != nil {
		t.Fatal(err)
	}
	if said := out.String(); strings.Contains(said, "not used") || !strings.Contains(said, m.Fingerprint()) {
		t.Fatalf("the same invite again printed %q", said)
	}
	other := l.invite(t, network.RoleServer)
	out.Reset()
	logged := &lockedBuf{}
	was := log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(was) })
	if err := joinAtInstall(t.Context(), &out, root, other.Link); err != nil {
		t.Fatal(err)
	}
	if said := out.String(); !strings.Contains(said, "not used") || !strings.Contains(said, m.Fingerprint()) {
		t.Fatalf("another invite printed %q", said)
	}
	if !strings.Contains(logged.String(), "not used") {
		t.Fatalf("another invite wasn't logged: %q", logged.String())
	}
	if again, _ := netmember.Find(root); again == nil || again.Info.Joining == nil || again.Info.Joining.Invite != m.Info.Joining.Invite {
		t.Fatal("another invite changed the join waiting")
	}
	e, ok, err := l.m.Enrolment(t.Context(), inv.Invite.ID(), time.Now())
	if err != nil || !ok {
		t.Fatalf("no enrolment: %v, %v", ok, err)
	}
	if err := l.m.Approve(t.Context(), e, l.admin); err != nil {
		t.Fatal(err)
	}
	if done, err := m.Approved(t.Context()); err != nil || !done {
		t.Fatalf("approved: %v, %v", done, err)
	}
	out.Reset()
	if err := joinAtInstall(t.Context(), &out, root, other.Link); err != nil {
		t.Fatal(err)
	}
	if said := out.String(); !strings.Contains(said, "not needed again") {
		t.Fatalf("in the network, the install printed %q", said)
	}
}
