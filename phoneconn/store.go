package phoneconn

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

// Store is what the browser keeps for the page, past it: its localStorage.
// A browser may refuse it, or have lost what it kept, and the page works on
// for as long as it is open.
type Store interface {
	// Load is what is kept under key, false for nothing, or for a store
	// that can't be read.
	Load(key string) (string, bool)
	// Save keeps value under key.
	Save(key, value string) error
}

// NoStore keeps nothing, as a browser that refuses the page its storage.
type NoStore struct{}

// Load implements Store.
func (NoStore) Load(string) (string, bool) { return "", false }

// Save implements Store.
func (NoStore) Save(string, string) error { return errors.New("nothing is kept") }

// keyAt and namesAt are where the browser's key and the computers' names are
// kept for the hub at hub. The page's storage is the hub's address's alone,
// as a browser keeps it by the page's address; the address is in the key
// too, so that nothing kept for one hub is taken for another's.
func keyAt(hub string) string   { return "kakel-phone-key " + hub }
func namesAt(hub string) string { return "kakel-phone-names " + hub }

// keptKey is the browser's key as it is kept.
type keptKey struct {
	// Seed is the Ed25519 private key's seed, in base64.
	Seed string `json:"seed"`
}

// Key is the browser's own key for the hub at hub: the one kept in s, or a
// new one, made and kept. kept says it is kept, and so lasts past the page;
// a key that couldn't be kept still works while the page is open. The key
// is never logged, and never in an address or an error.
func Key(s Store, hub string) (key ssh.Signer, kept bool, err error) {
	if text, ok := s.Load(keyAt(hub)); ok {
		var k keptKey
		if json.Unmarshal([]byte(text), &k) == nil {
			if seed, err := base64.StdEncoding.DecodeString(k.Seed); err == nil && len(seed) == ed25519.SeedSize {
				if signer, err := ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(seed)); err == nil {
					return signer, true, nil
				}
			}
		}
		// What is kept is no key: a new one takes its place.
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, false, errors.New("the browser's key can't be made: there is no randomness")
	}
	signer, err := ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(seed))
	if err != nil {
		return nil, false, errors.New("the browser's key can't be made")
	}
	text, _ := json.Marshal(keptKey{Seed: base64.StdEncoding.EncodeToString(seed)})
	if s.Save(keyAt(hub), string(text)) != nil {
		return signer, false, nil
	}
	// Kept only if it reads back so: a browser may take it, and drop it.
	got, ok := s.Load(keyAt(hub))
	return signer, ok && got == string(text), nil
}

// mostName is the longest name of a computer that is kept, in bytes.
const mostName = 256

// names are the last names the computers gave themselves, by device ID.
type names struct {
	s   Store
	at  string
	all map[string]string
}

// loadNames is the names kept in s for the hub at hub, none where nothing
// is kept or it can't be read.
func loadNames(s Store, hub string) *names {
	n := &names{s: s, at: namesAt(hub), all: map[string]string{}}
	if text, ok := s.Load(n.at); ok {
		var all map[string]string
		if json.Unmarshal([]byte(text), &all) == nil {
			for id, name := range all {
				if id != "" && len(id) <= mostID && name != "" && len(name) <= mostName && utf8.ValidString(name) {
					n.all[id] = name
				}
			}
		}
	}
	return n
}

// of is the name kept for id, "" for none.
func (n *names) of(id string) string { return n.all[id] }

// set keeps name for id, when it is new. Only the computers in keep are
// kept, so that one taken off the list goes from the browser too.
func (n *names) set(id, name string, keep []string) error {
	if name == "" || len(name) > mostName || n.all[id] == name {
		return nil
	}
	n.all[id] = name
	in := map[string]bool{}
	for _, k := range keep {
		in[k] = true
	}
	for k := range n.all {
		if !in[k] {
			delete(n.all, k)
		}
	}
	text, err := json.Marshal(n.all)
	if err != nil {
		return err
	}
	if err := n.s.Save(n.at, string(text)); err != nil {
		return fmt.Errorf("the computers' names can't be kept: %w", err)
	}
	return nil
}
