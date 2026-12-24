package app

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/agent"
	"github.com/marrasen/kakel/agenthost"
	"github.com/marrasen/kakel/agentterm"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/ui"
	uiterm "github.com/marrasen/kakel/ui/term"
)

// Share with Agent: panes shared with an AI agent on this computer, or
// on another of your kakels the user ticks (agentoffer.go).
// There may be as many agent shares as the user likes, each a saved
// share (settings.Share.ForAgent) with its own panes, what each pane
// allows, and its own code. Share with Agent… makes a new one each time.
// The user ticks panes of any window and gives a program they are
// talking to the share's code. With it, through kakel's MCP server, the
// agent can read those panes, type into them and wait for them to
// settle, and reaches nothing else: a code reaches its own share's panes
// only.
//
// Off is a pause. It lets nobody new in and puts out the agents in it,
// and keeps the panes, what each allows and the code: on again, the same
// code reaches the same panes, once the agent gives it again. Only New
// Code changes the code, and only Remove Share… throws the share away.
// The listener is up, on the loopback address, while any agent share is
// on. Its port is new each time, and kept in agent.PortFile in the
// settings directory, where kakel -mcp finds it: a code carries no port.
//
// Each share's code is kept in ShareCodesFile under the share's id, and
// whether it is on in the saved share, so an agent share on as kakel
// closed is on again as it starts, with the same code. The panes ticked
// are kept in the saved share, each with what it allows, which starts
// as Read only with every other box off. Their ids last one run, so
// each keeps its layout and slot too, to be found again after kakel
// restarts and handed back to its own share: see sharepicks.go.

// Share is an agent share, as the window shows it: its code, and the
// panes in it with what each allows.
type Share struct {
	// ID is the saved share's id, and Name its name.
	ID, Name string
	// On says agents may come in by the code. Code is kept while off.
	On   bool
	Code string
	// Working counts the agents in it now.
	Working int
	Panes   []SharedPane
	// Host is the agent program the prompt is written for.
	Host string
	// Kakels are the other kakels of the network, with whether an agent
	// there may use the share.
	Kakels []ShareKakel
}

// AgentShare is the agent share with id, or with id "" the first; and
// whether there is one.
func (st State) AgentShare(id string) (Share, bool) {
	for _, sh := range st.Agents {
		if id == "" || sh.ID == id {
			return sh, true
		}
	}
	return Share{}, false
}

// AgentOn says pane id is in an agent share that is on, and so may be
// worked in by an agent.
func (st State) AgentOn(id string) bool {
	return slices.ContainsFunc(st.AgentPanes(), func(p SharedPane) bool { return p.Pane == id })
}

// AgentPanes are the panes of every agent share that is on, each once:
// as the first share that has it shows it.
func (st State) AgentPanes() []SharedPane {
	var out []SharedPane
	for _, sh := range st.Agents {
		if !sh.On {
			continue
		}
		for _, p := range sh.Panes {
			if !slices.ContainsFunc(out, func(q SharedPane) bool { return q.Pane == p.Pane }) {
				out = append(out, p)
			}
		}
	}
	return out
}

// AgentWindow is one of kakel's windows, and its terminals the agent
// may be given.
type AgentWindow struct {
	N     int
	Title string
	Panes []AgentOffer
}

// AgentOffer is a terminal the agent may be given. Cannot says why it
// cannot be ticked, "" when it can: a pane of another kakel that lets
// this one only watch there.
type AgentOffer struct {
	ID, Title string
	Machine   machines.ID
	Cannot    string
}

// SharedPane is one pane in the share.
type SharedPane struct {
	Pane string
	May  settings.AgentMay
	// Note says whether an agent is working in it or it is only
	// offered.
	Note string
	// From is the pane the user ticked that this one goes by, when the
	// agent opened it; "" for a pane the user ticked.
	From string
}

// Intents for sharing panes with an agent. Share names the agent share
// by its saved id; "" is the first, made when there is none.
type (
	// SharePane puts a pane into an agent share, turning it on when it
	// is off.
	SharePane struct{ Share, Pane string }
	// UnsharePane takes a pane out of an agent share, or out of every
	// one with Share "".
	UnsharePane struct{ Share, Pane string }
	// NewAgentShare makes a new agent share, turns it on, puts Pane in
	// it when it is a terminal, and shows its page.
	NewAgentShare struct{ Pane string }
	// StopSharing turns every agent share off.
	StopSharing struct{}
	// SetAgentMay says what the agent may do in a pane beyond reading
	// and typing.
	SetAgentMay struct {
		Share, Pane string
		May         settings.AgentMay
	}
	// CopyAgentPrompt puts the prompt that hands the share to an agent
	// program on the clipboard, and CopyAgentSetup the line that adds
	// the MCP server to it. Kakel is where the agent runs, by device ID,
	// "" for this computer.
	CopyAgentPrompt struct{ Share, Host, Kakel string }
	CopyAgentSetup  struct{ Share, Host, Kakel string }
)

// agents is the program's side of the agent shares.
type agents struct {
	server *agent.Server
	// live is server, for other goroutines to read.
	live atomic.Pointer[agent.Server]
	// proof is the key server proves itself with, in the port file.
	proof []byte
	// hosts says another kakel offered its agent shares to the agents
	// here, so this one listens for them until it leaves the network.
	hosts bool
	// offers are the kakels this one offers its agent shares to, by
	// device ID, and places where an agent on each runs, kept for the
	// setup once it was offered a share in this run.
	offers map[string]*agentReach
	places map[string]serve.AgentPlace
	// shares are the agent shares this run has used, by saved id.
	shares map[string]*share
	// opening counts the opens on their way, by the pane the user
	// ticked that they go by, so opens at once stop at mostOpened too.
	opening map[*handover]int
	next    uint64
	// watched stands in for onlyWatched in a test, nil otherwise.
	watched func(pane string) bool
}

// share is an agent share: a set of panes behind one code.
type share struct {
	// key is the saved share's id; id names it to agents, and begins the
	// name of every pane in it, so a pane of one share is not reached by
	// another's code. Each turn on, and a new code, gives it a new id:
	// an agent let in before has to give the code again.
	key  string
	id   uint64
	code string
	// on says the code lets agents in. Off, it keeps its panes and code.
	on    bool
	panes map[string]*handover
	// made orders the shares made without settings.
	made uint64
	// working counts the agents connected to it, and workingOn those on
	// another kakel, by its device ID.
	working   int
	workingOn map[string]int
}

