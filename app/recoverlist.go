package app

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// The list that a recovery signs (sheetlist.go), and what it says besides: that
// this computer becomes the hub, in whose place and where, or which hub stays.
// What the sheet signs is what was shown, so all of that is settled here, before
// its user sees it.

// recoverAs is what this computer becomes as the list is signed.
type recoverAs struct {
	// state is how far the recovery was as the list was made.
	state netmember.RescueState
	// old is the hub whose place this computer takes, with no address for none.
	// With a hub or relay that still runs (state.Through) it does so only once
	// its user unticks that.
	old network.Relay
	// hosts and port are where it is the hub then. copied says that hosts are
	// from a copy, as the sheet says none, and theirs is what a copy says when
	// the sheet says another: whoever stole a computer may have changed that.
	hosts  []string
	port   int
	copied bool
	theirs []string
}

// recoverLook asks r for the list, and settles what this computer becomes: paper
// is what its user typed of the sheet, and port that of the hub here. It runs
// off the program's goroutine.
func recoverLook(ctx context.Context, r *netmember.Rescue, paper network.Sheet, port int) (look netmember.SheetLook, as recoverAs, err error) {
	for range 4 {
		as = recoverAs{state: r.State(), port: port, hosts: slices.Clone(paper.Hosts)}
		but := ""
		if lives := as.state.Through; len(lives.Pin) == 0 {
			as.old, _ = r.Old(paper.SheetFacts)
			but = as.old.Address
		} else if lives.Hub != nil {
			as.old = lives
		}
		if look, err = r.Look(ctx, but); err != nil {
			return look, as, err
		}
		// A hub may have had a newer list, where another is the hub.
		old, _ := r.Old(paper.SheetFacts)
		if bytes.Equal(r.State().Through.Pin, as.state.Through.Pin) && (but == "" || old.Address == but) {
			break
		}
	}
	if as.old.Hub != nil {
		switch theirs := as.old.Hub.Hosts; {
		case len(as.hosts) == 0:
			as.hosts, as.copied = slices.Clone(theirs), len(theirs) > 0
		case len(theirs) > 0 && !slices.Equal(theirs, as.hosts):
			as.theirs = slices.Clone(theirs)
		}
	}
	return look, as, nil
}

// signs reports whether this computer becomes the hub with look, as its user
// ticked it, and the address of the one whose place it takes, "" for none: it
// does when no hub or relay stays that runs.
func (as recoverAs) signs(look netmember.SheetLook) (here bool, old string) {
	if len(as.state.Through.Pin) == 0 {
		return true, as.old.Address
	}
	out := slices.Concat(look.Silent, look.Refuse)
	for _, w := range look.Rows {
		if w.Kind != netmember.SheetHub || !w.In || !w.Keep || slices.ContainsFunc(out, func(rl network.Relay) bool { return bytes.Equal(rl.Pin, w.Hub.Pin) }) {
			continue
		}
		if w.Hub.Hub != nil && w.Hub.Hub.Device != "" {
			// It goes with the computer that it is on.
			if on := look.Row(w.Hub.Hub.Device); on != nil && !on.Keep {
				continue
			}
		}
		return false, ""
	}
	return true, as.old.Address
}

// hub is this computer, device, as the hub srv at port.
func (as recoverAs) hub(srv *relay.NetworkServer, device string, port int) network.Relay {
	rl := network.Relay{Address: network.HubAddress(), Pin: srv.Pin(), Hub: &network.Hub{Device: device, Port: port, Hosts: slices.Clone(as.hosts)}}
	if key, ok := srv.WireGuardKey(); ok {
		rl.WireGuard = &network.RelayWG{Key: key[:], Port: port}
	}
	return rl
}

// where says where this computer is the hub, to go on a sentence with.
func (as recoverAs) where() string {
	port := ", UDP port " + strconv.Itoa(as.port)
	if len(as.hosts) == 0 {
		return "at home only" + port
	}
	return "at " + wordsAnd(as.hosts) + port
}

// notes say where that address is from.
func (as recoverAs) notes() (out []string) {
	if as.copied {
		out = append(out, "The address is from the copy of the network, as your sheet says none: check that it is yours")
	}
	if len(as.theirs) > 0 {
		out = append(out, "The network says "+wordsAnd(as.theirs)+", which isn't what your sheet says, so it isn't used",
			"Did you move the hub there? Then Cancel, and change the address in the sheet that you typed")
	}
	return out
}

// recoverRows are the rows of look, with what this computer becomes.
func (a *app) recoverRows(look netmember.SheetLook, as recoverAs, now time.Time) []AskRow {
	rows := a.sheetRows(look, "", now)
	at := -1
	if as.old.Address != "" {
		at = slices.IndexFunc(rows, func(r AskRow) bool { return r.ID == as.old.Address })
	}
	if lives := as.state.Through; len(lives.Pin) > 0 {
		if at < 0 {
			at = slices.IndexFunc(rows, func(r AskRow) bool { return r.ID == lives.Address })
		}
		if at >= 0 {
			says := []string{"It still runs, and stays"}
			if a.hub.srv != nil {
				says = append(says, "Untick it, and this computer becomes the hub, "+as.where())
				says = append(says, as.notes()...)
			}
			rows[at].Detail = strings.TrimSpace(sentences(says) + " " + rows[at].Detail)
		}
		return rows
	}
	says := []string{"It becomes the network's hub, " + as.where()}
	if as.old.Address != "" {
		was := "the hub at " + as.old.Where()
		if d := as.old.Hub.Device; d != "" {
			was = "the hub on " + a.kakelCalled(d)
		}
		says = []string{"It takes the place of " + was + ", " + as.where()}
	}
	says = append(says, as.notes()...)
	if as.state.Hubless {
		says = append(says, "The network had only a relay, so your other computers don't find this one by themselves. Each has to leave the network, and be invited again")
	}
	head := ""
	if at >= 0 {
		head = rows[at].Head
		rows = slices.Delete(rows, at, at+1)
	}
	if at >= 0 && at < len(rows) && rows[at].Head == "" {
		rows[at].Head = head
	}
	if len(rows) > 0 && rows[0].Head == "" {
		rows[0].Head = "In the network"
	}
	return slices.Insert(rows, 0, AskRow{ID: "hub here", Head: "New in the network", Label: "This computer, as the hub", Detail: sentences(says), Ticked: true, Fixed: true})
}

// recoverListWords say over the list why some in it have no name, "" when none
// lacks one for that.
func (a *app) recoverListWords(look netmember.SheetLook, as recoverAs) string {
	if len(as.state.Nameless) == 0 || !slices.ContainsFunc(look.Rows, func(w netmember.SheetRow) bool {
		return w.Kind == netmember.SheetKakel && w.In && !w.Fixed && a.newsName(w.ID) == ""
	}) {
		return ""
	}
	return "Some computers have no name here. What runs at " + wordsAnd(as.state.Nameless) +
		" gives the names only once this computer is in the network, as an older kakel does. Can't you tell which are lost? " +
		"Then leave all ticked, and remove the lost ones afterwards, when the names are here. Until then they are in the network still."
}
