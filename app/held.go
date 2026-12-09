package app

import (
	"fmt"
	"log"
	"slices"

	"github.com/marrasen/kakel/hold"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/session"
)

// startHeld starts the shell cfg describes through the holder, which starts first where none runs.
func (a *app) startHeld(cfg session.LocalConfig) (session.Session, error) {
	if err := a.hold.Ensure(a.ctx); err != nil {
		return nil, err
	}
	p, err := a.hold.Start(hold.Start{Command: cfg.Command, Dir: cfg.Dir, Env: cfg.Env, Scrollback: screen.ScrollbackLines},
		cfg.Cols, cfg.Rows, a.palette)
	if err != nil {
		return nil, err
	}
	a.keepHeld(p)
	return p, nil
}

// keepHeld notes p, to be let go rather than ended as kakel ends, and forgets the panes that have ended.
func (a *app) keepHeld(p *hold.Pane) {
	a.heldMu.Lock()
	defer a.heldMu.Unlock()
	a.held = append(slices.DeleteFunc(a.held, func(h *hold.Pane) bool { return h.ID() == p.ID() || over(h) }), p)
}

// over reports whether p has ended.
func over(p *hold.Pane) bool {
	select {
	case <-p.Done():
		return true
	default:
		return false
	}
}

// letHeldGo leaves every shell the holder keeps to it, as kakel ends.
func (a *app) letHeldGo() {
	a.heldMu.Lock()
	held := a.held
	a.held = nil
	a.heldMu.Unlock()
	for _, p := range held {
		p.Detach()
	}
}

// openHeld opens the shells the holder keeps, each as a tab, with their screens, and reports whether it opened any. A
// shell it cannot attach to is said, and left to the holder.
func (a *app) openHeld() (bool, error) {
	if err := a.hold.Ensure(a.ctx); err != nil {
		return false, err
	}
	shells, err := a.hold.List()
	if err != nil {
		return false, err
	}
	opened := false
	for _, s := range shells {
		p, err := a.hold.Attach(s.ID, screen.Cols, screen.Rows, a.palette)
		if err != nil {
			a.failed("Couldn't bring back a shell kept", fmt.Sprintf("The shell %s: %v", s.ID, err))
			continue
		}
		opened = true
		a.keepHeld(p)
		a.next++
		id := fmt.Sprintf("p%d", a.next)
		title := s.Title
		if title == "" {
			title = a.localShellName(s.Command)
		}
		sh := screen.Open(p, a.palette, a.withLinks(a.hooks(id), id, ""))
		a.argvs[id] = withoutFolder(s.Command)
		a.addPane(Pane{ID: id, Title: a.freeTitle(title)}, sh, a.asked(Placement{}))
		log.Printf("brought back %q, which kakel's shell holder kept", title)
	}
	return opened, nil
}

// openHeldOrFirst brings back the shells the holder keeps, or opens the first pane where it keeps none. A holder that
// cannot be reached ends kakel.
func (a *app) openHeldOrFirst() {
	found, err := a.openHeld()
	if err != nil {
		a.failed("Couldn't bring back the shells kept", err.Error())
		a.stopWith = fmt.Errorf("bring back the shells kept: %w", err)
		return
	}
	if !found {
		a.openFirstOrSay()
	}
}