// handover is one pane in a share, and what the agent has done there.
type handover struct {
	pane string
	n    uint64
	in   *share
	// read is the last reading given, lines how many lines it holds,
	// and size the pane's size then; a reading still current is given
	// again rather than taken again.
	read  *uiterm.Reading
	lines int
	size  ui.Size
	// typing is where the agent last typed.
	typing agentterm.Typing
	// given says the agent has seen the pane.
	given bool
	may   settings.AgentMay
	// from is the pane this one was opened from, by the agent.
	from *handover
	// ask is the last thing an agent asked the user for here, and askFrom
	// the kakel it ran at, "" for this computer.
	ask     *uiterm.SecretAsk
	askFrom string
}

func (h *handover) name() string {
	return strconv.FormatUint(h.in.id, 10) + "." + strconv.FormatUint(h.n, 10)
}

// allowed is what a pane allows: its own boxes, or for a pane the
// agent opened, those of the pane it opened it from. A pane whose chain
// back to a pane the user ticked is broken allows reading only: the
// zero AgentMay would let the agent type.
func (g *agents) allowed(h *handover) settings.AgentMay {
	for from := h; from != nil; from = from.from {
		if from.in == nil || from.in.panes[from.pane] != from {
			break
		}
		if from.from == nil {
			return from.may
		}
	}
	return settings.AgentMay{ReadOnly: true}
}

// root is the pane the user ticked that pane h goes by: h itself when
// the user ticked it, or the first pane of the chain it was opened
// from.
func root(h *handover) *handover {
	for h.from != nil {
		h = h.from
	}
	return h
}

// landed says an open under top is no longer on its way.
func (g *agents) landed(top *handover) {
	if g.opening[top]--; g.opening[top] <= 0 {
		delete(g.opening, top)
	}
}

// byID is the agent share agents know by id, or nil.
func (g *agents) byID(id uint64) *share {
	for _, sh := range g.shares {
		if sh.id == id {
			return sh
		}
	}
	return nil
}

// startMay is what a pane the user ticks allows until they tick more:
// reading it, and nothing else.
var startMay = settings.AgentMay{ReadOnly: true}

// mostOpened is how many panes an agent may open under one it was
// given, counting those it opens from panes it opened.
const mostOpened = 4

// terminal returns the terminal in pane id, or nil.
func (a *app) terminal(id string) *uiterm.Terminal {
	if sh := a.shells.Get(id); sh != nil && a.kindOfPane(id) == KindTerminal {
		return sh.T
	}
	return nil
}

// agentKeys are the agent shares' saved ids, in the order they were
// made: the saved ones, then any this run has without settings.
func (a *app) agentKeys() []string {
	var keys []string
	if a.settings != nil {
		for _, sh := range a.settings.AgentShares() {
			keys = append(keys, sh.ID)
		}
	}
	var more []*share
	for k, sh := range a.agents.shares {
		if !slices.Contains(keys, k) {
			more = append(more, sh)
		}
	}
	slices.SortFunc(more, func(x, y *share) int { return int(x.made) - int(y.made) })
	for _, sh := range more {
		keys = append(keys, sh.key)
	}
	return keys
}

// agentShare is the agent share with saved id key as this run has it,
// made off with no code the first time it is asked for. key "" is the
// first, made, saved, when there is none. Nil for an id that names no
// agent share.
func (a *app) agentShare(key string) (*share, error) {
	if key == "" {
		if keys := a.agentKeys(); len(keys) > 0 {
			key = keys[0]
		} else if a.settings != nil {
			sh, err := a.settings.AddAgentShare()
			if err != nil {
				return nil, err
			}
			key = sh.ID
		} else {
			key = settings.AgentID
		}
	}
	if sh := a.agents.shares[key]; sh != nil {
		return sh, nil
	}
	if a.settings != nil {
		if sh, ok := a.settings.Share(key); !ok || !sh.ForAgent() {
			return nil, errors.New("that agent share is gone")
		}
	}
	if a.agents.shares == nil {
		a.agents.shares = map[string]*share{}
	}
	a.agents.next++
	sh := &share{key: key, panes: map[string]*handover{}, made: a.agents.next}
	if a.settings != nil {
		// The code it had last run, kept as share codes are.
		sh.code = a.shareCodeOf(key).Code
	}
	a.agents.shares[key] = sh
	return sh, nil
}

// agentName is what agent share sh is called.
func (a *app) agentName(sh *share) string {
	if a.settings != nil {
		if saved, ok := a.settings.Share(sh.key); ok && saved.Name != "" {
			return saved.Name
		}
	}
	return settings.AgentName
}

// sharePane puts a pane into an agent share. A share that is off stays
// off, as off is a pause; a share this makes, there being none, is
// turned on.
func (a *app) sharePane(key, id string) error {
	if a.terminal(id) == nil {
		return errors.New("only a terminal pane can be shared with an agent")
	}
	if why := a.agentCannot(id); why != "" {
		return errors.New(why)
	}
	made := key == "" && len(a.agentKeys()) == 0
	sh, err := a.agentShare(key)
	if err != nil {
		return err
	}
	if sh.panes[id] != nil {
		return nil
	}
	if made {
		if err := a.turnAgentOn(sh); err != nil {
			return err
		}
	}
	if sh.panes[id] == nil {
		a.handInto(sh, id).may = startMay
		a.keepAgentPanes(sh)
	}
	a.showShare()
	return nil
}

// newAgentShare makes a new agent share, turns it on, puts pane in it
// when it is a terminal, and shows its page.
//
// An agent share that is off, gives no pane and has never been on, as
// the one an older kakel leaves, is used rather than another made
// beside it.
func (a *app) newAgentShare(pane string) error {
	key := a.unusedAgentShare()
	switch {
	case key != "":
		// A new share, as the user sees it: ticked for no kakel.
		if saved, _ := a.settings.Share(key); len(saved.Kakels) > 0 {
			if err := a.settings.EditShare(key, func(sh *settings.Share) { sh.Kakels, sh.KakelsFor = nil, "" }); err != nil {
				return err
			}
		}
	case a.settings != nil:
		saved, err := a.settings.AddAgentShare()
		if err != nil {
			return err
		}
		key = saved.ID
	default:
		// Without settings, an id of the shape a saved one has.
		key = settings.AgentID
		for n := 1; a.agents.shares[key] != nil; n++ {
			key = "s" + strconv.Itoa(n)
		}
	}
	sh, err := a.agentShare(key)
	if err != nil {
		return err
	}
	log.Printf("%s made", a.agentName(sh))
	err = a.turnAgentOn(sh)
	if err == nil && pane != "" && a.terminal(pane) != nil && a.agentCannot(pane) == "" {
		err = a.sharePane(key, pane)
	}
	// The Sharing pane's list too, not the agent shares alone: its page
	// opens on the share, which must be among the shares it lists, or
	// the pane shows the overview instead.
	a.showServing()
	a.showSharingPane(SharingRowShare + key)
	return err
}

