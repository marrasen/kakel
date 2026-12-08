package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
//
// A share with a typed name has a line too once somebody joins it, frozen
// with no name made up: clearing the typed name then makes one up and
// freezes it at once, as somebody has been in.
//
// Each line also keeps Of, a stamp of the share it was written for. An
// older kakel keeps the table as it is, but may change or remove a share
// and give its id to a new one; a line whose share no longer matches its
// stamp is dropped as the file is read, and the share's name is then
// taken as typed, which is kept.
//
// The stamp cannot catch every new share on a reused id: one made with
// the same settings as the share removed, and typed as that share's
// made-up name, matches it, and is taken as made up. Nothing changes
// for the user then: the name stays what they see until something is
// picked for the share, and then follows it as a made-up name would.

// ShareNamed is what the table keeps of a share whose name was made up.
type ShareNamed struct {
	// Made is the name made up last, which the share has while it is
	// not renamed by hand.
	Made string `json:"made"`
	// Frozen says somebody joined the share: Made stays as it is. With
	// Made empty, the share's name was typed when they did.
	Frozen bool `json:"frozen,omitempty"`
	// Of is a stamp of the share the line was written for: see
	// shareStamp.
	Of string `json:"of,omitempty"`
}

// stamped is what a share's stamp is made of: these fields of Share, by
// name, and no others. Never add a field here or take one out without a
// migration that restamps every line: each stamp in every file would
// stop matching, and every made-up name would quietly turn typed. A
// field added to Share is left out of the stamp; one added inside a
// type here changes the stamp unless it is left out of the file when
// empty (TestTheStampIsMadeOfFixedFields guards both).
type stamped struct {
	ID          string      `json:"id"`
	Where       ShareWhere  `json:"where"`
	Who         ShareWho    `json:"who"`
	What        ShareWhat   `json:"what"`
	May         ShareMay    `json:"may"`
	SizeBy      string      `json:"sizeBy,omitempty"`
	AwayMinutes int         `json:"awayMinutes,omitempty"`
	Agent       *ShareAgent `json:"agent,omitempty"`
}

// shareStamp is a short stamp of what sh is, from the fields in stamped:
// not its name, nor what changes by itself, whether it is on and
// whether its picks were lost.
func shareStamp(sh Share) string {
	// Through the file and back first, as it is when read: an empty
	// list left out of the file comes back as none.
	raw, err := json.Marshal(sh)
	if err != nil {
		return ""
	}
	var read Share
	if json.Unmarshal(raw, &read) == nil {
		sh = read
	}
	raw, err = json.Marshal(stamped{
		ID: sh.ID, Where: sh.Where, Who: sh.Who, What: sh.What, May: sh.May,
		SizeBy: sh.SizeBy, AwayMinutes: sh.AwayMinutes, Agent: sh.Agent,
	})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:6])
}

// stampShareNames stamps each line of the table with the share it is for
// as it is now, as the file is written.
func stampShareNames(f *stored) {
	cloned := false
	for id, n := range f.ShareNames {
		i := shareAt(f.Shares, id)
		if i < 0 {
			continue
		}
		if of := shareStamp(f.Shares[i]); of != n.Of {
			if !cloned {
				f.ShareNames, cloned = maps.Clone(f.ShareNames), true
			}
			n.Of = of
			f.ShareNames[id] = n
		}
	}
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
	if i < 0 || !ok || n.Made == "" || f.Shares[i].Name != n.Made {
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
// from now on, and saves. A share with a typed name is marked as joined,
// so a name made up when the typed one is cleared is frozen at once. A
// share frozen already is left.
func (s *Settings) FreezeShareName(id string) error {
	s.mu.Lock()
	need := needsFreeze(&s.have, id)
	s.mu.Unlock()
	if !need {
		return nil
	}
	return s.put(func(f *stored) {
		if !needsFreeze(f, id) {
			return
		}
		n := ShareNamed{Frozen: true}
		if made, _ := nameMade(f, id); made {
			n.Made = f.ShareNames[id].Made
		}
		f.ShareNames = maps.Clone(f.ShareNames)
		if f.ShareNames == nil {
			f.ShareNames = map[string]ShareNamed{}
		}
		f.ShareNames[id] = n
	})
}

// UnfreezeShareName lets the made-up name of the share with id follow
// the share again, as before anybody joined, and saves: for a share
// taken for something new, with nobody in it. A typed name stays, and
// a share whose name is not frozen is left.
func (s *Settings) UnfreezeShareName(id string) error {
	s.mu.Lock()
	need := needsUnfreeze(&s.have, id)
	s.mu.Unlock()
	if !need {
		return nil
	}
	return s.put(func(f *stored) {
		if !needsUnfreeze(f, id) {
			return
		}
		f.ShareNames = maps.Clone(f.ShareNames)
		if n := f.ShareNames[id]; n.Made != "" {
			f.ShareNames[id] = ShareNamed{Made: n.Made}
		} else {
			// Typed when somebody joined: typed it stays, and a name
			// made up if it is cleared is not frozen at once.
			delete(f.ShareNames, id)
		}
	})
}

// needsUnfreeze reports whether the share with id in f is there and
// frozen.
func needsUnfreeze(f *stored, id string) bool {
	n, ok := f.ShareNames[id]
	return shareAt(f.Shares, id) >= 0 && ok && n.Frozen
}

// needsFreeze reports whether the share with id in f is there and not
// yet frozen. A line frozen already needs nothing more, whatever name it
// keeps: a frozen name is never replaced.
func needsFreeze(f *stored, id string) bool {
	if shareAt(f.Shares, id) < 0 {
		return false
	}
	n, ok := f.ShareNames[id]
	return !ok || !n.Frozen
}

// RenameShare calls the share with id name, as typed, and saves. An
// empty name goes back to a made-up one: the name it was frozen at, if
// it was, or else made, the name made up for it now, not yet frozen.
// joined reports a share somebody joined while its name was typed: its
// new made-up name is to be frozen, once it is told apart from the
// others' names.
func (s *Settings) RenameShare(id, name, made string) (joined bool, err error) {
	err = s.put(func(f *stored) {
		joined = false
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
		case had && was.Frozen && was.Made != "":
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
			joined = had && was.Frozen
		}
	})
	return joined, err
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
// a share gone takes its line with it, a line written for another share
// than the one with its id now goes, and an agent share an older
// kakel named, Share with Agent and a number, has a made-up name, as
// nobody typed it.
func moveShareNames(f *stored) {
	var out map[string]ShareNamed
	for _, sh := range f.Shares {
		n, ok := f.ShareNames[sh.ID]
		if !ok && sh.ForAgent() && oldAgentName.MatchString(sh.Name) {
			n, ok = ShareNamed{Made: sh.Name}, true
		}
		if !ok || (n.Of != "" && n.Of != shareStamp(sh)) {
			continue
		}
		if out == nil {
			out = map[string]ShareNamed{}
		}
		out[sh.ID] = n
	}
	f.ShareNames = out
}
