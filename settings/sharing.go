package settings

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/relay"
)

// Shares, the relay list and how the settings kept before them move
// over.
//
// A share is something kakel lets others in to: where they reach it,
// who may come in, what they get and what they may do there. Remote
// access as it was before shares is the share called Everything.
//
// People, the keys kakel knows, are not kept here. They live in the
// authorized_keys file beside the host key, named by each key's
// comment, as they always have: serve reads them from there.

// EverythingID is the id of the share that is today's remote access:
// another kakel with a known key uses this whole kakel.
const EverythingID = "everything"

// AgentID is the id of the first agent share: the one an older kakel
// kept, when there was only one. An agent share is reached on this
// computer only, by an AI agent here, with a code new each run; there
// may be as many as the user likes (ForAgent). AgentName is the first
// one's name, and the name the window gives sharing with an agent
// everywhere: menus, the palette, the chip and the Sharing pane.
const (
	AgentID   = "agent"
	AgentName = "Share with Agent"
	// EverythingName is the name the Everything share is shown by,
	// everywhere: the list, its page, the chip and the menus, whatever
	// name an older kakel saved it with. It gives remote access.
	EverythingName = "Everything"
	// EverythingShare is how a sentence names the Everything share, as
	// in "Couldn't turn on the Everything share", where the name alone
	// would read as the word.
	EverythingShare = "the " + EverythingName + " share"
)

// SavedRelay is a relay on the relay list.
type SavedRelay struct {
	// ID names it in shares and other settings, so its URL can change
	// without them losing it. IDs are r1, r2 and on.
	ID string `json:"id"`
	// URL is the relay with its secret, as relay.ParseURL writes it.
	// One an older kakel kept that cannot be read as a relay's URL is
	// kept as it was, so it is not lost, and fails when used.
	URL string `json:"url"`
	// Via is the Through first offered when the relay is picked for a
	// use: the ID of a saved server, empty for this machine. Each use of
	// a relay (remote access, each share, connecting) keeps its own
	// Through, so changing this changes none of them.
	Via string `json:"via,omitempty"`
	// Default marks the relay a new share goes through. One at most.
	Default bool `json:"default,omitempty"`
}

// Host is the relay's machine, to name it by without its secret, or
// empty when the URL cannot be read.
func (r SavedRelay) Host() string {
	u, err := relay.ParseURL(r.URL)
	if err != nil {
		return ""
	}
	return u.Host()
}

// Share is a share kept in the settings.
type Share struct {
	ID   string `json:"id"`
	Name string `json:"name"`

	Where ShareWhere `json:"where"`
	Who   ShareWho   `json:"who"`
	What  ShareWhat  `json:"what"`
	// May is what they may do with each thing shared, unless the thing
	// says otherwise.
	May ShareMay `json:"may"`

	// SizeBy is who sets the size of the panes shared: SizeByThem, as
	// when empty, or SizeByMe.
	SizeBy string `json:"sizeBy,omitempty"`
	// AwayMinutes is how long the share is kept for someone whose
	// connection is lost, in minutes: 0 for the time kakel keeps one by
	// default, and -1 until the share is stopped.
	AwayMinutes int `json:"awayMinutes,omitempty"`

	// Agent is what the agent share has beyond any share's, nil for
	// every other share.
	Agent *ShareAgent `json:"agent,omitempty"`

	// On says the share was on as kakel last closed, so the next run
	// can offer to turn it on again.
	On bool `json:"on,omitempty"`

	// PicksLost is read, from a file an earlier build wrote, and no
	// longer used: picks are kept now, marked Gone (ShareItem), and
	// StartShares clears it.
	PicksLost bool `json:"picksLost,omitempty"`

	// ForWindow says Share This Window… made the share, and nobody has
	// changed who it lets in or what it gives since. Only such a share
	// is turned off when its window closes for good, and taken again
	// for another window. It is kept in the file apart from the share,
	// in the top-level shareForWindow, as Who.Lasting is.
	ForWindow bool `json:"-"`

	// Kakels are the other kakels of the user's network, by device ID,
	// where an agent may use this agent share, beside this computer. They
	// are kept in the file apart from the share, in the top-level
	// shareKakels, as Who.Lasting is.
	//
	// KakelsFor marks the share's code they were ticked with, as the app
	// makes it. An older kakel may give the ID of a share removed to a new
	// one like it, which the stamp can't tell, but never the same code.
	Kakels    []string `json:"-"`
	KakelsFor string   `json:"-"`
}

// ShareAgent is what the agent share has beyond any share's.
type ShareAgent struct {
	// Host is the agent program its prompt and setup are written for,
	// by the name the window offers, empty while none was picked.
	Host string `json:"host,omitempty"`
}

// Who sets the size of the panes shared.
const (
	SizeByThem = ""
	SizeByMe   = "me"
)

// ShareWhere is where a share is reached. A share may be on a port and
// a relay at once.
type ShareWhere struct {
	// OnPort says it listens on a port of this computer: Port, or a
	// free one for 0, or the usual one while nobody has chosen. Reach is
	// ReachHere or ReachAnywhere, or empty while nobody has chosen.
	OnPort bool   `json:"onPort,omitempty"`
	Port   *int   `json:"port,omitempty"`
	Reach  string `json:"reach,omitempty"`
	// OnRelay says it goes through the relay with the id Relay. The
	// relay is kept while OnRelay is off, to offer again.
	// RelayVia is the saved server the relay is reached through for
	// this share, empty for this machine.
	OnRelay  bool   `json:"onRelay,omitempty"`
	Relay    string `json:"relay,omitempty"`
	RelayVia string `json:"relayVia,omitempty"`
	// Here says it is reached on this computer only, as an agent
	// running here reaches it.
	Here bool `json:"here,omitempty"`
}