// unusedAgentShare is the saved id of an agent share that is off, gives
// no pane and has never been on, so has no code; "" when there is none.
func (a *app) unusedAgentShare() string {
	if a.settings == nil {
		return ""
	}
	for _, saved := range a.settings.AgentShares() {
		if saved.On || len(saved.What.Items) > 0 {
			continue
		}
		if sh := a.agents.shares[saved.ID]; sh != nil && (sh.on || sh.code != "" || len(sh.panes) > 0) {
			continue
		}
		if a.shareCodeOf(saved.ID).Code != "" {
			continue
		}
		return saved.ID
	}
	return ""
}

// listenForAgents starts listening, once. Listening already, it puts the
// port file back where another kakel with the same settings replaced it
// or took it away.
func (a *app) listenForAgents() error {
	if s := a.agents.server; s != nil {
		if agentsFind(s) {
			return nil
		}
		dir, err := settings.Dir()
		if err == nil {
			err = agent.KeepPort(dir, s.Port(), a.agents.proof)
		}
		if err != nil {
			return fmt.Errorf("agents could not be told where kakel is: %w", err)
		}
		return nil
	}
	// New each run, so a port file left by a kakel that crashed proves
	// nothing for whatever takes its port next. See agent.PortFile.
	key, err := agent.NewProofKey()
	if err != nil {
		return err
	}
	s, err := agent.Listen(agent.Config{
		Key:     key,
		Window:  agentWindow{a: a},
		Far:     a.farAgent,
		OnError: func(err error) { a.events <- func() { a.failed("Couldn't share with the agent", err.Error()) } },
		OnUse:   func(id uint64, from string) { a.events <- func() { a.markAgent(id, from, 1) } },
		OnGone: func(id uint64, from string) {
			a.postAside(func() {
				// Said only for a share still on: turning a share off
				// hangs up on its agents too, and they did not leave.
				if sh := a.agents.byID(id); sh != nil && sh.on {
					log.Printf("%s disconnected from %s", a.agentOn(from), a.agentName(sh))
				}
				a.markAgent(id, from, -1)
			})
		},
	})
	if err != nil {
		return err
	}
	// Where kakel -mcp finds this kakel: the codes carry no port.
	dir, err := settings.Dir()
	if err == nil {
		err = agent.KeepPort(dir, s.Port(), key)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("agents could not be told where kakel is: %w", err), s.Close())
	}
	a.agents.server, a.agents.proof = s, key
	a.agents.live.Store(s)
	return nil
}

// agentsFind reports whether the port file leads agents to s.
func agentsFind(s *agent.Server) bool {
	dir, err := settings.Dir()
	if err != nil {
		return false
	}
	port, err := agent.PortIn(dir)
	return err == nil && port == s.Port()
}

// postAside runs f on the program's goroutine, after what is asked of it
// already, and never waits: it may be called on that goroutine, which
// would wait on itself for room once the queue is full.
func (a *app) postAside(f func()) {
	select {
	case a.events <- f:
	default:
		go a.toLoop(f)
	}
}

// stopListening stops listening for agents, and takes the port file
// away.
func (a *app) stopListening() error {
	s := a.agents.server
	if s == nil {
		return nil
	}
	a.agents.server = nil
	a.agents.live.Store(nil)
	err := s.Close()
	if dir, derr := settings.Dir(); derr == nil {
		err = errors.Join(err, agent.DropPort(dir, s.Port()))
	}
	return err
}

// leaveAgents stops listening as kakel closes, and leaves the agent
// shares as they are saved: on as kakel closes, on as it starts.
func (a *app) leaveAgents() {
	a.dropOffers()
	if err := a.stopListening(); err != nil {
		log.Printf("agents: %v", err)
	}
}

// newAgentCode gives agent share sh a code, kept for the next run, and
// an id agents know it by: the agents the old code let in are put out,
// and a pane name from before means nothing after.
func (a *app) newAgentCode(sh *share) error {
	code, err := agent.NewCode()
	if err != nil {
		return err
	}
	a.newAgentID(sh)
	kakels := a.ticked(sh)
	sh.code = code
	if a.settings != nil {
		if _, ok := a.settings.Share(sh.key); ok {
			a.keep("the agent share's code", a.keepShareCode(sh.key, shareCode{Code: code}))
			if len(kakels) > 0 {
				a.keep("the kakels of the agent share", a.settings.EditShare(sh.key, func(saved *settings.Share) { saved.KakelsFor = kakelsFor(code) }))
			}
		}
	}
	return nil
}

// newAgentID puts out the agents in share sh, and gives it a new id:
// one let in before cannot reach it without giving the code again.
func (a *app) newAgentID(sh *share) {
	if sh.id != 0 && a.agents.server != nil {
		a.agents.server.HangUp(sh.id)
	}
	a.agents.next++
	sh.id, sh.working, sh.workingOn = a.agents.next, 0, nil
}

// turnAgentOn turns agent share sh on: by the code it had, or a new one
// the first time. It has a new id each time, so an agent let in just as
// it went off is not let in again by it coming back on.
func (a *app) turnAgentOn(sh *share) error {
	if sh.on {
		return nil
	}
	if err := a.listenForAgents(); err != nil {
		return err
	}
	if sh.code == "" {
		if err := a.newAgentCode(sh); err != nil {
			return errors.Join(err, a.stopListeningIfDone())
		}
	} else {
		a.newAgentID(sh)
	}
	sh.on = true
	a.keepAgentOn(sh)
	a.agentsOffer()
	log.Printf("%s is on", a.agentName(sh))
	return nil
}

// keepAgentOn saves whether agent share sh is on, for the next run.
func (a *app) keepAgentOn(sh *share) {
	if a.settings == nil {
		return
	}
	if saved, ok := a.settings.Share(sh.key); !ok || saved.On == sh.on {
		return
	}
	a.keep("that the agent share is "+map[bool]string{true: "on", false: "off"}[sh.on],
		a.settings.EditShare(sh.key, func(saved *settings.Share) { saved.On = sh.on }))
}

// startAgentShares turns on, as kakel starts, the agent shares on as it
// last closed, each with the code it had. Their panes are not back: a
// pane's id lasts one run.
func (a *app) startAgentShares() {
	if a.settings == nil {
		return
	}
	for _, saved := range a.settings.AgentShares() {
		if !saved.On {
			continue
		}
		sh, err := a.agentShare(saved.ID)
		if err == nil {
			err = a.turnAgentOn(sh)
		}
		if err != nil {
			a.failed("Couldn't turn "+saved.Name+" on", err.Error())
		}
	}
	a.showServing()
}

