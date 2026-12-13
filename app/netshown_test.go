package app

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/sshtest"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/remote"
)

// A server saves nas and shows it to the kakels of its network. The
// desktop lists it, under the server, and opens a terminal on it through
// the server: SSH from the desktop to nas, the host key taken from the
// server's record with no question, the desktop signing in for itself.
// The server carries streams only to what it shows, at the address it
// saved, whatever address it is asked for. Stopped, it is gone from the
// desktop, and the server carries nothing more to it.
func TestAMachineAKakelShowsOpensThroughIt(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	_, srv, desk := deskOnServer(t)
	home, err := os.UserHomeDir()
	must(t, err)
	book, err := remote.LoadBook(filepath.Join(t.TempDir(), "servers.json"))
	must(t, err)
	srv.book = book
	nas := sshtest.New(t)
	// Both kakels run in this one process, in one home: the desktop's
	// own known_hosts is emptied before it connects, below.
	host, port := nas.Host()
	must(t, book.Put(remote.Host{Name: "nas", Address: host, Port: port, User: "tester"}, ""))
	saved, _ := book.Lookup("nas")
	srv.st.Saved = book.Hosts()
	known := filepath.Join(home, ".ssh", "known_hosts")
	must(t, os.MkdirAll(filepath.Dir(known), 0o700))
	must(t, os.WriteFile(known, []byte(nas.KnownHostsLine()+"\n"), 0o600))

	srv.handle(ShowToKakels{Machine: machines.ID(saved.ID)})
	var shown NetShown
	waitAll(t, "the desktop to list nas under the server", func() bool {
		if len(desk.st.Network.Shown) != 1 {
			return false
		}
		shown = desk.st.Network.Shown[0]
		return true
	}, srv, desk)
	if shown.Name != "nas" || shown.Kakel != srv.net.info.Device {
		t.Fatalf("the desktop lists %+v", shown)
	}
	if len(srv.st.Network.Showing) != 1 || srv.st.Network.Showing[0] != machines.ID(saved.ID) {
		t.Fatalf("the server says it shows %v", srv.st.Network.Showing)
	}
	if device, _, ok := shown.ID.Shown(); !ok || device != srv.net.info.Device {
		t.Fatalf("the ID %q is not the server's FarID", shown.ID)
	}
	if desk.machines.Name(shown.ID) != "nas" {
		t.Fatalf("the desktop calls it %q", desk.machines.Name(shown.ID))
	}
	for _, h := range desk.book.Hosts() {
		if h.ID == string(shown.ID) {
			t.Fatal("the shown machine is listed with the desktop's own")
		}
	}

	// The desktop knows nas only by the server's record now.
	must(t, os.WriteFile(known, nil, 0o600))
	desk.handle(OpenOn{Machine: shown.ID})
	waitAll(t, "a terminal on nas", func() bool {
		for _, q := range desk.st.Asks {
			if len(q.Prompts) == 0 {
				t.Fatalf("opening nas asked %q: %s", q.Title, q.Text)
			}
			desk.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{sshtest.Password}})
		}
		return desk.machines.Get(shown.ID).Conn != nil
	}, srv, desk)
	if nas.Conns() == 0 {
		t.Fatal("nas was never connected to")
	}

	// The server carries streams to what it shows only, and to the
	// address it saved.
	w := desk.machines.Get(machines.NetID(srv.net.info.Device)).Window
	if w == nil {
		t.Fatal("no window on the server")
	}
	rec := strings.TrimPrefix(func() string { h, _ := desk.shownDial(shown.ID); return h }(), shownDialPrefix)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dialled := make(chan error, 1)
	go func() {
		c, err := w.Serve.DialOn(ctx, shownDialPrefix+rec, "203.0.113.9:25")
		if err == nil {
			line, rerr := bufio.NewReader(c).ReadString('\n')
			if rerr == nil && !strings.HasPrefix(line, "SSH-2.0") {
				rerr = os.ErrInvalid
			}
			err = rerr
			_ = c.Close()
		}
		dialled <- err
	}()
	waitAll(t, "a stream to what the server shows", func() bool {
		select {
		case err := <-dialled:
			must(t, err)
			return true
		default:
			return false
		}
	}, srv, desk)
	go func() {
		_, err := w.Serve.DialOn(ctx, shownDialPrefix+"0123456789abcdef0123456789abcdef", "")
		dialled <- err
	}()
	waitAll(t, "a stream to a record the server doesn't show refused", func() bool {
		select {
		case err := <-dialled:
			if err == nil {
				t.Fatal("the server carried a stream to a record it doesn't show")
			}
			return true
		default:
			return false
		}
	}, srv, desk)

	srv.handle(StopShowing{Machine: machines.ID(saved.ID)})
	waitAll(t, "nas gone from the desktop", func() bool { return len(desk.st.Network.Shown) == 0 }, srv, desk)
	if _, ok := desk.book.LookupID(string(shown.ID)); ok {
		t.Fatal("the desktop's server list still finds nas")
	}
	go func() {
		_, err := w.Serve.DialOn(ctx, shownDialPrefix+rec, "")
		dialled <- err
	}()
	waitAll(t, "a stream to nas refused once it is not shown", func() bool {
		select {
		case err := <-dialled:
			if err == nil {
				t.Fatal("the server carried a stream to a machine it stopped showing")
			}
			return true
		default:
			return false
		}
	}, srv, desk)
}

