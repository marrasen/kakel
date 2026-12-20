package app

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/marrasen/kakel/conf"
	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/serve"
)

// Your network: this kakel's place among the user's own kakels, as
// Settings › Network shows it. The steps themselves are netmember's;
// here they run off the program's goroutine, one at a time, and their
// outcome comes back as state. The admin key is kept in the secrets
// vault, made if there is none, and unlocked each time a kakel is added.

// SettingsTabNetwork is the Settings tab of the network.
const SettingsTabNetwork = "Network"

// The network's intents, from Settings › Network.
type (
	// NetworkCreate makes a network with this kakel its first admin,
	// on the relay at Relay, whose fingerprint and claim token are as
	// it printed them.
	// Relay may be the relay's claim line, which holds the rest but the
	// public Host.
	// Here makes this kakel the hub, in place of a relay: Host is then
	// the home's public name, which may be empty.
	// Awake keeps the computer awake while the hub runs here.
	// Passphrase is for the secrets, when there are none yet: without it,
	// they are asked for.
	NetworkCreate struct {
		Name, Relay, Fingerprint, Claim, Host string
		Here, Awake                           bool
		Passphrase                            string
	}
	// NetworkJoin joins the network an invite is to.
	NetworkJoin struct{ Invite string }
	// NetworkJoinAsk fills the Join form with an invite a link brought,
	// and asks whether to join: a web page can hand kakel a link, so it
	// never joins without the user's yes.
	NetworkJoinAsk struct{ Invite string }
	// NetworkInvite makes a one-use invite for a kakel of Role, "admin"
	// or "server", in place of the one open.
	NetworkInvite struct{ Role string }
	// NetworkInviteClose closes the invite open.
	NetworkInviteClose struct{}
	// NetworkCopy copies the recovery sheet shown ("sheet") or the invite
	// open ("invite").
	NetworkCopy struct{ What string }
	// NetworkCodeSaved says the user has the recovery sheet on paper: it
	// is shown no more.
	NetworkCodeSaved struct{}
	// NetworkCancelJoin stops waiting for approval, and forgets the
	// keys made for the join.
	NetworkCancelJoin struct{}
	// NetworkTakeFork takes the recovery that waited an hour on relays
	// that can't be read (NetworkState.ForkWait) anyway, checked against
	// the relays that answer. Only this click takes it.
	NetworkTakeFork struct{}
	// NetworkRelayAdd adds the relay at Relay, with the fingerprint and
	// claim token it printed, after the relays the roster lists. Only an
	// admin kakel does, with the admin key from the vault.
	NetworkRelayAdd struct{ Relay, Fingerprint, Claim string }
	// NetworkOpenAgain tries again to open the network that couldn't be read as
	// kakel started (NetworkState.Unread).
	NetworkOpenAgain struct{}
	// NetworkRelayRemove asks whether to take the relay at Relay off the
	// roster, and does on a yes.
	NetworkRelayRemove struct{ Relay string }
)

// NetworkState is this kakel's network, as Settings › Network shows it.
type NetworkState struct {
	// In says this kakel is in a network; Joining that it waits for
	// the kakel that made its invite to approve it.
	In, Joining bool
	// Unread says why the network that this computer is in can't be read, "" when
	// it can, or there is none. UnreadKeyring says that the system keyring
	// doesn't give its keys, as while it is locked.
	Unread        string
	UnreadKeyring bool
	// Kept says what a recovery that was signed here waits for, "" when none does:
	// until it is done, or set aside, no network is made or joined here.
	// KeptKeyring says that it may be the system keyring.
	Kept        string
	KeptKeyring bool
	// Listed says a joining kakel is approved: the roster lists it,
	// and its data key is on the way. It can't cancel any more, but leave.
	Listed   bool
	ID, Name string
	// Role is this kakel's: "admin" or "server". Admin says it holds an
	// admin key, in the vault.
	Role  string
	Admin bool
	// Fingerprint is this kakel's device key, SHA256:…, and KeysKept
	// how its keys are kept on disk, in words.
	Fingerprint, KeysKept string
	// Relay is the network's first relay; Reached says this kakel holds
	// its control socket on one relay or more now.
	Relay   string
	Reached bool
	// Hub is the hub this kakel runs, nil for none; HubPlan, out of a
	// network, what making one with the hub here would take.
	Hub     *NetHubHere
	HubPlan *NetHubPlan
	// HubElse is the hub another computer runs, NewHub this one becoming
	// it, Sheet the recovery sheet to put on paper, shown with Code, HubAsk
	// the new hub that waits for a yes here, and HubNo the one last turned
	// down.
	HubElse       *NetHubElse
	NewHub        *NetNewHub
	Sheet         *NetSheet
	HubAsk, HubNo *NetHubAsk
	// Split is how the network went two ways, nil while it is one.
	Split *NetSplit
	// Relays are the relays the roster lists, in its order: home first.
	// The Sharing pane lists them as your kakels' only, never for links
	// (#360).
	Relays []NetRelay
	// Roster is the roster's version, which the end-to-end tests read.
	Roster  uint64
	Devices []NetDevice
	// Code is a recovery code to show once, until NetworkCodeSaved: on Sheet.
	Code string
	// SheetAge is how the sheet on paper and the last backup file stand.
	SheetAge NetSheetAge
	// Steps is Create a network, step by step, while it is open, and StepsWait
	// the name of a network that was being created when kakel closed.
	Steps     *NetSteps
	StepsWait string
	// Recover is Recover a network, out of a network.
	Recover NetRecover
	// Invite is the invite open, while one is.
	Invite NetInvite
	// Busy says what is being done now, as "Creating the network…".
	Busy string
	// Problem says what went wrong with the last form, and Form which
	// form it was: "create", "join", "recover" or "relay". Problems
	// counts them, so the same problem twice is shown twice.
	Problem, Form string
	Problems      uint64
	// RelaysAdded counts the relays added from Add a relay, so the form
	// closes and empties each time one is.
	RelaysAdded uint64
	// JoinInvite is an invite a link brought, to fill the Join form
	// with; JoinFills counts them, so the same link twice fills it twice.
	JoinInvite string
	JoinFills  uint64
	// Away names what your kakels meet at while none of it can be reached,
	// as "the hub" or "the hub or the relay": who is online isn't known
	// then. It is "" while one is reached, as long as none was tried, and
	// where one answers and turns this kakel away.
	Away string
	// Sync says how this kakel's copy of the network stands against the
	// relay's, in words, as "Synced" or "2 changes waiting: the relay
	// can't be reached", "" while it is in no network; SyncTone is its
	// tone: "synced", "busy", "waiting", "away" or "problem".
	Sync, SyncTone string
	// Ports are the ports the other kakels offer, and Offers those this
	// kakel offers them.
	Ports  []NetPort
	Offers []netmember.Port
	// ForkWait names the relays a recovery, a roster version signed
	// with the recovery code, has waited on for an hour or more, as
	// they can't be read: one of them may hold what rules it out. Empty
	// while none waits that long.
	ForkWait []string
	// Shares says this kakel shares machines with the others: it is in
	// the network as an admin (#353).
	Shares bool
	// LAN is how this kakel stands on the LAN: whether the network it
	// is on is home, and where it listens for your kakels there.
	LAN NetLAN
	// Serving says Everything is on here: only then do the others reach
	// the ports this kakel offers.
	Serving bool
	// Shown are the machines the other kakels show, each listed under
	// its kakel's card, and Showing this kakel's own machines it shows
	// to them (#354).
	Shown   []NetShown
	Showing []machines.ID
	// Left are the machines removed kakels left, listed grey, for an
	// admin kakel to delete or take over.
	Left []NetLeft
	// Keys are the public keys put on the shared machines, and how each
	// machine stands (#356).
	Keys NetKeys
	// Phones are the phones in the network, and PhoneAdd is Add a phone
	// while it is open.
	Phones   []NetPhone
	PhoneAdd *NetPhoneAdd
	// PhoneMap is where phones reach the kakels' ports, and OfferSSH how
	// Offer this computer's SSH stands.
	PhoneMap NetPhoneMap
	OfferSSH NetOfferSSH
}

// NetRelay is one relay of the network, as this kakel stands with it.
type NetRelay struct {
	// Address is where it listens, as host:port, and Fingerprint its
	// certificate's, SHA256:….
	Address, Fingerprint string
	// Reached says this kakel holds its control socket on it now.
	Reached bool
	// Sync says how the copy held stands against this relay's, in
	// words, and SyncTone its tone, as NetworkState's.
	Sync, SyncTone string
	// Waiting counts the records with edits not sent to it yet.
	Waiting int
	// Name is what the relay is called, as "picard".
	Name string
	// WireGuard is how its WireGuard stands for phones: NetWGIn,
	// NetWGWaits, or "" when it runs none, as far as is known. UDP is the
	// port it listens on.
	WireGuard string
	UDP       int
	// Where is where it is, for a person: its Address, or for a hub with
	// a made-up one its public host and UDP port (network.Relay.Where).
	// Called is how a kakel's card names it as the way a kakel is
	// reached: its Address, or a hub's public name (relayCalled).
	Where, Called string
	// Hub is how it stands for your kakels over UDP: NetHubIn,
	// NetHubWaits, or "" when it runs no hub, as far as is known. HubUDP
	// is its port, and HubTCP says kakels reach it over TCP too.
	Hub    string
	HubUDP int
	HubTCP bool
	// Lost says why its hub can't be reached now, in words; "" while it
	// can, or before it was tried.
	Lost string
	// At is the hub's address given by hand, "" for none; Trying says it
	// is being tried now.
	At     string
	Trying bool
}

// NetDevice is one kakel in the network.
type NetDevice struct {
	ID, Name, Role, Fingerprint string
	This, Online                bool
	// Machine is its ID among the machines, "" for this kakel.
	Machine machines.ID
	// Seen is when it was last seen online, zero when never.
	Seen time.Time
	// Path is how this kakel is connected to it: "relay" through the
	// network relay at Via, "direct" straight to its LAN address Via,
	// and "" while it is not connected. RTT is the round trip last
	// pinged on that path, zero before the first.
	Path, Via string
	RTT       time.Duration
	// LetIn says the roster lets it in to this kakel: Everything, while
	// that is on. A server kakel is not let in.
	LetIn bool
	// ForwardAgent says a window on it carries this kakel's SSH agent
	// there (#356).
	ForwardAgent bool
}

// NetInvite is an invite open.
type NetInvite struct {
	// Link is the kakel://network link to hand the other kakel.
	Link string
	// Role is the role it lets a kakel in as.
	Role    string
	Expires time.Time
}

