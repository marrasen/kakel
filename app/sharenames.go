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
//   - One window: Window "log", after its first pane shared. One pane:
//     "make test", or "make test" on picard for a pane on another
//     machine. Several: "make test" and 2 more.
//     Only folders: Folder "Downloads".
//   - An agent share: Agent: "make test" and 1 more, or Agent before a
//     pane is picked.
//   - One known person and no other way in: "make test" for Anna.
//   - The same name twice: the second gets a number, on the kind where
//     there is one: Everything 2, Agent 2: "make test", Window 2 "log",
//     "make test" (2).
//
// Remote access keeps its own name.

// mostNameRunes is how long a window's, pane's or folder's name may be
// in a made-up name before it is cut short.
const mostNameRunes = 32

// madeShareNames are the names made up now for the shares with made-up
// names that are not frozen, by id, with people the people kakel knows.
//
// A share keeps the name it has while that is still right for it and
// no other share has it, a number included: a change to one share
// never renames another.
func (a *app) madeShareNames(people []Person) map[string]string {
	if a.settings == nil {
		return nil
	}
	shares := a.settings.Shares()
	// The names that stay put come first, so a made-up name steps
	// round them: typed names, frozen ones, and a name a share was
	// frozen at under a typed one, as clearing it goes back to it.
	taken := map[string]bool{settings.EverythingName: true}
	var moving []settings.Share
	for _, sh := range shares {
		if sh.ID == settings.EverythingID {
			continue
		}
		if frozen := a.settings.FrozenShareName(sh.ID); frozen != "" {
			taken[frozen] = true
		}
		if made, frozen := a.settings.ShareNameMade(sh.ID); made && !frozen {
			moving = append(moving, sh)
			continue
		}
		taken[sh.Name] = true
	}
	base := make([]string, len(moving))
	for i, sh := range moving {
		base[i] = a.shareNameFor(sh, people)
	}
	out := map[string]string{}
	give := func(i int, name string) {
		taken[name] = true
		out[moving[i].ID] = name
	}
	// In turn, each made-up share in the order the shares were made:
	// those whose name is just what is made up for them keep it, and
	// those called Share and a number keep their number.
	for i, sh := range moving {
		if !taken[sh.Name] && ((sh.Name == base[i] && base[i] != "") || (base[i] == "" && firstNamed(sh.Name))) {
			give(i, sh.Name)
		}
	}
	// Those with a number keep it while it is free, as Share and a
	// number does, even when the name with no number comes free.
	for i, sh := range moving {
		if _, done := out[sh.ID]; !done && base[i] != "" && !taken[sh.Name] && isNumbered(sh.Name, base[i]) {
			give(i, sh.Name)
		}
	}
	// A name free with no number goes to the first that is made up as
	// it.
	for i, sh := range moving {
		if _, done := out[sh.ID]; !done && base[i] != "" && !taken[base[i]] {
			give(i, base[i])
		}
	}
	// The rest take the lowest number free.
	for i, sh := range moving {
		if _, done := out[sh.ID]; done {
			continue
		}
		give(i, freeMadeName(taken, base[i]))
	}
	return out
}

// freeMadeName is base told apart from the names taken: base itself
// while it is free, or base with the lowest number free; Share and the
// lowest number free for a share with nothing to name it by, base "".
func freeMadeName(taken map[string]bool, base string) string {
	switch {
	case base == "":
		return numbered(taken, settings.FirstShareName, 1)
	case !taken[base]:
		return base
	}
	return numbered(taken, base, 2)
}

// takenShareNames are the names a made-up name for the share with id
// steps round: every other share's, and the names others were frozen
// at under a typed name.
func (a *app) takenShareNames(id string) map[string]bool {
	taken := map[string]bool{settings.EverythingName: true}
	for _, sh := range a.settings.Shares() {
		if sh.ID == id || sh.ID == settings.EverythingID {
			continue
		}
		taken[sh.Name] = true
		if frozen := a.settings.FrozenShareName(sh.ID); frozen != "" {
			taken[frozen] = true
		}
	}
	return taken
}

// firstNamed reports whether name is a first name, Share and a number.
func firstNamed(name string) bool {
	n, ok := strings.CutPrefix(name, settings.FirstShareName+" ")
	_, err := strconv.Atoi(n)
	return ok && err == nil
}

// numbered is base with the lowest number from first that is not
// taken: see withNumber.
func numbered(taken map[string]bool, base string, first int) string {
	n := first
	for taken[withNumber(base, n)] {
		n++
	}
	return withNumber(base, n)
}

// isNumbered reports whether name is base told apart by any whole
// number from 2, however many shares there are now: removing others
// never moves a number.
func isNumbered(name, base string) bool {
	pre, suf, _ := strings.Cut(numberedAs(base, "\x00"), "\x00")
	if len(name) <= len(pre)+len(suf) || !strings.HasPrefix(name, pre) || !strings.HasSuffix(name, suf) {
		return false
	}
	num := name[len(pre) : len(name)-len(suf)]
	if num[0] == '0' {
		return false
	}
	for _, r := range num {
		if r < '0' || r > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(num)
	return err == nil && n >= 2
}

// withNumber is base told apart by the number n. The number goes on
// what kind of thing a name names, not after a quoted name, which would
// read as part of it: Everything 2, Agent 2: "make test", Window 2
// "log"; a name with no kind before its quotes has it in brackets at
// the end, "make test" (2).
func withNumber(base string, n int) string {
	return numberedAs(base, strconv.Itoa(n))
}

// numberedAs is withNumber with the number already written out.
func numberedAs(base, num string) string {
	i := strings.IndexByte(base, '"')
	switch {
	case i < 0:
		return base + " " + num
	case strings.TrimRight(base[:i], ": ") == "":
		return base + " (" + num + ")"
	}
	kind := strings.TrimRight(base[:i], ": ")
	return kind + " " + num + base[len(kind):]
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

// someoneLetIn reports whether somebody is let in to the share with id
// now, not only waiting to be.
func (a *app) someoneLetIn(id string) bool {
	for _, c := range a.shares.clients {
		if c.Share() == id && !c.Waiting() {
			return true
		}
	}
	return false
}

// someoneAt reports whether anybody is in share id, or waiting to be
// let in.
func (a *app) someoneAt(id string) bool {
	for _, c := range a.shares.clients {
		if c.Share() == id {
			return true
		}
	}
	return false
}

// renameShare calls the share with id name, as the user typed it; an
// empty name goes back to the one made up for it, told apart from the
// others' names first, so no other share is renamed for it.
func (a *app) renameShare(id, name string) error {
	if a.settings == nil {
		return errNoSettings
	}
	name = strings.TrimSpace(name)
	made := ""
	if name == "" {
		if sh, ok := a.settings.Share(id); ok {
			made = freeMadeName(a.takenShareNames(id), a.shareNameFor(sh, a.st.Sharing.People))
		}
	}
	joined, err := a.settings.RenameShare(id, name, made)
	if err != nil {
		return err
	}
	// Made up again, it is told apart from the others.
	a.nameShares(a.st.Sharing.People)
	if name == "" && (joined || a.someoneLetIn(id)) {
		// Made up with somebody in, or after somebody was, it is
		// theirs as it is now.
		a.freezeShareName(id)
	}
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
