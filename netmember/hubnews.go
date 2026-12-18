package netmember

import (
	"bytes"
	"crypto/ed25519"
	"slices"

	"github.com/marrasen/kakel/network"
)

// HubNews is one change of the network's hubs. An admin key alone can make
// some of them, so each laptop and desktop says them all.
type HubNews struct {
	Kind network.HubEditKind
	// Hub is the hub now, or the one that went, and Old the one before it,
	// empty for one that is new.
	Hub, Old network.Relay
	// By is the device that signed it, "" when the roster ties its key to
	// none, and ByCode says the recovery code did.
	By     string
	ByCode bool
}

// HubNews is what the versions after was did to the network's hubs, each
// said on its own, as the steps of one change may come at different times.
// Every change network.HubEdits finds is in it, so none goes unsaid.
// When was lost to another version, it is what is different now.
func (m *Member) HubNews(was *network.Roster) []HubNews {
	held, err := m.Store.Rosters(0)
	if err != nil || was == nil || len(held) == 0 {
		return nil
	}
	rs := make([]*network.Roster, len(held))
	for i, sr := range held {
		if rs[i], err = openSigned(sr); err != nil {
			return nil
		}
	}
	top := len(rs) - 1
	i := slices.IndexFunc(rs, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), was.Hash()) })
	if i < 0 {
		return hubNews(was, rs[top], held[top].Signer)
	}
	var out []HubNews
	for ; i < top; i++ {
		out = append(out, hubNews(rs[i], rs[i+1], held[i+1].Signer)...)
	}
	return out
}

func hubNews(was, now *network.Roster, signer ed25519.PublicKey) (out []HubNews) {
	by, byCode := "", was.IsRecoveryKey(signer)
	for _, d := range was.Devices {
		if len(d.Admin) > 0 && bytes.Equal(d.Admin, signer) {
			by = d.ID
		}
	}
	for _, e := range network.HubEdits(was, now) {
		if !e.Hub() {
			continue
		}
		n := HubNews{Kind: e.Kind, By: by, ByCode: byCode}
		if e.Old != nil {
			n.Old, n.Hub = *e.Old, *e.Old
		}
		if e.New != nil && e.Kind != network.HubDropped {
			n.Hub = *e.New
		}
		out = append(out, n)
	}
	return out
}
