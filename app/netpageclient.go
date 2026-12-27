package app

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/marrasen/kakel/internal/build"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/webbundle"
)

// kakel's page on a phone (review/phone-kakel-plan.md, "The page"): a hub
// that shows it serves the newest signed web client it has, its own or one
// a computer gave it. A released kakel gives the hub its own as it connects
// to one that shows kakel, as it gives a relay its web client for shares,
// so that a hub built without one, or of an older kakel, has a client as
// new as the computers'. It talks to the user's own hub alone, on the
// control connection it keeps there (netStay), and to no other machine.

// netGivePage gives the hub rl this kakel's web client for kakel's page, when
// the roster ticks the hub to show it and this is a released build, whose
// client is signed. client is a client of the connection to that hub. It is
// given once a run for each hub and client, and the hub asks for the bytes
// only when it has none as new. One lost on the way is given again as the
// connection opens again, and one the hub refused is not.
func (a *app) netGivePage(ctx context.Context, m *netmember.Member, rl network.Relay, client func() *relay.NetworkClient) {
	r, err := m.Roster()
	if err != nil {
		return
	}
	if _, ok := r.KakelHubOf(rl.Address); !ok {
		return
	}
	from := a.net.pageBundle
	if from == nil {
		from = func() ([]byte, []byte, string, bool) {
			zipped, sig, ok := webbundle.Bundle()
			return zipped, sig, build.Version(), ok
		}
	}
	zipped, sig, version, ok := from()
	if !ok || strings.TrimSpace(string(sig)) == "" {
		// Not a released build: the hub takes signed clients alone.
		return
	}
	hash := relay.BundleHash(zipped)
	key := rl.Address + " " + hash
	if _, given := a.net.pageGiven.LoadOrStore(key, true); given {
		return
	}
	go func() {
		c := client()
		defer c.Close()
		if err := c.PutPageClient(ctx, zipped, string(sig), version); err != nil {
			if _, refused := errors.AsType[*relay.NetStatusError](err); !refused {
				// Lost on the way: given again as the connection opens
				// again. One the hub refused isn't, this run.
				a.net.pageGiven.Delete(key)
			}
			if ctx.Err() == nil {
				log.Printf("network: the hub at %s didn't take this kakel's web client for kakel's page: %v", rl.Where(), err)
			}
			return
		}
		log.Printf("network: the hub at %s has this kakel's web client %s for kakel's page", rl.Where(), hash[:12])
	}()
}
