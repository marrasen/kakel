package netmember

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/marrasen/kakel/secrets"
)

// Review of 032f02e3: more ways a new item's first settling is cut. Passing
// at 032f02e3 and failing at 0e388480: EveryTry, RemoveAfter, AStopThenKeepHere.
// Failing at both: the two SharedFile tests and AStopThenTheSharedFiles... (a
// second item with the same value), and ARename (since 032f02e3 the typed name
// is undone; before, a second item).

// Every try of SettleSecrets meets a save: it gives up with ErrVaultChanged,
// and the next settling still makes one item of it, which Remove takes away.
func TestReviewEveryTryMeetsASave(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "Gym", "typed 0")
	f := &typingOften{Vault: p.vault(p.laptop)}
	for n := range 5 {
		f.typed = append(f.typed, func() { p.change(p.laptop, "Gym", fmt.Sprintf("typed %d", n+1)) })
	}
	if _, err := p.laptop.SettleSecrets(p.u(p.laptop), f); !errors.Is(err, secrets.ErrVaultChanged) {
		t.Fatalf("five saves in five tries: %v", err)
	}
	// A sync meanwhile sends the record the store got.
	p.syncPaced(p.laptop)
	p.round(p.desktop)
	p.change(p.laptop, "Gym", "typed 6")
	p.round()
	p.same([]string{"Gym=typed 6"}, p.all()...)
	it, _ := p.item(p.laptop, "Gym")
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); err != nil {
		t.Fatal(err)
	}
	p.round()
	p.same(nil, p.all()...)
}

// Remove clicked right after a settling that gave up: Remove settles first,
// and the item goes everywhere.
func TestReviewRemoveAfterAGivenUpSettling(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "Gym", "typed 0")
	f := &typingOften{Vault: p.vault(p.laptop)}
	for n := range 5 {
		f.typed = append(f.typed, func() { p.change(p.laptop, "Gym", fmt.Sprintf("typed %d", n+1)) })
	}
	_, _ = p.laptop.SettleSecrets(p.u(p.laptop), f)
	it, _ := p.item(p.laptop, "Gym")
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); err != nil {
		t.Fatal(err)
	}
	p.round()
	p.same(nil, p.all()...)
}

// A stop between the store and the file of a new item's first settling, then
// Keep on this computer only, the others keeping theirs, and a value typed in
// the kept item: that value never leaves, and the laptop shows one item.
func TestReviewAStopThenKeepHere(t *testing.T) {
	for _, othersKeep := range []bool{true, false} {
		t.Run(fmt.Sprint(othersKeep), func(t *testing.T) {
			p := newSecretsPlay(t)
			p.letInAll()
			p.round()
			p.put(p.laptop, "Gym", "first")
			stopped, _ := stopAfter(filepath.Dir(p.files[p.laptop].path), 0, nil, func() error {
				_, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
				return err
			})
			if !stopped {
				t.Fatal("no stop")
			}
			p.reopen(p.laptop)
			p.change(p.laptop, "Gym", "second")
			p.keep(p.laptop, "Gym", othersKeep)
			p.change(p.laptop, "Gym", "kept-secret")
			p.round()
			p.noLeak("kept-secret", p.desktop, p.third)
			p.same([]string{"Gym=kept-secret"}, p.laptop)
			if othersKeep {
				p.same([]string{"Gym=second"}, p.desktop, p.third)
			} else {
				p.same(nil, p.desktop, p.third)
			}
		})
	}
}

// Two computers share one file. The laptop's first settling of a new item is
// cut by the desktop, which settles the same item and an edit of it.
func TestReviewASharedFileSettledByTheOtherMeanwhile(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	p.round(p.laptop, p.desktop)
	p.put(p.laptop, "Gym", "typed 0")
	f := &typingOften{Vault: p.vault(p.laptop), typed: []func(){func() {
		p.reopen(p.desktop)
		p.change(p.desktop, "Gym", "typed 1")
		p.settle(p.desktop)
	}}}
	if _, err := p.laptop.SettleSecrets(p.u(p.laptop), f); err != nil {
		t.Fatal(err)
	}
	p.turns(3, true)
	p.round(p.third)
	p.same([]string{"Gym=typed 1"}, p.laptop, p.third)
}

// The same, with the item edited on the laptop too, as the desktop settled.
func TestReviewASharedFileEditedOnTheLaptopMeanwhile(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	p.round(p.laptop, p.desktop)
	p.put(p.laptop, "Gym", "typed 0")
	f := &typingOften{Vault: p.vault(p.laptop), typed: []func(){func() {
		p.reopen(p.desktop)
		p.settle(p.desktop)
		p.reopen(p.laptop)
		p.change(p.laptop, "Gym", "typed 1")
	}}}
	if _, err := p.laptop.SettleSecrets(p.u(p.laptop), f); err != nil {
		t.Fatal(err)
	}
	p.turns(3, true)
	p.round(p.third)
	p.same([]string{"Gym=typed 1"}, p.laptop, p.third)
}

// A stop between the store and the file of the laptop's first settling of a
// new item, and the desktop, which shares the file, settles before the laptop
// starts again. No edit at all.
func TestReviewAStopThenTheSharedFilesOtherComputerSettles(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	shareFile(p, p.laptop, p.desktop)
	p.round(p.laptop, p.desktop)
	p.put(p.laptop, "Gym", "typed 0")
	stopped, _ := stopAfter(filepath.Dir(p.files[p.laptop].path), 0, nil, func() error {
		_, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
		return err
	})
	if !stopped {
		t.Fatal("no stop")
	}
	p.reopen(p.desktop)
	p.round(p.desktop)
	p.reopen(p.laptop)
	p.turns(3, true)
	p.round(p.third)
	p.same([]string{"Gym=typed 0"}, p.laptop, p.third)
}

// The user renames a new item in the moment of its first settling, from a name
// that ends as row 24's would to the name before it: the name typed stays.
func TestReviewARenameInTheMomentOfTheFirstSettling(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.round()
	p.put(p.laptop, "Gym (laptop)", "v")
	f := &typingOften{Vault: p.vault(p.laptop), typed: []func(){func() {
		it, _ := p.item(p.laptop, "Gym (laptop)")
		it.Item.Name = "Gym"
		_, err := p.vault(p.laptop).Put(it.Item, it.Value)
		p.must(err)
	}}}
	if _, err := p.laptop.SettleSecrets(p.u(p.laptop), f); err != nil {
		t.Fatal(err)
	}
	p.round()
	p.same([]string{"Gym=v"}, p.all()...)
}
