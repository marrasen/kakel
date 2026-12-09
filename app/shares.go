package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// The saved shares, served.
//
// Remote access is the share called Everything, and runs as it always
// has, on a server of its own: serving.go. Every other share runs on one
// more server, the shares' own, which lets in nobody by the allowed keys
// and only the shares' people, links and codes. It runs while any share
// is on, and each share on it has its own ways in: a port of this
// computer, and a place on a relay under a code of its own. The place on
// the relay is a serve.CodeDoor, so with the share's code on, anyone who
// gives the code gets in, to that share only. A share with one-time
// links has one more place on its relay, at relay/s/<id>/, where the
// relay serves the web client: its links open there, in a web browser or
// in kakel, through a serve.LinkDoor to that share only. See
// sharelinks.go.
//
// A share's code, its links' place, and the tokens that keep them on the
// relay, are this computer's own, kept in ShareCodesFile beside the host
// key, as remote access's code is: the settings may roam between
// computers.
//
// Windows and panes are picked by the ids this run of kakel gives them,
// and by the layout and slot they came from, which last: see
// sharepicks.go. Every share starts as it was.

// ShareCodesFile keeps each share's code on the relay, its token and
// the version of its code.
const ShareCodesFile = "share_codes.json"

// PeopleFile keeps the keys of the people known to the shares who do not
// have remote access: kept apart from authorized_keys, so remembering a
// guest never lets it into everything.
const PeopleFile = "people_keys"

// Sharing is the shares and the people, as the Sharing pane shows them.
type Sharing struct {
	// Shares are every share, Everything first, as it is now.
	Shares []ShareState
	// People are the keys kakel knows: those with remote access, in
	// authorized_keys, and those known only to shares. PeopleProblem
	// says why either file cannot be read.
	People        []Person
	PeopleProblem string
	// Windows are kakel's own windows and their panes, to pick from.
	Windows []PickWindow
	// Here are the public keys on this machine not known yet, to add.
	Here []LocalKey
	// Edits counts the changes asked of the shares and people that
	// worked or did not, for the pane that waits to hear.
	Edits uint64
}

// Notes is what the page of the share with id says about its windows
// and panes: an agent share's too.
func (s Sharing) Notes(id string) PickNotes {
	if i := slices.IndexFunc(s.Shares, func(sh ShareState) bool { return sh.ID == id }); i >= 0 {
		return s.Shares[i].Picks
	}
	return PickNotes{}
}

// ShareState is a share, and how it is going.
type ShareState struct {
	settings.Share
	// Live says it is served now. Addr is where its port listens.
	Live bool
	Addr string
	// Code is its code on the relay, once it has one, and RelayHost the
	// relay it is on; Reached says the relay has it, and Trouble why
	// not, while it is live.
	Code      string
	RelayHost string
	Reached   bool
	Trouble   string
	// Picks is what its page says about its windows and panes.
	Picks PickNotes
	// In are the people in it now, and those waiting to be let in.
	In []Guest
	// Link is the last one-time link made to it, while it waits to be
	// opened, and LinkUntil when it runs out.
	Link      string
	LinkUntil time.Time
	// MakingLink says New Link was pressed and waits for the relay to
	// have the share's place before it makes the link.
	MakingLink bool
	// NameMade says Name was made up, not typed, and NameFrozen that it
	// stays as it is, as somebody joined. MadeName is the name made up
	// for it, which an empty name field goes back to.
	NameMade, NameFrozen bool
	MadeName             string
	// AgentLoses is what making it an agent's would let go, each in
	// words, for its page to name before it asks: windows, folders,
	// panes that are not terminals or an agent may not use.
	AgentLoses []string
}

// Guest is somebody in a share now.
type Guest struct {
	// ID names them to KickGuest.
	ID         string
	Name, From string
	// Via is how they came in: by their key, a link or the code, or ""
	// for remote access.
	Via     serve.Via
	Since   time.Time
	Waiting bool
	// Key is their key's fingerprint, to remember them by, "" for one
	// that came by a link and has none to give.
	Key string
	// Windows are kakel's own windows, by number, with a pane they see,
	// in no order; nil for remote access and those yet to be let in. It
	// is worked out as the state is published, as panes move.
	Windows []int
}

// Person is a key kakel knows.
type Person struct {
	Name, Fingerprint, Type string
	// Remote says the key has remote access: it is in authorized_keys.
	Remote bool
	// Shares are the shares that let it in, by id.
	Shares []string
}

// PickWindow is one of kakel's own windows, to pick for a share.
type PickWindow struct {
	N     int
	Title string
	Panes []PickPane
}

// PickPane is a pane, to pick for a share.
type PickPane struct{ ID, Title, Kind string }

// KindSharing is the Sharing pane.
const KindSharing = "sharing"

// Rows of the Sharing pane a ShowSharing can ask for, besides a share's,
// which is SharingRowShare and its id.
const (
	SharingRowOverview  = "overview"
	SharingRowShare     = "share:"
	SharingRowPerson    = "person:"
	SharingRowAddPerson = "add:person"
	SharingRowRelays    = "relays"
	SharingRowSSH       = "ssh"
)

// Intents for the shares.
type (
	// ShowSharing goes to the Sharing pane, opening it when it is
	// closed, at Row, "" for where it was.
	ShowSharing struct{ Row string }
	// SharingRowShown says the Sharing pane Pane has shown the row it
	// was asked for.
	SharingRowShown struct{ Pane string }
	// AddShare keeps a new share called Name, and shows it. With no
	// Name, its name is made up from what it gives and to whom.
	AddShare struct{ Name string }
	// RenameShare calls the share with ID Name, as typed: "" goes back
	// to the name made up for it.
	RenameShare struct{ ID, Name string }
	// RemoveShare stops the share with ID, and takes it away.
	RemoveShare struct{ ID string }
	// ChooseShareFolder asks for a folder of this computer in the
	// system's dialog, over window Window, and adds it to the share
	// with ID, to look at.
	ChooseShareFolder struct {
		Window int
		ID     string
	}
	// EditShare changes the share with ID as Edit says, and serves it
	// so at once while it is on.
	EditShare struct {
		ID   string
		Edit func(*settings.Share)
	}
	// TurnShare turns the share with ID on or off.
	TurnShare struct {
		ID string
		On bool
	}
	// NewShareLink makes a one-time link to the share with ID and copies
	// it, turning the share on first where it is off.
	NewShareLink struct{ ID string }
	// NewShareCode gives the share with ID a new code: whoever came in
	// by the old one is sent away, and it lets nobody in after.
	NewShareCode struct{ ID string }
	// CopyShareCode copies the relay and the code of the share with ID,
	// for Connect to Another kakel.
	CopyShareCode struct{ ID string }
	// KickGuest puts out the guest with ID, for good.
	KickGuest struct{ ID string }
	// StopAllSharing turns every way in off: remote access, the shares
	// and the agent's share.
	StopAllSharing struct{}
	// AddPerson adds the key written as Text, or in the .pub file at
	// Path, to the people, and lets it into the share Share, if any.
	AddPerson struct{ Text, Path, Share string }
	// RemovePerson forgets the key with Fingerprint: it loses remote
	// access and every share.
	RemovePerson struct{ Fingerprint string }
	// RenamePerson calls the key with Fingerprint Name.
	RenamePerson struct{ Fingerprint, Name string }
	// SetPersonRemote gives the key with Fingerprint remote access, or
	// takes it away, keeping it among the people.
	SetPersonRemote struct {
		Fingerprint string
		On          bool
	}
	// SetPersonIn lets the key with Fingerprint into the share Share,
	// or no longer.
	SetPersonIn struct {
		Fingerprint, Share string
		In                 bool
	}
	// AddRelay puts the relay at URL on the list.
	AddRelay struct{ URL string }
	// RemoveRelay takes the relay with ID off the list.
	RemoveRelay struct{ ID string }
	// SetDefaultRelay makes the relay with ID the one new shares use.
	SetDefaultRelay struct{ ID string }
	// SetRelayVia sets the relay with ID's Through first offered.
	SetRelayVia struct {
		ID  string
		Via machines.ID
	}
)

