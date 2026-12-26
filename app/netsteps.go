package app

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/gunim/install"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/settings"
)

// Create a network, step by step (review/network-from-nothing-plan.md, "The
// first computer"). The steps ask, and keep what is typed in a file of their
// own, so that nothing is asked twice when kakel closes on the way. The
// network is made once, as Create is clicked in the step Share: before that
// nothing is made that Back or Cancel would have to undo, and after it there
// is no Back. What is left to do then, as turning Everything on and sharing the
// machines, is in the file too, until it is done.

// The steps, by ID. StepReady is the page after them.
const (
	StepName       = "name"
	StepHub        = "hub"
	StepRouter     = "router"
	StepAddress    = "address"
	StepPassphrase = "passphrase"
	StepShare      = "share"
	StepRecovery   = "recovery"
	StepReady      = "ready"
)

// stepLabels are what the steps are called over the page.
var stepLabels = map[string]string{StepName: "Name", StepHub: "Hub", StepRouter: "Router", StepAddress: "Address",
	StepPassphrase: "Passphrase", StepShare: "Share", StepRecovery: "Recovery"}

// Where the computers meet, NetDraft.Hub.
const (
	HubThis  = "this"
	HubElse  = "else"
	HubLater = "later"
)

// NetDraft is what is typed and picked in the steps. What lets somebody in is
// not kept on disk: the line of a hub elsewhere, and a relay's claim token. The
// passphrase isn't here at all.
type NetDraft struct {
	Name string `json:"name"`
	// Hub is where the computers meet: HubThis, HubElse or HubLater. SignIn
	// starts kakel as its user signs in, and Awake keeps the computer awake.
	Hub    string `json:"hub"`
	SignIn bool   `json:"signIn"`
	Awake  bool   `json:"awake"`
	// WAN is the address the router shows for the internet, and Host the
	// home's name there. NoName says it has none: WAN is used. Skipped says
	// the router was left for later.
	WAN     string `json:"wan,omitempty"`
	Host    string `json:"host,omitempty"`
	NoName  bool   `json:"noName,omitzero"`
	Skipped bool   `json:"skipped,omitzero"`
	// Away says that a hub elsewhere is not at home, and ElseHost is its name
	// on the internet. Line is the one line it prints.
	Away     bool   `json:"away,omitzero"`
	ElseHost string `json:"elseHost,omitempty"`
	Line     string `json:"-"`
	// Relay, Print and Claim are what an older relay prints, which has no
	// line.
	Relay string `json:"-"`
	Print string `json:"-"`
	Claim string `json:"-"`
	// Use lets the other computers use this one, as picked while Everything is
	// off, and Unshared are the machines not to share, by ID.
	Use      bool     `json:"use"`
	Unshared []string `json:"unshared,omitempty"`
}

// PublicHost is the name or address others find home at, "" for none.
func (d NetDraft) PublicHost() string {
	switch {
	case d.Skipped:
		return ""
	case d.NoName:
		return asHost(d.WAN)
	}
	return asHost(d.Host)
}

// asHost is typed as others look it up, or as it was typed when it can't be.
func asHost(typed string) string { return cmp.Or(HomeHost(typed), strings.TrimSpace(typed)) }

// NetSteps is Create a network while it is open, or, with Away, Set up away
// from home: the router's two steps alone.
type NetSteps struct {
	// Seq counts the times it was opened.
	Seq  uint64
	Away bool
	// At is the step shown, by ID, and Steps all of them.
	At    string
	Steps []NetStep
	// Draft is what was typed, as last kept.
	Draft NetDraft
	// Port is the hub's UDP port, and To the computer's address at home that
	// the router must lead it to, "" when that isn't known. ToThis says that
	// is this computer. HubPort is the port for a hub elsewhere.
	Port    int
	To      string
	ToThis  bool
	HubPort int
	// Router is the router's address at home, "" when it isn't known, and
	// Here this computer's.
	Router, Here string
	// Laptop says the computer has a battery, Windows that it runs Windows,
	// and Installed that kakel is installed: only then can it start by itself.
	Laptop, Windows, Installed bool
	// Locked says that the secrets are made already, by this Create: their
	// passphrase is chosen.
	Locked bool
	// Machines are the saved machines to share.
	Machines []NetStepMachine
	// Name says where the name typed leads, and NameOf which name that was.
	// NameAt is the address on the internet it leads to, "" when it isn't
	// known.
	Name   NetPhoneLine
	NameOf string
	NameAt string
	// HubHost is the name or address on the internet of a hub elsewhere, as
	// typed or as in its line, "" when it has none.
	HubHost string
	// PortTaken says that another program has the hub's port now.
	PortTaken bool
	// Everything says that Everything is on already, so that the network's
	// computers can use this one whatever the draft's Use says.
	Everything bool
}

// NetStep is one step: its ID, what it is called, and whether it is done.
type NetStep struct {
	ID, Label string
	Done      bool
}

// NetStepMachine is a saved machine to share.
type NetStepMachine struct{ ID, Name, Target string }

