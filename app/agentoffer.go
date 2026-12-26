package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/kakel/agent"
	"github.com/marrasen/kakel/agenthost"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// Agents on another of your kakels: see review/remote-agent-plan.md.
//
// The user ticks, on an agent share's page, the kakels of their network
// where an agent may use it. While the share is on, this kakel keeps a
// connection to each, and offers it the share by a tag made from its
// code. An agent there gives that kakel the code, as it would for a
// share of its own, and is passed on here, over a channel of the same
// connection. Every request is decided here, by the share and its ticks
// as they are then.
//
// The other way round, this kakel takes the offers of the others, and
// passes its own agents on to them: agentShares and farAgent.

// SetAgentKakel says whether an agent on the kakel of the network with
// device ID Kakel may use the agent share Share.
type SetAgentKakel struct {
	Share, Kakel string
	On           bool
}

// ShareKakel is another kakel of the network, as an agent share stands
// to it.
type ShareKakel struct {
	// ID is its device ID, and Name what it is called here.
	ID, Name string
	// On says an agent there may use the share.
	On bool
	// State is how it stands, while the share and On are on.
	State KakelState
	// Why says why it isn't reached, for KakelLost.
	Why string
	// Working counts the agents there working in the share now.
	Working int
	// Place is where an agent there runs, for the setup.
	Place agenthost.Place
}

// KakelState is how a kakel stands that an agent share is offered to.
type KakelState string

// The states: not offered to, being connected to, connected and offered
// the share, not reached, and not reached with no relay seeing it.
const (
	KakelOff        KakelState = ""
	KakelConnecting KakelState = "connecting"
	KakelReady      KakelState = "ready"
	KakelLost       KakelState = "lost"
	KakelOffline    KakelState = "offline"
)

// The waits of an offer: for the other kakel to be reached, and to
// answer; between two pings; and before it is tried again, which doubles
// from the first to the last.
var (
	agentReachWait = 30 * time.Second
	agentOfferWait = 15 * time.Second
	agentPingEvery = 30 * time.Second
	agentRetry     = 2 * time.Second
	agentRetryMost = time.Minute
)

// agentReach is this kakel's hold on another that it offers agent shares
// to. Its goroutine is run.
type agentReach struct {
	a      *app
	device string
	link   *portLink
	stop   context.CancelFunc
	// kick has run look again: the tags changed, the other kakel came
	// online, or this computer woke.
	kick chan struct{}

	mu   sync.Mutex
	tags []string

	// state and why are the program goroutine's.
	state KakelState
	why   string
}

// nudge has the goroutine look again, now.
func (o *agentReach) nudge() {
	select {
	case o.kick <- struct{}{}:
	default:
	}
}

// offer makes tags what is offered, and reports whether that is news.
func (o *agentReach) offer(tags []string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if slices.Equal(o.tags, tags) {
		return false
	}
	o.tags = tags
	return true
}

func (o *agentReach) offered() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.tags
}

// agentKakel reports whether device is another kakel of this one's
// network that an agent share can be ticked for. A server kakel ticks
// none: the others don't let it in, so it can't offer them anything.
func (a *app) agentKakel(device string) bool {
	if !a.netServes() || a.net.info.Role != network.RoleAdmin || device == "" || device == a.net.info.Device {
		return false
	}
	_, ok := a.net.roster.Device(device)
	return ok
}

// agentMayFrom reports whether an agent on the kakel from may use the
// agent share with saved id key: one on this computer, from "", always;
// another while the user has it ticked and it is in the network.
func (a *app) agentMayFrom(key, from string) bool {
	if from == "" {
		return true
	}
	sh := a.agents.shares[key]
	return sh != nil && a.agentKakel(from) && slices.Contains(a.ticked(sh), from)
}

// ticked are the kakels share sh is ticked for, by device ID: none that
// were ticked with another code, as those of a share removed by an older
// kakel, whose ID a new one has.
func (a *app) ticked(sh *share) []string {
	if a.settings == nil || sh.code == "" {
		return nil
	}
	saved, ok := a.settings.Share(sh.key)
	if !ok || !saved.ForAgent() || saved.KakelsFor != kakelsFor(sh.code) {
		return nil
	}
	return saved.Kakels
}

// kakelsFor marks the kakels ticked as ticked with code.
func kakelsFor(code string) string {
	sum := sha256.Sum256([]byte("kakel agent share ticks\x00" + code))
	return hex.EncodeToString(sum[:8])
}