// netHere is the program's hold on its network.
type netHere struct {
	// mu is held by the goroutine running a step or a sync, so they run one
	// at a time; the program's own goroutine never takes it. A relay that
	// stalls doesn't keep it from the others (netmember.Turns).
	mu netmember.Turns
	// syncing holds a *sync.Mutex for each relay, by address: one sync with
	// it at a time waits for mu, however much it says has changed.
	syncing sync.Map
	// m is the network, nil when this kakel is in none. The fields
	// after it are what the program's goroutine knows of it, posted by
	// the steps.
	m      *netmember.Member
	info   netmember.Info
	roster *network.Roster
	names  map[string]string
	// heard, when set, changes the names as they come, so a test can keep
	// one from being known.
	heard func(names map[string]string) map[string]string
	// online is who is online on any relay, and reached whether this
	// kakel holds its control socket on one relay or more.
	online  map[string]bool
	reached bool
	keysHow string
	// unread and unreadKeyring are NetworkState's. While unread isn't "", m is
	// nil, and no network is made, joined or recovered (netUnread).
	unread        string
	unreadKeyring bool
	// kept and keptKeyring are NetworkState's, and keptAgain tries once more to go
	// on with the recovery (recoverGoOn).
	kept        string
	keptKeyring bool
	keptAgain   *time.Timer
	// keptSaid is what was last said about it in a notice.
	keptSaid string
	// keptStuck says that kakel doesn't go on with it by itself.
	keptStuck bool
	// print is this kakel's device key as shown, taken with info: while the
	// keys are replaced, the member's own may not be read here.
	print    string
	stop     context.CancelFunc
	invite   *netmember.Invited
	inviteMu context.CancelFunc
	code     string
	// codeKept is the last code its user said is on paper: a sync that ran
	// meanwhile may hand it over once more.
	codeKept string
	busy     string
	// leaving says that what this kakel kept of a network it let go of is
	// being removed, and whenOut is what the user asked for since (netForget).
	leaving bool
	whenOut func()
	// hubTrying is the relay whose hub is tried at an address given by
	// hand now, "" for none.
	hubTrying string
	problem   string
	form      string
	problems  uint64
	// joinInvite, joinFills and relaysAdded are NetworkState's.
	joinInvite  string
	joinFills   uint64
	relaysAdded uint64
	// door hands the streams of the kakels reaching this one to
	// Everything, way is Everything's way in for them while it is on,
	// and seen is when each kakel was last seen online.
	door relay.NetDoor
	way  *serve.Way
	// phoneNames are the phones' records, by phone ID, as last read;
	// adding is Add a phone while it is open, and phoneAdds counts the
	// times it opened.
	phoneNames map[string]netmember.PhoneBody
	adding     *phoneAdding
	phoneAdds  uint64
	// phoneMap is the hold on the phone addresses, and sshTrying says this
	// computer's SSH is being looked for, to offer it.
	phoneMap  phoneMapHere
	sshTrying bool
	// phoneFor is what Add a phone made for a phone not added yet, or not
	// added at all.
	phoneFor phoneForHere
	// phonesStarted are the phones whose adding was started and not
	// finished, phoneMaking the one being added now, sweeping says
	// phoneSweep is cleaning up after the others, and sweepFailed counts
	// the times it failed in a row.
	phonesStarted []netmember.AddingPhone
	phoneMaking   string
	// phoneList is what the list of phones holds besides.
	phoneList   phoneListHere
	sweeping    bool
	sweepFailed int
	// phones are the phones' streams this kakel carries, and whether
	// Everything takes them: on while way is.
	phones phoneStreams
	seen   map[string]time.Time
	// seenErr is the last failure to write seen.json, logged once.
	seenErr string
	// serveWhenIn says kakel -serve waits to be approved, to serve its
	// network then.
	serveWhenIn bool
	// cur is m once it is approved, for serve's goroutines to read.
	cur atomic.Pointer[netmember.Member]
	// waiting counts the records with edits not sent to every relay yet.
	waiting int
	// relays are how this kakel stands with each relay of the roster,
	// and stays the control sockets it keeps on them, by address; ctx
	// is the network's, which the stays run under.
	relays map[string]*netRelayHere
	stays  map[string]*netStayHere
	ctx    context.Context
	// on is which relays the control socket is open on now, by address,
	// for the dials made off the program's goroutine; via is the relay
	// each kakel was last reached through, by device ID.
	on  atomic.Pointer[map[string]bool]
	via sync.Map
	// fork is the recovery that waited an hour on relays that can't be
	// read, as the last sync found, and forkOK says one does.
	fork   netmember.ForkWait
	forkOK bool
	// lan is this kakel's way in on the LAN, and how the kakels
	// connected to were reached.
	lan netLAN
	// ports are the ports this kakel offers, and those of the others it
	// has on.
	ports portsHere
	// keys are the keys put on the shared machines, and the agent
	// socket (#356).
	keys netKeysHere
	// lend is how this kakel lends its keys, borrow the keys the others
	// lend it, and carry the keys carried into its vault (#357).
	lend   lendHere
	borrow borrowHere
	carry  carryHere
	// hubAsk is the new hub that waits for a yes, hubNo the one last
	// turned down, and hubAsked the questions asked in a dialog already
	// (netmember.HubAsk.Key), and when they were answered, zero until then.
	// sheet is what is shown with code besides, sheetAge how the sheet on paper
	// stands, sheetUnknown since when kakel hasn't known what it says, zero when
	// it does, recover Recover a network, and tell has the old hubs told at once.
	hubAsk, hubNo *netmember.HubAsk
	hubAsked      map[string]time.Time
	sheet         *newSheet
	sheetAge      NetSheetAge
	sheetUnknown  time.Time
	recover       recoverHere
	tell          chan struct{}
	// split is the other side of a network that went two ways, and
	// splitSaid the Key of the one last said in a notice.
	split     *netmember.SplitSide
	splitSaid string
	// news counts the notices of the network's changes (tellNews). gone is what kakels and phones
	// were called, by ID, also once they are gone.
	news newsCount
	gone map[string]string
	// unnamed waits for the names of kakels (onceNamed), and called is what they were called as that was last
	// taken up (namesHeard).
	unnamed []*namesWaited
	called  map[string]string
	// told is the hash of the last version whose news are noted as told (newsTold), toldErr why that couldn't be
	// noted, logged once, and ending says kakel ends, so a notice is seen by nobody.
	told    []byte
	toldErr string
	ending  bool
	// heardLast is closed once the last rosters another kakel handed over are
	// taken (netHeardNext), and heardMu guards it.
	heardMu   sync.Mutex
	heardLast chan struct{}
}

// netRelayHere is how this kakel stands with one relay: whether its
// control socket is open there, who is online there, and how the last
// sync with it went. synced says it went through, problem why it did
// not, stale the old copies the relay offered then, refused, waiting
// counts the records with edits not sent to it yet, and aside those it
// won't take, which the others went past.
type netRelayHere struct {
	reached bool
	// down says that it isn't reached though it was tried.
	down    bool
	online  map[string]bool
	synced  bool
	waiting int
	aside   int
	problem string
	stale   string
	// asideSet says the next try of what it won't take is set
	// (netAsideAgain).
	asideSet bool
	// failed counts the syncs that failed in a row, and again says that
	// the next try is set (netSyncAgain).
	failed int
	again  bool
	// wireGuard is the relay's WireGuard key and port, as it said when
	// its control socket opened, empty when it runs none.
	wireGuard relay.WireGuardInfo
	// noWireGuard says the relay answered that it runs none; until it
	// answers, nobody here knows.
	noWireGuard bool
	// lost is why its control socket was lost last, "" once it opened.
	// refused says the relay answered, and turned this kakel's key away.
	lost    string
	refused bool
	// reachedAt is when it was last reached, zero before the first time.
	reachedAt time.Time
}

// errNotInNetwork says this kakel reaches no kakel by the network.
var errNotInNetwork = errors.New("this kakel is in no network, or is not approved in it yet")

// networkRoot is where networks are kept: conf.Private(), or where a
// test says.
func (a *app) networkRoot() (string, error) {
	if a.networkAt != "" {
		return a.networkAt, nil
	}
	return conf.Private()
}

// deviceName is what this kakel is called in a network: the computer's
// name, or KAKEL_DEVICE_NAME, for the end-to-end tests, whose kakels all
// run on one computer. A portable copy, which keeps its files beside
// the program, says so after the name: it joins as a kakel of its own
// beside the one installed on the same computer, and the two cards
// must tell apart (#360).
func deviceName() string {
	if n := strings.TrimSpace(os.Getenv("KAKEL_DEVICE_NAME")); n != "" {
		return n
	}
	name := "kakel"
	if n, err := os.Hostname(); err == nil && strings.TrimSpace(n) != "" {
		name = strings.TrimSpace(n)
	}
	if own, _, err := conf.CarriesItsOwn(); err == nil && own {
		name += " (portable)"
	}
	return name
}

// handleNetwork carries out an intent about the network, and reports
// whether it was one.
func (a *app) handleNetwork(in any) bool {
	if a.handleNetworkKeys(in) {
		a.showNetwork()
		return true
	}
	if a.handleNetworkRemove(in) {
		a.showNetwork()
		return true
	}
	if a.handleNetworkLend(in) {
		a.showNetwork()
		return true
	}
	if a.handleNetworkPhones(in) || a.handleNetworkAddrs(in) || a.handleNetworkHub(in) || a.handleNewHub(in) || a.handleNetSheet(in) || a.handleRecover(in) || a.handleNetworkSteps(in) {
		a.showNetwork()
		return true
	}
	switch in := in.(type) {
	case NetworkCreate:
		a.networkCreate(in)
	case NetworkJoin:
		a.networkJoin(in.Invite)
	case NetworkOpenAgain:
		a.networkOpenAgain()
	case NetworkSetAside:
		a.networkSetAside()
	case NetworkJoinAsk:
		a.networkJoinAsk(in.Invite)
	case NetworkInvite:
		a.stepsPast()
		a.networkInvite(network.Role(in.Role))
	case NetworkInviteClose:
		a.networkCloseInvite()
	case NetworkHome:
		a.netLANHome(in.On)
	case NetworkCopy:
		a.networkCopy(in.What)
	case NetworkCodeSaved:
		a.sheetKept()
	case NetworkCancelJoin:
		a.networkCancelJoin()
	case NetworkTakeFork:
		a.networkTakeFork()
	case NetworkRelayAdd:
		a.networkRelayAdd(in)
	case NetworkRelayRemove:
		a.networkRelayRemove(in.Relay)
	case NetworkPort:
		a.netPort(portKey{in.Kakel, in.Name}, in.On)
	case NetworkPortAtStart:
		a.netPortAtStart(portKey{in.Kakel, in.Name}, in.AtStart)
	case NetworkOffer:
		a.netOffer(in.Ports)
	case NetworkOfferRefused:
		log.Printf("network: couldn't offer the port: %s", in.Why)
	case OpenKakel:
		if err := a.openKakel(in.Device); err != nil {
			a.failed("Couldn't open a window on that kakel", err.Error())
		}
	default:
		return false
	}
	a.showNetwork()
	return true
}

// netStep runs step off the program's goroutine, one step at a time,
// and then done, with step's error, on the program's goroutine. The user
// waits for it, so it goes before the syncs (netmember.Turns.DoNow).
func (a *app) netStep(step func(ctx context.Context) error, done func(err error)) {
	ctx := a.ctx
	go func() {
		err := a.net.mu.DoNow(ctx, step)
		a.events <- func() {
			done(err)
			a.showNetwork()
		}
	}()
}

// netProblem says what went wrong with a form, on the form.
func (a *app) netProblem(form string, err error) {
	a.net.busy = ""
	if err == nil {
		a.net.problem, a.net.form = "", ""
		return
	}
	msg := err.Error()
	if msg != "" {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
		if !strings.HasSuffix(msg, ".") {
			msg += "."
		}
	}
	a.net.problem, a.net.form = msg, form
	a.net.problems++
	log.Printf("network: %s: %s", form, msg)
}

// loadNetwork opens the network this kakel is in, if any, and starts
// keeping in touch with it.
func (a *app) loadNetwork() {
	root, err := a.networkRoot()
	if err != nil {
		log.Printf("network: no private folder: %v", err)
		return
	}
	m, aside, err := findNetwork(root)
	if err != nil {
		a.netCantOpen(err)
		a.failed("Couldn't open your network", reason(err)+" "+openWords)
		a.showNetwork()
		return
	}
	a.netFound(root, m)
	a.netAsideSaid(aside)
}