// The steps' intents.
type (
	// NetworkStepsOpen opens Create a network, where it was left, or, with
	// Away, Set up away from home.
	NetworkStepsOpen struct{ Away bool }
	// NetworkStepsNote keeps what is typed so far, and looks up the name in
	// it.
	NetworkStepsNote struct{ Draft NetDraft }
	// NetworkStepsGo goes on to the next step, or back to the one before.
	// Skip leaves the router for later.
	NetworkStepsGo struct {
		Draft      NetDraft
		Back, Skip bool
	}
	// NetworkStepsCreate makes the network, from the step Share. Passphrase
	// is the one chosen for the secrets, when there are none yet.
	NetworkStepsCreate struct {
		Draft      NetDraft
		Passphrase string
	}
	// NetworkStepsPort picks another port for the hub.
	NetworkStepsPort struct{}
	// NetworkStepsClose closes the steps. Before there is a network, what was
	// typed is forgotten.
	NetworkStepsClose struct{}
	// NetworkRouterOpen opens the router's page in the browser.
	NetworkRouterOpen struct{}
	// NetworkNameGuide opens the guide to a name for the home.
	NetworkNameGuide struct{}
	// NetworkFirewallOpen opens the page of Windows' settings that lets the
	// others in to the hub.
	NetworkFirewallOpen struct{}
)

// nameGuide is where the guide says how to get a name for a home.
const nameGuide = "https://github.com/marrasen/kakel/blob/main/USAGE.md#a-name-for-your-home"

// onWindows says this computer runs Windows. Tests set it.
var onWindows = runtime.GOOS == "windows"

// stepsFile keeps the steps, in the folder the networks are in.
const stepsFile = "network-steps.json"

// stepsKept is stepsFile.
type stepsKept struct {
	At    string   `json:"at"`
	Draft NetDraft `json:"draft"`
	// Port is the hub's, so that the one forwarded in the router stays.
	Port int `json:"port,omitzero"`
	// Creating says that the network was being made. Made is its ID once it
	// was, and the rest what is left to do in it.
	Creating bool     `json:"creating,omitzero"`
	Made     string   `json:"made,omitempty"`
	Use      bool     `json:"use,omitzero"`
	Share    []string `json:"share,omitempty"`
	SignIn   *bool    `json:"signIn,omitempty"`
	// AdminItem is the admin key made for the network, by its ID in the
	// secrets, until the network is made. It outlives the rest of the file: a
	// Create that was cut short leaves it, and the next one takes it.
	AdminItem string `json:"adminItem,omitempty"`
}

// left reports whether there is something left to do in the network made.
func (k stepsKept) left() bool { return k.Use || len(k.Share) > 0 || k.SignIn != nil }

// stepsHere is the program's hold on the steps.
type stepsHere struct {
	stepsKept
	// open says they are shown, away that they are Set up away from home, and
	// kept that there is something typed to go on with.
	open, away, kept bool
	seq              uint64
	// pass says that there were no secrets as the steps opened, so their
	// passphrase is a step, and locked that Create made them since.
	pass, locked bool
	router       string
	portTaken    bool
	// name is where the name nameOf leads, looked up for nameKey.
	name            NetPhoneLine
	nameOf, nameKey string
	// nameAt is where nameOf was found to lead, nil until then.
	nameAt []netip.Addr
	// behind is what is left to do in a network just made, while Set up away
	// from home is open over it.
	behind *stepsKept
}

// take takes what is typed. Only Next and Skip say whether the router is left
// for later.
func (s *stepsHere) take(d NetDraft) {
	d.Skipped = s.Draft.Skipped
	s.Draft = d
}

// handleNetworkSteps carries out an intent of the steps, and reports whether it
// was one.
func (a *app) handleNetworkSteps(in any) bool {
	switch in := in.(type) {
	case NetworkStepsOpen:
		a.stepsOpen(in.Away)
	case NetworkStepsNote:
		if s := &a.steps; s.open && s.Made == "" && a.net.busy == "" {
			s.take(in.Draft)
			a.stepsKeep()
			a.stepsLook()
		}
	case NetworkStepsGo:
		a.stepsGo(in)
	case NetworkStepsCreate:
		a.stepsCreate(in)
	case NetworkStepsPort:
		a.stepsPort()
	case NetworkStepsClose:
		a.stepsClose()
	case NetworkRouterOpen:
		if a.steps.router != "" {
			a.stepsBrowse("Couldn't open the router's page", "http://"+a.steps.router)
		}
	case NetworkNameGuide:
		a.stepsBrowse("Couldn't open the guide", nameGuide)
	case NetworkFirewallOpen:
		at := "ms-settings:network"
		if slices.Contains(a.hub.firewall, fwBlockWords) {
			at = "windowsdefender://network/"
		}
		a.stepsBrowse("Couldn't open Windows' settings", at)
	default:
		return false
	}
	return true
}

// stepsBrowse opens at outside kakel.
func (a *app) stepsBrowse(what, at string) {
	if err := openInBrowser(at); err != nil {
		a.failed(what, err.Error())
	}
}

