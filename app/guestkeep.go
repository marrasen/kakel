package app

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/kakel/guestconn"
)

// guestKeep is what a guest window keeps of its share, as a browser's tab
// keeps it: the key it joined with, for as long as the window is open, so
// that a lost connection comes back in. Where the host lets its guest
// come back from elsewhere, the key is kept in a file too, by the share,
// readable by the user alone, for the link opened again after kakel
// restarts.
type guestKeep struct {
	// path is the file, "" for none, and secret the share's, which the
	// key kept is for.
	path   string
	secret guestconn.Secret

	mu      sync.Mutex
	key     guestconn.Key
	have    bool
	lasting bool
	// fromLasting says the key was found in the file, and the window has
	// not come in with it yet: the host is told, and lets it in only
	// while its guest may come back from elsewhere.
	fromLasting atomic.Bool
}

// guestKeyFile is what a guest key file holds: the key, and the SHA-256
// of the share's secret it is for, which tells one host from another
// and is no use to whoever reads it.
type guestKeyFile struct {
	SecretHash string `json:"secretHash"`
	Key        string `json:"key"`
}

// guestKeysKept is how long a guest key file is kept unchanged: longer
// than a host keeps a share for a guest who is away.
const guestKeysKept = 30 * 24 * time.Hour

// newGuestKeep keeps the key of the share id on the relay host, of
// secret, with its file in dir, or none for "". Files there older than
// guestKeysKept are removed.
func newGuestKeep(dir, host, id string, secret guestconn.Secret) *guestKeep {
	k := &guestKeep{secret: secret}
	if dir != "" && id != "" {
		k.path = filepath.Join(dir, guestKeyName(host, id))
		removeOldGuestKeys(dir, time.Now().Add(-guestKeysKept))
	}
	return k
}

// guestKeyName is the file the key of the share id on the relay host is
// kept in: by the relay and the share, as the guest windows are told
// apart, so the same share ID and secret behind another relay never
// come back in with it. The relay is in it by a hash, as a host may
// hold what no file name may.
func guestKeyName(host, id string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(host)))
	return "guest-" + id + "-" + hex.EncodeToString(sum[:8]) + ".json"
}

// removeOldGuestKeys removes the guest key files in dir last written
// before since.
func removeOldGuestKeys(dir string, since time.Time) {
	old, _ := filepath.Glob(filepath.Join(dir, "guest-*.json"))
	for _, p := range old {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.ModTime().Before(since) {
			if err := os.Remove(p); err != nil {
				log.Printf("couldn't remove an old key of a shared window: %v", err)
			}
		}
	}
}

// secretHash is the SHA-256 of secret, as a key file keeps it.
func secretHash(secret guestconn.Secret) string {
	sum := sha256.Sum256([]byte(secret.String()))
	return hex.EncodeToString(sum[:])
}

// Load implements guestview.Keep: the key the window holds, or the one in
// the file, kept with the same secret.
func (k *guestKeep) Load() (guestconn.Key, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.have {
		return k.key, true
	}
	if k.path == "" {
		return guestconn.Key{}, false
	}
	raw, err := os.ReadFile(k.path)
	if err != nil {
		return guestconn.Key{}, false
	}
	var t guestKeyFile
	if json.Unmarshal(raw, &t) != nil {
		return guestconn.Key{}, false
	}
	if subtle.ConstantTimeCompare([]byte(t.SecretHash), []byte(secretHash(k.secret))) != 1 {
		return guestconn.Key{}, false
	}
	key, err := guestconn.ParseKey(t.Key)
	if err != nil {
		return guestconn.Key{}, false
	}
	k.key, k.have = key, true
	k.fromLasting.Store(true)
	return key, true
}

// Save implements guestview.Keep.
func (k *guestKeep) Save(key guestconn.Key) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.key, k.have = key, true
	if k.lasting {
		k.write()
	}
}

// Joined implements guestview.Keep: a key from the file has come in.
func (k *guestKeep) Joined() { k.fromLasting.Store(false) }

// Clear implements guestview.Keep.
func (k *guestKeep) Clear() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.key, k.have = guestconn.Key{}, false
	k.remove()
}

// Lasting implements guestview.Keep: the key is kept in the file, or
// taken out of it.
func (k *guestKeep) Lasting(on bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.lasting = on
	switch {
	case !on:
		k.remove()
	case k.have:
		k.write()
	}
}

// write keeps the key in the file, readable by the user alone. What goes
// wrong is logged, and the window keeps the key while it is open.
func (k *guestKeep) write() {
	if k.path == "" {
		return
	}
	// The key kept for it past the window, not the window's own: see
	// guestconn.Key.Lasting.
	raw, err := json.Marshal(guestKeyFile{SecretHash: secretHash(k.secret), Key: k.key.Lasting().String()})
	if err != nil {
		return
	}
	if err := writePrivate(k.path, raw); err != nil {
		log.Printf("couldn't keep the key of a shared window for after a restart: %v", err)
	}
}

// remove takes the file away, where there is one.
func (k *guestKeep) remove() {
	if k.path == "" {
		return
	}
	if err := os.Remove(k.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("couldn't remove the key of a shared window: %v", err)
	}
}

// writePrivate writes raw to path, readable by the user alone: written
// whole beside it first, and moved into its place.
func writePrivate(path string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".guest-*")
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o600)
	}
	if err == nil {
		err = renameOver(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