// turnAgentOff turns agent share sh off: the agents in it are put out,
// and an ask they left on a pane goes. Its panes, what each allows and
// its code stay for on again.
func (a *app) turnAgentOff(sh *share) {
	if !sh.on {
		return
	}
	sh.on = false
	if a.agents.server != nil {
		a.agents.server.HangUp(sh.id)
	}
	sh.working, sh.workingOn = 0, nil
	for id := range sh.panes {
		a.endAskIfLast(id)
	}
	a.keepAgentOn(sh)
	a.agentsOffer()
	log.Printf("%s is off", a.agentName(sh))
}

// turnAgent turns the agent share with saved id key on or off.
func (a *app) turnAgent(key string, on bool) error {
	sh, err := a.agentShare(key)
	if err != nil {
		return err
	}
	if on {
		err = a.turnAgentOn(sh)
	} else {
		a.turnAgentOff(sh)
		err = a.stopListeningIfDone()
	}
	a.showShare()
	return err
}

// newAgentShareCode gives the agent share with saved id key a new code:
// the old one lets nobody in after, and the agents it let in are put
// out.
func (a *app) newAgentShareCode(key string) error {
	sh, err := a.agentShare(key)
	if err != nil {
		return err
	}
	if err := a.newAgentCode(sh); err != nil {
		return err
	}
	a.agentsOffer()
	log.Printf("%s has a new code", a.agentName(sh))
	a.showShare()
	return nil
}

// removeAgentShare throws the agent share with saved id key away: off,
// its panes taken back, and gone from the settings.
func (a *app) removeAgentShare(key string) error {
	if sh := a.agents.shares[key]; sh != nil {
		a.turnAgentOff(sh)
		for id := range sh.panes {
			a.dropHandover(sh, id)
		}
		delete(a.agents.shares, key)
	}
	var err error
	if a.settings != nil {
		a.forgetShareCode(key)
		err = a.settings.RemoveShare(key)
	}
	a.showShare()
	return errors.Join(err, a.stopListeningIfDone())
}

// handInto puts pane id into a share. What it allows is the caller's
// to set; allowed goes by the pane the user ticked.
func (a *app) handInto(sh *share, id string) *handover {
	if have := sh.panes[id]; have != nil {
		return have
	}
	a.agents.next++
	h := &handover{pane: id, n: a.agents.next, in: sh}
	sh.panes[id] = h
	return h
}

// unsharePane takes a pane out of the agent share with saved id key,
// or out of every one for key "", with any the agent opened from it.
// The share stays on, its code still good, with no pane left: only its
// switch turns it off.
func (a *app) unsharePane(key, id string) error {
	for _, sh := range a.agents.shares {
		if key != "" && sh.key != key {
			continue
		}
		h := sh.panes[id]
		if h == nil {
			continue
		}
		a.dropHandover(sh, id)
		for other, from := range sh.panes {
			for at := from.from; at != nil; at = at.from {
				if at == h {
					a.dropHandover(sh, other)
					break
				}
			}
		}
		a.keepAgentPanes(sh)
	}
	a.showShare()
	return nil
}

// keepAgentPanes saves the panes the user gave the agent of share sh,
// each with what it allows. Those the agent opened itself are left out:
// they go with the pane they were opened from.
func (a *app) keepAgentPanes(sh *share) {
	if a.settings == nil {
		return
	}
	if _, ok := a.settings.Share(sh.key); !ok {
		return
	}
	var hs []*handover
	for _, h := range sh.panes {
		if h.from == nil {
			hs = append(hs, h)
		}
	}
	slices.SortFunc(hs, func(x, y *handover) int { return int(x.n) - int(y.n) })
	items := make([]settings.ShareItem, 0, len(hs))
	for _, h := range hs {
		may := h.may
		items = append(items, settings.ShareItem{Kind: settings.ItemPane, ID: h.pane, Agent: &may})
	}
	a.keep("the panes shared with the agent", a.settings.EditShare(sh.key, func(saved *settings.Share) {
		saved.What.Items = a.keptPicks(saved.ID, saved.What.Items, items)
	}))
}

// dropHandover takes pane id out of share sh.
func (a *app) dropHandover(sh *share, id string) {
	delete(sh.panes, id)
	a.endAskIfLast(id)
}

// endAskIfLast takes away an ask an agent left on pane id, unless an
// agent share that is on still has it.
func (a *app) endAskIfLast(id string) {
	for _, sh := range a.agents.shares {
		if sh.on && sh.panes[id] != nil {
			return
		}
	}
	if t := a.terminal(id); t != nil {
		t.EndSecret(nil)
	}
}

// stopSharing turns every agent share off, each keeping its panes and
// code.
func (a *app) stopSharing() error {
	for _, sh := range a.agents.shares {
		a.turnAgentOff(sh)
	}
	a.showShare()
	return a.stopListeningIfDone()
}

// stopListeningIfDone stops listening once no agent share is on, here
// or offered by another kakel.
func (a *app) stopListeningIfDone() error {
	if a.agentsOn() || a.agents.hosts {
		return nil
	}
	return a.stopListening()
}

// agentsOn says an agent share is on.
func (a *app) agentsOn() bool {
	for _, sh := range a.agents.shares {
		if sh.on {
			return true
		}
	}
	return false
}

// agentOn is an agent on the kakel from, "" for this computer, in words.
func (a *app) agentOn(from string) string {
	if from == "" {
		return "Agent"
	}
	return "Agent on " + a.netDeviceName(from)
}

func (a *app) markAgent(id uint64, from string, by int) {
	if sh := a.agents.byID(id); sh != nil && sh.on {
		if by > 0 {
			// From the agent's first call, the share keeps its name.
			a.freezeShareName(sh.key)
		}
		// One that leaves as it comes may be heard to leave first, so it
		// is below none for a moment.
		sh.working += by
		if from != "" {
			if sh.workingOn == nil {
				sh.workingOn = map[string]int{}
			}
			sh.workingOn[from] += by
		}
		a.showShare()
	}
}

// setAgentMay changes what a pane allows, that pane alone. A pane the
// agent opened goes by the one it came from, and is refused. A pane
// switched to Read only stops asking for the agent, as one unticked
// does.
func (a *app) setAgentMay(in SetAgentMay) {
	sh, err := a.agentShare(in.Share)
	if err != nil {
		return
	}
	h := sh.panes[in.Pane]
	if h == nil || h.from != nil {
		return
	}
	h.may = in.May
	if in.May.ReadOnly {
		if t := a.terminal(h.pane); t != nil {
			t.EndSecret(nil)
		}
	}
	a.keepAgentPanes(sh)
	a.showShare()
}

