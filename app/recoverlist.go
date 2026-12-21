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
	// alive are the hubs and relays of the list that gave the network and
	// answered as it was made. This computer is the hub once none of them stays.
	alive []network.Relay
	// old is the hub whose place this computer takes then, with no address for
	// none.
	old network.Relay
	// hosts and port are where it is the hub then. copied says that hosts are
	// from a copy, as the sheet says none, and theirs is what a copy says when
	// the sheet says another: whoever stole a computer may have changed that.
	hosts  []string
	port   int
	copied bool
	theirs []string
}

// errSilent says that each hub and relay that gave the network is silent as the
// list is made, or refuses the sheet now: whether one stays can't be said then.
type errSilent struct {
	state   netmember.RescueState
	refuses bool
}

func (e *errSilent) Error() string {
	if e.refuses {
		return throughWords(e.state) + " doesn't take the recovery sheet now"
	}
	return throughWords(e.state) + " doesn't answer now"
}

func samePin(pin []byte) func(network.Relay) bool {
	return func(rl network.Relay) bool { return bytes.Equal(rl.Pin, pin) }
}

// recoverLook asks r for the list, and settles what this computer becomes: paper
// is what its user typed of the sheet, port that of the hub here, and gone the
// hubs and relays that its user said are gone for good. The error is an
// errSilent when those that gave the network are silent now. It runs off the
// program's goroutine.
func recoverLook(ctx context.Context, r *netmember.Rescue, paper network.Sheet, port int, gone []network.Relay) (look netmember.SheetLook, as recoverAs, err error) {
	// place is the hub whose place this computer takes when none lives: one that
	// its user said is gone, or the one that the sheet says.
	place := func() network.Relay {
		rl, _ := r.Old(paper.SheetFacts)
		if m := r.Member(); m != nil {
			if now, err := m.Roster(); err == nil {
				for _, g := range gone {
					if at := now.RelayByPin(g.Pin); at != nil && at.Hub != nil {
						return *at
					}
				}
			}
		}
		return rl
	}
	for range 4 {
		as = recoverAs{state: r.State(), port: port, hosts: slices.Clone(paper.Hosts)}
		but := ""
		if len(as.state.Living) == 0 {
			as.old = place()
			but = as.old.Address
		}
		if look, err = r.Look(ctx, but); err != nil {
			return look, as, err
		}
		// A hub may have had a newer list, where another is the hub.
		if now := r.State(); slices.EqualFunc(now.Living, as.state.Living, func(a, b network.Relay) bool { return bytes.Equal(a.Pin, b.Pin) }) &&
			(but == "" || place().Address == but) {
			as.state = now
			break
		}
	}
	if len(as.state.Living) > 0 {
		out := slices.Concat(look.Silent, look.Refuse)
		for _, w := range look.Rows {
			if w.Kind == netmember.SheetHub && w.In && !slices.ContainsFunc(out, samePin(w.Hub.Pin)) {
				as.alive = append(as.alive, w.Hub)
			}
		}
		if len(as.alive) == 0 {
			return look, as, &errSilent{state: as.state, refuses: slices.ContainsFunc(look.Refuse, samePin(as.state.Through.Pin))}
		}
		// The one that gave the network first, when it runs still.
		first := slices.IndexFunc(as.alive, samePin(as.state.Through.Pin))
		if first < 0 || as.alive[first].Hub == nil {
			first = slices.IndexFunc(as.alive, func(rl network.Relay) bool { return rl.Hub != nil })
		}
		if first >= 0 {
			as.old = as.alive[first]
		}
	}
	for i := range look.Rows {
		// Their user said so: only what takes the place of one stays.
		if w := &look.Rows[i]; w.Kind == netmember.SheetHub && w.In && w.Hub.Address != as.old.Address && slices.ContainsFunc(gone, samePin(w.Hub.Pin)) {
			w.Keep = false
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
// does when none stays that the list said runs.
func (as recoverAs) signs(look netmember.SheetLook) (here bool, old string) {
	for _, w := range look.Rows {
		if w.Kind == netmember.SheetHub && w.In && look.Stays(w) && slices.ContainsFunc(as.alive, samePin(w.Hub.Pin)) {
			return false, ""
		}
	}
	return true, as.old.Address
}

// stays reports whether the row id is in what the sheet signs, as look is
// ticked.
func stays(look netmember.SheetLook, id string) bool {
	w := look.Row(id)
	return w != nil && look.Stays(*w)
}

// holds reports whether rl has names and records that it didn't hand over.
func (as recoverAs) holds(rl network.Relay) bool {
	return slices.ContainsFunc(as.state.Holding, func(p []byte) bool { return bytes.Equal(p, rl.Pin) })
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
	if len(as.alive) > 0 {
		for i := range rows {
			at := slices.IndexFunc(as.alive, func(rl network.Relay) bool { return rl.Address == rows[i].ID })
			if at < 0 {
				continue
			}
			says, becomes := a.aliveSays(as, as.alive[at], stays(look, rows[i].ID))
			if becomes {
				rows[i].Warn = strings.TrimSpace(rows[i].Warn + " " + sentences(as.notes()))
			}
			rows[i].Detail = strings.TrimSpace(sentences(says) + " " + rows[i].Detail)
		}
		return rows
	}
	at := -1
	if as.old.Address != "" {
		at = slices.IndexFunc(rows, func(r AskRow) bool { return r.ID == as.old.Address })
	}
	says := []string{"It becomes the network's hub, " + as.where()}
	if as.old.Address != "" {
		was := "the hub at " + as.old.Where()
		if d := as.old.Hub.Device; d != "" {
			was = "the hub on " + a.kakelCalled(d)
		}
		says = []string{"It takes the place of " + was + ", " + as.where()}
	}
	if as.state.Hubless {
		says = append(says, "The network had only an older hub, with no UDP port, so your other computers don't find this one by themselves. Each has to leave the network, and be invited again")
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
	return slices.Insert(rows, 0, AskRow{ID: "hub here", Head: "New in the network", Label: "This computer, as the hub", Detail: sentences(says), Warn: sentences(as.notes()), Ticked: true, Fixed: true})
}

// aliveSays says of rl, a hub or relay that runs, what the sheet signs when it
// is ticked and when it isn't, and whether unticking it has this computer become
// the hub. ticked says that it is, as the list opens.
func (a *app) aliveSays(as recoverAs, rl network.Relay, ticked bool) (says []string, becomes bool) {
	pick := func(is, isnt string) string {
		if ticked {
			return is
		}
		return isnt
	}
	runs := pick("It still runs, and stays", "It still runs. Tick it, and it stays")
	must := pick("It has to stay ticked now", "Tick it now")
	if as.holds(rl) {
		says = []string{pick(runs, "It still runs"), must + ": it didn't hand over the names and all else it keeps", "An older kakel does that only once this computer is in the network"}
		if rl.Hub != nil {
			return append(says, "You can move the hub to this computer afterwards, in Settings › Network"), false
		}
		return append(says, "To be rid of it, add another hub afterwards in Settings › Network, and take this one off then"), false
	}
	if slices.ContainsFunc(as.alive, as.holds) {
		// That one stays, so this computer becomes no hub.
		return []string{runs}, false
	}
	n := len(as.alive)
	if a.hub.srv == nil {
		if n > 1 {
			must = strconv.Itoa(n) + " of these still run, and one of them has to stay ticked now"
		}
		return []string{pick(runs, "It still runs"), must + ": this computer can't be the hub, as " + a.noHubWhy()}, false
	}
	if n > 1 {
		return []string{runs, "With none of the " + strconv.Itoa(n) + " that still run ticked, this computer becomes the hub, " + as.where()}, true
	}
	return []string{runs, pick("Untick it", "Leave it unticked") + ", and this computer becomes the hub, " + as.where()}, true
}

// noHubWhy says why no hub runs here in a recovery, to go on a sentence with, and
// what to do.
func (a *app) noHubWhy() string {
	switch re := &a.net.recover; {
	case a.hub.problem != "":
		return strings.TrimSuffix(startLower(a.hub.problem), ".")
	case !wantsHub(re.state, re.sheet):
		return "your sheet has no UDP port and door key for a hub. To be rid of the older hub, add another one afterwards in Settings › Network, and take this one off then"
	}
	return "the hub here is still starting. Wait a moment, and click Next again"
}

// startLower is s, a sentence that capital gave its first letter, to go on
// another one with.
func startLower(s string) string {
	if len(s) > 1 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'a' && s[1] <= 'z' {
		return strings.ToLower(s[:1]) + s[1:]
	}
	return s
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
