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

// The play of earlier values (#517): edits, Put back, Forget history,
// removals, Keep here and Let sync, computers away and locked, and stops
// between any two writes, in random order. It holds that:
//
//   - no value the user typed is lost, unless forgotten or removed;
//   - a forgotten value never comes back, on any computer, once gone there;
//   - a value typed in an item kept on one computer never leaves it;
//   - all computers end the same.
func TestSecretsPlayWithHistory(t *testing.T) {
	seeds := []int64{1, 2, 3}
	if s := os.Getenv("KAKEL_SECRETS_SEEDS"); s != "" {
		seeds = nil
		for _, f := range strings.Fields(s) {
			var n int64
			if _, err := fmt.Sscan(f, &n); err != nil {
				t.Fatalf("KAKEL_SECRETS_SEEDS: %v", err)
			}
			seeds = append(seeds, n)
		}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) { playHistory(t, seed, 150) })
	}
}

// histKakel is one computer of the play of earlier values.
type histKakel struct {
	m      *Member
	locked bool
	away   int
	// here are the values typed in an item kept on this computer only, and
	// gone the forgotten earlier values it held, and holds no more.
	here, held, gone map[string]bool
	// forgotHere are the earlier values forgotten of each item kept here, by
	// its ID: forgotten on this computer, as the others' copies are theirs,
	// until it syncs again.
	forgotHere map[string][]string
}

// earlierIDs are the IDs of the earlier values m holds, in its pages and in
// the items of its vault, each with its value: those a forgetting must take
// away. Those of items kept on m only are apart, with kept.
func (p *secretsPlay) earlierIDs(m *Member, kept bool) map[string]string {
	p.t.Helper()
	out := map[string]string{}
	held, err := m.Store.RecordsOf(network.KindSecret)
	p.must(err)
	for _, sl := range held {
		for _, e := range heldOf(p.t, p, m, sl.ID).ver.History {
			if !kept && !e.Gone && e.Item != nil {
				out[e.ID] = e.Item.Value
			}
		}
	}
	all, err := p.vault(m).Everything()
	p.must(err)
	for _, it := range all {
		if it.Here != kept {
			continue
		}
		for _, e := range it.History {
			out[e.ID] = e.Value
		}
	}
	return out
}

