package app

import (
	"errors"
	"fmt"
	"log"
	"slices"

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
		return errors.New("remote access is reached through a port or a relay, not by an agent")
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
// again for the agent, each read only to begin with.
func (a *app) shareToAgent(sh settings.Share) error {
	if sh.On {
		if err := a.turnShare(sh.ID, false); err != nil {
			return err
		}
	}
	var panes []string
	for _, it := range sh.What.Items {
		if it.Kind == settings.ItemPane && it.Live() && a.terminal(it.ID) != nil {
			panes = append(panes, it.ID)
		}
	}
	host, _ := a.settings.AgentHost()
	if err := a.settings.EditShare(sh.ID, func(s *settings.Share) {
		s.Where.Here, s.Where.OnRelay, s.Where.OnPort = true, false, false
		s.What.Everything, s.ForWindow = false, false
		// The agent's panes are handed in below, each saved as it is.
		s.What.Items = nil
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
		if why := a.agentCannot(id); why != "" {
			continue
		}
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
		s.On, s.Agent = false, nil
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