// netFound takes m as what there is of networks under root, nil for none.
func (a *app) netFound(root string, m *netmember.Member) {
	a.net.unread, a.net.unreadKeyring = "", false
	a.stepsLoad(m)
	if m != nil {
		a.netTakes(m)
		a.newsMissed()
	} else if !a.opts.serve.on && netmember.Rescuing(root) {
		a.recoverGoOn(root)
	}
	a.showNetwork()
}

// netCantOpen notes that a network is kept here, and why it can't be read: until it
// is, this kakel acts as in none, and makes, joins and recovers none.
func (a *app) netCantOpen(err error) {
	_, a.net.unreadKeyring = errors.AsType[*keyseal.KeyringError](err)
	a.net.unread = reason(err)
}

// netUnread refuses a change that needs this computer to be in no network, while
// it is in one that can't be read. what names the change, for the notice.
func (a *app) netUnread(what string) bool {
	if a.net.unread == "" {
		return false
	}
	a.failed(what, "This computer is in a network that kakel can't read now. "+openWords)
	return true
}

// netNone looks whether there is a network here, on disk: nil only when there is
// none, and no recovery that was signed either. One that can't be read is an error,
// and noted.
func (a *app) netNone() error {
	root, err := a.networkRoot()
	if err != nil {
		return err
	}
	m, aside, err := findNetwork(root)
	a.netAsideSaid(aside)
	if err != nil {
		a.netCantOpen(err)
		return fmt.Errorf("this computer is in a network that kakel can't read now: %w", err)
	}
	if m != nil {
		return netmember.ErrInNetwork
	}
	return a.netKept()
}

// networkOpenAgain tries again to open the network that couldn't be read, or to
// go on with the recovery that waits.
func (a *app) networkOpenAgain() {
	if a.net.unread == "" && a.net.kept == "" || a.net.m != nil || a.net.recover.r != nil || a.net.busy != "" {
		return
	}
	root, err := a.networkRoot()
	if err != nil {
		a.netProblem("open", err)
		return
	}
	if a.net.unread == "" {
		// Asked by its user: what is still so is said again.
		a.net.keptSaid = ""
		a.netProblem(recoverForm, nil)
		a.recoverGoOn(root)
		return
	}
	a.netProblem("open", nil)
	a.net.busy = "Opening your network…"
	var m *netmember.Member
	var aside string
	a.netStep(func(context.Context) (err error) {
		m, aside, err = findNetwork(root)
		return err
	}, func(err error) {
		a.net.busy = ""
		if err != nil {
			log.Printf("network: %v", err)
			a.netCantOpen(err)
			a.netProblem("open", errors.New("your network still can't be opened"))
			return
		}
		a.netOpened(root, m)
		a.netAsideSaid(aside)
	})
}

// netOpened follows a look at the network that couldn't be read before: m is it,
// nil when there is none any more.
func (a *app) netOpened(root string, m *netmember.Member) {
	a.netProblem("open", nil)
	if m != nil {
		log.Printf("network: the network that couldn't be read is open")
	}
	a.netFound(root, m)
	if a.settings != nil && a.settings.ServeOn() && a.serving.server == nil {
		a.serveAgain()
	}
}

// netTake takes m as this kakel's network, and starts keeping in touch:
// waiting for approval, or holding the control socket.
func (a *app) netTake(m *netmember.Member) {
	a.netTakes(m)
	// What led here was said where it was done
	a.newsTold(a.net.roster)
}

