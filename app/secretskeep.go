package app

import (
	"errors"
	"slices"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// Keep on this computer only, Remove, and Recently deleted, while the
// secrets sync (#474). Each goes through the network's records
// (netmember/secretrecords.go): only Remove deletes, and an item removed
// stays 30 days under Recently deleted, on every laptop and desktop. An item
// kept on this computer only is out of the vault file, and syncs no more: its
// removal here touches this computer alone.

// Intents about kept and removed secrets.
type (
	// KeepSecretHere keeps the item ID on this computer only. OthersKeep
	// says the other computers keep their copies, as their own; without
	// it they are removed there.
	KeepSecretHere struct {
		ID         string
		OthersKeep bool
	}
	// LetSecretSync syncs the item ID, kept on this computer only, again.
	// History sends its earlier values with it; without it they are
	// forgotten here (#517).
	LetSecretSync struct {
		ID      string
		History bool
	}
	// ShowRecentlyDeleted lists what was removed in the last 30 days.
	ShowRecentlyDeleted struct{}
	// PutSecretBack puts the item Record, under Recently deleted, back.
	PutSecretBack struct{ Record string }
)

// syncing says whether the secrets sync here now, with the member that does.
func (a *app) syncing() (*netmember.Member, bool) {
	m := a.net.m
	return m, m != nil && a.sync.stand.Here
}

// keepSecretHere keeps the item id on this computer only.
func (a *app) keepSecretHere(id string, othersKeep bool) {
	m, ok := a.syncing()
	if !ok {
		return
	}
	a.withSecrets("Couldn't keep the secret on this computer only", func(v *secrets.Vault) error {
		name := a.secretName(id)
		u, err := a.netUnlocked(v, false)
		if err != nil {
			return err
		}
		if a.keepingHere == nil {
			a.keepingHere = map[string]bool{}
		}
		a.keepingHere[id] = true
		go func() {
			to, _, err := m.KeepSecretHere(u, a.syncFile(v), id, othersKeep)
			a.toLoop(func() {
				delete(a.keepingHere, id)
				switch {
				case err == nil, errors.Is(err, netmember.ErrSyncAfter):
					a.historyFollows(id, to)
					// It moved, also where the settling after failed: that
					// is logged, and tried again with the next look.
					a.secretNotice(NoticeWorked, name+" is kept on this computer only", "", "secrets: a secret is kept on this computer only")
					a.netKickAll()
				default:
					a.secretNotice(NoticeFailed, "Couldn't keep "+name+" on this computer only", secretsWhy(err), "Couldn't keep a secret on this computer only: "+secretsWhy(err))
				}
				a.showVault()
				a.secretsLook()
			})
		}()
		return nil
	})
}

// letSecretSync syncs the item id, kept on this computer only, again.
func (a *app) letSecretSync(id string, history bool) {
	m, ok := a.syncing()
	if !ok {
		return
	}
	a.withSecrets("Couldn't sync the secret", func(v *secrets.Vault) error {
		name := a.secretName(id)
		u, err := a.netUnlocked(v, false)
		if err != nil {
			return err
		}
		go func() {
			_, err := m.LetSecretSyncWith(u, a.syncFile(v), id, history)
			a.toLoop(func() {
				switch {
				case err == nil, errors.Is(err, netmember.ErrSyncAfter):
					a.secretNotice(NoticeWorked, name+" syncs with your other computers", "", "secrets: a secret syncs again")
					a.netKickAll()
				default:
					a.secretNotice(NoticeFailed, "Couldn't sync "+name, secretsWhy(err), "Couldn't sync a secret again: "+secretsWhy(err))
				}
				a.showVault()
				a.secretsLook()
			})
		}()
		return nil
	})
}

// secretName is the name of the item id, as listed, "That secret" where it
// isn't.
func (a *app) secretName(id string) string {
	for _, it := range a.st.Secrets.Items {
		if it.ID == id {
			return it.Name
		}
	}
	return "That secret"
}

// removeSynced removes the items ids through the network's records, where
// the secrets sync: those that sync go on every computer, and those kept here
// on this one alone. It reports whether it did, and else nothing is done.
func (a *app) removeSynced(v *secrets.Vault, ids []string, done func(gone []string, err error)) bool {
	m, ok := a.syncing()
	if !ok {
		return false
	}
	u, err := a.netUnlocked(v, false)
	if err != nil {
		done(nil, err)
		return true
	}
	byID := map[string]SecretItem{}
	for _, it := range a.st.Secrets.Items {
		byID[it.ID] = it
	}
	go func() {
		var gone []string
		var err error
		for _, id := range ids {
			it, known := byID[id]
			if !known {
				gone = append(gone, "")
				continue
			}
			if syncsHere(it) || it.Here {
				_, err = m.RemoveSecret(u, a.syncFile(v), id)
			} else {
				// Of a kind that never syncs, as a key's passphrase.
				err = v.Remove(id)
			}
			if errors.Is(err, secrets.ErrNoSuchItem) {
				err = nil
			}
			if err != nil {
				break
			}
			gone = append(gone, it.Name)
		}
		a.toLoop(func() {
			// Its settling may have sent other changes, made meanwhile,
			// with it: all go now.
			a.netKickAll()
			done(gone, err)
			a.showVault()
			a.secretsLook()
		})
	}()
	return true
}

// recentlyDeleted lists what was removed in the last 30 days, off the
// program's goroutine.
func (a *app) recentlyDeleted() {
	m, ok := a.syncing()
	if !ok {
		a.sync.deleted, a.sync.listed = nil, a.sync.listed+1
		return
	}
	me := a.net.info.DeviceName
	a.withSecrets("Couldn't list what was removed", func(v *secrets.Vault) error {
		u, err := a.netUnlocked(v, false)
		if err != nil {
			return err
		}
		go func() {
			list, err := m.RecentlyDeleted(u, v)
			a.toLoop(func() {
				if err != nil {
					a.failed("Couldn't list what was removed", secretsWhy(err))
				}
				var out []DeletedItem
				for _, d := range list {
					out = append(out, DeletedItem{Record: d.Record, Name: d.Name, Kind: d.Kind, Gone: d.Gone,
						Ends: d.Gone.Add(network.SecretsKeptGone), From: d.From, Here: d.From == me})
				}
				a.sync.deleted, a.sync.listed = out, a.sync.listed+1
				a.secretsSyncShown()
			})
		}()
		return nil
	})
}

// putSecretBack puts the item record, under Recently deleted, back.
func (a *app) putSecretBack(record string) {
	m, ok := a.syncing()
	if !ok {
		return
	}
	name := "It"
	if i := slices.IndexFunc(a.sync.deleted, func(d DeletedItem) bool { return d.Record == record }); i >= 0 {
		name = a.sync.deleted[i].Name
	}
	others := namesOf(a, readersBut(a.sync.stand.Readers, a.net.info.Device))
	a.withSecrets("Couldn't put the secret back", func(v *secrets.Vault) error {
		u, err := a.netUnlocked(v, false)
		if err != nil {
			return err
		}
		go func() {
			f := a.syncFile(v)
			_, err := m.RestoreSecret(u, f, record)
			a.toLoop(func() {
				if id := f.items[record]; err == nil && id != "" {
					a.secretsChangePutBack(record, id)
				}
				if err != nil {
					a.secretNotice(NoticeFailed, "Couldn't put "+name+" back", secretsWhy(err), "Couldn't put a secret back: "+secretsWhy(err))
				} else {
					body := ""
					if len(others) > 0 {
						body = "It goes back on " + wordsAnd(others) + " too."
					}
					a.secretNotice(NoticeWorked, name+" is back", body, "secrets: a secret was put back")
					a.netKickAll()
				}
				a.showVault()
				a.recentlyDeleted()
				a.secretsLook()
			})
		}()
		return nil
	})
}