func playHistory(t *testing.T, seed int64, steps int) {
	said := &logged{}
	log.SetOutput(said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	rnd := mrand.New(mrand.NewSource(seed))
	p := newSecretsPlay(t)
	p.letInAll()
	p.computers()
	var ks []*histKakel
	for _, m := range p.all() {
		ks = append(ks, &histKakel{m: m, here: map[string]bool{}, held: map[string]bool{}, gone: map[string]bool{}, forgotHere: map[string][]string{}})
	}
	// typed are the values that must be somewhere at the end, now or earlier;
	// forgot the IDs of earlier values forgotten; keptNames the names of items
	// kept on one computer only.
	typed, forgot, keptNames := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var names []string
	n := 0
	fresh := func(what string) string {
		n++
		return fmt.Sprintf("%s-%d-%d-%x", what, seed, n, rnd.Uint32())
	}
	settle := func(k *histKakel) {
		if !k.locked {
			_, _ = k.m.SettleSecrets(p.u(k.m), p.vault(k.m))
		}
	}
	sync := func(k *histKakel) {
		if c, err := k.m.Client(); err == nil {
			_, _, _ = k.m.Sync(ctxOf(t), c, 0)
			c.Close()
		}
	}
	// check holds the invariants that hold at every step.
	check := func(step int) {
		for _, k := range ks {
			if k.locked {
				continue
			}
			ids := p.earlierIDs(k.m, false)
			if os.Getenv("KAKEL_HISTORY_TRACE") != "" {
				// What each holds of the values forgotten, and its items: to
				// follow one through a seed that fails.
				for id := range forgot {
					if _, ok := ids[id]; ok {
						t.Logf("   %s holds forgotten %s", k.m.Info.DeviceName, id)
					}
				}
				all, _ := p.vault(k.m).Everything()
				for _, e := range all {
					var h []string
					for _, x := range e.History {
						h = append(h, x.ID)
					}
					t.Logf("   %s item %s %s here=%v earlier=%v forgot=%v", k.m.Info.DeviceName, e.ID, e.Name, e.Here, h, e.Forgot)
				}
			}
			// A forgotten value gone from k never comes back to it. One that
			// k never held may come late, with a copy from before the
			// forgetting reached it: it is gone at the end all the same.
			for id := range forgot {
				_, has := ids[id]
				switch {
				case !has && k.held[id]:
					k.gone[id] = true
				case has && !k.gone[id]:
					k.held[id] = true
				case has:
					t.Fatalf("seed %d, step %d: a forgotten earlier value came back to %s", seed, step, k.m.Info.DeviceName)
				}
			}
			kept := p.earlierIDs(k.m, true)
			for _, f := range k.forgotHere {
				for _, id := range f {
					if _, ok := kept[id]; ok {
						t.Fatalf("seed %d, step %d: an earlier value forgotten of an item kept on %s came back", seed, step, k.m.Info.DeviceName)
					}
				}
			}
			// A value kept on another computer is on none of it, nor in its
			// pages; one kept on k isn't in its vault file nor its pages.
			for _, o := range ks {
				if len(o.here) == 0 {
					continue
				}
				out := p.historyValues(k.m)
				if o != k {
					all, err := p.vault(k.m).Everything()
					p.must(err)
					for _, e := range all {
						out = append(out, e.Value)
						for _, h := range e.History {
							out = append(out, h.Value)
						}
					}
				} else {
					for _, e := range p.inFile(k.m) {
						out = append(out, e.Value)
					}
				}
				for _, v := range out {
					if o.here[v] {
						t.Fatalf("seed %d, step %d: a value kept on %s only is on %s", seed, step, o.m.Info.DeviceName, k.m.Info.DeviceName)
					}
				}
			}
		}
	}
	for step := range steps {
		k := ks[rnd.Intn(len(ks))]
		var all []secrets.Export
		if !k.locked {
			var err error
			all, err = p.vault(k.m).Everything()
			p.must(err)
		}
		pick := func(ok func(secrets.Export) bool) (secrets.Export, bool) {
			var some []secrets.Export
			for _, e := range all {
				if ok == nil || ok(e) {
					some = append(some, e)
				}
			}
			if len(some) == 0 {
				return secrets.Export{}, false
			}
			return some[rnd.Intn(len(some))], true
		}
		what := "nothing"
		switch r := rnd.Intn(24); {
		case r < 3 && !k.locked:
			what = "a new item"
			name, value := fresh("name"), fresh("value")
			if _, err := p.vault(k.m).Put(secrets.Item{Name: name, Kind: secrets.Password}, value); err == nil {
				names = append(names, name)
				typed[value] = true
			}
		case r < 9 && !k.locked:
			it, ok := pick(nil)
			if !ok {
				break
			}
			what = "an edit"
			value := fresh("value")
			if rnd.Intn(4) == 0 {
				what = "an edit of the notes"
				it.Notes = fresh("notes")
				value = it.Value
			}
			if _, err := p.vault(k.m).Put(it.Item, value); err == nil {
				typed[value] = true
				if it.Here && value != it.Value {
					// Typed here, it is kept here: a value it had already may
					// be elsewhere.
					k.here[value] = true
				}
			}
			if rnd.Intn(2) == 0 {
				settle(k)
			}
		case r < 11 && !k.locked:
			it, ok := pick(func(e secrets.Export) bool { return len(e.History) > 0 })
			if !ok {
				break
			}
			what = "put back"
			h := it.History[rnd.Intn(len(it.History))]
			_, _ = p.vault(k.m).PutBack(it.ID, h.ID)
		case r < 12 && !k.locked:
			it, ok := pick(func(e secrets.Export) bool { return len(e.History) > 0 })
			if !ok {
				break
			}
			what = "history forgotten"
			if p.vault(k.m).ForgetHistory(it.ID) == nil {
				for _, h := range it.History {
					if it.Here {
						k.forgotHere[it.ID] = append(k.forgotHere[it.ID], h.ID)
					} else {
						forgot[h.ID] = true
					}
					delete(typed, h.Value)
				}
				typed[it.Value] = true
			}
		case r < 13 && !k.locked:
			it, ok := pick(nil)
			if !ok {
				break
			}
			what = "a removal"
			if _, err := k.m.RemoveSecret(p.u(k.m), p.vault(k.m), it.ID); errors.Is(err, errNotSynced) {
				_ = p.vault(k.m).Remove(it.ID)
			}
			delete(typed, it.Value)
			for _, h := range it.History {
				delete(typed, h.Value)
			}
		case r < 15:
			what = "a lock or an unlock"
			k.locked = !k.locked
			if !k.locked {
				settle(k)
			}
		case r < 17:
			what = "away"
			k.away = rnd.Intn(8)
		case r < 18 && !k.locked:
			it, ok := pick(func(e secrets.Export) bool { return !e.Here })
			if !ok {
				break
			}
			othersKeep := rnd.Intn(2) == 0
			what = fmt.Sprintf("kept here (the others keep theirs: %v)", othersKeep)
			if _, _, err := k.m.KeepSecretHere(p.u(k.m), p.vault(k.m), it.ID, othersKeep); err == nil {
				base, _, _ := strings.Cut(it.Name, " (")
				keptNames[base] = true
			}
		case r < 19 && !k.locked:
			it, ok := pick(func(e secrets.Export) bool { return e.Here })
			if !ok {
				break
			}
			send := rnd.Intn(2) == 0
			what = fmt.Sprintf("let sync (its earlier values too: %v)", send)
			if _, err := k.m.LetSecretSyncWith(p.u(k.m), p.vault(k.m), it.ID, send); err != nil {
				what += ": " + err.Error()
				break
			}
			// What it holds now may go anywhere, and its earlier values where
			// sent; those not sent are forgotten here, and never leave. What
			// was forgotten of it is forgotten on the others too now.
			delete(k.here, it.Value)
			for _, id := range k.forgotHere[it.ID] {
				forgot[id] = true
			}
			delete(k.forgotHere, it.ID)
			for _, h := range it.History {
				if send {
					delete(k.here, h.Value)
				} else if h.Value != it.Value {
					delete(typed, h.Value)
				}
			}
		case r < 21 && !k.locked:
			// A stop between two writes, of a settling, a Keep here or a Let
			// sync, in the network's folder or the vault file's.
			dir := filepath.Dir(k.m.Dir)
			if rnd.Intn(2) == 0 {
				dir = filepath.Dir(p.files[k.m].path)
			}
			do := func() error { _, err := k.m.SettleSecrets(p.u(k.m), p.vault(k.m)); return err }
			what = "a stop in a settling"
			if it, ok := pick(func(e secrets.Export) bool { return !e.Here }); ok && rnd.Intn(3) == 0 {
				what = "a stop in a Keep here"
				othersKeep := rnd.Intn(2) == 0
				do = func() error {
					_, _, err := k.m.KeepSecretHere(p.u(k.m), p.vault(k.m), it.ID, othersKeep)
					return err
				}
				// Started, it may be kept whether it ends or not.
				base, _, _ := strings.Cut(it.Name, " (")
				keptNames[base] = true
			}
			if stopped, _ := stopAfter(dir, rnd.Intn(6), nil, do); stopped {
				what += " (stopped)"
				p.reopen(k.m)
				p.vault(k.m).SetComputer(k.m.Info.DeviceName)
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
		check(step)
	}

	// All come back, unlocked, and settle.
	for _, k := range ks {
		k.locked, k.away = false, 0
	}
	p.round()
	p.round()
	check(steps)

	// Nothing typed is lost.
	have := map[string]bool{}
	for _, k := range ks {
		all, err := p.vault(k.m).Everything()
		p.must(err)
		for _, e := range all {
			have[e.Value] = true
			for _, h := range e.History {
				have[h.Value] = true
			}
		}
		for _, v := range removedValues(t, p, k.m) {
			have[v] = true
		}
	}
	for v := range typed {
		if !have[v] {
			t.Errorf("seed %d: the value %s is lost", seed, v)
		}
	}
	// No forgotten value is anywhere.
	for _, k := range ks {
		ids := p.earlierIDs(k.m, false)
		for id := range forgot {
			if _, ok := ids[id]; ok {
				t.Errorf("seed %d: %s still holds a forgotten earlier value", seed, k.m.Info.DeviceName)
			}
		}
	}
	// All end the same, items and earlier values, but for those kept on one
	// computer only.
	synced := func(m *Member) []string {
		all, err := p.vault(m).Everything()
		p.must(err)
		var out []string
		for _, e := range all {
			base, _, _ := strings.Cut(e.Name, " (")
			if keptNames[base] {
				continue
			}
			var h []string
			for _, x := range e.History {
				h = append(h, x.Value)
			}
			slices.Sort(h)
			out = append(out, e.Name+"="+e.Value+" "+e.Notes+" earlier "+strings.Join(h, ","))
		}
		slices.Sort(out)
		return out
	}
	want := synced(ks[0].m)
	for _, k := range ks[1:] {
		if got := synced(k.m); !slices.Equal(got, want) {
			t.Errorf("seed %d: %s has %q,\nnot %q as %s", seed, k.m.Info.DeviceName, got, want, ks[0].m.Info.DeviceName)
		}
	}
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