// netTakes is netTake, with the news of m still to be told of (newsMissed).
func (a *app) netTakes(m *netmember.Member) {
	if a.steps.Made == "" && (a.steps.kept || a.steps.open) {
		// In a network by another way than the steps.
		a.stepsShut()
	}
	if a.net.stop != nil {
		a.net.stop()
	}
	a.net.m, a.net.info, a.net.keysHow, a.net.print = m, m.Told(), m.KeysHow.Words(), m.Fingerprint()
	a.net.cur.Store(nil)
	a.net.roster, _ = m.Roster()
	a.net.names, a.net.phoneMap = m.Names(), phoneMapHere{}
	a.net.phoneList = phoneListHere{}
	a.net.phoneList.seen, a.net.phoneList.moves = loadPhoneSeen(m, time.Now())
	a.phoneRecords(m)
	// What a page open now made is noted in its own network's folder.
	a.net.phoneFor = phoneForHere{}
	a.phoneDone()
	a.phoneNotes()
	a.phoneForRead(m)
	a.net.online = map[string]bool{}
	a.netBorrowOnline(nil)
	a.net.seen = netLoadSeen(m)
	a.net.waiting, a.net.reached = m.Waiting(), false
	a.net.relays, a.net.stays = map[string]*netRelayHere{}, nil
	a.net.on.Store(nil)
	a.net.via.Clear()
	a.net.fork, a.net.forkOK = netmember.ForkWait{}, false
	a.net.hubAsk, a.net.hubNo, a.net.hubAsked = nil, nil, nil
	a.net.split, a.net.splitSaid = nil, ""
	a.netLANStop()
	a.net.lan.kept, a.net.lan.nets, a.net.lan.declined, a.net.lan.problem = lanLoad(m.Dir), nil, false, ""
	if !(a.opts.serve.on && a.opts.serve.home) && a.net.lan.kept.dropFlagged() {
		// Started without -home: the networks only -home made home
		// are home no longer.
		log.Printf("network: started without -home: the networks -home marked as home are not home now")
		a.netLANKeep(m)
	}
	a.netHubAtFlag(m)
	a.net.lan.routes.clear()
	if a.net.lan.nudge == nil {
		a.net.lan.nudge = make(chan struct{}, 1)
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.net.stop, a.net.ctx = cancel, ctx
	if !m.Joined() {
		go a.netAwaitApproval(ctx, m)
		return
	}
	a.net.cur.Store(m)
	a.net.mu.OnLeft(func(addr string) {
		a.toLoop(func() { a.netLeftBehind(addr) })
	})
	// The phones' streams a new roster forbids end as it is kept: the sync
	// that brought it may go on for a minute. The rest follows in netKnows.
	m.Store.OnRoster(func() {
		// Off the roster, this kakel was removed (netRemoved), or is moving
		// to new keys, and its addresses with it.
		if _, in := m.Device(); in && a.net.cur.Load() == m {
			a.net.phones.follow(m.Info.Device, m.Roster)
		}
	})
	a.netPortsTake(m)
	a.netLendTake(m)
	a.netCarryTake(m)
	// A control socket on each relay; as the computer wakes or its
	// network changes, every relay is tried again at once.
	a.netStays(m)
	go watchWake(ctx, a.netWake)
	go a.netLANWatch(ctx, m)
	go a.netForkWatch(ctx, m)
	go a.netSeenWatch(ctx)
	go a.netHubWatch(ctx, m, hubWatchEvery, hubAskWait)
	go a.netHubAsks(ctx, m, hubAskSoon, hubAskOften)
	a.net.tell = make(chan struct{}, 1)
	go a.netTellWatch(ctx, m, a.net.tell)
	// What it knows before a relay answers: its own copy.
	go a.netLocal(m)
	a.netKakels()
	a.applyAllowed()
	a.netServe()
	a.hubTake(m)
	if a.net.serveWhenIn && a.serving.server == nil {
		// kakel -serve, approved now: it serves its network.
		a.net.serveWhenIn = false
		if err := a.serveNetworkOnly(); err != nil {
			a.stopWith = fmt.Errorf("kakel -serve: %w", err)
		}
	}
}

// netDrop lets go of the network: this kakel is in none any more.
func (a *app) netDrop() {
	if a.net.stop != nil {
		a.net.stop()
	}
	if a.net.inviteMu != nil {
		a.net.inviteMu()
	}
	a.phoneDone()
	a.net.phoneNames, a.net.phonesStarted, a.net.phoneMap = nil, nil, phoneMapHere{}
	a.net.phoneFor = phoneForHere{}
	a.net.phoneList = phoneListHere{}
	a.steps = stepsHere{seq: a.steps.seq}
	a.stepsKeep()
	_, wasHub := a.hubNamed(a.net.roster)
	wasHub = wasHub || a.hub.srv != nil
	a.hub.becoming, a.hub.handing, a.hub.starting = nil, false, false
	a.net.hubAsk, a.net.hubNo, a.net.hubAsked, a.net.sheet, a.net.tell = nil, nil, nil, nil, nil
	a.net.sheetAge, a.net.sheetUnknown = NetSheetAge{}, time.Time{}
	a.net.split, a.net.splitSaid = nil, ""
	a.net.m, a.net.roster, a.net.invite, a.net.stop, a.net.inviteMu = nil, nil, nil, nil, nil
	a.net.ctx, a.net.stays, a.net.relays = nil, nil, nil
	if wasHub {
		// Out of the network, its hub stops, and its folder is set
		// aside: a new network makes a hub of its own.
		a.hubClose()
		a.hubSetAside(a.net.info.Network)
	}
	a.net.on.Store(nil)
	a.net.info = netmember.Info{}
	a.net.cur.Store(nil)
	a.netPortsDrop()
	a.netLendDrop()
	a.net.carry.keys.Store(nil)
	a.net.carry.admins.Store(nil)
	a.netUnserve()
	a.net.lan.nets = nil
	a.netKakels()
	a.forgetNetWindows(nil)
	a.applyAllowed()
	a.netTakeShared(nil, sharedSnap{})
	a.agents.hosts = false
	a.agentsOffer()
	if err := a.stopListeningIfDone(); err != nil {
		log.Printf("agents: %v", err)
	}
	a.showShare()
}

// sleepFor waits d, or until ctx is done, and reports whether it waited.
func sleepFor(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// joinAskEvery is how often a kakel asks the relay about a join: whether
// somebody took its invite, and whether it was approved itself. A
// variable for the tests, which join some hundred and fifty times.
var joinAskEvery = 2 * time.Second

// netAwaitApproval asks the relay every joinAskEvery whether the kakel
// that made the invite approved this one.
func (a *app) netAwaitApproval(ctx context.Context, m *netmember.Member) {
	for sleepFor(ctx, joinAskEvery) {
		a.net.mu.Lock()
		ok, err := m.Approved(ctx)
		gaveUp := !ok && m.GaveUp(time.Now())
		if gaveUp {
			_ = m.Leave()
		}
		a.net.mu.Unlock()
		switch {
		case ok:
			a.events <- func() {
				if a.net.m != m {
					return
				}
				a.netsh.offer = "join"
				a.netTake(m)
				a.worked("This kakel is in "+netName(m.Told()), "The other kakels list it as "+m.Told().DeviceName+".", "")
				a.sayServedNetwork("kakel joined the network %s.\n", netName(m.Told()))
				a.showNetwork()
			}
			return
		case gaveUp:
			a.events <- func() {
				a.dropNetItems(append(vaultItems(m.Told()), m.Told().AdminItem)...)
				if a.net.m == m {
					a.netDrop()
					a.netProblem("join", errors.New("nobody approved this kakel within an hour of its invite running out. Ask for a new invite"))
					a.showNetwork()
				}
			}
			return
		case err != nil:
			log.Printf("network: waiting for approval: %v", err)
		}
	}
}

// netName is what a network is called, or words for one with no name
// known here.
func netName(i netmember.Info) string {
	if i.Name != "" {
		return i.Name
	}
	return "your network"
}

// netReached tells the program whether the relay at addr is reached,
// and who is online there when online is not nil.
func (a *app) netReached(m *netmember.Member, addr string, reached bool, online []string) {
	a.events <- func() {
		if a.net.m != m {
			return
		}
		rh := a.net.relays[addr]
		if rh == nil {
			// Off the roster by now.
			return
		}
		if reached || rh.reached {
			rh.reachedAt = time.Now()
		}
		rh.reached, rh.down = reached, !reached
		if !reached {
			delete(a.net.phoneList.heard, addr)
			// Synced again once the next sync goes through.
			rh.synced = false
		}
		if online != nil || !reached {
			rh.online = map[string]bool{}
			for _, id := range online {
				rh.online[id] = true
			}
		}
		a.netNoteOn()
		now := map[string]bool{}
		for _, h := range a.net.relays {
			for id, on := range h.online {
				now[id] = now[id] || on
			}
		}
		a.netSeen(now)
		was := a.net.online
		a.net.online = now
		a.agentsOnline(was, now)
		a.rejoinSeen(was, now)
		a.netBorrowOnline(now)
		a.showNetwork()
	}
}

// netNoteOn notes, on the program's goroutine, which relays the control
// socket is open on, for the dials made off it, and whether any is.
func (a *app) netNoteOn() {
	on := map[string]bool{}
	a.net.reached = false
	for addr, h := range a.net.relays {
		if h.reached {
			on[addr] = true
			a.net.reached = true
		}
	}
	a.net.on.Store(&on)
}

// netRefresh syncs this kakel's copy with the relay c reaches, or with
// every relay in the roster when c is nil, from the records' revision
// since (0 for everything), and tells the program what it now knows and
// what the sync did. It returns the records' revision to ask from next.
// A sync that brought a change asks the other relays for a full sync,
// so each is given what it lacks (netKick).
func (a *app) netRefresh(ctx context.Context, m *netmember.Member, c *relay.NetworkClient, since uint64) uint64 {
	if c == nil {
		rls, err := m.Relays()
		if err != nil {
			log.Printf("network: sync: %v", err)
			return since
		}
		// Each on its own, so one that stalls keeps none of the others
		// waiting for its end.
		var wg sync.WaitGroup
		for _, rl := range rls {
			wg.Go(func() {
				oc := m.ClientOf(rl)
				defer oc.Close()
				a.netRefresh(ctx, m, oc, 0)
			})
		}
		wg.Wait()
		return since
	}
	own, _ := a.net.syncing.LoadOrStore(c.Addr, &sync.Mutex{})
	own.(*sync.Mutex).Lock()
	defer own.(*sync.Mutex).Unlock()
	var before, r *network.Roster
	var rep netmember.SyncReport
	var names map[string]string
	var waiting int
	var fork netmember.ForkWait
	var forkOK, gone bool
	var left netmember.Leftovers
	var name string
	var nerr error
	next := since
	where := m.Current(network.Relay{Address: c.Addr, Pin: c.Pin}).Where()
	err := a.net.mu.Do(ctx, func(ctx context.Context) (err error) {
		before, _ = m.Roster()
		next, rep, err = m.SyncPart(ctx, c, since, func(ctx context.Context) {
			// A key push lost after its roster went is sent now.
			sent, err := m.MendKeysOn(ctx, c)
			if err != nil && ctx.Err() == nil {
				log.Printf("network: send the keys the relay at %s lacks: %v", where, err)
			} else if sent {
				log.Printf("network: sent the keys the relay at %s lacked", where)
			}
		})
		r, _ = m.Roster()
		names = m.Names()
		rep.Waiting = m.WaitingFor(c.Addr)
		rep.Aside, rep.AsideAgain = m.Aside(c.Addr)
		waiting = m.Waiting()
		fork, forkOK = m.WaitingFork()
		gone = m.Removed()
		left = m.TakeLeftovers()
		name, nerr = m.LearnName()
		return err
	})
	if nerr != nil {
		log.Printf("network: keep the network's name %q: %v", name, nerr)
	}
	changed := rep.Took > 0 || rep.Sent > 0 || len(rep.Lost) > 0 ||
		(r != nil && before != nil && !slices.Equal(r.Hash(), before.Hash()))
	if changed {
		a.netKick(c.Addr)
	}
	a.events <- func() {
		if a.net.m != m || gone {
			a.netDropLeftItems(left)
		}
		if a.net.m != m {
			return
		}
		a.net.waiting = waiting
		if gone {
			a.netRemoved(m)
			return
		}
		if a.net.info.Name == "" && name != "" {
			// A kakel that recovered with the code learns the name late.
			a.net.info.Name = name
			log.Printf("network: the network is called %s, as its other kakels say", name)
		}
		a.netSynced(c.Addr, rep, err)
		a.netForkWaits(fork, forkOK)
		a.netKnows(r, names)
		a.netLeftovers(m, left)
		if err == nil {
			a.phoneSweep()
		}
	}
	return next
}

// forkCheckEvery is how often a recovery waiting on relays that can't be
// read is tried again, with a full sync.
const forkCheckEvery = 5 * time.Minute

// netForkWatch tries a waiting recovery again every forkCheckEvery, with
// a full sync, until ctx ends: a recovery is seen only by a full sync,
// and the hour it waits is shown once it is up.
func (a *app) netForkWatch(ctx context.Context, m *netmember.Member) {
	for sleepFor(ctx, forkCheckEvery) {
		if !m.ForkWaits() {
			continue
		}
		a.netRefresh(ctx, m, nil, 0)
		// With the hub it drops dead, no sync goes through: it is tried by
		// itself, and taken after the hour.
		var took bool
		var r *network.Roster
		var names map[string]string
		if err := a.net.mu.Do(ctx, func(ctx context.Context) (err error) {
			took, err = m.SettleFork(ctx)
			r, _ = m.Roster()
			names = m.Names()
			return err
		}); err != nil && ctx.Err() == nil {
			log.Printf("network: the recovery that waits: %v", err)
		}
		if took {
			a.toLoop(func() {
				if a.net.m == m {
					a.net.fork, a.net.forkOK = netmember.ForkWait{}, false
					a.netKnows(r, names)
				}
			})
		}
	}
}

// netForkWaits takes, on the program's goroutine, whether a recovery has
// waited an hour on relays that can't be read. It is logged once as it
// starts being offered.
func (a *app) netForkWaits(fork netmember.ForkWait, ok bool) {
	if ok && !a.net.forkOK {
		log.Printf("network: a recovery has waited since %s on the relay at %s, which can't be read; Settings › Network offers to take it anyway",
			fork.Since.Format("2006-01-02 15:04"), strings.Join(a.relaysWhere(fork.Relays), " and "))
	}
	a.net.fork, a.net.forkOK = fork, ok
}

// networkTakeFork takes the recovery waiting anyway, as the user clicked
// Take it anyway, and logs it to the Window Log.
func (a *app) networkTakeFork() {
	m := a.net.m
	if m == nil || !a.net.forkOK || a.net.busy != "" {
		return
	}
	a.net.busy = "Taking the recovery…"
	var without []string
	var r *network.Roster
	var names map[string]string
	a.netStep(func(ctx context.Context) error {
		var err error
		without, err = m.TakeFork(ctx)
		r, _ = m.Roster()
		names = m.Names()
		return err
	}, func(err error) {
		a.net.busy = ""
		if a.net.m != m {
			return
		}
		if err != nil {
			log.Printf("network: take the recovery anyway: %v", err)
			a.failed("Couldn't take the recovery", err.Error())
			return
		}
		if len(without) == 0 {
			log.Printf("network: took the recovery, as asked in Settings › Network, checked against every relay")
		} else {
			log.Printf("network: took the recovery anyway, as asked in Settings › Network, without checking it against the relay at %s",
				strings.Join(a.relaysWhere(without), " and "))
		}
		a.net.fork, a.net.forkOK = netmember.ForkWait{}, false
		a.netKnows(r, names)
	})
}

// netLocal tells the program what this kakel's own copy holds, before
// the relay answers.
func (a *app) netLocal(m *netmember.Member) {
	a.net.mu.Lock()
	r, _ := m.Roster()
	names := m.Names()
	waiting := m.Waiting()
	gone := m.Removed()
	a.net.mu.Unlock()
	a.events <- func() {
		if a.net.m != m {
			return
		}
		if gone {
			a.netRemoved(m)
			return
		}
		a.net.waiting = waiting
		a.netKnows(r, names)
	}
}

// netMendWithin is how long netMend gives a relay to answer: it
// answered a moment ago.
const netMendWithin = 10 * time.Second

// netMendWorth reports whether the control socket on a relay failing
// with err is worth giving the relay the roster back for: the relay
// answered, and turned this kakel away. One that couldn't be reached at
// all has lost nothing that a dial now would find.
func netMendWorth(err error) bool {
	if err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return false
	}
	return true
}

// netMend gives the relay rl, which this kakel can't open its control
// socket on, the roster back, when it lost it: a relay that lost its
// roster knows no kakel, so it lets this one in only once it holds the
// roster again. why is how the socket failed: only a relay that
// answered and turned this kakel away is mended (netMendWorth).
func (a *app) netMend(ctx context.Context, m *netmember.Member, rl network.Relay, why error) {
	if !netMendWorth(why) {
		return
	}
	c := m.ClientOf(rl)
	defer c.Close()
	var gave bool
	var waiting int
	err := a.net.mu.Do(ctx, func(ctx context.Context) error {
		err := netmember.Part(ctx, netMendWithin, c.Addr, func(ctx context.Context) error {
			did, err := m.MendOn(ctx, c)
			gave = gave || did
			return err
		})
		waiting = m.Waiting()
		return err
	})
	switch {
	case gave:
		log.Printf("network: the relay at %s had lost the roster; this kakel gave it its copy", rl.Where())
	case errors.Is(err, relay.ErrNetRefused):
		// It answered, and said no: worth reading. A relay that isn't
		// there says so in the line before.
		log.Printf("network: give the relay at %s the roster: %v", rl.Where(), err)
	}
	a.events <- func() {
		if a.net.m != m {
			return
		}
		a.net.waiting = waiting
		a.showNetwork()
	}
}

// netSynced takes what a sync did, on the program's goroutine. The
// edits that lost and what was mended go to the Window Log; a relay
// offering an old record, or holding one back, is logged and said in a
// toast too, once for each set of records it does so with.
func (a *app) netSynced(addr string, rep netmember.SyncReport, err error) {
	for _, line := range rep.Lost {
		log.Printf("network: %s", line)
	}
	for _, line := range slices.Concat(rep.Mended, rep.Problems) {
		log.Printf("network: %s", line)
	}
	if rep.RosterRefilled && rep.Refilled == 0 {
		// As each version signed is given to one relay first.
		log.Printf("network: the relay at %s lacked the newest version of the network; this kakel gave it", rep.Where)
	} else if rep.Refilled > 0 {
		log.Printf("network: the relay at %s had lost what it held; this kakel gave it its copy (%d records)", rep.Where, rep.Refilled)
	}
	for _, line := range rep.Stale {
		log.Printf("network: %s", line)
	}
	rh := a.net.relays[addr]
	if rh == nil {
		// Off the roster by now.
		return
	}
	stale := strings.Join(rep.Stale, "\n")
	if stale != "" && stale != rh.stale {
		a.post(Notice{Title: "The relay is behind", Body: stale, Kind: NoticeFailed, Key: "network-stale-" + addr})
	}
	rh.stale = stale
	rh.waiting, rh.aside = rep.Waiting, rep.Aside
	rh.synced = err == nil
	rh.problem = ""
	if err != nil && !errors.Is(err, context.Canceled) {
		rh.problem = err.Error()
		log.Printf("network: sync with the relay at %s: %v", a.relayWhere(addr), err)
		a.netSyncAgain(addr, rh)
	}
	if err == nil {
		rh.failed = 0
		if rep.Aside > 0 {
			a.netAsideAgain(addr, rh, rep.AsideAgain)
		}
	}
}

// netSyncWaits are the pauses before a sync that failed is tried again,
// after each failure in a row.
var netSyncWaits = []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute}

