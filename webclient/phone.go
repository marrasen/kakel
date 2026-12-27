//go:build js && wasm

package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"strconv"
	"strings"
	"syscall/js"

	"github.com/marrasen/gunim"

	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/phoneconn"
	"github.com/marrasen/kakel/phoneview"
)

// kakel's page on a phone (review/phone-kakel-plan.md, "The page"): a hub
// that shows it serves the web client's first file with the hashes of its
// other files in a kakel-files meta (relay/pagebundle.go). A share's page
// has none, and is what it always was.

// phonePage reports whether the page is kakel's page on a phone, served by
// a hub, rather than a share's page.
func phonePage() bool {
	return !js.Global().Get("document").Call("querySelector", `meta[name="kakel-files"]`).IsNull()
}

// shownPhone tells the tests what the page shows, in a build for them.
var shownPhone = func(phoneconn.View, *phoneconn.Conns, phoneview.State) {}

// phoneTextKey is what the browser keeps the size of the terminal's text
// under, on kakel's page.
const phoneTextKey = "kakel-phone-text-size"

// showPhone shows kakel's page on a phone, phoneview, as the page's
// connections reach the user's computers, until the page closes.
func showPhone(ctx context.Context, w *gunim.Window, th look.Themed) error {
	loc := js.Global().Get("location")
	conns, err := phoneconn.New(phoneconn.Config{
		Net:     phoneconn.HubNet{Base: loc.Get("origin").String()},
		Store:   browserStore{},
		Hub:     loc.Get("hostname").String(),
		Yield:   yielding(),
		Browser: browserName(js.Global().Get("navigator").Get("userAgent").String()),
	})
	if err != nil {
		return err
	}
	watchSight(ctx, conns)
	back := watchBack(ctx)
	paintGround(th.Palette.BG)
	return phoneview.Run(ctx, w, phoneview.Config{
		Conns:      conns,
		Theme:      th,
		Touch:      coarse(),
		Secret:     pairingSecret(loc.Get("hash").String()),
		DropSecret: dropHash,
		Secrets:    watchHash(ctx),
		Back:       back,
		OnTerminal: terminalStep,
		TextSize:   storedSize(phoneTextKey),
		SaveTextSize: func(size float32) {
			// Its own convenience, with nothing lost where it is not kept.
			_ = store("localStorage", phoneTextKey, strconv.FormatFloat(float64(size), 'g', -1, 32))
		},
		Drawn:  drawn,
		Shells: shells,
		OnState: func(st phoneview.State) {
			shownPhone(conns.View(), conns, st)
		},
	})
}

// pairingSecret is the pairing secret in the page's address, "#<secret>",
// as the plan has it: 16 bytes in base64url without padding. Anything else
// is no secret, and "" is returned. Neither is ever logged.
func pairingSecret(hash string) string {
	s := strings.TrimPrefix(hash, "#")
	if b, err := base64.RawURLEncoding.DecodeString(s); err != nil || len(b) != 16 {
		if s != "" {
			log.Printf("kakel's page: the page's address has no pairing code it knows")
		}
		return ""
	}
	return s
}

// dropHash takes the pairing secret off the page's address.
func dropHash() {
	loc := js.Global().Get("location")
	h := js.Global().Get("history")
	h.Call("replaceState", h.Get("state"), "", loc.Get("pathname").String()+loc.Get("search").String())
}

// terminalStep gives the browser a step of history as a terminal fills the
// page, so its own Back goes back to the list, and takes it back as the
// page goes back by itself.
func terminalStep(open bool) {
	h := js.Global().Get("history")
	if open {
		h.Call("pushState", js.ValueOf(map[string]any{"kakel": "terminal"}), "")
		return
	}
	if st := h.Get("state"); st.Type() == js.TypeObject && st.Get("kakel").Type() == js.TypeString {
		h.Call("back")
	}
}

