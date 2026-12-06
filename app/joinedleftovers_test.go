package app

import (
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/serve"
)

// stallingProxy passes connections on to a window until stall is
// called. From then on it holds every byte, either way, on every
// connection, the new ones too: the host hears nothing and answers
// nothing, as over a link that stalls.
type stallingProxy struct {
	addr string
	// done lets go of what is held, once the test is over.
	done chan struct{}

	mu      sync.Mutex
	stalled bool
	conns   []net.Conn
}

// newStallingProxy passes connections on to the window at to.
func newStallingProxy(t *testing.T, to string) *stallingProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &stallingProxy{addr: ln.Addr().String(), done: make(chan struct{})}
	t.Cleanup(func() {
		close(p.done)
		_ = ln.Close()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, c := range p.conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", to)
			if err != nil {
				_ = c.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, c, far)
			p.mu.Unlock()
			go p.pipe(far, c)
			go p.pipe(c, far)
		}
	}()
	return p
}

// stall holds everything from now on.
func (p *stallingProxy) stall() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stalled = true
}

func (p *stallingProxy) isStalled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stalled
}

// pipe copies from src to dst until it stalls, or either closes.
func (p *stallingProxy) pipe(dst io.WriteCloser, src io.Reader) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if p.isStalled() {
				<-p.done
				return
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			_ = dst.Close()
			return
		}
	}
}

// Leave waits for a host that does not answer only for leaveWait: then
// the connection closes anyway, and the share has ended here.
func TestLeaveGivesUpOnAHostThatDoesNotAnswer(t *testing.T) {
	a, b, addr, keyFile := joinedMachineApps(t)
	p := newStallingProxy(t, addr)
	j := joinMachineShare(t, a, b, p.addr, keyFile)
	was := leaveWait
	leaveWait = 300 * time.Millisecond
	t.Cleanup(func() { leaveWait = was })
	p.stall()
	began := time.Now()
	b.handle(LeaveShare{Share: j.Key})
	pumpBoth(t, a, b, "the share to end", func() bool {
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedOver && len(b.machines.Windows()) == 0
	})
	// Well before the connection would be found dead some other way.
	if took := time.Since(began); took > 1500*time.Millisecond {
		t.Errorf("leaving took %v, want about %v", took, leaveWait)
	}
	if got := b.st.Joined[0].Title; got != "You left" {
		t.Errorf("ended saying %q, want You left", got)
	}
}

// Leave while joining again gives up on the connection, and the card
// says it was cancelled, not that the share could not be joined.
func TestLeavingWhileJoiningSaysCancelled(t *testing.T) {
	a, b, addr, keyFile := joinedMachineApps(t)
	p := newStallingProxy(t, addr)
	j := joinMachineShare(t, a, b, p.addr, keyFile)
	b.handle(LeaveShare{Share: j.Key})
	pumpBoth(t, a, b, "the share to end", func() bool {
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedOver && len(b.machines.Windows()) == 0
	})
	// Joined again, over a link that answers nothing: it stays joining.
	p.stall()
	if err := b.rejoinShare(j.Key); err != nil {
		t.Fatalf("join again: %v", err)
	}
	b.publish()
	if got := b.st.Joined[0].Stands; got != JoinedJoining {
		t.Fatalf("joining again, it stands %v", got)
	}
	b.handle(LeaveShare{Share: j.Key})
	pumpBoth(t, a, b, "the joining to be given up", func() bool {
		b.publish()
		return b.st.Joined[0].Stands == JoinedOver
	})
	settleBoth(a, b)
	b.publish()
	if got, why := b.st.Joined[0].Title, b.st.Joined[0].Why; got != "Cancelled" || why != "" {
		t.Errorf("given up, the card says %q (%q), want Cancelled", got, why)
	}
}

// asIfByLink makes the share joined as j one this kakel came in by a
// one-time link: a link of the host's, which its key is checked by.
func asIfByLink(t *testing.T, a, b *app, j JoinedShare) *machineShare {
	t.Helper()
	ms := b.machineShareOf(j.Key)
	if ms == nil || ms.share == "" {
		t.Fatalf("no share joined as a machine: %+v", ms)
	}
	secret, err := a.shares.server.NewLink(ms.share, 0)
	if err != nil {
		t.Fatal(err)
	}
	ms.link = &secret
	return ms
}

// A share joined by a one-time link, left, stays on the card until
// removed. Join Again cannot come back to its seat, which has gone, and
// says to ask for a new link. A plain Connect to the same address is not
// stopped by it: it goes in as at first, here by this kakel's own key.
func TestALeftoverLinkShareDoesNotBlockAConnect(t *testing.T) {
	a, b, addr, keyFile := joinedMachineApps(t)
	j := joinMachineShare(t, a, b, addr, keyFile)
	ms := asIfByLink(t, a, b, j)
	if ms.back == nil {
		t.Fatal("no key handed over to come back with")
	}
	b.handle(LeaveShare{Share: j.Key})
	pumpBoth(t, a, b, "the share to end", func() bool {
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedOver && len(b.machines.Windows()) == 0
	})

	// Left, the host let go of the seat: Join Again finds it gone.
	if err := b.rejoinShare(j.Key); err != nil {
		t.Fatalf("join again: %v", err)
	}
	pumpBoth(t, a, b, "joining again to fail", func() bool {
		b.publish()
		return b.st.Joined[0].Stands == JoinedOver && b.st.Joined[0].Title != ""
	})
	if got, why := b.st.Joined[0].Title, b.st.Joined[0].Why; got != "Couldn't join" || !strings.Contains(why, "Ask for a new link") {
		t.Fatalf("joined again, the card says %q: %q; want the seat gone", got, why)
	}

	b.handle(ConnectWindow{Addr: addr, KeyFile: keyFile})
	pumpBoth(t, a, b, "the connection", func() bool {
		a.publish()
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedIn
	})
	if got := b.st.Joined[0].Why; strings.Contains(got, "Ask for a new link") {
		t.Errorf("connected, the card still says %q", got)
	}
	// Come in by its own key, it is no longer a link's: lost later, it
	// is not told to ask for a new link.
	if ms.link != nil {
		t.Error("let in by this kakel's own key, the share still counts as a link's")
	}
}