// netSyncAgain has the relay at addr, which rh is about, synced in full
// again after a while, as a sync with it failed. A relay refuses a kakel
// that asks too much at once, and keeps its control socket open: nothing
// else would ask it again until the next change. One out of reach is
// synced as its socket opens.
func (a *app) netSyncAgain(addr string, rh *netRelayHere) {
	if rh.again {
		return
	}
	rh.again = true
	wait := netSyncWaits[min(rh.failed, len(netSyncWaits)-1)]
	rh.failed++
	time.AfterFunc(wait, func() {
		a.toLoop(func() {
			rh.again = false
			st := a.net.stays[addr]
			if st == nil || a.net.relays[addr] != rh || !rh.reached || rh.synced {
				return
			}
			select {
			case st.kick <- struct{}{}:
			default:
			}
		})
	})
}

// asideLeast is the shortest wait of netAsideAgain.
var asideLeast = time.Minute

// netAsideAgain has the relay at addr, which rh is about, synced in full
// at when, as records it won't take are tried again then: nothing else
// would ask it until the next change. It is for after a sync that worked: one
// that failed is tried again by netSyncAgain, with its longer and longer
// waits, and the records that are due go with it.
func (a *app) netAsideAgain(addr string, rh *netRelayHere, when time.Time) {
	if rh.asideSet {
		return
	}
	rh.asideSet = true
	// A little after, so they are due by then.
	time.AfterFunc(max(when.Sub(netmember.Now())+time.Second, asideLeast), func() {
		a.toLoop(func() {
			rh.asideSet = false
			st := a.net.stays[addr]
			if st == nil || a.net.relays[addr] != rh || !rh.reached || !rh.synced || rh.aside == 0 {
				// Out of reach, it is synced as its socket opens; failing,
				// as netSyncAgain says.
				return
			}
			select {
			case st.kick <- struct{}{}:
			default:
			}
		})
	})
}

// netLeftBehind has the relay at addr synced in full after a while: a step
// or a sync was cut off in what it did there, and gave up.
func (a *app) netLeftBehind(addr string) {
	if rh := a.net.relays[addr]; rh != nil {
		rh.synced = false
		a.netSyncAgain(addr, rh)
	}
}

// netSynced1 reports whether a sync with one relay or more went through
// since its control socket opened.
func (a *app) netSynced1() bool {
	for _, h := range a.net.relays {
		if h.reached && h.synced {
			return true
		}
	}
	return false
}

// netSyncWords says how this kakel's copy stands against its relays', in
// words, as the foot of the Machines pane and Settings › Network show
// it, and its tone. With one relay reached or more, it says how the
// copy stands with those; with none, what waits for them.
func (a *app) netSyncWords() (string, string) {
	reached, synced, waiting, aside, problem, stale := false, true, 0, 0, "", ""
	refused := false
	for _, h := range a.net.relays {
		if !h.reached {
			refused = refused || h.refused
			continue
		}
		reached = true
		synced = synced && h.synced
		waiting, aside = max(waiting, h.waiting), max(aside, h.aside)
		if problem == "" {
			problem = h.problem
		}
		if stale == "" {
			stale = h.stale
		}
	}
	if !reached && refused {
		// It answers, so this kakel was removed, or never let in, and the
		// relay has no proof to show for it.
		return "The relay refuses this kakel: leave the network, and join with a new invite", "problem"
	}
	if !reached {
		return syncWords(a.meetWords("and"), false, false, a.net.waiting, 0, "", "")
	}
	return syncWords("", true, synced, waiting, aside, problem, stale)
}

// meetWords names what the network's kakels meet at: "the hub", "the
// relays", or where it has both, joined with join, "the hub and the relay".
func (a *app) meetWords(join string) string {
	hubs, relays := 0, 0
	if r := a.net.roster; r != nil {
		for _, rl := range r.Relays {
			if rl.Hub != nil {
				hubs++
			} else {
				relays++
			}
		}
	}
	var out []string
	for _, k := range []struct {
		n        int
		one, all string
	}{{hubs, "the hub", "the hubs"}, {relays, "the relay", "the relays"}} {
		switch {
		case k.n == 1:
			out = append(out, k.one)
		case k.n > 1:
			out = append(out, k.all)
		}
	}
	if len(out) == 0 {
		return "the hub"
	}
	return strings.Join(out, " "+join+" ")
}

// netAway is NetworkState.Away.
func (a *app) netAway() string {
	if len(a.net.relays) == 0 {
		return ""
	}
	for _, h := range a.net.relays {
		if h.reached || h.refused || !h.down {
			return ""
		}
	}
	return a.meetWords("or")
}

// syncWords says the network's sync state in words, as the foot of the
// Machines pane shows it, and its tone: "synced", "busy", "waiting",
// "away" or "problem". what names the hubs and relays it is about, for
// when they aren't reached (meetWords).
func syncWords(what string, reached, synced bool, waiting, aside int, problem, stale string) (string, string) {
	changes := fmt.Sprintf("%d changes waiting", waiting)
	if waiting == 1 {
		changes = "1 change waiting"
	}
	switch {
	case !reached && waiting > 0:
		return changes + ": " + what + " can't be reached", "waiting"
	case !reached:
		return capital(what) + " can't be reached: working from this kakel's copy", "away"
	case stale != "":
		return "Refused an old copy the relay offered: see the Window Log", "problem"
	case waiting > 0 && problem != "":
		return changes + ": the relay didn't take them, see the Window Log", "waiting"
	case waiting > 0:
		return "Sending " + changes[:strings.Index(changes, " waiting")] + "…", "busy"
	case problem != "":
		return "Not synced: see the Window Log", "problem"
	case !synced:
		return "Syncing…", "busy"
	case aside == 1:
		return "The relay didn't take 1 change: see the Window Log", "problem"
	case aside > 1:
		return fmt.Sprintf("The relay didn't take %d changes: see the Window Log", aside), "problem"
	}
	return "Synced", "synced"
}

// networkCreate makes a network, once the form checks: the admin key
// goes in the vault first, made if missing, and comes out again when
// the relay refuses.
func (a *app) networkCreate(in NetworkCreate) {
	if a.whenOut(func() { a.networkCreate(in) }) {
		return
	}
	if a.netUnread("Couldn't create a network") {
		return
	}
	if a.net.m != nil {
		a.netProblem("create", netmember.ErrInNetwork)
		return
	}
	if a.net.busy != "" {
		// Enter in a field comes here too, its button disabled or not.
		return
	}
	if err := a.netKept(); err != nil {
		a.netProblem("create", err)
		return
	}
	var door []byte
	var lan, at []string
	var rl network.Relay
	var err error
	if in.Here {
		if strings.TrimSpace(in.Name) == "" {
			a.netProblem("create", errors.New("give the network a name, as Home"))
			return
		}
		a.networkCreateHere(in)
		return
	}
	var kakel *network.Device
	if relay.IsHubLine(in.Relay) {
		rl, kakel, door, lan, in.Claim, err = hubFromLine(in.Relay, in.Host)
	} else if IsClaimLine(in.Relay) {
		rl, door, lan, in.Claim, err = hubFromClaim(in.Relay, in.Host)
	} else {
		rl, err = relayFrom(in.Relay, in.Fingerprint)
	}
	if err == nil && strings.TrimSpace(in.Name) == "" {
		err = errors.New("give the network a name, as Home")
	}
	if err == nil && strings.TrimSpace(in.Claim) == "" {
		err = errors.New("copy the claim token the relay printed: a new relay takes its first network with it")
	}
	if err != nil {
		a.netProblem("create", err)
		return
	}
	if kakel != nil {
		a.netProblem("create", nil)
		a.askHubLine("Create the network on this hub?", "Create", *kakel, rl, func() {
			if a.net.m != nil {
				a.netProblem("create", netmember.ErrInNetwork)
				return
			}
			a.networkCreateOn(in, rl, kakel, door, lan, at, nil)
		}, func() { a.stepsCreated(nil, false) })
		return
	}
	a.networkCreateOn(in, rl, kakel, door, lan, at, nil)
}

// askHubLine asks whether the hub at rl, from a line pasted, is the
// user's, showing the device key of the kakel that runs it, kakel, which
// the server printed with its line: a line changed on its way, with
// another kakel's keys in it, shows another. Then runs on a yes, and not on
// anything else.
func (a *app) askHubLine(title, yes string, kakel network.Device, rl network.Relay, then, not func()) {
	if a.net.busy != "" {
		return
	}
	q := Ask{Title: title, Icon: "key-round",
		Text: "The kakel that runs this hub becomes one of yours, as a server. Check that the device key is the one the server printed " +
			"with the line.",
		Facts: []AskFact{{Label: "Hub", Name: rl.Where()},
			{Label: "Device key", Name: kakel.Fingerprint(), Note: "kakel -hub-claim on the server prints it again, with the line."}},
		Yes: yes}
	a.net.busy = "Waiting for your answer about the hub…"
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.toLoop(func() {
			a.net.busy = ""
			if err == nil && ans.Yes {
				then()
			} else {
				not()
			}
			a.showNetwork()
		})
	}()
}

// networkCreateHere makes the network with this kakel its hub: the hub
// starts, once the secrets are open, and the network is made on it with
// the claim token it holds in memory.
func (a *app) networkCreateHere(in NetworkCreate) {
	if err := a.hubPlanCheck(in.Host); err != nil {
		a.netProblem("create", err)
		return
	}
	if err := a.netNone(); err != nil {
		a.netProblem("create", err)
		return
	}
	a.hubKeep(func(k *hubKept) { k.Asleep = !in.Awake })
	a.networkCreateOn(in, network.Relay{}, nil, nil, nil, nil, func() (network.Relay, []byte, []string, []string, string, error) {
		return a.hubForCreate(in.Host)
	})
}

// hubPlanCheck says what is wrong with the public name typed for the hub
// here, before anything starts.
func (a *app) hubPlanCheck(host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return network.CheckHubHost(host)
}

