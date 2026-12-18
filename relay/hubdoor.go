//go:build !js

package relay

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/marrasen/kakel/network"
)

// The door of a hub: how its one UDP port tells the datagrams of QUIC
// from WireGuard's, and stays silent to strangers
// (review/network-from-nothing-plan.md, "QUIC and WireGuard on one
// port").
//
// Each datagram that carries QUIC starts with a tag of 8 bytes: an
// HMAC-SHA256 of the whole rest of it, made with the door key. A datagram
// with the right tag goes to QUIC, and any other to WireGuard, which
// answers nobody it doesn't know. The two ways have a key each, so what
// the hub sent isn't let in when it is sent back to it.
//
// The tag is a door and not a lock: who was once in the network knows the
// door key. The certificates behind it keep people out.

const (
	// DoorKeyBytes is how long a door key is.
	DoorKeyBytes = network.DoorKeySize
	// DoorKeyFile is where a network relay run on its own keeps its door
	// key, in its -dir.
	DoorKeyFile = "door_key"

	// hubTag is how long the tag of a datagram is.
	hubTag = 8
	// hubPacket is the size of QUIC's packets. With the tag and the
	// headers of UDP and IPv6 a datagram is 1256 bytes, under the 1280
	// that every network takes.
	hubPacket = 1200
	// mostDatagram is the longest datagram that may be QUIC's.
	mostDatagram = 1500
	// mostFirsts is how many first datagrams the hub remembers, so one
	// caught and sent again gets no answer.
	mostFirsts = 1 << 16
)

// NewDoorKey is a new random door key.
func NewDoorKey() []byte {
	k := make([]byte, DoorKeyBytes)
	_, _ = rand.Read(k)
	return k
}

// ParseDoorKey reads a door key as it is printed, in base64.
func ParseDoorKey(s string) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(k) != DoorKeyBytes {
		return nil, errors.New("that is not a door key; check it for typing mistakes")
	}
	return k, nil
}

// KeptDoorKey is the door key kept in dir, in DoorKeyFile, made there
// the first time: a hub's own until a roster names the network's.
func KeptDoorKey(dir string) ([]byte, error) { return keptDoorKey(dir) }

// keptDoorKey is the door key kept in dir, made there the first time.
func keptDoorKey(dir string) ([]byte, error) {
	path := filepath.Join(dir, DoorKeyFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		k := NewDoorKey()
		if err := writeWhole(path, []byte(base64.StdEncoding.EncodeToString(k)+"\n")); err != nil {
			return nil, fmt.Errorf("keep the door key: %w", err)
		}
		return k, nil
	}
	if err != nil {
		return nil, err
	}
	k, err := ParseDoorKey(string(b))
	if err != nil {
		return nil, fmt.Errorf("%s holds no door key. Put back the one it held, or move it away to make a new one", path)
	}
	return k, nil
}

// derived is a key made from key for one purpose.
func derived(key []byte, purpose string) []byte {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte(purpose))
	return m.Sum(nil)
}

// tagger makes and checks the tags of datagrams going one way.
type tagger struct{ pool sync.Pool }

// tagging is a hash in a tagger's pool, with room for its sum.
type tagging struct {
	h   hash.Hash
	sum [sha256.Size]byte
}

func newTagger(key []byte) *tagger {
	return &tagger{pool: sync.Pool{New: func() any { return &tagging{h: hmac.New(sha256.New, key)} }}}
}

// put writes b's tag into the first hubTag bytes of to.
func (t *tagger) put(to, b []byte) {
	g := t.pool.Get().(*tagging)
	g.h.Reset()
	_, _ = g.h.Write(b)
	copy(to[:hubTag], g.h.Sum(g.sum[:0]))
	t.pool.Put(g)
}

// seal writes b with its tag before it into to, and returns it.
func (t *tagger) seal(to, b []byte) []byte {
	to = to[:hubTag+len(b)]
	copy(to[hubTag:], b)
	t.put(to, b)
	return to
}

// open is what datagram d carries, and false when its tag is wrong.
func (t *tagger) open(d []byte) ([]byte, bool) {
	if len(d) <= hubTag || len(d) > mostDatagram {
		return nil, false
	}
	var want [hubTag]byte
	t.put(want[:], d[hubTag:])
	return d[hubTag:], hmac.Equal(want[:], d[:hubTag])
}

// hubDoor is a door key put to use: the tags of the datagrams to the hub
// and from it.
type hubDoor struct {
	key      []byte
	to, from *tagger
}

func newHubDoor(key []byte) (*hubDoor, error) {
	if len(key) != DoorKeyBytes {
		return nil, fmt.Errorf("a door key is %d bytes, not %d", DoorKeyBytes, len(key))
	}
	return &hubDoor{key: key, to: newTagger(derived(key, "kakel hub: to the hub")),
		from: newTagger(derived(key, "kakel hub: from the hub"))}, nil
}

// askFor is the TLS server name that asks the hub for the certificate
// with pin, in QUIC's hello. Anybody watching can read that hello, so the
// name tells them nothing: it is random, and only who has the door key
// and the pin can tell which certificate it asks for. It is sent only
// after the hub showed another certificate than the one pinned, as while
// its certificate is being replaced.
func (d *hubDoor) askFor(pin []byte) string {
	var nonce [8]byte
	_, _ = rand.Read(nonce[:])
	return d.nameFor(nonce[:], pin)
}

func (d *hubDoor) nameFor(nonce, pin []byte) string {
	m := hmac.New(sha256.New, derived(d.key, "kakel hub: certificate"))
	_, _ = m.Write(nonce)
	_, _ = m.Write(pin)
	return hex.EncodeToString(nonce) + hex.EncodeToString(m.Sum(nil)[:16])
}

// asksFor reports whether name asks for the certificate with pin.
func (d *hubDoor) asksFor(name string, pin []byte) bool {
	if len(name) != 2*(8+16) {
		return false
	}
	nonce, err := hex.DecodeString(name[:16])
	return err == nil && hmac.Equal([]byte(name), []byte(d.nameFor(nonce, pin)))
}

// firsts remembers the tags of the newest datagrams it is told of, up to
// most of them: those a connection starts with, or others answered.
type firsts struct {
	mu   sync.Mutex
	seen map[[hubTag]byte]struct{}
	ring [][hubTag]byte
	next int
	most int
}

func newFirsts(most int) *firsts { return &firsts{seen: map[[hubTag]byte]struct{}{}, most: most} }

// has reports whether a datagram with tag came before.
func (f *firsts) has(tag [hubTag]byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.seen[tag]
	return ok
}

// again reports whether a datagram with tag came before, and remembers it.
func (f *firsts) again(tag [hubTag]byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.seen[tag]; ok {
		return true
	}
	f.seen[tag] = struct{}{}
	if len(f.ring) < f.most {
		f.ring = append(f.ring, tag)
		return false
	}
	delete(f.seen, f.ring[f.next])
	f.ring[f.next] = tag
	f.next = (f.next + 1) % f.most
	return false
}

// isFirst reports whether the QUIC packet b is one a connection starts
// with: version 1's Initial.
func isFirst(b []byte) bool { return b[0]&0xf0 == 0xc0 }

// isWireGuard reports whether datagram d starts as WireGuard's four kinds
// of message do. A tag starts so once in a billion datagrams, and QUIC
// sends what one of those carried again. So a phone's datagrams cost no
// tag.
func isWireGuard(d []byte) bool {
	return len(d) >= 4 && d[0] >= 1 && d[0] <= 4 && d[1] == 0 && d[2] == 0 && d[3] == 0
}
