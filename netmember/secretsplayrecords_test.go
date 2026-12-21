package netmember

import (
	"errors"
	"fmt"
	"log"
	mrand "math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// playKakel is one computer of the play.
type playKakel struct {
	m *Member
	// locked says its secrets are locked: it syncs, and settles and edits
	// nothing. off says that syncing is turned off here. away counts the steps
	// it doesn't sync yet.
	locked, off bool
	away        int
	// backups are copies of its vault file, as they were.
	backups [][]byte
	// unsent are the values typed here that no settling sent yet.
	unsent []string
}

// playSecrets plays steps steps with seed. typed are the values that must be
// somewhere at the end: in a vault file, or in Recently deleted.
func playSecrets(t *testing.T, seed int64, steps int) {
	said := &logged{}
	log.SetOutput(said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	rnd := mrand.New(mrand.NewSource(seed))
	p := newSecretsPlay(t)
	p.letInAll()
	var ks []*playKakel
	for _, m := range p.all() {
		ks = append(ks, &playKakel{m: m})
	}
	typed := map[string]bool{}
	var names []string
	n := 0
	fresh := func(what string) string {
		n++
		return fmt.Sprintf("%s-%d-%d-%x", what, seed, n, rnd.Uint32())
	}
	// settle settles k as the app does: an error is for the user, and k goes on.
	settle := func(k *playKakel) {
		if k.locked || k.off {
			return
		}
		if _, err := k.m.SettleSecrets(p.u(k.m), p.vault(k.m)); err == nil {
			k.unsent = nil
		}
	}
	sync := func(k *playKakel) {
		if c, err := k.m.Client(); err == nil {
			_, _, _ = k.m.Sync(ctxOf(t), c, 0)
			c.Close()
		}
	}
	letIn := func(k *playKakel) bool {
		for _, by := range ks {
			if by == k || by.off {
				continue
			}
			p.syncPaced(k.m)
			p.must(paced(func() error {
				_, err := k.m.AskSecrets(ctxOf(t), p.u(k.m), k.m.SecretsNow())
				return err
			}))
			vk, err := k.m.VaultKeyOf(p.u(k.m))
			p.must(err)
			p.must(paced(func() error { return by.m.GiveSecrets(ctxOf(t), p.u(by.m), k.m.Info.Device, vk) }))
			for _, o := range ks {
				p.syncPaced(o.m)
			}
			return true
		}
		return false
	}
	mendAll := func() {
		for _, k := range ks {
			if !k.off {
				_ = paced(func() error {
					_, err := k.m.MendSecrets(ctxOf(t), p.u(k.m))
					return err
				})
			}
		}
	}
	for step := range steps {
		k := ks[rnd.Intn(len(ks))]
		all, _ := p.vault(k.m).Everything()
		var what string
		switch r := rnd.Intn(20); {
		case r < 4 && !k.locked:
			what = "a new item"
			name, value := fresh("name"), fresh("value")
			if _, err := p.vault(k.m).Put(secrets.Item{Name: name, Kind: secrets.Password}, value); err == nil {
				names = append(names, name)
				typed[value] = true
				k.unsent = append(k.unsent, value)
			}
			if rnd.Intn(2) == 0 {
				settle(k)
			}
		case r < 8 && !k.locked && len(all) > 0:
			what = "an edit"
			it := all[rnd.Intn(len(all))]
			value := fresh("value")
			if _, err := p.vault(k.m).Put(it.Item, value); err == nil {
				// Typed over here: the user saw it go.
				delete(typed, it.Value)
				typed[value] = true
				k.unsent = append(k.unsent, value)
			}
			if rnd.Intn(2) == 0 {
				settle(k)
			}
		case r < 10 && !k.locked && len(all) > 0:
			what = "a removal"
			it := all[rnd.Intn(len(all))]
			if k.off {
				if p.vault(k.m).Remove(it.ID) == nil {
					delete(typed, it.Value)
				}
				break
			}
			if _, err := k.m.RemoveSecret(p.u(k.m), p.vault(k.m), it.ID); errors.Is(err, errNotSynced) {
				// Not synced yet: removed for good, as by the page.
				if p.vault(k.m).Remove(it.ID) == nil {
					delete(typed, it.Value)
				}
			} else if err == nil {
				k.unsent = nil
			}
		case r < 12:
			what = "a lock or an unlock"
			k.locked = !k.locked
			if !k.locked {
				settle(k)
			}
		case r < 14:
			what = "away"
			k.away = rnd.Intn(8)
		case r < 15:
			what = "a backup"
			if b, err := os.ReadFile(p.files[k.m].path); err == nil {
				k.backups = append(k.backups, b)
			}
		case r < 16 && !k.locked && len(k.backups) > 0:
			what = "a backup put back"
			p.must(os.WriteFile(p.files[k.m].path, k.backups[rnd.Intn(len(k.backups))], 0o600))
			p.reopen(k.m)
			// What was typed here and never sent is lost with the file: the user
			// put it back.
			now, _ := p.vault(k.m).Everything()
			for _, v := range k.unsent {
				if !slices.ContainsFunc(now, func(e secrets.Export) bool { return e.Value == v }) {
					delete(typed, v)
				}
			}
			k.unsent = nil
			settle(k)
		case r < 17 && !k.locked && !k.off:
			what = "a stop in the middle of a save"
			dir := k.m.Dir
			if rnd.Intn(2) == 0 {
				dir = filepath.Dir(p.files[k.m].path)
			}
			stopped, _ := stopAfter(dir, rnd.Intn(6), nil, func() error {
				_, err := k.m.SettleSecrets(p.u(k.m), p.vault(k.m))
				if err == nil {
					k.unsent = nil
				}
				return err
			})
			if stopped {
				p.reopen(k.m)
			}
		case r < 18 && !k.locked:
			what = "keys changed"
			if k.off {
				if letIn(k) {
					k.off = false
					mendAll()
					settle(k)
				}
				break
			}
			if slices.ContainsFunc(ks, func(o *playKakel) bool { return o != k && !o.off }) {
				p.must(paced(func() error { return k.m.TurnOffSecrets(ctxOf(t), p.u(k.m)) }))
				p.must(p.vault(k.m).StopSyncing(roster(t, k.m).Network, k.m.Info.Device))
				k.off = true
				for _, o := range ks {
					p.syncPaced(o.m)
				}
				mendAll()
			}
		default:
			what = "a sync"
			if k.away > 0 {
				k.away--
				break
			}
			sync(k)
			if rnd.Intn(3) > 0 {
				settle(k)
			}
		}
		t.Logf("step %d: %s at %s", step, what, k.m.Info.DeviceName)
	}

	// All come back, are let in and unlocked, and settle.
	for _, k := range ks {
		k.locked, k.away = false, 0
		if k.off && letIn(k) {
			k.off = false
		}
	}
	mendAll()
	p.round()
	p.round()

	// Nothing typed is missing.
	have := map[string]bool{}
	for _, k := range ks {
		all, err := p.vault(k.m).Everything()
		p.must(err)
		for _, e := range all {
			have[e.Value] = true
		}
		for _, v := range removedValues(t, p, k.m) {
			have[v] = true
		}
	}
	for v := range typed {
		if !have[v] {
			t.Errorf("seed %d: the value %s is gone", seed, v)
		}
	}
	// Each has the same.
	want := p.has(p.laptop)
	p.same(want, p.all()...)
	// Nothing secret is logged.
	out := said.String()
	for v := range typed {
		if strings.Contains(out, v) {
			t.Errorf("a value is in the log")
		}
	}
	for _, name := range names {
		if strings.Contains(out, name) {
			t.Errorf("a name is in the log")
		}
	}
}

// removedValues are the values in m's Recently deleted.
func removedValues(t *testing.T, p *secretsPlay, m *Member) []string {
	t.Helper()
	held, err := m.Store.RecordsOf(network.KindSecret)
	p.must(err)
	var out []string
	for _, sl := range held {
		c := heldOf(t, p, m, sl.ID)
		if c.is == copyOpen && c.ver.Gone && c.ver.Item != nil {
			out = append(out, c.ver.Item.Value)
		}
	}
	return out
}