// setAgentKakel ticks or unticks a kakel for an agent share. Unticked,
// its agents are put out of the share at once.
func (a *app) setAgentKakel(in SetAgentKakel) error {
	sh, err := a.agentShare(in.Share)
	if err != nil {
		return err
	}
	switch {
	case a.settings == nil:
		return errors.New("the settings can't be saved")
	case in.On && !a.agentKakel(in.Kakel):
		return errors.New("that kakel is not in your network")
	}
	if sh.code == "" {
		// Never on: the ticks go with its code.
		if err := a.newAgentCode(sh); err != nil {
			return err
		}
	}
	kakels := slices.DeleteFunc(slices.Clone(a.ticked(sh)), func(k string) bool { return k == in.Kakel })
	if in.On {
		kakels = append(kakels, in.Kakel)
	}
	if err := a.settings.EditShare(sh.key, func(saved *settings.Share) {
		saved.Kakels, saved.KakelsFor = kakels, kakelsFor(sh.code)
	}); err != nil {
		return err
	}
	name := a.netDeviceName(in.Kakel)
	if in.On {
		log.Printf("%s can be used by an agent on %s", a.agentName(sh), name)
	} else {
		log.Printf("%s can no longer be used by an agent on %s", a.agentName(sh), name)
		a.putOutFrom(sh, in.Kakel)
	}
	a.agentsOffer()
	a.showShare()
	return nil
}

// putOutFrom puts the agents on the kakel from out of share sh, and ends
// what they asked the user for.
func (a *app) putOutFrom(sh *share, from string) {
	if a.agents.server != nil && sh.id != 0 {
		a.agents.server.HangUpFrom(sh.id, from)
	}
	for id, h := range sh.panes {
		if h.ask == nil || h.askFrom != from {
			continue
		}
		if t := a.terminal(id); t != nil {
			t.EndSecret(h.ask)
		}
		h.ask, h.askFrom = nil, ""
	}
}

// agentTags are the shares to offer now, as the tags of their codes, by
// the device ID of each kakel ticked.
func (a *app) agentTags() map[string][]string {
	out := map[string][]string{}
	if a.settings == nil {
		return out
	}
	for _, saved := range a.settings.AgentShares() {
		sh := a.agents.shares[saved.ID]
		if sh == nil || !sh.on || sh.code == "" {
			continue
		}
		for _, device := range a.ticked(sh) {
			if a.agentKakel(device) {
				out[device] = append(out[device], agent.CodeTag(sh.code, device))
			}
		}
	}
	return out
}

// agentsOffer has each kakel offered the agent shares it is ticked for
// now, and lets go of the others. Each connection signs in by the roster,
// and with this kakel's keys, as they are now. On the program's goroutine.
func (a *app) agentsOffer() {
	g := &a.agents
	want := a.agentTags()
	for device := range g.offers {
		if want[device] == nil {
			a.dropOffer(device)
		}
	}
	for device, tags := range want {
		slices.Sort(tags)
		o := g.offers[device]
		sign, through, err := a.netReach(device)
		if err != nil {
			log.Printf("agents: reach %s: %v", a.netDeviceName(device), err)
			a.dropOffer(device)
			continue
		}
		if o != nil {
			keys := o.link.signWith(sign, through)
			if o.offer(tags) || keys {
				o.nudge()
			}
			continue
		}
		ctx, stop := context.WithCancel(a.ctx)
		o = &agentReach{a: a, device: device, stop: stop, kick: make(chan struct{}, 1), tags: tags, state: KakelConnecting,
			link: &portLink{shown: a.netDeviceName(device), user: serve.AgentsUser}}
		o.link.signWith(sign, through)
		if g.offers == nil {
			g.offers = map[string]*agentReach{}
		}
		g.offers[device] = o
		go o.run(ctx, o.link.shown)
	}
}

// dropOffer ends the connection to device, and puts out the agents there.
func (a *app) dropOffer(device string) {
	o := a.agents.offers[device]
	if o == nil {
		return
	}
	delete(a.agents.offers, device)
	o.stop()
	o.link.close()
	for _, sh := range a.agents.shares {
		a.putOutFrom(sh, device)
	}
}

// dropOffers ends them all, as kakel closes.
func (a *app) dropOffers() {
	for _, device := range slices.Collect(maps.Keys(a.agents.offers)) {
		a.dropOffer(device)
	}
}

// agentsOnline has each kakel that came online since was tried at once.
func (a *app) agentsOnline(was, now map[string]bool) {
	for device, o := range a.agents.offers {
		if now[device] && !was[device] {
			o.nudge()
		}
	}
	a.showShare()
}