// networkCreateOn makes the network on the relay rl, or, with here set,
// on the hub it starts once the secrets are open.
func (a *app) networkCreateOn(in NetworkCreate, rl network.Relay, kakel *network.Device, door []byte, lan, at []string,
	here func() (network.Relay, []byte, []string, []string, string, error)) {
	root, err := a.networkRoot()
	if err != nil {
		a.netProblem("create", err)
		return
	}
	name := strings.TrimSpace(in.Name)
	a.netProblem("create", nil)
	// failed is the end of one that was not made.
	failed := func(err error) {
		if taken, ok := errors.AsType[*hubPortTaken](err); ok && a.steps.Creating {
			// Taken since the steps looked: they offer another port here too.
			a.steps.portTaken = true
			err = portTakenWords(taken.port, a.steps.Draft)
		}
		a.netProblem("create", err)
		a.stepsCreated(nil, false)
		a.showNetwork()
	}
	a.createSecrets(in.Passphrase, failed, func(v *secrets.Vault) error {
		a.net.busy = ""
		if here != nil {
			var err error
			if rl, door, lan, at, in.Claim, err = here(); err != nil {
				failed(err)
				a.hubCreated(false)
				return nil
			}
		}
		admin, it, had, err := a.createAdmin(v, name)
		if err != nil {
			failed(err)
			if here != nil {
				a.hubCreated(false)
			}
			return nil
		}
		a.net.busy = "Creating the network " + name + "…"
		var m *netmember.Member
		var code network.RecoveryCode
		a.netStep(func(ctx context.Context) error {
			var err error
			m, code, err = netmember.Create(ctx, root, netmember.CreateRequest{Name: name, DeviceName: deviceName(),
				Relay: rl, Claim: strings.TrimSpace(in.Claim), Door: door, LAN: lan, Here: here != nil, At: at, HubKakel: kakel,
				Admin: admin, AdminItem: it.ID})
			return err
		}, func(err error) {
			a.netProblem("create", err)
			if here != nil {
				// The hub runs on once it took the network, though this
				// kakel lost its answer: it is the network's now.
				a.hubCreated(code != (network.RecoveryCode{}))
			}
			steps := a.steps.Creating
			if code != (network.RecoveryCode{}) {
				a.steps.AdminItem = ""
			}
			a.stepsCreated(m, code != (network.RecoveryCode{}))
			if code != (network.RecoveryCode{}) {
				// The relay took the network: the admin key stays, and
				// the code is shown even when this kakel lost its copy.
				a.net.code = code.String()
				a.net.sheet = &newSheet{first: true, facts: network.FactsOf(&network.Roster{Relays: []network.Relay{rl}, DoorKey: door}, name)}
			}
			if err != nil {
				if code == (network.RecoveryCode{}) && !had {
					// Made in this try, so no network knows it.
					a.createAdminGone(v, it)
				}
				if m == nil {
					return
				}
				// Kept, though the relay's answer was lost: this kakel
				// is in the network unless the relay never took it.
			}
			if !steps {
				// The steps have asked.
				a.netsh.offer = "create"
			}
			a.netTake(m)
		})
		return nil
	})
}

// createAdmin is the admin key for the network name about to be made, kept in v.
// The steps note which it is before any network hears of it. So where kakel was
// killed in the middle of Create, the next try finds the key, and uses it again:
// had says so. Nobody can tell then whether a network knows it already, so it is
// never removed.
func (a *app) createAdmin(v *secrets.Vault, name string) (admin ed25519.PrivateKey, it secrets.Item, had bool, err error) {
	it = secrets.Item{Name: "Network admin key: " + name, Kind: secrets.NetworkAdminKey,
		Notes: "Signs which kakels are in the network " + name + "."}
	s := &a.steps
	if s.Creating && s.AdminItem != "" {
		raw, err := v.Secret(s.AdminItem)
		if err == nil {
			admin, err = decodeAdmin(raw)
		}
		if err == nil {
			again := it
			again.ID = s.AdminItem
			if again, err = v.Put(again, raw); err == nil {
				log.Printf("network: the admin key of a Create that was cut short is used")
				return admin, again, true, nil
			}
		}
		log.Printf("network: the admin key of a Create that was cut short can't be used: %v", err)
	}
	if admin, err = netmember.NewAdminKey(); err != nil {
		return nil, it, false, err
	}
	if it, err = v.Put(it, encodeAdmin(admin)); err != nil {
		return nil, it, false, err
	}
	if s.Creating {
		s.AdminItem = it.ID
		a.stepsKeep()
	}
	return admin, it, false, nil
}

// createAdminGone takes the admin key it out of v, which no network knows.
func (a *app) createAdminGone(v *secrets.Vault, it secrets.Item) {
	if err := v.Remove(it.ID); err != nil {
		log.Printf("network: remove the admin key of a network that wasn't made: %v", err)
		return
	}
	if a.steps.AdminItem == it.ID {
		a.steps.AdminItem = ""
		a.stepsKeep()
	}
	a.showVault()
}

// relayFrom reads a relay's address and fingerprint as typed.
func relayFrom(addr, fingerprint string) (network.Relay, error) {
	addr = strings.TrimSpace(addr)
	if _, port, err := net.SplitHostPort(addr); err != nil || port == "" {
		return network.Relay{}, errors.New("write the relay's address with its port, as home.example.net:7443")
	}
	pin, err := relay.ParseFingerprint(strings.TrimSpace(fingerprint))
	if err != nil {
		return network.Relay{}, errors.New("copy the fingerprint the relay printed: SHA256: and 43 letters and digits")
	}
	return network.Relay{Address: addr, Pin: pin}, nil
}

// encodeAdmin and decodeAdmin write an admin key as the vault keeps it.
func encodeAdmin(k ed25519.PrivateKey) string {
	return "ed25519:" + base64.StdEncoding.EncodeToString(k.Seed())
}

func decodeAdmin(s string) (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, "ed25519:"))
	if err != nil || !strings.HasPrefix(s, "ed25519:") || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the network admin key in your secrets is damaged")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// networkJoin joins the network an invite is to, and then waits for
// approval. A laptop or desktop joins with an admin key of its own,
// made here and kept in the vault, and taken out again when the join
// fails or is cancelled.
func (a *app) networkJoin(invite string) {
	if a.whenOut(func() { a.networkJoin(invite) }) {
		return
	}
	if a.netUnread("Couldn't join a network") {
		return
	}
	if a.net.m != nil {
		a.netProblem("join", netmember.ErrInNetwork)
		return
	}
	if err := a.netKept(); err != nil {
		a.netProblem("join", err)
		return
	}
	a.stepsAside()
	invite = strings.TrimSpace(invite)
	if invite == "" {
		a.netProblem("join", errors.New("paste the invite: the kakel://network link the other kakel copied"))
		return
	}
	nl, inv, err := netmember.ReadInvite(invite, time.Now())
	if err != nil {
		a.netProblem("join", err)
		return
	}
	root, err := a.networkRoot()
	if err != nil {
		a.netProblem("join", err)
		return
	}
	a.netProblem("join", nil)
	join := func(req netmember.JoinRequest, failed func()) {
		a.net.busy = "Joining…"
		var m *netmember.Member
		a.netStep(func(ctx context.Context) error {
			var err error
			m, err = netmember.Join(ctx, root, req, time.Now())
			return err
		}, func(err error) {
			a.netProblem("join", err)
			if err != nil {
				failed()
				return
			}
			a.netTake(m)
		})
	}
	req := netmember.JoinRequest{Link: invite, DeviceName: deviceName()}
	if inv.Role != network.RoleAdmin {
		join(req, func() {})
		return
	}
	name := nl.Name
	if name == "" {
		name = "your network"
	}
	a.withSecrets("Couldn't join the network", func(v *secrets.Vault) error {
		admin, err := netmember.NewAdminKey()
		if err != nil {
			return err
		}
		it, err := v.Put(secrets.Item{Name: "Network admin key: " + name, Kind: secrets.NetworkAdminKey,
			Notes: "Signs which kakels are in the network " + name + "."}, encodeAdmin(admin))
		if err != nil {
			return err
		}
		vault, item, err := a.vaultKeyMake(v)
		if err != nil {
			return errors.Join(err, v.Remove(it.ID))
		}
		req.Admin, req.AdminItem = admin.Public().(ed25519.PublicKey), it.ID
		req.Vault, req.VaultItem = vault.PublicKey(), item
		join(req, func() {
			a.dropNetItems(it.ID, item)
			a.showVault()
		})
		return nil
	})
}

// networkJoinAsk fills the Join form with the invite a link brought,
// and asks whether to join the network it names, at its relay. Only a
// yes joins.
func (a *app) networkJoinAsk(invite string) {
	if a.netUnread("Couldn't join a network") {
		return
	}
	if a.net.m == nil {
		if err := a.netKept(); err != nil {
			a.failed("Couldn't join a network", reason(err))
			return
		}
	}
	a.net.joinInvite = strings.TrimSpace(invite)
	a.net.joinFills++
	if a.net.m != nil {
		a.netProblem("join", netmember.ErrInNetwork)
		return
	}
	nl, inv, err := netmember.ReadInvite(invite, time.Now())
	if err != nil {
		a.netProblem("join", err)
		return
	}
	a.netProblem("join", nil)
	name := cleanName(nl.Name, 40)
	if name == "" {
		name = "a network"
	}
	host := inv.Relays[0].Address
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if network.MadeUp(inv.Relays[0].Address) {
		host = network.RelayName(inv.Relays[0])
	}
	q := Ask{
		Title: fmt.Sprintf("Join the network %s at relay %s?", name, cleanName(host, 60)),
		Text: "A link asked kakel to join. Join only a network of your own: a kakel already in it " +
			"approves this one, and checks its device key first.",
		Facts: []AskFact{{Label: "Relay", Name: inv.Relays[0].Where(), Note: relay.Fingerprint(inv.Relays[0].Pin)},
			{Label: "Joins as", Name: roleWords(inv.Role)}},
		Yes: "Join", No: "Not now", Icon: "user-plus",
	}
	go func() {
		ans, err := a.ask(a.ctx, q)
		if err != nil || !ans.Yes {
			return
		}
		a.events <- func() {
			a.networkJoin(invite)
			a.showNetwork()
		}
	}()
}

// networkJoinPasted joins with an invite pasted into the launcher, as
// Join in Settings › Network does, and shows that page with the invite
// in its Join form, where the join's progress and any problem show.
func (a *app) networkJoinPasted(invite string) {
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	if a.net.m != nil {
		// Settings › Network shows the network then, with no Join form
		// to say it beside.
		a.failed("Couldn't join the network", "This kakel is in a network already")
		return
	}
	a.net.joinInvite = strings.TrimSpace(invite)
	a.net.joinFills++
	a.networkJoin(invite)
	a.showNetwork()
}

// takeNetworkJoin takes an invite from the command line or a link:
// typed with -network-join it joins at once, and from a link it fills
// the Join form and asks first.
func (a *app) takeNetworkJoin(o Options) {
	a.handle(ShowSettings{Tab: SettingsTabNetwork})
	if o.networkTyped {
		a.handle(NetworkJoin{Invite: o.networkJoin})
		return
	}
	a.handle(NetworkJoinAsk{Invite: o.networkJoin})
}

