package netmember

import (
	"path/filepath"
	"strings"
	"testing"
)

// stopCase is a settling, or a click, that writes more than once, for
// TestAStopAtAnyWriteLosesNothing.
type stopCase struct {
	name string
	// setup brings the play to the settling that is stopped, at who, and
	// returns the values that must stay.
	setup func(p *secretsPlay) (who *Member, do func() error, want []string)
}

// stopCases are the cases of TestAStopAtAnyWriteLosesNothing.
func stopCases() []stopCase {
	settleOf := func(p *secretsPlay, m *Member) func() error {
		return func() error { _, err := m.SettleSecrets(p.u(m), p.vault(m)); return err }
	}
	return []stopCase{
		{"row 6 three apart", func(p *secretsPlay) (*Member, func() error, []string) {
			p.put(p.laptop, "X", "zero")
			p.round()
			p.change(p.laptop, "X", "lap")
			p.change(p.desktop, "X", "desk")
			p.round(p.laptop)
			p.round(p.desktop)
			p.change(p.third, "X", "third")
			syncOK(p.t, p.third)
			return p.third, settleOf(p, p.third), []string{"lap", "desk", "third"}
		}},
		{"row 8 deletion apart with other content", func(p *secretsPlay) (*Member, func() error, []string) {
			p.put(p.laptop, "X", "zero")
			p.round()
			p.change(p.desktop, "X", "desk")
			p.settle(p.desktop)
			it, _ := p.item(p.desktop, "X")
			_, err := p.desktop.RemoveSecret(p.u(p.desktop), p.vault(p.desktop), it.ID)
			p.must(err)
			p.syncPaced(p.desktop)
			p.change(p.third, "X", "third")
			p.settle(p.third)
			syncOK(p.t, p.third)
			return p.third, settleOf(p, p.third), []string{"desk", "third"}
		}},
		{"row 9 item apart from a deletion held", func(p *secretsPlay) (*Member, func() error, []string) {
			p.put(p.laptop, "X", "zero")
			p.round()
			p.change(p.laptop, "X", "lap")
			p.settle(p.laptop)
			p.change(p.third, "X", "third")
			p.settle(p.third)
			it, _ := p.item(p.third, "X")
			_, err := p.third.RemoveSecret(p.u(p.third), p.vault(p.third), it.ID)
			p.must(err)
			p.syncPaced(p.laptop)
			syncOK(p.t, p.third)
			return p.third, settleOf(p, p.third), []string{"lap", "third"}
		}},
		{"row 10 two deletions apart", func(p *secretsPlay) (*Member, func() error, []string) {
			p.put(p.laptop, "X", "zero")
			p.round()
			for _, m := range []*Member{p.laptop, p.third} {
				p.change(m, "X", "by-"+m.Info.DeviceName)
				p.settle(m)
				it, _ := p.item(m, "X")
				_, err := m.RemoveSecret(p.u(m), p.vault(m), it.ID)
				p.must(err)
			}
			p.syncPaced(p.laptop)
			syncOK(p.t, p.third)
			return p.third, settleOf(p, p.third), []string{"by-laptop", "by-third"}
		}},
		{"row 24 first time, joined and named", func(p *secretsPlay) (*Member, func() error, []string) {
			p.put(p.laptop, "X", "lap")
			p.put(p.laptop, "Y", "same")
			p.round()
			p.put(p.third, "X", "third-x")
			p.put(p.third, "Y", "same")
			p.put(p.third, "Z", "third-z")
			p.must(p.vault(p.third).StopSyncing(roster(p.t, p.third).Network, p.third.Info.Device))
			syncOK(p.t, p.third)
			return p.third, settleOf(p, p.third), []string{"lap", "same", "third-x", "third-z"}
		}},
		{"restore from Recently deleted", func(p *secretsPlay) (*Member, func() error, []string) {
			p.put(p.laptop, "X", "lap")
			p.round()
			it, _ := p.item(p.laptop, "X")
			rec := p.recordOf(p.laptop, "X")
			_, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID)
			p.must(err)
			p.round()
			return p.laptop, func() error { _, err := p.laptop.RestoreSecret(p.u(p.laptop), p.vault(p.laptop), rec); return err }, []string{"lap"}
		}},
		{"keep here, others remove", func(p *secretsPlay) (*Member, func() error, []string) {
			p.put(p.laptop, "X", "lap")
			p.put(p.laptop, "Y", "other")
			p.round()
			p.change(p.laptop, "Y", "other-2")
			it, _ := p.item(p.laptop, "X")
			return p.laptop, func() error {
				_, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), it.ID, false)
				return err
			}, []string{"lap", "other-2"}
		}},
		{"let go while the others changed it", func(p *secretsPlay) (*Member, func() error, []string) {
			p.put(p.laptop, "X", "lap")
			p.round()
			id := p.keep(p.laptop, "X", true)
			p.change(p.laptop, "X", "lap-kept")
			p.round()
			p.change(p.desktop, "X", "desk")
			p.round()
			return p.laptop, func() error { _, err := p.laptop.LetSecretSync(p.u(p.laptop), p.vault(p.laptop), id); return err }, []string{"lap-kept", "desk"}
		}},
		{"remove with an edit apart waiting", func(p *secretsPlay) (*Member, func() error, []string) {
			p.put(p.laptop, "X", "zero")
			p.round()
			p.change(p.desktop, "X", "desk")
			p.round(p.desktop)
			p.change(p.laptop, "X", "lap")
			syncOK(p.t, p.laptop)
			it, _ := p.item(p.laptop, "X")
			return p.laptop, func() error { _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); return err }, []string{"desk", "lap"}
		}},
		{"ssh key: row 6 three passphrases apart", func(p *secretsPlay) (*Member, func() error, []string) {
			p.putKey(p.laptop, "K", "zero")
			p.round()
			p.changeKey(p.laptop, "K", "lap")
			p.changeKey(p.desktop, "K", "desk")
			p.round(p.laptop)
			p.round(p.desktop)
			p.changeKey(p.third, "K", "third")
			syncOK(p.t, p.third)
			return p.third, settleOf(p, p.third), []string{"lap", "desk", "third"}
		}},
		{"ssh key: keep here, others remove", func(p *secretsPlay) (*Member, func() error, []string) {
			p.putKey(p.laptop, "K", "lap")
			p.put(p.laptop, "Y", "other")
			p.round()
			p.changeKey(p.laptop, "K", "lap-2")
			it, _ := p.item(p.laptop, "K")
			return p.laptop, func() error {
				_, _, err := p.laptop.KeepSecretHere(p.u(p.laptop), p.vault(p.laptop), it.ID, false)
				return err
			}, []string{"lap-2", "other"}
		}},
		{"ssh key: remove with a new passphrase apart waiting", func(p *secretsPlay) (*Member, func() error, []string) {
			p.putKey(p.laptop, "K", "zero")
			p.round()
			p.changeKey(p.desktop, "K", "desk")
			p.round(p.desktop)
			p.changeKey(p.laptop, "K", "lap")
			syncOK(p.t, p.laptop)
			it, _ := p.item(p.laptop, "K")
			return p.laptop, func() error { _, err := p.laptop.RemoveSecret(p.u(p.laptop), p.vault(p.laptop), it.ID); return err }, []string{"desk", "lap"}
		}},
	}
}

