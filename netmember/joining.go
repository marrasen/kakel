package netmember

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// ApproveLate is how long after its invite ran out a kakel may still be let
// in: somebody said yes in time, and is opening their secrets.
const ApproveLate = 5 * time.Minute

// waitsAfter is how long after the invite ran out a joining kakel still waits,
// where the other one keeps to ApproveLate. oldWaitsAfter is the same for
// another kakel that is older than the four words, and doesn't.
const (
	waitsAfter    = ApproveLate + time.Minute
	oldWaitsAfter = time.Hour
)

// deafFor is how long after its invite ran out a join is kept while a relay
// that may know of a yes doesn't answer.
const deafFor = 24 * time.Hour

// refusedAfter is how many times in a row the relay must say that the invite is
// closed, with this kakel not in the roster, before the join counts as refused.
// The one that lets it in closes the invite too, a moment after.
const refusedAfter = 3

// ErrWithdrawn says that the kakel that asked to join took it back.
var ErrWithdrawn = errors.New("the join was cancelled on the computer that asked")

// ErrStaysAsked says that a join couldn't be taken back.
var ErrStaysAsked = errors.New("the network wasn't told that this join is cancelled")

// NoAnswerError says that no relay an invite names answered as this kakel tried
// to join.
type NoAnswerError struct {
	Invite network.Invite
	Err    error
}

func (e *NoAnswerError) Error() string {
	return "nothing that the invite names answered: " + e.Err.Error()
}

func (e *NoAnswerError) Unwrap() error { return e.Err }

// JoinStand is how a join stands.
type JoinStand int

// The stands of a join.
const (
	// JoinWaits says that nobody has answered yet.
	JoinWaits JoinStand = iota
	// JoinIn says that this kakel is in the network.
	JoinIn
	// JoinRefused says that somebody said no, or that the invite was closed.
	JoinRefused
	// JoinRanOut says that nobody answered while the invite was good.
	JoinRanOut
	// JoinReplaced says that this join is no longer here: another kakel on this
	// computer gave it up, or put a newer one in its place.
	JoinReplaced
	// JoinRemoved says that this kakel was let in, and taken out again before
	// it had its key (removedUnheard). RemovedByCode says by whom.
	JoinRemoved
)

// RemovedByCode reports whether the join ended as JoinRemoved, and the recovery
// code signed the version that took this kakel out: the recovery sheet did,
// where JoinRemoved is otherwise an admin's doing.
func (m *Member) RemovedByCode() bool { return m.removedByCode.Load() }

// inviteClient is a client of the relay rl with the invite's own key.
func inviteClient(rl network.Relay, inv network.Invite) *relay.NetworkClient {
	return hubClient(rl, inv.EnrolKey(), inv.DoorKey, inv.LANOf(rl.Address), false, nil)
}

// unknownKey reports whether err is a relay that doesn't know the key it was
// asked with, or the invite.
func unknownKey(err error) bool { return notHere(err) || relay.KeyRefused(err) }

// StandOfJoin asks once how the join stands, and sends the enrolment if kakel
// ended before it was sent. An error is something a person should know of, and
// the join still stands as it says.
func (m *Member) StandOfJoin(ctx context.Context, now time.Time) (JoinStand, error) {
	if !m.Here() {
		return JoinReplaced, nil
	}
	st, err := m.standOfJoin(ctx, now)
	if (st == JoinRefused || st == JoinRanOut || st == JoinRemoved) && !m.Here() {
		// Why it was closed is then that it was given up here.
		return JoinReplaced, nil
	}
	return st, err
}

func (m *Member) standOfJoin(ctx context.Context, now time.Time) (JoinStand, error) {
	in, refused, err := m.approved(ctx)
	if in {
		return JoinIn, err
	}
	if errors.Is(err, ErrNotOurs) {
		return JoinReplaced, nil
	}
	if _, listed := m.Device(); listed {
		// Let in, and only its key is on the way: unless it was taken out again
		// meanwhile, and the hubs refuse its key.
		if !refused {
			m.refusedSeen = 0
			return JoinWaits, err
		}
		if m.refusedSeen++; m.refusedSeen < refusedAfter {
			return JoinWaits, err
		}
		m.refusedSeen = 0
		if m.removedUnheard(ctx) {
			return JoinRemoved, nil
		}
		return JoinWaits, err
	}
	j := m.Joining()
	if j == nil {
		return JoinIn, nil
	}
	if m.GaveUp(now) {
		// Somebody may have said yes while this kakel was off, and it can't
		// hear of it now.
		if now.Before(time.Unix(j.Expires, 0).Add(deafFor)) && !m.knownNowhere(ctx) {
			return JoinWaits, err
		}
		return JoinRanOut, nil
	}
	inv, bad := network.ParseInvite(j.Invite)
	if bad != nil {
		return JoinWaits, errors.Join(err, bad)
	}
	closed := false
	// A relay keeps what was sent in memory alone. So one that was away is sent it
	// again: it may have started anew.
	send := len(j.Sealed) > 0 && !(j.Sent && m.there)
	m.there = true
	for _, rl := range inv.Relays {
		c := inviteClient(rl, inv)
		each, cancel := context.WithTimeout(ctx, answerWithin)
		var asked error
		if send {
			if asked = c.SendEnrolment(each, inv.ID(), j.Sealed); asked == nil || relay.AnsweredStatus(asked) == http.StatusConflict {
				m.sent()
				asked = nil
			}
		} else {
			_, asked = c.Rosters(each, 0)
		}
		cancel()
		c.Close()
		if ctx.Err() != nil {
			return JoinWaits, err
		}
		closed = closed || relay.AnsweredStatus(asked) == http.StatusGone
		m.there = m.there && asked == nil
	}
	if !closed {
		m.closedSeen = 0
		return JoinWaits, err
	}
	if m.closedSeen++; m.closedSeen < refusedAfter {
		return JoinWaits, err
	}
	if m.removedUnheard(ctx) {
		return JoinRemoved, nil
	}
	return JoinRefused, nil
}

