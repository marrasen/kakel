package guest

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestAVersionIsReadBack(t *testing.T) {
	for _, c := range []struct {
		says string
		want int
	}{
		{version(Protocol), Protocol},
		{version(7), 7},
		{"SSH-2.0-kakel", 0},
		{"SSH-2.0-kakel_", 0},
		{"SSH-2.0-kakel_0", 0},
		{"SSH-2.0-kakel_-1", 0},
		{"SSH-2.0-kakel_01", 0},
		{"SSH-2.0-kakel_1x", 0},
		{"SSH-2.0-OpenSSH_9.6", 0},
		{"SSH-2.0-kakel_2 a comment", 2},
		{"SSH-2.0-kakel_ 2", 0},
		{"SSH-2.0-kakel a comment", 0},
	} {
		if got := protocolOf([]byte(c.says)); got != c.want {
			t.Errorf("%q is read as %d, want %d", c.says, got, c.want)
		}
	}
	if v := version(Protocol); strings.Contains(strings.TrimPrefix(v, "SSH-2.0-"), "-") {
		t.Errorf("%q has a minus sign in its name", v)
	}
}

// versioned dials r's host as a guest that speaks protocol.
func (r *rig) versioned(k Key, protocol int) (*Session, error) {
	return Dial(context.Background(), r.dial(), Options{Secret: r.host.Secret(), Key: k, protocol: protocol})
}

// otherVersion checks err is a *VersionError of host and guest.
func otherVersion(t *testing.T, err error, host, guest int) *VersionError {
	t.Helper()
	var v *VersionError
	if !errors.Is(err, ErrOtherVersion) || !errors.As(err, &v) {
		t.Fatalf("the guest was told %v", err)
	}
	if v.Host != host || v.Guest != guest {
		t.Fatalf("the guest was told host %d and guest %d, want %d and %d", v.Host, v.Guest, host, guest)
	}
	return v
}

func TestEndsOfOneVersionTalk(t *testing.T) {
	r := newRig(t, false)
	s := r.in(key(t))
	if s.protocol != Protocol {
		t.Errorf("the guest speaks %d", s.protocol)
	}
}

func TestAGuestRefusesAHostFromBeforeNumbers(t *testing.T) {
	// In memory, which hands the connection over after this is set.
	r := newRig(t, true)
	r.host.protocol = -1
	_, err := r.guest(key(t))
	if v := otherVersion(t, err, 0, Protocol); !v.HostOlder() {
		t.Error("it says the host is the newer")
	}
	// Nothing was spent: one as old as the host joins with the link.
	s, err := r.versioned(key(t), -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Join(context.Background(), "Guest", ""); err != nil {
		t.Fatal(err)
	}
}

func TestAGuestRefusesANewerHost(t *testing.T) {
	// In memory, which hands the connection over after this is set.
	r := newRig(t, true)
	r.host.protocol = Protocol + 1
	_, err := r.guest(key(t))
	if v := otherVersion(t, err, Protocol+1, Protocol); v.HostOlder() {
		t.Error("it says the host is the older")
	}
	s, err := r.versioned(key(t), Protocol+1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Join(context.Background(), "Guest", ""); err != nil {
		t.Fatal(err)
	}
}

func TestANewerGuestRefusesTheHost(t *testing.T) {
	r := newRig(t, false)
	_, err := r.versioned(key(t), Protocol+1)
	if v := otherVersion(t, err, Protocol, Protocol+1); !v.HostOlder() {
		t.Error("it says the host is the newer")
	}
	r.in(key(t))
}

// A guest that does not check, as a browser's from before numbers, is
// told by the host, which spends nothing.
func TestTheHostTellsAGuestOfAnotherVersion(t *testing.T) {
	r := newRig(t, false)
	_, err := r.versioned(key(t), -1)
	_ = otherVersion(t, err, Protocol, 0)
	r.until("the host reports it", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.errs) > 0 && strings.Contains(r.errs[0].Error(), "another version")
	})

	// And one that says a newer number, in what any version can read.
	link, err := r.host.Secret().linkKey()
	if err != nil {
		t.Fatal(err)
	}
	nc := r.dial()
	conn, chans, reqs, err := ssh.NewClientConn(nc, "", &ssh.ClientConfig{
		Config:            algorithms(),
		User:              userGuest,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(link)},
		HostKeyAlgorithms: keyAlgorithms,
		HostKeyCallback:   func(string, net.Addr, ssh.PublicKey) error { return nil },
		ClientVersion:     version(Protocol + 1),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	go ssh.DiscardRequests(reqs)
	go func() {
		for nch := range chans {
			_ = nch.Reject(ssh.Prohibited, "no")
		}
	}()
	ch, chReqs, err := conn.OpenChannel(chanControl, nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(chReqs)
	kind, body, err := readFrame(ch, controlToGuest, nil)
	if err != nil {
		t.Fatal(err)
	}
	var e ended
	if kind != frameEnded || json.Unmarshal(body, &e) != nil || e.Reason != ReasonOtherVersion || e.Protocol != Protocol {
		t.Fatalf("the host said %v %s", kind, body)
	}

	r.in(key(t))
}

// A guest that has joined, and comes again with the same key from a kakel
// of another version, is refused, and the one that is in stays in.
func TestTheSameKeyOfAnotherVersionTakesNothingOver(t *testing.T) {
	r := newRig(t, true)
	k := key(t)
	s := r.in(k)
	r.publish(terminals(true, "p1"))
	r.until("the state reaches the guest", func() bool { return len(s.View().State.Panes) == 1 })

	_, err := r.versioned(k, Protocol+1)
	if !errors.Is(err, ErrOtherVersion) {
		t.Fatalf("the guest was told %v", err)
	}
	_, err = r.versioned(k, -1)
	_ = otherVersion(t, err, Protocol, 0)

	select {
	case <-s.Done():
		t.Fatalf("the guest that was in was told %v", s.Err())
	default:
	}
	r.publish(terminals(true, "p1", "p2"))
	r.until("the next state reaches the guest", func() bool { return len(s.View().State.Panes) == 2 })
	if st := r.host.Status(); !st.Here || st.Phase != PhaseIn {
		t.Errorf("the host has %+v", st)
	}
	if s.Err() != nil {
		t.Errorf("the guest that was in was told %v", s.Err())
	}
}
