package serve

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"golang.org/x/crypto/ssh"
)

// The heads two kakels tell each other as they meet name every record of the
// network, about 48 bytes each, and one SSH packet holds 256 KiB: a longer
// one breaks the connection it is sent on. So a NetHello carries the heads
// that fit (mostHeadsBytes), says when there are more (NetHello.AllHeads), and
// the rest go over in parts: the caller asks for the other's and hands over
// its own (reqNetworkHeads).
//
// A kakel older than this, up to v0.12.2-beta.31, knows no parts. Called by
// one that holds more heads than fit, it is handed the newest rosters and the
// heads that fit, and is not asked where it stands: its answer, with all its
// heads, could break the connection.

// reqNetworkHeads asks for a part of the heads a kakel holds, or hands one
// over: a headsPart both ways. A kakel that knows no parts answers false.
const reqNetworkHeads = "network-heads@kakel"

const (
	// mostHeadsBytes is the most bytes of heads in one request, beside
	// mostRostersBytes of rosters: as base64, in a headsPart, they are
	// 128 KiB.
	mostHeadsBytes = 96 << 10
	// mostAllHeads is the most bytes of heads one kakel takes from another.
	mostAllHeads = 32 << 20
)

// answersHeads is false in a test for a kakel that knows no parts.
var answersHeads = true

// headsPart is a part of the heads a kakel holds, or asks for one.
type headsPart struct {
	Network string `json:"network"`
	// Ask says it asks for the part from From on.
	Ask  bool `json:"ask,omitempty"`
	From int  `json:"from,omitempty"`
	// Sum is the sum of all the heads (headsSum), Total how many bytes they
	// are, and Part those from From on.
	Sum   []byte `json:"sum,omitempty"`
	Total int    `json:"total,omitempty"`
	Part  []byte `json:"part,omitempty"`
}

// headsHere are the heads a client is handing over or being handed, between
// two parts. Only the goroutine answering the client's requests uses it.
type headsHere struct {
	giving, taking headsParts
}

// headsParts are heads on their way in parts.
type headsParts struct {
	sum []byte
	raw []byte
}

// headsSum is the sum of heads, the same whatever order they are in.
func headsSum(heads json.RawMessage) []byte {
	var each []json.RawMessage
	if json.Unmarshal(heads, &each) != nil {
		sum := sha256.Sum256(heads)
		return sum[:]
	}
	slices.SortFunc(each, func(a, b json.RawMessage) int { return bytes.Compare(a, b) })
	h := sha256.New()
	for _, e := range each {
		sum := sha256.Sum256(e)
		h.Write(sum[:])
	}
	return h.Sum(nil)
}

// fitting is h with the heads that fit in one request, the smallest first,
// and the sum of all when some are left out. A kakel with more heads than
// another takes says nothing of those left out.
func (h NetHello) fitting() NetHello {
	if len(h.Heads) <= mostHeadsBytes {
		return h
	}
	all := h.Heads
	h.Heads = nil
	if len(all) <= mostAllHeads {
		h.AllHeads = headsSum(all)
	}
	var each, fit []json.RawMessage
	if json.Unmarshal(all, &each) != nil {
		return h
	}
	slices.SortStableFunc(each, func(a, b json.RawMessage) int { return cmp.Compare(len(a), len(b)) })
	size := 2
	for _, e := range each {
		if size += len(e) + 1; size > mostHeadsBytes {
			break
		}
		fit = append(fit, e)
	}
	if len(fit) > 0 {
		h.Heads, _ = json.Marshal(fit)
	}
	return h
}

// part is the part of p's heads from from on.
func (p *headsParts) part(from int) (headsPart, error) {
	if from < 0 || from > len(p.raw) {
		return headsPart{}, errors.New("there is no such part of the heads")
	}
	return headsPart{Sum: p.sum, Total: len(p.raw), From: from, Part: p.raw[from:min(from+mostHeadsBytes, len(p.raw))]}, nil
}

// add takes the next part, and reports whether it was the last.
func (p *headsParts) add(next headsPart) (bool, error) {
	if next.From == 0 {
		*p = headsParts{sum: next.Sum}
	}
	switch {
	case next.Total > mostAllHeads:
		*p = headsParts{}
		return false, fmt.Errorf("%d bytes of heads are more than one kakel takes from another", next.Total)
	case next.From != len(p.raw) || !bytes.Equal(next.Sum, p.sum) || len(next.Part) == 0 || len(p.raw)+len(next.Part) > next.Total:
		*p = headsParts{}
		return false, errors.New("the parts of the heads don't follow each other")
	}
	p.raw = append(p.raw, next.Part...)
	if len(p.raw) < next.Total {
		return false, nil
	}
	if !json.Valid(p.raw) || !bytes.Equal(headsSum(p.raw), p.sum) {
		*p = headsParts{}
		return false, errors.New("the parts of the heads don't make up what was said")
	}
	return true, nil
}

