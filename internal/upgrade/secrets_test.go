package upgrade_test

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// withVault is a kakel of today in an older one's network, with what its open
// secrets store gives.
type withVault struct {
	*netmember.Member
	u netmember.Unlocked
}

// joinsOld has a kakel of today join the network of the released one at root,
// which lets it in, and knows nothing of the vault key that came along.
func joinsOld(t *testing.T, rel *release, root, name string) *withVault {
	t.Helper()
	admin, err := netmember.NewAdminKey()
	if err != nil {
		t.Fatal(err)
	}
	vault, err := network.NewVaultKey()
	if err != nil {
		t.Fatal(err)
	}
	var inv struct{ Link, ID string }
	rel.run(t, &inv, "invite", root, "admin")
	m, err := netmember.Join(ctx(t), t.TempDir(), netmember.JoinRequest{Link: inv.Link, DeviceName: name, Admin: admin.Public().(ed25519.PublicKey),
		AdminItem: "admin", Vault: vault.PublicKey(), VaultItem: "vault"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rel.run(t, nil, "approve", root, inv.ID)
	awaitApproved(t, m)
	return &withVault{Member: m, u: netmember.Unlocked{Admin: admin, Vault: vault}}
}

// soon runs one step of the released kakel. Each is a process of its own, and the
// hub counts the connections of those that ended for a while: it is tried again
// until the hub has let them go.
func soon(t *testing.T, rel *release, out any, args ...string) {
	t.Helper()
	for end := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
		err := rel.try(t, out, args...)
		if err == nil {
			return
		}
		if !strings.Contains(err.Error(), "connections to the hub already") || time.Now().After(end) {
			t.Fatal(err)
		}
	}
}

// seals is the key m seals with.
func (m *withVault) seals(t *testing.T) network.NumberedKey {
	t.Helper()
	ring, err := m.SecretsKeys(m.u)
	if err != nil {
		t.Fatalf("%s can't seal: %v", m.Info.DeviceName, err)
	}
	return ring[0]
}

// A network with a released kakel in it, and its hub or relay of that release
// too. Two kakels of today sync their secrets there. The older one goes on as
// before: it lets others in, removes one, replaces its own keys, and uses the
// recovery sheet, and loses nothing of what it doesn't know. What it leaves
// undone, the others do.
func TestAnOlderKakelBesideSyncedSecrets(t *testing.T) {
	for _, rel := range []*release{beta31, beta32} {
		t.Run(rel.tag, func(t *testing.T) {
			oldNetworks(t)
			root := t.TempDir()
			var made struct{ Code string }
			if rel == beta31 {
				var at struct{ Addr, Fingerprint, Claim string }
				rel.start(t, &at, "relay", t.TempDir(), "127.0.0.1:0")
				rel.run(t, &made, "create", root, at.Addr, at.Fingerprint, at.Claim)
			} else {
				_, line := beta32Hub(t)
				rel.run(t, &made, "createhub", root, line)
			}
			a, b := joinsOld(t, rel, root, "a"), joinsOld(t, rel, root, "b")
			all := []*netmember.Member{a.Member, b.Member}
			sync := func() {
				t.Helper()
				for range 2 {
					for _, m := range all {
						syncAll(t, m)
					}
				}
			}
			sync()
			if err := a.TurnOnSecrets(ctx(t), a.u, a.SecretsNow()); err != nil {
				t.Fatal(err)
			}
			sync()
			if _, err := b.AskSecrets(ctx(t), b.u, b.SecretsNow()); err != nil {
				t.Fatal(err)
			}
			vk, err := b.VaultKeyOf(b.u)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.GiveSecrets(ctx(t), a.u, b.Info.Device, vk); err != nil {
				t.Fatal(err)
			}
			sync()
			first := a.seals(t)
			if b.seals(t) != first {
				t.Fatal("the two seal with different keys")
			}

			// The older one takes the version, and signs one after it.
			secrets := func(data []byte) []byte {
				var r struct {
					Secrets json.RawMessage `json:"secrets"`
				}
				if err := json.Unmarshal(data, &r); err != nil {
					t.Fatal(err)
				}
				return r.Secrets
			}
			held := func(m *netmember.Member) []byte {
				_, sr, err := m.Store.Roster()
				if err != nil {
					t.Fatal(err)
				}
				return sr.Data
			}
			was := secrets(held(a.Member))
			var said struct{ Roster string }
			soon(t, rel, &said, "sync", root)
			if got := secrets([]byte(said.Roster)); len(got) == 0 || !bytes.Equal(got, was) {
				t.Fatalf("the older kakel holds %d bytes about the secrets, not the %d there are", len(got), len(was))
			}
			c := joinsOld(t, rel, root, "c")
			all = append(all, c.Member)
			sync()
			if got := secrets(held(a.Member)); !bytes.Equal(got, was) {
				t.Error("the older kakel let another in, and changed what it doesn't know")
			}
			if a.seals(t) != first {
				t.Error("the key is another after the older one's change")
			}
			if _, err := c.SecretsKeys(c.u); !errors.Is(err, netmember.ErrNotReader) {
				t.Errorf("the one it let in is told %v", err)
			}

			// It replaces its own keys: nothing is due.
			soon(t, rel, nil, "replace", root)
			sync()
			if now := a.SecretsNow(); now.Due || !now.Here || len(now.Readers) != 2 {
				t.Errorf("after the older one's new keys it stands %+v", now)
			}

			// It removes one that opens the secrets: the new key is due, and the
			// one left makes it.
			soon(t, rel, nil, "remove", root, b.Info.Device)
			all = []*netmember.Member{a.Member, c.Member}
			sync()
			if now := a.SecretsNow(); !now.Due || len(now.Readers) != 1 {
				t.Fatalf("after the older one's removal it stands %+v", now)
			}
			if did, err := a.MendSecrets(ctx(t), a.u); !did || err != nil {
				t.Fatalf("the new key: %v, %v", did, err)
			}
			second := a.seals(t)
			top, err := a.Roster()
			if err != nil {
				t.Fatal(err)
			}
			if ring := network.SecretsKeysOf([]*network.Roster{top}, b.u.Vault); slices.Contains(ring, second) {
				t.Error("the one removed opens the key made after")
			}

			// It uses the recovery sheet. No code that the roster names opens
			// nothing, once the one that syncs was unlocked.
			soon(t, rel, nil, "sync", root)
			var now struct{ Code string }
			soon(t, rel, &now, "remove", root, c.Info.Device, made.Code)
			all = []*netmember.Member{a.Member}
			sync()
			code, err := network.ParseRecoveryCode(now.Code)
			if err != nil {
				t.Fatal(err)
			}
			stand := a.SecretsNow()
			t.Logf("after the older one's sheet it stands %+v", stand)
			if stand.On {
				if !stand.Due {
					t.Error("the older one's new code opens nothing, and no new key is due")
				}
				if did, err := a.MendSecrets(ctx(t), a.u); !did || err != nil {
					t.Fatalf("the new key: %v, %v", did, err)
				}
			} else if err := a.TurnOnSecrets(ctx(t), a.u, a.SecretsNow()); err != nil {
				t.Fatal(err)
			}
			ring, err := a.SecretsKeys(a.u)
			if err != nil || ring[0].Epoch <= second.Epoch || !slices.Contains(ring, first) || !slices.Contains(ring, second) {
				t.Errorf("after the older one's sheet %d keys open: %v", len(ring), err)
			}
			if top, err = a.Roster(); err != nil {
				t.Fatal(err)
			}
			for who, with := range map[string]*ecdh.PrivateKey{"the new code": code.BoxKey(), "the one left": a.u.Vault} {
				if got := network.SecretsKeysOf([]*network.Roster{top}, with); len(got) != len(ring) {
					t.Errorf("%s opens %d keys of %d", who, len(got), len(ring))
				}
			}
			soon(t, rel, &said, "sync", root)
			if got := secrets([]byte(said.Roster)); !bytes.Equal(got, secrets(held(a.Member))) {
				t.Error("the older one doesn't follow")
			}
		})
	}
}