// shareRuns are the shares served now.
type shareRuns struct {
	// server serves them, while any is on.
	server  *serve.Server
	runs    map[string]*shareRun
	clients []*serve.Client
	// ids name the clients to the pane, kept while they are in.
	ids  map[*serve.Client]string
	next int
	// codes are the shares' codes, as ShareCodesFile keeps them.
	codes map[string]shareCode
	// people overrides where PeopleFile is, for a test.
	people string
	// views are what each share was last said to show of itself, by
	// share, so it is said again only when it changes.
	views map[string]serve.ShareView
	// name is the user's name, once found: what guests are told the
	// host is called.
	name string
	// client, when set, stands in for the web client of this build, for
	// a test.
	client func() (zipped, sig []byte, ok bool)
	// linkWait, when set, is how long New Link waits for the relay, for
	// a test; unset, it is linkWaitFor.
	linkWait time.Duration
}

// shareRun is one share's ways in, as served.
type shareRun struct {
	// where is how it was started, to start again when it changes, and
	// version the version of its code then.
	where   settings.ShareWhere
	version uint64
	addr    string
	// port and relay are its ways in now, nil for none. Those it had
	// before a change, stopped, are kept in the older ones: whoever came
	// in by them is still in, until the way they came by is narrowed.
	port, relay           *serve.Way
	olderPort, olderRelay []*serve.Way
	rl                    *relay.Listener
	reached               bool
	trouble               string
	troubled              bool
	// links is the place its one-time links open at: see sharePlace.
	links sharePlace
}

// endWays ends the ways in now and before, sending away whoever came in
// by them.
func endWays(now *serve.Way, older []*serve.Way) {
	for _, w := range append(older, now) {
		if err := w.End(); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("sharing: %v", err)
		}
	}
}

// stopWay closes a way in and keeps it among older: those in by it stay.
func stopWay(now *serve.Way, older []*serve.Way) []*serve.Way {
	if now == nil {
		return older
	}
	if err := now.Stop(); err != nil && !errors.Is(err, net.ErrClosed) {
		log.Printf("sharing: %v", err)
	}
	return append(older, now)
}

// shareCode is a share's code on the relay, and the token that keeps it
// there; Version counts the codes it has had. Place is the id of its
// one-time links' place on the relay, relay/s/<Place>/, and PlaceToken
// what keeps it there: the same for as long as the share is kept, so a
// guest's page that lost its connection comes back to it.
type shareCode struct {
	Code       string `json:"code"`
	Token      string `json:"token"`
	Version    uint64 `json:"version"`
	Place      string `json:"place,omitempty"`
	PlaceToken string `json:"placeToken,omitempty"`
}

// CountsAsSharingEdit reports whether the app counts in in
// [Sharing.Edits] as it handles it: one for each, worked or not. It is
// every intent handleSharing does, and nothing else, so a page can tell
// which state first has what it sent.
func CountsAsSharingEdit(in any) bool {
	switch in.(type) {
	case ShowSharing, SharingRowShown, AddShare, RenameShare, RemoveShare,
		EditShare, SetShareHere, RemovePick, ChooseShareFolder, TurnShare,
		NewShareLink, NewShareCode, CopyShareCode, KickGuest, StopAllSharing,
		AddPerson, RemovePerson, RenamePerson, SetPersonRemote, SetPersonIn,
		AddRelay, RemoveRelay, SetDefaultRelay, SetRelayVia:
		return true
	}
	return false
}

// handleSharing does what in asks of the shares, and reports whether it
// was one of theirs: those [CountsAsSharingEdit] names.
func (a *app) handleSharing(in any) bool {
	if !CountsAsSharingEdit(in) {
		return false
	}
	var err error
	switch in := in.(type) {
	case ShowSharing:
		a.showSharingPane(in.Row)
	case SharingRowShown:
		a.setPane(in.Pane, func(p *Pane) { p.Row = "" })
	case AddShare:
		err = a.addShare(in.Name)
	case RenameShare:
		err = a.renameShare(in.ID, in.Name)
	case RemoveShare:
		err = a.removeShare(in.ID)
	case EditShare:
		err = a.editShare(in.ID, in.Edit)
	case SetShareHere:
		err = a.setShareHere(in)
	case RemovePick:
		err = a.removePick(in)
	case ChooseShareFolder:
		err = a.chooseShareFolder(in)
	case TurnShare:
		err = a.turnShare(in.ID, in.On)
	case NewShareLink:
		err = a.newShareLink(in.ID)
	case NewShareCode:
		err = a.newShareCode(in.ID)
	case CopyShareCode:
		err = a.copyShareCode(in.ID)
	case KickGuest:
		err = a.kickGuest(in.ID)
	case StopAllSharing:
		err = a.stopAllSharing()
	case AddPerson:
		err = a.addPerson(in)
	case RemovePerson:
		err = a.removePerson(in.Fingerprint)
	case RenamePerson:
		err = a.renamePerson(in)
	case SetPersonRemote:
		err = a.setPersonRemote(in)
	case SetPersonIn:
		err = a.setPersonIn(in)
	case AddRelay:
		err = a.addRelay(in.URL)
	case RemoveRelay:
		err = a.withSettings(func(s *settings.Settings) error { return s.RemoveRelay(in.ID) })
	case SetDefaultRelay:
		err = a.withSettings(func(s *settings.Settings) error { return s.SetDefaultRelay(in.ID) })
	case SetRelayVia:
		err = a.withSettings(func(s *settings.Settings) error { return s.SetRelayVia(in.ID, string(in.Via)) })
	default:
		// Named by CountsAsSharingEdit and not done here: a test keeps
		// the two lists the same.
		return false
	}
	a.st.Sharing.Edits++
	if err != nil {
		a.failed(sharingFailed(in), err.Error())
	}
	a.showServing()
	return true
}

// sharingFailed heads what is said when in could not be done.
func sharingFailed(in any) string {
	switch in.(type) {
	case ShowSharing:
		return "Couldn't open Sharing"
	case AddShare:
		return "Couldn't add the share"
	case RemoveShare:
		return "Couldn't remove the share"
	case EditShare, RemovePick, SetShareHere:
		return "Couldn't change the share"
	case RenameShare:
		return "Couldn't rename the share"
	case ChooseShareFolder:
		return "Couldn't choose a folder"
	case TurnShare:
		return "Couldn't turn the share on or off"
	case NewShareLink:
		return "Couldn't make a link"
	case NewShareCode:
		return "Couldn't make a new code"
	case CopyShareCode:
		return "Couldn't copy the code"
	case KickGuest:
		return "Couldn't disconnect them"
	case StopAllSharing:
		return "Couldn't stop all sharing"
	case AddPerson:
		return "Couldn't add the person"
	case RemovePerson:
		return "Couldn't remove the person"
	case RenamePerson:
		return "Couldn't rename the person"
	case SetPersonRemote:
		return "Couldn't change whether they may use " + settings.EverythingShare
	case SetPersonIn:
		return "Couldn't change the share"
	case AddRelay:
		return "Couldn't add the relay"
	case RemoveRelay:
		return "Couldn't remove the relay"
	case SetDefaultRelay, SetRelayVia:
		return "Couldn't change the relay"
	}
	return "That didn't work"
}