// stepsPath is where the steps are kept.
func (a *app) stepsPath() (string, error) {
	root, err := a.networkRoot()
	return filepath.Join(root, stepsFile), err
}

// stepsKeep writes what is typed, and what is left to do, or takes the file away
// when there is nothing of either.
func (a *app) stepsKeep() {
	s := &a.steps
	if s.away {
		return
	}
	path, err := a.stepsPath()
	if err != nil {
		log.Printf("network: keep the steps: %v", err)
		return
	}
	if s.Made != "" && s.At == StepReady && !s.left() || s.Made == "" && !s.kept && s.AdminItem == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("network: forget the steps: %v", err)
		}
		return
	}
	if s.Made == "" && s.kept {
		s.Port = a.hubPlan().Port
	}
	b, err := json.Marshal(s.stepsKept)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = netmember.WriteWhole(path, b)
	}
	if err != nil {
		log.Printf("network: keep the steps: %v", err)
	}
}

// stepsLoad reads the steps as kakel starts, m being the network it is in, nil
// for none, before it is taken.
func (a *app) stepsLoad(m *netmember.Member) {
	path, err := a.stepsPath()
	if err != nil || a.opts.serve.on {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("network: read the steps: %v", err)
		}
		return
	}
	s := &a.steps
	if err := json.Unmarshal(b, &s.stepsKept); err != nil {
		log.Printf("network: %s is damaged, and Create a network starts anew: %v", path, err)
		s.stepsKept = stepsKept{}
		return
	}
	if m != nil && s.AdminItem == m.Info.AdminItem {
		// The network has it.
		s.AdminItem = ""
	}
	switch {
	case m == nil && s.Made == "" && s.At == "":
		// Only an admin key is left of them.
	case m == nil && s.Made == "":
		s.kept = true
		if s.Port >= hubPortLow && s.Port <= hubPortHigh {
			a.hub.planPort = s.Port
		}
		if s.Creating {
			// Closed as it was made, before anything was kept here.
			log.Printf("network: kakel closed while it made the network, and nothing of it is left here: Create a network goes on")
		}
		s.Creating = false
	case m != nil && (s.Creating || s.Made == m.Told().Network):
		if s.Creating {
			// Closed between making it and saying so.
			log.Printf("network: kakel closed as the network was made: going on from there")
			a.stepsMade(m)
		}
		a.postAside(a.stepsFinish)
		a.stepsCodeBack(m)
	default:
		// Of a network left since, or joined in another way.
		s.stepsKept = stepsKept{AdminItem: s.AdminItem}
		a.stepsKeep()
	}
}

// stepsCodeBack shows the recovery sheet that nobody said is on paper before
// kakel closed.
func (a *app) stepsCodeBack(m *netmember.Member) {
	var code network.RecoveryCode
	var ok bool
	a.netStep(func(context.Context) error { code, ok = m.NewCode(); return nil }, func(error) {
		if a.net.m != m || !ok {
			if a.net.m == m && a.steps.At == StepRecovery {
				// It is on paper, and only the rest was left.
				a.steps.At = StepReady
				a.stepsKeep()
			}
			return
		}
		a.stepsSheet(code)
		// Nobody has a reason to open Settings as kakel starts.
		a.post(Notice{Key: sheetNotice, Icon: "shield-alert", Title: "Your recovery sheet isn't on paper yet",
			Body:    "kakel closed before you said that it is. It is your way back in if every laptop and desktop of yours is lost.",
			Buttons: []NoticeButton{{Label: "Show the Sheet", On: ShowSettings{Tab: SettingsTabNetwork}}}})
	})
}

// sheetNotice is the key of the notice that a recovery sheet waits.
const sheetNotice = "recovery-sheet"

// stepsSheet shows the first recovery sheet again, in its step.
func (a *app) stepsSheet(code network.RecoveryCode) {
	a.net.code, a.net.sheet = code.String(), &newSheet{first: true}
	a.steps.open, a.steps.away, a.steps.At = true, false, StepRecovery
	a.steps.seq++
}

// stepsFresh is the draft the steps start with.
func stepsFresh() stepsKept {
	return stepsKept{At: StepName, Draft: NetDraft{Name: "Home", Hub: HubThis, SignIn: true, Awake: true, Use: true}}
}