// run keeps the kakel called name offered the tags, until ctx ends.
func (o *agentReach) run(ctx context.Context, name string) {
	go watchWake(ctx, o.nudge)
	wait, said := agentRetry, ""
	for {
		ready, err := o.hold(ctx, name)
		if ctx.Err() != nil {
			return
		}
		if ready {
			wait, said = agentRetry, ""
		}
		why := offerWords(err)
		if why != said {
			said = why
			log.Printf("agents: %s is not offered the agent shares: %s", name, why)
		}
		o.say(ctx, KakelLost, why, nil)
		select {
		case <-ctx.Done():
			return
		case <-o.kick:
			// Something changed: a kakel just back online may take a
			// moment more to serve.
			wait = agentRetry
		case <-time.After(wait):
			wait = min(2*wait, agentRetryMost)
		}
	}
}

// offerWords says in a few words why a kakel isn't offered the shares.
func offerWords(err error) string {
	switch {
	case errors.Is(err, serve.ErrNoAgentShares):
		return "kakel there is too old"
	case errors.Is(err, serve.ErrNoAnswer), errors.Is(err, context.DeadlineExceeded):
		return "no answer"
	case errors.Is(err, relay.ErrJoinRefused):
		return "it takes no connections. Check that Everything is on there"
	}
	// One line, where each relay tried said why.
	return strings.ReplaceAll(strings.TrimPrefix(err.Error(), "serve: "), "\n", "; ")
}

// hold connects, offers the tags, and keeps the offer up until the
// connection is lost. It says why, and whether the offer was made.
func (o *agentReach) hold(ctx context.Context, name string) (ready bool, err error) {
	reach, cancel := context.WithTimeout(ctx, agentReachWait)
	win, err := o.link.window(reach)
	cancel()
	if err != nil {
		return false, err
	}
	defer func() {
		_ = win.Close()
		o.link.drop(win)
	}()
	gone := make(chan struct{})
	go func() {
		_ = win.Wait()
		close(gone)
	}()
	ping := time.NewTicker(agentPingEvery)
	defer ping.Stop()
	for {
		// Offered again at each ping too: the other kakel then sees to it
		// that agents there find it still.
		at, err := o.tell(ctx, win, o.offered())
		if err != nil {
			return ready, err
		}
		if !ready {
			log.Printf("agents: %s is offered the agent shares ticked for it", name)
		}
		ready = true
		o.say(ctx, KakelReady, "", &at)
		select {
		case <-ctx.Done():
			return ready, ctx.Err()
		case <-gone:
			return ready, errors.New("the connection was lost")
		case <-o.kick:
		case <-ping.C:
		}
	}
}

// tell offers tags over win, and gives up on no answer.
func (o *agentReach) tell(ctx context.Context, win *serve.Window, tags []string) (serve.AgentPlace, error) {
	type answer struct {
		at  serve.AgentPlace
		err error
	}
	got := make(chan answer, 1)
	go func() {
		at, err := win.OfferAgentShares(tags, o.take)
		got <- answer{at, err}
	}()
	select {
	case ans := <-got:
		return ans.at, ans.err
	case <-time.After(agentOfferWait):
		return serve.AgentPlace{}, serve.ErrNoAnswer
	case <-ctx.Done():
		return serve.AgentPlace{}, ctx.Err()
	}
}

// take serves an agent on the other kakel, on conn.
func (o *agentReach) take(conn net.Conn) {
	srv := o.a.agents.live.Load()
	if srv == nil {
		_ = conn.Close()
		return
	}
	srv.Take(conn, agentWindow{o.a, o.device}, o.device)
}

// say has the program show how the kakel stands, and where an agent
// there runs, when at is not nil.
func (o *agentReach) say(ctx context.Context, state KakelState, why string, at *serve.AgentPlace) {
	select {
	case o.a.events <- func() {
		if o.a.agents.offers[o.device] != o {
			return
		}
		o.state, o.why = state, why
		if at != nil {
			if o.a.agents.places == nil {
				o.a.agents.places = map[string]serve.AgentPlace{}
			}
			o.a.agents.places[o.device] = *at
		}
		o.a.showShare()
	}:
	case <-ctx.Done():
	}
}

// agentPlace is where an agent on device runs, "" for this computer. The
// path is known once that kakel was connected to in this run.
func (a *app) agentPlace(device string) agenthost.Place {
	if device == "" {
		return agenthost.Here(exePath())
	}
	at := a.agents.places[device]
	return agenthost.On(a.netDeviceName(device), at.Exe, at.OS)
}