// withSettings runs do on the settings, or says they could not be read.
func (a *app) withSettings(do func(*settings.Settings) error) error {
	if a.settings == nil {
		return errNoSettings
	}
	return do(a.settings)
}

// showSharingPane goes to the Sharing pane, opening it in the window in
// front when it is closed, at row.
func (a *app) showSharingPane(row string) {
	id := a.paneOf(KindSharing)
	if id == "" {
		a.next++
		id = "p" + itoa(a.next)
		a.addPane(Pane{ID: id, Title: "Sharing", Kind: KindSharing}, nil, Placement{})
	} else {
		a.focusRaised(id)
	}
	if row != "" {
		a.setPane(id, func(p *Pane) { p.Row, p.RowAt = row, p.RowAt+1 })
	}
}

// addShare keeps a new share, through the default relay, and shows it.
func (a *app) addShare(name string) error {
	if a.settings == nil {
		return errNoSettings
	}
	name = strings.TrimSpace(name)
	relayID := ""
	if r, ok := a.settings.DefaultRelay(); ok {
		relayID = r.ID
	}
	sh, err := a.settings.AddShare(name, relayID)
	if err != nil {
		return err
	}
	// Named now, so the log says the name the screen shows: a made-up
	// name may take a number to tell it from the others.
	a.nameShares(a.st.Sharing.People)
	if named, ok := a.settings.Share(sh.ID); ok {
		sh = named
	}
	log.Printf("share %q added", sh.Name)
	a.showSharingPane(SharingRowShare + sh.ID)
	return nil
}

// removeShare stops a share and takes it away.
func (a *app) removeShare(id string) error {
	if a.isAgentShare(id) {
		return a.removeAgentShare(id)
	}
	if a.settings == nil {
		return errNoSettings
	}
	sh, ok := a.settings.Share(id)
	if !ok {
		return nil
	}
	if err := a.settings.RemoveShare(id); err != nil {
		return err
	}
	code := a.shareCodeOf(id)
	a.forgetShareCode(id)
	log.Printf("share %q removed", sh.Name)
	err := a.applyShares()
	// Only now does the relay forget its links' place: turned off, the
	// relay keeps it for the share to come back to.
	a.endSharePlace(sh, code)
	return err
}

// editShare changes a share as the user asks, serving it as changed
// while it is on. A share Share this window… made whose who or what
// changes is the user's own from then on.
func (a *app) editShare(id string, edit func(*settings.Share)) error {
	return a.changeShare(id, true, edit)
}

// changeShare changes a share, serving it as changed while it is on;
// byHand says the user changed it: see editShare.
func (a *app) changeShare(id string, byHand bool, edit func(*settings.Share)) error {
	if a.settings == nil {
		return errNoSettings
	}
	if edit == nil {
		return nil
	}
	if id == settings.EverythingID {
		// Remote access's page changes only how it is reached; the rest
		// of the Everything share is remote access's own, as before.
		if err := a.settings.EditShare(id, func(sh *settings.Share) {
			c := *sh
			edit(&c)
			sh.Where.OnPort, sh.Where.OnRelay = c.Where.OnPort, c.Where.OnRelay
			sh.Where.Relay, sh.Where.RelayVia = c.Where.Relay, c.Where.RelayVia
			// And whether it makes one-time links, which open through
			// remote access's relay, and asks about who comes by one.
			// Links ticked on ask each time to begin with, so a setup
			// from before never lets a link in unasked by itself.
			sh.Who.Ask = c.Who.Ask || c.Who.Links && !sh.Who.Links
			sh.Who.Links = c.Who.Links
		}); err != nil {
			return err
		}
		return a.applyEverythingLinks()
	}
	was, _ := a.settings.Share(id)
	if err := a.settings.EditShare(id, func(sh *settings.Share) {
		edit(sh)
		if byHand {
			keepMarkUnlessChanged(was, sh)
		}
		// Each window and pane picked keeps the name that lasts, to be
		// found again after kakel restarts.
		a.stampPicks(sh.What.Items)
	}); err != nil {
		return err
	}
	sh, _ := a.settings.Share(id)
	if sh.SizeBy != was.SizeBy {
		// Whoever is in now is sized so at once, as the next to come.
		a.sizeLiveBy(id, sh.SizeBy)
	}
	if sh.On {
		if why := shareCannot(sh); why != "" {
			// Changed so it cannot run: off, and said.
			a.keep("that the share is off", a.settings.EditShare(id, func(sh *settings.Share) { sh.On = false }))
			_ = a.applyShares()
			return errors.New(why + ". The share is off")
		}
	}
	return a.applyShares()
}

// shareCannot says why share sh cannot be turned on, or "".
func shareCannot(sh settings.Share) string {
	switch {
	case !sh.Where.OnPort && !sh.Where.OnRelay:
		return "Choose where they reach it: a relay, a port here, or both"
	case sh.Where.OnRelay && sh.Where.Relay == "":
		return "Choose the relay it goes through"
	case sh.Where.OnPort && sh.Where.Port == nil:
		return "Choose the port it listens on"
	case len(sh.Who.People) == 0 && !sh.Who.AllPeople && !sh.Who.Links && !sh.Who.Code:
		return "Choose who may come in: people you know, one-time links or a code"
	case sh.Who.Code && !sh.Where.OnRelay:
		return "A code goes through a relay. Tick A relay too, or turn the code off"
	case sh.Who.Links && !sh.Where.OnRelay:
		return "One-time links go through a relay. Tick A relay too, or turn links off"
	}
	return ""
}

// isAgentShare says id names an agent share.
func (a *app) isAgentShare(id string) bool {
	if a.agents.shares[id] != nil {
		return true
	}
	if a.settings == nil {
		return id == settings.AgentID
	}
	sh, ok := a.settings.Share(id)
	return ok && sh.ForAgent()
}

// turnShare turns a share on or off.
func (a *app) turnShare(id string, on bool) error {
	if a.isAgentShare(id) {
		return a.turnAgent(id, on)
	}
	if a.settings == nil {
		return errNoSettings
	}
	if id == settings.EverythingID {
		if on {
			return a.startServing(a.servedLast())
		}
		return a.stopServing()
	}
	sh, ok := a.settings.Share(id)
	if !ok {
		return fmt.Errorf("there is no share %q", id)
	}
	if on {
		if why := shareCannot(sh); why != "" {
			return errors.New(why)
		}
	}
	if err := a.settings.EditShare(id, func(sh *settings.Share) { sh.On = on }); err != nil {
		return err
	}
	if err := a.applyShares(); err != nil {
		return err
	}
	if run := a.shares.runs[id]; on && run != nil {
		log.Printf("share %q is on, at %s", sh.Name, a.shareWhere(run))
	} else if !on {
		log.Printf("share %q is off", sh.Name)
	}
	return nil
}

