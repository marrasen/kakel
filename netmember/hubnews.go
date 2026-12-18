package netmember

import (
	"bytes"
	"crypto/ed25519"
	"slices"

	"github.com/marrasen/kakel/network"
)

// HubNewsKind is what a roster version did to the hubs, for HubNews.
type HubNewsKind int

// What a roster version did to a hub.
const (
	// HubAdded is one more hub.
	HubAdded HubNewsKind = iota
	// HubDropped is a hub taken off.
	HubDropped
	// HubTaken is a hub in the place of another, moved or replaced.
	HubTaken
	// HubCert is a new certificate of the same kakel's hub.
	HubCert
	// HubElsewhere is another address, port or kakel of the same hub.
	HubElsewhere
)

// HubNews is one change of the network's hubs. An admin key alone can make
// some of them, so each laptop and desktop says them all.
type HubNews struct {
	Kind HubNewsKind
	// Hub is the hub now, or the one that went, and Old the one before it.
	Hub, Old network.Relay
	// By is the device that signed it, "" when the roster ties its key to
	// none, and ByCode says the recovery code did.
	By     string
	ByCode bool
}

// HubNews is what the versions after was did to the network's hubs, each
// said on its own, as the steps of one change may come at different times.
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
	say := func(k HubNewsKind, hub, old network.Relay) {
		out = append(out, HubNews{Kind: k, Hub: hub, Old: old, By: by, ByCode: byCode})
	}
	gone := slices.DeleteFunc(network.DroppedHubs(was, now), func(rl network.Relay) bool { return rl.Hub == nil })
	for _, rl := range network.NewHubs(was, now) {
		if rl.Hub == nil {
			continue
		}
		// The same kakel's old hub first: that is a new certificate.
		i := slices.IndexFunc(gone, func(o network.Relay) bool { return o.Hub.Device == rl.Hub.Device })
		kind := HubCert
		if i < 0 && len(gone) > 0 {
			i, kind = 0, HubTaken
		}
		if i < 0 {
			say(HubAdded, rl, network.Relay{})
			continue
		}
		old := gone[i]
		gone = slices.Delete(gone, i, i+1)
		say(kind, rl, old)
	}
	for _, rl := range gone {
		say(HubDropped, rl, rl)
	}
	for _, rl := range was.Relays {
		if x := now.RelayByPin(rl.Pin); x != nil && rl.Hub != nil && x.Hub != nil &&
			(x.Hub.Device != rl.Hub.Device || x.Hub.Port != rl.Hub.Port || !slices.Equal(x.Hub.Hosts, rl.Hub.Hosts)) {
			say(HubElsewhere, *x, rl)
		}
	}
	return out
}
