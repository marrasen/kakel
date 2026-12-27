package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// What Add a phone offers and gives addresses for a phone, it takes back
// when the phone isn't added: a port nobody asked to share stays shared
// with nobody. Only what the page itself made goes, and only while nobody
// else uses it.
//
// Everything works from one note, kept on disk (netmember/phonefor.go): it
// is written before anything is offered, and taken out once the phone is
// added. When the phone isn't, phoneForTake takes back what it says, at
// once for phoneForUndo, or later for phoneForSweep, after a restart too.

// phoneForHere is the note, and how this kakel stands with it.
type phoneForHere struct {
	// note is nil for nothing to take back.
	note *netmember.PhoneForNote
	// by is the page that makes what is noted, or adds the phone, nil once
	// that came to nothing: then it is to be taken back.
	by *phoneAdding
	// taking says it is being taken back now. waits says that it failed a
	// moment ago, asked that a sync came since, and failed counts the times
	// it did in a row.
	taking, waits, asked bool
	failed               int
	// read says the note was read from the disk, so another kakel on this
	// computer may be at work with it. rests says a timer runs for that.
	read, rests bool
}

// phoneForOff is Member.PhoneForOff: a test has a hub keep it waiting.
var phoneForOff = (*netmember.Member).PhoneForOff

// phoneForRests is how old a note read from the disk must be before it is
// taken back by itself. Until then another kakel on this computer may be
// adding the phone.
var phoneForRests = 10 * time.Minute

// phoneForRead reads the note kept for m. One that can't be read is said
// once: it is set aside.
func (a *app) phoneForRead(m *netmember.Member) {
	a.net.phoneFor = phoneForHere{}
	note, err := m.PhoneFor()
	if err != nil {
		why := capital(err.Error()) + ". kakel can't take back by itself what it shared for a phone that wasn't added. " +
			"Look under What your phones can open and Programs this computer shares, and take away what you don't want phones to open."
		a.failed("Check what your phones can open", why)
		return
	}
	a.net.phoneFor.note, a.net.phoneFor.read = note, note != nil
}

// phoneForAgain reads the note again, as another kakel on this computer
// may have taken back what it says, or written its own. It reports whether
// there is one.
func (a *app) phoneForAgain() bool {
	here := &a.net.phoneFor
	if here.note == nil {
		return false
	}
	switch kept, err := a.net.m.PhoneFor(); {
	case err != nil:
		// What is known here still holds.
		log.Printf("network: read again what a phone was to open: %v", err)
	case kept == nil:
		*here = phoneForHere{}
	case !kept.Made.Equal(here.note.Made):
		*here = phoneForHere{note: kept, read: true}
	default:
		// The same note, with what that kakel added to it since.
		here.note = kept
	}
	return here.note != nil
}

// phoneForKeep writes n in place of the note known here, nil for none,
// unless another kakel on this computer has taken it out or written its own.
func (a *app) phoneForKeep(n *netmember.PhoneForNote) error {
	m, here := a.net.m, a.net.phoneFor.note
	if kept, err := m.PhoneFor(); err == nil && here != nil && (kept == nil || !kept.Made.Equal(here.Made)) {
		return nil
	}
	return m.KeepPhoneFor(n)
}

// phoneForNoted changes the note with edit, on disk first: add is about to
// make what it says then. A new note starts with the phones known now.
func (a *app) phoneForNoted(add *phoneAdding, edit func(n *netmember.PhoneForNote)) error {
	here, m := &a.net.phoneFor, a.net.m
	var next netmember.PhoneForNote
	if here.by == add && here.note != nil {
		next = *here.note
	} else {
		if kept, err := m.PhoneFor(); err != nil {
			return err
		} else if kept != nil {
			// Taken back first, the next time Add is pressed.
			*here = phoneForHere{note: kept, read: true}
			return errors.New("another kakel on this computer is adding a phone, or was stopped as it did: try again in a moment")
		}
		r, err := m.Roster()
		if err != nil {
			return err
		}
		next.Made = time.Now().Round(0)
		for _, p := range r.Phones {
			next.Phones = append(next.Phones, p.ID)
		}
	}
	edit(&next)
	if err := m.KeepPhoneFor(&next); err != nil {
		return fmt.Errorf("couldn't note what the phone is to open: %w", err)
	}
	*here = phoneForHere{note: &next, by: add}
	return nil
}