// ShareWho is who may come in to a share. Ask goes with any of the
// others.
type ShareWho struct {
	// AllPeople lets in every key in People, the authorized_keys file,
	// as remote access always has. People lets in the keys with these
	// SHA256 fingerprints, as serve.Fingerprint writes them.
	AllPeople bool     `json:"allPeople,omitempty"`
	People    []string `json:"people,omitempty"`
	// Links lets in whoever opens a one-time link.
	Links bool `json:"links,omitempty"`
	// Code lets in whoever gives the share's code on the relay. The code
	// itself is each computer's own, kept beside the host key, not here,
	// as settings can roam between computers.
	Code bool `json:"code,omitempty"`
	// Ask asks the user each time someone comes in.
	Ask bool `json:"ask,omitempty"`
	// Lasting lets a guest who came in by a link come back from another
	// tab of the same browser, or another window of the same kakel, with
	// no new link. It is kept in the file apart from the share, in the
	// top-level shareLasting, as an older kakel turns the whole file away
	// for a field it does not know inside a share.
	Lasting bool `json:"-"`
}

// ShareWhat is what a share gives: everything, or the items.
type ShareWhat struct {
	Everything bool        `json:"everything,omitempty"`
	Items      []ShareItem `json:"items,omitempty"`
}

// Kinds of item a share can give.
const (
	ItemWindow = "window"
	ItemPane   = "pane"
	ItemFolder = "folder"
	ItemTunnel = "tunnel"
)

// ShareItem is one thing a share gives.
type ShareItem struct {
	// Kind is ItemWindow, ItemPane, ItemFolder or ItemTunnel.
	Kind string `json:"kind"`
	// ID is the window's, pane's or tunnel's id. A folder has Machine,
	// the saved server's id or empty for this computer, and Path.
	ID      string `json:"id,omitempty"`
	Machine string `json:"machine,omitempty"`
	Path    string `json:"path,omitempty"`
	// Grows gives, with a window, whatever is moved into it later.
	Grows bool `json:"grows,omitempty"`
	// May is what may be done with this item, in place of the share's,
	// or nil for the share's.
	May *ShareMay `json:"may,omitempty"`
	// Agent is what the agent may do in a pane of the agent share. A
	// pane ticked starts Read only, with every other box off.
	Agent *AgentMay `json:"agent,omitempty"`

	// Layout is the ID of the layout a window or pane was opened from,
	// or saved into, and Slot a pane's lasting slot in it
	// (LayoutNode.ID): the name that lasts, by which it is found again
	// in the next run of kakel, when that layout opens. Both are empty
	// for one from no layout. Title is what it was called as it was
	// picked, to say which it was while it is not open.
	//
	// They are kept in the file apart from the item, in the top-level
	// sharePicks (storedPick), as an older kakel turns the whole file
	// away for a field it does not know inside an item.
	Layout string `json:"-"`
	Slot   string `json:"-"`
	Title  string `json:"-"`
	// Gone says ID names no window or pane open now: one of an earlier
	// run of kakel, which counts its ids again from the start, or one
	// closed since. Only its layout and slot can find it again.
	Gone bool `json:"-"`
}

// Picked reports whether it is a window or a pane, whose id lasts one
// run of kakel.
func (it ShareItem) Picked() bool { return it.Kind == ItemWindow || it.Kind == ItemPane }

// Live reports whether it is a window or a pane of this run of kakel.
func (it ShareItem) Live() bool { return it.Picked() && !it.Gone && it.ID != "" }

// Lasts reports whether it can be found again after kakel restarts: a
// window from a layout, or a pane from a slot of one.
func (it ShareItem) Lasts() bool {
	return it.Layout != "" && (it.Kind == ItemWindow || it.Slot != "")
}

// What may be done with files.
const (
	FilesNone   = ""
	FilesLook   = "look"
	FilesChange = "change"
)

// ShareMay is what someone let in may do.
type ShareMay struct {
	// Type lets them type in panes; without it they watch.
	Type bool `json:"type,omitempty"`
	// Files is FilesNone, FilesLook or FilesChange.
	Files string `json:"files,omitempty"`
	// Shells lets them open new shells, and Tunnels make tunnels.
	Shells  bool `json:"shells,omitempty"`
	Tunnels bool `json:"tunnels,omitempty"`
}

// everythingShare is the Everything share before anything is chosen:
// remote access as a new kakel has it, on the usual port of this
// computer, for every known key, giving everything.
func everythingShare() Share {
	return Share{
		ID: EverythingID, Name: EverythingName,
		Where: ShareWhere{OnPort: true},
		Who:   ShareWho{AllPeople: true, Code: true},
		What:  ShareWhat{Everything: true},
		May:   ShareMay{Type: true, Files: FilesChange, Shells: true, Tunnels: true},
	}
}