// watchBack has word on the channel it returns as the browser goes back
// from a terminal's step of history, until ctx ends.
func watchBack(ctx context.Context) <-chan struct{} {
	back := make(chan struct{}, 1)
	pop := js.FuncOf(func(js.Value, []js.Value) any {
		select {
		case back <- struct{}{}:
		default:
		}
		return nil
	})
	win := js.Global()
	win.Call("addEventListener", "popstate", pop)
	context.AfterFunc(ctx, func() { win.Call("removeEventListener", "popstate", pop) })
	return back
}

// watchHash has on the channel it returns each pairing secret the page's
// address is given while it is open, as the browser opens a code scanned in
// the same tab, until ctx ends.
func watchHash(ctx context.Context) <-chan string {
	secrets := make(chan string, 1)
	changed := js.FuncOf(func(js.Value, []js.Value) any {
		s := pairingSecret(js.Global().Get("location").Get("hash").String())
		if s == "" {
			return nil
		}
		select {
		case <-secrets:
		default:
		}
		secrets <- s
		return nil
	})
	win := js.Global()
	win.Call("addEventListener", "hashchange", changed)
	context.AfterFunc(ctx, func() { win.Call("removeEventListener", "hashchange", changed) })
	return secrets
}

// storedSize is a size the browser keeps under key, 0 for none.
func storedSize(key string) float32 {
	size, err := strconv.ParseFloat(load("localStorage", key), 32)
	if err != nil {
		return 0
	}
	return float32(size)
}

// browserName is the browser's name, as the computer that pairs it shows
// it to the user, from its user agent: "a browser" for one not known.
func browserName(agent string) string {
	for _, b := range []struct{ in, name string }{
		{"SamsungBrowser", "Samsung Internet"}, {"EdgA", "Edge"}, {"Edg/", "Edge"}, {"FxiOS", "Firefox"},
		{"Firefox", "Firefox"}, {"CriOS", "Chrome"}, {"Chrome", "Chrome"}, {"Safari", "Safari"},
	} {
		if strings.Contains(agent, b.in) {
			return b.name
		}
	}
	return "a browser"
}

// browserStore is the browser's localStorage, which it may refuse.
type browserStore struct{}

// Load implements phoneconn.Store.
func (browserStore) Load(key string) (string, bool) {
	var got string
	var ok bool
	_ = storage("localStorage", func(s js.Value) {
		if v := s.Call("getItem", key); v.Type() == js.TypeString {
			got, ok = v.String(), true
		}
	})
	return got, ok
}

// Save implements phoneconn.Store. The error a browser throws names
// nothing kept.
func (browserStore) Save(key, value string) error {
	if err := store("localStorage", key, value); err != nil {
		return fmt.Errorf("the browser keeps nothing for this page: %s", strings.SplitN(err.Error(), "\n", 2)[0])
	}
	return nil
}

// watchSight tells conns as the page comes into sight and goes out of it,
// and as the browser is online again, until ctx ends.
func watchSight(ctx context.Context, conns *phoneconn.Conns) {
	win := js.Global()
	doc := win.Get("document")
	visible := func() bool { return doc.Get("visibilityState").String() != "hidden" }
	// Called from the page's events, which must not wait: told beside them.
	sight := js.FuncOf(func(_ js.Value, a []js.Value) any {
		shown := visible()
		if len(a) > 0 && a[0].Get("type").String() == "pagehide" {
			shown = false
		}
		go conns.Sight(shown)
		return nil
	})
	online := js.FuncOf(func(js.Value, []js.Value) any {
		go conns.Online()
		return nil
	})
	doc.Call("addEventListener", "visibilitychange", sight)
	win.Call("addEventListener", "pageshow", sight)
	win.Call("addEventListener", "pagehide", sight)
	win.Call("addEventListener", "online", online)
	conns.Sight(visible())
	context.AfterFunc(ctx, func() {
		doc.Call("removeEventListener", "visibilitychange", sight)
		win.Call("removeEventListener", "pageshow", sight)
		win.Call("removeEventListener", "pagehide", sight)
		win.Call("removeEventListener", "online", online)
	})
}