// stepsOpen opens Create a network, or, away, the router's steps for the network
// there is.
func (a *app) stepsOpen(away bool) {
	if a.netUnread("Couldn't create a network") {
		return
	}
	s := &a.steps
	if away && a.net.busy == "" {
		a.stepsPast()
	}
	if a.net.busy != "" || s.open || a.net.leaving {
		return
	}
	rl, named := a.hubNamed(a.net.roster)
	switch {
	case away && (a.net.m == nil || !named):
		return
	case away:
		if s.Made != "" && s.left() {
			left := s.stepsKept
			s.behind = &left
		}
		s.stepsKept = stepsKept{At: StepRouter, Draft: NetDraft{Hub: HubThis, WAN: a.hubKept().WAN}, AdminItem: s.AdminItem}
		if len(rl.Hub.Hosts) > 0 {
			s.Draft.Host = homeShown(rl.Hub.Hosts[0])
			if rl.Hub.Hosts[0] == asHost(s.Draft.WAN) {
				s.Draft.Host, s.Draft.NoName = "", true
			}
		}
	case a.net.m != nil:
		return
	case a.netKept() != nil:
		a.failed("Couldn't create a network", reason(errRecoveryWaits))
		return
	case !s.kept:
		fresh := stepsFresh()
		fresh.AdminItem = s.AdminItem
		s.stepsKept, s.locked = fresh, false
	}
	s.open, s.away, s.portTaken = true, away, false
	s.kept = s.kept || !away
	s.seq++
	a.hub.plan = nil
	a.netProblem("create", nil)
	v, err := a.vault()
	s.pass = s.locked || err == nil && !v.Exists()
	if !away {
		// What isn't kept on disk is asked again.
		if s.Draft.Hub == HubElse && !s.Draft.hasHub() && stepAfter(s.At, StepHub) {
			s.At = StepHub
		}
		if !slices.Contains(a.stepIDs(), s.At) {
			s.At = StepShare
		}
		if s.At == StepShare && s.pass && !s.locked {
			s.At = StepPassphrase
		}
	}
	a.stepsRouter()
	a.stepsLook()
}

// stepsRouter finds the router's address, off the program's goroutine, as
// Windows may take a moment.
func (a *app) stepsRouter() {
	at, seq := a.hubPlan().At, a.steps.seq
	go func() {
		gw := lanRouter(lanNets(), at)
		a.toLoop(func() {
			if a.steps.seq == seq {
				a.steps.router = gw
				a.showNetwork()
			}
		})
	}()
}

// hasHub reports whether a hub elsewhere is given.
func (d NetDraft) hasHub() bool {
	return strings.TrimSpace(d.Line) != "" || strings.TrimSpace(d.Relay) != ""
}

// stepAfter reports whether the step a comes after b.
func stepAfter(a, b string) bool {
	all := []string{StepName, StepHub, StepRouter, StepAddress, StepPassphrase, StepShare, StepRecovery, StepReady}
	return slices.Index(all, a) > slices.Index(all, b)
}

// stepIDs are the steps there are, as picked so far.
func (a *app) stepIDs() []string {
	s := &a.steps
	if s.away {
		return []string{StepRouter, StepAddress}
	}
	ids := []string{StepName, StepHub}
	switch s.Draft.Hub {
	case HubThis:
		ids = append(ids, StepRouter, StepAddress)
	case HubElse:
		if _, port := elseForward(s.Draft.Line); !s.Draft.Away && (port != 0 || strings.TrimSpace(s.Draft.Relay) == "") {
			ids = append(ids, StepRouter)
		}
	}
	if s.pass {
		ids = append(ids, StepPassphrase)
	}
	return append(ids, StepShare, StepRecovery)
}

// elseForward is where the router must lead the port of a hub elsewhere, from
// its line: its address at home, "" when the line has none, and the port, 0 for
// a line that can't be read.
func elseForward(line string) (string, int) {
	port, lan := 0, []string(nil)
	if relay.IsHubLine(line) {
		l, err := relay.ParseHubLine(line)
		if err != nil {
			return "", 0
		}
		port, lan = l.Port, l.LAN
	} else if relay.IsClaimLine(line) {
		l, err := relay.ParseClaimLine(line)
		if err != nil {
			return "", 0
		}
		port, lan = l.Port, l.UDP
	}
	if len(lan) == 0 {
		return "", port
	}
	host, p, err := net.SplitHostPort(lan[0])
	if err != nil {
		return "", port
	}
	if port == 0 {
		port, _ = strconv.Atoi(p)
	}
	return host, port
}

// stepsGo goes on or back.
func (a *app) stepsGo(in NetworkStepsGo) {
	s := &a.steps
	if !s.open || a.net.busy != "" || s.Made != "" || s.At == StepRecovery || s.At == StepReady {
		return
	}
	s.take(in.Draft)
	s.portTaken = false
	a.netProblem("create", nil)
	defer func() {
		a.stepsKeep()
		a.stepsLook()
	}()
	ids := a.stepIDs()
	i := slices.Index(ids, s.At)
	if in.Back {
		if i > 0 {
			i--
		}
		if ids[i] == StepAddress && s.Draft.Skipped {
			i--
		}
		s.At = ids[i]
		return
	}
	if s.At == StepRouter {
		s.Draft.Skipped = in.Skip
	}
	if err := a.stepWrong(s.At); err != nil {
		a.netProblem("create", err)
		return
	}
	if s.away && s.At == StepAddress {
		a.stepsAway()
		return
	}
	// What was picked in this step may have changed the steps after it.
	ids = a.stepIDs()
	i = slices.Index(ids, s.At) + 1
	if ids[i] == StepAddress && s.Draft.Skipped {
		i++
	}
	if ids[i] == StepRecovery {
		// Only Create gets there.
		return
	}
	s.At = ids[i]
}