// agentShare is the first agent share before it was ever saved:
// reached on this computer only, giving nothing.
func agentShare() Share {
	return Share{ID: AgentID, Name: AgentName, Where: ShareWhere{Here: true}}
}

// ForAgent says sh is an agent share: reached on this computer only, by
// an agent here.
func (sh Share) ForAgent() bool { return sh.ID == AgentID || sh.Where.Here }

// AgentShares are the agent shares, in the order they were made.
func (s *Settings) AgentShares() []Share {
	return slices.DeleteFunc(s.Shares(), func(sh Share) bool { return !sh.ForAgent() })
}

// AgentShare is the first agent share, or the one a new kakel would
// make first when there is none.
func (s *Settings) AgentShare() Share {
	if all := s.AgentShares(); len(all) > 0 {
		return all[0]
	}
	return agentShare()
}

// AddAgentShare keeps a new agent share and returns it: on this
// computer only, giving nothing yet, for the agent last picked. The
// first is AgentID, as an older kakel names it; the next are s1, s2
// and on, as any share. Its name is made up: Agent, Agent 2 and on,
// until a pane is picked.
func (s *Settings) AddAgentShare() (Share, error) {
	host, _ := s.AgentHost()
	var sh Share
	err := s.put(func(f *stored) {
		if shareAt(f.Shares, AgentID) < 0 {
			sh = agentShare()
		} else {
			sh = Share{ID: nextShareID(f.Shares), Where: ShareWhere{Here: true}}
		}
		madeNameFor(f, &sh, freeName(f.Shares, sh.ID, AgentShareName))
		if host != "" {
			sh.Agent = &ShareAgent{Host: host}
		}
		f.Shares = append(slices.Clone(f.Shares), sh)
	})
	return sh.clone(), err
}

// nextShareID is the id a new share takes: s and the next number.
func nextShareID(shares []Share) string {
	most := 0
	for _, have := range shares {
		if n, err := strconv.Atoi(strings.TrimPrefix(have.ID, "s")); err == nil && strings.HasPrefix(have.ID, "s") {
			most = max(most, n)
		}
	}
	return "s" + strconv.Itoa(most+1)
}

// Relays are the relays on the list, in the order they were added.
func (s *Settings) Relays() []SavedRelay {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Relays)
}

// RelayByID is the relay on the list with id, and whether there is one.
func (s *Settings) RelayByID(id string) (SavedRelay, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return relayIn(s.have.Relays, id)
}

// DefaultRelay is the relay marked default, and whether one is.
func (s *Settings) DefaultRelay() (SavedRelay, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.have.Relays {
		if r.Default {
			return r, true
		}
	}
	return SavedRelay{}, false
}

// KeepRelay puts the relay at url on the list, with via the Through
// first offered for it, and saves. A relay on the list already with the
// same URL is that one, left as it was. The first relay kept is the
// default. It returns the relay as kept.
func (s *Settings) KeepRelay(url, via string) (SavedRelay, error) {
	u, err := relay.ParseURL(url)
	if err != nil {
		return SavedRelay{}, err
	}
	var kept SavedRelay
	err = s.put(func(f *stored) {
		f.Relays = slices.Clone(f.Relays)
		kept, _ = relayIn(f.Relays, addRelay(f, u.String(), via))
	})
	return kept, err
}

// RemoveRelay takes the relay with id off the list, and saves. A relay a
// share goes through stays, said by the error: the share would fail.
// Taking the default away makes the first left the default.
func (s *Settings) RemoveRelay(id string) error {
	var using string
	err := s.put(func(f *stored) {
		for _, sh := range f.Shares {
			if sh.Where.Relay == id && sh.Where.OnRelay {
				using = sh.Name
				return
			}
		}
		was, ok := relayIn(f.Relays, id)
		f.Relays = slices.DeleteFunc(slices.Clone(f.Relays), func(r SavedRelay) bool { return r.ID == id })
		if ok && was.Default && len(f.Relays) > 0 {
			f.Relays[0].Default = true
		}
		if f.ConnectRelay == id {
			f.ConnectRelay, f.ConnectVia = "", ""
		}
		if f.ShareLinkRelay == id {
			f.ShareLinkRelay, f.ShareLinkVia = "", ""
		}
	})
	if err == nil && using != "" {
		return fmt.Errorf("%s goes through it. Pick another relay there first", using)
	}
	return err
}

// SetDefaultRelay makes the relay with id the default, and saves.
func (s *Settings) SetDefaultRelay(id string) error {
	return s.put(func(f *stored) {
		if _, ok := relayIn(f.Relays, id); !ok {
			return
		}
		f.Relays = slices.Clone(f.Relays)
		for i := range f.Relays {
			f.Relays[i].Default = f.Relays[i].ID == id
		}
	})
}

// SetRelayVia sets the Through first offered for the relay with id: the
// saved server it is reached through, empty for this machine. No use's
// own Through changes.
func (s *Settings) SetRelayVia(id, via string) error {
	return s.put(func(f *stored) {
		f.Relays = slices.Clone(f.Relays)
		for i := range f.Relays {
			if f.Relays[i].ID == id {
				f.Relays[i].Via = via
			}
		}
	})
}

// ConnectRelay is the relay last connected to another kakel through,
// and whether there is one on the list.
func (s *Settings) ConnectRelay() (SavedRelay, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return relayIn(s.have.Relays, s.have.ConnectRelay)
}

