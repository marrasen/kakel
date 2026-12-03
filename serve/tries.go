package serve

import (
	"errors"
	"net"
	"net/netip"
	"time"
)

// Sign-ins by a code are slowed down once there are many of them.
//
// A code lets in any key at all, so nothing but the code stands between
// a stranger and a seat, and every seat may ask the user. Whoever checks
// the code before the CodeDoor may limit guesses too; serve does not
// count on it. It counts the sign-ins by each share's code, from each
// address and in all, and once there have been more than a few without
// a quiet spell, each next one has to wait longer, up to a most.

// tryRule is how many sign-ins are let through freely, and how long the
// next has to wait after that.
type tryRule struct {
	// free are let through without waiting, and counting starts again
	// once none has come for quiet.
	free  int
	quiet time.Duration
	// first is the first wait, doubled for each sign-in after, up to
	// most.
	first, most time.Duration
}

// The rules for sign-ins by a code: from one address, and to one share
// from anywhere, which is looser, as a relay may hide the addresses.
var (
	codeTriesFrom = tryRule{free: 5, quiet: time.Minute, first: time.Second, most: 30 * time.Second}
	codeTriesTo   = tryRule{free: 20, quiet: time.Minute, first: 250 * time.Millisecond, most: 5 * time.Second}
)

// tries is the count for one address, or one share.
type tries struct {
	n          int
	last, next time.Time
}

// ok reports whether a sign-in may come now.
func (t *tries) ok(now time.Time) bool { return !now.Before(t.next) }

// count counts a sign-in that came now by rule r.
func (t *tries) count(r tryRule, now time.Time) {
	if now.Sub(t.last) >= r.quiet {
		t.n = 0
	}
	t.n++
	t.last = now
	if over := t.n - r.free; over > 0 {
		wait := r.most
		if over <= 30 {
			wait = min(r.first<<(over-1), r.most)
		}
		t.next = now.Add(wait)
	}
}

// stale reports whether t says nothing any more, once quiet for quiet.
func (t *tries) stale(quiet time.Duration, now time.Time) bool {
	return t.ok(now) && now.Sub(t.last) >= quiet
}

// mostTries is how many counts are kept at most. Only a sign-in let
// through makes a count, and the share's own count lets few through a
// minute, so the table seldom gets near it.
const mostTries = 1024

// tryCode counts a sign-in by share's code from addr, or refuses it as
// one too many. An address it cannot tell the host of is counted only
// to the share.
//
// A refused sign-in counts nothing and makes no count. When the table is
// full, the counts that say nothing any more are let go of; one still
// making callers wait never is, and a sign-in that would need a count
// with no room left for it is refused.
func (s *Server) tryCode(share string, addr net.Addr) error {
	host := hostOf(addr)
	tooMany := errors.New("serve: too many sign-ins by that code, try again later")
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := []string{"to\x00" + share}
	if host != "" {
		keys = append(keys, "from\x00"+share+"\x00"+host)
	}
	missing := 0
	for _, k := range keys {
		t := s.codeTries[k]
		if t == nil {
			missing++
			continue
		}
		if !t.ok(now) {
			return tooMany
		}
	}
	if missing > 0 && len(s.codeTries)+missing > mostTries {
		quiet := max(s.triesFrom.quiet, s.triesTo.quiet)
		for k, t := range s.codeTries {
			if t.stale(quiet, now) {
				delete(s.codeTries, k)
			}
		}
		if len(s.codeTries)+missing > mostTries {
			return tooMany
		}
	}
	if s.codeTries == nil {
		s.codeTries = map[string]*tries{}
	}
	for i, k := range keys {
		t := s.codeTries[k]
		if t == nil {
			t = &tries{}
			s.codeTries[k] = t
		}
		r := s.triesTo
		if i > 0 {
			r = s.triesFrom
		}
		t.count(r, now)
	}
	return nil
}

// hostOf is the machine at addr, as tryCode counts it, or "" when it
// cannot be told. An address through a relay names it with FarHost, as
// its String is for people; "" there is the relay saying it could not
// tell, which is never read as the relay's own.
func hostOf(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	h := ""
	if far, ok := addr.(interface{ FarHost() string }); ok {
		h = far.FarHost()
	} else if host, _, err := net.SplitHostPort(addr.String()); err == nil {
		h = host
	}
	return countedAs(h)
}

// countedAs is the address a sign-in from host is counted under: an IPv6
// address by its /64, which one stranger has all of, as the relay counts
// it too.
func countedAs(host string) string {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	if p, err := ip.Prefix(64); err == nil {
		return p.String()
	}
	return host
}
