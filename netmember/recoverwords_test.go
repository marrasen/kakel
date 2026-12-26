package netmember

import (
	"context"
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A recovery given a door key, to a relay where nothing answers, says the
// relay didn't answer: not that it refused the recovery code.
func TestRecoverWithADoorKeySaysNothingAnswered(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	// A port nothing answers on, and that no other test is given.
	port := testport.UDP(t)
	at := testport.Local(port)
	rl := network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: port, Hosts: []string{"127.0.0.1"}}}
	rc := &relay.NetworkClient{Addr: rl.Address, Pin: make([]byte, 32), Key: key, Hub: &relay.HubWay{Addr: at, Door: relay.NewDoorKey()}}
	defer rc.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	_, err = emptyWait(ctx, rc, rl, true)
	if err == nil {
		t.Fatal("nothing answered, yet it was let in")
	}
	if strings.Contains(err.Error(), "recovery code in") || !strings.Contains(err.Error(), "didn't answer") {
		t.Errorf("it says: %v", err)
	}
}
