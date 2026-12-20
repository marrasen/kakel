package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A recovery (review/network-from-nothing-plan.md, "Everything is lost"): a
// new computer, with the recovery sheet and nothing else, takes the network
// back.
//
//  1. It reads copies of the network: from the kakels that are left, which
//     call a hub it starts in the old one's place (Gathering), from a backup
//     file (TakeFile), or from a hub or relay that still runs (TakeHub,
//     TakeRelay). Each is checked with the code, and they are put together.
//  2. Its user is shown the whole network, and says who stays (Look).
//  3. That list is signed with the code, as whenever the sheet is used
//     (UseSheet), with this kakel in it (Sign).
//
// Until the last step all of it is in a folder beside the network's own, which
// nothing else reads. A kakel that stops before anything was signed has changed
// nothing, and starts anew. One that stops after goes on (ResumeRescue).

// Errors of a recovery, for the user.
var (
	// ErrSheetReplaced says that the sheet typed is an old one.
	ErrSheetReplaced = errors.New("this recovery sheet was replaced by a newer one: use the newest sheet")
	// ErrNotMySheet says that the copy belongs to another sheet.
	ErrNotMySheet = errors.New("this recovery sheet doesn't open it: it was made for another sheet")
	// ErrNothingYet says that there is no copy of the network to go on with.
	ErrNothingYet = errors.New("no copy of the network was found yet")
	// errOtherNetwork says that a copy is of another network.
	errOtherNetwork = errors.New("that copy is of another network than the one found first")
	// errNoKakelOf says that who hands a copy over isn't in it.
	errNoKakelOf = errors.New("this kakel isn't in the network it hands over")
	// errNoHubOf says that a hub shows a certificate that its own roster
	// doesn't name: it may be run by somebody who was removed.
	errNoHubOf = errors.New("the network it gives doesn't name it as a hub")
	// ErrRescueKept says that a recovery was signed here before, and that a hub
	// may have taken it: a new one would throw its new recovery code away.
	ErrRescueKept = errors.New("a recovery was signed on this computer before, and it isn't known yet whether your hub took it")
	// ErrNotKept says that a recovery stands, and couldn't be written here. What
	// was signed is kept for another try.
	ErrNotKept = errors.New("the recovery is signed, but this computer couldn't keep the network")
	// ErrNobodyTook says that a hub's answer to what was signed was lost, and
	// that none has it.
	ErrNobodyTook = errors.New("the hub was asked again, and didn't take what was signed, so nothing changed")
)

// Rescue is a recovery under way.
type Rescue struct {
	root, name string
	code       network.RecoveryCode
	// changed is told when there is something new to show.
	changed func()

	mu    sync.Mutex
	m     *Member
	ended bool
	// from are who gave a copy, the first first, and whole the sums of the
	// copies taken in full.
	from  []*rescuedFrom
	whole map[string]bool
	// coming are the copies whose roster versions aren't all here, by the key
	// of who hands them over, the oldest first.
	coming []*comingCopy
	// lives are the pins of the hubs and relays that gave the network, and
	// nameless are where those are that didn't give the records.
	lives    []livingHub
	nameless []string
	// again are the records to write again once this kakel is in the network,
	// as copies of them were made apart.
	again map[string]uint64
	said  RescueSaid
}

// rescuedFrom is one who hands a copy over.
type rescuedFrom struct {
	RescueFrom
	key string
	sum []byte
	// hashes are those of its roster versions, which name them.
	hashes map[uint64]string
}

// comingCopy is the checked part of a copy's roster versions, while more come.
type comingCopy struct {
	key     string
	sum     []byte
	vouch   network.RecoveryVouch
	rosters []network.SignedRoster
	top     *network.Roster
	size    int
}

// How much of copies that aren't taken yet is held: whoever was in the network
// once may begin one.
const (
	mostComing      = 8
	mostComingBytes = 32 << 20
)

// livingHub is a hub or relay that gave the network, and at answered.
type livingHub struct {
	pin []byte
	at  string
}

// RescueFrom is who a copy came from.
type RescueFrom struct {
	// Device is the kakel that handed it over, Where the hub or relay it was
	// read from, and File says that it was a backup file, made at Made.
	Device string
	Where  string
	File   bool
	Made   time.Time
	// Name is the kakel's name, "" while unknown.
	Name string
	// Records is how many entries came, and Whole that all did.
	Records int
	Whole   bool
}

// RescueSaid is what was heard beside copies.
type RescueSaid struct {
	// Replaced says that a kakel that called proved that there is a newer sheet.
	Replaced bool
	// Refused says why the last copy that came wasn't taken, "" for none.
	Refused string
	// Hub says which hub answered and can't help, and why, "" for none.
	Hub string
}

// RescueState is how far a recovery is.
type RescueState struct {
	RescueSaid
	// Found says there is a copy to go on with, and Name is what the network
	// is called, "" while unknown.
	Found bool
	Name  string
	From  []RescueFrom
	// Records is how many entries were put together, and Closed how many of
	// them don't open.
	Records, Closed int
	// Through is the hub or relay that still runs, to sign through, and At where
	// it answered: the newest roster names it. Without a pin there is none, and
	// this computer becomes the hub.
	Through network.Relay
	At      string
	// Nameless are the hubs and relays that gave the network without its
	// records, so without names.
	Nameless []string
	// Hubless says that the network has no hub, only a relay, so no kakel of it
	// looks for a new one.
	Hubless bool
}