// removedUnheard reports whether this kakel, whose join waits, was let in and
// taken out again before it had its key: the invite is used up then as well,
// and the hubs refuse its key. A relay of the roster that refuses its key hands
// it the versions that did both (relay.NetworkClient.RemovalAfter), from after
// the invite's, each checked here along the chain held (provesRemoved).
func (m *Member) removedUnheard(ctx context.Context) bool {
	signed, rs, err := m.chain()
	if err != nil {
		log.Printf("network: join: read the roster held to check a removal: %v", err)
		return false
	}
	for _, rl := range rs[len(rs)-1].Relays {
		c := m.ClientOf(rl)
		var proof []network.SignedRoster
		err := Part(ctx, answerWithin, rl.Address, func(ctx context.Context) (err error) {
			proof, err = c.RemovalAfter(ctx, rs[0].Version)
			return err
		})
		c.Close()
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			log.Printf("network: join: ask the hub at %s whether this kakel was removed: %v", rl.Where(), err)
			continue
		}
		if removed, byCode := provesRemoved(signed, rs, proof, m.Info.Device); removed {
			m.removedByCode.Store(byCode)
			return true
		}
		log.Printf("network: join: the hub at %s says that this kakel was removed, and its %d roster versions don't prove it", rl.Where(), len(proof))
	}
	return false
}

// provesRemoved reports whether proof, checked along the chain held (signed and
// rs, from the invite's roster up), takes the device out after it was let in,
// and whether the recovery code signed the version that did. One does that
// leaves the device out and follows one that lists it. So does one the code
// signed that leaves it out, where a version on another line, at its height or
// above, lists it: the version that let it in is one the sheet dropped. Only
// versions an admin signed count, so a hub makes none up.
func provesRemoved(signed []network.SignedRoster, rs []*network.Roster, proof []network.SignedRoster, device string) (removed, byCode bool) {
	type node struct {
		r      *network.Roster
		parent *node
		signer []byte
	}
	var nodes []*node
	byHash := map[string]*node{}
	add := func(n *node) {
		nodes = append(nodes, n)
		byHash[string(n.r.Hash())] = n
	}
	for i, r := range rs {
		n := &node{r: r, signer: signed[i].Signer}
		if i > 0 {
			n.parent = nodes[i-1]
		}
		add(n)
	}
	// By height, so that the one each follows is checked before it.
	type next struct {
		sr network.SignedRoster
		r  *network.Roster
	}
	var nexts []next
	for _, sr := range proof {
		if r, err := openSigned(sr); err == nil {
			nexts = append(nexts, next{sr, r})
		}
	}
	slices.SortStableFunc(nexts, func(a, b next) int { return cmp.Compare(a.r.Version, b.r.Version) })
	for _, nx := range nexts {
		parent := byHash[string(nx.r.Prev)]
		if parent == nil || byHash[string(nx.r.Hash())] != nil {
			continue
		}
		r, err := network.Verify(parent.r, nx.sr)
		if err != nil {
			continue
		}
		add(&node{r: r, parent: parent, signer: nx.sr.Signer})
	}
	in := func(r *network.Roster) bool { _, ok := r.Device(device); return ok }
	// at is n's version at height v, or below it.
	at := func(n *node, v uint64) *node {
		for n != nil && n.r.Version > v {
			n = n.parent
		}
		return n
	}
	for _, n := range nodes {
		if n.parent == nil || in(n.r) {
			continue
		}
		code := n.parent.r.IsRecoveryKey(n.signer)
		if in(n.parent.r) {
			return true, code
		}
		if !code {
			continue
		}
		for _, l := range nodes {
			if in(l.r) && l.r.Version >= n.r.Version && at(l, n.r.Version) != n {
				return true, true
			}
		}
	}
	return false, false
}

