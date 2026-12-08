package app

import (
	"strconv"
	"strings"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/settings"
)

// Names made up for shares, from what each gives and to whom: see
// settings/sharenames.go for how they are kept.
//
//   - Nothing picked yet: Share 4, the lowest number free.
//   - Everything: Everything.
//   - One window: Window "log", after its first pane shared. One pane: "make test" on picard, or
//     "make test" on this computer. Several: "make test" and 2 more.
//     Only folders: Folder "Downloads".
//   - An agent share: Agent: "make test" and 1 more, or Agent before a
//     pane is picked.
//   - One known person and no other way in: "make test" for Anna.
//   - The same name twice: the second gets a number, Everything 2.
//
// Remote access keeps its own name.

// mostNameRunes is how long a window's, pane's or folder's name may be
// in a made-up name before it is cut short.
const mostNameRunes = 32

// madeShareNames are the names made up now for the shares with made-up
// names that are not frozen, by id, with people the people kakel knows.
func (a *app) madeShareNames(people []Person) map[string]string {
	if a.settings == nil {
		return nil
	}
	shares := a.settings.Shares()
	// The names that stay put come first, so a made-up name steps
	// round them; then each made-up one in turn, in the order the
	// shares were made.
	taken := map[string]bool{settings.EverythingName: true}
	var moving []settings.Share
	for _, sh := range shares {
		if sh.ID == settings.EverythingID {
			continue
		}
		if made, frozen := a.settings.ShareNameMade(sh.ID); made && !frozen {
			moving = append(moving, sh)
			continue
		}
		taken[sh.Name] = true
	}
	out := map[string]string{}
	for _, sh := range moving {
		name := a.shareNameFor(sh, people)
		switch {
		case name == "" && firstNamed(sh.Name) && !taken[sh.Name]:
			// Its number stays while it is free: a share removed
			// before it does not renumber it.
			name = sh.Name
		case name == "":
			name = numbered(taken, settings.FirstShareName, 1)
		case taken[name]:
			name = numbered(taken, name, 2)
		}
		taken[name] = true
		out[sh.ID] = name
	}
	return out
}

// firstNamed reports whether name is a first name, Share and a number.
func firstNamed(name string) bool {
	n, ok := strings.CutPrefix(name, settings.FirstShareName+" ")
	_, err := strconv.Atoi(n)
	return ok && err == nil
}

// numbered is base and the lowest number from first that is not taken.
func numbered(taken map[string]bool, base string, first int) string {
	n := first
	for taken[base+" "+strconv.Itoa(n)] {
		n++
	}
	return base + " " + strconv.Itoa(n)
}

// shareNameFor is the name made up for sh before it is told apart from
// the others: "" for a share with nothing to name it by yet.
func (a *app) shareNameFor(sh settings.Share, people []Person) string {
	if sh.ForAgent() {
		if what := a.itemsName(sh.What.Items); what != "" {
			return settings.AgentShareName + ": " + what
		}
		return settings.AgentShareName
	}
	what := a.itemsName(sh.What.Items)
	if sh.What.Everything {
		what = "Everything"
	}
	if who := onlyPerson(sh.Who, people); who != "" {
		if what == "" {
			what = settings.FirstShareName
		}
		return what + " for " + who
	}
	return what
}

// onlyPerson is the first name of the one known person let in to a
// share with no other way in, or "".
func onlyPerson(who settings.ShareWho, people []Person) string {
	if who.AllPeople || who.Links || who.Code || len(who.People) != 1 {
		return ""
	}
	for _, p := range people {
		if p.Fingerprint == who.People[0] {
			if f := strings.Fields(p.Name); len(f) > 0 && !strings.HasPrefix(f[0], "SHA256:") {
				return f[0]
			}
		}
	}
	return ""
}

// itemsName names what a share gives: the first thing, and how many
// more there are.
func (a *app) itemsName(items []settings.ShareItem) string {
	if len(items) == 0 {
		return ""
	}
	folders := true
	for _, it := range items {
		folders = folders && it.Kind == settings.ItemFolder
	}
	first := a.itemName(items[0], len(items) == 1)
	if folders {
		first = "Folder " + first
	}
	if n := len(items) - 1; n > 0 {
		return first + " and " + strconv.Itoa(n) + " more"
	}
	return first
}