// startShares readies the shares as kakel starts: windows and panes
// picked last run are marked, to be found again as their layouts open,
// and the shares on are served again, as they were. The agent share,
// holding panes as kakel last closed, is on again too, to be handed
// them as they are found.
func (a *app) startShares() {
	a.keep("the shares as kakel starts", a.settings.StartShares())
	a.offDeadWindowShares()
	a.startAgentShares()
	if len(a.liveShares()) == 0 {
		return
	}
	if err := a.applyShares(); err != nil {
		a.failed("Couldn't turn the shares on", err.Error())
	} else {
		for _, sh := range a.liveShares() {
			if run := a.shares.runs[sh.ID]; run != nil {
				log.Printf("share %q is on, at %s", sh.Name, a.shareWhere(run))
			}
		}
	}
	a.showServing()
}

// offDeadWindowShares turns off, as kakel starts, each share Share
// this window… made whose window was of the last run and opens from no
// layout: it can never give anything again, as if its window had
// closed (see pickClosed). Off is a pause: Share this window… takes it
// again. A share set up by hand stays on, waiting, as it was.
func (a *app) offDeadWindowShares() {
	for _, sh := range a.settings.Shares() {
		if !sh.On || !madeForAWindow(sh) || !givesNothingEver(sh) {
			continue
		}
		if err := a.settings.EditShare(sh.ID, func(s *settings.Share) { s.On = false }); err != nil {
			a.keep("that the share is off", err)
			continue
		}
		log.Printf("share %q is off: its window was of the last run, and no layout opens it", sh.Name)
	}
}

// shareWhere says where a share is served: its port, its relay, or both.
func (a *app) shareWhere(run *shareRun) string {
	var where []string
	if run.addr != "" {
		where = append(where, run.addr)
	}
	if run.rl != nil {
		where = append(where, run.rl.Addr().String())
	}
	return strings.Join(where, " and ")
}

// liveShares are the shares that are on, Everything not among them.
func (a *app) liveShares() []settings.Share {
	if a.settings == nil {
		return nil
	}
	return slices.DeleteFunc(a.settings.Shares(), func(sh settings.Share) bool {
		return !sh.On || sh.ID == settings.EverythingID || sh.ForAgent()
	})
}

// applyShares serves the shares as they are kept: the server while any
// is on, each one's ways in, and who may come in by each. A share that
// cannot start is turned off, and the error says why.
func (a *app) applyShares() error {
	live := a.liveShares()
	if a.shares.runs == nil {
		a.shares.runs = map[string]*shareRun{}
	}
	on := map[string]settings.Share{}
	for _, sh := range live {
		on[sh.ID] = sh
	}
	for id, run := range a.shares.runs {
		if _, ok := on[id]; !ok {
			a.stopRun(run)
			delete(a.shares.runs, id)
		}
	}
	if len(live) == 0 {
		a.stopSharesServer()
		return nil
	}
	served, err := a.servedShares(live)
	if err != nil {
		return err
	}
	if a.shares.server == nil {
		if err := a.startSharesServer(served); err != nil {
			return err
		}
	} else {
		a.shares.server.SetShares(served)
	}
	var errs []error
	for _, sh := range live {
		if err := a.runShare(sh); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", sh.Name, err))
			a.keep("that the share is off", a.settings.EditShare(sh.ID, func(sh *settings.Share) { sh.On = false }))
			if run := a.shares.runs[sh.ID]; run != nil {
				a.stopRun(run)
				delete(a.shares.runs, sh.ID)
			}
		}
	}
	if len(errs) > 0 {
		// What could not start is off now: served without it.
		if left := a.liveShares(); len(left) == 0 {
			a.stopSharesServer()
		} else if served, err := a.servedShares(left); err == nil {
			a.shares.server.SetShares(served)
		}
	}
	a.keepScopes()
	return errors.Join(errs...)
}

// servedShares are the shares as serve takes them.
func (a *app) servedShares(live []settings.Share) ([]serve.Share, error) {
	known, err := a.peopleKeys()
	if err != nil {
		return nil, err
	}
	out := make([]serve.Share, 0, len(live))
	for _, sh := range live {
		people := sh.Who.People
		// Named: a guest by a link says who it is before it is asked
		// about, as a web page and kakel's Open in kakel both do.
		// Lasting: a guest by a link may come back from another tab.
		s := serve.Share{ID: sh.ID, Ask: sh.Who.Ask, Code: sh.Who.Code, Named: true, Lasting: sh.Who.Links && sh.Who.Lasting,
			CodeVersion: a.shareCodeOf(sh.ID).Version, AwayFor: awayOf(sh.AwayMinutes),
			People: known.Picked(func(fp string) bool { return sh.Who.AllPeople || slices.Contains(people, fp) })}
		out = append(out, s)
	}
	return out, nil
}

// awayOf is how long a share keeps a seat for someone away, by its
// minutes: serve's own for 0, until it stops below 0.
func awayOf(minutes int) time.Duration {
	switch {
	case minutes < 0:
		return -1
	case minutes == 0:
		return 0
	}
	return time.Duration(minutes) * time.Minute
}

// startSharesServer starts the shares' server, with nothing to take
// connections from yet: each share's ways in are its own.
func (a *app) startSharesServer(shares []serve.Share) error {
	keyAt, _, err := a.servePaths()
	if err != nil {
		return err
	}
	hostKey, err := serve.HostKey(keyAt)
	if err != nil {
		return err
	}
	post := func(f func()) { a.events <- f }
	idle := newIdleListener()
	cfg := a.serveConfig()
	cfg.Listeners, cfg.HostKey, cfg.Allowed, cfg.Shares = []net.Listener{idle}, hostKey, &serve.Allowed{}, shares
	cfg.Ask = a.askAboutGuest
	cfg.OnJoin = func(c *serve.Client) { post(func() { a.guestCame(c) }) }
	cfg.OnGone = func(c *serve.Client, why error) { post(func() { a.guestWent(c, why) }) }
	var srv *serve.Server
	cfg.OnStopped = func(err error) {
		post(func() {
			if a.shares.server != srv {
				return
			}
			a.failed("Couldn't keep the shares on", err.Error())
			a.problem()
			a.dropSharesServer()
			a.showServing()
		})
	}
	cfg.OnError = func(err error) { log.Printf("sharing: %v", err) }
	srv, err = serve.Listen(cfg)
	if err != nil {
		return err
	}
	a.shares.server = srv
	a.tellServed()
	return nil
}

// stopSharesServer stops the shares' server, sending everyone in away.
func (a *app) stopSharesServer() {
	srv := a.shares.server
	if srv == nil {
		return
	}
	a.dropSharesServer()
	if err := srv.Close(); err != nil {
		log.Printf("sharing: stopping: %v", err)
	}
}

// dropSharesServer forgets the shares' server and its ways in.
func (a *app) dropSharesServer() {
	for id, run := range a.shares.runs {
		a.stopRun(run)
		delete(a.shares.runs, id)
	}
	a.shares.server, a.shares.clients, a.shares.views = nil, nil, nil
	for c := range a.serving.scoped {
		if c.Share() != "" {
			delete(a.serving.scoped, c)
		}
	}
}

