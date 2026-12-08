package view

import (
	"slices"
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/meter"
	"github.com/marrasen/kakel/settings"
)

// The Machines pane shows each share this kakel joined as a card under
// SHARED WITH YOU: who shares it and through what, what this kakel may
// do there, the host's panes, open here or to open in a tab, and the
// share's folder. Its switch leaves the share, and joins an ended one
// again where that may get back in.

// sharePrefix starts the card ID of a share joined, before its key.
const sharePrefix = "share:"

// shareCardID is the card ID of the share joined with key.
func shareCardID(key string) machines.ID { return machines.ID(sharePrefix + key) }

// shareKeyOf is the key of the share joined whose card m is, and false
// for a machine's card.
func shareKeyOf(m machines.ID) (string, bool) {
	return strings.CutPrefix(string(m), sharePrefix)
}

// hostName is who shares j, or "The host" before it says.
func hostName(j app.JoinedShare) string {
	if j.Host != "" {
		return j.Host
	}
	return "The host"
}

// hostInText is hostName in the middle of a sentence: "the host"
// before the host says who it is.
func hostInText(j app.JoinedShare) string {
	if j.Host != "" {
		return j.Host
	}
	return "the host"
}

// filesNote is what the share's folder's row says this kakel may do
// with it.
func filesNote(may guestconn.FilesMay) string {
	if may == guestconn.FilesChange {
		return "can change"
	}
	return "look only"
}

// joinedRows adds a heading for each share joined, with its rows under
// it: the host's panes, each the pane here that shows it, or a row that
// opens it in a tab; then what else of the share is open here, as its
// folder; then the folder, where it is shared and not open.
func joinedRows(rows []sideItem, all []app.Pane, share app.Share, joined []app.JoinedShare) []sideItem {
	notes := map[string]string{}
	for _, p := range share.Panes {
		notes[p.Pane] = p.Note
	}
	panes := map[string]app.Pane{}
	for _, p := range all {
		panes[p.ID] = p
	}
	for _, j := range joined {
		rows = append(rows, sideItem{key: "machine:" + string(shareCardID(j.Key)), text: hostName(j), heading: true})
		over := j.Stands == app.JoinedOver
		listed := map[string]bool{}
		for _, hp := range j.Panes {
			if p, ok := panes[hp.Here]; ok && hp.Here != "" {
				listed[p.ID] = true
				rows = append(rows, paneItem(p, notes[p.ID]))
				continue
			}
			if over {
				// Nothing more of it can be opened.
				continue
			}
			rows = append(rows, sideItem{key: "share:" + j.Key + ":pane:" + hp.ID, text: hp.Title, note: "open in a tab",
				click: app.OpenShared{Share: j.Key, Pane: hp.ID}, dim: hp.Ended})
		}
		folderOpen := false
		for _, p := range all {
			if !paneOfShare(p, j) || listed[p.ID] {
				continue
			}
			if p.Kind == app.KindFileManager {
				folderOpen = true
			}
			rows = append(rows, paneItem(p, notes[p.ID]))
		}
		if !over && !folderOpen && j.Files != guestconn.FilesNone && j.Folder != "" {
			rows = append(rows, sideItem{key: "share:" + j.Key + ":folder", text: j.Folder, note: filesNote(j.Files),
				click: app.OpenSharedFolder{Share: j.Key}})
		}
	}
	return rows
}

// paneOfShare reports whether pane p is of the share joined j: one of
// its host's panes here, or its folder.
func paneOfShare(p app.Pane, j app.JoinedShare) bool {
	if j.Machine != "" {
		// A share joined as a machine: that machine's own panes, not
		// those of machines it reaches. The log of connecting to it
		// is listed here too: the machine has no card of its own to
		// list it on.
		return p.Machine == j.Machine && p.On == ""
	}
	return p.Joined == j.Key
}

// shareOfPane is the key of the share joined that pane p is of, "" for
// none.
func shareOfPane(p app.Pane, joined []app.JoinedShare) string {
	for _, j := range joined {
		if paneOfShare(p, j) {
			return j.Key
		}
	}
	return ""
}