// NewRescue starts a recovery with code on a kakel that is in no network, to
// be called deviceName. changed is called, from any goroutine, when State says
// something new; nil for nobody.
func NewRescue(root, deviceName string, code network.RecoveryCode, changed func()) (*Rescue, error) {
	if m, err := Find(root); err != nil || m != nil {
		if err == nil {
			err = ErrInNetwork
		}
		return nil, err
	}
	if signedIn(rescueDir(root)) {
		return nil, ErrRescueKept
	}
	if changed == nil {
		changed = func() {}
	}
	return &Rescue{root: root, name: deviceName, code: code, changed: changed, whole: map[string]bool{}, again: map[string]uint64{}}, nil
}

// State is how far it is.
func (r *Rescue) State() RescueState {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := RescueState{RescueSaid: r.said}
	if r.m == nil {
		return out
	}
	out.Found, out.Name = true, r.m.networkName()
	out.Nameless = slices.Clone(r.nameless)
	if now, err := r.m.Roster(); err == nil {
		out.Hubless = !slices.ContainsFunc(now.Relays, func(rl network.Relay) bool { return rl.Hub != nil })
		for _, l := range r.lives {
			if rl := now.RelayByPin(l.pin); rl != nil {
				out.Through, out.At = *rl, l.at
				break
			}
		}
	}
	names := r.m.Names()
	for _, f := range r.from {
		x := f.RescueFrom
		x.Name = names[x.Device]
		out.From = append(out.From, x)
	}
	recs, err := r.m.Store.Records()
	if err != nil {
		return out
	}
	ring, err := r.m.Store.Keyring(r.m.Keys.Box)
	if err != nil {
		return out
	}
	out.Records = len(recs)
	for _, sl := range recs {
		if _, ok := ring[sl.Epoch]; !ok {
			out.Closed++
		}
	}
	return out
}

// Gathering is for the hub that this computer starts in the old one's place:
// it shows a certificate of the code's key, and takes copies.
func (r *Rescue) Gathering() relay.Gathering {
	return relay.Gathering{Key: r.code.AdminKey(), Copy: r.takePart}
}

// takePart takes a part of the copy that the kakel with key hands over. First
// come the roster versions, which say who it is: nothing else is kept of it
// before that is known.
func (r *Rescue) takePart(_ context.Context, key ed25519.PublicKey, p relay.HubCopy) (took relay.HubCopyTook, err error) {
	defer r.changed()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return took, errors.New("the recovery is done: call again")
	}
	who := shortID(network.DeviceID(key))
	if p.Replaced {
		if len(p.Rosters) == 0 || !r.code.Replaces(p.Rosters[0]) {
			log.Printf("network: recover: %s says that this recovery sheet was replaced, and doesn't prove it", who)
			return took, errors.New("that doesn't prove it")
		}
		if !r.said.Replaced {
			log.Printf("network: recover: %s proved that this recovery sheet was replaced", who)
		}
		r.said.Replaced = true
		return took, nil
	}
	if len(p.Rosters) == 0 {
		// More of one that began.
		at := slices.IndexFunc(r.from, func(f *rescuedFrom) bool { return f.key == string(key) && bytes.Equal(f.sum, p.Sum) })
		if at < 0 {
			return took, errors.New("begin with the roster")
		}
		return took, r.put(r.from[at], p.Earlier, p.Copy, p.Last)
	}
	refuse := func(err error) (relay.HubCopyTook, error) {
		log.Printf("network: recover: didn't take the copy of the kakel %s: %v", who, err)
		r.coming = slices.DeleteFunc(r.coming, func(c *comingCopy) bool { return c.key == string(key) })
		r.said.Refused = err.Error()
		return relay.HubCopyTook{}, err
	}
	c, err := r.comes(string(key), p)
	if err != nil {
		return refuse(err)
	}
	at := slices.IndexFunc(r.from, func(f *rescuedFrom) bool { return f.key == string(key) })
	if at >= 0 && r.whole[string(p.Sum)] {
		r.from[at].Whole = true
		return relay.HubCopyTook{Have: true}, nil
	}
	if !p.Chain {
		return took, nil
	}
	r.coming = slices.DeleteFunc(r.coming, func(x *comingCopy) bool { return x == c })
	d, in := c.top.DeviceByKey(key)
	if !in || !network.ReadsData(d) {
		return refuse(errNoKakelOf)
	}
	if r.m != nil {
		if now, err := r.m.Roster(); err == nil && now.Version > c.top.Version {
			if _, in := now.DeviceByKey(key); !in {
				return refuse(errors.New("this kakel was removed from the network"))
			}
		}
	}
	if err := r.begin(c.top, c.rosters, c.vouch); err != nil {
		return refuse(err)
	}
	f := &rescuedFrom{RescueFrom: RescueFrom{Device: d.ID}, key: string(key)}
	if at >= 0 {
		f = r.from[at]
		f.Records = 0
	} else {
		r.from = append(r.from, f)
	}
	f.sum = bytes.Clone(p.Sum)
	f.names(c.rosters)
	return took, r.put(f, p.Earlier, p.Copy, p.Last)
}

