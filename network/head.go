package network

import (
	"crypto/ed25519"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// ErrStale says a record is older than a writer's head says it should
// be: the relay served an old copy.
var ErrStale = errors.New("network: the record is older than a head says")

// ErrHeadOld says a head is not newer than the one held for its writer.
var ErrHeadOld = errors.New("network: the head is not newer than the one held")

// Head is a writer's signed list of the records it wrote last, by ID,
// with their revisions. Seq goes up by at least one with each head the
// writer signs.
type Head struct {
	Writer    string            `json:"writer"`
	Seq       uint64            `json:"seq"`
	Revisions map[string]uint64 `json:"revisions"`
}

// SignedHead is a head, its bytes exactly as signed, and the signature.
type SignedHead struct {
	Data []byte `json:"data"`
	Sig  []byte `json:"sig"`
}

// SignHead signs a head with the writer's device key.
func SignHead(network string, h Head, key ed25519.PrivateKey) (SignedHead, error) {
	if err := h.check(); err != nil {
		return SignedHead{}, err
	}
	data, err := json.Marshal(h)
	if err != nil {
		return SignedHead{}, fmt.Errorf("network: encode the head: %w", err)
	}
	sig, err := sign(key, domainHead, network, data)
	if err != nil {
		return SignedHead{}, err
	}
	return SignedHead{Data: data, Sig: sig}, nil
}

// OpenHead checks a head was signed by its writer, a device in the
// roster.
func OpenHead(r *Roster, s SignedHead) (Head, error) {
	h, err := decodeHead(s.Data)
	if err != nil {
		return Head{}, err
	}
	d, ok := r.Device(h.Writer)
	if !ok {
		return Head{}, ErrUnknownWriter
	}
	if err := verify(d.DeviceKey, domainHead, r.Network, s.Data, s.Sig); err != nil {
		return Head{}, err
	}
	return h, nil
}

func decodeHead(data []byte) (Head, error) {
	if len(data) == 0 || len(data) > maxSigned {
		return Head{}, ErrMalformed
	}
	var h Head
	if err := decodeStrict(data, &h); err != nil {
		return Head{}, err
	}
	return h, h.check()
}

func (h Head) check() error {
	if !ValidID(h.Writer) || h.Seq == 0 || h.Seq > MaxRevision {
		return ErrMalformed
	}
	for id, rev := range h.Revisions {
		if !ValidID(id) || rev > MaxRevision {
			return ErrMalformed
		}
	}
	return nil
}

// Heads holds the newest head of each writer, by writer ID. Put only
// heads from OpenHead in it.
type Heads map[string]Head

// Add keeps h when it is newer than the head held for its writer.
func (hs Heads) Add(h Head) error {
	if old, ok := hs[h.Writer]; ok && h.Seq <= old.Seq {
		return ErrHeadOld
	}
	h.Revisions = maps.Clone(h.Revisions)
	hs[h.Writer] = h
	return nil
}

// Check reports ErrStale when a head names a higher revision of rec
// than rec has. Only the heads of writers that may write rec count (see
// Allowed): a server's head naming a shared record, or another device's
// own record, at a high revision says nothing, so a stolen server
// cannot freeze records it may not write.
func (hs Heads) Check(r *Roster, rec Record) error {
	for _, h := range hs {
		rev := h.Revisions[rec.ID]
		if rev <= rec.Revision {
			continue
		}
		probe := rec
		probe.Writer = h.Writer
		if Allowed(r, nil, probe) != nil {
			continue
		}
		return fmt.Errorf("%w: %s has revision %d, and %s wrote revision %d",
			ErrStale, rec.ID, rec.Revision, h.Writer, rev)
	}
	return nil
}

// Missing lists, sorted, the records some head names at a higher
// revision than held has, or that held lacks: what a relay is holding
// back, delete markers included. held maps record IDs to the revisions
// of the copies held. A head may name a record its writer may not
// write; fetch it, and Check and OpenRecord sort that out.
func (hs Heads) Missing(held map[string]uint64) []string {
	want := map[string]bool{}
	for _, h := range hs {
		for id, rev := range h.Revisions {
			if rev > held[id] {
				want[id] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(want))
}

// Prune drops the heads of writers no longer in the roster.
func (hs Heads) Prune(r *Roster) {
	for w := range hs {
		if _, ok := r.Device(w); !ok {
			delete(hs, w)
		}
	}
}
