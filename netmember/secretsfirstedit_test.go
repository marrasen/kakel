package netmember

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/marrasen/kakel/secrets"
)

// typingOften is a vault file where the user saves once more each time a
// settling is between reading the file and writing it, as long as there is
// something to type.
type typingOften struct {
	*secrets.Vault
	typed []func()
}

func (f *typingOften) ApplySync(saves uint64, c secrets.SyncChange) error {
	if len(f.typed) > 0 {
		typed := f.typed[0]
		f.typed = f.typed[1:]
		typed()
	}
	return f.Vault.ApplySync(saves, c)
}

// Row 21, for an item synced for the first time: an edit saved after the store
// has the new record, and before the file says which it is, is an edit of that
// record. It was a second record, and the first came back in the file as
// another item with the earlier value, which stayed when the item was removed.
func TestTypedAgainWhileANewItemIsFirstSettledIsOneItem(t *testing.T) {
	for _, times := range []int{1, 3} {
		t.Run(fmt.Sprint(times), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			p.put(p.laptop, "Gym", "typed 0")
			f := &typingOften{Vault: p.vault(p.laptop)}
			for n := range times {
				f.typed = append(f.typed, func() { p.change(p.laptop, "Gym", fmt.Sprintf("typed %d", n+1)) })
			}
			if _, err := p.laptop.SettleSecrets(p.u(p.laptop), f); err != nil {
				t.Fatal(err)
			}
			p.same([]string{fmt.Sprintf("Gym=typed %d", times)}, p.laptop)
			p.round()
			p.same([]string{fmt.Sprintf("Gym=typed %d", times)}, p.all()...)

			it, _ := p.item(p.laptop, "Gym")
			if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); err != nil {
				t.Fatal(err)
			}
			p.round()
			p.same(nil, p.all()...)
		})
	}
}

// The first time a computer syncs, an item there already is one with it (row
// 24), and one with a name there already is named after the computer. An edit
// saved meanwhile is of the same items, under the same names.
func TestTypedAgainWhileAComputerSyncsForTheFirstTime(t *testing.T) {
	p := newSecretsPlay(t)
	p.on()
	p.put(p.laptop, "GitHub", "same")
	p.put(p.laptop, "Mail", "laptop's")
	p.round(p.laptop)
	p.put(p.desktop, "GitHub", "same")
	p.put(p.desktop, "Mail", "desktop's")
	p.letIn(p.laptop, p.desktop)
	f := &typingOften{Vault: p.vault(p.desktop), typed: []func(){func() {
		p.change(p.desktop, "GitHub", "newer")
		p.change(p.desktop, "Mail", "desktop's newer")
	}}}
	if _, err := p.desktop.SettleSecrets(p.u(p.desktop), f); err != nil {
		t.Fatal(err)
	}
	p.round(p.laptop, p.desktop)
	p.same([]string{"GitHub=newer", "Mail=laptop's", "Mail (desktop)=desktop's newer"}, p.laptop, p.desktop)
}

// The same where a stop came between the store and the file, at any write, and
// the edit is saved after kakel started again.
func TestAStopWhileANewItemIsFirstSettledThenAnEdit(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.round()
	var want []string
	for n := 0; ; n++ {
		stopped := false
		for i, dir := range []string{filepath.Dir(p.laptop.Dir), filepath.Dir(p.files[p.laptop].path)} {
			name := fmt.Sprintf("Gym %d %d", n, i)
			p.put(p.laptop, name, "first")
			s, _ := stopAfter(dir, n, nil, func() error {
				_, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
				return err
			})
			stopped = stopped || s
			p.reopen(p.laptop)
			p.change(p.laptop, name, "second")
			p.settle(p.laptop)
			want = append(want, name+"=second")
			p.same(want, p.laptop)
		}
		if !stopped {
			break
		}
	}
	p.round()
	p.same(want, p.all()...)
}