// ConnectVia is the saved server the relay last connected to another
// kakel through was reached through, empty for this machine.
func (s *Settings) ConnectVia() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.have.ConnectVia
}

// PutConnectRelay keeps the relay last connected to another kakel
// through, by its id, and the saved server it was reached through,
// and saves.
func (s *Settings) PutConnectRelay(id, via string) error {
	return s.put(func(f *stored) { f.ConnectRelay, f.ConnectVia = id, via })
}

// Shares are the shares kept, Everything among them.
func (s *Settings) Shares() []Share {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Share, len(s.have.Shares))
	for i, sh := range s.have.Shares {
		out[i] = sh.clone()
	}
	return out
}

// Share is the share with id, and whether there is one.
func (s *Settings) Share(id string) (Share, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := shareAt(s.have.Shares, id); i >= 0 {
		return s.have.Shares[i].clone(), true
	}
	return Share{}, false
}

// Everything is the Everything share: remote access.
func (s *Settings) Everything() Share {
	if sh, ok := s.Share(EverythingID); ok {
		return sh
	}
	return everythingShare()
}

// EditShare changes the share with id as edit says, on the file as it
// is now, and saves. The Everything share is there to edit even before
// it was ever saved; another share that is not there is an error, an
// agent share too: one removed is not made again by an edit.
func (s *Settings) EditShare(id string, edit func(*Share)) error {
	var missing bool
	err := s.put(func(f *stored) {
		f.Shares = slices.Clone(f.Shares)
		i := shareAt(f.Shares, id)
		if i < 0 && id == EverythingID {
			f.Shares, i = append(f.Shares, everythingShare()), len(f.Shares)
		}
		if i < 0 {
			missing = true
			return
		}
		sh := f.Shares[i].clone()
		edit(&sh)
		sh.ID = id
		f.Shares[i] = sh
	})
	if err == nil && missing {
		return fmt.Errorf("settings: there is no share %q", id)
	}
	return err
}

// AddShare keeps a new share called name and returns it, as a new
// share starts: through the relay with id relayID, unless that is empty,
// for whoever opens a one-time link, asking each time, giving nothing
// until something is picked, to watch. With no name, its name is made
// up: Share and the lowest number free, until something is chosen.
func (s *Settings) AddShare(name, relayID string) (Share, error) {
	var sh Share
	err := s.put(func(f *stored) {
		sh = Share{ID: nextShareID(f.Shares), Name: name,
			Where: ShareWhere{OnRelay: relayID != "", Relay: relayID},
			Who:   ShareWho{Links: true, Ask: true}}
		if name == "" {
			madeNameFor(f, &sh, firstName(f.Shares, sh.ID, FirstShareName))
		}
		if r, ok := relayIn(f.Relays, relayID); ok {
			sh.Where.RelayVia = r.Via
		}
		f.Shares = append(slices.Clone(f.Shares), sh)
	})
	return sh.clone(), err
}

// RemoveShare takes the share with id off the list, and saves: the one
// way a share is thrown away, an agent share too. The Everything share
// stays: it is remote access, turned off but never taken away.
func (s *Settings) RemoveShare(id string) error {
	if id == EverythingID {
		return errors.New("settings: the " + EverythingName + " share cannot be removed, only turned off")
	}
	return s.put(func(f *stored) {
		f.Shares = slices.DeleteFunc(slices.Clone(f.Shares), func(sh Share) bool { return sh.ID == id })
		if _, ok := f.ShareNames[id]; ok {
			// Its id may be given again, to a share named afresh.
			f.ShareNames = maps.Clone(f.ShareNames)
			delete(f.ShareNames, id)
		}
	})
}

// StartShares readies the shares for a new run of kakel, and saves:
// the windows and panes each picked are marked Gone, as their ids are
// counted again in each run and would name others. Each keeps the
// layout and slot it came from, by which it is found again as that
// layout opens; one from no layout stays, marked, until it is removed.
// Every share keeps its On, as it was: one with nothing left in it
// says so on its page.
func (s *Settings) StartShares() error {
	stale := func(sh Share) bool {
		return sh.PicksLost || slices.ContainsFunc(sh.What.Items, func(it ShareItem) bool { return it.Picked() && !it.Gone })
	}
	s.mu.Lock()
	changed := slices.ContainsFunc(s.have.Shares, stale)
	s.mu.Unlock()
	if !changed {
		return nil
	}
	return s.put(func(f *stored) {
		f.Shares = slices.Clone(f.Shares)
		for i, sh := range f.Shares {
			if !stale(sh) {
				continue
			}
			sh = sh.clone()
			sh.PicksLost = false
			for j, it := range sh.What.Items {
				if it.Picked() {
					sh.What.Items[j].Gone = true
				}
			}
			f.Shares[i] = sh
		}
	})
}

// clone is the share with nothing shared with the one it came from.
func (sh Share) clone() Share {
	if sh.Where.Port != nil {
		p := *sh.Where.Port
		sh.Where.Port = &p
	}
	sh.Who.People = slices.Clone(sh.Who.People)
	sh.What.Items = slices.Clone(sh.What.Items)
	sh.Kakels = slices.Clone(sh.Kakels)
	for i, it := range sh.What.Items {
		if it.May != nil {
			may := *it.May
			sh.What.Items[i].May = &may
		}
		if it.Agent != nil {
			may := *it.Agent
			sh.What.Items[i].Agent = &may
		}
	}
	if sh.Agent != nil {
		a := *sh.Agent
		sh.Agent = &a
	}
	return sh
}