// agentCannot says why pane id cannot be given to the agent, or "".
//
// A pane through another kakel, by remote access or a share joined, may
// be given while that kakel lets this one type there: an agent can
// drive this computer anyway, so typing is all it takes.
func (a *app) agentCannot(id string) string {
	i := slices.IndexFunc(a.st.Panes, func(p Pane) bool { return p.ID == id })
	if i < 0 {
		return "That pane is closed"
	}
	return cannotTick(a.st.Panes[i].Kind, a.onlyWatched(id))
}

// onlyWatched reports whether pane id is through another kakel that
// lets this one only watch there.
func (a *app) onlyWatched(id string) bool {
	if a.agents.watched != nil {
		return a.agents.watched(id)
	}
	if j, _ := a.joinedOf(id); j != nil {
		// A share joined: as the host lets this kakel, and nothing while
		// it is not in.
		return j.stands != JoinedIn || !j.st.CanType
	}
	m := a.machineOf(id)
	if m == "" {
		return false
	}
	if w, _, far := m.Far(); far {
		m = w
	}
	win := a.machines.Get(m).Window
	return win != nil && win.Serve != nil && win.Serve.WatchOnly()
}

// watchedOnly refuses anything put on pane h when it is through another
// kakel that lets this one only watch there, or is nil.
func (a *app) watchedOnly(h *handover) error {
	if a.onlyWatched(h.pane) {
		return errors.New("this pane is on another kakel that lets the user only watch it, so nothing can be typed into it, started or opened beside it, or asked on it")
	}
	return nil
}

// cannotTick says why a pane of kind, which this kakel may only watch
// as watchOnly says, cannot be given to the agent, or "".
func cannotTick(kind string, watchOnly bool) string {
	switch {
	case kind != KindTerminal:
		return "Only a terminal can be shared with an agent"
	case watchOnly:
		return "You can only watch this pane"
	}
	return ""
}

// agentOffer is every window's terminals, a window at a time, in the
// order of the windows, for the agent's page.
func (a *app) agentOffer() []AgentWindow {
	var out []AgentWindow
	for _, w := range a.liveWins() {
		aw := AgentWindow{N: w.id, Title: "Window " + strconv.Itoa(w.id)}
		if f := a.focusIn(w); f != "" {
			if t := a.titleOf(f); t != "" {
				aw.Title = t
			}
		}
		for _, p := range a.panesIn(w) {
			if p.Kind != KindTerminal {
				continue
			}
			aw.Panes = append(aw.Panes, AgentOffer{ID: p.ID, Title: p.Title, Machine: p.Machine,
				Cannot: cannotTick(p.Kind, a.onlyWatched(p.ID))})
		}
		if len(aw.Panes) > 0 {
			out = append(out, aw)
		}
	}
	return out
}

// showShare publishes the agent shares, named as their panes are now.
func (a *app) showShare() {
	a.nameShares(a.st.Sharing.People)
	var out []Share
	for _, key := range a.agentKeys() {
		sh := a.agents.shares[key]
		host := agenthost.ClaudeCode
		name := settings.AgentName
		if a.settings != nil {
			if h, ok := a.settings.AgentHostOf(key); ok {
				host = agenthost.Named(h).Name
			}
			if saved, ok := a.settings.Share(key); ok && saved.Name != "" {
				name = saved.Name
			}
		}
		s := Share{ID: key, Name: name, Host: host, Kakels: a.shareKakels(key)}
		if sh != nil {
			s.On, s.Code, s.Working = sh.on, sh.code, max(sh.working, 0)
			hs := make([]*handover, 0, len(sh.panes))
			for _, h := range sh.panes {
				hs = append(hs, h)
			}
			slices.SortFunc(hs, func(x, y *handover) int { return int(x.n) - int(y.n) })
			for _, h := range hs {
				note := "offered to an agent"
				switch {
				case !sh.on:
					note = "kept while the share is off"
				case !h.given || sh.working <= 0:
				case sh.working == 1:
					note = "an agent is working here"
				default:
					note = strconv.Itoa(sh.working) + " agents are working here"
				}
				// What it allows in truth: a pane the agent opened goes
				// by the one it was opened from.
				sp := SharedPane{Pane: h.pane, May: a.agents.allowed(h), Note: note}
				if h.from != nil {
					sp.From = root(h).pane
				}
				s.Panes = append(s.Panes, sp)
			}
		}
		out = append(out, s)
	}
	a.st.Agents = out
}

// copyAgentPrompt puts on the clipboard the prompt that gives an agent
// program on kakel the agent share with saved id key.
func (a *app) copyAgentPrompt(key, name, kakel string) {
	sh, err := a.agentShare(key)
	if err != nil || sh.code == "" {
		return
	}
	host := agenthost.Named(name)
	if a.settings != nil {
		a.keep("the agent picked", a.settings.PutAgentHost(sh.key, host.Name))
	}
	at := a.agentPlace(kakel)
	a.worked("Prompt copied", "Paste it into "+host.Called+onPlace(at)+". It carries the share's code.", host.Prompt(sh.code, at))
	if _, ok := exeKnown(); at.Name == "" && !ok || at.Name != "" && at.Exe == "kakel" {
		// Said: the user may never read the prompt.
		a.notify("kakel path not found", `The prompt uses "kakel" as the command. It works when kakel is on the PATH`+onPlace(at)+".", "")
	}
	a.showShare()
}

// copyAgentSetup puts on the clipboard what adds the MCP server to an
// agent program on kakel.
func (a *app) copyAgentSetup(key, name, kakel string) {
	host := agenthost.Named(name)
	if a.settings != nil {
		if sh, err := a.agentShare(key); err == nil {
			a.keep("the agent picked", a.settings.PutAgentHost(sh.key, host.Name))
		}
	}
	what := "the command"
	if host.Cmd == "" {
		what = "the config"
	}
	at := a.agentPlace(kakel)
	a.worked("Setup copied", "Add "+what+" to "+host.Called+onPlace(at)+", then start it again.", host.SetupToCopy(at))
	a.showShare()
}

// onPlace is " on" the kakel at is on, "" for this computer.
func onPlace(at agenthost.Place) string {
	if at.Name == "" {
		return ""
	}
	return " on " + at.Name
}

// onApp runs f on the program's goroutine and waits for what it says.
// The agent's goroutines ask through it, as the panes are the
// program's.
func onApp[T any](a *app, f func() (T, error)) (T, error) {
	type answer struct {
		v   T
		err error
	}
	back := make(chan answer, 1)
	select {
	case a.events <- func() {
		v, err := f()
		back <- answer{v, err}
	}:
	case <-a.ctx.Done():
		var zero T
		return zero, errors.New("this window is closing")
	}
	select {
	case got := <-back:
		return got.v, got.err
	case <-a.ctx.Done():
		var zero T
		return zero, errors.New("this window is closing")
	}
}

