package netmember

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// A stop left an older edit of a page in the desktop's outbox, and the hub
// holds a page the laptop wrote later. The desktop settled the hub's page with
// its secrets open, and a stop kept the page that came of it out of the outbox.
// That page goes on top of the hub's: the clock doesn't decide it, and the sync
// says of no edit that it was lost (#575, point 2).
func TestAnOlderPageInTheOutboxIsSaidLostNowhere(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	var ahead time.Duration
	t.Cleanup(SetNow(func() time.Time { return time.Now().Add(ahead) }))
	p.put(p.laptop, "GitHub", "one")
	p.round()
	p.change(p.laptop, "GitHub", "two")
	p.round()
	pid := network.SecretPageID(p.recordOf(p.desktop, "GitHub"), 0)
	// The desktop replaces "two", and doesn't sync: its page waits in the
	// outbox.
	p.change(p.desktop, "GitHub", "three")
	p.settle(p.desktop)
	// The laptop forgets "one", later by the clock, and its page reaches the
	// hub first.
	ahead = time.Minute
	it, _ := p.item(p.laptop, "GitHub")
	p.must(p.vault(p.laptop).ForgetHistory(it.ID))
	p.settle(p.laptop)
	syncOK(t, p.laptop)
	ahead = 0
	// The desktop's sync keeps the hub's page beside; its settling makes a
	// page on it, which a stop keeps out of the outbox, where the older edit
	// still waits.
	if rep := syncOK(t, p.desktop); len(rep.Lost) > 0 {
		t.Errorf("the desktop's first sync says %q", rep.Lost)
	}
	sl, _, _ := p.desktop.Store.Record(pid)
	was := sl.Revision
	for n := 0; ; n++ {
		if n > 64 {
			t.Fatal("the desktop's settling never stopped as the page was written")
		}
		stopped, _ := stopAfter(filepath.Dir(p.desktop.Dir), n, nil, func() error {
			_, err := p.desktop.SettleSecrets(p.u(p.desktop), p.vault(p.desktop))
			return err
		})
		p.reopen(p.desktop)
		sl, _, _ = p.desktop.Store.Record(pid)
		if sl.Revision <= was {
			continue
		}
		out, err := p.desktop.Store.Outbox()
		p.must(err)
		if !stopped || slices.ContainsFunc(out, func(o network.Sealed) bool { return o.ID == pid && o.Revision == sl.Revision }) {
			t.Skip("the page went in the outbox before a stop")
		}
		if !slices.ContainsFunc(out, func(o network.Sealed) bool { return o.ID == pid }) {
			t.Fatal("no older edit of the page waits in the outbox")
		}
		break
	}
	// kakel starts again, and settles with the secrets open: the page held
	// is what came of the hub's.
	p.settle(p.desktop)
	if rep := syncOK(t, p.desktop); len(rep.Lost) > 0 {
		t.Errorf("the desktop's sync says %q", rep.Lost)
	}
	p.round()
	p.same([]string{"GitHub=three"}, p.all()...)
	p.sameHistoryOn("GitHub", []string{"two"}, p.all()...)
}