// runShare starts share sh's ways in, or starts them again where they
// have changed.
func (a *app) runShare(sh settings.Share) error {
	run := a.shares.runs[sh.ID]
	if run == nil {
		run = &shareRun{}
		a.shares.runs[sh.ID] = run
	}
	w, was := sh.Where, run.where
	// A way narrowed sends away whoever came in by it: the port no
	// longer ticked, or listening on this machine only where it was all
	// networks; the relay no longer ticked. One of the share's people may
	// come back by a way still open.
	portNarrowed := was.OnPort && (!w.OnPort || was.Reach == settings.ReachAnywhere && w.Reach != settings.ReachAnywhere)
	portChanged := w.OnPort != was.OnPort || w.Reach != was.Reach || !samePort(w.Port, was.Port)
	switch {
	case portNarrowed:
		endWays(run.port, run.olderPort)
		run.port, run.olderPort, run.addr = nil, nil, ""
	case portChanged && run.port != nil:
		run.olderPort = stopWay(run.port, run.olderPort)
		run.port, run.addr = nil, ""
	}
	if w.OnPort && run.port == nil {
		host := "127.0.0.1"
		if w.Reach == settings.ReachAnywhere {
			host = ""
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(*w.Port)))
		if err != nil {
			return fmt.Errorf("listen on port %d: %w", *w.Port, err)
		}
		// The share's own port lets in its own people, links and seats,
		// and nobody else's.
		way, err := a.shares.server.Serve(serve.ShareDoor(ln, sh.ID))
		if err != nil {
			return err
		}
		run.port, run.addr = way, ln.Addr().String()
	}
	code := a.shareCodeOf(sh.ID)
	relayOff := was.OnRelay && !w.OnRelay
	relayChanged := w.OnRelay != was.OnRelay || w.Relay != was.Relay || w.RelayVia != was.RelayVia || code.Version != run.version
	switch {
	case relayOff:
		endWays(run.relay, run.olderRelay)
		run.relay, run.olderRelay = nil, nil
		run.rl, run.reached, run.trouble, run.troubled = nil, false, "", false
	case relayChanged && run.relay != nil:
		run.olderRelay = stopWay(run.relay, run.olderRelay)
		run.relay, run.rl, run.reached, run.trouble, run.troubled = nil, nil, false, "", false
	}
	if w.OnRelay && run.relay == nil {
		r, ok := a.settings.RelayByID(w.Relay)
		if !ok {
			return errors.New("its relay is no longer on the list")
		}
		u, err := relay.ParseURL(r.URL)
		if err != nil {
			return err
		}
		code, err := a.keptShareCode(sh.ID)
		if err != nil {
			return err
		}
		id := sh.ID
		var rl *relay.Listener
		rl, err = relay.Listen(relay.HostConfig{Relay: u, Code: code.Code, Token: code.Token,
			Dialer:  a.relayDialer(machines.ID(w.RelayVia), &throughRefused{}),
			OnState: func(code string, err error) { a.events <- func() { a.shareRelayState(id, rl, code, err) } }})
		if err != nil {
			return err
		}
		way, err := a.shares.server.Serve(serve.CodeDoor(rl, sh.ID, code.Version))
		if err != nil {
			return err
		}
		run.rl, run.relay, run.version = rl, way, code.Version
	}
	if err := a.runSharePlace(a.shares.server, sh, &run.links); err != nil {
		return err
	}
	run.where = w
	return nil
}