func relayIn(relays []SavedRelay, id string) (SavedRelay, bool) {
	if id == "" {
		return SavedRelay{}, false
	}
	for _, r := range relays {
		if r.ID == id {
			return r, true
		}
	}
	return SavedRelay{}, false
}

func shareAt(shares []Share, id string) int {
	return slices.IndexFunc(shares, func(sh Share) bool { return sh.ID == id })
}

// The old fields.
//
// An older kakel reads remote access from servePort, serveReach,
// serveOn and relay, connecting from relayLast, and window links from
// shareLink's relay and via. So that switching to an older build and
// back keeps remote access, this build writes them too, as a copy of
// the Everything share and the relay list, and reads them back to hear
// what an older kakel changed.
//
// Which wins: an old field that says what this build would write for
// it is its own copy, and changes nothing. One that says something
// else was changed by an older kakel after this one last saved, as
// every save writes the copy afresh, so it wins: it is the newer
// choice. An old field left out says nothing, as an older kakel never
// takes one out.
//
// TODO: stop writing the copy a release or two after shares, once no
// older build is in use. moveSharing goes on reading the old fields.

// oldFields are the old fields, as the file holds them.
type oldFields struct {
	ServePort          *int
	ServeReach         *string
	ServeOn            *bool
	Relay              *oldRelay
	RelayLast          string
	LinkRelay, LinkVia string
}

// oldSharing is the old fields as this build writes them: a copy of
// f's Everything share, links' relay and Through, and the relay last
// connected through. Each is the Through of its own use, never the
// relay's, as in an older kakel each dialog kept its own.
func oldSharing(f *stored) oldFields {
	e := everythingShare()
	if i := shareAt(f.Shares, EverythingID); i >= 0 {
		e = f.Shares[i].clone()
	}
	var o oldFields
	o.ServePort = e.Where.Port
	if e.Where.Reach != "" {
		reach := e.Where.Reach
		o.ServeReach = &reach
	}
	if e.On {
		on := true
		o.ServeOn = &on
	}
	r, has := relayIn(f.Relays, e.Where.Relay)
	if has || e.Where.OnRelay || !e.Where.OnPort {
		via := ""
		if has {
			via = e.Where.RelayVia
		}
		o.Relay = &oldRelay{URL: r.URL, Via: via, On: e.Where.OnRelay, NoPort: !e.Where.OnPort}
	}
	if r, ok := relayIn(f.Relays, f.ConnectRelay); ok {
		o.RelayLast = r.URL
	}
	if r, ok := relayIn(f.Relays, f.ShareLinkRelay); ok {
		o.LinkRelay, o.LinkVia = r.URL, f.ShareLinkVia
	}
	return o
}

// withOldSharing is f as it is written: with the old fields as a copy
// of the new, for an older kakel, and the picks' lasting names apart
// from the items.
func withOldSharing(f stored) stored {
	f.SharePicks = pickNamesOf(f.Shares)
	f.ShareLasting = lastingOf(f.Shares)
	f.ShareForWindow = forWindowOf(f.Shares)
	f.ShareKakels = kakelsOf(f.Shares)
	f.Shares = markNamed(f.Shares)
	if i := agentHostAt(f.Shares); i >= 0 {
		host := f.Shares[i].Agent.Host
		f.AgentHost = &host
	}
	o := oldSharing(&f)
	f.ServePort, f.ServeReach, f.ServeOn, f.Relay, f.RelayLast = o.ServePort, o.ServeReach, o.ServeOn, o.Relay, o.RelayLast
	if f.ShareLink != nil || o.LinkRelay != "" {
		var l storedShareLink
		if f.ShareLink != nil {
			l = *f.ShareLink
		}
		l.Relay, l.Via = o.LinkRelay, o.LinkVia
		f.ShareLink = &l
	}
	return f
}