// A stop at each write of a settling, or of a click, along the rows that write
// more than one record, in the network's folder and in the vault file's (with
// the file of the items kept here beside it): no value is lost, on any
// computer.
func TestAStopAtAnyWriteLosesNothing(t *testing.T) {
	for _, c := range stopCases() {
		for _, where := range []string{"network", "vault"} {
			t.Run(c.name+" "+where, func(t *testing.T) {
				t.Parallel()
				for n := 0; n < 200; n++ {
					p := newSecretsPlay(t)
					p.letInAll()
					who, do, want := c.setup(p)
					dir := filepath.Dir(who.Dir)
					if where == "vault" {
						dir = filepath.Dir(p.files[who].path)
					}
					stopped, _ := stopAtWrite(who, dir, n, do)
					p.reopen(who)
					if stopped && strings.HasPrefix(c.name, "let go") {
						// The click didn't take: the user clicks again.
						_ = do()
					}
					p.round()
					p.round()
					p.pairsHold(nil, p.all()...)
					for _, m := range p.all() {
						for _, v := range want {
							if !p.anywhere(m, v) {
								t.Errorf("%s: stopped after %d writes, %s lost %s: has %q, deleted %q", c.name, n, m.Info.DeviceName, v, p.has(m), removedValues(t, p, m))
							}
						}
					}
					if t.Failed() {
						return
					}
					if !stopped {
						return
					}
				}
			})
		}
	}
}
