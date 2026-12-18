package app

import (
	"bytes"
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
	"github.com/marrasen/kakel/secrets"
)

// What is left of a phone that was not added, or is in the network no
// more, is cleaned up here, and nowhere else: the phone in the network,
// and its key in the secrets.
//
// A phone whose adding was cut short is noted on disk
// (netmember/phoneadding.go), so kakel takes it off the network and
// deletes its key, after a restart too. A key in the secrets whose phone
// nobody knows is deleted as well, and so is the old key of a phone that
// was given a new one. A key goes only once every relay
// has answered and none of them, nor any kakel's records, has the phone
// (Member.PhoneOff). Until then it stays: a phone in the network with no
// key would keep its place there, and nobody could show its codes.
//
// It needs the secrets open and every relay reached, so it is tried as
// each of those comes about: as the secrets are unlocked and after each
// sync. It asks for nothing: locked secrets wait until they are next
// unlocked.

// phoneSweepAgain is how long after a clean-up that failed the next is
// tried, phoneSweepTries times, and then at the next sync.
var phoneSweepAgain = time.Minute

const phoneSweepTries = 3

// phoneKeyRests is how old a key with no note must be before it is taken
// for one left over: another kakel program with this one's folders may be
// adding its phone this minute.
var phoneKeyRests = time.Hour

// phoneLeft is a phone to clean up after: started says its adding was
// cut short, so it is taken off the network too, key is the public key it
// was started with, and items are its keys in the secrets.
type phoneLeft struct {
	id, name, key string
	started       bool
	items         []string
	// named says its record is left, of a removal whose answer was lost: it
	// goes first.
	named bool
	// old is the public key of a key in the secrets that the phone has no
	// more, since it was given a new one: only that key goes.
	old []byte
}

func (p phoneLeft) note() netmember.AddingPhone {
	return netmember.AddingPhone{ID: p.id, Name: p.name, Key: p.key}
}

// phoneNotes reads which phones' adding was started and not finished,
// for the list of phones and the clean-up.
func (a *app) phoneNotes() {
	a.net.phonesStarted = nil
	if a.net.m == nil || !a.net.m.Joined() {
		return
	}
	ps, err := a.net.m.PhonesAdding()
	if err != nil {
		log.Printf("network: the phones being added: %v", err)
	}
	a.net.phonesStarted = ps
}

// phoneCutShort reports whether the phone id is one whose adding was cut
// short, and not one being added now.
func (a *app) phoneCutShort(id string) bool {
	return !a.phoneMakes(id) &&
		slices.ContainsFunc(a.net.phonesStarted, func(p netmember.AddingPhone) bool { return p.ID == id })
}

// phoneSweep cleans up after the phones left over, when it can without
// asking. It costs nothing while there are none.
func (a *app) phoneSweep() {
	m, v, r := a.net.m, a.secrets, a.net.roster
	if m == nil || r == nil || !m.Joined() || a.net.info.Role != network.RoleAdmin || a.net.sweeping || v == nil || v.Locked() {
		return
	}
	a.phoneTidy(m, v)
	left := a.phonesLeft(v)
	forLeft := len(a.net.forLeft) > 0 && a.net.adding == nil && a.net.busy == ""
	if len(left) == 0 && !forLeft {
		return
	}
	for _, rl := range r.Relays {
		if h := a.net.relays[rl.Address]; h == nil || !h.reached {
			return
		}
	}
	admin, err := a.netAdminKeyBy(v.SecretUnasked)
	if err != nil {
		log.Printf("network: clean up after the phones not added: %v", err)
		return
	}
	if forLeft {
		a.phoneForSweep(m)
	}
	if len(left) == 0 {
		return
	}
	a.net.sweeping = true
	var gone, taken []phoneLeft
	a.netStep(func(ctx context.Context) error {
		var errs []error
		for _, p := range left {
			off := func() error { return m.PhoneOff(ctx, admin, p.note(), p.started) }
			switch {
			case p.old != nil:
				off = func() error { return m.PhoneKeyUnused(ctx, p.old) }
			case p.named:
				off = func() error { return m.PhoneGone(ctx, p.id) }
			}
			switch err := off(); {
			case err == nil:
				gone = append(gone, p)
			case errors.Is(err, netmember.ErrPhoneTaken):
				taken = append(taken, p)
			case !p.started && errors.Is(err, netmember.ErrPhoneKnown):
				// Somebody's phone after all: its key stays.
			default:
				errs = append(errs, fmt.Errorf("%s: %w", p.name, err))
			}
		}
		return errors.Join(errs...)
	}, func(err error) {
		a.net.sweeping = false
		if a.net.m != m {
			return
		}
		if len(gone) > 0 {
			a.phoneRosterNow(m)
		}
		for _, p := range gone {
			if a.phoneKeyOff(m, p) {
				if p.old != nil {
					log.Printf("network: the phone %s has another key now, so its old one is out of your secrets", p.name)
					continue
				}
				log.Printf("network: no relay has the phone %s, so its key is out of your secrets", p.name)
			}
		}
		for _, p := range taken {
			log.Printf("network: the phone %s was given a new key since its adding was cut short, so it stays", p.name)
			if err := m.PhoneSettled(p.id); err != nil {
				log.Printf("network: the phones being added: %v", err)
			}
		}
		if len(taken) > 0 {
			a.phoneNotes()
			a.showNetwork()
		}
		if err == nil {
			a.net.sweepFailed = 0
			return
		}
		log.Printf("network: clean up after a phone that wasn't added: %s", strings.ReplaceAll(err.Error(), "\n", "; "))
		if a.net.sweepFailed++; a.net.sweepFailed <= phoneSweepTries {
			a.after(a.net.ctx, phoneSweepAgain, a.phoneSweep)
		}
	})
}

