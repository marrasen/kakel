//go:build !js

package phoneconn

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/marrasen/kakel/relay"
)

// The page reads the hub as the hub writes (review/phone-kakel-plan.md,
// "What passes between the page, the hub and a computer"): its list, its
// close code and its reasons are relay's own.
func TestThePageReadsTheHubsWords(t *testing.T) {
	if PageRefused != int(relay.PageRefused) {
		t.Errorf("the close code is %d here and %d at the hub", PageRefused, relay.PageRefused)
	}
	for here, there := range map[string]string{
		ClosedOffline: relay.PageOffline, ClosedOld: relay.PageOld, ClosedNotAllowed: relay.PageNotAllowed,
		ClosedBehind: relay.PageBehind, ClosedEverythingOff: relay.PageEverythingOff, ClosedBusy: relay.PageBusy,
	} {
		if here != there {
			t.Errorf("%q here is %q at the hub", here, there)
		}
	}
	if MostOpen >= relay.WGPagePerPhone {
		t.Errorf("the page holds %d connections, and the hub lets it hold %d", MostOpen, relay.WGPagePerPhone)
	}
	at := time.UnixMilli(1_700_000_000_000)
	b, err := json.Marshal(relay.PageComputers{Computers: []relay.PageComputer{{ID: "a", Online: true, Seen: at.UnixMilli(), Page: true}}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseList(bytes.NewReader(b))
	if err != nil || len(got) != 1 || got[0] != (Listed{ID: "a", Online: true, Seen: at, Page: true}) {
		t.Fatalf("read %+v: %v", got, err)
	}
}
