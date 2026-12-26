package app

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// leaveNow has a leave its network, and returns what it asked.
func leaveNow(t *testing.T, a *app) Ask {
	t.Helper()
	a.handle(NetworkLeave{})
	if len(a.st.Asks) == 0 {
		t.Fatal("it asks nothing")
	}
	q := a.st.Asks[len(a.st.Asks)-1]
	a.handle(AskAnswered{ID: q.ID, Yes: true})
	return q
}

// leftOf are the files under the folder of a's networks, and the secrets that
// belong to a network.
func leftOf(t *testing.T, a *app) (files, keys []string) {
	t.Helper()
	if err := filepath.WalkDir(a.networkAt, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	v, err := a.vault()
	if err != nil {
		t.Fatal(err)
	}
	items, err := v.Items()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Kind == secrets.NetworkAdminKey || it.Kind == secrets.PhoneKey {
			keys = append(keys, it.Name)
		}
	}
	slices.Sort(keys)
	return files, keys
}

// The computer with the hub leaves. The hub's folder goes too, and one set
// aside before, and of the secrets the admin key and the keys of the network's
// phones, but nobody else's.
func TestLeavingRemovesWhatBelongsToTheNetwork(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	v, err := desk.vault()
	if err != nil {
		t.Fatal(err)
	}
	here, other := desk.net.info, lap.net.info.Device
	for _, it := range []secrets.Item{
		{Name: "Phone key: pixel", Network: here.Network, Device: here.Device},
		{Name: "Phone key: from before new keys", Network: here.Network, Device: network.NewID()},
		{Name: "Phone key: the laptop's", Network: here.Network, Device: other},
		{Name: "Phone key: another network's", Network: network.NewID(), Device: here.Device},
	} {
		it.Kind, it.Phone = secrets.PhoneKey, network.NewID()
		if _, err := v.Put(it, "key"); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := desk.hubDir()
	if err != nil {
		t.Fatal(err)
	}
	aside := dir + "-left-" + here.Network
	for _, d := range []string{aside, aside + "-2"} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "network_tls.pem"), []byte("key"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	q := leaveNow(t, desk)
	if !strings.Contains(q.Text, "Click Move the hub here… on another laptop or desktop first.") || !strings.Contains(q.Text, "remove it there too") {
		t.Errorf("it asks %q", q.Text)
	}
	if desk.st.Network.In || desk.st.Network.Busy == "" || lastSaid(desk, "Left Home").Title != "" {
		t.Errorf("the page says that it is out before it is: %+v", desk.st.Network)
	}
	waitAll(t, "it out", func() bool { return lastSaid(desk, "Left Home").Title != "" }, desk, lap)
	files, keys := leftOf(t, desk)
	if len(files) > 0 {
		t.Errorf("these files stay: %s", files)
	}
	if want := []string{"Phone key: another network's", "Phone key: the laptop's"}; !slices.Equal(keys, want) {
		t.Errorf("the secrets hold %q, not %q", keys, want)
	}
	if n := lastSaid(desk, "Left Home"); n.Kind != NoticeWorked || desk.st.Network.Busy != "" {
		t.Errorf("it says %+v, busy %q", n, desk.st.Network.Busy)
	}
}

// What can't be removed is named, with what to do, in the question or after,
// and in the log.
func TestLeavingNamesWhatStays(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	dir, err := desk.hubDir()
	if err != nil {
		t.Fatal(err)
	}
	aside := dir + "-left-" + desk.net.info.Network
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		// Nothing in this folder can be deleted.
		stuck := filepath.Join(dir, "stuck")
		if err := os.MkdirAll(filepath.Join(stuck, "in"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(stuck, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(filepath.Join(aside, "stuck"), 0o700)
		})
	}
	v, err := desk.vault()
	if err != nil {
		t.Fatal(err)
	}
	v.Lock()
	desk.ring = nil
	logged, wasLog := &lockedBuf{}, log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(wasLog) })
	q := leaveNow(t, desk)
	if want := "Your secrets are locked: unlock them first, or the keys of Home stay in them."; !strings.Contains(q.Text, want) {
		t.Errorf("it asks %q, not %q", q.Text, want)
	}
	waitAll(t, "it out", func() bool { return saidAs(desk, "Left Home").Title != "" }, desk, lap)
	n := saidAs(desk, "Left Home")
	want := []string{"The keys of Home are still in your secrets. Unlock those, and remove the network admin key there."}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		want = append(want, "Delete it yourself: "+aside)
	}
	for _, w := range want {
		if !strings.Contains(n.Body, w) || !strings.Contains(logged.String(), w) {
			t.Errorf("the notice says %+v, not %q; the log %s", n, w, logged)
		}
	}
	if n.Title != "Left Home, but not all of it is removed" || n.Kind != NoticeFailed {
		t.Errorf("the notice is %+v", n)
	}
}