// shareKakels are the other kakels of the network, as the agent share
// with saved id key stands to them, by name.
func (a *app) shareKakels(key string) []ShareKakel {
	if a.settings == nil || !a.netServes() {
		return nil
	}
	// Made as this run has it, for its code.
	sh, err := a.agentShare(key)
	if err != nil {
		return nil
	}
	ticked := a.ticked(sh)
	var out []ShareKakel
	for _, d := range a.net.roster.Devices {
		if !a.agentKakel(d.ID) {
			continue
		}
		k := ShareKakel{ID: d.ID, Name: a.netDeviceName(d.ID), On: slices.Contains(ticked, d.ID), Place: a.agentPlace(d.ID)}
		if o := a.agents.offers[d.ID]; o != nil && k.On && sh.on {
			k.State, k.Why, k.Working = o.state, o.why, max(sh.workingOn[d.ID], 0)
			if k.State == KakelLost && !a.net.online[d.ID] {
				k.State = KakelOffline
			}
		}
		out = append(out, k)
	}
	slices.SortFunc(out, func(x, y ShareKakel) int {
		if c := strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)); c != 0 {
			return c
		}
		return strings.Compare(x.ID, y.ID)
	})
	return out
}

// The host's side: the offers of the others, taken by the kakel the
// agent runs at.

// agentShares is serve's Config.AgentShares: client c offers n agent
// shares. Only a kakel of the network may, as the roster is now. From
// the first offer on, this kakel listens for agents until it leaves the
// network: an agent let in stays connected while the offer is away, and
// is told so.
func (a *app) agentShares(c *serve.Client, n int) (serve.AgentPlace, error) {
	if !a.agentHome(c) {
		log.Printf("agents: refused the agent shares %s offered: only the kakels of this kakel's network offer them", clientAddr(c))
		return serve.AgentPlace{}, errors.New("only the kakels of this kakel's network offer it agent shares")
	}
	at := serve.AgentPlace{Exe: exePath(), OS: runtime.GOOS}
	if n == 0 {
		return at, nil
	}
	// As a window open beside kakel -serve, with the same settings: its
	// own agents go on finding it.
	live := a.agents.live.Load()
	if (live == nil || !agentsFind(live)) && agentsTaken() {
		if live == nil {
			return serve.AgentPlace{}, errors.New("another kakel there listens for agents")
		}
		// The agents connected here already keep working. The offer is made
		// again now and then, and the port file put back once it is free.
		return at, nil
	}
	return onApp(a, func() (serve.AgentPlace, error) {
		if a.net.m == nil {
			return at, errNotInNetwork
		}
		if err := a.listenForAgents(); err != nil {
			log.Printf("agents: listen for the agents here: %v", err)
			return at, errors.New("it can't listen for agents: " + err.Error())
		}
		a.agents.hosts = true
		return at, nil
	})
}

// agentsTaken says another kakel with the same settings listens for
// agents. A variable for the tests, whose kakels have them in common.
var agentsTaken = agent.Taken

// agentHome reports whether c is a kakel of the network, as both the
// program and the roster on disk know it now. A key in the file of those
// let in by hand outlives the roster, and does not do.
func (a *app) agentHome(c *serve.Client) bool {
	m := a.net.cur.Load()
	if m == nil || c == nil || c.Key() == nil {
		return false
	}
	key := c.Key().Marshal()
	return a.portLetsIn(key) && m.LetsIn(key)
}

// farAgent is the agent server's Config.Far: a connection to the kakel
// that offers the share of code here, nil for none. The code itself is
// sent only after, to the kakel found here.
func (a *app) farAgent(code string) (*agent.Client, error) {
	if a.net.cur.Load() == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, agent.FarReach)
	defer cancel()
	type here struct {
		srv    *serve.Server
		device string
	}
	at, err := onApp(a, func() (here, error) { return here{a.serving.server, a.net.info.Device}, nil })
	if err != nil || at.srv == nil {
		return nil, err
	}
	conn, c, err := at.srv.OpenAgentShare(ctx, agent.CodeTag(code, at.device))
	switch {
	case err != nil:
		return nil, fmt.Errorf("the kakel with this share can't be reached now: %w: try the same code again in a moment", err)
	case conn == nil:
		return nil, nil
	case !a.agentHome(c):
		_ = conn.Close()
		return nil, errors.New("the kakel that offered this share is no longer in the user's network")
	}
	return agent.NewClient(conn)
}