// A share joined by this kakel's key, left: Join Again says why the host
// ended the seat, rather than going in as at first.
func TestJoinAgainSaysWhyTheSeatEnded(t *testing.T) {
	a, b, addr, keyFile := joinedMachineApps(t)
	j := joinMachineShare(t, a, b, addr, keyFile)
	b.handle(LeaveShare{Share: j.Key})
	pumpBoth(t, a, b, "the share to end", func() bool {
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedOver && len(b.machines.Windows()) == 0
	})
	if err := b.rejoinShare(j.Key); err != nil {
		t.Fatalf("join again: %v", err)
	}
	pumpBoth(t, a, b, "joining again to fail", func() bool {
		b.publish()
		return b.st.Joined[0].Stands == JoinedOver && b.st.Joined[0].Title != ""
	})
	if got, why := b.st.Joined[0].Title, b.st.Joined[0].Why; got != "Couldn't join" || !strings.Contains(why, serve.GoingLeft) {
		t.Errorf("joined again, the card says %q: %q; want why the seat ended", got, why)
	}
}

// A share joined by a one-time link whose host never took a key to come
// back with: Join Again says the seat is gone, as when the host forgot
// the key, rather than trying this kakel's own keys, which the host
// would turn away as "unable to authenticate".
func TestJoinAgainByALinkWithNoKeyKept(t *testing.T) {
	a, b, addr, keyFile := joinedMachineApps(t)
	j := joinMachineShare(t, a, b, addr, keyFile)
	ms := asIfByLink(t, a, b, j)
	b.handle(LeaveShare{Share: j.Key})
	pumpBoth(t, a, b, "the share to end", func() bool {
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedOver && len(b.machines.Windows()) == 0
	})
	ms.back = nil
	if err := b.rejoinShare(j.Key); !errors.Is(err, remote.ErrSeatGone) {
		t.Fatalf("join again: %v, want %v", err, remote.ErrSeatGone)
	}
	b.publish()
	got := b.st.Joined[0]
	if got.Stands != JoinedOver || got.Title != "Couldn't join" || !strings.Contains(got.Why, "Ask for a new link") {
		t.Errorf("the card stands %v saying %q: %q; want the seat gone", got.Stands, got.Title, got.Why)
	}
	if b.machines.Get(ms.id).Dialing != nil {
		t.Error("it dialled anyway")
	}
}

// Which share a connection is: what the host says, or else the one it
// was reached for, unless the host says plainly it is none.
func TestShareSaid(t *testing.T) {
	cannot := errors.New("serve: that kakel does not say which share")
	notOne := errors.Join(serve.ErrNotAShare, errors.New("remote access"))
	for _, c := range []struct {
		name   string
		said   string
		err    error
		known  string
		byLink bool
		want   string
	}{
		{"said", "s1", nil, "s2", false, "s1"},
		{"remote access", "", notOne, "s2", false, ""},
		{"a link's, whatever the host says", "", notOne, "s2", true, "s2"},
		{"a link's, when the host cannot say", "", cannot, "s2", true, "s2"},
		{"joined before, when the host cannot say", "", cannot, "s2", false, "s2"},
		{"nothing known, when the host cannot say", "", cannot, "", false, ""},
		{"nothing said", "", nil, "s2", false, ""},
	} {
		if got := shareSaid(c.said, c.err, c.known, c.byLink); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// What is told the host over one connection reaches it in the order it
// was said, one at a time.
func TestTheSayQueueKeepsOrder(t *testing.T) {
	var ms machineShare
	s := &serve.Window{}
	var mu sync.Mutex
	var got []int
	release, done := make(chan struct{}), make(chan struct{})
	ms.sayTo(s).send(func() {
		<-release
		mu.Lock()
		got = append(got, 0)
		mu.Unlock()
	})
	for i := 1; i < 20; i++ {
		ms.sayTo(s).send(func() {
			mu.Lock()
			got = append(got, i)
			mu.Unlock()
		})
	}
	ms.sayTo(s).send(func() { close(done) })
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the queue never ran out")
	}
	mu.Lock()
	defer mu.Unlock()
	for i, n := range got {
		if n != i {
			t.Fatalf("ran %v, want 0 to 19 in order", got)
		}
	}
	if len(got) != 20 {
		t.Fatalf("ran %v, want 0 to 19", got)
	}
}

// What is told the host over a new connection does not wait behind what
// was told it over the last, which may never answer.
func TestANewConnectionIsNotHeldUpByTheLast(t *testing.T) {
	var ms machineShare
	old, now := &serve.Window{}, &serve.Window{}
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	ms.sayTo(old).send(func() { <-stuck })
	ran := make(chan struct{})
	q := ms.sayTo(now)
	q.send(func() { close(ran) })
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("what was said over the new connection waited behind the old one")
	}
	if ms.sayTo(now) != q {
		t.Error("one connection was given two queues")
	}
}
