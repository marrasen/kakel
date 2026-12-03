package guest

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"time"
)

// What a guest's page may make of the host's terminals' sizes. Each size
// the host takes rewraps the terminal's whole history, which is kept at
// the terminal's width, and has its program redraw: a guest is let have
// sizes a large page has, and no faster than a page settles.
const (
	// mostFitCols and mostFitRows are the largest a guest may make one
	// terminal: a whole 4K screen of small text is some 550 by 150, and a
	// page lays out every pane of the window in it. A history of 5,000
	// lines at 400 columns is some 150 MB, where 1,000 columns was 390.
	mostFitCols, mostFitRows = 400, 200

	// mostFitCells is how many cells all the terminals a guest sizes may
	// have between them: twice what a 4K page holds of small text, so no
	// page that shows them is held to it. Past it, every size is made
	// smaller by the same part.
	mostFitCells = 200_000

	// A pane may change size fitBurst times at once, as a page loads and
	// lays itself out again, and after that once in fitPaneEvery. All the
	// panes of the share may, fitsBurst at once, and fitsRate a second
	// after that: as a page changes size each of its panes does.
	fitBurst     = 3
	fitPaneEvery = time.Second
	fitsBurst    = 16
	fitsRate     = 4
)

// within is c no larger than one terminal a guest sizes may be.
func (c Cells) within() Cells {
	return Cells{Cols: min(c.Cols, mostFitCols), Rows: min(c.Rows, mostFitRows)}
}

// sizesLocked are the sizes the guest has set, no larger than they may be,
// each and all of them.
func (h *Host) sizesLocked() map[string]Cells {
	want := make(map[string]Cells, len(h.fits))
	cells := 0
	for id, f := range h.fits {
		c := f.Cells.within()
		want[id] = c
		cells += c.Cols * c.Rows
	}
	if cells > mostFitCells {
		part := math.Sqrt(float64(mostFitCells) / float64(cells))
		for id, c := range want {
			want[id] = Cells{Cols: max(1, int(float64(c.Cols)*part)), Rows: max(1, int(float64(c.Rows)*part))}
		}
	}
	return want
}

// settleLocked has the sizes told of be those the guest set, as fast as
// the limits let them: what is held back is taken once it may be, and the
// latest the guest said then.
func (h *Host) settleLocked() {
	want := h.sizesLocked()
	if h.paces == nil {
		h.paces = map[string]*limit{}
	}
	if h.allPace == nil {
		h.allPace = newLimit(fitsBurst, fitsRate)
	}
	// Those that changed least lately first.
	var ids []string
	for id, c := range want {
		if had, ok := h.sized[id]; !ok || had != c {
			ids = append(ids, id)
		}
	}
	for id := range h.sized {
		if _, ok := want[id]; !ok {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b string) int { return cmp.Compare(h.pace(b).Left(), h.pace(a).Left()) })
	changed := false
	var wait time.Duration
	for _, id := range ids {
		p := h.pace(id)
		if w := max(p.Due(1), h.allPace.Due(1)); w > 0 {
			if wait == 0 || w < wait {
				wait = w
			}
			continue
		}
		p.Try(1)
		h.allPace.Try(1)
		if c, ok := want[id]; ok {
			if h.sized == nil {
				h.sized = map[string]Cells{}
			}
			h.sized[id] = c
		} else {
			delete(h.sized, id)
		}
		changed = true
	}
	if changed {
		nudge(h.wake)
	}
	at := time.Now().Add(wait)
	if wait > 0 && (h.settling == nil || at.Before(h.settleAt)) {
		if h.settling != nil {
			h.settling.Stop()
		}
		h.settleAt = at
		h.settling = time.AfterFunc(wait, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.settling = nil
			if h.phase != PhaseOver {
				h.settleLocked()
			}
		})
	}
}

// pace is how fast pane id may change size.
func (h *Host) pace(id string) *limit {
	p := h.paces[id]
	if p == nil {
		p = newLimit(fitBurst, 1/fitPaneEvery.Seconds())
		h.paces[id] = p
	}
	return p
}

// unsizeLocked takes the sizes of the panes which says off those told of
// at once, as the host takes them back: no pace holds that up.
func (h *Host) unsizeLocked(which func(id string) bool) {
	n := len(h.sized)
	maps.DeleteFunc(h.sized, func(id string, _ Cells) bool { return which(id) })
	if len(h.sized) != n {
		nudge(h.wake)
	}
}
