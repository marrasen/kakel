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
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The play of earlier values (#517): edits, Put back, Forget history,
// removals, Keep here and Let sync, computers away and locked, SSH keys made
// twice and joined as one, weeks that pass so that a removal leaves only its
// marker and an item edited while away comes back after it, and stops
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
	// how says, of each forgotten ID, the step that forgot it: to follow it.
	how := map[string]string{}
	lostSeen := map[string]bool{}
	// lostWhere says, where KAKEL_HISTORY_LOST is set, which typed value is
	// first nowhere, and where those it names are: to follow one through a
	// seed that loses it.
	lostWhere := func(when string) {
		if os.Getenv("KAKEL_HISTORY_LOST") == "" {
			return
		}
		have := map[string]string{}
		for _, k := range ks {
			all, err := p.vault(k.m).Everything()
			p.must(err)
			for _, e := range all {
				have[e.Value] += fmt.Sprintf(" %s:item %s here=%v", k.m.Info.DeviceName, e.ID, e.Here)
				for _, h := range e.History {
					have[h.Value] += fmt.Sprintf(" %s:earlier %s of %s", k.m.Info.DeviceName, h.ID, e.ID)
				}
			}
			for _, v := range removedValues(t, p, k.m) {
				have[v] += " " + k.m.Info.DeviceName + ":removed"
			}
			held, _ := k.m.Store.RecordsOf(network.KindSecret)
			for _, sl := range held {
				c := heldOf(t, p, k.m, sl.ID)
				for _, e := range c.ver.History {
					if e.Item != nil {
						have[e.Item.Value] += fmt.Sprintf(" %s:page of %s", k.m.Info.DeviceName, c.ver.Of)
					}
				}
			}
		}
		if name := os.Getenv("KAKEL_HISTORY_ITEM"); name != "" {
			for _, k := range ks {
				all, _ := p.vault(k.m).Everything()
				r, _ := k.m.Roster()
				view, _ := p.vault(k.m).SyncedView(r.Network, k.m.Info.Device)
				for _, e := range all {
					if !strings.HasPrefix(e.Name, name) {
						continue
					}
					var h []string
					for _, x := range e.History {
						h = append(h, x.ID)
					}
					var mks []string
					for _, mk := range view.State.Marks {
						if mk.Item == e.ID {
							mks = append(mks, fmt.Sprintf("%s removed=%d joined=%v", mk.Record, mk.Removed, mk.Joined))
						}
					}
					t.Logf("     %s: %s %q earlier %v forgot %v marks %v", k.m.Info.DeviceName, e.ID, e.Name, h, e.Forgot, mks)
				}
			}
		}
		for v := range typed {
			if have[v] == "" && !lostSeen[v] {
				lostSeen[v] = true
				t.Logf("   %s is nowhere after %s", v, when)
			}
			if strings.Contains(os.Getenv("KAKEL_HISTORY_LOST"), v[:min(len(v), 12)]) {
				t.Logf("   after %s, %s is at%s", when, v, have[v])
			}
		}
	}
	var names []string
	n := 0
	fresh := func(what string) string {
		n++
		return fmt.Sprintf("%s-%d-%d-%x", what, seed, n, rnd.Uint32())
	}
	// A settling is as the app's look: the SSH keys the same are joined
	// after it (secrets.Vault.JoinSameKeys). Not always at once: the user
	// may act between the two, as Keep here on a copy not joined yet.
	settle := func(k *histKakel) {
		if !k.locked {
			_, _ = k.m.SettleSecrets(p.u(k.m), p.vault(k.m))
			if rnd.Intn(4) != 0 {
				_, _ = p.vault(k.m).JoinSameKeys()
			}
		}
	}
	// sameKeys are the public keys of SSH keys made the same on several
	// computers, each copy with one passphrase, which are joined as one.
	// replaced are, of each, the passphrases a new one replaced and those it
	// had as it was removed: none may come back as it was, from a copy
	// joined while its computer was away. touched are those an action other
	// than a new passphrase or a removal changed, which may bring one back
	// for good reason (Put Back, or two made the same).
	sameKeys, touched := map[string]bool{}, map[string]bool{}
	replaced := map[string]map[string]bool{}
	// settledOne reports whether the key it, on k, is settled as one: every
	// computer's copies are synced records k holds, and all but it are
	// joined. Only then is one key changed or removed: a copy not joined
	// yet, or never synced, is a key of its own, and rightly stays.
	settledOne := func(k *histKakel, it secrets.Export) bool {
		mine := ""
		marks := func(o *histKakel) map[string]string {
			view, err := p.vault(o.m).SyncedView(roster(t, o.m).Network, o.m.Info.Device)
			p.must(err)
			out := map[string]string{}
			for _, mk := range view.State.Marks {
				if !mk.Gone() {
					out[mk.Item] = mk.Record
				}
			}
			return out
		}
		if mine = marks(k)[it.ID]; mine == "" {
			return false
		}
		for _, o := range ks {
			if o.locked {
				return false
			}
			all, err := p.vault(o.m).Everything()
			p.must(err)
			om := marks(o)
			for _, e := range all {
				if e.Kind != secrets.SSHKey || e.Public != it.Public || o == k && e.ID == it.ID {
					continue
				}
				rec := om[e.ID]
				if rec == "" || e.Here {
					return false
				}
				if rec == mine {
					continue
				}
				sl, held, err := k.m.Store.Record(rec)
				if err != nil || !held {
					return false
				}
				if c := heldOf(t, p, k.m, sl.ID); !c.ver.Joined {
					return false
				}
			}
		}
		return true
	}
	gave := func(pub, value string) {
		if !sameKeys[pub] {
			return
		}
		if replaced[pub] == nil {
			replaced[pub] = map[string]bool{}
		}
		replaced[pub][value] = true
	}
	// ahead is how far the clock has gone on, as weeks pass.
	var ahead time.Duration
	t.Cleanup(SetNow(func() time.Time { return time.Now().Add(ahead) }))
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
		switch r := rnd.Intn(30); {
		case r >= 24 && r < 26 && !k.locked:
			what = "a new SSH key"
			pass := fresh("pass")
			name := fresh("key")
			if _, err := p.vault(k.m).PutSSHKey(secrets.Item{Name: name}, keyFile(t, pass), pass); err == nil {
				names = append(names, name)
				typed[pass] = true
			}
		case r >= 26 && r < 28 && !k.locked:
			// The same key and passphrase twice: two passphrases set apart
			// leave two items of one key (row 6), and giving one the
			// other's passphrase makes them the same, joined at the next
			// settling.
			// Or one key file made an SSH key on two computers, or on all
			// three, each before it has the others'. Or, of two copies of
			// one key and passphrase not joined yet, one kept here: the
			// join elsewhere then finds the key that stays kept here.
			key := func(e secrets.Export) bool { return e.Kind == secrets.SSHKey && !e.Here && e.Public != "" }
			// One with another copy first, where there is one: the same
			// passphrase to keep one here, another to make them the same.
			it, ok := pick(func(e secrets.Export) bool {
				return key(e) && slices.ContainsFunc(all, func(o secrets.Export) bool { return o.ID != e.ID && key(o) && o.Public == e.Public })
			})
			if !ok {
				it, ok = pick(key)
			}
			if same, two := pick(func(e secrets.Export) bool {
				return ok && e.Kind == secrets.SSHKey && !e.Here && e.ID != it.ID && e.Public == it.Public && e.Value == it.Value
			}); two && rnd.Intn(2) == 0 {
				keep := []secrets.Export{it, same}[rnd.Intn(2)]
				othersKeep := rnd.Intn(2) == 0
				what = fmt.Sprintf("a copy of a key not joined yet kept here (the others keep theirs: %v)", othersKeep)
				if _, _, err := k.m.KeepSecretHere(p.u(k.m), p.vault(k.m), keep.ID, othersKeep); err == nil || errors.Is(err, ErrSyncAfter) {
					base, _, _ := strings.Cut(keep.Name, " (")
					keptNames[base] = true
				} else {
					what += ": " + err.Error()
				}
				break
			}
			other, twice := pick(func(e secrets.Export) bool {
				return e.Kind == secrets.SSHKey && !e.Here && e.ID != it.ID && e.Public == it.Public && e.Value != it.Value
			})
			if ok && twice {
				what = "an SSH key made twice"
				touched[it.Public] = true
				if _, err := p.vault(k.m).PutSSHKey(other.Item, relocked(t, other.Key, other.Value, it.Value), it.Value); err != nil {
					t.Fatalf("seed %d, step %d: %v", seed, step, err)
				}
				if rnd.Intn(2) == 0 {
					// And one of the two kept here before they are joined:
					// the others join them, and the key that stays may be
					// the one kept here.
					keep := []secrets.Export{it, other}[rnd.Intn(2)]
					othersKeep := rnd.Intn(2) == 0
					what += fmt.Sprintf(", and a copy kept here (the others keep theirs: %v)", othersKeep)
					if _, _, err := k.m.KeepSecretHere(p.u(k.m), p.vault(k.m), keep.ID, othersKeep); err == nil || errors.Is(err, ErrSyncAfter) {
						base, _, _ := strings.Cut(keep.Name, " (")
						keptNames[base] = true
					} else {
						what += ": " + err.Error()
					}
				}
				break
			}
			on := []*histKakel{k}
			if rnd.Intn(2) == 0 {
				what = "an SSH key made on every computer"
				for _, o := range ks {
					if o != k && !o.locked {
						on = append(on, o)
					}
				}
			} else if o := ks[rnd.Intn(len(ks))]; o != k && !o.locked {
				what = "an SSH key made on two computers"
				on = append(on, o)
			}
			if len(on) < 2 {
				what = "nothing"
				break
			}
			// Each with a passphrase of its own, at times: copies of one
			// key that stay apart (row 6) until made the same, as above.
			own := rnd.Intn(2) == 0
			if own {
				what += ", each with its own passphrase"
			}
			pass, name := fresh("pass"), fresh("key")
			what += ": " + name
			file := keyFile(t, pass)
			for _, on := range on {
				put, with := file, pass
				if own && on != k {
					with = fresh("pass")
					put = relocked(t, file, pass, with)
				}
				if made, err := p.vault(on.m).PutSSHKey(secrets.Item{Name: name}, put, with); err == nil {
					typed[with] = true
					if !own {
						sameKeys[made.Public] = true
					}
				}
			}
			names = append(names, name)
			if own || len(on) < 3 || rnd.Intn(2) == 0 {
				break
			}
			// Each its own record, on every computer, not joined yet; then
			// one goes away, another joins them, and gives the key a new
			// passphrase or removes it. Back, the one away has its copies
			// joined into a key that is no longer as they are: neither may
			// come back as it was.
			for _, o := range on {
				_, _ = o.m.SettleSecrets(p.u(o.m), p.vault(o.m))
			}
			for range 2 {
				for _, o := range on {
					sync(o)
					_, _ = o.m.SettleSecrets(p.u(o.m), p.vault(o.m))
				}
			}
			gone := on[1+rnd.Intn(len(on)-1)]
			gone.away = 3 + rnd.Intn(6)
			if n, err := p.vault(k.m).JoinSameKeys(); err != nil || n == 0 {
				what += ", not joined"
				break
			}
			_, _ = k.m.SettleSecrets(p.u(k.m), p.vault(k.m))
			sync(k)
			all, err := p.vault(k.m).Everything()
			p.must(err)
			var one secrets.Export
			left := 0
			for _, e := range all {
				if e.Kind == secrets.SSHKey && e.Name == name || strings.HasPrefix(e.Name, name+" (") {
					one, left = e, left+1
				}
			}
			if left != 1 {
				what += fmt.Sprintf(", joined, %d left", left)
				break
			}
			if settledOne(k, one) {
				gave(one.Public, one.Value)
			}
			if rnd.Intn(2) == 0 {
				next := fresh("pass")
				what += fmt.Sprintf(", joined while %s was away, then a new passphrase", gone.m.Info.DeviceName)
				if _, err := p.vault(k.m).PutSSHKey(one.Item, relocked(t, one.Key, one.Value, next), next); err == nil {
					typed[next] = true
				}
			} else {
				what += fmt.Sprintf(", joined while %s was away, then removed", gone.m.Info.DeviceName)
				_, _ = k.m.RemoveSecret(p.u(k.m), p.vault(k.m), one.ID)
				delete(typed, one.Value)
				for _, h := range one.History {
					delete(typed, h.Value)
				}
			}
		case r >= 28 && r < 29 && !k.locked:
			it, ok := pick(func(e secrets.Export) bool { return e.Kind == secrets.SSHKey })
			if !ok {
				break
			}
			what = "a new passphrase on " + it.Name
			if settledOne(k, it) {
				gave(it.Public, it.Value)
			}
			pass := fresh("pass")
			if _, err := p.vault(k.m).PutSSHKey(it.Item, relocked(t, it.Key, it.Value, pass), pass); err == nil {
				typed[pass] = true
				if it.Here {
					k.here[pass] = true
				}
			}
		case r >= 29:
			what = "a week passes"
			ahead += 7 * 24 * time.Hour
		case r < 3 && !k.locked:
			what = "a new item"
			name, value := fresh("name"), fresh("value")
			if _, err := p.vault(k.m).Put(secrets.Item{Name: name, Kind: secrets.Password}, value); err == nil {
				names = append(names, name)
				typed[value] = true
			}
		case r < 9 && !k.locked:
			it, ok := pick(func(e secrets.Export) bool { return e.Kind != secrets.SSHKey })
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
			touched[it.Public] = true
			h := it.History[rnd.Intn(len(it.History))]
			_, _ = p.vault(k.m).PutBack(it.ID, h.ID)
		case r < 12 && !k.locked:
			it, ok := pick(func(e secrets.Export) bool { return len(e.History) > 0 })
			if !ok {
				break
			}
			what = "history forgotten"
			// Of an item kept here, those from before it was kept, which
			// its record's pages hold, are forgotten on the others too.
			synced := p.earlierIDs(k.m, false)
			// Its value stays, where it is one still to keep: a computer
			// behind may show as the value one forgotten elsewhere as
			// an earlier value, which goes as it catches up. One it
			// lists as an earlier value too, forgotten now, may be such
			// a one: it holds the pages of the change that replaced it,
			// not yet its record, and goes once that comes.
			current := typed[it.Value] && !slices.ContainsFunc(it.History, func(h secrets.Earlier) bool { return h.Value == it.Value })
			if p.vault(k.m).ForgetHistory(it.ID) == nil {
				for _, h := range it.History {
					_, before := synced[h.ID]
					if it.Here && !before {
						k.forgotHere[it.ID] = append(k.forgotHere[it.ID], h.ID)
					} else {
						forgot[h.ID] = true
					}
					delete(typed, h.Value)
				}
				if current {
					typed[it.Value] = true
				}
			}
		case r < 13 && !k.locked:
			it, ok := pick(nil)
			if key, isKey := pick(func(e secrets.Export) bool { return sameKeys[e.Public] && !e.Here }); isKey && rnd.Intn(2) == 0 {
				// A key made the same on several computers first, at
				// times: joined while one was away, it stays removed.
				it, ok = key, true
			}
			if !ok {
				break
			}
			what = "a removal of " + it.Name
			if it.Kind == secrets.SSHKey && settledOne(k, it) {
				gave(it.Public, it.Value)
			}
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
			// A copy of an SSH key with another copy here not joined yet
			// first, where there is one: the join elsewhere then finds
			// the key that stays kept here.
			if twin, two := pick(func(e secrets.Export) bool {
				return e.Kind == secrets.SSHKey && !e.Here && e.Public != "" && slices.ContainsFunc(all, func(o secrets.Export) bool {
					return o.ID != e.ID && o.Kind == secrets.SSHKey && !o.Here && o.Public == e.Public && o.Value == e.Value
				})
			}); two {
				it = twin
			}
			othersKeep := rnd.Intn(2) == 0
			what = fmt.Sprintf("kept here (the others keep theirs: %v)", othersKeep)
			if it.Kind == secrets.SSHKey && slices.ContainsFunc(all, func(o secrets.Export) bool {
				return o.ID != it.ID && o.Kind == secrets.SSHKey && !o.Here && o.Public == it.Public && o.Value == it.Value
			}) {
				what = "a copy of a key not joined yet " + what
			}
			if _, _, err := k.m.KeepSecretHere(p.u(k.m), p.vault(k.m), it.ID, othersKeep); err == nil || errors.Is(err, ErrSyncAfter) {
				base, _, _ := strings.Cut(it.Name, " (")
				keptNames[base] = true
			} else {
				what += ": " + err.Error()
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
			// sent; those not sent are forgotten, those from before it was
			// kept on the others too, and the others never leave. What was
			// forgotten of it is forgotten on the others too now.
			delete(k.here, it.Value)
			for _, id := range k.forgotHere[it.ID] {
				forgot[id] = true
			}
			delete(k.forgotHere, it.ID)
			for _, h := range it.History {
				if send {
					delete(k.here, h.Value)
				} else {
					forgot[h.ID] = true
					if h.Value != it.Value {
						delete(typed, h.Value)
					}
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
		for id := range forgot {
			if how[id] == "" {
				how[id] = fmt.Sprintf("step %d, %s", step, what)
			}
		}
		check(step)
		lostWhere(fmt.Sprintf("step %d", step))
	}

	// All come back, unlocked, and settle.
	for _, k := range ks {
		k.locked, k.away = false, 0
	}
	if os.Getenv("KAKEL_HISTORY_LOST") != "" {
		// The first round as p.round has it, one write at a time.
		for range 8 {
			for _, k := range ks {
				_, _ = k.m.SettleSecrets(p.u(k.m), p.vault(k.m))
				lostWhere("the last settling at " + k.m.Info.DeviceName)
				p.syncPaced(k.m)
				lostWhere("the last sync at " + k.m.Info.DeviceName)
			}
		}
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
		for _, v := range removedEarlier(t, p, k.m) {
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
			if v, ok := ids[id]; ok {
				t.Errorf("seed %d: %s still holds the forgotten earlier value %s (%s), forgotten at %s", seed, k.m.Info.DeviceName, id, v, how[id])
				if os.Getenv("KAKEL_HISTORY_WHERE") != "" {
					all, _ := p.vault(k.m).Everything()
					for _, e := range all {
						for _, h := range e.History {
							if h.ID == id {
								t.Logf("   in item %s %q here=%v kind=%s forgot=%v", e.ID, e.Name, e.Here, e.Kind, e.Forgot)
							}
						}
					}
					r, _ := k.m.Roster()
					view, _ := p.vault(k.m).SyncedView(r.Network, k.m.Info.Device)
					for _, kp := range view.Kept {
						t.Logf("   kept %s record %s forgot %v", kp.Item, kp.Record, kp.Forgot)
					}
					held, _ := k.m.Store.RecordsOf(network.KindSecret)
					for _, sl := range held {
						c := heldOf(t, p, k.m, sl.ID)
						for _, e := range c.ver.History {
							if e.ID == id {
								t.Logf("   in page %s of %s gone=%v here=%v", sl.ID, c.ver.Of, e.Gone, e.Here)
								if _, ok, _ := k.m.Store.Record(c.ver.Of); ok {
									of := heldOf(t, p, k.m, c.ver.Of)
									t.Logf("     its record: is=%v gone=%v joined=%v item=%v", of.is, of.ver.Gone, of.ver.Joined, of.ver.Item != nil)
								} else {
									t.Logf("     its record isn't held")
									for _, o := range ks {
										_, ok, _ := o.m.Store.Record(c.ver.Of)
										r, _ := o.m.Roster()
										view, _ := p.vault(o.m).SyncedView(r.Network, o.m.Info.Device)
										for _, mk := range view.State.Marks {
											if mk.Record == c.ver.Of {
												t.Logf("     %s marks it: %+v", o.m.Info.DeviceName, mk)
											}
										}
										for _, g := range view.Gone {
											if g.Record == c.ver.Of {
												t.Logf("     %s has it gone here", o.m.Info.DeviceName)
											}
										}
										for _, kp := range view.Kept {
											if kp.Record == c.ver.Of {
												t.Logf("     %s keeps it here", o.m.Info.DeviceName)
											}
										}
										t.Logf("     %s holds it: %v", o.m.Info.DeviceName, ok)
									}
								}
							}
						}
					}
				}
			}
		}
	}
	// No key given a new passphrase, or removed, comes back as it was.
	for _, k := range ks {
		all, err := p.vault(k.m).Everything()
		p.must(err)
		for _, e := range all {
			base, _, _ := strings.Cut(e.Name, " (")
			if e.Here || keptNames[base] || touched[e.Public] || !replaced[e.Public][e.Value] {
				continue
			}
			t.Errorf("seed %d: %s has %s with %q, a passphrase it no longer had, or it was removed with", seed, k.m.Info.DeviceName, e.Name, e.Value)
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
			// What each holds of the items that differ, to tell why.
			for _, line := range got {
				if slices.Contains(want, line) {
					continue
				}
				name, _, _ := strings.Cut(line, "=")
				for _, o := range ks {
					all, err := p.vault(o.m).Everything()
					p.must(err)
					for _, e := range all {
						if e.Name != name {
							continue
						}
						var h []string
						for _, x := range e.History {
							h = append(h, fmt.Sprintf("%s %q elsewhere=%v from=%s", x.ID, x.Value, x.Elsewhere, x.From))
						}
						r, _ := o.m.Roster()
						view, _ := p.vault(o.m).SyncedView(r.Network, o.m.Info.Device)
						var mks []string
						for _, mk := range view.State.Marks {
							if mk.Item == e.ID {
								mks = append(mks, fmt.Sprintf("%s version=%s removed=%d joined=%v", mk.Record, mk.Version, mk.Removed, mk.Joined))
							}
						}
						var kept []string
						for _, kp := range view.Kept {
							if kp.Item == e.ID {
								kept = append(kept, fmt.Sprintf("was %s at %s forgot %v", kp.Record, kp.Version, kp.Forgot))
							}
						}
						t.Logf("%s: %s (%s) here=%v kept %v marks %v history %v forgot %v", o.m.Info.DeviceName, name, e.ID, e.Here, kept, mks, h, e.Forgot)
						for _, mk := range view.State.Marks {
							if mk.Item != e.ID {
								continue
							}
							for n := range 4 {
								pid := network.SecretPageID(mk.Record, n)
								if _, ok, _ := o.m.Store.Record(pid); !ok {
									continue
								}
								c := heldOf(t, p, o.m, pid)
								var es []string
								for _, x := range c.ver.History {
									v := ""
									if x.Item != nil {
										v = x.Item.Value
									}
									es = append(es, fmt.Sprintf("%s %q gone=%v here=%v by=%s", x.ID, v, x.Gone, x.Here, x.From))
								}
								t.Logf("   page %d of %s (version %s, revision %d by %s at %d): %v", n, mk.Record, c.ver.V, c.rec.Revision, c.rec.Writer, c.rec.Time, es)
								out, _ := o.m.Store.Outbox()
								var ob []string
								for _, sl := range out {
									if sl.ID == pid {
										ob = append(ob, fmt.Sprintf("revision %d by %s", sl.Revision, sl.Sealer))
									}
								}
								var settledOthers []string
								for _, x := range ks {
									if x == o {
										continue
									}
									if xs, ok, _ := x.m.Store.Record(pid); ok {
										settledOthers = append(settledOthers, fmt.Sprintf("%s's revision %d settled=%v", x.m.Info.DeviceName, xs.Revision, o.m.Store.BesideSettled(xs)))
									}
								}
								beside, _ := o.m.Store.Beside()
								var bs []string
								for _, sl := range beside[pid] {
									bs = append(bs, fmt.Sprintf("revision %d by %s", sl.Revision, sl.Sealer))
								}
								t.Logf("     sealer %s, outbox %v, waiting beside %v, %v", c.sl.Sealer, ob, bs, settledOthers)
								for addr, as := range o.m.aside {
									if a, ok := as[pid]; ok {
										t.Logf("     set aside at %s: %+v", addr, a)
									}
								}
								if o == ks[len(ks)-1] {
									for _, line := range strings.Split(said.String(), "\n") {
										if strings.Contains(line, pid) || strings.Contains(line, mk.Record) {
											t.Logf("     log: %s", line)
										}
									}
								}
							}
						}
					}
				}
			}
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

// removedEarlier are the earlier values of the items in m's Recently deleted,
// in their pages, which Restore brings back with them: also those that were
// only on a computer that had the removal before it sent them.
func removedEarlier(t *testing.T, p *secretsPlay, m *Member) []string {
	t.Helper()
	held, err := m.Store.RecordsOf(network.KindSecret)
	p.must(err)
	removed := map[string]bool{}
	for _, sl := range held {
		if c := heldOf(t, p, m, sl.ID); c.is == copyOpen && c.ver.Gone && c.ver.Item != nil {
			removed[sl.ID] = true
		}
	}
	var out []string
	for _, sl := range held {
		c := heldOf(t, p, m, sl.ID)
		if c.is != copyOpen || !removed[c.ver.Of] {
			continue
		}
		for _, e := range c.ver.History {
			if e.Item != nil {
				out = append(out, e.Item.Value)
			}
		}
	}
	return out
}