// cleanName is a name another kakel or a link chose, fit to show in a
// question: no control or direction-changing characters, which could
// make it read as something else, and at most most letters long.
func cleanName(s string, most int) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Cf) {
			continue
		}
		if n == most {
			return strings.TrimSpace(b.String()) + "…"
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// networkCancelJoin stops a join waiting for approval, and takes the
// admin key made for it out of the vault.
func (a *app) networkCancelJoin() {
	m := a.net.m
	if m == nil || m.Joined() {
		return
	}
	if _, listed := m.Device(); listed {
		// Approved already: the roster lists this kakel, and only its
		// key is on the way. Dropping now would throw away a kakel the
		// network counts in.
		return
	}
	a.netDrop()
	a.dropNetItems(append(vaultItems(m.Told()), m.Told().AdminItem)...)
	a.netForget(m, nil, func(err error) {
		if err != nil {
			a.failed("Couldn't forget the join", err.Error())
		}
	})
}

// vaultOpen is the vault, opened with a key in hand when it is locked: it asks
// the user nothing.
func (a *app) vaultOpen() (*secrets.Vault, error) {
	v, err := a.vault()
	if err == nil && v.Locked() {
		err = v.Unlock(a.ring.Signers())
	}
	return v, err
}

// dropAdminItem takes an admin key or vault key made for a join that never
// happened out of the vault, when the vault opens without asking. Left in, it is
// harmless: no roster names it.
func (a *app) dropAdminItem(id string) {
	if id == "" {
		return
	}
	v, err := a.vaultOpen()
	if err == nil {
		err = v.Remove(id)
	}
	if err != nil && !errors.Is(err, secrets.ErrNoSuchItem) {
		log.Printf("network: a key that nothing uses stays in your secrets: %v", err)
		return
	}
	a.showVault()
}

// networkInvite makes an invite for a kakel of role, in place of the one
// open, and watches for the kakel that uses it.
func (a *app) networkInvite(role network.Role) {
	m := a.net.m
	if m == nil || !m.Joined() {
		return
	}
	if role != network.RoleServer {
		role = network.RoleAdmin
	}
	old := a.net.invite
	if a.net.inviteMu != nil {
		a.net.inviteMu()
		a.net.inviteMu = nil
	}
	a.net.busy = "Making an invite…"
	var inv netmember.Invited
	a.netStep(func(ctx context.Context) error {
		if old != nil {
			_ = m.CloseInvite(ctx, old.Invite.ID())
		}
		var err error
		inv, err = m.Invite(ctx, role, time.Now())
		return err
	}, func(err error) {
		a.net.busy = ""
		if a.net.m != m {
			return
		}
		if err != nil {
			a.net.invite = nil
			a.failed("Couldn't make an invite", err.Error())
			return
		}
		a.net.invite = &inv
		ctx, cancel := context.WithDeadline(a.ctx, time.Unix(inv.Invite.Expires, 0))
		a.net.inviteMu = cancel
		go a.netWatchInvite(ctx, m, inv)
	})
}

// networkCloseInvite closes the invite open.
func (a *app) networkCloseInvite() {
	m, inv := a.net.m, a.net.invite
	if inv == nil || m == nil {
		return
	}
	a.net.invite = nil
	if a.net.inviteMu != nil {
		a.net.inviteMu()
		a.net.inviteMu = nil
	}
	a.netStep(func(ctx context.Context) error { return m.CloseInvite(ctx, inv.Invite.ID()) }, func(error) {})
}

// netWatchInvite asks the relay every joinAskEvery whether a kakel sent
// its enrolment for the invite, until it runs out, and then asks the
// user to approve it.
func (a *app) netWatchInvite(ctx context.Context, m *netmember.Member, inv netmember.Invited) {
	defer func() {
		a.events <- func() {
			if a.net.invite != nil && a.net.invite.Invite.ID() == inv.Invite.ID() && ctx.Err() == context.DeadlineExceeded {
				// Run out with nobody in: the page goes back.
				a.net.invite = nil
				a.showNetwork()
			}
		}
	}()
	for sleepFor(ctx, joinAskEvery) {
		var e network.Enrolment
		var ok bool
		err := a.net.mu.Do(ctx, func(ctx context.Context) (err error) {
			e, ok, err = m.Enrolment(ctx, inv.Invite.ID(), time.Now())
			return err
		})
		if err != nil {
			log.Printf("network: the invite: %v", err)
			continue
		}
		if ok {
			a.events <- func() { a.netAskApprove(m, inv, e) }
			return
		}
	}
}

// roleWords names a role for a person.
func roleWords(r network.Role) string {
	if r == network.RoleServer {
		return "server"
	}
	return "laptop or desktop"
}

// netAskApprove asks whether to let in the kakel that sent e. It is
// never let in without the user's yes, having compared the fingerprint
// with what the joining kakel shows.
func (a *app) netAskApprove(m *netmember.Member, inv netmember.Invited, e network.Enrolment) {
	if a.net.m != m {
		return
	}
	if a.net.invite != nil && a.net.invite.Invite.ID() == inv.Invite.ID() {
		// Used: the page goes back to the network.
		a.net.invite = nil
		a.showNetwork()
	}
	name := cleanName(e.Name, 40)
	if name == "" {
		name = "A kakel"
	}
	fp := e.Device.Fingerprint()
	q := Ask{
		Title: fmt.Sprintf("Add %s (%s)?", name, roleWords(e.Device.Role)),
		Text: fmt.Sprintf("It joined with the invite you made at %s. Check this matches what %s shows.",
			inv.Made.Format("15:04"), name),
		Facts: []AskFact{{Label: "Device key", Name: fp, Note: name + " shows this key as it waits."}},
		Yes:   "Approve", No: "Refuse", Icon: "key-round",
	}
	go func() {
		ans, err := a.ask(a.ctx, q)
		a.events <- func() {
			if err != nil || !ans.Yes {
				a.netStep(func(ctx context.Context) error { return m.CloseInvite(ctx, e.Invite) }, func(error) {})
				return
			}
			a.netApprove(m, e, name)
		}
	}()
}

// netApprove adds the kakel that sent e, with the admin key from the
// vault, unlocked for it.
func (a *app) netApprove(m *netmember.Member, e network.Enrolment, name string) {
	item := a.net.info.AdminItem
	what := "Couldn't add " + name
	if item == "" {
		a.failed(what, "This kakel holds no admin key for the network, so it can't add kakels.")
		return
	}
	a.withSecrets(what, func(v *secrets.Vault) error {
		raw, err := v.Secret(item)
		if err != nil {
			return err
		}
		admin, err := decodeAdmin(raw)
		if err != nil {
			return err
		}
		a.net.busy = "Adding " + name + "…"
		a.netStep(func(ctx context.Context) error { return m.Approve(ctx, e, admin) }, func(err error) {
			a.net.busy = ""
			if err != nil {
				a.failed(what, err.Error())
				return
			}
			a.worked("Added "+name, name+" is in "+netName(a.net.info)+" now.", "")
			if a.net.m == m {
				// The new roster, at once, rather than at the relay's word, and
				// as any other: who it lets in may connect from now on.
				if r, err := m.Roster(); err == nil {
					names := m.Names()
					names[e.Device.ID] = name
					a.netKnows(r, names)
				}
			}
		})
		return nil
	})
}

// netWithAdmin runs do with this kakel's admin key, from the vault unlocked
// for it, as a step; done takes its error on the program's goroutine.
// what names the work in words, for the toast when it can't start.
func (a *app) netWithAdmin(what, busy string, do func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error, done func(err error)) {
	m := a.net.m
	item := a.net.info.AdminItem
	if m == nil || !m.Joined() || item == "" {
		a.failed(what, "This kakel holds no admin key for the network: only a laptop or desktop in it changes its relays.")
		return
	}
	a.withSecrets(what, func(v *secrets.Vault) error {
		raw, err := v.Secret(item)
		if err != nil {
			return err
		}
		admin, err := decodeAdmin(raw)
		if err != nil {
			return err
		}
		a.net.busy = busy
		a.netStep(func(ctx context.Context) error { return do(ctx, m, admin) }, func(err error) {
			a.net.busy = ""
			if a.net.m == m {
				if r, rerr := m.Roster(); rerr == nil {
					a.netKnows(r, m.Names())
				}
			}
			done(err)
		})
		return nil
	})
}

// networkRelayAdd adds a relay after those the roster lists, from Add a
// relay: the new relay is reached first, and given the network with its
// claim token. A relay that belonged to this network before takes it
// back with no token.
func (a *app) networkRelayAdd(in NetworkRelayAdd) {
	if a.net.m == nil || a.net.busy != "" {
		return
	}
	if relay.IsHubLine(in.Relay) {
		a.networkHubAdd(in.Relay)
		return
	}
	if IsClaimLine(in.Relay) {
		a.netProblem("relay", errors.New("a relay's claim line works only in Create a network. "+
			"Here, type the relay's address, its fingerprint and its claim token, each in its own field"))
		return
	}
	rl, err := relayFrom(in.Relay, in.Fingerprint)
	if err != nil {
		a.netProblem("relay", err)
		return
	}
	a.netProblem("relay", nil)
	claim := strings.TrimSpace(in.Claim)
	a.netWithAdmin("Couldn't add the relay", "Adding the relay at "+rl.Where()+"…",
		func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
			return m.AddRelay(ctx, rl, claim, admin)
		}, func(err error) {
			if err != nil {
				a.netProblem("relay", err)
				return
			}
			a.net.relaysAdded++
			log.Printf("network: added the relay at %s, fingerprint %s", rl.Where(), relay.Fingerprint(rl.Pin))
			a.worked("Added the relay at "+rl.Where(), "Your kakels use it too now, after the relays before it.", "")
		})
}

// networkHubAdd adds the hub a server's line names, from Add a hub…:
// the roster names it, and the kakel that runs it as a server, and the
// hub is given the network with its claim token.
func (a *app) networkHubAdd(line string) {
	l, err := relay.ParseHubLine(line)
	if err != nil {
		a.netProblem("relay", err)
		return
	}
	if why := hubNowhere(l); why != "" {
		a.netProblem("relay", errors.New(why))
		return
	}
	a.netProblem("relay", nil)
	rl := network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: l.Port, Hosts: l.Hosts}}
	a.askHubLine("Add this hub?", "Add", l.Kakel(), rl, func() { a.networkHubLet(l, rl.Where()) }, func() {})
}

// networkHubLet adds the hub the line l names, at where, once the user
// said it is theirs.
func (a *app) networkHubLet(l relay.HubLine, where string) {
	a.netWithAdmin("Couldn't add the hub", "Adding the hub at "+where+"…",
		func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
			return m.AddHub(ctx, l, admin)
		}, func(err error) {
			if err != nil {
				a.netProblem("relay", err)
				return
			}
			a.net.relaysAdded++
			log.Printf("network: added the hub at %s, fingerprint %s", where, relay.Fingerprint(l.Pin))
			a.worked("Added the hub at "+where, "Your kakels and phones use it too now, and the kakel that runs it is one of yours.", "")
		})
}

// networkRelayRemove asks whether to take the relay at addr off the
// roster, and does on a yes. The last relay stays.
func (a *app) networkRelayRemove(addr string) {
	if a.net.m == nil || a.net.busy != "" {
		return
	}
	where := a.relayWhere(addr)
	q := Ask{
		Title: "Remove the relay at " + cleanName(where, 60) + "?",
		Text: "Your kakels stop using it, and reach each other through the other relays. " +
			"The relay keeps what it holds until you wipe it.",
		Yes: "Remove", No: "Keep it", Icon: "server",
	}
	what := "the relay at " + where
	if rl, ok := a.relayAt(addr); ok && rl.Hub != nil {
		a.hubOffAsk(rl)
		return
	}
	go func() {
		ans, err := a.ask(a.ctx, q)
		if err != nil || !ans.Yes {
			return
		}
		a.events <- func() {
			a.netWithAdmin("Couldn't remove "+what, "Removing "+what+"…",
				func(ctx context.Context, m *netmember.Member, admin ed25519.PrivateKey) error {
					return m.RemoveRelay(ctx, addr, admin)
				}, func(err error) {
					if err != nil {
						a.failed("Couldn't remove "+what, capital(err.Error()))
						return
					}
					log.Printf("network: removed %s", what)
					a.worked("Removed "+what, "Your kakels use the other relays now.", "")
				})
			a.showNetwork()
		}
	}()
}

// hubOffAsk asks whether to take the hub rl off. The hub's own yes does it
// with the admin key, and else the recovery sheet (removal).
func (a *app) hubOffAsk(rl network.Relay) {
	what := a.hubCalled(rl)
	rm := &removal{m: a.net.m, addr: rl.Address, name: what, opened: a.net.roster, byCode: a.net.info.AdminItem == ""}
	rm.q = Ask{
		Title: "Remove " + cleanName(what, 60) + " as a hub?", Icon: "server",
		Text: "Your kakels reach each other through the other relays and hubs then. ",
		Yes:  "Remove", No: "Keep it", Wide: true, Later: AskPart{Prompt: "Recovery sheet"},
	}
	h := a.net.relays[rl.Address]
	reached := h != nil && h.reached
	if reached {
		rm.q.Text += "It answers, and says yes to this itself: nobody is asked anything."
	} else {
		rm.q.Text += "It doesn't answer, so it can't say yes to this itself."
	}
	rm.ask = a.askStays(rm.q, func(ans AskAnswered) { a.removalAnswered(rm, ans) })
	if rm.byCode = rm.byCode || !reached; rm.byCode {
		a.removalSheet(rm, "Only your recovery sheet removes it, so that nobody does it with a computer of yours they took. Nobody is asked anything."+newSheetWords)
	}
}