// samePort reports whether a and b are the same port, or both none.
func samePort(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// stopRun lets go of a share's ways in.
func (a *app) stopRun(run *shareRun) {
	endWays(run.port, run.olderPort)
	endWays(run.relay, run.olderRelay)
	endWays(run.links.way, run.links.older)
	*run = shareRun{}
}

// shareRelayState hears how a share's place on its relay is going.
func (a *app) shareRelayState(id string, rl *relay.Listener, code string, err error) {
	run := a.shares.runs[id]
	if run == nil || run.rl != rl || code != rl.Code() {
		return
	}
	name := id
	if a.settings != nil {
		if sh, ok := a.settings.Share(id); ok {
			name = sh.Name
		}
	}
	switch {
	case err == nil:
		if !run.reached {
			log.Printf("share %q goes through the relay, as %s", name, rl.Addr())
		}
		run.reached, run.trouble, run.troubled = true, "", false
	default:
		why := err.Error()
		if why != run.trouble {
			log.Printf("couldn't reach the relay for the share %q: %s; trying again", name, why)
		}
		if !run.troubled {
			run.troubled = true
			a.failed("Couldn't reach the relay for "+name, why+"\n\nkakel keeps trying.")
			a.problem()
		}
		run.reached, run.trouble = false, why
	}
	a.showServing()
}

// guestCame notes somebody let in to a share, or waiting to be.
func (a *app) guestCame(c *serve.Client) {
	a.shares.clients = append(a.shares.clients, c)
	if a.shares.ids == nil {
		a.shares.ids = map[*serve.Client]string{}
	}
	a.shares.next++
	a.shares.ids[c] = "g" + strconv.Itoa(a.shares.next)
	a.tellServedView()
	if !c.Waiting() {
		// From the first let in, the share keeps the name it has. One
		// only waiting may yet be turned away: see OnLetIn.
		a.freezeShareName(c.Share())
		a.notify(visitorName(c)+" joined "+a.shareName(c.Share()), "From "+c.Addr+".", "")
	}
	a.showServing()
}

// guestWent notes somebody gone from a share.
func (a *app) guestWent(c *serve.Client, why error) {
	a.shares.clients = slices.DeleteFunc(a.shares.clients, func(have *serve.Client) bool { return have == c })
	delete(a.shares.ids, c)
	delete(a.serving.scoped, c)
	if why != nil && !serve.Ended(why) {
		log.Printf("%s left %s: %v", oneLine(visitorName(c)), a.shareName(c.Share()), why)
	} else {
		log.Printf("%s left %s", oneLine(visitorName(c)), a.shareName(c.Share()))
	}
	a.showServing()
}

// visitorName is what somebody in a share is called: the name their key
// has, or how they came in.
func visitorName(c *serve.Client) string {
	guest, _ := c.Guest()
	switch {
	case strings.TrimSpace(guest) != "":
		return oneLine(guest)
	case c.Name != "" && !strings.HasPrefix(c.Name, "SHA256:"):
		return oneLine(c.Name)
	case c.Via() == serve.ViaLink:
		return "Someone with a link"
	case c.Via() == serve.ViaCode:
		return "Someone with the code"
	}
	return "Someone"
}

// shareName is what the share with id is called.
func (a *app) shareName(id string) string {
	if a.settings != nil {
		if sh, ok := a.settings.Share(id); ok {
			return sh.Name
		}
	}
	return "a share"
}

// askAboutGuest asks the user whether c may come in, from a goroutine of
// the server's. Remember, ticked with Allow, makes them one of the
// share's people, never one with remote access.
func (a *app) askAboutGuest(ctx context.Context, c *serve.Client) bool {
	key := c.Key()
	with := ""
	if _, about := c.Guest(); strings.TrimSpace(about) != "" {
		with = ", with " + oneLine(about)
	}
	who := visitorName(c)
	if guest, _ := c.Guest(); strings.TrimSpace(guest) != "" {
		// A name typed in, not a key anyone knows: say so.
		who = "Someone calling themselves " + oneLine(guest)
	}
	gives := "Allow lets them reach what the share gives, and nothing else."
	if c.Share() == settings.EverythingID {
		gives = "Allow lets them use this whole computer as you: every window, new shells, files and tunnels."
	}
	q := Ask{Title: who + " asks to join " + a.shareNameFrom(c.Share()),
		Text: "From " + c.Addr + ", by " + viaWords(c.Via()) + with + ". " + gives,
		Yes:  "Allow", No: "Refuse", Careful: true}
	if key != nil && c.Share() != settings.EverythingID {
		q.Also = "Remember them for this share"
	}
	answer := make(chan AskAnswered, 1)
	select {
	case a.events <- func() {
		a.askThen(ctx, q, func(ans AskAnswered) { answer <- ans })
	}:
	case <-ctx.Done():
		return false
	}
	select {
	case ans := <-answer:
		if !ans.Yes {
			return false
		}
		if n := len(ans.Answers); key != nil && n > 0 && ans.Answers[n-1] == "yes" {
			share, name := c.Share(), visitorName(c)+" from "+hostOf(c.Addr)
			a.events <- func() {
				if err := a.rememberGuest(share, key, name); err != nil {
					a.failed("Couldn't remember them", err.Error())
				}
				a.showServing()
			}
		}
		return true
	case <-ctx.Done():
		return false
	}
}

// shareNameFrom is shareName, from a goroutine other than the program's:
// the settings guard themselves.
func (a *app) shareNameFrom(id string) string { return a.shareName(id) }

// hostOf is the machine of an address, without its port.
func hostOf(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// viaWords says how somebody came in.
func viaWords(v serve.Via) string {
	switch v {
	case serve.ViaPerson:
		return "their own key"
	case serve.ViaLink:
		return "a one-time link"
	case serve.ViaCode:
		return "the code"
	}
	return "a key let into " + settings.EverythingShare
}

// rememberGuest makes key one of the people of the share with id, known
// as name: kept in PeopleFile, never in authorized_keys.
func (a *app) rememberGuest(id string, key ssh.PublicKey, name string) error {
	if a.settings == nil {
		return errNoSettings
	}
	fp := serve.Fingerprint(key)
	known, err := a.peopleKeys()
	if err != nil {
		return err
	}
	if _, ok := known.Who(key); !ok {
		at, err := a.peoplePath()
		if err != nil {
			return err
		}
		if _, err := serve.Allow(at, authorizedLine(key, name)); err != nil {
			return err
		}
	}
	if err := a.settings.EditShare(id, func(sh *settings.Share) {
		if !slices.Contains(sh.Who.People, fp) {
			sh.Who.People = append(sh.Who.People, fp)
			// Who it lets in changed: it is the user's own now.
			sh.ForWindow = false
		}
	}); err != nil {
		return err
	}
	log.Printf("remembered %s for %s", oneLine(name), a.shareName(id))
	return a.applyShares()
}

// authorizedLine is key as a line of authorized_keys, named name.
func authorizedLine(key ssh.PublicKey, name string) string {
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	if name = strings.Join(strings.Fields(name), " "); name != "" {
		line += " " + name
	}
	return line
}

// kickGuest puts somebody out for good: from a share, or from remote
// access.
func (a *app) kickGuest(id string) error {
	for c, have := range a.shares.ids {
		if have == id {
			if a.shares.server == nil {
				return c.Close()
			}
			return a.shares.server.Kick(c)
		}
	}
	for c, have := range a.serving.ids {
		if have == id {
			// This client and no other, whoever else came from the same
			// place under the same name.
			if a.serving.server == nil {
				return c.Close()
			}
			return a.serving.server.Kick(c)
		}
	}
	return errors.New("they had already gone")
}

// stopAllSharing turns every way in off.
func (a *app) stopAllSharing() error {
	var errs []error
	if a.serving.server != nil {
		errs = append(errs, a.stopServing())
	}
	if a.settings != nil {
		for _, sh := range a.liveShares() {
			errs = append(errs, a.settings.EditShare(sh.ID, func(sh *settings.Share) { sh.On = false }))
		}
	}
	a.stopSharesServer()
	errs = append(errs, a.stopSharing())
	log.Print("all sharing stopped")
	a.worked("All sharing stopped", "Nobody can reach this kakel now.", "")
	return errors.Join(errs...)
}

// parseShareKeyLink reads a one-time link to a share as kakel wrote it
// before links opened at relay/s/: the relay and the code the share is
// reached by, then the share and the link's secret, after the #.
// Connect to Another kakel still reads it, for one release.
func parseShareKeyLink(s string) (relay.Link, string, serve.LinkSecret, bool) {
	s = strings.TrimSpace(s)
	hash := strings.LastIndex(s, "#")
	if hash < 0 {
		return relay.Link{}, "", serve.LinkSecret{}, false
	}
	parts := strings.Split(s[hash+1:], "/")
	if len(parts) != 3 || parts[1] == "" {
		return relay.Link{}, "", serve.LinkSecret{}, false
	}
	l, err := relay.ParseLink(s[:hash+1] + parts[0])
	if err != nil {
		return relay.Link{}, "", serve.LinkSecret{}, false
	}
	secret, err := serve.ParseLinkSecret(parts[2])
	if err != nil {
		return relay.Link{}, "", serve.LinkSecret{}, false
	}
	return l, parts[1], secret, true
}

// newShareCode gives a share a new code on its relay, or an agent
// share a new code of its own.
func (a *app) newShareCode(id string) error {
	if id == settings.EverythingID {
		return a.newRelayCode()
	}
	if a.isAgentShare(id) {
		return a.newAgentShareCode(id)
	}
	c, err := a.keptShareCode(id)
	if err != nil {
		return err
	}
	c.Code, c.Version = relay.NewCode(), c.Version+1
	if err := a.keepShareCode(id, c); err != nil {
		return err
	}
	log.Printf("%s has a new code", a.shareName(id))
	return a.applyShares()
}

// copyShareCode copies the relay and the code of a share.
func (a *app) copyShareCode(id string) error {
	if id == settings.EverythingID {
		return a.copyRelayLink()
	}
	run := a.shares.runs[id]
	if run == nil || run.rl == nil {
		return errors.New("the share is not on a relay now")
	}
	a.worked("Code copied", "Paste it into Connect to Another kakel on the other machine. It holds the relay's secret.", run.rl.Link().String())
	return nil
}

// shareCodeOf is the code kept for share id, empty when none is.
func (a *app) shareCodeOf(id string) shareCode {
	if a.shares.codes == nil {
		if err := a.readShareCodes(); err != nil {
			log.Printf("sharing: %v", err)
		}
	}
	return a.shares.codes[id]
}

// keptShareCode is share id's code, made and kept the first time.
func (a *app) keptShareCode(id string) (shareCode, error) {
	c := a.shareCodeOf(id)
	if c.Code != "" {
		return c, nil
	}
	c.Code, c.Token = relay.NewCode(), relay.NewToken()
	return c, a.keepShareCode(id, c)
}

// readShareCodes reads ShareCodesFile.
func (a *app) readShareCodes() error {
	a.shares.codes = map[string]shareCode{}
	at, err := a.shareCodesPath()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(at)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	}
	if err := json.Unmarshal(raw, &a.shares.codes); err != nil {
		a.shares.codes = map[string]shareCode{}
		return fmt.Errorf("read %s: %w", at, err)
	}
	return nil
}

// keepShareCode keeps c as share id's code.
func (a *app) keepShareCode(id string, c shareCode) error {
	a.shareCodeOf(id)
	a.shares.codes[id] = c
	return a.writeShareCodes()
}

// forgetShareCode lets go of the code of a share taken away.
func (a *app) forgetShareCode(id string) {
	if _, ok := a.shares.codes[id]; ok || a.shareCodeOf(id).Code != "" {
		delete(a.shares.codes, id)
		if err := a.writeShareCodes(); err != nil {
			log.Printf("sharing: %v", err)
		}
	}
}

// writeShareCodes writes ShareCodesFile, readable by nobody else.
func (a *app) writeShareCodes() error {
	at, err := a.shareCodesPath()
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(a.shares.codes, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(at, raw, 0o600); err != nil {
		return fmt.Errorf("keep the shares' codes: %w", err)
	}
	return nil
}

// shareCodesPath is where the shares' codes are kept: beside the host
// key.
func (a *app) shareCodesPath() (string, error) {
	keyAt, _, err := a.servePaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(keyAt), ShareCodesFile), nil
}

// peoplePath is where the people known only to shares are kept: beside
// authorized_keys.
func (a *app) peoplePath() (string, error) {
	if a.shares.people != "" {
		return a.shares.people, nil
	}
	_, allowedAt, err := a.servePaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(allowedAt), PeopleFile), nil
}