// moveSharing moves what the old fields say that this build's copy of
// them does not into the relay list and shares, and empties them. A
// file from before shares moves over whole, as nothing is copied yet.
//
// It runs on every read, so it must give the same result from the same
// file: two windows that read a file not yet moved over agree on every
// id. And it must lose nothing: a relay on any of the three old fields
// is on the list after. A relay is on the list once for its URL, however
// many ways it is reached: each use keeps its own Through.
func moveSharing(f *stored) {
	// Copies, so the file read is not changed under a caller holding it.
	f.Relays, f.Shares = slices.Clone(f.Relays), slices.Clone(f.Shares)
	putPickNames(f)
	putLasting(f)
	putForWindow(f)
	putKakels(f)

	mine := oldSharing(f)
	var link storedShareLink
	hasLink := f.ShareLink != nil
	if hasLink {
		link = *f.ShareLink
		f.ShareLink = &link
	}
	now := oldFields{ServePort: f.ServePort, ServeReach: f.ServeReach, ServeOn: f.ServeOn, Relay: f.Relay,
		RelayLast: f.RelayLast, LinkRelay: link.Relay, LinkVia: link.Via}
	f.ServePort, f.ServeReach, f.ServeOn, f.Relay, f.RelayLast = nil, nil, nil, nil, ""
	link.Relay, link.Via = "", ""

	i := shareAt(f.Shares, EverythingID)
	if i < 0 {
		f.Shares, i = append(f.Shares, everythingShare()), len(f.Shares)
	}
	e := f.Shares[i].clone()

	// In the order the old dialogs fell back on each other: remote
	// access's relay first, so it is the default.
	if r := now.Relay; r != nil {
		var was oldRelay
		if mine.Relay != nil {
			was = *mine.Relay
		}
		if r.On != was.On || r.NoPort != was.NoPort {
			e.Where.OnRelay, e.Where.OnPort = r.On, !r.NoPort
		}
		// An older kakel that emptied the URL with the relay off has
		// remote access go through no relay. With the relay on it is
		// left as it was: remote access could not go through none, and
		// the older kakel cannot have served that way.
		if strings.TrimSpace(r.URL) == "" && was.URL != "" && !r.On {
			e.Where.Relay, e.Where.RelayVia = "", ""
		} else {
			e.Where.Relay, e.Where.RelayVia = changedUse(f, e.Where.Relay, e.Where.RelayVia, r.URL, r.Via, was.URL, was.Via)
		}
	}
	if hasLink {
		// An older kakel's Settings empties the link's relay when the
		// user clears it there: links then fall back on another, as
		// there.
		if strings.TrimSpace(now.LinkRelay) == "" && mine.LinkRelay != "" {
			f.ShareLinkRelay, f.ShareLinkVia = "", ""
		} else {
			f.ShareLinkRelay, f.ShareLinkVia = changedUse(f, f.ShareLinkRelay, f.ShareLinkVia, now.LinkRelay, now.LinkVia, mine.LinkRelay, mine.LinkVia)
		}
	}
	if strings.TrimSpace(now.RelayLast) != "" && !sameRelayURL(now.RelayLast, mine.RelayLast) {
		// An older kakel kept no Through for connecting, so it is the
		// relay's own, as a relay picked anew.
		f.ConnectRelay = addRelay(f, now.RelayLast, "")
		r, _ := relayIn(f.Relays, f.ConnectRelay)
		f.ConnectVia = r.Via
	}

	if p := now.ServePort; p != nil && (mine.ServePort == nil || *p != *mine.ServePort) {
		port := *p
		e.Where.Port = &port
	}
	if r := now.ServeReach; r != nil && (mine.ServeReach == nil || *r != *mine.ServeReach) {
		e.Where.Reach = *r
	}
	if on := now.ServeOn; on != nil && *on != (mine.ServeOn != nil && *mine.ServeOn) {
		e.On = *on
	}
	f.Shares[i] = e
	moveAgent(f)
}

// agentHostAt is where in shares the agent picked is kept: the first
// agent share with one, AgentID before the rest. -1 for none.
func agentHostAt(shares []Share) int {
	has := func(sh Share) bool { return sh.ForAgent() && sh.Agent != nil && sh.Agent.Host != "" }
	if i := shareAt(shares, AgentID); i >= 0 && has(shares[i]) {
		return i
	}
	return slices.IndexFunc(shares, has)
}

// moveAgent moves the agent an older kakel picked, agentHost, into the
// agent share it was copied from, and empties it. It is that share's
// own copy unless an older kakel picked another since, which then wins.
// With no agent share, the first is made for it. agentMay, the tick
// boxes an older kakel last set, stays in the file for it: a pane
// ticked here starts Read only.
func moveAgent(f *stored) {
	h := f.AgentHost
	if h == nil || *h == "" {
		// An empty name names no agent: check turns the file away.
		return
	}
	f.AgentHost = nil
	i := agentHostAt(f.Shares)
	if i < 0 {
		i = slices.IndexFunc(f.Shares, Share.ForAgent)
	}
	if i < 0 {
		f.Shares, i = append(f.Shares, agentShare()), len(f.Shares)
	}
	sh := f.Shares[i].clone()
	sh.Agent = &ShareAgent{Host: *h}
	f.Shares[i] = sh
}

// changedUse is the relay, by id, and Through a use of a relay has now
// that an old field names the relay at url reached through via, where
// this build's copy of it was wasURL through wasVia for the relay with
// id through idVia. Another URL is that relay, put on the list if new,
// with via its Through for this use only. The same URL reached another
// way changes this use's Through, and nothing else: not the relay's own
// and not another use's. A URL left empty names no change.
func changedUse(f *stored, id, idVia, url, via, wasURL, wasVia string) (string, string) {
	if strings.TrimSpace(url) == "" {
		return id, idVia
	}
	if !sameRelayURL(url, wasURL) {
		return addRelay(f, url, via), via
	}
	if via != wasVia {
		return id, via
	}
	return id, idVia
}

// sameRelayURL says a and b are the same relay's URL, however each is
// written.
func sameRelayURL(a, b string) bool { return cleanRelayURL(a) == cleanRelayURL(b) }

// cleanRelayURL is url as relay.ParseURL writes it, or as it was typed,
// trimmed, when it cannot be read.
func cleanRelayURL(url string) string {
	url = strings.TrimSpace(url)
	if u, err := relay.ParseURL(url); err == nil {
		return u.String()
	}
	return url
}