// phoneForSettled takes the note out: the phone is added, or nothing is
// left to take back. Should that fail, the phone added since keeps what is
// noted from going.
func (a *app) phoneForSettled() {
	if err := a.phoneForKeep(nil); err != nil {
		log.Printf("network: note that nothing a phone was to open is to be taken back: %v", err)
	}
	a.net.phoneFor = phoneForHere{}
}

// phoneForUndo takes back what add made, as its phone wasn't added. The
// first step can then be gone back to, and something else picked.
func (a *app) phoneForUndo(add *phoneAdding) {
	add.forDone = false
	here := &a.net.phoneFor
	if here.by != add || a.net.m == nil {
		return
	}
	here.by = nil
	if here.note.Offer == nil && len(here.note.Addrs) == 0 {
		a.phoneForSettled()
		return
	}
	const busy = "Taking back what the phone was to open…"
	a.net.busy = busy
	m, offer := a.net.m, here.note.Offer
	a.phoneForTake(func(portErr, err error) {
		if a.net.busy == busy {
			a.net.busy = ""
		}
		if a.net.m != m {
			return
		}
		if portErr != nil {
			a.failed("Couldn't stop sharing "+offer.Name, capital(portErr.Error())+". Take it away under Programs this computer shares.")
		}
		if err == nil || here.note == nil {
			return
		}
		says := "couldn't take back yet what the phone was to open"
		if open := a.phoneForOpen(here.note.Addrs); open != "" {
			says += ", so your phones can still open " + open
		}
		says += ": " + err.Error() + ". kakel takes it back once your hubs answer and your secrets are unlocked"
		if a.net.adding != add {
			a.failed("Couldn't take back what the phone was to open", capital(says)+".")
			return
		}
		if a.net.form == "phone" && a.net.problem != "" {
			says = a.net.problem + " " + capital(says)
		}
		a.netProblem("phone", errors.New(says))
	})
	a.showNetwork()
}

// phoneForOpen is those of addrs whose port is still offered, in words, ""
// for none: the rest lead nowhere.
func (a *app) phoneForOpen(addrs []network.PhoneAddr) string {
	return phoneForSaid(slices.DeleteFunc(slices.Clone(addrs), func(pa network.PhoneAddr) bool {
		_, ok := a.phonePort(pa.Device, pa.Port)
		return !ok
	}))
}

// phoneForSaid is addrs in words.
func phoneForSaid(addrs []network.PhoneAddr) string {
	var said []string
	for _, pa := range addrs {
		said = append(said, pa.Port+" at "+pa.Addr.String())
	}
	return wordsAnd(said)
}

// phoneForTake takes back what is noted, and then runs done with what kept
// the port, and the addresses, from going, nil for nothing. The note is
// out once every relay says that the addresses are gone, or somebody uses
// or changed them since: then they stay. The port goes either way, unless
// what stays uses it.
func (a *app) phoneForTake(done func(portErr, err error)) {
	here, m := &a.net.phoneFor, a.net.m
	note := here.note
	here.taking = true
	var admin ed25519.PrivateKey
	if v := a.secrets; v != nil && !v.Locked() && len(note.Addrs) > 0 {
		var err error
		if admin, err = a.netAdminKeyBy(v.SecretUnasked); err != nil {
			log.Printf("network: take back what a phone was to open: %v", err)
		}
	}
	var found netmember.PhoneForFound
	var own []netmember.Port
	var portErr error
	took, shut := false, a.net.ports.shut.Load()
	a.netStep(func(ctx context.Context) error {
		var err error
		found, err = phoneForOff(m, ctx, admin, *note)
		if note.Offer != nil && !found.KeepsPort(m.Told().Device, note.Offer.Name) {
			own, took, portErr = m.PhoneForPortOff(*note, shut)
		}
		return err
	}, func(err error) {
		if a.net.m != m || here.note != note {
			// Another network by now, or somebody else was faster.
			done(portErr, err)
			return
		}
		here.taking = false
		if took {
			a.netOwnStore(&own)
			log.Printf("network: this kakel no longer shares %s at %s: the phone it was for wasn't added", note.Offer.Name, note.Offer.Where())
		}
		a.phoneRosterNow(m)
		if err == nil && portErr == nil {
			a.phoneForSettled()
			a.phoneForEnd(*note, found, m.Told().Device)
		} else {
			left := *note
			if note.Offer != nil && portErr == nil && !found.KeepsPort(m.Told().Device, note.Offer.Name) {
				left.Offer = nil
			}
			if kerr := a.phoneForKeep(&left); kerr != nil {
				log.Printf("network: note what a phone was to open: %v", kerr)
			}
			here.note = &left
		}
		done(portErr, err)
		// None after a failure: each sync tries again.
		if took || err == nil {
			go a.netRefresh(a.net.ctx, m, nil, 0)
		}
	})
}

