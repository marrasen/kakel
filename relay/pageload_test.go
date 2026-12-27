//go:build !js

package relay

import (
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/clientbuild"
	"github.com/marrasen/kakel/internal/webtest"
)

// The times start.js waits on a slow network, a tenth of its own, so that
// the test runs fast; the client comes over the hub in a tenth of 100
// seconds, past the minute.
const (
	loadTimes = `window.kakelLoadTimes = {slow: 1500, still: 6000};`
	loadFor   = 10 * time.Second
)

// kakel's page on a network so slow that all of the client takes longer
// than a minute: it says it is slow, then that it is still coming with
// Retry beside, and opens once it has come, without stopping the download.
// Retry, pressed while it comes, starts it again, and the page opens too.
func TestKakelsPageLoadsOnASlowNetwork(t *testing.T) {
	if _, err := webtest.FindChrome(); err != nil {
		t.Skipf("the page is not tried in a browser here: %v", err)
	}
	files, err := clientbuild.Build(clientbuild.Demo)
	if err != nil {
		t.Fatal(err)
	}
	packed, err := clientbuild.Packed(files)
	if err != nil {
		t.Fatal(err)
	}
	n := newKakelNet(t)
	n.zipped = n.signedBundle(t, packed)
	b, proxy := browser(t, n.ph)
	// The hub sends it all over loadFor, as a slow network does.
	proxy.slowWasm(int(float64(len(packed[clientbuild.WasmName+".gz"])) / loadFor.Seconds()))

	for _, again := range []bool{false, true} {
		name := "load"
		if again {
			name = "load-retried"
		}
		p := b.Open(t, "about:blank", 360, 740, 2, loadTimes)
		// Each download comes over the network, not from the cache.
		p.Call("Network.enable", map[string]any{}, nil)
		p.Call("Network.setCacheDisabled", map[string]any{"cacheDisabled": true}, nil)
		start := time.Now()
		p.Call("Page.navigate", map[string]any{"url": pageURL("/")}, nil)

		p.Await("the page saying the network is slow", `document.getElementById("text").textContent.startsWith("The network is slow.")`, longPage)
		workShot(t, p, name+"-slow")
		p.Await("the page saying it is still coming", `document.getElementById("text").textContent.startsWith("Still coming.") && getComputedStyle(document.getElementById("retry")).display !== "none"`, longPage)
		workShot(t, p, name+"-still")
		if again {
			var at []float64
			p.Eval(`(r => [r.x + r.width / 2, r.y + r.height / 2])(document.getElementById("retry").getBoundingClientRect())`, &at)
			p.Click(at[0], at[1], "left", 1)
			// The click is taken before the page is asked of it: asked at once,
			// the page never answered true here, though it showed Loading.
			time.Sleep(100 * time.Millisecond)
			p.Await("loading again", `document.getElementById("title").textContent === "Loading" && !document.getElementById("text").textContent.startsWith("Still coming.") && getComputedStyle(document.getElementById("retry")).display === "none"`, longPage)
			for end := time.Now().Add(longPage); wasmAsked(proxy) < 3 && time.Now().Before(end); {
				time.Sleep(20 * time.Millisecond)
			}
			if n := wasmAsked(proxy); n != 3 {
				t.Errorf("the client was asked for %d times, the second page's twice", n)
			}
			workShot(t, p, name+"-again")
		}
		p.Await("the page open", `document.body.classList.contains("ready") && !!window.kakelPhone`, longPage)
		took := time.Since(start)
		if took < loadFor*3/4 {
			t.Errorf("%s: the page opened in %v, before all of the client could come", name, took)
		}
		for _, l := range p.Console() {
			if strings.Contains(l, "kakel: ") {
				t.Errorf("%s: the page said %q", name, l)
			}
		}
		p.Close()
	}
}

// wasmAsked is how many times the web client was asked for through proxy.
func wasmAsked(proxy *phoneProxy) (n int) {
	for _, u := range proxy.asked() {
		if strings.HasSuffix(u, "/client.wasm") {
			n++
		}
	}
	return n
}