// relayAt is the relay of the roster at addr.
func (a *app) relayAt(addr string) (network.Relay, bool) {
	if a.net.roster != nil {
		for _, rl := range a.net.roster.Relays {
			if rl.Address == addr {
				return rl, true
			}
		}
	}
	return network.Relay{}, false
}

// networkCopy copies the recovery sheet or the invite.
func (a *app) networkCopy(what string) {
	switch {
	case what == "sheet" && a.sheetState() != nil:
		a.post(Notice{Title: "Recovery sheet copied", Body: "Print it, or write it down. It leaves the clipboard in half a minute.",
			Kind: NoticeWorked, Clipboard: a.sheetState().Text, Forget: true})
	case what == "invite" && a.net.invite != nil:
		a.post(Notice{Title: "Invite copied", Body: "Paste it on the other kakel, in Settings › Network › Join a network.",
			Kind: NoticeWorked, Clipboard: a.net.invite.Link})
	}
}

// showNetwork publishes the network as it stands.
func (a *app) showNetwork() {
	if s := &a.steps; s.kept && !s.open && a.net.m == nil {
		defer func() { a.st.Network.StepsWait = strings.TrimSpace(s.Draft.Name) }()
	}
	n := NetworkState{Steps: a.stepsState(), Code: a.net.code, Busy: a.net.busy, Problem: a.net.problem, Form: a.net.form, Problems: a.net.problems,
		JoinInvite: a.net.joinInvite, JoinFills: a.net.joinFills, RelaysAdded: a.net.relaysAdded, Sheet: a.sheetState()}
	m := a.net.m
	if m == nil {
		if a.net.leaving {
			n.Busy = "Leaving the network…"
		}
		n.Unread, n.UnreadKeyring = a.net.unread, a.net.unreadKeyring
		n.Kept, n.KeptKeyring = a.net.kept, a.net.keptKeyring
		n.HubPlan = a.hubPlan()
		n.Recover = a.recoverState()
		a.st.Network = n
		return
	}
	n.Hub = a.hubState()
	i := a.net.info
	n.ID, n.Name, n.Role, n.Admin = i.Network, i.Name, string(i.Role), i.AdminItem != ""
	n.In, n.Joining = m.Joined(), !m.Joined()
	a.newHubState(&n)
	if n.Joining {
		_, n.Listed = m.Device()
	}
	n.Fingerprint, n.KeysKept, n.Reached = a.net.print, a.net.keysHow, a.net.reached
	if n.In {
		n.LAN = a.netLANState()
	}
	if n.In {
		n.Sync, n.SyncTone = a.netSyncWords()
		n.Away = a.netAway()
		n.Shares = i.Role == network.RoleAdmin
		n.Shown, n.Showing, n.Left = a.shownState(), a.showingState(), a.leftState()
		if a.net.forkOK {
			n.ForkWait = a.relaysWhere(a.net.fork.Relays)
		}
		n.Ports, n.Offers = a.netPortsShown()
		n.Serving = a.serving.server != nil
		n.Keys = a.netKeysState()
		n.Phones, n.PhoneAdd = a.phonesState(), a.phoneAddState()
		n.PhoneMap, n.OfferSSH = a.phoneMapState(), a.offerSSHState()
	}
	if r := a.net.roster; r != nil {
		n.Roster = r.Version
		if len(r.Relays) > 0 {
			n.Relay = r.Relays[0].Where()
		}
		names := r.RelayNames()
		for i, rl := range r.Relays {
			nr := NetRelay{Address: rl.Address, Fingerprint: relay.Fingerprint(rl.Pin), Name: names[i], Where: rl.Where(), Called: relayCalled(r, rl.Address)}
			nr.WireGuard, nr.UDP = a.relayWireGuardWords(rl)
			nr.Hub, nr.HubUDP, nr.HubTCP = a.relayHubWords(rl, n.Admin)
			if rl.Hub != nil && m != nil {
				nr.At = strings.Join(m.HubAt(rl.Address), ", ")
				nr.Trying = a.net.hubTrying == rl.Address
			}
			if h := a.net.relays[rl.Address]; h != nil && n.In {
				nr.Reached, nr.Waiting = h.reached, h.waiting
				if rl.Hub != nil && !h.reached && h.lost != "" {
					nr.Lost = hubLost(h.lost)
				}
				what := "the relay"
				if rl.Hub != nil {
					what = "the hub"
				}
				nr.Sync, nr.SyncTone = syncWords(what, h.reached, h.synced, h.waiting, h.aside, h.problem, h.stale)
			}
			n.Relays = append(n.Relays, nr)
		}
		if n.In {
			for _, d := range r.Devices {
				name := a.kakelListed(d.ID)
				this := d.ID == i.Device
				nd := NetDevice{ID: d.ID, Name: name, Role: string(d.Role), Fingerprint: d.Fingerprint(),
					This: this, Online: this || a.net.online[d.ID], Seen: a.net.seen[d.ID]}
				if !this {
					nd.Machine = machines.NetID(d.ID)
					if a.machines != nil && a.machines.Get(nd.Machine).Window != nil {
						// Connected to, as on the LAN, it is there, whatever
						// a hub in reach or out of it says.
						nd.Online = true
						nd.Path, nd.Via = "relay", n.Relay
						if len(r.Relays) > 0 {
							nd.Via = relayCalled(r, r.Relays[0].Address)
						}
						if via, ok := a.net.via.Load(d.ID); ok {
							nd.Via = relayCalled(r, via.(string))
						}
						if p, ok := a.net.lan.paths[nd.Machine]; ok {
							nd.RTT = p.rtt
							if p.direct != "" {
								nd.Path, nd.Via = "direct", p.direct
							}
						}
					}
					nd.LetIn = d.Role == network.RoleAdmin
					nd.ForwardAgent = a.netForwards(d.ID)
				}
				n.Devices = append(n.Devices, nd)
			}
			// This kakel first, then by name.
			slices.SortStableFunc(n.Devices, func(x, y NetDevice) int {
				switch {
				case x.This != y.This:
					if x.This {
						return -1
					}
					return 1
				}
				return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
			})
		}
	}
	if inv := a.net.invite; inv != nil {
		n.Invite = NetInvite{Link: inv.Link, Role: string(inv.Invite.Role), Expires: time.Unix(inv.Invite.Expires, 0)}
	}
	a.st.Network = n
}

// joinAtInstall starts the join kakel -serve -network-join -install
// names, before the unit is written without it: the unit's kakel then
// carries on waiting for the approval, and no spent invite stays in
// the unit to be tried at every start. It prints the device key to
// check here, where the user is, rather than in the journal. Already
// in the network, or joining it, it says so and joins nothing.
func joinAtInstall(ctx context.Context, out io.Writer, root, invite string) error {
	m, err := netmember.Find(root)
	if err != nil {
		return fmt.Errorf("-network-join: %w", err)
	}
	if m == nil {
		if m, err = netmember.Join(ctx, root, netmember.JoinRequest{Link: invite, DeviceName: deviceName()}, time.Now()); err != nil {
			return fmt.Errorf("-network-join: %w", err)
		}
	} else if m.Joined() {
		_, _ = fmt.Fprintf(out, "kakel is in the network %s already: -network-join is not needed again.\n", netName(m.Told()))
		return nil
	} else {
		sayOtherInvite(out, m, invite)
	}
	printJoining(out, m)
	_, _ = fmt.Fprintln(out, "The service carries on waiting for the approval once it starts.")
	_, _ = fmt.Fprintln(out)
	return nil
}

// joinNetworkHeadless joins the network kakel -serve -network-join
// names, or carries on waiting for the approval of a join started
// before, and prints the device key to check, on a line of its own.
func (a *app) joinNetworkHeadless(invite string) error {
	out := a.serveOut()
	if m := a.net.m; m != nil {
		if m.Joined() {
			_, _ = fmt.Fprintf(out, "kakel is in the network %s already: -network-join is not needed again.\n", netName(m.Told()))
			return nil
		}
		sayOtherInvite(out, m, invite)
		printJoining(out, m)
		return nil
	}
	root, err := a.networkRoot()
	if err != nil {
		return err
	}
	// A server holds no admin key: an invite for a laptop or desktop is
	// refused with words saying so.
	m, err := netmember.Join(a.ctx, root, netmember.JoinRequest{Link: invite, DeviceName: deviceName()}, time.Now())
	if err != nil {
		return fmt.Errorf("-network-join: %w", err)
	}
	a.netTake(m)
	a.showNetwork()
	printJoining(out, m)
	return nil
}

// sayOtherInvite says, where kakel prints and in the log, that the
// invite given is not used when m waits for approval of a join made
// with another: one join waits at a time.
func sayOtherInvite(out io.Writer, m *netmember.Member, invite string) {
	j := m.Joining()
	if j == nil || invite == "" {
		return
	}
	// Read without the expiry check: the same invite, run out while its
	// join waits, is still the one the join was made with.
	if nl, err := relay.ParseNetworkLink(strings.TrimSpace(invite)); err == nil {
		invite = nl.Invite
	}
	if inv, err := network.ParseInvite(invite); err == nil && inv.String() == j.Invite {
		return
	}
	why := fmt.Sprintf("kakel is still joining the network %s with an earlier invite, so the invite given with -network-join is not used."+
		" Approve the earlier join, or cancel it in Settings › Network, then give the new invite again.", netName(m.Told()))
	log.Printf("network: %s", why)
	_, _ = fmt.Fprintln(out, why)
}

// printJoining says a join waits for approval, and the device key the
// kakel that made the invite must see.
func printJoining(out io.Writer, m *netmember.Member) {
	_, _ = fmt.Fprintf(out, "kakel is joining the network %s as a %s.\n", netName(m.Told()), roleWords(m.Info.Role))
	_, _ = fmt.Fprintf(out, "  Device key:  %s\n", m.Fingerprint())
	_, _ = fmt.Fprintf(out, "Approve it on the kakel that made the invite, and check it shows this same device key.\n")
	_, _ = fmt.Fprintf(out, "  Keys:        %s\n", m.KeysHow.Words())
}

// serveOut is where kakel -serve prints.
func (a *app) serveOut() io.Writer {
	if a.out != nil {
		return a.out
	}
	return os.Stdout
}

// sayServedNetwork prints a line, for kakel -serve only.
func (a *app) sayServedNetwork(format string, args ...any) {
	if a.opts.serve.on {
		_, _ = fmt.Fprintf(a.serveOut(), format, args...)
	}
}

// relayCalled is how a kakel's card names the relay at the address addr
// it was reached through: the address of a relay with a real one, and
// for a hub that goes by a made-up name its public name, or "the hub"
// when it has none. A made-up name never reaches the card.
func relayCalled(r *network.Roster, addr string) string {
	if !network.MadeUp(addr) {
		return addr
	}
	if r != nil {
		for _, rl := range r.Relays {
			if rl.Address == addr && rl.Hub != nil && len(rl.Hub.Hosts) > 0 {
				return rl.Hub.Hosts[0]
			}
		}
	}
	return "the hub"
}
