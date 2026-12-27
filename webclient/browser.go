//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"

	"github.com/marrasen/gunim"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/screen"
)

// drawn tells the page that there is something to see in the window:
// what it showed while the client loaded fades out, and the window in.
var drawn = sync.OnceFunc(func() {
	js.Global().Get("document").Get("body").Get("classList").Call("add", "ready")
	js.Global().Get("performance").Call("mark", "kakel-first-frame")
})

// opened is the link the page was opened with, and the secret in it. The
// error says nothing of either.
func opened() (relay.ShareLink, guestconn.Secret, error) {
	link, err := relay.ParseShareLink(js.Global().Get("location").Get("href").String())
	if err != nil {
		return relay.ShareLink{}, guestconn.Secret{}, errors.New("not a share's page")
	}
	secret, err := guestconn.ParseSecret(link.Secret)
	// Nothing needs the link's copy from here.
	link.Secret = ""
	return link, secret, err
}

// dropSecret takes what follows the # off the page's address, where
// anybody who looks at the screen can read it.
func dropSecret() {
	loc := js.Global().Get("location")
	js.Global().Get("history").Call("replaceState", js.Null(), "", loc.Get("pathname").String()+loc.Get("search").String())
}

// nameKey is what the browser keeps the guest's name under.
const nameKey = "kakel-guest-name"

// textKey is what the browser keeps the size of the terminals' text
// under.
const textKey = "kakel-guest-text-size"

// textSize is the size of the terminals' text the browser keeps, 0 for
// none.
func textSize() float32 {
	size, err := strconv.ParseFloat(load("localStorage", textKey), 32)
	if err != nil {
		return 0
	}
	return float32(size)
}

// storage does something with one of the browser's storages, which a
// browser may refuse a page: it then throws, or has none.
func storage(name string, do func(js.Value)) (err error) {
	defer func() {
		if r := recover(); r != nil {
			thrown, ok := r.(js.Error)
			if !ok {
				panic(r)
			}
			err = thrown
		}
	}()
	// Through Reflect.get, which is a call: a browser that blocks the
	// page's storage throws as it is read, and Go's own Get doesn't catch
	// that, so the whole client would stop.
	s := js.Global().Get("Reflect").Call("get", js.Global(), name)
	if s.IsUndefined() || s.IsNull() {
		return errors.New("no storage")
	}
	do(s)
	return nil
}

// load is what the storage named keeps under key, "" for nothing.
func load(name, key string) string {
	var got string
	_ = storage(name, func(s js.Value) {
		if v := s.Call("getItem", key); v.Type() == js.TypeString {
			got = v.String()
		}
	})
	return got
}

// store keeps value under key.
func store(name, key, value string) error {
	return storage(name, func(s js.Value) { s.Call("setItem", key, value) })
}

// kept is what the tab keeps of its share, in sessionStorage: the secret,
// which the host is known by, and the guest's own key. Where the host lets
// the guest come back from another tab, it is in localStorage too, for
// the link opened again in a new tab, or from a phone's home screen.
type kept struct {
	id     string
	secret guestconn.Secret
	// saved says the tab kept it, and lasting that it is kept past the
	// tab.
	saved, lasting bool
	// fromLasting says the key was found past the tab, and the tab has not
	// come in with it yet: the host is told, and lets it in only while
	// the guest may come back from another tab. Until it does, the tab
	// keeps none of it, so a reload is no way round that. key is the key.
	fromLasting atomic.Bool
	key         guestconn.Key
}

// keptText is what is kept, as it is written.
type keptText struct {
	Secret string `json:"secret,omitempty"`
	Key    string `json:"key,omitempty"`
	// Over says the share has come to its end in this tab, which has
	// nothing else of it: a reload says that, rather than that the
	// address is not whole.
	Over bool `json:"over,omitempty"`
}

func (k *kept) at() string { return "kakel-share-" + k.id }