// stepWrong says why the step at can't be left for the next.
func (a *app) stepWrong(at string) error {
	s := &a.steps
	d := s.Draft
	wan := JudgeWAN(d.WAN, s.router, a.hubPlan().At)
	switch at {
	case StepName:
		if strings.TrimSpace(d.Name) == "" {
			return errors.New("give the network a name, as Home")
		}
	case StepHub:
		if d.Hub == HubElse {
			return stepHubWrong(d)
		}
	case StepRouter:
		if !d.Skipped && !wan.Goes() {
			return errors.New("type the address your router shows for the internet, or choose Skip")
		}
	case StepAddress:
		if d.PublicHost() == "" {
			return errors.New("type your home's name on the internet")
		}
		if !HomeName(d.PublicHost()) {
			return errors.New("that is not a name on the internet: it looks like home.example.com")
		}
		return network.CheckHubHost(d.PublicHost())
	}
	return nil
}

// elseHost is the name or address on the internet of the hub elsewhere in d: the
// one typed, or the first in its line, "" for none.
func elseHost(d NetDraft) string {
	if host := strings.TrimSpace(d.ElseHost); host != "" {
		return host
	}
	var hosts []string
	if relay.IsHubLine(d.Line) {
		if l, err := relay.ParseHubLine(d.Line); err == nil {
			hosts = l.Hosts
		}
	} else if relay.IsClaimLine(d.Line) {
		if l, err := relay.ParseClaimLine(d.Line); err == nil {
			hosts = l.Hosts
		}
	}
	if len(hosts) == 0 {
		return ""
	}
	return hosts[0]
}

// stepHubWrong says what is wrong with the hub elsewhere in d.
func stepHubWrong(d NetDraft) error {
	in := elseCreate(d)
	var err error
	switch {
	case !d.hasHub():
		err = errors.New("paste the line that the command prints")
	case relay.IsHubLine(in.Relay):
		_, _, _, _, _, err = hubFromLine(in.Relay, in.Host)
	case IsClaimLine(in.Relay):
		_, _, _, _, err = hubFromClaim(in.Relay, in.Host)
	case strings.TrimSpace(d.Line) != "":
		err = errors.New("that is not the hub's line: it starts with kakelhub1. Copy all of it")
	default:
		if _, err = relayFrom(in.Relay, in.Fingerprint); err == nil && strings.TrimSpace(in.Claim) == "" {
			err = errors.New("copy the claim token the hub printed: a new hub takes its first network with it")
		}
	}
	return err
}

// elseCreate is what making the network on the hub or relay elsewhere in d
// takes.
func elseCreate(d NetDraft) NetworkCreate {
	in := NetworkCreate{Name: d.Name, Relay: strings.TrimSpace(d.Line), Host: asHost(d.ElseHost)}
	if in.Relay == "" {
		in.Relay, in.Fingerprint, in.Claim, in.Host = strings.TrimSpace(d.Relay), strings.TrimSpace(d.Print), strings.TrimSpace(d.Claim), ""
	}
	return in
}

// stepsPort picks another port for the hub, and shows the router's step again
// when a port is forwarded there.
func (a *app) stepsPort() {
	s := &a.steps
	if !s.open || s.away || s.Made != "" || a.net.busy != "" || a.hub.srv != nil {
		return
	}
	a.netProblem("create", nil)
	a.hubNewPort()
	s.portTaken = false
	if s.Draft.Hub == HubThis && !s.Draft.Skipped {
		s.At = StepRouter
	}
	a.stepsKeep()
}

// hubNewPort has the next hub made here take another port.
func (a *app) hubNewPort() {
	if a.hubKept().Port != 0 {
		a.hubKeep(func(k *hubKept) { k.Port = 0 })
	}
	a.hub.port, a.hub.planPort, a.hub.plan = 0, 0, nil
}

// portTakenWords says that another program has the port the hub of d was to have.
func portTakenWords(port int, d NetDraft) error {
	s := fmt.Sprintf("another program uses UDP port %d now. Close that program and choose Create again, or use another port", port)
	if d.Hub == HubThis && !d.Skipped {
		s += ": then change the port forward in your router too"
	}
	return errors.New(s)
}

// udpFree reports whether a hub can listen on the UDP port now.
// Tests set it.
var udpFree = func(port int) bool {
	c, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		// Another reason than the port taken is said by the hub itself.
		return !relay.PortTaken(err)
	}
	_ = c.Close()
	return true
}