// withoutShareMachines takes out of rows the card of each machine that
// is a share joined: the share's card stands for it.
func withoutShareMachines(rows []sideItem, joined []app.JoinedShare) []sideItem {
	gone := map[string]bool{}
	for _, j := range joined {
		if j.Machine != "" {
			gone["machine:"+string(j.Machine)] = true
		}
	}
	if len(gone) == 0 {
		return rows
	}
	out := rows[:0:0]
	skip := false
	for _, r := range rows {
		if r.heading {
			skip = gone[r.key]
		}
		if !skip {
			out = append(out, r)
		}
	}
	return out
}

// markJoined gives the rows of the shares joined their marks: a
// heading's says how its connection is, a row to open in a tab is grey,
// and says what it opens.
func markJoined(r *sideItem, joined []app.JoinedShare) bool {
	switch {
	case r.heading && strings.HasPrefix(r.key, "machine:"+sharePrefix):
		key, _ := shareKeyOf(machines.ID(strings.TrimPrefix(r.key, "machine:")))
		state := meter.Closed
		for _, j := range joined {
			if j.Key != key {
				continue
			}
			switch j.Stands {
			case app.JoinedIn:
				state = meter.Settled
			case app.JoinedOver:
			default:
				state = meter.Active
			}
		}
		r.live = func(time.Time) meter.State { return state }
		return true
	case !r.heading && r.pane == "" && strings.HasPrefix(r.key, sharePrefix):
		r.kind = "terminal"
		if strings.HasSuffix(r.key, ":folder") {
			r.kind = "files"
		}
		r.live = func(time.Time) meter.State { return meter.Closed }
		return true
	}
	return false
}

// joinedOf is the share joined with key, as last published.
func (w *Window) joinedOf(key string) (app.JoinedShare, bool) {
	for _, j := range w.joined {
		if j.Key == key {
			return j, true
		}
	}
	return app.JoinedShare{}, false
}

// shareCard is what the card of the share joined with key shows: who
// shares it and how it stands.
func (w *Window) shareCard(key string) cardInfo {
	j, _ := w.joinedOf(key)
	host := hostName(j)
	c := cardInfo{name: host, badge: badgeOf(host), hue: hueOf(host), section: sectionShared, share: &j}
	if j.Host == "" {
		c.badge = "?"
	}
	through := "through " + j.Relay
	if j.Direct {
		through = "at " + j.Relay
	}
	switch j.Stands {
	case app.JoinedIn:
		c.state, c.sub, c.since = cardConnected, through, j.Since
	case app.JoinedAsking:
		c.state, c.sub = cardDialing, "asking your name"
	case app.JoinedJoining:
		c.state, c.sub = cardDialing, "joining "+through
	case app.JoinedWaiting:
		c.state, c.sub = cardDialing, "waiting for "+host+" to let you in"
	case app.JoinedLost:
		c.state, c.sub = cardLost, "connection lost · reconnecting"
	case app.JoinedOver:
		c.state = cardOff
		end := "ended"
		if j.Title != "" {
			end = strings.TrimSuffix(j.Title, ".")
		}
		c.sub = end
		if !j.Since.IsZero() {
			c.sub = "joined " + j.Since.Format("15:04") + " · " + end
		}
	}
	return c
}

// shareTags are the tags on a share's card, in order: whether this
// kakel may type, what it may do with the folder, and who sets the
// size.
const (
	tagType = iota
	tagFiles
	tagSize
	shareTags
)

// makeShareTags gives a share's header its tags, once.
func (r *sideRow) makeShareTags() {
	if r.tags != nil {
		return
	}
	for range shareTags {
		r.tags = append(r.tags, widget.NewBadge(""))
	}
}

// syncTags makes a share's tags say what j lets this kakel do. Each
// changes its words and colour in place, and grows in or shrinks out as
// it comes and goes.
func (r *sideRow) syncTags(j *app.JoinedShare, u *gunim.UI) {
	if r.tags == nil || j == nil {
		return
	}
	over := j.Stands == app.JoinedOver
	typ := r.tags[tagType]
	if j.CanType {
		typ.Text, typ.Ink = "Can type", widget.ToastWarningInk
	} else {
		typ.Text, typ.Ink = "Watch only", look.Faint
	}
	files := r.tags[tagFiles]
	files.Ink = look.Faint
	files.Text = "Files: look"
	if j.Files == guestconn.FilesChange {
		files.Text = "Files: change"
	}
	files.SetHidden(over || j.Files == guestconn.FilesNone || j.Folder == "", u)
	size := r.tags[tagSize]
	size.Ink = look.Faint
	size.Text = "Size: you"
	if j.HostSizes {
		size.Text = "Size: " + hostName(*j)
	}
	size.SetHidden(over, u)
	// Before the host says, nothing is known of what it lets this kakel
	// do.
	typ.SetHidden(j.Stands != app.JoinedIn && j.Stands != app.JoinedLost && !over, u)
	if typ.Hidden() {
		files.SetHidden(true, u)
		size.SetHidden(true, u)
	}
}

