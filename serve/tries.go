package serve

import (
	"errors"
	"net"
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

// mostTries is how many counts are kept before the stale ones are let
// go of.
const mostTries = 1024

// tryCode counts a sign-in by share's code from addr, or refuses it as
// one too many. An address it cannot tell the host of is counted only
// to the share.
func (s *Server) tryCode(share string, addr net.Addr) error {
	host := ""
	if addr != nil {
		if h, _, err := net.SplitHostPort(addr.String()); err == nil {
			host = h
		}
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.codeTries == nil {
		s.codeTries = map[string]*tries{}
	}
	if len(s.codeTries) > mostTries {
		for k, t := range s.codeTries {
			if t.stale(max(s.triesFrom.quiet, s.triesTo.quiet), now) {
				delete(s.codeTries, k)
			}
		}
	}
	get := func(k string) *tries {
		t := s.codeTries[k]
		if t == nil {
			t = &tries{}
			s.codeTries[k] = t
		}
		return t
	}
	to := get("to\x00" + share)
	var from *tries
	if host != "" {
		from = get("from\x00" + share + "\x00" + host)
	}
	if !to.ok(now) || (from != nil && !from.ok(now)) {
		return errors.New("serve: too many sign-ins by that code, try again later")
	}
	to.count(s.triesTo, now)
	if from != nil {
		from.count(s.triesFrom, now)
	}
	return nil
}
