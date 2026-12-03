// Package ratelimit says how much of something one connection may do:
// so much at once, and so much a second after that.
package ratelimit

import (
	"context"
	"sync"
	"time"
)

// Limit is how much of something one connection may do: so much at once,
// and so much a second after that.
type Limit struct {
	mu    sync.Mutex
	burst float64
	rate  float64
	has   float64
	at    time.Time
}

// New is a Limit of burst at once and rate a second, full to begin with.
func New(burst, rate float64) *Limit {
	return &Limit{burst: burst, rate: rate, has: burst, at: time.Now()}
}

// fill gives back what time has. mu is held.
func (l *Limit) fill() {
	now := time.Now()
	l.has = min(l.burst, l.has+now.Sub(l.at).Seconds()*l.rate)
	l.at = now
}

// Try takes n if there is that much, and reports whether it did.
func (l *Limit) Try(n float64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fill()
	if l.has < n {
		return false
	}
	l.has -= n
	return true
}

// Due is how long it is until there is n, zero when there is.
func (l *Limit) Due(n float64) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fill()
	if l.has >= n {
		return 0
	}
	return time.Duration((n - l.has) / l.rate * float64(time.Second))
}

// Left is how much there is now.
func (l *Limit) Left() float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fill()
	return l.has
}

// Wait takes n, waiting for what was not there: the far end is read no
// faster than this, and SSH's own window holds it up. It returns sooner
// when ctx ends.
func (l *Limit) Wait(ctx context.Context, n float64) {
	l.mu.Lock()
	l.fill()
	l.has -= n
	owed := -l.has
	l.mu.Unlock()
	if owed <= 0 {
		return
	}
	t := time.NewTimer(time.Duration(owed / l.rate * float64(time.Second)))
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}
