package app

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The app's part of who may open the synced secrets (netmember/secrets.go): the
// vault key of this computer, in its secrets store. Nothing here turns syncing
// on. The pages (#474) take netUnlocked inside withSecrets, and hand it to
// TurnOnSecrets, GiveSecrets, MendSecrets and the others.

// vaultKeyMake makes a vault key for this computer, kept in v before anything
// names it. item is what Vault.Remove and netmember.Info.VaultItem take.
func (a *app) vaultKeyMake(v *secrets.Vault) (key *ecdh.PrivateKey, item string, err error) {
	if key, err = network.NewVaultKey(); err != nil {
		return nil, "", err
	}
	if item, err = v.PutVaultKey(encodeVaultKey(key)); err != nil {
		return nil, "", err
	}
	return key, item, nil
}

// encodeVaultKey and decodeVaultKey write a vault key as the store keeps it.
func encodeVaultKey(k *ecdh.PrivateKey) string {
	return "x25519:" + base64.StdEncoding.EncodeToString(k.Bytes())
}

func decodeVaultKey(s string) (*ecdh.PrivateKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, "x25519:"))
	if err == nil && strings.HasPrefix(s, "x25519:") {
		if k, err := ecdh.X25519().NewPrivateKey(b); err == nil {
			return k, nil
		}
	}
	return nil, errors.New("this computer's vault key in your secrets is damaged")
}

// netVaultKeys are this kakel's vault key, nil when it has none, and those it
// had before, out of v, unlocked. One that can't be read is left out, and
// logged: the secrets it opens are asked for again then (AskSecrets).
func (a *app) netVaultKeys(v *secrets.Vault) (now *ecdh.PrivateKey, old []*ecdh.PrivateKey) {
	return vaultKeysOf(v, a.net.info)
}

// vaultKeysOf is netVaultKeys for the kakel that info is about: it reads
// nothing of the program's own, so it runs off its goroutine too.
func vaultKeysOf(v *secrets.Vault, info netmember.Info) (now *ecdh.PrivateKey, old []*ecdh.PrivateKey) {
	read := func(item string) *ecdh.PrivateKey {
		if item == "" {
			return nil
		}
		raw, err := v.VaultKeySecret(item)
		var k *ecdh.PrivateKey
		if err == nil {
			k, err = decodeVaultKey(raw)
		}
		if err != nil {
			log.Printf("network: a vault key of this computer can't be read from your secrets: %v", err)
			return nil
		}
		return k
	}
	for _, item := range info.OldVaultItems {
		if k := read(item); k != nil {
			old = append(old, k)
		}
	}
	return read(info.VaultItem), old
}

// unlockedOf is what v, unlocked, gives the kakel that info is about, off the
// program's goroutine: its admin key and vault keys. It makes nothing.
func unlockedOf(v *secrets.Vault, info netmember.Info) (u netmember.Unlocked, err error) {
	if info.AdminItem == "" {
		return u, errors.New("this kakel holds no admin key for the network")
	}
	raw, err := v.Peek(info.AdminItem)
	if err != nil {
		return u, err
	}
	if u.Admin, err = decodeAdmin(raw); err != nil {
		return u, err
	}
	u.Vault, u.Old = vaultKeysOf(v, info)
	return u, nil
}

// netUnlocked is what v, unlocked, gives for a change of who opens the synced
// secrets. A computer that has no vault key yet, as it joined before there were
// any, gets one when make is true.
func (a *app) netUnlocked(v *secrets.Vault, make bool) (u netmember.Unlocked, err error) {
	if u.Admin, err = a.netAdminKey(v); err != nil {
		return u, err
	}
	u.Vault, u.Old = a.netVaultKeys(v)
	if u.Vault != nil || !make || a.net.m == nil {
		return u, nil
	}
	key, item, err := a.vaultKeyMake(v)
	if err != nil {
		return u, fmt.Errorf("couldn't make this computer's vault key: %w", err)
	}
	if err := a.net.m.SetVaultItem(item); err != nil {
		a.dropNetItems(item)
		return u, fmt.Errorf("couldn't keep this computer's vault key: %w", err)
	}
	a.net.info = a.net.m.Told()
	u.Vault = key
	return u, nil
}

// secretsLeaveWithin is how long this kakel, as it leaves the network, tries to
// take itself out of the synced secrets first.
const secretsLeaveWithin = 10 * time.Second

// secretsLeave takes this kakel out of the synced secrets of m, when it is let
// in to them, and then runs then: it leaves the network. That waits for nobody.
// With the secrets locked, or the hub away, its line stays until another kakel
// removes this one, and a new key is made then.
func (a *app) secretsLeave(m *netmember.Member, then func()) {
	if !m.SecretsNow().Here {
		then()
		return
	}
	v, err := a.vaultOpen()
	var u netmember.Unlocked
	if err == nil {
		u, err = a.netUnlocked(v, false)
	}
	if err != nil {
		log.Printf("network: leave it without leaving the synced secrets first: %v", err)
		then()
		return
	}
	a.net.busy = "Leaving " + netName(a.net.info) + "…"
	a.showNetwork()
	a.netStep(func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, secretsLeaveWithin)
		defer cancel()
		return m.TurnOffSecrets(ctx, u)
	}, func(err error) {
		a.net.busy = ""
		if err != nil {
			log.Printf("network: leave it without leaving the synced secrets first: %v", err)
		}
		then()
	})
}

// dropNetItems takes keys of the network that nothing names out of the secrets.
func (a *app) dropNetItems(items ...string) {
	for _, item := range items {
		a.dropAdminItem(item)
	}
}

// vaultItems are the store's items of the vault keys that info names.
func vaultItems(info netmember.Info) []string {
	out := []string{info.VaultItem, info.NextVaultItem}
	return append(out, info.OldVaultItems...)
}