// knownNowhere reports whether every relay answers, and none knows this kakel.
func (m *Member) knownNowhere(ctx context.Context) bool {
	rls, err := m.Relays()
	if err != nil {
		return false
	}
	for _, rl := range rls {
		c := m.ClientOf(rl)
		each, cancel := context.WithTimeout(ctx, answerWithin)
		_, err := c.Rosters(each, 0)
		cancel()
		c.Close()
		if !unknownKey(err) {
			return false
		}
	}
	return true
}

// sent notes that the enrolment is on a relay. Not kept, as on a full disk, it costs
// nothing but sending it once more.
func (m *Member) sent() {
	if j := m.Joining(); j == nil || j.Sent {
		return
	}
	m.Change(func(i *Info) {
		if i.Joining != nil {
			j := *i.Joining
			j.Sent = true
			i.Joining = &j
		}
	})
	if err := m.ours(m.saveLocked); err != nil {
		log.Printf("network: note that the join is sent: %v", err)
	}
}

// Withdraw takes a join that waits back, so that the kakel that made the
// invite stops asking about it. With ErrStaysAsked nothing was told, as
// the relays are away or older than this.
func (m *Member) Withdraw(ctx context.Context) error {
	j := m.Joining()
	if j == nil {
		return ErrInNetwork
	}
	inv, err := network.ParseInvite(j.Invite)
	if err != nil {
		return err
	}
	return withdraw(ctx, inv)
}

func withdraw(ctx context.Context, inv network.Invite) error {
	var errs []error
	did := false
	for _, rl := range inv.Relays {
		c := inviteClient(rl, inv)
		each, cancel := context.WithTimeout(ctx, answerWithin)
		err := c.CloseInvite(each, inv.ID())
		cancel()
		c.Close()
		if ref, ok := errors.AsType[*relay.NetRefusedError](err); ok && (ref.Why == relay.InviteClosed || ref.Why == relay.InviteWithdrawn) {
			// Closed, or taken back already: nobody is asked any more. One that is
			// used up may have been said yes to.
			err = nil
		}
		did = did || err == nil
		if err != nil {
			errs = append(errs, err)
		}
	}
	if did {
		return nil
	}
	return errors.Join(append([]error{ErrStaysAsked}, errs...)...)
}

// Asking is a kakel that asks to be let in.
type Asking struct {
	network.Enrolment
	// Words are the four words that it shows, "" for one that is older than
	// them: it shows its device key's fingerprint.
	Words string
}

// Asked fetches what a joining kakel sent for the invite and opens it, which
// uses the invite up. It is false while none has been sent. With ErrWithdrawn it
// was sent and taken back.
func (m *Member) Asked(ctx context.Context, inv network.Invite, now time.Time) (Asking, bool, error) {
	e, sealed, err := m.enrolment(ctx, inv.ID(), now)
	if err != nil || sealed == nil {
		return Asking{}, false, err
	}
	words, err := inv.JoinWords(inv.String(), sealed)
	if err != nil {
		return Asking{}, false, err
	}
	return Asking{Enrolment: e, Words: words}, true, nil
}

// TakenBack reports whether the kakel that asked with the invite id took it
// back.
func (m *Member) TakenBack(ctx context.Context, id string) bool {
	_, err := m.sealedFor(ctx, id)
	return errors.Is(err, ErrWithdrawn)
}

// DropHalfJoined removes what a kakel that ended in the middle of joining,
// making or leaving a network left behind. It was never a network, and no other kakel knows
// its keys. A recovery cut short isn't touched, and neither is one that may be
// going on now.
func DropHalfJoined(root string, now time.Time) error {
	entries, err := os.ReadDir(Base(root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), ".") && strings.HasSuffix(e.Name(), goneSuffix) {
			gone := filepath.Join(Base(root), e.Name())
			if back, err := putBack(root, gone); back || err != nil {
				errs = append(errs, err)
				continue
			}
			// kakel ended as this went.
			errs = append(errs, removeFolder(gone))
			continue
		}
		id, isNew := strings.CutSuffix(strings.TrimPrefix(e.Name(), "."), ".new")
		if !e.IsDir() || !isNew || !network.ValidID(id) {
			continue
		}
		if at, err := e.Info(); err != nil || now.Sub(at.ModTime()) < halfJoinedAfter {
			continue
		}
		dir := filepath.Join(Base(root), e.Name())
		b, err := readShared(filepath.Join(dir, memberFile))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var info Info
		if err == nil && (json.Unmarshal(b, &info) != nil || info.Recovering) {
			continue
		}
		if there(filepath.Join(Base(root), id)) {
			// The key in the keyring is that network's.
			err = os.RemoveAll(dir)
		} else {
			err = drop(dir, id)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// halfJoinedAfter is how old a folder half made must be to count as left
// behind: another kakel of this user may be making it.
const halfJoinedAfter = 10 * time.Minute