// comes checks the roster versions of p, a part that key sends, and puts them
// to those that came before it.
func (r *Rescue) comes(key string, p relay.HubCopy) (*comingCopy, error) {
	i := slices.IndexFunc(r.coming, func(c *comingCopy) bool { return c.key == key })
	rest := p.Rosters
	var c *comingCopy
	if i >= 0 && len(p.Vouch.Sig) == 0 && bytes.Equal(r.coming[i].sum, p.Sum) {
		c = r.coming[i]
	} else {
		first, err := network.Recover(p.Rosters[:1], p.Vouch.Sig, r.code)
		if errors.Is(err, network.ErrUntrusted) {
			err = ErrNotMySheet
		}
		if err != nil {
			return nil, err
		}
		c = &comingCopy{key: key, sum: bytes.Clone(p.Sum), vouch: p.Vouch, top: first, rosters: slices.Clone(p.Rosters[:1]), size: len(p.Rosters[0].Data)}
		r.coming = slices.DeleteFunc(r.coming, func(x *comingCopy) bool { return x.key == key })
		if len(r.coming) >= mostComing {
			r.coming = slices.Delete(r.coming, 0, 1)
		}
		r.coming, rest = append(r.coming, c), rest[1:]
	}
	for _, sr := range rest {
		if c.size += len(sr.Data); c.size > mostComingBytes {
			return nil, network.ErrTooMany
		}
		next, err := network.Verify(c.top, sr)
		if err != nil {
			return nil, fmt.Errorf("its list of the network doesn't hold together: %w", err)
		}
		if !next.IsRecoveryKey(r.code.AdminKey().Public().(ed25519.PublicKey)) {
			r.said.Replaced = true
			return nil, ErrSheetReplaced
		}
		c.top, c.rosters = next, append(c.rosters, sr)
	}
	return c, nil
}

// names notes which versions rs are.
func (f *rescuedFrom) names(rs []network.SignedRoster) {
	if f.hashes == nil {
		f.hashes = map[uint64]string{}
	}
	for _, sr := range rs {
		if o, err := openSigned(sr); err == nil {
			f.hashes[o.Version] = string(o.Hash())
		}
	}
}

// open checks a copy's roster versions with the code.
func (r *Rescue) open(c network.Copy) (*network.Roster, []network.SignedRoster, error) {
	newest, from, err := c.Open(r.code)
	switch {
	case errors.Is(err, network.ErrCodeReplaced):
		r.said.Replaced = true
		return nil, nil, ErrSheetReplaced
	case errors.Is(err, network.ErrNotThisCode):
		return nil, nil, ErrNotMySheet
	}
	return newest, from, err
}

// begin takes the roster versions from, which are checked: newest is the last,
// and vouch is for the first.
func (r *Rescue) begin(newest *network.Roster, from []network.SignedRoster, vouch network.RecoveryVouch) error {
	m := r.m
	if m == nil {
		keys, err := NewKeys()
		if err != nil {
			return err
		}
		if m, err = start(r.root, Info{Network: newest.Network, Device: keys.Line(network.RoleAdmin).ID, DeviceName: r.name,
			Role: network.RoleAdmin, Recovering: true}, keys); err != nil {
			return err
		}
		first, err := network.Recover(from[:1], vouch.Sig, r.code)
		if err == nil {
			err = m.Store.StartRoster(from[0], first)
		}
		if err == nil {
			err = m.Store.PutVouch(vouch.Version, vouch.Sig)
		}
		if err == nil {
			// So that the next start finds it, when kakel stops here.
			err = m.Save()
		}
		if err != nil {
			m.abandon()
			return err
		}
		r.m = m
	}
	if newest.Network != m.Info.Network {
		return errOtherNetwork
	}
	if _, err := m.Store.PutRun(from, nil); err != nil {
		// Another side of a network that went two ways: the list says so, and
		// what the code signs settles it.
		if !errors.Is(err, network.ErrRosterFork) {
			return err
		}
		m.sawOther(from, err)
	}
	return nil
}

// put takes the rest of f's copy, some at a time: the versions before the
// vouched one, the newest first, the data keys, the heads and the records. It
// is the last of them when last.
func (r *Rescue) put(f *rescuedFrom, earlier []network.SignedRoster, c network.Copy, last bool) error {
	for _, sr := range earlier {
		_ = r.m.Store.PutEarlier(sr)
	}
	f.names(earlier)
	if err := r.putKeys(c.Keys); err != nil {
		log.Printf("network: recover: keep the data keys of a copy: %v", err)
		return err
	}
	for v, at := range c.Heard {
		r.m.heardOf(f.hashes[v], time.Unix(at, 0))
	}
	for _, s := range r.m.mergeCopy(c, r.again) {
		log.Printf("network: recover: %s", s)
	}
	f.Records += len(c.Records)
	if f.Whole = last; last {
		r.whole[string(f.sum)] = true
		r.said.Refused = ""
	}
	return nil
}

// mergeCopy puts the heads and records of c to what is held, as a sync does
// with a relay's, and says what went wrong. again takes the records that were
// changed apart, to be written again.
func (m *Member) mergeCopy(c network.Copy, again map[string]uint64) []string {
	var rep SyncReport
	s := &syncer{m: m, c: &relay.NetworkClient{Addr: "a copy"}, where: "a copy", rep: &rep, relayHas: map[string]network.Sealed{},
		relayHeads: map[string]uint64{}, relayOwn: map[string]uint64{}, left: map[string]uint64{}, junk: map[string]network.Sealed{},
		stale: map[string]bool{}, rescuing: again}
	if err := s.load(); err != nil {
		return []string{err.Error()}
	}
	for _, sh := range c.Heads {
		h, err := network.OpenHead(s.r, sh)
		if err != nil {
			continue
		}
		if m.Store.PutHead(sh) == nil {
			_ = s.heads.Add(h)
		}
	}
	s.takePage(c.Records)
	return append(rep.Problems, rep.Lost...)
}