// A machine renamed on the kakel showing it is renamed on the others;
// removed there, it stops being shown.
func TestAShownMachineFollowsItsServerList(t *testing.T) {
	_, srv, desk := deskOnServer(t)
	book, err := remote.LoadBook(filepath.Join(t.TempDir(), "servers.json"))
	must(t, err)
	srv.book = book
	must(t, book.Put(remote.Host{Name: "nas", Address: "nas.lan"}, ""))
	saved, _ := book.Lookup("nas")
	srv.st.Saved = book.Hosts()
	srv.handle(ShowToKakels{Machine: machines.ID(saved.ID)})
	waitAll(t, "nas on the desktop", func() bool { return len(desk.st.Network.Shown) == 1 }, srv, desk)

	srv.handle(SaveServer{Host: remote.Host{Name: "storage", Address: "nas.lan"}, Under: "nas"})
	waitAll(t, "the new name on the desktop", func() bool {
		return len(desk.st.Network.Shown) == 1 && desk.st.Network.Shown[0].Name == "storage"
	}, srv, desk)

	srv.handle(RemoveServer{ID: machines.ID(saved.ID)})
	waitAll(t, "storage gone from the desktop", func() bool { return len(desk.st.Network.Shown) == 0 }, srv, desk)
	if len(srv.st.Network.Showing) != 0 {
		t.Fatalf("the server still shows %v", srv.st.Network.Showing)
	}
}

// Only a machine the kakel reaches itself is shown: not one behind a
// jump host, nor another kakel, nor one shared already.
func TestOnlyAMachineReachedDirectlyIsShown(t *testing.T) {
	for _, h := range []remote.Host{
		{Name: "a", Address: "a", Via: "x"},
		{Name: "w", Address: "w", Window: true},
	} {
		if showable(h) == nil {
			t.Errorf("%+v may be shown", h)
		}
	}
	if err := showable(remote.Host{Name: "nas", Address: "nas.lan"}); err != nil {
		t.Errorf("nas may not be shown: %v", err)
	}
}

// A server that showed nas is removed by the laptop. The desktop lists
// nas grey, left by the server, with no way to connect, and takes it
// over: nas becomes a machine shared with every kakel, with the host key
// the server gave, and leaves the grey list.
func TestAMachineARemovedKakelLeftIsTakenOver(t *testing.T) {
	l, srv, desk := deskOnServer(t)
	book, err := remote.LoadBook(filepath.Join(t.TempDir(), "servers.json"))
	must(t, err)
	srv.book = book
	must(t, book.Put(remote.Host{Name: "nas", Address: "nas.lan", User: "marcus"}, ""))
	saved, _ := book.Lookup("nas")
	srv.st.Saved = book.Hosts()
	srv.handle(ShowToKakels{Machine: machines.ID(saved.ID)})
	waitAll(t, "nas on the desktop", func() bool { return len(desk.st.Network.Shown) == 1 }, srv, desk)
	shown := desk.st.Network.Shown[0].ID

	if _, err := l.m.Remove(t.Context(), netmember.RemoveRequest{Device: srv.net.info.Device, Admin: l.admin}); err != nil {
		t.Fatal(err)
	}
	var left NetLeft
	waitAll(t, "nas grey on the desktop", func() bool {
		if len(desk.st.Network.Left) != 1 {
			return false
		}
		left = desk.st.Network.Left[0]
		return true
	}, desk)
	if left.Name != "nas" || left.Lost || left.From == "" {
		t.Fatalf("the desktop lists %+v", left)
	}
	if len(desk.st.Network.Shown) != 0 {
		t.Fatalf("nas is still listed under the removed server: %+v", desk.st.Network.Shown)
	}
	if _, ok := desk.book.LookupID(string(shown)); ok {
		t.Fatal("the desktop can still connect to nas through the removed server")
	}
	rec, ok := IsLeft(left.ID)
	if !ok {
		t.Fatalf("the grey card's ID is %q", left.ID)
	}
	desk.handle(TakeOverLeft{Rec: rec})
	waitAll(t, "nas taken over", func() bool {
		_, shared := sharedNamed(desk, "nas")
		return shared && len(desk.st.Network.Left) == 0 && desk.netsh.writing == 0
	}, desk)
	if h, _ := sharedNamed(desk, "nas"); h.Address != "nas.lan" || h.User != "marcus" || h.Via != "" {
		t.Fatalf("the shared nas is %+v", h)
	}
}