// agentWindow is what an agent reaches: the panes of the share its
// code names, and nothing else.
type agentWindow struct {
	a *app
	// from is the kakel the agent runs at, by device ID, "" for this
	// computer. One taken off the share's ticks reaches nothing more.
	from string
}

// handedPane is [app.handedPane] for this agent.
func (w agentWindow) handedPane(id string) (*handover, *uiterm.Terminal, error) {
	h, t, err := w.a.handedPane(id)
	if err == nil && !w.a.agentMayFrom(h.in.key, w.from) {
		return nil, nil, notHanded(id)
	}
	return h, t, err
}

func notHanded(id string) error {
	return fmt.Errorf("%q is not a pane you have been handed any more", id)
}

// handedPane is the pane agents know by name id, in an agent share
// that is on, and its terminal.
func (a *app) handedPane(id string) (*handover, *uiterm.Terminal, error) {
	if n, ok := agent.ShareOf(id); ok {
		if sh := a.agents.byID(n); sh != nil && sh.on {
			for _, h := range sh.panes {
				if h.name() == id {
					if t := a.terminal(h.pane); t != nil {
						return h, t, nil
					}
				}
			}
		}
	}
	return nil, nil, notHanded(id)
}

// gave notes that the agent has seen a pane, which the sidebar shows.
func (a *app) gave(h *handover) {
	if !h.given {
		h.given = true
		a.showShare()
	}
}

// toldAbout is a pane as an agent on the kakel from is told of it.
func (a *app) toldAbout(h *handover, from string) (agent.Pane, error) {
	t := a.terminal(h.pane)
	if t == nil {
		return agent.Pane{}, errors.New("that pane is no longer open")
	}
	a.gave(h)
	size := t.Size()
	may := a.agents.allowed(h)
	return agent.Pane{
		ID: h.name(), Label: a.agentLabel(h.pane, from), Cols: size.Cols, Rows: size.Rows, Ended: t.Exited(),
		May: agent.May{Restart: may.Restart, OpenMore: may.OpenMore, ReadOnly: may.ReadOnly, ReadBack: may.ReadBack},
	}, nil
}

// agentLabel is what the agent calls a pane: its title and where it
// runs, beyond a window for one on a machine a window reaches. An agent
// on another kakel, from, is told this computer's name.
func (a *app) agentLabel(id, from string) string {
	where := "this computer"
	if from != "" {
		where = "the user's computer " + a.net.info.DeviceName
	}
	if m := a.filesKey(id); m != "" {
		where = a.machines.Name(m)
	}
	if j, _ := a.joinedOf(id); j != nil {
		// The host's computer, in a share joined.
		where = hostOr(j.st.HostName) + "'s computer, in a share"
	}
	return a.titleOf(id) + " on " + where
}