// takeWhole takes a copy that is here in full.
func (r *Rescue) takeWhole(c network.Copy, from RescueFrom, key string) error {
	defer r.changed()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return errors.New("the recovery is done")
	}
	newest, rosters, err := r.open(c)
	if err != nil {
		return err
	}
	if err := r.begin(newest, rosters, c.Vouch); err != nil {
		return err
	}
	f := &rescuedFrom{RescueFrom: from, key: key, sum: c.Sum()}
	f.names(rosters)
	r.from = append(slices.DeleteFunc(r.from, func(x *rescuedFrom) bool { return x.key == key }), f)
	earlier := slices.Clone(c.Rosters[:len(c.Rosters)-len(rosters)])
	slices.Reverse(earlier)
	return r.put(f, earlier, c, true)
}

// TakeFile takes a backup file.
func (r *Rescue) TakeFile(file []byte) error {
	b, err := network.OpenBackup(file, r.code)
	switch {
	case errors.Is(err, network.ErrNotThisCode):
		return ErrNotMySheet
	case err != nil:
		return errors.New(strings.TrimPrefix(err.Error(), "network: "))
	}
	return r.takeWhole(b.Copy, RescueFrom{File: true, Made: b.Made}, "file")
}

// TakeHub looks for hubs that still run where the sheet says, or on this
// computer's own network, and takes the network from each that lets the code
// in. It reports whether one did. So a network whose hub is on a server comes
// back through that (RescueState.Through).
//
// Whoever was in the network once knows the door key, and may answer too. So
// every hub that answers is asked, as the newest list counts, and not the first
// to come. One counts only when the list it gives names the certificate that
// it showed. Its list may be an old one that did, from when it was a hub: the
// newest, whoever gives it, says whether it still is. One that can't help stops
// nothing, and is told of in RescueSaid.Hub. Only ErrSheetReplaced ends it, as
// the list a hub gave proves that.
func (r *Rescue) TakeHub(ctx context.Context, sheet network.SheetFacts) (bool, error) {
	if len(sheet.Door) != network.DoorKeySize || sheet.Port == 0 {
		return false, nil
	}
	var ats []string
	for _, h := range sheet.Hosts {
		ats = append(ats, net.JoinHostPort(h, strconv.Itoa(sheet.Port)))
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pub := r.code.AdminKey().Public().(ed25519.PublicKey)
	shown := peekAlso(ctx, relay.PeekEveryHub, ats, sheet.Door, func() (found []string) {
		at, err := relay.SearchAnyHub(ctx, sheet.Port, sheet.Door)
		if err != nil {
			return nil
		}
		for _, a := range at {
			found = append(found, a.String())
		}
		return found
	})
	var mu sync.Mutex
	var wg sync.WaitGroup
	var replaced error
	found := false
	// said is by where each is, as they answer in any order.
	said, pinOf := map[string]string{}, map[string]string{}
	asked := map[string]bool{}
	// turns has the addresses that show one certificate asked one after
	// another: mostly it is one hub, reached in several ways. But a copy of a
	// hub shows its certificate too, with the list of when it was copied, so
	// each is asked. helped are the certificates of those that gave theirs.
	turns, helped := map[string]*sync.Mutex{}, map[string]bool{}
	for h := range shown {
		pin := string(h.Pin)
		if bytes.Equal(h.Key, pub) || asked[pin+h.At] || len(asked) == mostHubsAsked {
			// A hub being recovered: this one, or another of the user's.
			continue
		}
		asked[pin+h.At] = true
		if turns[pin] == nil {
			turns[pin] = &sync.Mutex{}
		}
		turn := turns[pin]
		wg.Go(func() {
			turn.Lock()
			defer turn.Unlock()
			rl := network.Relay{Address: h.At, Pin: h.Pin, Hub: &network.Hub{Port: sheet.Port}}
			err := r.takeFrom(ctx, rl, sheet.Door, false)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				found, helped[pin] = true, true
			case errors.Is(err, ErrSheetReplaced):
				replaced = fmt.Errorf("the hub at %s: %w", h.At, err)
			case ctx.Err() != nil:
			default:
				said[h.At] = fmt.Sprintf("A hub answers at %s, but it can't help: %v.", h.At, err)
				pinOf[h.At] = pin
			}
		})
	}
	wg.Wait()
	var words []string
	for _, at := range slices.Sorted(maps.Keys(said)) {
		// The same hub helped at another address.
		if !helped[pinOf[at]] {
			words = append(words, said[at])
		}
	}
	r.mu.Lock()
	if hub := strings.Join(words, " "); hub != r.said.Hub {
		// Once, and not each time it is looked for again.
		if r.said.Hub = hub; hub != "" {
			log.Printf("network: recover: %s", hub)
		}
	}
	r.mu.Unlock()
	r.changed()
	if replaced != nil {
		return false, replaced
	}
	return found, nil
}

// mostHubsAsked is how many hubs TakeHub asks: whoever knows the door key may
// start any number.
const mostHubsAsked = 16

// TakeRelay takes the network from the hub or relay rl, at its address and
// with its pin, as typed, with the door key when there is one.
func (r *Rescue) TakeRelay(ctx context.Context, rl network.Relay, door []byte) error {
	return r.takeFrom(ctx, rl, door, true)
}