// stepsCreate makes the network. Until it is made, or has failed, nothing else
// in the steps does anything.
func (a *app) stepsCreate(in NetworkStepsCreate) {
	s := &a.steps
	if !s.open || s.away || s.At != StepShare || a.net.busy != "" || s.Made != "" {
		return
	}
	s.take(in.Draft)
	s.portTaken = false
	a.netProblem("create", nil)
	defer a.stepsKeep()
	d := s.Draft
	for _, at := range a.stepIDs() {
		// Looked at again: a hub's line may be gone with a restart.
		if err := a.stepWrong(at); err != nil && !(d.Skipped && at == StepAddress) {
			s.At = at
			a.netProblem("create", err)
			return
		}
	}
	if v, err := a.vault(); err == nil && !v.Exists() && in.Passphrase == "" {
		s.pass, s.locked, s.At = true, false, StepPassphrase
		a.netProblem("create", errors.New("type the passphrase again: kakel doesn't keep it"))
		return
	}
	mk := elseCreate(d)
	if d.Hub != HubElse {
		port := a.hubPlan().Port
		if a.hub.srv == nil && !udpFree(port) {
			if d.Hub == HubThis && !d.Skipped {
				s.portTaken = true
				a.netProblem("create", portTakenWords(port, d))
				return
			}
			// Nothing leads to it yet.
			log.Printf("network: UDP port %d is taken by another program, so the hub gets another", port)
			a.hubNewPort()
		}
		mk = NetworkCreate{Name: d.Name, Here: true, Awake: d.Hub == HubThis && d.Awake}
		if d.Hub == HubThis {
			mk.Host = d.PublicHost()
		}
	}
	mk.Passphrase = in.Passphrase
	// Noted before it is made, so that a kakel closed right after goes on.
	s.Creating = true
	// With Everything on already there is nothing left to turn on.
	s.Use, s.Share, s.SignIn = d.Use && a.serving.server == nil, nil, nil
	for _, o := range a.stepMachines() {
		if !slices.Contains(d.Unshared, o.ID) {
			s.Share = append(s.Share, o.ID)
		}
	}
	if d.Hub == HubThis && a.st.Update.Installed && a.st.Update.Autostart != d.SignIn {
		s.SignIn = &d.SignIn
	}
	a.stepsKeep()
	a.networkCreate(mk)
	if a.net.busy == "" && a.net.problem != "" {
		s.Creating = false
	}
}

// stepsCreated is the end of making the network from the steps: m is it, nil
// with made when only its code is left, and made says that there is one.
func (a *app) stepsCreated(m *netmember.Member, made bool) {
	s := &a.steps
	if !s.Creating {
		return
	}
	switch {
	case !made:
		s.Creating = false
	case m == nil:
		// The sheet is all there is of it.
		s.stepsKept, s.kept = stepsKept{At: StepRecovery, Draft: s.Draft}, false
	default:
		a.stepsMade(m)
		a.postAside(a.stepsFinish)
	}
	a.stepsKeep()
}

// stepsMade notes that the network m was made, and what is left to do in it.
func (a *app) stepsMade(m *netmember.Member) {
	s := &a.steps
	d := s.Draft
	s.Creating, s.Made, s.At, s.kept, s.AdminItem = false, m.Told().Network, StepRecovery, false, ""
	if d.Hub != HubElse {
		a.hubKeep(func(k *hubKept) {
			k.On = true
			if !d.Skipped && d.Hub == HubThis {
				k.WAN = strings.TrimSpace(d.WAN)
			}
		})
		a.hubKnowsHome()
	}
	a.stepsKeep()
}

// stepsFinish does what the steps left to do in the network made. The machines
// are shared once the network is synced (stepsShare).
func (a *app) stepsFinish() {
	s := &a.steps
	if s.Made == "" || a.net.m == nil || a.net.m.Told().Network != s.Made {
		return
	}
	if s.Use {
		s.Use = false
		if a.serving.server == nil {
			if err := a.startServing(StartServing{NoPort: true}); err != nil {
				a.failed("Couldn't let your other computers use this one", err.Error()+". Turn "+settings.EverythingName+" on in the Sharing pane.")
			}
		}
	}
	if s.SignIn != nil {
		on := *s.SignIn
		s.SignIn = nil
		go func() {
			err := changeInstalled(map[string]bool{install.PickAutostart: on})
			a.toLoop(func() {
				if err != nil {
					a.failed("Couldn't set whether kakel starts when you sign in", err.Error())
				}
				a.showUpdate()
			})
		}()
	}
	a.stepsKeep()
	a.netReadShared()
	a.showNetwork()
}

// changeInstalled changes what the installed kakel does. Tests set it.
var changeInstalled = func(pick map[string]bool) error { return install.Change(installer(), pick) }

// stepsShare shares the machines ticked in the steps, once the network made is
// synced with its hub.
func (a *app) stepsShare() {
	s := &a.steps
	if len(s.Share) == 0 || a.net.m == nil || a.net.m.Told().Network != s.Made || a.book == nil || !a.netSynced1() {
		return
	}
	var ids []machines.ID
	for _, id := range s.Share {
		ids = append(ids, machines.ID(id))
	}
	s.Share = nil
	a.stepsKeep()
	a.takeShareAnswer(shareAnswer{Share: ids})
}

// stepMachines are this kakel's own saved machines, which can be shared.
func (a *app) stepMachines() []NetStepMachine {
	if a.book == nil {
		return nil
	}
	var out []NetStepMachine
	for _, h := range a.book.Own() {
		if !h.Window && h.Code == "" {
			out = append(out, NetStepMachine{ID: h.ID, Name: h.Name, Target: h.Target()})
		}
	}
	return out
}