// read is what was kept before: by the tab, or else past it, as lasting
// says.
func (k *kept) read() (secret guestconn.Secret, key guestconn.Key, lasting bool, err error) {
	if k.id == "" {
		return guestconn.Secret{}, guestconn.Key{}, false, errors.New("no share")
	}
	secret, key, err = k.readIn("sessionStorage")
	if err != nil {
		if secret, key, also := k.readIn("localStorage"); also == nil {
			return secret, key, true, nil
		}
	}
	return secret, key, false, err
}

// readIn is what the storage named keeps.
func (k *kept) readIn(storage string) (guestconn.Secret, guestconn.Key, error) {
	var t keptText
	if err := json.Unmarshal([]byte(load(storage, k.at())), &t); err != nil {
		return guestconn.Secret{}, guestconn.Key{}, errors.New("nothing was kept")
	}
	secret, err := guestconn.ParseSecret(t.Secret)
	if err != nil {
		return guestconn.Secret{}, guestconn.Key{}, errors.New("what was kept is not a secret")
	}
	key, err := guestconn.ParseKey(t.Key)
	if err != nil {
		return guestconn.Secret{}, guestconn.Key{}, errors.New("what was kept is not a key")
	}
	return secret, key, nil
}

// loadSecret is the secret kept before, for a page whose address has none.
func (k *kept) loadSecret() (guestconn.Secret, error) {
	secret, _, _, err := k.read()
	if err == nil {
		k.secret = secret
	}
	return secret, err
}

// Load implements guestview.Keep. A key kept with another secret is for
// another host.
func (k *kept) Load() (guestconn.Key, bool) {
	secret, key, lasting, err := k.read()
	if err != nil || secret != k.secret {
		return guestconn.Key{}, false
	}
	k.key = key
	if lasting {
		k.fromLasting.Store(true)
	} else {
		k.saved = true
	}
	return key, true
}

// Save implements guestview.Keep.
func (k *kept) Save(key guestconn.Key) {
	k.key = key
	text, err := json.Marshal(keptText{Secret: k.secret.String(), Key: key.String()})
	if err != nil {
		return
	}
	k.saved = store("sessionStorage", k.at(), string(text)) == nil && load("sessionStorage", k.at()) == string(text)
	if k.lasting {
		k.keepLasting(key)
	}
}

// keepLasting keeps past the tab the key kept for the tab's key key, not
// the tab's own: see guestconn.Key.Lasting.
func (k *kept) keepLasting(key guestconn.Key) {
	text, err := json.Marshal(keptText{Secret: k.secret.String(), Key: key.Lasting().String()})
	if err == nil {
		_ = store("localStorage", k.at(), string(text))
	}
}

// Lasting implements guestview.Keep: the key the tab keeps is kept past
// it, or taken out of the browser's lasting storage.
func (k *kept) Lasting(on bool) {
	k.lasting = on
	if !on {
		_ = storage("localStorage", func(s js.Value) { s.Call("removeItem", k.at()) })
		return
	}
	if _, key, err := k.readIn("sessionStorage"); err == nil {
		k.keepLasting(key)
	}
}

// Joined implements guestview.Keep. Where the tab keeps nothing, the
// address keeps its secret: a reload then finds out that the link was
// used, rather than that it is not whole.
func (k *kept) Joined() {
	if k.fromLasting.Swap(false) {
		// In with it: the tab's own from now, for a reload.
		k.Save(k.key)
	}
	if k.saved {
		dropSecret()
	}
}

// Clear implements guestview.Keep.
func (k *kept) Clear() {
	k.saved = false
	_ = storage("localStorage", func(s js.Value) { s.Call("removeItem", k.at()) })
	_ = storage("sessionStorage", func(s js.Value) { s.Call("removeItem", k.at()) })
	if text, err := json.Marshal(keptText{Over: true}); err == nil {
		_ = store("sessionStorage", k.at(), string(text))
	}
}