// takeFrom reads the roster the code vouched for, the versions after, and the
// data keys wrapped for the code, at typed. The other relays the roster lists
// may hold versions that one lacks, as one that was away when the last change
// was made, or the newest data key: each is asked too, and for the records,
// which say who is who. An older relay gives those to the network's kakels
// alone: they come once this one is in.
//
// waits has a relay that holds nothing waited for, as one that lost its roster
// is given it back by the first kakel that calls it.
func (r *Rescue) takeFrom(ctx context.Context, typed network.Relay, door []byte, waits bool) error {
	ways := &recoverWays{typed: typed, door: door}
	rc := ways.client(typed, r.code.AdminKey())
	defer rc.Close()
	var pull relay.RosterPull
	var err error
	if waits {
		pull, err = emptyWait(ctx, rc, typed, len(door) > 0)
	} else {
		each, cancel := context.WithTimeout(ctx, answerWithin)
		pull, err = rc.Rosters(each, 0)
		cancel()
		if relay.KeyRefused(err) {
			err = errors.New("it doesn't know this recovery sheet. There may be a newer one")
		}
	}
	if err != nil {
		return err
	}
	newest, err := recoverChain(pull, r.code)
	if err != nil {
		return err
	}
	if rl := newest.RelayByPin(typed.Pin); !waits && (rl == nil || rl.Hub == nil) {
		return errNoHubOf
	}
	if len(newest.DoorKey) > 0 {
		ways.door = newest.DoorKey
	}
	// lives are those that gave the network: the one asked, and the others.
	lives := []livingHub{{pin: typed.Pin, at: typed.Address}}
	var nameless []string
	keys := map[uint64][]byte{}
	var held []network.Copy
	addKeys := func(rl network.Relay) error {
		each, cancel := context.WithTimeout(ctx, answerWithin)
		defer cancel()
		c := ways.client(rl, r.code.AdminKey())
		defer c.Close()
		kp, err := c.Keys(each)
		if err != nil {
			return fmt.Errorf("%s didn't hand over the data key: %w", rl.Where(), err)
		}
		for _, k := range kp.Keys {
			if keys[k.Epoch] == nil && len(k.Recovery) > 0 {
				keys[k.Epoch] = k.Recovery
			}
		}
		if rs, err := readRecords(ctx, c); err != nil {
			log.Printf("network: recover: %s didn't hand over the records, which come once this computer is in: %v", rl.Where(), err)
			nameless = append(nameless, rl.Where())
		} else {
			held = append(held, rs)
		}
		return nil
	}
	src := ways.inRoster(newest)
	asked := map[string]bool{string(typed.Pin): true}
	queue := slices.Clone(newest.Relays)
	keyErrs := []error{addKeys(src)}
	for len(queue) > 0 {
		rl := queue[0]
		queue = queue[1:]
		if asked[string(rl.Pin)] {
			continue
		}
		asked[string(rl.Pin)] = true
		theirs, tp, err := readToRecover(ctx, ways, rl, r.code)
		switch {
		case errors.Is(err, ErrSheetReplaced):
			log.Printf("network: recover: the relay at %s holds a version that replaced the recovery code", rl.Where())
			return err
		case relay.KeyRefused(err) && !waits:
			// Nobody typed this one: whoever has an admin key may have added it,
			// and it stops nothing. The list says that it refuses (Look).
			log.Printf("network: recover: %s doesn't take this recovery sheet: %v", rl.Where(), err)
			continue
		case relay.KeyRefused(err):
			// A relay the roster lists lets the code in no more once it holds
			// a version with a newer code: what is signed with the old one
			// would fork the network.
			return codeRefused(rl, err)
		case err != nil:
			log.Printf("network: recover: couldn't read the roster on the relay at %s: %v", rl.Where(), err)
			continue
		case theirs.Network != newest.Network:
			log.Printf("network: recover: the relay at %s holds another network's roster", rl.Where())
			continue
		}
		lives = append(lives, livingHub{pin: rl.Pin, at: rl.Where()})
		keyErrs = append(keyErrs, addKeys(rl))
		if theirs.Version > newest.Version {
			newest, pull = theirs, tp
			queue = append(queue, theirs.Relays...)
			if len(newest.DoorKey) > 0 {
				ways.door = newest.DoorKey
			}
		}
	}
	if keys[newest.Epoch] == nil {
		return errors.Join(append([]error{errors.New("none of the network's hubs and relays holds its newest data key for the recovery code, so the config can't be opened")}, keyErrs...)...)
	}
	c := network.Copy{Rosters: pull.Rosters, Vouch: *pull.Vouch, Keys: keys}
	if len(held) > 0 {
		c.Heads, c.Records = held[0].Heads, held[0].Records
	}
	if err := r.takeWhole(c, RescueFrom{Where: src.Where()}, "relay "+string(typed.Pin)); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range lives {
		if !slices.ContainsFunc(r.lives, func(x livingHub) bool { return bytes.Equal(x.pin, l.pin) }) {
			r.lives = append(r.lives, l)
		}
	}
	for _, w := range nameless {
		if !slices.Contains(r.nameless, w) {
			r.nameless = append(r.nameless, w)
		}
	}
	if r.m != nil && len(held) > 1 {
		for _, more := range held[1:] {
			for _, s := range r.m.mergeCopy(more, r.again) {
				log.Printf("network: recover: %s", s)
			}
		}
	}
	if rl := newest.RelayByPin(typed.Pin); rl != nil && rl.Hub != nil && r.m != nil {
		// Where it answered, as the roster may not know it.
		r.m.SetHubAt(rl.Address, append([]string{typed.Address}, r.m.HubAt(rl.Address)...))
	}
	return nil
}