// stepsOnPaper goes on from the recovery sheet to the page that says what is
// next.
func (a *app) stepsOnPaper() {
	s := &a.steps
	if !s.open || s.At != StepRecovery {
		return
	}
	a.unpost(sheetNotice)
	s.At = StepReady
	if a.net.m == nil {
		// Only the sheet is left of it: Recover a network goes on.
		a.stepsShut()
		return
	}
	a.stepsKeep()
	a.hubDoubtLook()
}

// stepsClose closes the steps: Cancel, and Close on the last page.
func (a *app) stepsClose() {
	s := &a.steps
	if !s.open || a.net.busy != "" || s.At == StepRecovery {
		return
	}
	a.netProblem("create", nil)
	a.stepsShut()
}

// stepsPast closes the last page of the steps, as what it says is next is gone
// on with.
func (a *app) stepsPast() {
	if s := &a.steps; s.open && s.At == StepReady {
		a.stepsShut()
	}
}

// stepsShut closes the steps, and forgets what was typed. What is left to do in
// a network made is done all the same.
func (a *app) stepsShut() {
	s := &a.steps
	keep := s.stepsKept
	if s.Made == "" || s.away || !s.left() {
		keep = stepsKept{}
	}
	if s.behind != nil {
		keep = *s.behind
		defer a.postAside(a.stepsShare)
	}
	keep.AdminItem = s.AdminItem
	away := s.away
	*s = stepsHere{stepsKept: keep, seq: s.seq}
	if !away {
		a.stepsKeep()
	}
}

// stepsAside puts the steps away for another page, as Join a network with a link
// from outside: they go on where they were when they are opened again.
func (a *app) stepsAside() {
	if s := &a.steps; s.open && s.Made == "" && !s.Creating {
		if s.away {
			a.stepsShut()
			return
		}
		s.open = false
	}
}

// stepsLook looks up the name typed for the home, off the program's goroutine,
// and says whether it leads to the address the router shows.
func (a *app) stepsLook() {
	s := &a.steps
	if !s.open {
		return
	}
	host, wan := "", WAN{}
	switch {
	case s.At == StepAddress && !s.Draft.NoName:
		host, wan = strings.TrimSpace(s.Draft.Host), JudgeWAN(s.Draft.WAN, s.router, "")
	case s.At == StepHub && s.Draft.Hub == HubElse:
		host = strings.TrimSpace(s.Draft.ElseHost)
	case s.At == StepRouter && s.Draft.Hub == HubElse && !s.away:
		host, wan = elseHost(s.Draft), JudgeWAN(s.Draft.WAN, s.router, "")
	}
	// Nothing looks at the name of a hub elsewhere again, so nothing says so.
	later := s.At == StepRouter
	key := host + " " + wan.Addr.String()
	if key == s.nameKey && (s.nameOf == host) {
		return
	}
	at := s.nameAt
	if s.nameOf != host {
		at = nil
	}
	s.nameKey, s.nameOf, s.nameAt, s.name = key, host, at, typedHost(host, wan)
	if host == "" || s.name.Text != "" {
		return
	}
	if len(at) > 0 && later {
		// Only what the router shows was typed: the name leads where it did.
		s.name = nameSays(host, at, nil, wan, later)
		return
	}
	s.name = NetPhoneLine{Text: "Looking up " + host + "…"}
	look := lookupName(a.ctx, HomeHost(host))
	go func() {
		at, err := look()
		a.toLoop(func() {
			if s.nameKey != key {
				return
			}
			if err != nil {
				log.Printf("network: look up %s: %v", host, err)
				// Asked again as it is typed or the step is shown again.
				s.nameKey = ""
			}
			s.nameAt = at
			s.name = nameSays(host, at, err, wan, later)
			a.showNetwork()
		})
	}()
}

// stepsAway is the end of Set up away from home: the home's name goes first in
// the network, so that the others find the hub there.
func (a *app) stepsAway() {
	const what = "Couldn't set up away from home"
	s := &a.steps
	host, wan := s.Draft.PublicHost(), strings.TrimSpace(s.Draft.WAN)
	rl, named := a.hubNamed(a.net.roster)
	if !named {
		a.stepsShut()
		return
	}
	done := func() {
		a.hubKeep(func(k *hubKept) { k.WAN, k.Proven = wan, "" })
		a.hub.doubt, a.hub.doubtLooked, a.hub.homeLooked, a.hub.homeAt = NetPhoneLine{}, time.Time{}, time.Time{}, nil
		a.hub.homeElse = time.Now()
		a.hubKnowsHome()
		a.stepsShut()
		a.hubDoubtLook()
	}
	if len(rl.Hub.Hosts) > 0 && rl.Hub.Hosts[0] == host {
		done()
		return
	}
	a.netWithAdmin(what, "Writing where your computers find home…",
		func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
			if err := m.SetHubHostFirst(ctx, admin, rl.Address, host); err != nil {
				return err
			}
			return m.EveryRelayHolds(ctx)
		}, func(err error) {
			if err != nil {
				a.netProblem("create", err)
				log.Printf("network: %s: %v", what, err)
				return
			}
			if a.hub.srv != nil {
				a.hub.srv.SetHubHosts(a.hubHosts(a.net.roster))
			}
			done()
			body := "Computers that are away find it once they have met home again, so take them home once."
			if len(rl.Hub.Hosts) == 0 {
				body = "They find it at " + homeShown(host) + " from now on."
			}
			if len(a.net.roster.Phones) > 0 {
				body += " Your phones need their codes again: choose Show the codes again… from each one's menu under Phones."
			}
			a.worked("Your computers know where home is", body, "")
		})
}