// after runs do on the program's goroutine in d, unless ctx ends first.
func (a *app) after(ctx context.Context, d time.Duration, do func()) {
	go func() {
		if !sleepFor(ctx, d) {
			return
		}
		select {
		case a.events <- do:
		case <-ctx.Done():
		}
	}()
}

// phonesLeft are the phones to clean up after: those whose adding was
// cut short, and the phone keys in v of this network whose phone this
// kakel knows nothing of, or which its phone has no more. One being added
// or given a new key now is neither. Of the keys with no note, only those
// this kakel made count: another kakel with these secrets may have added a
// phone that no relay has told this one of, as after a relay is put back
// from an old copy. They rest first, but for a phone this kakel saw leave.
func (a *app) phonesLeft(v *secrets.Vault) []phoneLeft {
	var out []phoneLeft
	for _, p := range a.net.phonesStarted {
		if a.phoneCutShort(p.ID) {
			out = append(out, phoneLeft{id: p.ID, name: p.Name, key: p.Key, started: true})
		}
	}
	items, err := v.Items()
	if err != nil {
		return nil
	}
	for _, it := range items {
		// A key that doesn't say its network is nobody's to delete.
		if it.Kind != secrets.PhoneKey || it.Phone == "" || a.phoneMakes(it.Phone) || it.Network != a.net.info.Network {
			continue
		}
		i := slices.IndexFunc(out, func(p phoneLeft) bool { return p.id == it.Phone && p.old == nil })
		if i < 0 {
			p, in := a.net.roster.Phone(it.Phone)
			b, named := a.net.phoneNames[it.Phone]
			rested := a.net.phoneList.gone[it.Phone] || time.Since(it.Made) >= phoneKeyRests
			if it.Device != a.net.info.Device || !rested {
				continue
			}
			if in {
				if pub := phoneItemKey(v, it.ID); pub != nil && !bytes.Equal(pub, p.WireGuard) {
					out = append(out, phoneLeft{id: it.Phone, name: a.phoneNameOf(it.Phone), old: pub, items: []string{it.ID}})
				}
				continue
			}
			if named && b.KeptBy != a.net.info.Device {
				continue
			}
			out = append(out, phoneLeft{id: it.Phone, name: strings.TrimPrefix(it.Name, phoneKeyName("")), named: named})
			i = len(out) - 1
		}
		out[i].items = append(out[i].items, it.ID)
	}
	return out
}

// phoneKeyName is what the key of the phone called name is called in the
// secrets.
func phoneKeyName(name string) string { return "Phone key: " + name }

// phoneKeyOff deletes the keys of p, a phone PhoneOff says is nowhere,
// and then its note, and reports whether it did. Where the secrets are
// locked again the note stays, and the next clean-up does both.
func (a *app) phoneKeyOff(m *netmember.Member, p phoneLeft) bool {
	v := a.secrets
	if len(p.items) > 0 && (v == nil || v.Locked()) {
		log.Printf("network: the key of the phone %s stays in your secrets until you next unlock them", p.name)
		return false
	}
	for _, it := range p.items {
		if err := v.Remove(it); err != nil && !errors.Is(err, secrets.ErrNoSuchItem) {
			log.Printf("network: take the key of the phone %s out of your secrets: %v", p.name, err)
			return false
		}
	}
	if p.started {
		if err := m.PhoneSettled(p.id); err != nil {
			log.Printf("network: the phones being added: %v", err)
		}
		a.phoneNotes()
	}
	a.showVault()
	return true
}

// phoneRosterNow takes what m holds now, after a change of its own.
func (a *app) phoneRosterNow(m *netmember.Member) {
	if a.net.m != m {
		return
	}
	if r, err := m.Roster(); err == nil {
		a.netKnows(r, m.Names())
	}
}

// phoneUndo takes back the adding of p, for why, or because the page
// closed when why is nil. tried says a version with the phone may have
// reached a relay: then it is taken off each, and its key goes only once
// none has it. Where that can't be known yet the key stays, the problem
// says so, and phoneSweep finishes it.
func (a *app) phoneUndo(add *phoneAdding, m *netmember.Member, admin ed25519.PrivateKey, p phoneLeft, tried bool, why error) {
	said := func(off error) {
		a.net.phoneMaking = ""
		a.net.busy = ""
		a.phoneRosterNow(m)
		if off == nil {
			a.phoneKeyOff(m, p)
		} else {
			log.Printf("network: take the phone %s off again: %v", p.name, off)
		}
		a.phoneNotes()
		const later = "It may still be in the network. kakel keeps its key, and takes both away once every relay answers and your secrets are unlocked"
		open := a.net.adding == add
		switch {
		case why == nil && off == nil:
			log.Printf("network: Add a phone was closed, so %s was not added", p.name)
		case why == nil:
			a.failed("Couldn't take "+p.name+" off again yet", "Add a phone was closed while "+p.name+" was being added. "+later+".")
		case open && off == nil:
			a.netProblem("phone", fmt.Errorf("couldn't add %s: %w", p.name, why))
		case open:
			a.netProblem("phone", fmt.Errorf("couldn't add %s: %w. %s", p.name, why, later))
		case off == nil:
			a.failed("Couldn't add "+p.name, capital(why.Error())+".")
		default:
			a.failed("Couldn't add "+p.name, capital(why.Error())+". "+later+".")
		}
		add.forWorks = false
		a.phoneForUndo(add)
	}
	if !tried {
		said(nil)
		return
	}
	a.net.busy = "Taking " + p.name + " off again…"
	a.netStep(func(ctx context.Context) error { return m.PhoneOff(ctx, admin, p.note(), true) }, said)
}