// itemName names one thing a share gives; alone says it is all the
// share gives, when a pane says where it runs.
func (a *app) itemName(it settings.ShareItem, alone bool) string {
	switch it.Kind {
	case settings.ItemWindow:
		n, _ := strconv.Atoi(it.ID)
		for _, w := range a.liveWins() {
			if w.id != n {
				continue
			}
			// After its first pane shared, as focus moving about the
			// window would rename it.
			for _, p := range a.panesIn(w) {
				if servedKind(p.Kind) != "" && p.Title != "" {
					return "Window " + quoted(p.Title)
				}
			}
		}
		return "Window " + it.ID
	case settings.ItemPane:
		p, ok := a.paneByID(it.ID)
		if !ok || p.Title == "" {
			return "A pane"
		}
		name := quoted(p.Title)
		if alone && p.Machine != machines.Local && p.Joined == "" {
			name += " on " + a.machines.Name(p.Machine)
		}
		return name
	case settings.ItemFolder:
		return quoted(lastPart(it.Path))
	case settings.ItemTunnel:
		return "Tunnel " + quoted(it.ID)
	}
	return quoted(it.ID)
}

// paneByID is the pane with id, and whether there is one.
func (a *app) paneByID(id string) (Pane, bool) {
	for _, p := range a.st.Panes {
		if p.ID == id {
			return p, true
		}
	}
	return Pane{}, false
}

// quoted is s in quotes, cut short where it is long.
func quoted(s string) string {
	s = oneLine(s)
	if r := []rune(s); len(r) > mostNameRunes {
		s = strings.TrimSpace(string(r[:mostNameRunes-1])) + "…"
	}
	return `"` + s + `"`
}

// lastPart is the last name in a path, of this computer's or another's.
func lastPart(path string) string {
	path = strings.TrimRight(path, `/\`)
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		path = path[i+1:]
	}
	if path == "" {
		return "/"
	}
	return path
}

// nameShares gives the shares with made-up names the names made up for
// them now, and reports whether one changed.
func (a *app) nameShares(people []Person) bool {
	if a.settings == nil {
		return false
	}
	names := a.madeShareNames(people)
	changed := false
	for id, name := range names {
		if sh, ok := a.settings.Share(id); ok && sh.Name != name {
			changed = true
		}
	}
	if !changed {
		return false
	}
	a.keep("the shares' names", a.settings.PutMadeShareNames(names))
	return true
}

// freezeShareName keeps the made-up name of the share with id as it is,
// as somebody joins it: their name for it does not change under them.
func (a *app) freezeShareName(id string) {
	if a.settings == nil || id == settings.EverythingID {
		return
	}
	a.keep("the share's name", a.settings.FreezeShareName(id))
}

// renameShare calls the share with id name, as the user typed it; an
// empty name goes back to the one made up for it.
func (a *app) renameShare(id, name string) error {
	if a.settings == nil {
		return errNoSettings
	}
	name = strings.TrimSpace(name)
	made := ""
	if name == "" {
		if sh, ok := a.settings.Share(id); ok {
			made = a.shareNameFor(sh, a.st.Sharing.People)
		}
	}
	if err := a.settings.RenameShare(id, name, made); err != nil {
		return err
	}
	// Made up again, it is told apart from the others.
	a.nameShares(a.st.Sharing.People)
	return nil
}

// showShareNames gives the shares the names made up for them now, and
// says on each which name was made up and which typed.
func (a *app) showShareNames(s *Sharing) {
	if a.nameShares(s.People) {
		// The agent shares, as the window lists them, by their names.
		a.showShare()
		for i := range s.Shares {
			if sh, ok := a.settings.Share(s.Shares[i].ID); ok && s.Shares[i].ID != settings.EverythingID {
				s.Shares[i].Name = sh.Name
			}
		}
	}
	for i := range s.Shares {
		st := &s.Shares[i]
		if st.ID == settings.EverythingID {
			continue
		}
		st.NameMade, st.NameFrozen = a.settings.ShareNameMade(st.ID)
		switch {
		case st.NameMade:
			st.MadeName = st.Name
		case a.settings.FrozenShareName(st.ID) != "":
			st.MadeName = a.settings.FrozenShareName(st.ID)
		default:
			st.MadeName = a.shareNameFor(st.Share, s.People)
			if st.MadeName == "" {
				st.MadeName = settings.FirstShareName
			}
		}
	}
}