// readRecords reads every record and head that the relay c reaches holds, up to
// what a backup file may have.
func readRecords(ctx context.Context, c *relay.NetworkClient) (out network.Copy, err error) {
	size := 0
	for since := uint64(0); ; {
		each, cancel := context.WithTimeout(ctx, answerWithin)
		p, err := c.Records(each, since)
		cancel()
		if err != nil {
			return out, err
		}
		for _, sl := range p.Records {
			size += len(sl.Box)
		}
		out.Records, out.Heads = append(out.Records, p.Records...), append(out.Heads, p.Heads...)
		if size > network.MostBackup || len(out.Records)+len(out.Heads) > network.MostInBackup {
			return out, network.ErrTooMany
		}
		if !p.More || p.Revision <= since {
			return out, nil
		}
		since = p.Revision
	}
}

// Old is the address of the hub whose place this computer takes, "" for none:
// the one at the sheet's port or name, or else the first hub.
func (r *Rescue) Old(sheet network.SheetFacts) (network.Relay, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		return network.Relay{}, false
	}
	now, err := r.m.Roster()
	if err != nil {
		return network.Relay{}, false
	}
	var first network.Relay
	best := -1
	for _, rl := range now.Relays {
		if rl.Hub == nil {
			continue
		}
		fits := 0
		if slices.ContainsFunc(rl.Hub.Hosts, func(h string) bool { return slices.Contains(sheet.Hosts, h) }) {
			fits += 2
		}
		if rl.Hub.Port == sheet.Port {
			fits++
		}
		if fits > best {
			first, best = rl, fits
		}
	}
	return first, best >= 0
}

// Look lists the network, for the user to say who stays. The hub at old, which
// goes, isn't asked what it holds.
func (r *Rescue) Look(ctx context.Context, old string) (SheetLook, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		return SheetLook{}, ErrNothingYet
	}
	look, err := r.m.lookAs(ctx, old, r.code.AdminKey())
	if err == nil {
		r.readKeys(ctx, old)
	}
	return look, err
}

// readKeys asks the hubs and relays, but the one at old, for the newest data
// key when no copy had it, as one of them held a newer roster than any.
func (r *Rescue) readKeys(ctx context.Context, old string) {
	now, err := r.m.Roster()
	if err != nil {
		return
	}
	for _, rl := range now.Relays {
		if _, err := r.m.dataKey(now); err == nil {
			return
		}
		if rl.Address == old {
			continue
		}
		each, cancel := context.WithTimeout(ctx, answerWithin)
		c := r.m.clientAs(rl, r.code.AdminKey())
		kp, err := c.Keys(each)
		c.Close()
		cancel()
		if err != nil {
			log.Printf("network: recover: %s didn't hand over the data key: %v", rl.Where(), err)
			continue
		}
		keys := map[uint64][]byte{}
		for _, k := range kp.Keys {
			if len(k.Recovery) > 0 {
				keys[k.Epoch] = k.Recovery
			}
		}
		if err := r.putKeys(keys); err != nil {
			log.Printf("network: recover: keep the data key: %v", err)
		}
	}
}

// putKeys keeps the data keys wrapped for the code, for this kakel.
func (r *Rescue) putKeys(keys map[uint64][]byte) error {
	m := r.m
	for epoch, wrapped := range keys {
		at, ok, err := m.Store.RosterOf(epoch)
		if err != nil || !ok {
			continue
		}
		key, err := network.UnwrapDataKey(at, wrapped, r.code.BoxKey())
		if err != nil {
			log.Printf("network: recover: the data key %d of a copy doesn't open: %v", epoch, err)
			continue
		}
		mine, err := network.WrapDataKey(at, key, m.Keys.Box.PublicKey().Bytes())
		if err != nil {
			return err
		}
		if err := m.Store.PutWrappedKey(at, mine, m.Keys.Box); err != nil {
			return err
		}
	}
	return nil
}

// Member is the copy put together, only to be read: whose names the list has.
// Nil while there is none.
func (r *Rescue) Member() *Member {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.m
}

// RescueSign is what signing a recovery takes.
type RescueSign struct {
	// Look is the list shown, with whom its user keeps.
	Look SheetLook
	// Admin is the admin key this kakel will hold, and AdminItem where the
	// vault keeps it.
	Admin     ed25519.PrivateKey
	AdminItem string
	// Hub is the hub on this computer, which takes the place of the one at
	// Old, or goes beside the others when that is "". Without a pin this
	// computer is no hub, as another one lives. Door is the door key, for a
	// network that had none.
	Old  string
	Hub  network.Relay
	Door []byte
}

// Sign signs the list with the recovery code, which is replaced: this kakel is
// in the network then, and the new code is left to show (Member.NewCode). When
// it fails with ErrUnsure, the hub may have taken it, and with ErrNotKept it
// stands, and couldn't be written here: called again, it goes on from
// there, with ErrRescueWaits while the hub is silent, and ErrNobodyTook when it
// has nothing. With any other error nothing changed.
func (r *Rescue) Sign(ctx context.Context, req RescueSign) (*Member, Removal, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var none Removal
	if r.m == nil {
		return nil, none, ErrNothingYet
	}
	m := r.m
	if _, ok := m.readRotation(); ok {
		took, err := m.resumeRescue(ctx)
		if err != nil {
			return nil, none, err
		}
		if !took {
			return nil, none, ErrNobodyTook
		}
		return r.done(ctx, none)
	}
	me := m.Keys.Line(network.RoleAdmin)
	me.Admin = req.Admin.Public().(ed25519.PublicKey)
	m.Change(func(i *Info) { i.AdminItem = req.AdminItem })
	if err := m.Save(); err != nil {
		return nil, none, fmt.Errorf("couldn't keep the recovery, so nothing changed: %w", err)
	}
	out, err := m.UseSheet(ctx, SheetUse{Look: req.Look, Code: r.code, Old: req.Old, Hub: req.Hub, Door: req.Door, Join: &me, Leaves: true})
	if err != nil {
		if !errors.Is(err, ErrUnsure) {
			m.dropRotation()
		}
		return nil, none, err
	}
	return r.done(ctx, out)
}