// ended reports whether the share has come to its end in this tab.
func (k *kept) ended() bool {
	var t keptText
	return k.id != "" && json.Unmarshal([]byte(load("sessionStorage", k.at())), &t) == nil && t.Over
}

// yielding is a function that lets the browser have its thread, to draw
// and to hear of keys, and returns once it comes back. Go gives it back
// only when all its goroutines wait, and a sleep too short to wait for
// is none. A message to the page itself comes back as soon as it may,
// as a message from the network does.
//
// Many goroutines may wait for it at once.
func yielding() func() {
	ch := js.Global().Get("MessageChannel").New()
	var mu sync.Mutex
	var waiting []chan struct{}
	ch.Get("port1").Set("onmessage", js.FuncOf(func(js.Value, []js.Value) any {
		mu.Lock()
		first := waiting[0]
		waiting = waiting[1:]
		mu.Unlock()
		close(first)
		return nil
	}))
	return func() {
		back := make(chan struct{})
		mu.Lock()
		waiting = append(waiting, back)
		ch.Get("port2").Call("postMessage", js.Null())
		mu.Unlock()
		<-back
	}
}

// waking has word each time the network may be back, or the page is shown
// again, as after the machine slept or a phone woke the tab, and wakes
// counts them, for the tests.
func waking(ctx context.Context) <-chan struct{} {
	wake := make(chan struct{}, 1)
	word := js.FuncOf(func(js.Value, []js.Value) any {
		if js.Global().Get("document").Get("visibilityState").String() != "hidden" {
			wakes.Add(1)
			select {
			case wake <- struct{}{}:
			default:
			}
		}
		return nil
	})
	win := js.Global()
	for _, e := range []string{"online", "pageshow", "focus"} {
		win.Call("addEventListener", e, word)
	}
	win.Get("document").Call("addEventListener", "visibilitychange", word)
	context.AfterFunc(ctx, func() {
		for _, e := range []string{"online", "pageshow", "focus"} {
			win.Call("removeEventListener", e, word)
		}
		win.Get("document").Call("removeEventListener", "visibilitychange", word)
	})
	return wake
}

var wakes atomic.Int64

// prefers reports whether the browser's user prefers value for feature.
func prefers(feature, value string) bool {
	m := js.Global().Call("matchMedia", "(prefers-"+feature+": "+value+")")
	return !m.IsUndefined() && m.Get("matches").Bool()
}

// still reports whether the browser's user asked for fewer animations.
func still() bool { return prefers("reduced-motion", "reduce") }

// coarse reports whether a finger is what the page is mostly worked with.
func coarse() bool {
	m := js.Global().Call("matchMedia", "(pointer: coarse)")
	return !m.IsUndefined() && m.Get("matches").Bool()
}

// mac reports whether the keys are a Mac's, or an iPad's.
func mac() bool {
	p := js.Global().Get("navigator").Get("platform")
	return p.Type() == js.TypeString && (strings.HasPrefix(p.String(), "Mac") || strings.HasPrefix(p.String(), "iP"))
}

// kakelHere reports whether kakel may be installed where the page is: a
// desktop of Windows or Linux, worked with a mouse, not a finger.
func kakelHere() bool {
	nav := js.Global().Get("navigator")
	platform := nav.Get("platform")
	if platform.Type() != js.TypeString {
		platform = js.ValueOf("")
	}
	return !coarse() && guestview.KakelRuns(nav.Get("userAgent").String(), platform.String())
}

// kakelWait is how long the page waits, once it has handed a link to
// kakel, for anything to come of it: the page losing the keyboard, as to
// the browser's question whether to open kakel, or going out of sight,
// as kakel's window comes over it.
const kakelWait = 2 * time.Second

