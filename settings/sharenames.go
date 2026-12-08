package settings

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
)

// Names made up for shares.
//
// A share's name is optional. One nobody typed is made up from what the
// share is (kakel's app does that, as it knows the windows' and panes'
// titles and the people's names), and follows it as it changes, until
// the first time somebody joins: from then on it stays, so a guest's
// name for the share does not change under them. A name typed is never
// replaced.
//
// The made-up name is kept as the share's Name, as any name, so a kakel
// that knows nothing of made-up names (v0.12.2-beta.28) shows it as it
// is. Which names are made up, and which of those are frozen, is kept
// in a table of its own at the top of the file, shareNames: an older
// kakel turns the whole file away for a field it does not know inside a
// share, but keeps one at the top level and writes it back. A name that
// is not the one the table says was made up was typed, by this kakel or
// an older one, and is kept.

// ShareNamed is what the table keeps of a share whose name was made up.
type ShareNamed struct {
	// Made is the name made up last, which the share has while it is
	// not renamed by hand.
	Made string `json:"made"`
	// Frozen says somebody joined the share: Made stays as it is.
	Frozen bool `json:"frozen,omitempty"`
}

// FirstShareName is what a new share is called before anything about it
// is chosen: Share and the lowest number no other share has.
const FirstShareName = "Share"

// AgentShareName is what an agent share is called before a pane is
// picked for it, and the start of its made-up name after: Agent:
// "make test".
const AgentShareName = "Agent"

// oldAgentName is how an older kakel named its agent shares, none of
// them typed: Share with Agent, Share with Agent 2 and on.
var oldAgentName = regexp.MustCompile(`^` + regexp.QuoteMeta(AgentName) + `( [0-9]+)?$`)

// ShareNameMade reports whether the share with id has a made-up name,
// and whether that name is frozen.
func (s *Settings) ShareNameMade(id string) (made, frozen bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nameMade(&s.have, id)
}

// nameMade reports whether the share with id in f has a made-up name,
// and whether that name is frozen.
func nameMade(f *stored, id string) (made, frozen bool) {
	i := shareAt(f.Shares, id)
	n, ok := f.ShareNames[id]
	if i < 0 || !ok || f.Shares[i].Name != n.Made {
		return false, false
	}
	return true, n.Frozen
}

// FrozenShareName is the name the share with id was frozen at, kept
// even after a name was typed over it, so clearing the typed name goes
// back to it; "" for none.
func (s *Settings) FrozenShareName(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n, ok := s.have.ShareNames[id]; ok && n.Frozen {
		return n.Made
	}
	return ""
}

// PutMadeShareNames gives each share in names whose name is made up,
// and not frozen, the name made up for it now, and saves, only when one
// changed. A share with a typed name or a frozen one keeps it.
func (s *Settings) PutMadeShareNames(names map[string]string) error {
	s.mu.Lock()
	changed := false
	for id, name := range names {
		if made, frozen := nameMade(&s.have, id); made && !frozen && name != "" && s.have.Shares[shareAt(s.have.Shares, id)].Name != name {
			changed = true
		}
	}
	s.mu.Unlock()
	if !changed {
		return nil
	}
	return s.put(func(f *stored) {
		f.Shares, f.ShareNames = slices.Clone(f.Shares), maps.Clone(f.ShareNames)
		for id, name := range names {
			if made, frozen := nameMade(f, id); made && !frozen && name != "" {
				f.Shares[shareAt(f.Shares, id)].Name = name
				f.ShareNames[id] = ShareNamed{Made: name}
			}
		}
	})
}

// FreezeShareName keeps the made-up name of the share with id as it is
// from now on, and saves. A typed name, or one frozen already, is left.
func (s *Settings) FreezeShareName(id string) error {
	s.mu.Lock()
	made, frozen := nameMade(&s.have, id)
	s.mu.Unlock()
	if !made || frozen {
		return nil
	}
	return s.put(func(f *stored) {
		if made, frozen := nameMade(f, id); made && !frozen {
			f.ShareNames = maps.Clone(f.ShareNames)
			f.ShareNames[id] = ShareNamed{Made: f.ShareNames[id].Made, Frozen: true}
		}
	})
}

// RenameShare calls the share with id name, as typed, and saves. An
// empty name goes back to a made-up one: made, the name made up for it
// now, or the name it was frozen at, if it was.
func (s *Settings) RenameShare(id, name, made string) error {
	return s.put(func(f *stored) {
		i := shareAt(f.Shares, id)
		if i < 0 {
			return
		}
		f.Shares, f.ShareNames = slices.Clone(f.Shares), maps.Clone(f.ShareNames)
		was, had := f.ShareNames[id]
		switch {
		case name != "":
			f.Shares[i].Name = name
			if had && !was.Frozen {
				// Not frozen, the made-up name is made up afresh if the
				// typed one is cleared.
				delete(f.ShareNames, id)
			}
		case had && was.Frozen:
			f.Shares[i].Name = was.Made
		default:
			if made == "" {
				made = firstName(f.Shares, id, FirstShareName)
			}
			f.Shares[i].Name = made
			if f.ShareNames == nil {
				f.ShareNames = map[string]ShareNamed{}
			}
			f.ShareNames[id] = ShareNamed{Made: made}
		}
	})
}

// firstName is base and the lowest number no share but the one with id
// is called by: Share 1, Share 2 and on.
func firstName(shares []Share, id, base string) string {
	taken := map[string]bool{}
	for _, sh := range shares {
		if sh.ID != id {
			taken[sh.Name] = true
		}
	}
	n := 1
	for taken[base+" "+strconv.Itoa(n)] {
		n++
	}
	return base + " " + strconv.Itoa(n)
}

// freeName is base, or base and the lowest number from 2 no share but
// the one with id is called by: Agent, Agent 2 and on.
func freeName(shares []Share, id, base string) string {
	taken := map[string]bool{}
	for _, sh := range shares {
		if sh.ID != id {
			taken[sh.Name] = true
		}
	}
	if !taken[base] {
		return base
	}
	n := 2
	for taken[base+" "+strconv.Itoa(n)] {
		n++
	}
	return base + " " + strconv.Itoa(n)
}

// madeNameFor marks sh, about to be added to f, as named by a made-up
// name, made.
func madeNameFor(f *stored, sh *Share, made string) {
	sh.Name = made
	f.ShareNames = maps.Clone(f.ShareNames)
	if f.ShareNames == nil {
		f.ShareNames = map[string]ShareNamed{}
	}
	f.ShareNames[sh.ID] = ShareNamed{Made: made}
}

// moveShareNames tidies the table of made-up names as the file is read:
// a share gone takes its line with it, and an agent share an older
// kakel named, Share with Agent and a number, has a made-up name, as
// nobody typed it.
func moveShareNames(f *stored) {
	var out map[string]ShareNamed
	for _, sh := range f.Shares {
		n, ok := f.ShareNames[sh.ID]
		if !ok && sh.ForAgent() && oldAgentName.MatchString(sh.Name) {
			n, ok = ShareNamed{Made: sh.Name}, true
		}
		if !ok {
			continue
		}
		if out == nil {
			out = map[string]ShareNamed{}
		}
		out[sh.ID] = n
	}
	f.ShareNames = out
}