// done puts the network in its place, as this kakel is in it.
func (r *Rescue) done(ctx context.Context, out Removal) (*Member, Removal, error) {
	for _, p := range out.Problems {
		log.Printf("network: recover: %s", p)
	}
	now, err := r.m.Roster()
	if err == nil && !inRoster(now, r.m.Info.Device) {
		// It wasn't kept. What was signed was, so it is put there again.
		if _, err = r.m.resumeRescue(ctx); err == nil {
			now, err = r.m.Roster()
		}
		if err == nil && !inRoster(now, r.m.Info.Device) {
			err = errors.New("the network it holds doesn't name it")
		}
	}
	if err != nil {
		if !errors.Is(err, ErrNotKept) {
			err = fmt.Errorf("%w: %w", ErrNotKept, err)
		}
		return nil, out, err
	}
	if !isHubIn(now, r.m.Info.Device) {
		// What the hub or relay has is for its kakels alone, so it comes now.
		// The network is this kakel's also when it doesn't.
		if err := r.m.SyncAll(ctx); err != nil {
			log.Printf("network: recovered, but the records couldn't be read yet: %v", err)
		}
	}
	r.m.writeAgain(r.again)
	if err := r.m.rescued(ctx); err != nil {
		return nil, out, err
	}
	r.ended = true
	return r.m, out, nil
}

// rescued ends a recovery: the folder goes in its place, and the network's name
// comes back from the other kakels' records.
func (m *Member) rescued(ctx context.Context) error {
	// In its place first: stopped in between, it is a network there (Open), and
	// here it would be nothing that anybody goes on with.
	if err := m.settle(); err != nil {
		return fmt.Errorf("%w: %w", ErrNotKept, err)
	}
	m.Change(func(i *Info) { i.Recovering = false })
	if err := m.Save(); err != nil {
		log.Printf("network: recovered, but that couldn't be noted: %v", err)
	}
	if _, err := m.LearnName(); err != nil {
		log.Printf("network: recovered, but the network's name couldn't be read: %v", err)
	}
	if r, err := m.Roster(); err == nil && !isHubIn(r, m.Info.Device) {
		_ = m.PushName(ctx)
	}
	return nil
}

// inRoster reports whether the kakel device is in r.
func inRoster(r *network.Roster, device string) bool {
	_, in := r.Device(device)
	return in
}

// isHubIn reports whether the kakel device runs a hub of r.
func isHubIn(r *network.Roster, device string) bool {
	return slices.ContainsFunc(r.Relays, func(rl network.Relay) bool { return rl.Hub != nil && rl.Hub.Device == device })
}

// writeAgain writes the records of again once more as this kakel's, above every
// revision seen: whoever wrote them may be gone, and each kakel that is left
// takes this copy. One of a kakel that stays is its own to settle.
func (m *Member) writeAgain(again map[string]uint64) {
	var rep SyncReport
	s := &syncer{m: m, rep: &rep}
	if len(again) == 0 {
		return
	}
	if err := s.load(); err != nil {
		log.Printf("network: recover: settle the records changed apart: %v", err)
		return
	}
	for id, rev := range again {
		sl, rec, ok := s.held(id)
		if !ok {
			continue
		}
		if _, err := s.resign(rec, max(rev, rec.Revision)+1, true, sl.Sig); err != nil && !errors.Is(err, network.ErrNotAllowed) {
			log.Printf("network: recover: %s was changed apart, and couldn't be settled: %v", whatRecord(rec), err)
		}
	}
}

// Stop gives the recovery up, or ends it once it is signed. Nothing of it is
// left when nothing was signed. It reports false when a hub may have taken what
// was signed: that is kept, and gone on with at the next start (ResumeRescue).
func (r *Rescue) Stop() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	was := r.ended
	r.ended = true
	if was || r.m == nil {
		return true
	}
	if _, signed := r.m.readRotation(); signed {
		return false
	}
	r.m.abandon()
	r.m = nil
	return true
}

// ErrRescueWaits says that a recovery was signed, and that it isn't known
// whether the hub took it.
var ErrRescueWaits = errors.New("the recovery was signed, and it isn't known whether it was taken")

// Rescuing reports whether a recovery was cut short under root.
func Rescuing(root string) bool { return rescueDir(root) != "" }

// rescueDir is the folder of a recovery cut short, "" for none.
func rescueDir(root string) string {
	entries, err := os.ReadDir(Base(root))
	if err != nil {
		return ""
	}
	for _, e := range entries {
		id, isNew := strings.CutSuffix(strings.TrimPrefix(e.Name(), "."), ".new")
		if !e.IsDir() || !isNew || !network.ValidID(id) {
			continue
		}
		dir := filepath.Join(Base(root), e.Name())
		var info Info
		if b, err := os.ReadFile(filepath.Join(dir, memberFile)); err == nil && json.Unmarshal(b, &info) == nil && info.Recovering {
			return dir
		}
	}
	return ""
}

// signedIn reports whether a recovery cut short in dir was signed.
func signedIn(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, rotationFile))
	return err == nil
}

// RescueSigned reports whether a recovery cut short under root was signed.
func RescueSigned(root string) bool { return signedIn(rescueDir(root)) }

