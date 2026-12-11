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
	// kakel -serve stands where sshd would: nothing has read the user's profile for the shells it starts, which
	// inherit the bare environment of a service (systemd --user, launchd). So the user's shell starts as a login
	// shell, as it does over ssh, and finds what ~/.profile puts on PATH.
	p, err := a.hold.Start(hold.Start{Command: cfg.Command, Dir: cfg.Dir, Env: cfg.Env, Scrollback: screen.ScrollbackLines,
		Login: true},
		cfg.Cols, cfg.Rows, a.palette)
	if err != nil {
		return nil, err
	}
	a.keepHeld(p)
	return p, nil
}

// keepHeld notes p, to be let go rather than ended as kakel ends, until p ends. Once kakel has let its shells go,
// p is let go at once.
func (a *app) keepHeld(p *hold.Pane) {
	a.heldMu.Lock()
	if a.heldGone {
		a.heldMu.Unlock()
		p.Detach()
		return
	}
	a.held = append(slices.DeleteFunc(a.held, func(h *hold.Pane) bool { return h.ID() == p.ID() }), p)
	a.heldMu.Unlock()
	go func() {
		<-p.Done()
		a.heldMu.Lock()
		a.held = slices.DeleteFunc(a.held, func(h *hold.Pane) bool { return h == p })
		a.heldMu.Unlock()
	}()
}

// letHeldGo leaves every shell the holder keeps to it, as kakel ends: before its windows close, which would end them.
func (a *app) letHeldGo() {
	a.heldMu.Lock()
	held := a.held
	a.held = nil
	a.heldGone = true
	a.heldMu.Unlock()
	a.tabs.stopped = true
	for _, p := range held {
		p.Detach()
	}
}

// openHeld brings back the shells the holder keeps, with their screens, in the windows they were in as kakel last
// ended, and the rest as tabs, and reports whether it opened any. A shell it cannot attach to is said, and left to the
// holder.
func (a *app) openHeld() (bool, error) {
	if err := a.hold.Ensure(a.ctx); err != nil {
		return false, err
	}
	switch updated, err := a.hold.Update(a.ctx); {
	case updated && err != nil:
		log.Printf("kakel's shell holder was updated to this kakel, and %v", err)
	case err != nil:
		log.Printf("kakel's shell holder was not updated to this kakel, and keeps its shells as they were: %v", err)
	case updated:
		log.Printf("kakel's shell holder was updated to this kakel, with every shell it kept")
	}
	shells, err := a.hold.List()
	if err != nil {
		return false, err
	}
	byID := make(map[string]hold.Shell, len(shells))
	for _, s := range shells {
		byID[s.ID] = s
	}
	placed, opened, err := a.openServerTabs(byID)
	if err != nil {
		return false, err
	}
	a.tabs.read = true
	for _, s := range shells {
		if placed[s.ID] {
			continue
		}
		p, ok := a.attachHeld(s, "")
		if !ok {
			continue
		}
		opened = true
		a.addPane(p.pane, p.sh, a.asked(Placement{}))
		log.Printf("brought back %q, which kakel's shell holder kept", p.pane.Title)
	}
	return opened, nil
}

// heldPane is a pane of a shell the holder kept, not yet placed.
type heldPane struct {
	pane Pane
	sh   *screen.Shell
}

// attachHeld attaches to shell s at the holder, as a new pane named name, or by its title where name is empty. A shell
// it cannot attach to is said, and false.
func (a *app) attachHeld(s hold.Shell, name string) (heldPane, bool) {
	p, err := a.hold.Attach(s.ID, screen.Cols, screen.Rows, a.palette)
	if err != nil {
		a.failed("Couldn't bring back a shell kept", fmt.Sprintf("The shell %s: %v", s.ID, err))
		return heldPane{}, false
	}
	a.keepHeld(p)
	a.next++
	id := fmt.Sprintf("p%d", a.next)
	title := name
	if title == "" {
		title = s.Title
	}
	if title == "" {
		title = a.localShellName(s.Command)
	}
	sh := screen.Open(p, a.palette, a.withLinks(a.hooks(id), id, ""))
	a.argvs[id] = withoutFolder(s.Command)
	a.noteHeld(id, p)
	return heldPane{pane: Pane{ID: id, Title: a.freeTitle(title), Named: name != ""}, sh: sh}, true
}

// putHeld adds pane p, which its window's tree places.
func (a *app) putHeld(p heldPane) {
	a.shells.Set(p.pane.ID, p.sh)
	p.pane.ShellKind = a.shellKindOf(p.pane)
	a.st.Panes = append(a.st.Panes, p.pane)
	log.Printf("brought back %q, which kakel's shell holder kept", p.pane.Title)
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