// peopleKeys are every key kakel knows: those with remote access, then
// those known only to shares.
func (a *app) peopleKeys() (*serve.Allowed, error) {
	remote, _, err := a.servingAllowed()
	if err != nil {
		return nil, err
	}
	at, err := a.peoplePath()
	if err != nil {
		return nil, err
	}
	only, err := serve.LoadAllowed(at)
	if err != nil {
		return nil, err
	}
	return remote.Plus(only), nil
}

// addPerson adds a key to the people, and to a share. Added to the
// Everything share, from the Remote access page, it gets remote access:
// it goes into authorized_keys, as Add Key always did, or moves there
// from the people known only to shares.
func (a *app) addPerson(in AddPerson) error {
	text := in.Text
	if strings.TrimSpace(in.Path) != "" {
		raw, err := readSmall(in.Path, pubKeyLimit)
		if err != nil {
			return err
		}
		text = string(raw)
	}
	key, _, err := serve.ParseKey(text)
	if err != nil {
		return err
	}
	if in.Share == settings.EverythingID {
		return a.addRemotePerson(key, text)
	}
	known, err := a.peopleKeys()
	if err != nil {
		return err
	}
	name, had := known.Who(key)
	if !had {
		at, err := a.peoplePath()
		if err != nil {
			return err
		}
		if name, err = serve.Allow(at, text); err != nil {
			return err
		}
		log.Printf("%s added to the people", oneLine(name))
	}
	if in.Share != "" {
		return a.setPersonIn(SetPersonIn{Fingerprint: serve.Fingerprint(key), Share: in.Share, In: true})
	}
	if had {
		return fmt.Errorf("kakel knows that key already, as %s", name)
	}
	a.applyAllowedEverywhere()
	return nil
}

// addRemotePerson gives key, written as text, remote access.
func (a *app) addRemotePerson(key ssh.PublicKey, text string) error {
	remote, allowedAt, err := a.servingAllowed()
	if err != nil {
		return err
	}
	if name, ok := remote.Who(key); ok {
		return fmt.Errorf("%s may use %s already", name, settings.EverythingShare)
	}
	at, err := a.peoplePath()
	if err != nil {
		return err
	}
	only, err := serve.LoadAllowed(at)
	if err != nil {
		return err
	}
	if _, ok := only.Who(key); ok {
		return a.setPersonRemote(SetPersonRemote{Fingerprint: serve.Fingerprint(key), On: true})
	}
	name, err := serve.Allow(allowedAt, text)
	if err != nil {
		return err
	}
	log.Printf("%s may use %s", oneLine(name), settings.EverythingShare)
	a.applyAllowedEverywhere()
	a.worked(name+" may connect", "Their kakel can use this whole kakel as you while "+settings.EverythingShare+" is on.", "")
	return nil
}

// removePerson forgets a key: from remote access, the people and every
// share.
func (a *app) removePerson(fp string) error {
	if a.settings == nil {
		return errNoSettings
	}
	_, allowedAt, err := a.servingAllowed()
	if err != nil {
		return err
	}
	peopleAt, err := a.peoplePath()
	if err != nil {
		return err
	}
	removed := false
	for _, at := range []string{allowedAt, peopleAt} {
		if _, err := serve.Disallow(at, fp); err == nil {
			removed = true
		} else if !errors.Is(err, fs.ErrNotExist) && !strings.Contains(err.Error(), "was not among") {
			return err
		}
	}
	for _, sh := range a.settings.Shares() {
		if slices.Contains(sh.Who.People, fp) {
			if err := a.settings.EditShare(sh.ID, func(sh *settings.Share) {
				sh.Who.People = slices.DeleteFunc(sh.Who.People, func(have string) bool { return have == fp })
			}); err != nil {
				return err
			}
		}
	}
	if !removed {
		return errors.New("kakel did not know that key")
	}
	log.Printf("%s forgotten", fp)
	a.applyAllowedEverywhere()
	return nil
}

// renamePerson gives a key a name, in whichever file lists it.
func (a *app) renamePerson(in RenamePerson) error {
	_, allowedAt, err := a.servingAllowed()
	if err != nil {
		return err
	}
	peopleAt, err := a.peoplePath()
	if err != nil {
		return err
	}
	var errs []error
	done := false
	for _, at := range []string{allowedAt, peopleAt} {
		keys, err := serve.LoadAllowed(at)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if slices.ContainsFunc(keys.Keys(), func(k serve.AllowedKey) bool { return k.Fingerprint == in.Fingerprint }) {
			errs = append(errs, serve.Rename(at, in.Fingerprint, strings.TrimSpace(in.Name)))
			done = true
		}
	}
	if !done && len(errs) == 0 {
		return errors.New("kakel does not know that key")
	}
	a.applyAllowedEverywhere()
	return errors.Join(errs...)
}

// setPersonRemote moves a key between authorized_keys and PeopleFile:
// in the one it has remote access, in the other only its shares.
func (a *app) setPersonRemote(in SetPersonRemote) error {
	_, allowedAt, err := a.servingAllowed()
	if err != nil {
		return err
	}
	peopleAt, err := a.peoplePath()
	if err != nil {
		return err
	}
	from, to := peopleAt, allowedAt
	if !in.On {
		from, to = allowedAt, peopleAt
	}
	line, err := keyLine(from, in.Fingerprint)
	if err != nil {
		return err
	}
	if _, err := serve.Allow(to, line); err != nil {
		return err
	}
	if _, err := serve.Disallow(from, in.Fingerprint); err != nil {
		return err
	}
	if in.On {
		log.Printf("%s may use %s", in.Fingerprint, settings.EverythingShare)
	} else {
		log.Printf("%s can no longer use %s", in.Fingerprint, settings.EverythingShare)
	}
	a.applyAllowedEverywhere()
	return nil
}

// keyLine is the line of the file at path that lists the key with
// fingerprint fp, as Allow takes it.
func keyLine(path, fp string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if key, _, err := serve.ParseKey(line); err == nil && serve.Fingerprint(key) == fp {
			return line, nil
		}
	}
	return "", errors.New("kakel does not know that key")
}