// shareSwitch makes a share's switch say how it stands: on while in it
// or on the way in, off once it ended.
func (c *connSwitch) shareSwitch(info cardInfo, now time.Time, u *gunim.UI) {
	j := info.share
	s := c.sw
	host := hostInText(*j)
	s.Label, s.Bare, s.Ink = "", true, stateInk(info)
	s.SetChecked(j.Stands != app.JoinedOver, u)
	s.SetBusy(info.state == cardDialing || info.state == cardLost, u)
	switch j.Stands {
	case app.JoinedIn:
		s.Tooltip = "In " + host + "'s share for " + connectedFor(now.Sub(j.Since)) + ". Click to leave."
	case app.JoinedAsking, app.JoinedJoining:
		s.Tooltip = "Joining. Click to cancel."
	case app.JoinedWaiting:
		s.Tooltip = "Waiting for " + host + " to let you in. Click to stop waiting."
	case app.JoinedLost:
		s.Tooltip = "Connection lost. Reconnecting. Click to leave."
	case app.JoinedOver:
		s.Tooltip = "Ended."
		if j.Retry {
			s.Tooltip = "Ended. Click to join again."
		}
	}
}

// shareAct is what flipping a share's switch does: leave it, or join it
// again once it ended, where that may get back in.
func (c *connSwitch) shareAct(info cardInfo, u *gunim.UI) gunim.Intent {
	j := info.share
	if j.Stands != app.JoinedOver {
		return app.LeaveShare{Share: j.Key}
	}
	if j.Retry {
		return app.RejoinShare{Share: j.Key}
	}
	// Nothing to come back to: the switch goes back off.
	c.sw.SetChecked(false, u)
	return nil
}

// openShareMenu opens the menu of the share whose card r heads: arrange
// the panes here like the host's, follow the host, open the share in a
// browser where the host runs another version of kakel, leave it, and
// join again or remove it once it ended.
func (w *Window) openShareMenu(r *sideRow, key string, u *gunim.UI) {
	j, ok := w.joinedOf(key)
	if !ok {
		return
	}
	host := hostName(j)
	var lines []widget.MenuItem
	var acts []func(*gunim.UI)
	add := func(line widget.MenuItem, act func(*gunim.UI)) {
		lines, acts = append(lines, line), append(acts, act)
	}
	send := func(in gunim.Intent) func(*gunim.UI) { return func(u *gunim.UI) { u.Send(w, in) } }
	add(widget.MenuItem{Label: host + "'s share", Caption: true}, nil)
	over := j.Stands == app.JoinedOver
	if !over {
		in := j.Stands == app.JoinedIn
		add(widget.MenuItem{Label: "Arrange like " + host, Icon: icon.LayoutGrid, Disabled: !in}, send(app.ArrangeLikeHost{Share: key}))
		add(widget.MenuItem{Label: "Follow " + host, Icon: icon.Users, Checked: j.Follows, Disabled: !in}, send(app.FollowHost{Share: key, On: !j.Follows}))
		if j.Files != guestconn.FilesNone && j.Folder != "" {
			add(widget.MenuItem{Label: "Open Folder", Hint: filesNote(j.Files), Icon: icon.Folder, Disabled: !in}, send(app.OpenSharedFolder{Share: key}))
		}
	}
	if j.Browser {
		// The host runs another version of kakel: a browser runs its own.
		add(widget.MenuItem{Label: "Open in Browser", Icon: icon.Globe, Break: true}, send(app.OpenShareInBrowser{Share: key}))
	}
	if over {
		if j.Retry {
			add(widget.MenuItem{Label: "Join Again", Icon: icon.LogIn}, send(app.RejoinShare{Share: key}))
		}
		add(widget.MenuItem{Label: "Remove", Icon: icon.Trash2}, send(app.ForgetShare{Share: key}))
	} else {
		add(widget.MenuItem{Label: "Leave " + host + "'s Share", Icon: icon.Power}, send(app.LeaveShare{Share: key}))
	}
	w.showRowMenu(r, lines, acts, u)
}

