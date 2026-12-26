package netmember

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// What the review of #524 found, each as a test: the rows of
// review/secrets-versions.md that it named.

// Row 11: a Remove clicked on a computer whose clock is 40 days behind is in
// Recently deleted on every computer, that one too after its clock is set right:
// the 30 days are counted from when each saw it.
func TestARemoveWithTheClockBehindIsInRecentlyDeleted(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	it := p.put(p.laptop, "GitHub", "typed-value")
	p.round()
	p.same([]string{"GitHub=typed-value"}, p.all()...)
	// The laptop's clock is 40 days behind when Remove is clicked.
	undo := SetNow(func() time.Time { return time.Now().Add(-40 * 24 * time.Hour) })
	if _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); err != nil {
		t.Fatal(err)
	}
	gone, _ := p.laptop.RecentlyDeleted(p.u(p.laptop), p.vault(p.laptop))
	t.Logf("right after Remove, the laptop's Recently deleted: %d", len(gone))
	syncOK(t, p.laptop)
	undo()
	p.round()
	for _, m := range p.all() {
		gone, err := m.RecentlyDeleted(p.u(m), p.vault(m))
		p.must(err)
		vals := removedValues(t, p, m)
		t.Logf("%s: Recently deleted %d, values kept %q, items %q", m.Info.DeviceName, len(gone), vals, p.has(m))
		if len(gone) == 0 {
			t.Errorf("%s: the item removed a moment ago is not in Recently deleted", m.Info.DeviceName)
		}
	}
}

// Rows 6 and 18: three edits made apart, settled on two computers in other
// orders, keep each value once.
func TestThreeEditsApartKeepEachOnce(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.same([]string{"GitHub=one"}, p.all()...)

	p.change(p.laptop, "GitHub", "A-laptop")
	p.settle(p.laptop)
	time.Sleep(5 * time.Millisecond)
	p.change(p.desktop, "GitHub", "B-desktop")
	p.settle(p.desktop)
	time.Sleep(5 * time.Millisecond)
	p.change(p.third, "GitHub", "C-third")
	p.settle(p.third)

	syncOK(t, p.desktop) // B goes up
	syncOK(t, p.laptop)  // A clashes: B waits beside the laptop
	syncOK(t, p.third)   // C clashes: B waits beside the third
	p.settle(p.third)    // C and B: one stays, one split
	syncOK(t, p.third)   // up
	syncOK(t, p.laptop)  // the third's settled copy waits beside too
	p.round()

	got := p.has(p.laptop)
	p.same(got, p.all()...)
	n := 0
	for _, s := range got {
		if strings.HasSuffix(s, "=B-desktop") {
			n++
		}
	}
	t.Logf("items: %q", got)
	if n != 1 {
		t.Errorf("B-desktop is kept %d times: %q", n, got)
	}
}

// Row 28: an edit made on a computer and sent to the hub, and the computer
// removed before any other settled it (it was lost, and removed from another
// that hadn't synced yet). The value stays on the computers left.
func TestAnEditOfARemovedComputerIsKept(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.third, "GitHub", "typed-on-third")
	p.settle(p.third)
	syncOK(t, p.third) // on the hub
	// The desktop is locked: it syncs, and keeps the copy beside.
	syncOK(t, p.desktop)
	// The third is lost. The laptop removes it before it syncs.
	u := p.u(p.laptop)
	if _, err := p.laptop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: u.Admin, Vault: u.Vault}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []*Member{p.laptop, p.desktop} {
		_ = paced(func() error { _, err := m.MendSecrets(ctxOf(t), p.u(m)); return err })
	}
	for _, m := range []*Member{p.laptop, p.desktop} {
		syncOK(t, m)
		b, _ := m.Store.Beside()
		ring, _ := m.SecretsKeys(p.u(m))
		dring, _ := m.Store.Keyring(m.Keys.Box)
		st := &settling{m: m, r: roster(t, m), dring: dring, ring: ring}
		for id, sls := range b {
			for _, sl := range sls {
				c := st.open(sl, nil, true)
				t.Logf("%s beside %s: rev %d sealer-is-third %v writer-left is=%d", m.Info.DeviceName, id, sl.Revision, sl.Sealer == p.third.Info.Device, c.is)
			}
		}
	}
	p.round(p.laptop, p.desktop)
	for _, m := range []*Member{p.laptop, p.desktop} {
		t.Logf("%s: items %q, Recently deleted values %q", m.Info.DeviceName, p.has(m), removedValues(t, p, m))
		found := false
		for _, s := range p.has(m) {
			found = found || strings.HasSuffix(s, "=typed-on-third")
		}
		if !found {
			t.Errorf("%s: the value typed on the third is gone", m.Info.DeviceName)
		}
	}
}