// setPersonIn lets a key into a share, or no longer.
func (a *app) setPersonIn(in SetPersonIn) error {
	if a.settings == nil {
		return errNoSettings
	}
	if in.Share == settings.EverythingID {
		return a.setPersonRemote(SetPersonRemote{Fingerprint: in.Fingerprint, On: in.In})
	}
	if err := a.settings.EditShare(in.Share, func(sh *settings.Share) {
		sh.Who.People = slices.DeleteFunc(sh.Who.People, func(have string) bool { return have == in.Fingerprint })
		if in.In {
			sh.Who.People = append(sh.Who.People, in.Fingerprint)
		}
		// Who it lets in changed by hand: it is the user's own now.
		sh.ForWindow = false
	}); err != nil {
		return err
	}
	return a.applyShares()
}

// applyAllowedEverywhere has remote access and the shares take the keys
// as the files say now.
func (a *app) applyAllowedEverywhere() {
	a.applyAllowed()
	if err := a.applyShares(); err != nil {
		a.failed("Couldn't keep the shares on", err.Error())
	}
}

// addRelay puts a relay on the list.
func (a *app) addRelay(url string) error {
	if a.settings == nil {
		return errNoSettings
	}
	r, err := a.settings.KeepRelay(url, "")
	if err != nil {
		return err
	}
	log.Printf("relay %s added", r.Host())
	return nil
}

// windowsSeen are the numbers of kakel's own windows with a pane
// guest c sees, as the window's sidebar lists them.
func (a *app) windowsSeen(c *serve.Client) []int {
	shown, known := c.Shown()
	if !known {
		if sc := c.Scope(); sc != nil {
			shown = sc.Panes
		} else {
			// A share of everything: every window with a pane.
			for _, p := range a.st.Panes {
				shown = append(shown, p.ID)
			}
		}
	}
	var out []int
	for _, id := range shown {
		if n, ok := a.paneWin(id); ok && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// showSharing works out the shares and the people as the pane shows
// them. It runs with showServing.
func (a *app) showSharing() {
	s := Sharing{Edits: a.st.Sharing.Edits}
	a.showShare()
	if a.settings == nil {
		a.st.Sharing = s
		return
	}
	byShare := map[string][]Guest{}
	for _, c := range a.shares.clients {
		g := Guest{ID: a.shares.ids[c], Name: visitorName(c), From: c.Addr, Via: c.Via(), Since: c.At, Waiting: c.Waiting()}
		if k := c.Key(); k != nil {
			g.Key = serve.Fingerprint(k)
		}
		byShare[c.Share()] = append(byShare[c.Share()], g)
	}
	for _, c := range a.serving.clients {
		g := Guest{ID: a.serving.ids[c], Name: oneLine(c.Name), From: c.Addr, Since: c.At}
		if c.Share() != "" {
			// One who came by a link to the Everything share.
			g.Name, g.Via, g.Waiting = visitorName(c), c.Via(), c.Waiting()
		}
		byShare[settings.EverythingID] = append(byShare[settings.EverythingID], g)
	}
	for _, sh := range a.settings.Shares() {
		st := ShareState{Share: sh, In: byShare[sh.ID]}
		if sh.ForAgent() {
			// Its row, from the agent's own state: Agents has the rest.
			if ag, ok := a.st.AgentShare(sh.ID); ok {
				st.Live, st.On = ag.On, ag.On
			}
			s.Shares = append(s.Shares, st)
			continue
		}
		if r, ok := a.settings.RelayByID(sh.Where.Relay); ok {
			st.RelayHost = r.Host()
		}
		if sh.ID == settings.EverythingID {
			st.Name = settings.EverythingName
			sv := a.st.Serving
			st.Live, st.Addr, st.Code, st.Reached, st.Trouble = sv.On, sv.Addr, sv.Code, sv.Reached, sv.RelayTrouble
			st.On = sv.On
			st.Link, st.LinkUntil = madeLink(a.serving.server, &a.serving.links)
			if sv.Relayed {
				st.RelayHost = sv.RelayHost
			}
		} else if run := a.shares.runs[sh.ID]; run != nil {
			st.Live, st.Addr, st.Reached, st.Trouble = true, run.addr, run.reached, run.trouble
			if st.Trouble == "" {
				st.Trouble = run.links.trouble
			}
			st.Link, st.LinkUntil = madeLink(a.shares.server, &run.links)
			st.MakingLink = run.links.linkAsked
			if run.rl != nil {
				st.Code = run.rl.Code()
			}
		}
		if st.Code == "" && sh.ID != settings.EverythingID {
			st.Code = a.shareCodeOf(sh.ID).Code
		}
		st.AgentLoses = a.agentLoses(sh)
		s.Shares = append(s.Shares, st)
	}
	remote, _, rerr := a.servingAllowed()
	var only *serve.Allowed
	at, err := a.peoplePath()
	if err == nil {
		only, err = serve.LoadAllowed(at)
	}
	if err = errors.Join(rerr, err); err != nil {
		s.PeopleProblem = err.Error()
		if s.PeopleProblem != a.st.Sharing.PeopleProblem {
			log.Printf("Couldn't read the people kakel knows: %s", s.PeopleProblem)
		}
	}
	add := func(keys *serve.Allowed, isRemote bool) {
		for _, k := range keys.Keys() {
			if slices.ContainsFunc(s.People, func(p Person) bool { return p.Fingerprint == k.Fingerprint }) {
				continue
			}
			p := Person{Name: k.Name, Fingerprint: k.Fingerprint, Type: k.Type, Remote: isRemote}
			for _, sh := range s.Shares {
				in := sh.Who.AllPeople || slices.Contains(sh.Who.People, k.Fingerprint)
				if sh.ID == settings.EverythingID {
					// Remote access lets in the keys that have it.
					in = isRemote
				}
				if in {
					p.Shares = append(p.Shares, sh.ID)
				}
			}
			s.People = append(s.People, p)
		}
	}
	if remote != nil {
		add(remote, true)
	}
	if only != nil {
		add(only, false)
	}
	if remote != nil {
		s.Here = a.localKeys(remote.Plus(only))
	}
	a.showShareNames(&s)
	for _, w := range a.liveWins() {
		sw := PickWindow{N: w.id}
		for _, p := range a.panesIn(w) {
			if servedKind(p.Kind) == "" {
				continue
			}
			sw.Panes = append(sw.Panes, PickPane{ID: p.ID, Title: p.Title, Kind: p.Kind})
		}
		sw.Title = a.pickWindowTitle(w)
		s.Windows = append(s.Windows, sw)
	}
	a.st.Sharing = s
}

// savedShareScope is what a client of the saved share with id reaches:
// nil for everything, and false for no share by that id.
func (a *app) savedShareScope(id string) (*shareScope, bool) {
	if a.settings == nil {
		return nil, false
	}
	sh, ok := a.settings.Share(id)
	if !ok || !sh.On || id == settings.EverythingID || sh.ForAgent() {
		return nil, false
	}
	if sh.What.Everything {
		return nil, true
	}
	// Its windows, panes and this computer's folders, each as its item
	// may or else as the share may.
	sc, _ := shareScopeOf(sh)
	return &sc, true
}

// idleListener is a listener that takes no connection until closed: a
// server to start on, before the ways in it is served by come.
type idleListener struct {
	once sync.Once
	done chan struct{}
}

func newIdleListener() *idleListener { return &idleListener{done: make(chan struct{})} }

func (l *idleListener) Accept() (net.Conn, error) {
	<-l.done
	return nil, net.ErrClosed
}

func (l *idleListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *idleListener) Addr() net.Addr { return idleAddr{} }

type idleAddr struct{}

func (idleAddr) Network() string { return "none" }
func (idleAddr) String() string  { return "nowhere" }