// joinedPrefix starts the commands of the Pane menu's lines for a pane
// of a share joined, each followed by the share's key.
const joinedPrefix = "joined."

// The commands of a share joined, after joinedPrefix.
const (
	joinedAgent   = "agent:"
	joinedArrange = "arrange:"
	joinedFollow  = "follow:"
	joinedSize    = "size:"
	joinedClose   = "close:"
	joinedLeave   = "leave:"
)

// joinedFront is the share joined the pane in front is of, and false
// for any other pane.
func (w *Window) joinedFront() (app.JoinedShare, bool) {
	for _, p := range w.panes {
		if key := shareOfPane(p, w.joined); p.ID == w.focused && key != "" {
			return w.joinedOf(key)
		}
	}
	return app.JoinedShare{}, false
}

// withShareLines puts, while a pane of a share joined is in front, the
// share's lines first in the Pane menu: sharing the pane with an agent,
// arranging the panes like the host's, following the host, who sets the
// size, closing the pane, which the host keeps, and leaving the share.
func (w *Window) withShareLines(layout []barMenu) []barMenu {
	j, ok := w.joinedFront()
	if !ok {
		return layout
	}
	at := slices.IndexFunc(layout, func(b barMenu) bool { return b.title == "Pane" })
	if at < 0 {
		return layout
	}
	host, key := hostName(j), j.Key
	size := "Size: you set it"
	if j.HostSizes {
		size = "Size: " + host + " sets it"
	}
	// Arranging and following ask the host, as on the card's menu.
	out := j.Stands != app.JoinedIn
	lines := []menuItem{{title: host + "'s share", caption: true}}
	if j.CanType {
		// A watch-only share's panes are watched only.
		lines = append(lines, menuItem{id: joinedPrefix + joinedAgent + key, title: settings.AgentName, ic: icon.Bot})
	}
	lines = append(lines, []menuItem{
		{id: joinedPrefix + joinedArrange + key, title: "Arrange like " + host, ic: icon.LayoutGrid, off: out},
		{id: joinedPrefix + joinedFollow + key, title: "Follow " + host, on: j.Follows, off: out},
		{id: joinedPrefix + joinedSize + key, title: size, ic: icon.Info, info: true, group: true},
		{id: joinedPrefix + joinedClose + key, title: "Close Pane", hint: host + " keeps it", ic: icon.X, group: true},
		{id: joinedPrefix + joinedLeave + key, title: "Leave " + host + "'s Share", ic: icon.Power},
	}...)
	menus := slices.Clone(layout)
	items := slices.Clone(menus[at].items)
	if len(items) > 0 && items[0].caption {
		items[0].group = true
	}
	menus[at].items = append(lines, items...)
	return menus
}

// runJoined carries out a line of the Pane menu for a pane of a share
// joined, and reports false for any other id.
func (w *Window) runJoined(id string, u *gunim.UI) bool {
	rest, ok := strings.CutPrefix(id, joinedPrefix)
	if !ok {
		return false
	}
	pick := func(what string) (string, bool) { return strings.CutPrefix(rest, what) }
	if key, ok := pick(joinedAgent); ok && key != "" {
		return w.run("agent.share", u)
	}
	if key, ok := pick(joinedArrange); ok {
		u.Send(w, app.ArrangeLikeHost{Share: key})
		return true
	}
	if key, ok := pick(joinedFollow); ok {
		j, _ := w.joinedOf(key)
		u.Send(w, app.FollowHost{Share: key, On: !j.Follows})
		return true
	}
	if _, ok := pick(joinedSize); ok {
		return true
	}
	if _, ok := pick(joinedClose); ok {
		return w.run("pane.close", u)
	}
	if key, ok := pick(joinedLeave); ok {
		u.Send(w, app.LeaveShare{Share: key})
		return true
	}
	return false
}