// Asked to join another network at once, while a step of the user's still has
// the turn, this kakel joins it once it is out.
func TestAJoinRightAfterLeavingWaitsForIt(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	in, goOn := make(chan struct{}), make(chan struct{})
	lap.netStep(func(context.Context) error { close(in); <-goOn; return nil }, func(error) {})
	<-in
	leaveNow(t, lap)
	inv := netLaptop{of: desk, m: desk.net.m, admin: adminOf(t, desk)}.invite(t, network.RoleServer)
	lap.handle(NetworkJoin{Invite: inv.Link})
	if lap.st.Network.Problem != "" || lap.st.Network.Joining {
		t.Errorf("the page says %+v", lap.st.Network)
	}
	close(goOn)
	waitAll(t, "the join", func() bool { return lap.st.Network.Joining || lap.st.Network.Problem != "" }, desk, lap)
	if p := lap.st.Network.Problem; p != "" {
		t.Errorf("it doesn't join: %s", p)
	}
}

// What the question says is true of each network.
func TestWhatLeavingMeansIsSaid(t *testing.T) {
	a, _ := hubApp(t)
	me, hub := a.net.info.Device, a.net.roster.Relays[0]
	dev := func(id string, role network.Role) network.Device {
		return network.Device{ID: id, Role: role, Admin: map[bool][]byte{true: []byte(id)}[role == network.RoleAdmin]}
	}
	mine, laptop, server := dev(me, network.RoleAdmin), dev("laptop", network.RoleAdmin), dev("server", network.RoleServer)
	elsewhere := network.Relay{Address: "relay.example:7443"}
	pixel := []network.Phone{{ID: "pixel"}}
	const (
		ends, lost, phones = "Home ends", "Your recovery sheet can't bring it back", "your phones can't connect any more"
		move, codes        = "Click Move the hub here… on another laptop or desktop first.", "your phones need new codes"
		sheet, there       = "only your recovery sheet can change the network", "remove it there too"
		back, stops        = "To come back, join with a new invite.", "The hub on this computer is removed too"
	)
	all := []string{ends, lost, phones, move, codes, sheet, there, back, stops}
	for _, c := range []struct {
		what    string
		devices []network.Device
		relays  []network.Relay
		phones  []network.Phone
		want    []string
	}{
		{"the last computer, with the only hub", []network.Device{mine}, []network.Relay{hub}, nil, []string{ends, lost}},
		{"and phones", []network.Device{mine}, []network.Relay{hub}, pixel, []string{ends, lost, phones}},
		{"the last laptop, with the only hub", []network.Device{mine, server}, []network.Relay{hub}, pixel, []string{ends, lost, phones, back}},
		{"the only hub", []network.Device{mine, laptop}, []network.Relay{hub}, nil, []string{move, there, back}},
		{"the only hub, with phones", []network.Device{mine, laptop}, []network.Relay{hub}, pixel, []string{move, codes, there, back}},
		{"one hub of two", []network.Device{mine, laptop}, []network.Relay{hub, elsewhere}, pixel, []string{stops, there, back}},
		{"the last laptop, with one hub of two", []network.Device{mine, server}, []network.Relay{hub, elsewhere}, pixel, []string{stops, sheet, back}},
	} {
		text, _ := a.leaveWords("Home", &network.Roster{Devices: c.devices, Relays: c.relays, Phones: c.phones})
		for _, s := range all {
			if strings.Contains(text, s) != slices.Contains(c.want, s) {
				t.Errorf("%s: %q is said %v, in %q", c.what, s, strings.Contains(text, s), text)
			}
		}
	}
}