// addRelay puts the relay at url on f's list, unless one with that URL
// is there already, and returns its id. via is the Through first
// offered for a relay new to the list; one already there keeps its own.
//
// A URL that reads as a relay's is kept as relay.ParseURL writes it, so
// one written two ways is one relay. One that does not is kept as it
// was typed, trimmed.
func addRelay(f *stored, url, via string) string {
	url = cleanRelayURL(url)
	_, err := relay.ParseURL(url)
	good := err == nil
	for _, r := range f.Relays {
		if r.URL == url {
			return r.ID
		}
	}
	most := 0
	hasDefault := false
	for _, r := range f.Relays {
		if n, err := strconv.Atoi(strings.TrimPrefix(r.ID, "r")); err == nil && strings.HasPrefix(r.ID, "r") {
			most = max(most, n)
		}
		hasDefault = hasDefault || r.Default
	}
	r := SavedRelay{ID: "r" + strconv.Itoa(most+1), URL: url, Via: via, Default: good && !hasDefault}
	f.Relays = append(f.Relays, r)
	return r.ID
}

// checkSharing reports a relay or share that cannot be read back, or
// nil.
func checkSharing(file stored) error {
	ids := make(map[string]bool, len(file.Relays))
	defaults := 0
	for i, r := range file.Relays {
		// One with no id or the id of another could never be told apart
		// from the shares that name it.
		if r.ID == "" {
			return fmt.Errorf("relay %d has no id", i+1)
		}
		if ids[r.ID] {
			return fmt.Errorf("relay %d, %q, is in the list twice", i+1, r.ID)
		}
		ids[r.ID] = true
		if r.URL == "" {
			return fmt.Errorf("relay %d, %q, has no URL", i+1, r.ID)
		}
		if r.Default {
			defaults++
		}
	}
	if defaults > 1 {
		return errors.New("more than one relay is the default")
	}
	shares := make(map[string]bool, len(file.Shares))
	for i, sh := range file.Shares {
		if sh.ID == "" {
			return fmt.Errorf("share %d has no id", i+1)
		}
		if shares[sh.ID] {
			return fmt.Errorf("share %d, %q, is in the list twice", i+1, sh.ID)
		}
		shares[sh.ID] = true
		if p := sh.Where.Port; p != nil && (*p < 0 || *p > 65535) {
			return fmt.Errorf("%d is not a port number", *p)
		}
		if r := sh.Where.Reach; r != "" && r != ReachHere && r != ReachAnywhere {
			return fmt.Errorf("%q is not somewhere a share can be reached from", r)
		}
	}
	return nil
}

// storedPick is the lasting name of a share's window or pane, kept in
// the file's top-level sharePicks by the share's ID, apart from the
// item it names: an older kakel, such as v0.12.2-beta.28, turns the
// whole file away for a field it does not know inside an item, and
// keeps one it does not know at the top level. At is the item's place
// in the share's items, and Kind and ID must still be the item's there,
// and the item must carry namedMark, or an older kakel changed the list
// since and the name is dropped.
type storedPick struct {
	At     int    `json:"at"`
	Kind   string `json:"kind"`
	ID     string `json:"id,omitempty"`
	Layout string `json:"layout,omitempty"`
	Slot   string `json:"slot,omitempty"`
	Title  string `json:"title,omitempty"`
	Gone   bool   `json:"gone,omitempty"`
}

// namedMark is put in the file, in Machine, on each window and pane
// item that has a lasting name in sharePicks. Machine is a field an
// older kakel knows, for a folder's machine, and never sets on a window
// or pane: one it picked has none. So a name is only ever put back on
// the very item it was written for, never on one an older kakel picked
// in its place, with the same id at the same place in the list, as ids
// are counted again in each run.
const namedMark = "kakel:lasting-name"

// markNamed is shares with namedMark on each window and pane item that
// pickNamesOf keeps a name for, as the file is written. shares is not
// changed.
func markNamed(shares []Share) []Share {
	out := slices.Clone(shares)
	for i, sh := range out {
		if !slices.ContainsFunc(sh.What.Items, named) {
			continue
		}
		sh.What.Items = slices.Clone(sh.What.Items)
		for j, it := range sh.What.Items {
			if named(it) {
				sh.What.Items[j].Machine = namedMark
			}
		}
		out[i] = sh
	}
	return out
}

// named reports whether it is a window or pane with a lasting name to
// keep in the file.
func named(it ShareItem) bool {
	return it.Picked() && (it.Layout != "" || it.Slot != "" || it.Title != "" || it.Gone)
}

// pickNamesOf is the lasting names of the shares' windows and panes,
// as the file keeps them, or nil for none.
func pickNamesOf(shares []Share) map[string][]storedPick {
	var out map[string][]storedPick
	for _, sh := range shares {
		for i, it := range sh.What.Items {
			if !named(it) {
				continue
			}
			if out == nil {
				out = map[string][]storedPick{}
			}
			out[sh.ID] = append(out[sh.ID], storedPick{At: i, Kind: it.Kind, ID: it.ID,
				Layout: it.Layout, Slot: it.Slot, Title: it.Title, Gone: it.Gone})
		}
	}
	return out
}