// DropRescue throws a recovery away that was signed, with its new recovery
// code, though a hub may have taken it (ErrRescueKept). It returns the vault's
// item of its admin key, for the caller to remove.
func DropRescue(root string) (adminItem string, err error) {
	dir := rescueDir(root)
	if dir == "" {
		return "", nil
	}
	var info Info
	b, err := os.ReadFile(filepath.Join(dir, memberFile))
	if err == nil {
		err = json.Unmarshal(b, &info)
	}
	if err != nil {
		return "", err
	}
	return info.AdminItem, drop(dir, info.Network)
}

// ResumeRescue goes on with a recovery that kakel stopped in the middle of. It
// returns the kakel when the recovery stands, and nil when nothing was signed,
// or no hub took it: then nothing changed, and its folder is gone. AdminItem is
// the vault's item of its admin key, for the caller to remove then. It fails
// with ErrRescueWaits when that isn't known yet, and ErrNotKept when it stands
// and couldn't be written here.
func ResumeRescue(ctx context.Context, root string) (m *Member, adminItem string, err error) {
	dir := rescueDir(root)
	if dir == "" {
		return nil, "", nil
	}
	if m, err = Open(dir); err != nil {
		return nil, "", err
	}
	adminItem = m.Info.AdminItem
	took, err := m.resumeRescue(ctx)
	if err != nil {
		return nil, adminItem, err
	}
	if !took {
		m.abandon()
		return nil, adminItem, nil
	}
	if err := m.rescued(ctx); err != nil {
		return nil, adminItem, err
	}
	return m, adminItem, nil
}

// resumeRescue finds out whether what a recovery signed stands, and keeps it
// when it does: always when this kakel is the hub now, as nobody else has to
// take it, and otherwise when a hub or relay of the network says so. It is
// thrown away only once each that was given it says that it hasn't got it.
func (m *Member) resumeRescue(ctx context.Context) (bool, error) {
	now, err := m.Roster()
	if err != nil {
		return false, err
	}
	_, in := now.Device(m.Info.Device)
	rot, ok := m.readRotation()
	if !ok {
		return in, nil
	}
	next, err := openSigned(rot.Roster)
	if err != nil {
		m.dropRotation()
		return false, nil
	}
	var from *relay.NetworkClient
	if !in && !isHubIn(next, m.Info.Device) {
		rl, silent := m.whoTook(ctx, now, next, rot)
		switch {
		case rl != nil:
			from = m.clientAs(*rl, m.Keys.Device)
			defer from.Close()
		case len(silent) > 0:
			return false, fmt.Errorf("%w: %s doesn't answer", ErrRescueWaits, strings.Join(silent, ", and "))
		default:
			m.dropRotation()
			return false, nil
		}
	}
	if !in {
		if _, err := m.Store.PutRun(append(slices.Clone(rot.Run), rot.Roster), nil); err != nil {
			return false, fmt.Errorf("%w: %w", ErrNotKept, err)
		}
	}
	if rot.Vouch != nil {
		if err := m.Store.PutVouch(rot.Vouch.Version, rot.Vouch.Sig); err != nil {
			log.Printf("network: recover: keep the new recovery code's vouch: %v", err)
		}
	}
	if from != nil {
		// The records are sealed again below, so they are read first.
		if _, _, err := m.Sync(ctx, from, 0); err != nil {
			log.Printf("network: recover: read the records: %v", err)
		}
		// Those of the computers that went open only with the version before.
		for _, id := range append([]string{rot.Removed}, rot.Also...) {
			if id != "" {
				m.catchUp(ctx, from, now, id, 0)
			}
		}
	}
	if from == nil {
		m.settleRotation()
	} else if !m.finishRotation(ctx, from) {
		log.Printf("network: recovered, but %s didn't take the new data key yet: it is sent again", m.relayAt(from.Addr, from.Pin).Where())
	}
	return true, nil
}

// whoTook asks the hubs and relays that were given what rot signed, the version
// next after now, whether they hold it: it returns one that does, or else those
// that don't answer.
func (m *Member) whoTook(ctx context.Context, now, next *network.Roster, rot rotation) (took *network.Relay, silent []string) {
	rls := slices.Clone(next.Relays)
	for _, rl := range now.Relays {
		// One that the list drops was given it too.
		if next.RelayByPin(rl.Pin) == nil {
			rls = append(rls, rl)
		}
	}
	if len(rot.Given) > 0 {
		rls = slices.DeleteFunc(rls, func(rl network.Relay) bool {
			return !slices.ContainsFunc(rot.Given, func(pin []byte) bool { return bytes.Equal(pin, rl.Pin) })
		})
	}
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	has, said := make([]bool, len(rls)), make([]error, len(rls))
	var wg sync.WaitGroup
	for i, rl := range rls {
		wg.Go(func() {
			c := m.clientAs(rl, m.Keys.Device)
			defer c.Close()
			p, err := c.Rosters(ctx, 0)
			if err != nil && !relay.KeyRefused(err) {
				said[i] = err
			}
			has[i] = err == nil && slices.ContainsFunc(p.Rosters, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, rot.Roster.Data) })
		})
	}
	wg.Wait()
	// One that stays first.
	if i := slices.Index(has, true); i >= 0 {
		return &rls[i], nil
	}
	for i, err := range said {
		if err != nil {
			log.Printf("network: recover: whether %s took what was signed isn't known: %v", rls[i].Where(), err)
			silent = append(silent, rls[i].Where())
		}
	}
	return nil, silent
}
