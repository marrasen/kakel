package netmember

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
)

// A change to a kakel's own device record made while it lacked the network's
// data key is kept in member.json and not written then. Once the key is back,
// the next sync writes and sends it with nothing more changed, also after
// kakel started again: before, the others never heard of it, as each later
// call with the same change found nothing to do (#521).
func TestADeviceChangeWithoutTheKeyGoesOnceTheKeyIsBack(t *testing.T) {
	for _, again := range []bool{false, true} {
		name := "same run"
		if again {
			name = "started again"
		}
		t.Run(name, func(t *testing.T) {
			h := newHubHome(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			// The laptop loses its data keys for a while.
			keys, aside := filepath.Join(h.laptop.Dir, storeDir, "keys"), filepath.Join(t.TempDir(), "keys")
			must(os.Rename(keys, aside))
			must(os.Mkdir(keys, 0o700))
			lan := []string{"127.0.0.9:4711"}
			if err := h.laptop.SetLAN(ctxOf(t), lan); !errors.Is(err, network.ErrNoKey) {
				t.Fatalf("set the LAN without the data key: %v", err)
			}
			if err := h.laptop.SetServed(ctxOf(t), nil, "ABCD-EFGH"); !errors.Is(err, network.ErrNoKey) {
				t.Fatalf("set how it was served without the data key: %v", err)
			}
			// Said again, nothing changed.
			must(h.laptop.SetLAN(ctxOf(t), lan))
			must(h.laptop.SetServed(ctxOf(t), nil, "ABCD-EFGH"))
			must(os.Remove(keys))
			must(os.Rename(aside, keys))
			if again {
				m, err := Find(filepath.Dir(filepath.Dir(h.laptop.Dir)))
				if err != nil || m == nil {
					t.Fatalf("started again: %v %v", m, err)
				}
				h.laptop = m
			}
			h.syncAll()
			if got := h.desktop.LANs()[h.laptop.Info.Device]; !slices.Equal(got, lan) {
				t.Errorf("the desktop knows the laptop's addresses as %v", got)
			}
			if got := h.desktop.devices()[h.laptop.Info.Device].CodeHash; got != h.laptop.Info.CodeHash || got == "" {
				t.Errorf("the desktop holds the laptop's code hash as %q, the laptop %q", got, h.laptop.Info.CodeHash)
			}
			// Caught up, it isn't written again.
			rev := h.laptop.Told().DeviceRev
			h.syncAll()
			if now := h.laptop.Told().DeviceRev; now != rev {
				t.Errorf("the device record went from revision %d to %d with nothing changed", rev, now)
			}
		})
	}
}