// answerHeads answers a kakel of the network that asks for a part of this
// one's heads, or hands over one of its own, said.
func (s *Server) answerHeads(c *Client, p *NetPeer, said string) ([]byte, error) {
	var they headsPart
	if err := json.Unmarshal([]byte(said), &they); err != nil {
		return nil, errors.New("that request could not be read")
	}
	me, ok := p.Hello()
	if !ok || me.Network != they.Network {
		return nil, errors.New("not of this network")
	}
	if !they.Ask {
		all, err := c.heads.taking.add(they)
		if err != nil || !all {
			return nil, err
		}
		raw := c.heads.taking.raw
		c.heads.taking = headsParts{}
		return nil, p.Heard(NetHello{Network: they.Network, Heads: raw})
	}
	if they.From == 0 {
		// As they are now, until the last part is asked for.
		c.heads.giving = headsParts{}
		if len(me.Heads) <= mostAllHeads {
			c.heads.giving = headsParts{sum: headsSum(me.Heads), raw: me.Heads}
		}
	}
	part, err := c.heads.giving.part(they.From)
	if err != nil {
		return nil, err
	}
	if part.From+len(part.Part) == part.Total {
		c.heads.giving = headsParts{}
	}
	part.Network = me.Network
	raw, err := json.Marshal(part)
	return ssh.Marshal(netSaid{JSON: string(raw)}), err
}

// errNoParts says the other kakel is too old to take heads in parts.
var errNoParts = errors.New("serve: the other kakel takes no heads in parts")

// sendPart asks the other kakel for a part of its heads, or hands one over.
func (w *Window) sendPart(p headsPart) (headsPart, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return headsPart{}, err
	}
	ok, reply, err := w.client.SendRequest(reqNetworkHeads, true, ssh.Marshal(netSaid{JSON: string(raw)}))
	var back headsPart
	var said netSaid
	switch {
	case err != nil:
		return back, err
	case !ok && len(reply) == 0:
		return back, errNoParts
	case !ok:
		return back, errors.New("serve: the other kakel, of the heads: " + Plain(string(reply)))
	case !p.Ask:
		return back, nil
	case ssh.Unmarshal(reply, &said) != nil || json.Unmarshal([]byte(said.JSON), &back) != nil:
		return back, errors.New("serve: the other kakel's heads could not be read")
	}
	return back, nil
}

// askHeads asks the other kakel for all the heads it holds. first is the
// first part, when it was asked for already.
func (w *Window) askHeads(network string, first *headsPart) (json.RawMessage, error) {
	var got headsParts
	for {
		next := first
		if first = nil; next == nil {
			part, err := w.sendPart(headsPart{Network: network, Ask: true, From: len(got.raw)})
			if err != nil {
				return nil, err
			}
			next = &part
		}
		if next.Total == 0 {
			return nil, nil
		}
		all, err := got.add(*next)
		if err != nil {
			return nil, fmt.Errorf("serve: the other kakel's heads: %w", err)
		}
		if all {
			return got.raw, nil
		}
	}
}

// giveHeads hands the other kakel all the heads this one holds.
func (w *Window) giveHeads(network string, heads json.RawMessage) error {
	all := headsParts{sum: headsSum(heads), raw: heads}
	for from := 0; from < len(heads); {
		part, err := all.part(from)
		if err != nil {
			return err
		}
		part.Network = network
		if _, err := w.sendPart(part); err != nil {
			return err
		}
		from += len(part.Part)
	}
	return nil
}

// meetOld hands a kakel that knows no parts the newest rosters this one
// holds and the heads that fit, and doesn't ask where it stands. It always
// returns an error, for the log.
func (w *Window) meetOld(p *NetPeer, me NetHello) error {
	give := me.fitting()
	give.AllHeads = nil
	if p.After != nil {
		give.Rosters = p.give(me.Roster-min(me.Roster, forkTail), true)
	}
	raw, err := json.Marshal(give)
	if err != nil {
		return err
	}
	ok, why, err := w.client.SendRequest(reqNetworkRosters, true, ssh.Marshal(netSaid{JSON: string(raw)}))
	switch {
	case err != nil:
		return err
	case !ok:
		return errors.New("serve: the other kakel took no roster: " + Plain(string(why)))
	}
	return errors.New("serve: the other kakel is too old to say where it stands in so large a network. It was handed this kakel's newest rosters. Update it")
}
