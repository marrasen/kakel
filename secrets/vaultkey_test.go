package secrets

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"golang.org/x/crypto/ssh"
)

// The vault key of this computer is in the store, and nothing that lists,
// shows, types, changes, exports or imports secrets reaches it. A second window
// with the same store reads it, and a lock closes it.
func TestTheVaultKeyIsOutOfReach(t *testing.T) {
	v, key, path := aVault(t)
	const private = "x25519:cHJpdmF0ZQ=="
	id, err := v.PutVaultKey(private)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(Item{Name: "margit", Logins: []string{"a@b"}}, "hunter2"); err != nil {
		t.Fatal(err)
	}
	if items, err := v.Items(); err != nil || len(items) != 1 || items[0].Name != "margit" {
		t.Errorf("the list is %v, %v", items, err)
	}
	for what, read := range map[string]func(string) (string, error){"Secret": v.Secret, "SecretUnasked": v.SecretUnasked} {
		if got, err := read(id); got != "" || !errors.Is(err, ErrNoSuchItem) {
			t.Errorf("%s gives %q, %v", what, got, err)
		}
	}
	for what, put := range map[string]func() (Item, error){
		"Put over it":         func() (Item, error) { return v.Put(Item{ID: id, Name: "mine", Kind: Password}, "x") },
		"PutDetails of it":    func() (Item, error) { return v.PutDetails(Item{ID: id, Name: "mine", Kind: Password}) },
		"Put of the kind":     func() (Item, error) { return v.Put(Item{Name: "mine", Kind: VaultKey}, "x") },
		"PutDetails, to kind": func() (Item, error) { return v.PutDetails(Item{ID: mustItems(t, v)[0].ID, Name: "m", Kind: VaultKey}) },
	} {
		if it, err := put(); err == nil {
			t.Errorf("%s made %v", what, it)
		}
	}
	all, err := v.Everything()
	if err != nil || slices.ContainsFunc(all, func(e Export) bool { return e.Value == private || e.Kind == VaultKey }) {
		t.Errorf("the export has it: %v", err)
	}
	var b bytes.Buffer
	if err := WriteCSV(&b, all); err != nil || bytes.Contains(b.Bytes(), []byte("x25519")) || bytes.Contains(b.Bytes(), []byte("vault key")) {
		t.Errorf("the file exported names it: %v\n%s", err, b.String())
	}
	if kindOf(string(VaultKey)) != VaultKey || !VaultKey.OfNetwork() {
		t.Error("a file read in may bring one")
	}
	if n, _, err := v.Import([]Export{{Item: Item{Name: "n", Kind: VaultKey}, Value: "x"}}, KeepBoth); n != 0 || err != nil {
		t.Errorf("an import brought %d: %v", n, err)
	}

	again, err := Open(path)
	if err == nil {
		err = again.Unlock([]ssh.Signer{key})
	}
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.VaultKeySecret(id); got != private || err != nil {
		t.Errorf("a second window reads %q, %v", got, err)
	}
	if _, err := again.VaultKeySecret(mustItems(t, v)[0].ID); !errors.Is(err, ErrNoSuchItem) {
		t.Errorf("a password is read as one: %v", err)
	}
	again.Lock()
	if _, err := again.VaultKeySecret(id); !errors.Is(err, ErrLocked) {
		t.Errorf("read while locked: %v", err)
	}
	if err := v.Remove(id); err != nil {
		t.Fatal(err)
	}
	if _, err := v.VaultKeySecret(id); !errors.Is(err, ErrNoSuchItem) {
		t.Errorf("still there after it was removed: %v", err)
	}
}

// In the file a vault key is a phone's key of no phone. An older kakel, which
// doesn't know the vault key's own kind, offers such a one to sign in with, or to
// copy or type, as little as it does a phone's. A real phone's key stays one.
func TestAnOlderKakelTakesAVaultKeyForAPhones(t *testing.T) {
	v, key, path := aVault(t)
	const private = "x25519:cHJpdmF0ZQ=="
	id, err := v.PutVaultKey(private)
	if err != nil {
		t.Fatal(err)
	}
	phone, err := v.Put(Item{Name: "phone", Kind: PhoneKey, Phone: "p", Network: "n"}, "cHJpdmF0ZQ==")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.PutVaultKey("cHJpdmF0ZQ=="); err == nil {
		t.Error("a key that can't be told from a phone's is kept")
	}
	f, err := readFile(path)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := unseal(v.data, f.Nonce, f.Sealed, nil)
	if err != nil {
		t.Fatal(err)
	}
	var c contents
	if err := json.Unmarshal(plain, &c); err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Entries {
		if e.Kind != PhoneKey || e.ID == id && (e.Phone != "" || e.Network != "" || e.Value != private) {
			t.Errorf("the file has %+v", e.Item)
		}
	}
	// Written again by an older kakel it is as it was.
	again, err := Open(path)
	if err == nil {
		err = again.Unlock([]ssh.Signer{key})
	}
	if err != nil {
		t.Fatal(err)
	}
	if items := mustItems(t, again); len(items) != 1 || items[0].ID != phone.ID || items[0].Kind != PhoneKey {
		t.Errorf("the list is %+v", items)
	}
	if got, err := again.VaultKeySecret(id); got != private || err != nil {
		t.Errorf("read back it is %q, %v", got, err)
	}
}

func mustItems(t *testing.T, v *Vault) []Item {
	t.Helper()
	items, err := v.Items()
	if err != nil || len(items) == 0 {
		t.Fatalf("items %v, %v", items, err)
	}
	return items
}
