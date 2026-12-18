package app

import (
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
)

// Replacing this kakel's keys while a hub is away names the hub by where
// it is, never by its made-up address.
func TestOldKeysWordsNeverSayTheMadeUpName(t *testing.T) {
	made := "hub-3fa29c01.invalid:1"
	a := &app{}
	a.net.roster = &network.Roster{Relays: []network.Relay{{Address: made}}}
	for _, away := range [][]string{{made}, {"relay.example.net:443", "hub-00000000.invalid:1"}} {
		got := oldKeysWords(a.relaysWhere(away))
		if strings.Contains(got, ".invalid") {
			t.Errorf("%v: %q", away, got)
		}
		if !strings.Contains(got, "couldn't be reached") {
			t.Errorf("%v: %q", away, got)
		}
	}
	if got := oldKeysWords([]string{"the hub"}); !strings.HasPrefix(got, "The hub couldn't") {
		t.Errorf("%q", got)
	}
	if got := oldKeysWords([]string{"relay.example.net:443"}); !strings.HasPrefix(got, "The relay at relay.example.net:443 couldn't") {
		t.Errorf("%q", got)
	}
}