// Rows 14 and 16: a laptop in the network without the secrets key (a stolen,
// locked one) writes a body that names an epoch far above any. It is junk once
// the roster is current, and the user's later edits of that item go to the
// others.
func TestAFakeEpochDoesNotFreezeAnItem(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	id := p.recordOf(p.laptop, "GitHub")
	p.writeRaw(p.third, id, func() (json.RawMessage, error) {
		return json.Marshal(network.SecretBody{Epoch: 1 << 60, Box: bytes.Repeat([]byte{1}, 300)})
	}, false)
	syncOK(t, p.third)
	p.change(p.laptop, "GitHub", "two")
	for range 3 {
		p.round(p.laptop, p.desktop)
	}
	t.Logf("laptop %q, desktop %q", p.has(p.laptop), p.has(p.desktop))
	rep := p.settle(p.laptop)
	t.Logf("laptop's report: %+v", rep)
	if got, _ := p.item(p.desktop, "GitHub"); got.Value != "two" {
		t.Errorf("the edit never reaches the desktop: it has %q", got.Value)
	}
}

// typingFile is a vault file where the user saves once more while the first
// settling is between reading the file and writing it.
type typingFile struct {
	*secrets.Vault
	typed func()
}

func (f *typingFile) ApplySync(saves uint64, c secrets.SyncChange) error {
	if f.typed != nil {
		typed := f.typed
		f.typed = nil
		typed()
	}
	return f.Vault.ApplySync(saves, c)
}

// Row 21: the user types a value, and again, on one computer, while a settling
// runs between the two. It is one item, of the second value.
func TestTypedTwiceWhileSettlingIsOneItem(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "first")
	f := &typingFile{Vault: p.vault(p.laptop), typed: func() { p.change(p.laptop, "GitHub", "second") }}
	if _, err := p.laptop.SettleSecrets(p.u(p.laptop), f); err != nil {
		t.Fatal(err)
	}
	p.round()
	got := p.has(p.laptop)
	t.Logf("items: %q", got)
	if len(got) != 1 {
		t.Errorf("one item typed twice on one computer is now %q", got)
	}
}

// What is never synced: one item the record can't hold (a name over 1024 bytes,
// as an import may bring) stays on this computer, and the rest syncs.
func TestAnItemTooLongStaysHereAndTheRestSync(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	for i := range 8 {
		p.put(p.laptop, fmt.Sprint("Item ", i), "one")
	}
	p.round()
	p.put(p.laptop, strings.Repeat("n", 1100), "long")
	for i := range 8 {
		p.change(p.laptop, fmt.Sprint("Item ", i), "two")
	}
	for try := range 4 {
		rep, err := p.laptop.SettleSecrets(p.u(p.laptop), p.vault(p.laptop))
		t.Logf("settle %d: sent %d, %v", try, rep.Sent, err)
		syncOK(t, p.laptop)
		syncOK(t, p.desktop)
		p.settle(p.desktop)
	}
	n := 0
	for i := range 8 {
		if got, _ := p.item(p.desktop, fmt.Sprint("Item ", i)); got.Value != "two" {
			n++
		}
	}
	t.Logf("desktop: %q", p.has(p.desktop))
	if n > 0 {
		t.Errorf("%d edits never reach the desktop", n)
	}
}

// An older kakel that had the vault file open before it had sync marks saves it
// again as version 1, without them. That costs at most an item kept twice: no
// value is lost, and every computer ends the same.
func TestAnOlderKakelThatDropsTheMarksLosesNothing(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "two")
	p.put(p.laptop, "Bank", "three")
	p.round()
	// The older kakel saves without the marks, as it doesn't know them, and
	// the user changes an item there. Another changes on the desktop.
	p.must(p.vault(p.laptop).StopSyncing(roster(t, p.laptop).Network, p.laptop.Info.Device))
	raw, err := os.ReadFile(p.files[p.laptop].path)
	p.must(err)
	if !bytes.Contains(raw, []byte(`"version": 1`)) {
		t.Fatalf("without marks the file isn't version 1: %.80s", raw)
	}
	p.change(p.laptop, "Mail", "two-changed-in-the-older-kakel")
	p.change(p.desktop, "Bank", "three-changed-on-the-desktop")
	p.round()
	p.round()
	got := p.has(p.laptop)
	p.same(got, p.all()...)
	t.Logf("items: %q", got)
	for _, want := range []string{"one", "two-changed-in-the-older-kakel", "three-changed-on-the-desktop"} {
		if !slices.ContainsFunc(got, func(s string) bool { return strings.HasSuffix(s, "="+want) }) {
			t.Errorf("%s is gone: %q", want, got)
		}
	}
	if len(got) > 4 {
		t.Errorf("more than the one item changed is kept twice: %q", got)
	}
}
