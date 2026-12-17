package app

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/settings"
)

// SetShareHere moves a share between being reached through a relay or
// a port, for people, and being reached on this computer only, by an
// agent here: the Sharing pane's This computer and An agent on this
// computer. The share is turned off first, as its way in changes; it
// keeps its name, and what it gives as far as the other kind can give
// it. Leaving This computer, Relay or Port says which way in to tick.
type SetShareHere struct {
	ID          string
	Here        bool
	Relay, Port bool
}

// setShareHere does in.
func (a *app) setShareHere(in SetShareHere) error {
	if a.settings == nil {
		return errNoSettings
	}
	if in.ID == settings.EverythingID {
		return errors.New("The " + settings.EverythingName + " share is reached through a relay or a port, never by an agent")
	}
	sh, ok := a.settings.Share(in.ID)
	if !ok {
		return fmt.Errorf("there is no share %q", in.ID)
	}
	if sh.ForAgent() == in.Here {
		return nil
	}
	if !in.Here && sh.ID == settings.AgentID {
		return errors.New("the first agent share stays on this computer; add a share with + for people")
	}
	if in.Here {
		return a.shareToAgent(sh)
	}
	return a.agentToShare(sh, in.Relay, in.Port)
}

// shareToAgent makes share sh, reached by people, one for an agent on
// this computer: off, reached here only, its terminal panes picked
// again for the agent, each read only to begin with, and its picks of
// panes not open now kept for the agent, to come back as their layout
// opens. What an agent cannot take, agentTakes says; the page asks
// before it is let go.
func (a *app) shareToAgent(sh settings.Share) error {
	if sh.On {
		if err := a.turnShare(sh.ID, false); err != nil {
			return err
		}
	}
	panes, lasting, loses := a.agentTakes(sh)
	if len(loses) > 0 {
		log.Printf("share %q lets go of %s as it becomes an agent's", sh.Name, strings.Join(loses, "; "))
	}
	host, _ := a.settings.AgentHost()
	if err := a.settings.EditShare(sh.ID, func(s *settings.Share) {
		s.Where.Here, s.Where.OnRelay, s.Where.OnPort = true, false, false
		s.What.Everything, s.ForWindow, s.Kakels, s.KakelsFor = false, false, nil, ""
		// The agent's panes are handed in below, each saved as it is;
		// the picks not open now stay, for the agent.
		s.What.Items = lasting
		if s.Agent == nil && host != "" {
			s.Agent = &settings.ShareAgent{Host: host}
		}
	}); err != nil {
		return err
	}
	// Its code was for people on the relay: the agent's is its own.
	a.forgetShareCode(sh.ID)
	if err := a.applyShares(); err != nil {
		return err
	}
	var errs []error
	for _, id := range panes {
		if err := a.sharePane(sh.ID, id); err != nil {
			errs = append(errs, err)
		}
	}
	a.nameShares(a.st.Sharing.People)
	log.Printf("share %q is for an agent on this computer now", sh.Name)
	a.showShare()
	return errors.Join(errs...)
}

// agentToShare makes agent share sh one for people, through the default
// relay where relay is set, on a port where port is: off, its agents
// put out and its code gone, its panes still picked, to watch; through
// a relay, for one-time links asking each time, unless it lets someone
// in already.
func (a *app) agentToShare(sh settings.Share, relay, port bool) error {
	if run := a.agents.shares[sh.ID]; run != nil {
		a.turnAgentOff(run)
		for id := range run.panes {
			a.dropHandover(run, id)
		}
		delete(a.agents.shares, sh.ID)
	}
	a.forgetShareCode(sh.ID)
	relayID, via := "", ""
	if r, ok := a.settings.DefaultRelay(); ok {
		relayID, via = r.ID, r.Via
	}
	if err := a.settings.EditShare(sh.ID, func(s *settings.Share) {
		s.On, s.Agent, s.Kakels, s.KakelsFor = false, nil, nil, ""
		s.Where.Here = false
		s.Where.OnRelay, s.Where.OnPort = relay || !port, port
		if s.Where.Relay == "" {
			s.Where.Relay, s.Where.RelayVia = relayID, via
		}
		if s.Where.OnRelay && s.Where.Relay == "" {
			// No relay to go through: a port, which works with none.
			s.Where.OnRelay, s.Where.OnPort = false, true
		}
		if s.Where.OnRelay && !s.Who.AllPeople && len(s.Who.People) == 0 && !s.Who.Links && !s.Who.Code {
			s.Who.Links, s.Who.Ask = true, true
		}
		for i := range s.What.Items {
			s.What.Items[i].Agent = nil
		}
		s.What.Items = slices.DeleteFunc(s.What.Items, func(it settings.ShareItem) bool { return it.Kind != settings.ItemPane })
	}); err != nil {
		return err
	}
	a.nameShares(a.st.Sharing.People)
	log.Printf("share %q is for people now", sh.Name)
	a.showShare()
	return errors.Join(a.applyShares(), a.stopListeningIfDone())
}

// agentTakes sorts what share sh gives as making it an agent's does:
// the terminal panes open now that an agent may use, which it gets;
// the picks of panes not open now that a layout brings back, which stay
// for it, read only to begin with; and the rest, which it lets go, each
// in words, for the page to name before asking.
func (a *app) agentTakes(sh settings.Share) (panes []string, lasting []settings.ShareItem, loses []string) {
	if sh.What.Everything {
		loses = append(loses, "everything it gives as you: every window, new shells, files and tunnels")
	}
	for _, it := range sh.What.Items {
		switch {
		case it.Kind == settings.ItemPane && it.Live() && a.terminal(it.ID) != nil && a.agentCannot(it.ID) == "":
			panes = append(panes, it.ID)
		case it.Kind == settings.ItemPane && !it.Live() && it.Lasts():
			may := startMay
			it.Agent = &may
			lasting = append(lasting, it)
		default:
			loses = append(loses, a.loseWords(it))
		}
	}
	return panes, lasting, loses
}

// loseWords names item it, which an agent's share cannot keep, and says
// why where that is not plain.
func (a *app) loseWords(it settings.ShareItem) string {
	quoted := strconv.Quote
	switch it.Kind {
	case settings.ItemWindow:
		if w := a.liveWin(it.ID); w != nil && it.Live() {
			return "the window " + quoted(a.pickWindowTitle(w))
		}
		title := it.Title
		if title == "" {
			title = "Window " + it.ID
		}
		return "the window " + quoted(title) + ", not open now"
	case settings.ItemFolder:
		return "the folder " + quoted(it.Path)
	case settings.ItemTunnel:
		return "a tunnel"
	}
	title := it.Title
	if t := a.titleOf(it.ID); t != "" && it.Live() {
		title = t
	}
	if title == "" {
		title = "a pane"
	} else {
		title = "the pane " + quoted(title)
	}
	switch {
	case !it.Live() || !a.has(it.ID):
		return title + ", closed"
	case a.terminal(it.ID) == nil:
		return title + ", which is not a terminal"
	}
	if why := a.agentCannot(it.ID); why != "" {
		return title + ": " + strings.ToLower(why[:1]) + why[1:]
	}
	return title
}

// agentLoses is what making share sh an agent's would let go, in words,
// for its page: none for remote access or a share that is an agent's
// already.
func (a *app) agentLoses(sh settings.Share) []string {
	if sh.ID == settings.EverythingID || sh.ForAgent() {
		return nil
	}
	_, _, loses := a.agentTakes(sh)
	return loses
}
