package netmember

import (
	"slices"
	"testing"

	"github.com/marrasen/kakel/secrets"
)

// Two changes made apart on one item, row 6: the laptop writes a note, and
// the desktop a new password, each before it has the other's. Each earlier
// value says what the change that replaced it changed, as that change was
// made: the laptop's "Notes", the desktop's "Password". Both earlier values
// are the same item, so they are told apart by the computer of each change.
// Worked out from the row above, as before, one said what neither changed.
func TestTwoChangesApartSayWhatEachChanged(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	for _, m := range p.all() {
		p.vault(m).SetComputer(m.Info.DeviceName)
	}
	p.put(p.laptop, "X", "zero")
	p.round()
	it, _ := p.item(p.laptop, "X")
	note := it.Item
	note.Notes = "a note"
	_, err := p.vault(p.laptop).Put(note, "zero")
	p.must(err)
	p.change(p.desktop, "X", "desk")
	p.round(p.laptop)
	p.round(p.desktop)
	p.round()
	want := map[string][]secrets.Field{
		p.laptop.Info.DeviceName:  {secrets.FieldNotes},
		p.desktop.Info.DeviceName: {secrets.FieldValue},
	}
	for _, m := range p.all() {
		now, _ := p.item(m, "X")
		h, err := p.vault(m).History(now.ID)
		p.must(err)
		seen := map[string]bool{}
		for _, e := range h {
			if e.Value != "zero" || e.Notes != "" {
				continue
			}
			w, ok := want[e.From]
			if !ok {
				t.Errorf("%s: an earlier value from %q", m.Info.DeviceName, e.From)
				continue
			}
			seen[e.From] = true
			if !slices.Equal(e.Changed, w) {
				t.Errorf("%s: the change made on %s changed %v, and its row says %v", m.Info.DeviceName, e.From, w, e.Changed)
			}
		}
		if len(seen) != 2 {
			t.Errorf("%s: History has the earlier values of %v, not of both changes", m.Info.DeviceName, seen)
		}
	}
}

// A name kakel gives, as when an item is kept twice and one is named after
// its computer, isn't a change the user made: no earlier value says the name
// changed for it, also after a change the user makes since.
func TestKakelsOwnRenameIsntAChange(t *testing.T) {
	p := newSecretsPlay(t)
	p.put(p.laptop, "X", "one")
	p.put(p.desktop, "X", "two")
	p.letInAll()
	p.round()
	p.round()
	for _, it := range p.inFile(p.laptop) {
		p.change(p.laptop, it.Name, it.Value+" and more")
	}
	p.round()
	for _, m := range p.all() {
		for _, it := range p.inFile(m) {
			for _, e := range it.History {
				if slices.Contains(e.Changed, secrets.FieldName) {
					t.Errorf("%s: %s has an earlier value whose row says the name changed: %v", m.Info.DeviceName, it.Name, e.Changed)
				}
			}
		}
	}
}