// putPickNames gives the shares' windows and panes the lasting names
// the file keeps apart from them, takes namedMark off them, and empties
// sharePicks. A name whose item is no longer where it was, or does not
// carry namedMark, as after an older kakel changed the list, is
// dropped: that item has no lasting name then, so it is never found
// again as another window or pane.
func putPickNames(f *stored) {
	names := f.SharePicks
	f.SharePicks = nil
	marked := func(it ShareItem) bool { return it.Picked() && it.Machine == namedMark }
	for i, sh := range f.Shares {
		got := names[sh.ID]
		if len(got) == 0 && !slices.ContainsFunc(sh.What.Items, marked) {
			continue
		}
		sh.What.Items = slices.Clone(sh.What.Items)
		for _, n := range got {
			if n.At < 0 || n.At >= len(sh.What.Items) {
				continue
			}
			it := &sh.What.Items[n.At]
			if !marked(*it) || it.Kind != n.Kind || it.ID != n.ID {
				continue
			}
			it.Layout, it.Slot, it.Title, it.Gone = n.Layout, n.Slot, n.Title, n.Gone
		}
		for j, it := range sh.What.Items {
			if marked(it) {
				sh.What.Items[j].Machine = ""
			}
		}
		f.Shares[i] = sh
	}
}

// lastingOf is the IDs of the shares with Who.Lasting on, as the file
// keeps them in shareLasting, or nil for none.
func lastingOf(shares []Share) []string {
	var out []string
	for _, sh := range shares {
		if sh.Who.Lasting {
			out = append(out, sh.ID)
		}
	}
	return out
}

// putLasting turns Who.Lasting on for the shares shareLasting names, and
// empties it. An ID of a share that is no longer there, as one an older
// kakel removed, is dropped.
func putLasting(f *stored) {
	ids := f.ShareLasting
	f.ShareLasting = nil
	for i := range f.Shares {
		if slices.Contains(ids, f.Shares[i].ID) {
			f.Shares[i].Who.Lasting = true
		}
	}
}

// forWindowOf is the shares with ForWindow on, as the file keeps them in
// shareForWindow: each one's ID, with a stamp of the share as it is
// (see shareStamp), or nil for none.
func forWindowOf(shares []Share) map[string]string {
	var out map[string]string
	for _, sh := range shares {
		if !sh.ForWindow {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[sh.ID] = shareStamp(sh)
	}
	return out
}

// putForWindow turns ForWindow on for the shares shareForWindow names,
// and empties it. A share whose stamp no longer matches is left
// unmarked: an older kakel changed it, or removed it and gave its ID to
// a new share, and a share the user set up is never taken for a window.
func putForWindow(f *stored) {
	marks := f.ShareForWindow
	f.ShareForWindow = nil
	for i := range f.Shares {
		if of, ok := marks[f.Shares[i].ID]; ok && of != "" && of == shareStamp(f.Shares[i]) {
			f.Shares[i].ForWindow = true
		}
	}
}

// sharedKakels are an agent share's Kakels as the file keeps them, with a
// stamp of the share they were ticked for (see shareStamp).
type sharedKakels struct {
	Of     string   `json:"of"`
	For    string   `json:"for"`
	Kakels []string `json:"kakels"`
}

// kakelsOf is the shares' Kakels as the file keeps them, nil for none.
func kakelsOf(shares []Share) map[string]sharedKakels {
	var out map[string]sharedKakels
	for _, sh := range shares {
		if len(sh.Kakels) == 0 || !sh.ForAgent() {
			continue
		}
		if out == nil {
			out = map[string]sharedKakels{}
		}
		out[sh.ID] = sharedKakels{Of: shareStamp(sh), For: sh.KakelsFor, Kakels: sh.Kakels}
	}
	return out
}

// putKakels gives the shares the Kakels shareKakels keeps for them, and
// empties it. A share whose stamp no longer matches gets none: an older
// kakel changed it, or gave its ID to a new share, and no share is open
// to another kakel without the user having ticked it.
func putKakels(f *stored) {
	kept := f.ShareKakels
	f.ShareKakels = nil
	for i, sh := range f.Shares {
		if k, ok := kept[sh.ID]; ok && sh.ForAgent() && k.Of != "" && k.Of == shareStamp(sh) {
			f.Shares[i].Kakels, f.Shares[i].KakelsFor = slices.Clone(k.Kakels), k.For
		}
	}
}

// Reconnect are the saved kakels of the user's own, by ID, connected as kakel last ended.
func (s *Settings) Reconnect() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.have.Reconnect)
}

// PutReconnect keeps ids as the kakels of the user's own to connect to again as kakel starts, and saves.
func (s *Settings) PutReconnect(ids []string) error {
	return s.put(func(f *stored) { f.Reconnect = slices.Clone(ids) })
}

// MachineWindows are what the windows of each kakel of the user's own were called as last heard, by its ID.
func (s *Settings) MachineWindows() map[string][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]string, len(s.have.MachineWindows))
	for id, names := range s.have.MachineWindows {
		out[id] = slices.Clone(names)
	}
	return out
}

// EditMachineWindows changes what the kakels' windows are known to be called, and saves.
func (s *Settings) EditMachineWindows(edit func(windows map[string][]string)) error {
	return s.put(func(f *stored) {
		m := maps.Clone(f.MachineWindows)
		if m == nil {
			m = map[string][]string{}
		}
		edit(m)
		maps.DeleteFunc(m, func(_ string, names []string) bool { return len(names) == 0 })
		f.MachineWindows = m
	})
}