func (a *app) told(sh *share, from string) []agent.Pane {
	var hs []*handover
	for _, h := range sh.panes {
		hs = append(hs, h)
	}
	slices.SortFunc(hs, func(x, y *handover) int { return int(x.n) - int(y.n) })
	var out []agent.Pane
	for _, h := range hs {
		if p, err := a.toldAbout(h, from); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// Use implements [agent.Window].
func (w agentWindow) Use(code string) (agent.Share, error) {
	return onApp(w.a, func() (agent.Share, error) {
		// A code reaches its own share only, and only while it is on.
		for _, sh := range w.a.agents.shares {
			if sh.on && sh.code != "" && subtle.ConstantTimeCompare([]byte(sh.code), []byte(code)) == 1 && w.a.agentMayFrom(sh.key, w.from) {
				return agent.Share{ID: sh.id, Panes: w.a.told(sh, w.from)}, nil
			}
		}
		return agent.Share{}, agent.ErrNoShare
	})
}

// Shared implements [agent.Window].
func (w agentWindow) Shared(id uint64) ([]agent.Pane, error) {
	return onApp(w.a, func() ([]agent.Pane, error) {
		sh := w.a.agents.byID(id)
		if sh == nil || !sh.on || !w.a.agentMayFrom(sh.key, w.from) {
			return nil, agent.ErrShareOver
		}
		return w.a.told(sh, w.from), nil
	})
}

// Look implements [agent.Window].
func (w agentWindow) Look(id string, lines int) (agent.Look, error) {
	return onApp(w.a, func() (agent.Look, error) {
		h, t, err := w.handedPane(id)
		if err != nil {
			return agent.Look{}, err
		}
		w.a.gave(h)
		want := min(max(lines, 0), agent.MostLines)
		size := t.Size()
		if want == 0 {
			want = size.Rows
		}
		need := max(want, size.Rows)
		if h.read == nil || h.read.Said != t.Said() || need > h.lines || size != h.size {
			read := t.ReadLines(need)
			h.read, h.lines, h.size = &read, need, size
		}
		text, atFloor, note := h.read.Text, false, ""
		if !w.a.agents.allowed(h).ReadBack {
			text, atFloor, note = agentterm.StopAtTheFloor(text, *h.read)
		}
		enough := agentterm.CountLines(text) < want
		cut := agentterm.TrimBlankTail(text)
		trimmed := len(cut) < len(text)
		status, hasStatus := h.read.Cmd.Exit()
		return agent.Look{
			Screen: agentterm.LastLines(cut, want), Note: note, Gone: t.Exited(), Changed: h.read.Said,
			Row: h.read.Row, Col: h.read.Col, Alt: h.read.Alt, All: atFloor || enough, Trimmed: trimmed,
			Images: agentterm.ImagesSeen(h.read.Images), Cols: size.Cols, Rows: size.Rows,
			Marks: h.read.Cmd.Integrated, Running: h.read.Cmd.Running, Done: h.read.Cmd.Done,
			Status: status, HasStatus: hasStatus, Back: h.typing.Back(*h.read),
			Watching: h.typing.Watching(), Yours: h.typing.Yours(h.read.Cmd.Done),
		}, nil
	})
}

// Output implements [agent.Window].
func (w agentWindow) Output(id string, most int) (agent.Look, error) {
	return onApp(w.a, func() (agent.Look, error) {
		h, t, err := w.handedPane(id)
		if err != nil {
			return agent.Look{}, err
		}
		w.a.gave(h)
		size := t.Size()
		at := t.ReadLines(1)
		if at.Alt {
			return agent.Look{}, errors.New("a full-screen program is drawing in that pane, so there is no command output to read: read the pane instead")
		}
		from, note, err := h.typing.OutputFrom(at)
		if err != nil {
			return agent.Look{}, err
		}
		if from < at.Floor && !w.a.agents.allowed(h).ReadBack {
			from = at.Floor
			note = "The pane was cleared after this output began, so this is only what has been printed since the clear. The lines above it are still in the pane, and the user can scroll up to them."
		}
		if at.Line < from {
			return agent.Look{}, errors.New("the screen has been cleared since that command started, so what it printed is not in this pane any more: read the pane with read_pane instead")
		}
		want := agent.MostLines
		if most > 0 {
			want = min(most, agent.MostLines)
		}
		read, there := t.ReadFrom(from, want)
		if read.Alt {
			return agent.Look{}, errors.New("a full-screen program started drawing in that pane while this was reading it, so there is no command output to give: read the pane instead")
		}
		status, hasStatus := read.Cmd.Exit()
		text := strings.TrimRight(read.Text, "\n")
		if agentterm.CountLines(read.Text) < there {
			note += fmt.Sprintf(" The start of it is missing: it printed %d lines and this is the last %d.", there, agentterm.CountLines(read.Text))
		}
		if strings.TrimSpace(text) == "" {
			note += " Nothing is there: either it has printed nothing yet, or the screen has been cleared since it started."
		}
		return agent.Look{
			Screen: text, Gone: t.Exited(), Changed: read.Said, Row: read.Row, Col: read.Col, Alt: read.Alt,
			Images: agentterm.ImagesIn(read.Images, read.Row, agentterm.CountLines(text)), Cols: size.Cols, Rows: size.Rows,
			Note: note, Marks: read.Cmd.Integrated, Running: read.Cmd.Running, Done: read.Cmd.Done,
			Status: status, HasStatus: hasStatus, Back: h.typing.Back(read),
			Watching: h.typing.Watching(), Yours: h.typing.Yours(read.Cmd.Done),
		}, nil
	})
}

// Send implements [agent.Window].
func (w agentWindow) Send(id, text string, keys []string) error {
	_, err := onApp(w.a, func() (struct{}, error) {
		h, t, err := w.handedPane(id)
		if err != nil {
			return struct{}{}, err
		}
		if w.a.agents.allowed(h).ReadOnly {
			return struct{}{}, errors.New(`the user handed this pane over to be read and not typed into. Ask them to turn "` + agent.BoxReadOnly + `" off if you need to type`)
		}
		if err := w.a.watchedOnly(h); err != nil {
			return struct{}{}, err
		}
		w.a.gave(h)
		if t.Exited() {
			return struct{}{}, errors.New("the program in that pane has finished, so nothing is left to type into")
		}
		h.typing.Mark(t)
		w.a.agentTyped(h.pane, text, keys)
		return struct{}{}, agentterm.TypeInto(t, text, keys)
	})
	return err
}

// Restart implements [agent.Window]: it starts a pane's program again,
// once it has ended, when the hand-over allows it.
func (w agentWindow) Restart(id string) (agent.Pane, error) {
	var h0 string
	_, err := onApp(w.a, func() (struct{}, error) {
		h, t, err := w.handedPane(id)
		if err != nil {
			return struct{}{}, err
		}
		if !w.a.agents.allowed(h).Restart {
			return struct{}{}, errors.New(`this hand-over does not let you restart the pane. Ask the user to tick "` + agent.BoxRestart + `"`)
		}
		if err := w.a.watchedOnly(h); err != nil {
			return struct{}{}, err
		}
		w.a.gave(h)
		if !t.Exited() {
			return struct{}{}, errors.New("the program in that pane is still running, so there is nothing to start again")
		}
		// Starting it again on a machine the window has let go of means
		// dialling it, and dialling is the user's: what
		// the box allows is a program started again on a connection the
		// window already holds.
		if machine := w.a.machineOf(h.pane); machine != "" && w.a.machines.Get(machine).Conn == nil && w.a.machines.Get(machine).Window == nil {
			return struct{}{}, fmt.Errorf("kakel is not connected to %s any more, and opening connections is the user's to do: ask them to connect to it", w.a.machines.Name(machine))
		}
		// The question the pane asks goes: a restart on its way would
		// otherwise read as one that failed, which asks it again.
		h0 = h.pane
		t.Ask("")
		// Never dialled for an agent, here or by the window the pane is
		// through.
		if err := w.a.startAgainOr(h.pane, false); err != nil {
			// Not started: the question goes back up for the user.
			w.a.endPane(h.pane, true)
			return struct{}{}, err
		}
		return struct{}{}, nil
	})
	if err != nil {
		return agent.Pane{}, err
	}
	// A server's shell opens over the connection on a goroutine of its
	// own; the pane is told about once it is running again.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		p, err := onApp(w.a, func() (agent.Pane, error) {
			h, _, err := w.handedPane(id)
			if err != nil {
				return agent.Pane{}, err
			}
			return w.a.toldAbout(h, w.from)
		})
		if err != nil || !p.Ended {
			return p, err
		}
		// Ended still, and asking again: starting it failed, and the
		// pane says why to the user, who can answer the question on it.
		asking, _ := onApp(w.a, func() (bool, error) {
			t := w.a.terminal(h0)
			return t != nil && t.Asking() != "", nil
		})
		if asking {
			return agent.Pane{}, errors.New("the window could not start it again; the pane says why, and the user can answer the question on it")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return agent.Pane{}, errors.New("the pane took more than half a minute to start again")
}

// Open implements [agent.Window]: another pane where a pane is, handed
// over as it opens.
func (w agentWindow) Open(id string) (agent.Pane, error) {
	opened := make(chan string, 1)
	failed := make(chan error, 1)
	var from *handover
	// counted is the pane the user ticked while this open is on its
	// way and counted under it; landed, on the program's goroutine,
	// takes it off once.
	var counted *handover
	landed := func() {
		if counted != nil {
			w.a.agents.landed(counted)
			counted = nil
		}
	}
	_, err := onApp(w.a, func() (struct{}, error) {
		h, _, err := w.handedPane(id)
		if err != nil {
			return struct{}{}, err
		}
		if !w.a.agents.allowed(h).OpenMore {
			return struct{}{}, errors.New(`this hand-over does not let you open another pane. Ask the user to tick "` + agent.BoxOpenMore + `"`)
		}
		if err := w.a.watchedOnly(h); err != nil {
			return struct{}{}, err
		}
		if j, _ := w.a.joinedOf(h.pane); j != nil {
			return struct{}{}, fmt.Errorf("this pane is in a share %s gave the user, where only %s opens panes: work in it, or ask the user for another pane", hostOr(j.st.HostName), hostOr(j.st.HostName))
		}
		// From a pane that runs one command too: what opens is a shell
		// beside it, as the answer says, not the command again.
		//
		// Every pane opened under the pane the user ticked counts,
		// those opened from opened panes too.
		top := root(h)
		n := w.a.agents.opening[top]
		for _, other := range top.in.panes {
			if other.from != nil && root(other) == top {
				n++
			}
		}
		if n >= mostOpened {
			return struct{}{}, fmt.Errorf("you have opened %d panes under the one the user gave you, which is as many as a hand-over gives: work in the ones you have, or ask the user for another pane", n)
		}
		// Where the pane runs: a server, a kakel window, or a machine
		// beyond one, which that window opens the new pane on.
		machine := w.a.filesKey(h.pane)
		through, _, far := machine.Far()
		if !far {
			through = machine
		}
		if machine != "" && w.a.machines.Get(machine).Conn == nil && w.a.machines.Get(through).Window == nil {
			return struct{}{}, fmt.Errorf("kakel is not connected to %s any more, and opening connections is the user's to do: ask them to connect to it", w.a.machines.Name(through))
		}
		from = h
		if w.a.agents.opening == nil {
			w.a.agents.opening = map[*handover]int{}
		}
		w.a.agents.opening[top]++
		counted = top
		focus := w.a.st.Focus
		err = w.a.openThen(machine, Placement{Beside: h.pane}, func(pane string, err error) {
			// The user keeps the keyboard where it was.
			if w.a.has(focus) {
				w.a.focus(focus)
			}
			if err != nil {
				failed <- err
				return
			}
			opened <- pane
		})
		if err != nil {
			landed()
		}
		return struct{}{}, err
	})
	if err != nil {
		return agent.Pane{}, err
	}
	// Off the count however the open ends; a pane that opens is handed
	// over in the same turn, so it is counted all along.
	defer func() { _, _ = onApp(w.a, func() (struct{}, error) { landed(); return struct{}{}, nil }) }()
	select {
	case pane := <-opened:
		return onApp(w.a, func() (agent.Pane, error) {
			landed()
			if sh := from.in; !sh.on || w.a.agents.shares[sh.key] != sh || !w.a.agentMayFrom(sh.key, w.from) {
				return agent.Pane{}, agent.ErrShareOver
			}
			// The user took back the pane it was opened from while it
			// opened: it is theirs, like the one it came from.
			if from.in.panes[from.pane] != from {
				return agent.Pane{}, errors.New("the user took back the pane you opened this one from while it opened, so it is not yours: ask them for a pane")
			}
			// The user ticked it while it opened: their tick wins, and
			// it goes by what they set, not by the pane it came from.
			if have := from.in.panes[pane]; have != nil {
				return w.a.toldAbout(have, w.from)
			}
			next := w.a.handInto(from.in, pane)
			next.from = from
			w.a.showShare()
			return w.a.toldAbout(next, w.from)
		})
	case err := <-failed:
		return agent.Pane{}, err
	case <-time.After(time.Minute):
		return agent.Pane{}, errors.New("the pane took more than a minute to open")
	case <-w.a.ctx.Done():
		return agent.Pane{}, errors.New("this window is closing")
	}
}

// Secret implements [agent.Window]: it asks the user, on the pane, to
// type something there, and says whether they did, never what.
//
// The ask stays on the pane for agent.LongestSecretWait after a call stops waiting, so the agent can call again.
func (w agentWindow) Secret(id, what string, wait time.Duration) (bool, error) {
	type asked struct {
		t   *uiterm.Terminal
		ask *uiterm.SecretAsk
	}
	got, err := onApp(w.a, func() (asked, error) {
		h, t, err := w.handedPane(id)
		if err != nil {
			return asked{}, err
		}
		if w.a.agents.allowed(h).ReadOnly {
			return asked{}, errors.New(`the user handed this pane over to be read, so nothing of yours goes on it. Ask them to turn "` + agent.BoxReadOnly + `" off, or ask them for what you need in your own words`)
		}
		if err := w.a.watchedOnly(h); err != nil {
			return asked{}, err
		}
		if w.a.paneHidden(h.pane) {
			// Nobody here sees it: the user is at the kakel that opened it, and reads what you write there
			log.Printf("an agent's ask on a pane in a window opened from afar was refused")
			return asked{}, errors.New("that pane is in a window " + w.a.openerOf(h.pane) + " opened, which doesn't show on this computer, so nobody here can answer. The user is at " + w.a.openerOf(h.pane) + ": ask them in your own words")
		}
		w.a.gave(h)
		if t.Exited() {
			return asked{}, errors.New("the program in that pane has finished, so nothing is waiting to be told anything")
		}
		ask := t.WaitForSecret(agentterm.AskedFor(what), agent.LongestSecretWait)
		// One asked for here already stays with an agent on this computer
		// that waits for it too.
		if h.ask != ask || h.askFrom != "" {
			h.ask, h.askFrom = ask, w.from
		}
		if !w.a.asksWatched[ask] && !askEnded(ask) {
			w.a.askRang(h.pane, ask)
		}
		w.a.untilAskEnds(ask)
		return asked{t, ask}, nil
	})
	if err != nil {
		return false, err
	}
	ended, answered := got.t.AwaitSecret(got.ask, min(max(wait, 5*time.Second), agent.LongestCall), w.a.ctx.Done())
	switch {
	case answered:
		return true, nil
	case ended:
		return false, fmt.Errorf("that ask ended without the user answering it: the pane closed, the program in it finished, the user took the pane back, you asked for something else on that pane, or nobody typed anything for %d minutes", int(agent.LongestSecretWait.Minutes()))
	case w.a.ctx.Err() != nil:
		return false, errors.New("this window is closing")
	}
	return false, nil
}

// askEnded reports whether ask has ended, as one the user answered
// with nobody waiting has.
func askEnded(ask *uiterm.SecretAsk) bool {
	select {
	case <-ask.Done():
		return true
	default:
		return false
	}
}

// untilAskEnds has the windows shown the pane's ask once it ends, however
// it ends: answered, run out of time, or replaced. Shown it once more is
// all an ending needs, as the pane says what it asks for afresh each time.
// An ask already waited for is not waited for twice, as when an agent
// calls again for the same thing. On the app's goroutine.
func (a *app) untilAskEnds(ask *uiterm.SecretAsk) {
	if a.asksWatched[ask] {
		return
	}
	if a.asksWatched == nil {
		a.asksWatched = map[*uiterm.SecretAsk]bool{}
	}
	a.asksWatched[ask] = true
	go func() {
		select {
		case <-ask.Done():
		case <-a.ctx.Done():
			return
		}
		select {
		case a.events <- func() { delete(a.asksWatched, ask); delete(a.askRings, ask) }:
		case <-a.ctx.Done():
		}
	}()
}

// exeKnown is where this program is, and false when the system will not
// say. A test puts another in its place.
var exeKnown = agenthost.Exe

// exePath is this program's path, for the MCP server's command line,
// or its bare name when exeKnown does not know it.
func exePath() string {
	if exe, ok := exeKnown(); ok {
		return exe
	}
	return "kakel"
}