// phoneForEnd logs what became of note as it is done with.
// device is this kakel.
func (a *app) phoneForEnd(note netmember.PhoneForNote, found netmember.PhoneForFound, device string) {
	noted := func(pa network.PhoneAddr) bool {
		return note.Offer != nil && pa.Device == device && pa.Port == note.Offer.Name
	}
	if found.KeepsPort(device, offerName(note)) && !slices.ContainsFunc(note.Addrs, noted) {
		log.Printf("network: this kakel still offers %s: the phone it was for wasn't added, but phones were given an address for it since", note.Offer.Name)
	}
	if found.InUse && len(found.There) > 0 {
		log.Printf("network: phones still reach %s: the phone it was for wasn't added, but another phone was since", phoneForSaid(found.There))
	}
	if len(found.Changed) > 0 {
		log.Printf("network: phones still reach %s: the phone it was for wasn't added, but the address was changed since", phoneForSaid(found.Changed))
	}
	gone := slices.DeleteFunc(slices.Clone(note.Addrs), func(pa network.PhoneAddr) bool {
		return slices.ContainsFunc(found.Changed, func(c network.PhoneAddr) bool { return c.Addr == pa.Addr })
	})
	if len(gone) > 0 && !found.InUse {
		log.Printf("network: phones no longer reach %s: the phone it was for wasn't added", phoneForSaid(gone))
	}
}

// offerName is the port note says was offered, "" for none.
func offerName(note netmember.PhoneForNote) string {
	if note.Offer == nil {
		return ""
	}
	return note.Offer.Name
}

// phoneForSweep takes back what is still noted, when it can without
// asking: the port after a sync, which says whether somebody uses it, and
// the addresses once every relay answers and the secrets are open. With no
// relay synced with, what is known here may be old, and nothing goes. A note
// read from the disk rests for phoneForRests first. After a
// failure it waits phoneSweepAgain, however many syncs come meanwhile, and
// tries again then: phoneSweepTries times by itself, and for a sync. A hub
// that only kept it waiting, cut off for others, is no such failure: the
// next sync that gets through tries again.
func (a *app) phoneForSweep() {
	here, m, r, v := &a.net.phoneFor, a.net.m, a.net.roster, a.secrets
	here.asked = here.waits
	if here.note == nil || here.by != nil || here.taking || here.waits || a.net.adding != nil ||
		m == nil || r == nil || !m.Joined() || a.net.info.Role != network.RoleAdmin || !a.netSynced1() || !a.phoneForAgain() {
		return
	}
	if left := phoneForRests - time.Since(here.note.Made); here.read && left > 0 && left <= phoneForRests {
		if !here.rests {
			here.rests = true
			a.after(a.net.ctx, left, func() {
				if a.net.m == m {
					here.rests = false
					a.phoneForSweep()
				}
			})
		}
		return
	}
	ready := v != nil && !v.Locked() && !slices.ContainsFunc(r.Relays, func(rl network.Relay) bool {
		h := a.net.relays[rl.Address]
		return h == nil || !h.reached
	})
	if here.note.Offer == nil && !ready {
		return
	}
	a.phoneForTake(func(portErr, err error) {
		if portErr == nil && (err == nil || !ready) {
			return
		}
		if a.net.m != m || here.note == nil {
			return
		}
		log.Printf("network: take back what a phone was to open: %v", strings.ReplaceAll(errors.Join(portErr, err).Error(), "\n", "; "))
		here.failed++
		if portErr == nil && errors.Is(err, netmember.ErrKeptWaiting) {
			// A hub that kept this kakel waiting is synced in full at once
			// (Turns.OnLeft), and the sync that gets through tries again:
			// waiting a minute for it would leave open all that while what
			// nobody asked to open. Should no sync get through, it is tried
			// again in a minute all the same.
			a.after(a.net.ctx, phoneSweepAgain, func() {
				if a.net.m == m && !here.waits && here.failed <= phoneSweepTries {
					a.phoneForSweep()
				}
			})
			return
		}
		here.waits, here.asked = true, false
		a.after(a.net.ctx, phoneSweepAgain, func() {
			if a.net.m != m {
				return
			}
			here.waits = false
			if here.asked || here.failed <= phoneSweepTries {
				a.phoneForSweep()
			}
		})
	})
}
