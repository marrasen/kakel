package agent

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Shares of another kakel's.
//
// The user may let an agent on another of their kakels use a share. The
// kakel with the panes, the home, tells the other which codes it would
// take, by tag. The agent there uses kakel -mcp as on any computer,
// which finds that computer's kakel by its port file and gives it the
// code. That kakel does not know the code, so it finds the home by the
// code's tag (Config.Far) and passes on to it, over a connection of its
// own, the use and each request for a pane of that share after. The home
// serves the connection as it serves an agent of its own (Server.Take),
// and it alone decides what is allowed.
//
// A share and its panes are named by numbers each kakel counts itself,
// so the kakel between gives the share a number of its own, and puts
// each name right on its way through.

// firstFar is where the ids of other kakels' shares start: far above
// those a window counts for its own, so the two are never the same.
const firstFar = 1 << 40

// CodeTag is what a kakel offers a share to the kakel called at by, in
// place of its code. The code is twenty random bytes, so nobody finds it
// from the tag. at, its device ID, is in it so a kakel given a tag cannot
// offer it on to another, to be sent the code there.
func CodeTag(code, at string) string {
	sum := sha256.Sum256([]byte("kakel agent share\x00" + at + "\x00" + strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

// farPatience is how long another kakel has to answer each question, and
// FarReach how long Config.Far may take to reach it. A use asks three
// times at most, after it reached it, and all of that has to end before
// kakel -mcp runs out of patience with this kakel: it would hang up, and
// the agent lose its panes here too.
const (
	farPatience = 6 * time.Second
	FarReach    = 6 * time.Second
)

// farShare is a share of another kakel's that one agent holds.
type farShare struct {
	// id is the share's id here, and theirs its id on the kakel c
	// reaches.
	id, theirs uint64
	c          *Client
	tag        string
}

// errFarGone is what an agent is told once the kakel with the panes does
// not answer.
var errFarGone = errors.New("the kakel with this pane was disconnected, or the user stopped sharing it: use the same code again in a moment, and if that fails ask the user for the code")

// ours is a pane's name on the other kakel as it is named here.
func (f *farShare) ours(pane string) string { return renamed(pane, f.id) }

// renamed is pane's name with its share's id made id.
func renamed(pane string, id uint64) string {
	if _, n, ok := strings.Cut(pane, "."); ok {
		return strconv.FormatUint(id, 10) + "." + n
	}
	return pane
}

// farOf is the share of another kakel's that pane is in, nil for none
// this agent holds.
func (h *held) farOf(pane string) *farShare {
	id, ok := ShareOf(pane)
	if !ok {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.far[id]
}

// farBy is the share this agent used the code with tag for before.
func (h *held) farBy(tag string) *farShare {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, f := range h.far {
		if f.tag == tag {
			return f
		}
	}
	return nil
}

// addFar holds f, and says whether it could: not once the agent left.
func (h *held) addFar(f *farShare) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.over {
		return false
	}
	if h.far == nil {
		h.far = map[uint64]*farShare{}
	}
	h.far[f.id] = f
	return true
}

// dropFar lets go of f, and closes the connection to its kakel.
func (h *held) dropFar(f *farShare) {
	h.mu.Lock()
	if h.far[f.id] == f {
		delete(h.far, f.id)
	}
	h.mu.Unlock()
	_ = f.c.Close()
}

// closeFar lets go of every share of another kakel's, as the agent
// leaves or the window closes, and takes no more. A request being passed
// on ends with it.
func (h *held) closeFar() {
	h.mu.Lock()
	far := h.far
	h.far, h.over = nil, true
	h.mu.Unlock()
	for _, f := range far {
		_ = f.c.Close()
	}
}

// useFar uses code on the kakel that offers its share here. unknown is
// what this window said of the code, for one nobody offers.
func (s *Server) useFar(code string, held *held, unknown error) said {
	tag := CodeTag(code, "")
	f := held.farBy(tag)
	if f != nil && f.c.Gone() {
		held.dropFar(f)
		f = nil
	}
	if f != nil {
		// Used before: the panes are asked for again, over the connection
		// there is.
		sh, err := f.c.Use(code)
		switch {
		case err == nil:
			f.theirs = sh.ID
			return f.opened(sh)
		case !f.c.Gone():
			return said{Error: err.Error()}
		}
		held.dropFar(f)
	}
	c, err := s.cfg.Far(code)
	if err != nil {
		return said{Error: err.Error()}
	}
	if c == nil {
		return said{Error: unknown.Error()}
	}
	sh, err := c.Use(code)
	if err != nil {
		_ = c.Close()
		return said{Error: err.Error()}
	}
	s.mu.Lock()
	if s.nextFar < firstFar {
		s.nextFar = firstFar
	}
	s.nextFar++
	f = &farShare{id: s.nextFar, theirs: sh.ID, c: c, tag: tag}
	s.mu.Unlock()
	if !held.addFar(f) {
		_ = c.Close()
		return said{Error: ErrShareOver.Error()}
	}
	return f.opened(sh)
}

// opened is the answer to a use of f, whose kakel said sh.
func (f *farShare) opened(sh Share) said {
	return said{Share: &Share{ID: f.id, Panes: f.mine(sh.Panes)}}
}

// mine are panes of the other kakel's as they are named here.
func (f *farShare) mine(panes []Pane) []Pane {
	out := make([]Pane, 0, len(panes))
	for _, p := range panes {
		p.ID = f.ours(p.ID)
		out = append(out, p)
	}
	return out
}

// farPanes are the panes of every share of another kakel's this agent
// holds. A kakel that has gone takes its share with it, as a share the
// user ended does, and keeps the others from nobody.
func (h *held) farPanes() []Pane {
	h.mu.Lock()
	far := make([]*farShare, 0, len(h.far))
	for _, f := range h.far {
		far = append(far, f)
	}
	h.mu.Unlock()
	slices.SortFunc(far, func(x, y *farShare) int { return cmp.Compare(x.id, y.id) })
	// All at once, so several that do not answer take no longer than one.
	got := make([][]Pane, len(far))
	var asking sync.WaitGroup
	for i, f := range far {
		asking.Go(func() {
			panes, err := f.c.Panes()
			if err != nil {
				log.Printf("agent: list the panes of another kakel's share %d: %v", f.id, err)
				if f.c.Gone() {
					h.dropFar(f)
				}
				return
			}
			got[i] = f.mine(panes)
		})
	}
	asking.Wait()
	return slices.Concat(got...)
}

// passOn asks the kakel with far's panes what the agent asked here, and
// gives back what it said.
func (s *Server) passOn(want ask, far *farShare, held *held) said {
	named := want.Pane
	want.Pane = renamed(named, far.theirs)
	got, err := far.c.say(want)
	if err != nil {
		if far.c.Gone() {
			log.Printf("agent: the kakel sharing pane %s: %v", named, err)
			held.dropFar(far)
			return said{Error: fmt.Sprintf("%q: %v", named, errFarGone)}
		}
		// Its words name the pane as it does.
		return said{Error: strings.ReplaceAll(err.Error(), strconv.Quote(want.Pane), strconv.Quote(named))}
	}
	if got.Pane != nil {
		got.Pane.ID = far.ours(got.Pane.ID)
	}
	return got
}