// hubDoubtLook looks for what may be wrong with how home is found: the address
// the router showed, and where the home's name leads now. The name is looked up
// no more often than hubFirewallEvery. It goes on once somebody came in from
// outside: the provider may change the home's address at any time.
func (a *app) hubDoubtLook() {
	host, k := a.hubHome(), a.hubKept()
	if host == "" {
		a.hub.doubt = NetPhoneLine{}
		return
	}
	if network.PrivateHost(host) {
		a.hub.doubt = NetPhoneLine{Text: "Home is known as " + homeShown(host) + ", which is no name or address on the internet. Nobody can come in from outside by it.", Tone: "bad"}
		return
	}
	wan := JudgeWAN(k.WAN, "", "")
	if wan.Dead() && !k.Away {
		a.hub.doubt = NetPhoneLine{Text: "Your router showed " + k.WAN + ". " + wan.Says.Text, Tone: "bad"}
		return
	}
	if !canLookUp(host) || wan.Kind != WANPublic && k.Proven == "" {
		a.hub.doubt = NetPhoneLine{}
		return
	}
	if time.Since(a.hub.doubtLooked) >= hubFirewallEvery {
		a.hubHomeLook()
	}
}

// hubHomeLook looks up where the home's name leads now, off the program's
// goroutine, tells the hub, and says what may be wrong with it.
func (a *app) hubHomeLook() {
	host := a.hubHome()
	if a.hub.doubtLooks || !canLookUp(host) {
		return
	}
	a.hub.doubtLooks, a.hub.doubtLooked = true, time.Now()
	look := lookupName(a.ctx, host)
	go func() {
		at, err := look()
		a.toLoop(func() {
			a.hub.doubtLooks = false
			if a.hubHome() != host {
				// Another name since: it is looked up by whoever asks next.
				a.hub.doubtLooked = time.Time{}
				a.showNetwork()
				return
			}
			was := a.hub.homeLooked
			a.hub.homeLooked = time.Now()
			if err != nil {
				log.Printf("hub: look up %s: %v", host, err)
			} else {
				if old := publicIn(a.hub.homeAt, false); len(old) > 0 && !sameAddrs(old, publicIn(at, false)) {
					a.hub.homeElse = was
				}
				a.hub.homeAt = at
			}
			a.hubKnowsHome()
			k := a.hubKept()
			if JudgeWAN(k.WAN, "", "").Kind == WANPublic || k.Proven != "" {
				said := homeDoubt(homeShown(host), at, err, k)
				if said != a.hub.doubt && said.Text != "" {
					log.Printf("hub: %s", said.Text)
				}
				a.hub.doubt = said
			}
			a.showNetwork()
		})
	}()
}

// sameAddrs reports whether a and b, each with no address twice, are the same, in
// any order.
func sameAddrs(a, b []netip.Addr) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(x netip.Addr) bool { return !slices.Contains(b, x) })
}

// stepsState is the steps as shown, nil while they are closed.
func (a *app) stepsState() *NetSteps {
	s := &a.steps
	if !s.open {
		return nil
	}
	plan := a.hubPlan()
	out := &NetSteps{Seq: s.seq, Away: s.away, At: s.At, Draft: s.Draft, Port: plan.Port, To: plan.At, ToThis: true, HubPort: plan.Port,
		Router: s.router, Here: plan.At, Laptop: plan.Laptop, Windows: onWindows, Installed: a.st.Update.Installed, Locked: s.locked,
		Name: s.name, NameOf: s.nameOf, PortTaken: s.portTaken, Everything: a.serving.server != nil}
	out.Draft.Unshared = slices.Clone(s.Draft.Unshared)
	if s.Draft.Hub == HubElse {
		to, port := elseForward(s.Draft.Line)
		out.To, out.Port, out.ToThis = to, cmp.Or(port, plan.Port), false
		out.HubHost = elseHost(s.Draft)
	}
	at4 := s.nameAt
	if a, err := netip.ParseAddr(HomeHost(s.nameOf)); err == nil {
		at4 = []netip.Addr{a}
	}
	if four := publicIn(at4, false); len(four) > 0 {
		out.NameAt = four[0].String()
	}
	if s.Made == "" {
		out.Machines = a.stepMachines()
	}
	ids := a.stepIDs()
	at := slices.Index(ids, s.At)
	if s.At == StepReady {
		at = len(ids)
	}
	for i, id := range ids {
		skipped := s.Draft.Skipped && (id == StepRouter || id == StepAddress)
		out.Steps = append(out.Steps, NetStep{ID: id, Label: stepLabels[id], Done: i < at && !skipped})
	}
	return out
}
