//go:build !js

package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/network"
)

// KeysFile is where a network relay keeps the network's data keys,
// each wrapped for the kakels and the recovery code that may read it.
// The relay cannot open any of them: each is sealed to a box key it
// does not hold, and a kakel takes one only when it matches the key
// check an admin signed into the roster.
const KeysFile = "keys.json"

// Limits on the wrapped keys the relay keeps.
const (
	// mostKeyEpochs is how many epochs' keys the relay keeps: the newest,
	// and a few before it for records not yet sealed again.
	mostKeyEpochs = 8
	// mostWrappedBytes is how large one wrapped key may be. HPKE with
	// X25519 makes them under a hundred bytes.
	mostWrappedBytes = 512
	mostKeysPush     = 256 << 10
)

// WrappedKeys is one epoch's data key, wrapped for each device by its
// ID (network.WrapDataKey), and for the recovery code. PUT keys takes
// one: the devices named are added to those the relay holds for the
// epoch, and Recovery, when set, replaces the one held.
type WrappedKeys struct {
	Epoch    uint64            `json:"epoch"`
	Devices  map[string][]byte `json:"devices,omitempty"`
	Recovery []byte            `json:"recovery,omitempty"`
}

// KeysPull is what GET keys answers: the epochs the relay keeps, oldest
// first. Every kakel of the network, and the holder of the recovery
// code, may read them all: each key is sealed to one box key alone.
type KeysPull struct {
	Keys []WrappedKeys `json:"keys"`
}

// keysFile is keys.json.
type keysFile struct {
	Keys []WrappedKeys `json:"keys"`
}

// readKeys reads keys.json, which may not be there yet.
func readKeys(path string) ([]WrappedKeys, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f keysFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", path, err)
	}
	return f.Keys, nil
}

// serveKeys hands out the wrapped data keys (GET), or keeps one epoch's
// (PUT, from an admin kakel).
func (s *NetworkServer) serveKeys(w http.ResponseWriter, r *http.Request, c caller) {
	switch r.Method {
	case http.MethodGet:
		s.mu.Lock()
		out := KeysPull{Keys: slices.Clone(s.keys)}
		s.mu.Unlock()
		if out.Keys == nil {
			out.Keys = []WrappedKeys{}
		}
		answerJSON(w, http.StatusOK, out)
	case http.MethodPut:
		// The recovery code's holder too: a server removing the last
		// laptop or desktop with it keeps the new epoch's key.
		if !c.isAdmin() && !c.recovery {
			http.Error(w, "only an admin kakel keeps the network's keys", http.StatusForbidden)
			return
		}
		var k WrappedKeys
		if !readBody(w, r, mostKeysPush, &k) {
			return
		}
		s.mu.Lock()
		status, why := s.putKeysLocked(k)
		s.mu.Unlock()
		if status != http.StatusOK {
			answerJSON(w, status, NetRefused{Why: why})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "keys takes GET and PUT", http.StatusMethodNotAllowed)
	}
}

// putKeysLocked keeps one epoch's wrapped keys, or says why not. Only
// the newest roster's epoch is taken, and only for devices it lists.
func (s *NetworkServer) putKeysLocked(k WrappedKeys) (int, string) {
	newest := s.rosters.newest()
	switch {
	case newest == nil:
		return http.StatusConflict, "the relay holds no roster"
	case k.Epoch != newest.Epoch:
		return http.StatusConflict, fmt.Sprintf("the roster's data key is epoch %d's, not %d's", newest.Epoch, k.Epoch)
	case len(k.Recovery) > mostWrappedBytes:
		return http.StatusBadRequest, "a wrapped key is too large"
	}
	for id, box := range k.Devices {
		if _, ok := newest.Device(id); !ok {
			return http.StatusBadRequest, "the roster has no device " + id
		}
		if len(box) == 0 || len(box) > mostWrappedBytes {
			return http.StatusBadRequest, "a wrapped key is empty or too large"
		}
	}
	// Keys of later epochs are of versions that lost to the one held: they
	// would push this one off the end.
	next := slices.DeleteFunc(slices.Clone(s.keys), func(h WrappedKeys) bool { return h.Epoch > k.Epoch })
	i := slices.IndexFunc(next, func(h WrappedKeys) bool { return h.Epoch == k.Epoch })
	if i < 0 {
		next = append(next, WrappedKeys{Epoch: k.Epoch})
		slices.SortFunc(next, func(a, b WrappedKeys) int { return compareUint(a.Epoch, b.Epoch) })
		i = slices.IndexFunc(next, func(h WrappedKeys) bool { return h.Epoch == k.Epoch })
	}
	e := WrappedKeys{Epoch: k.Epoch, Devices: maps.Clone(next[i].Devices), Recovery: next[i].Recovery}
	if e.Devices == nil {
		e.Devices = map[string][]byte{}
	}
	maps.Copy(e.Devices, k.Devices)
	if len(k.Recovery) > 0 {
		e.Recovery = slices.Clone(k.Recovery)
	}
	// Keys of devices that left the roster go: they read nothing new.
	maps.DeleteFunc(e.Devices, func(id string, _ []byte) bool {
		_, ok := newest.Device(id)
		return !ok
	})
	next[i] = e
	if len(next) > mostKeyEpochs {
		next = next[len(next)-mostKeyEpochs:]
	}
	body, err := json.Marshal(keysFile{Keys: next})
	if err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	if err := writeWhole(filepath.Join(s.dir, KeysFile), body); err != nil {
		s.logf("network relay: keep the keys: %v", err)
		return http.StatusInternalServerError, "the relay could not keep the keys"
	}
	s.keys = next
	return http.StatusOK, ""
}

func compareUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Keys fetches the network's data keys, wrapped, as the relay keeps
// them.
func (c *NetworkClient) Keys(ctx context.Context) (KeysPull, error) {
	var out KeysPull
	_, err := c.do(ctx, http.MethodGet, netKeys, nil, &out)
	return out, err
}

// PutKeys keeps one epoch's wrapped data keys on the relay: the devices
// named are added to those it holds. Only an admin kakel may.
func (c *NetworkClient) PutKeys(ctx context.Context, k WrappedKeys) error {
	_, err := c.do(ctx, http.MethodPut, netKeys, k, nil)
	return err
}

// KeysOf is the epoch's keys as network.WrapForAll wrapped them, to
// push with PutKeys.
func KeysOf(epoch uint64, w network.Wrapped) WrappedKeys {
	return WrappedKeys{Epoch: epoch, Devices: maps.Clone(w.Devices), Recovery: slices.Clone(w.Recovery)}
}