// handToKakel hands the kakel link at to kakel installed here, in a frame
// of the page's own that nobody sees: a link opened in the page itself
// could take the page away, as Firefox does for a link that nothing on
// the machine opens, putting its own page of the error in its place. It
// calls heard once:
//
//   - HandedOpened as soon as the page goes out of sight, or is left;
//   - HandedUnsure where the page lost the keyboard and got it back,
//     as to the browser's question whether to open kakel, which may have
//     been answered either way;
//   - HandedMissing where nothing happened in kakelWait.
//
// A page away with the keyboard after kakelWait waits on for it.
func handToKakel(at string, heard func(guestview.Handed)) {
	win := js.Global()
	doc := win.Get("document")
	frame := doc.Call("createElement", "iframe")
	var once sync.Once
	var away atomic.Bool
	var blurred, focused, hidden js.Func
	done := func(h guestview.Handed) {
		once.Do(func() {
			win.Call("removeEventListener", "blur", blurred)
			win.Call("removeEventListener", "focus", focused)
			win.Call("removeEventListener", "pagehide", hidden)
			doc.Call("removeEventListener", "visibilitychange", hidden)
			blurred.Release()
			focused.Release()
			hidden.Release()
			frame.Call("remove")
			heard(h)
		})
	}
	// A function called from the page's events must not wait: done is
	// called beside it.
	blurred = js.FuncOf(func(js.Value, []js.Value) any {
		away.Store(true)
		return nil
	})
	focused = js.FuncOf(func(js.Value, []js.Value) any {
		if away.Load() {
			go done(guestview.HandedUnsure)
		}
		return nil
	})
	hidden = js.FuncOf(func(_ js.Value, a []js.Value) any {
		if a[0].Get("type").String() == "pagehide" || doc.Get("visibilityState").String() == "hidden" {
			go done(guestview.HandedOpened)
		}
		return nil
	})
	win.Call("addEventListener", "blur", blurred)
	win.Call("addEventListener", "focus", focused)
	win.Call("addEventListener", "pagehide", hidden)
	doc.Call("addEventListener", "visibilitychange", hidden)
	frame.Get("style").Set("display", "none")
	frame.Set("src", at)
	doc.Get("body").Call("append", frame)
	time.AfterFunc(kakelWait, func() {
		if !away.Load() {
			done(guestview.HandedMissing)
		}
	})
}

// canFill reports whether the page can fill the screen.
func canFill() bool {
	on := js.Global().Get("document").Get("fullscreenEnabled")
	return on.Type() == js.TypeBoolean && on.Bool()
}

// about is the browser and the system, as the guest says them.
func about() string { return guestview.About(js.Global().Get("navigator").Get("userAgent").String()) }

// in says the guest is on its way into the window, or in it: another link
// opened in the tab does not take it away.
var in atomic.Bool

// onState has the page round the window follow it.
func onState(st guestview.State) {
	in.Store(st.Page == guestview.PageWaiting || st.Page == guestview.PageWindow || st.Busy)
	paintGround(st.Theme.Palette.BG)
}

// told tells the tests what the page shows, in a build for them, shells
// has them read the window's terminals, and opens hands them the window.
var (
	told   func(guestview.State)
	opens  = func(*gunim.Window) {}
	shells *screen.Shells
)

// ground is the colour the page is in round the window.
var ground string

// paintGround has the page itself in the window's colour, which shows
// while a window is sized, and at the edges of a phone.
func paintGround(c color.RGBA) {
	hex := fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	if hex == ground {
		return
	}
	ground = hex
	doc := js.Global().Get("document")
	doc.Get("documentElement").Get("style").Set("backgroundColor", hex)
	doc.Get("body").Get("style").Set("backgroundColor", hex)
	metas := doc.Call("querySelectorAll", `meta[name="theme-color"]`)
	for i := range metas.Length() {
		metas.Index(i).Set("content", hex)
	}
}

// Another link pasted over the address of the same page changes what
// follows the # alone, which no browser loads the page anew for.
func init() {
	js.Global().Call("addEventListener", "hashchange", js.FuncOf(func(js.Value, []js.Value) any {
		if loc := js.Global().Get("location"); loc.Get("hash").String() != "" && !in.Load() {
			loc.Call("reload")
		}
		return nil
	}))
}
