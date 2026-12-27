//go:build e2e

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/access"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/build"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/winkeys"
)

// A kakel built with the tag e2e, and started with KAKEL_E2E naming a
// file, writes there the address on this computer it listens at, and is
// driven there by the end-to-end tests (package e2e) as a person drives
// it: they read what each window shows, as a screen
// reader does, and click and type there. They also read some of the
// program's state, to check what a person would only see. A release is
// never built with the tag, so it has none of this.
//
// KAKEL_E2E_CLIENT names the web client's bundle to give a relay, as a
// release has one in it. Where a file beside it, with .sig after its
// name, holds a signature of it, the kakel also gives it to a hub that
// shows kakel's page on the phone, as a release gives its own, signed
// (netGivePage): signed by a throwaway key of the test's, that its hubs
// take in place of kakel's release key (relay.E2EReleaseKey).

func init() {
	startE2E, clientE2E = serveE2E, giveClientE2E
	noticedE2E = func(n Notice) {
		if n.Close {
			return
		}
		e2eNoticed.Lock()
		defer e2eNoticed.Unlock()
		e2eNoticed.all = append(e2eNoticed.all, strings.TrimSuffix(n.Title+": "+n.Body, ": "))
	}
	home := lanDialable
	lanDialable = func(s string) bool { return !e2eAway.Load() && home(s) }
}

// e2eNoticed is every notice shown since the start, title and body, as
// the toasts keep only the newest few.
var e2eNoticed struct {
	sync.Mutex
	all []string
}

// e2eAway plays a kakel taken away from home: POST /away sets it, and
// from then on it dials no other kakel's LAN address, as one at a café
// can't reach them. The tests run every kakel on one computer, where a
// LAN address always answers.
var e2eAway atomic.Bool

// e2eWindow is one of the windows the tests may drive: kakel's own, by
// their numbers, and a question's window of its own, as "prompt".
type e2eWindow struct {
	ID    string `json:"id"`
	Front bool   `json:"front"`
	c     gunim.Client
}

// e2eNode is a node of a window's accessibility tree, as the tests read
// it: flat, in the order a screen reader reads.
type e2eNode struct {
	Role     string    `json:"role"`
	Name     string    `json:"name"`
	Desc     string    `json:"desc,omitempty"`
	Value    string    `json:"value,omitempty"`
	Checked  bool      `json:"checked,omitempty"`
	Disabled bool      `json:"disabled,omitempty"`
	Focused  bool      `json:"focused,omitempty"`
	Bounds   geom.Rect `json:"bounds"`
	Depth    int       `json:"depth"`
}

// e2eState is what the tests read of the program's state.
type e2eState struct {
	Shares []ShareState `json:"shares"`
	// Picks are what each share gives, by its id, with what is kept of
	// each pane beside its id in this run: its layout and slot.
	Picks   map[string][]e2eItem `json:"picks"`
	Agents  []e2eAgent           `json:"agents"`
	Panes   []e2ePane            `json:"panes"`
	Asks    []e2eAsk             `json:"asks"`
	Joined  []e2eJoined          `json:"joined"`
	Notices []string             `json:"notices"`
	// Noticed is every notice shown since the start, title and body.
	Noticed []string `json:"noticed"`
	// Copied is what the last notice that copied something copied, as
	// the clipboard holds it.
	Copied  string   `json:"copied"`
	Layouts []string `json:"layouts"`
	// Windows are the windows open, by number, each with the layout it
	// opened from.
	Windows map[string]string `json:"windows"`
	// Focus is the pane in front in each window.
	Focus map[string]string `json:"focus"`
	// Serving is Everything as it stands: on, reached, the kakels in.
	Serving Serving `json:"serving"`
	// Kakels are the other kakels this one has connected to, as
	// machines: connected now, or dropped.
	Kakels []e2eKakel `json:"kakels"`
	// SavedKakels are the names of the other kakels saved in Machines.
	SavedKakels []string `json:"savedKakels"`
	// Network is this kakel's network, as the goal of "Your network"
	// (#345, e2e/network_test.go) reads it. It stays empty until the
	// network is built: #349 fills in the network and its kakels, #350
	// who is online, #352 the path, #353 the shared machines, #358 the
	// ports, #359 the relays.
	Network e2eNetwork `json:"network"`
}

// e2eNetwork is the network this kakel is in, as the tests read it.
type e2eNetwork struct {
	// ID is the network's, "" when this kakel is in none.
	ID string `json:"id"`
	// Name is what the network is called, as "Home".
	Name string `json:"name"`
	// Roster is the roster's version, the highest this kakel has seen.
	Roster int `json:"roster"`
	// Admin says this kakel holds an admin key.
	Admin bool `json:"admin"`
	// Sync is the sync state in words, as the Machines pane's foot says
	// it: "Synced", "2 changes waiting: …" (#351).
	Sync     string             `json:"sync"`
	Devices  []e2eDevice        `json:"devices"`
	Machines []e2eSharedMachine `json:"machines"`
	Relays   []e2eNetRelay      `json:"relays"`
	Ports    []e2ePort          `json:"ports"`
	// Lend are this kakel's SSH keys and how each is lent, and Carried
	// the fingerprints of the keys carried to each kakel, by device ID,
	// as the network's keys record lists them (#357).
	Lend    []e2eLend           `json:"lend"`
	Carried map[string][]string `json:"carried"`
	// Borrowed are the fingerprints of the keys other kakels lend this
	// one, as its shells' agent lists them.
	Borrowed []string `json:"borrowed"`
	// Phones, PhoneAddrs, PhoneNames and Code are the network's phones,
	// as the goal of "Phones on your network" (#406,
	// e2e/phones_test.go) reads them. The phones, the address map and
	// the names switch come from the roster (e2ephones.go); the code
	// from Add a phone while it is open.
	Phones     []e2ePhone     `json:"phones"`
	PhoneAddrs []e2ePhoneAddr `json:"phoneAddrs"`
	PhoneNames bool           `json:"phoneNames"`
	// Code is the exact text of the QR code the add-a-phone page, or
	// Show the codes again, shows now: the WireGuard config, the start
	// page's link, or kakel's page with the pairing secret. "" while it
	// shows none.
	Code string `json:"code"`
	// HubPort is the UDP port of the hub this kakel runs, 0 while it
	// runs none (#462).
	HubPort int `json:"hubPort"`
}

// e2ePhone is one of the network's phones.
type e2ePhone struct {
	// ID is the phone's, and Name what it is called, as "pixel".
	ID   string `json:"id"`
	Name string `json:"name"`
	// Address is the phone's own in the tunnel, as "10.98.98.2", and
	// Key its WireGuard public key, in base64.
	Address string `json:"address"`
	Key     string `json:"key"`
	// KeptBy is the device ID of the kakel that keeps its private key.
	KeptBy string `json:"keptBy"`
	// Through is the relay its last handshake was with, by name, and
	// Handshake when, the zero time when it has had none.
	Through   string    `json:"through"`
	Handshake time.Time `json:"handshake"`
}

// e2ePhoneAddr is one entry of the address map: a port a kakel offers,
// at an address phones reach.
type e2ePhoneAddr struct {
	// Kakel is the device ID of the kakel offering the port, and Port
	// its name, as "T3 Code".
	Kakel string `json:"kakel"`
	Port  string `json:"port"`
	// Addr is where phones reach it, as "10.98.99.2:3773": the port the
	// kakel offers it on, kept.
	Addr string `json:"addr"`
	// Via are the relays that carry it, by name.
	Via []string `json:"via"`
	// Name is its DNS name with names on, as "t3.desktop.kakel".
	Name string `json:"name"`
}

// e2eLend is one of this kakel's SSH keys, and how it is lent: "",
// "ask" or "free".
type e2eLend struct {
	Fingerprint, Mode string
}

// e2eDevice is a kakel in the network.
type e2eDevice struct {
	ID, Name string
	// Role is "admin" or "server".
	Role string
	// This says it is this kakel.
	This   bool
	Online bool
	// Path is how this kakel reaches it now: "direct", "relay", or ""
	// while it does not.
	Path string
	// Via is the relay's address while Path is "relay".
	Via string
	// ForwardAgent says Forward agent is on for it here (#356).
	ForwardAgent bool
	// Direct are the LAN addresses its device record says it listens on,
	// as this kakel tries them (Direct at home, #507).
	Direct []string
}

// e2eSharedMachine is a machine shared with every kakel in the network.
type e2eSharedMachine struct {
	ID, Name, Address string
	// Kakel is the device ID of the kakel showing it to the others
	// (#354), "" for one shared with all (#353).
	Kakel string
}

// e2eNetRelay is one of the network's relays, in the roster's order.
type e2eNetRelay struct {
	// Name is what the relay is called, as "picard".
	Name         string
	Address, Pin string
	Reached      bool
	// WireGuard is "waits" while it runs WireGuard the network doesn't
	// have yet, "in" once it has, and "" for none.
	WireGuard string
}

// e2ePort is a port another kakel offers, and whether it is on here.
type e2ePort struct {
	// Kakel is the device ID of the kakel offering it.
	Kakel, Name string
	// Local is where it listens on this computer while on.
	Local string
	On    bool
	// AtStart says it opens when this kakel starts.
	AtStart bool
}

type e2eKakel struct {
	ID, Name           string
	Connected, Dropped bool
	// Lost says the question offering to reconnect stands.
	Lost bool
	// Opens counts what it says it has open: its panes.
	Opens int
}

type e2eItem struct {
	Kind, ID, Layout, Slot, Title string
	Gone                          bool
}

type e2eAgent struct {
	ID, Name, Code string
	On             bool
	Panes          []string
}

type e2ePane struct {
	ID, Title, Kind, Joined, Layout, Slot string
	// Machine is the machine it is on, "" for this one.
	Machine string
	Window  int
	// Screen is what a terminal shows.
	Screen string
	// Ended says what ran in it has ended, or its connection has.
	// Reconnecting says its connection is being made again.
	Ended, Reconnecting bool
}

type e2eAsk struct {
	ID          uint64
	Title, Text string
}

type e2eJoined struct {
	Key, Name string
	Live      bool
	// Panes are the host's panes, by their titles.
	Panes []string
}

// giveClientE2E gives kakel the web client KAKEL_E2E_CLIENT names, as a
// release has its own built in: before the shares kept start, which put
// it on their relays. It sets the page door's clock for the tests too
// (e2ePageClock), before any phone comes.
func giveClientE2E(a *app) {
	e2ePageClock(a)
	path := os.Getenv("KAKEL_E2E_CLIENT")
	if path == "" {
		return
	}
	zipped, err := os.ReadFile(path)
	if err != nil {
		log.Printf("e2e: the web client: %v", err)
		return
	}
	a.shares.client = func() ([]byte, []byte, bool) { return zipped, nil, true }
	sig, err := os.ReadFile(path + ".sig")
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		log.Printf("e2e: the web client's signature: %v", err)
		return
	}
	// A hub takes the web client of a released kakel only: the test gives
	// the version a release would have stamped in, next to the client.
	version := build.Version()
	if v, err := os.ReadFile(path + ".version"); err == nil {
		version = strings.TrimSpace(string(v))
	}
	a.net.pageBundle = func() ([]byte, []byte, string, bool) { return zipped, sig, version, true }
}

// serveE2E serves the tests, where KAKEL_E2E names a file to say where.
func serveE2E(a *app) {
	at := os.Getenv("KAKEL_E2E")
	if at == "" {
		return
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Printf("e2e: %v", err)
		return
	}
	if err := os.WriteFile(at+".tmp", []byte(l.Addr().String()), 0o600); err != nil {
		log.Printf("e2e: %v", err)
		return
	}
	if err := os.Rename(at+".tmp", at); err != nil {
		log.Printf("e2e: %v", err)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /windows", func(w http.ResponseWriter, r *http.Request) {
		wins, err := e2eWindows(a)
		reply(w, wins, err)
	})
	mux.HandleFunc("GET /access", func(w http.ResponseWriter, r *http.Request) {
		c, err := e2eClient(a, r.URL.Query().Get("w"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		// What the screen shows now, as a person sees it. The tree is the
		// last frame's, and on a busy machine that frame can be from a
		// while ago: a page sliding in, drawn where it started, reads the
		// same twice and seems to stand still, and a click there misses
		// it once it has moved on. A shot draws a frame now first.
		if _, err := shotOf(ctx, c); err != nil && !errors.Is(err, gunim.ErrNoPixels) {
			reply(w, nil, err)
			return
		}
		tree, err := c.Access(ctx)
		if err != nil {
			reply(w, nil, err)
			return
		}
		var out []e2eNode
		var walk func(n *access.Node, depth int)
		walk = func(n *access.Node, depth int) {
			if n == nil {
				return
			}
			out = append(out, e2eNode{Role: n.Info.Role.String(), Name: n.Info.Name, Desc: n.Info.Description, Value: n.Info.Value,
				Checked: n.Info.State.Has(access.StateChecked), Disabled: n.Info.State.Has(access.StateDisabled),
				Focused: n.Focused, Bounds: n.Bounds, Depth: depth})
			for _, ch := range n.Children {
				walk(ch, depth+1)
			}
		}
		walk(tree.Root, 0)
		reply(w, out, nil)
	})
	mux.HandleFunc("GET /shot", func(w http.ResponseWriter, r *http.Request) {
		// What the window shows, as a picture, for a person to look at.
		c, err := e2eClient(a, r.URL.Query().Get("w"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		shot, err := shotOf(ctx, c)
		if err != nil {
			reply(w, nil, err)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, shot)
	})
	mux.HandleFunc("POST /input", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			W      string  `json:"w"`
			Kind   string  `json:"kind"`
			X      float32 `json:"x"`
			Y      float32 `json:"y"`
			Text   string  `json:"text,omitempty"`
			Clicks int     `json:"clicks,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			reply(w, nil, err)
			return
		}
		c, err := e2eClient(a, in.W)
		if err != nil {
			reply(w, nil, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		send := sendTo(ctx, c)
		switch in.Kind {
		case "click":
			at := geom.Pt(in.X, in.Y)
			n := max(in.Clicks, 1)
			err = send(gi.PointerMove{Pos: at, Time: time.Now()})
			for i := 1; i <= n && err == nil; i++ {
				err = errors.Join(send(gi.PointerDown{Pos: at, Button: gi.ButtonPrimary, Clicks: i, Time: time.Now()}),
					send(gi.PointerUp{Pos: at, Button: gi.ButtonPrimary, Time: time.Now()}))
			}
		case "scroll":
			// As the desktop driver turns a notch into distance.
			at := geom.Pt(in.X, in.Y)
			err = errors.Join(send(gi.PointerMove{Pos: at, Time: time.Now()}),
				send(gi.Scroll{Pos: at, Delta: geom.Pt(0, float32(in.Clicks)*40), Notches: geom.Pt(0, float32(in.Clicks)), Time: time.Now()}))
		case "type":
			err = typeText(send, in.Text)
		case "paste":
			// All at once, as text pasted arrives
			err = send(gi.TextInput{Text: in.Text, Time: time.Now()})
		case "key":
			var press gi.KeyPress
			if press, err = winkeys.Parse(in.Text); err == nil {
				err = pressKey(send, press)
			}
		default:
			err = fmt.Errorf("no input of the kind %q", in.Kind)
		}
		reply(w, nil, err)
	})
	mux.HandleFunc("POST /away", func(w http.ResponseWriter, r *http.Request) {
		// Taken away from home: no LAN address is dialled, and the
		// windows on kakels reached directly lose their connection, as
		// they would when the laptop leaves.
		_, err := onApp(a, func() (struct{}, error) {
			e2eAway.Store(true)
			var errs []error
			for id, p := range a.net.lan.paths {
				if p.direct == "" || a.machines.Get(id).Window == nil {
					continue
				}
				if err := a.disconnect(id); err != nil {
					errs = append(errs, err)
				}
				delete(a.net.lan.paths, id)
			}
			a.showNetwork()
			return struct{}{}, errors.Join(errs...)
		})
		reply(w, nil, err)
	})
	mux.HandleFunc("POST /hangup", func(w http.ResponseWriter, r *http.Request) {
		// Every window on a kakel of the network lets go of its
		// connection, so the next one opened makes a new connection.
		_, err := onApp(a, func() (struct{}, error) {
			var errs []error
			for id := range a.net.lan.paths {
				if a.machines.Get(id).Window == nil {
					continue
				}
				if err := a.disconnect(id); err != nil {
					errs = append(errs, err)
				}
				delete(a.net.lan.paths, id)
			}
			a.showNetwork()
			return struct{}{}, errors.Join(errs...)
		})
		reply(w, nil, err)
	})
	e2ePhonesRoutes(a, mux)
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		st, err := onApp(a, func() (e2eState, error) { return e2eNow(a), nil })
		reply(w, st, err)
	})
	go func() {
		srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		go func() {
			<-a.ctx.Done()
			_ = srv.Close()
		}()
		if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("e2e: %v", err)
		}
	}()
	log.Printf("e2e: driven at %s", at)
}

// reply writes v as JSON, or err.
func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// e2eWindows are the windows open: kakel's own, the one in front first,
// and a question's window of its own.
func e2eWindows(a *app) ([]e2eWindow, error) {
	return onApp(a, func() ([]e2eWindow, error) {
		var out []e2eWindow
		for _, w := range a.liveWins() {
			out = append(out, e2eWindow{ID: strconv.Itoa(w.id), Front: w == a.cur, c: w.c})
		}
		if a.prompt.c != nil {
			out = append(out, e2eWindow{ID: "prompt", c: *a.prompt.c})
		}
		return out, nil
	})
}

// e2eClient is the window named id.
func e2eClient(a *app, id string) (gunim.Client, error) {
	wins, err := e2eWindows(a)
	if err != nil {
		return gunim.Client{}, err
	}
	for _, w := range wins {
		if w.ID == id {
			return w.c, nil
		}
	}
	return gunim.Client{}, fmt.Errorf("no window %q open", id)
}

// e2eNow is the state the tests read.
func e2eNow(a *app) e2eState {
	a.showServing()
	st := e2eState{Shares: a.st.Sharing.Shares, Picks: map[string][]e2eItem{}, Windows: map[string]string{}, Focus: map[string]string{}}
	if a.settings != nil {
		for _, sh := range a.settings.Shares() {
			for _, it := range sh.What.Items {
				st.Picks[sh.ID] = append(st.Picks[sh.ID], e2eItem{Kind: it.Kind, ID: it.ID, Layout: it.Layout, Slot: it.Slot, Title: it.Title, Gone: it.Gone})
			}
		}
	}
	for _, ag := range a.st.Agents {
		var panes []string
		for _, p := range ag.Panes {
			panes = append(panes, p.Pane)
		}
		st.Agents = append(st.Agents, e2eAgent{ID: ag.ID, Name: ag.Name, Code: ag.Code, On: ag.On, Panes: panes})
	}
	for _, p := range a.st.Panes {
		ep := e2ePane{ID: p.ID, Title: p.Title, Kind: p.Kind, Joined: p.Joined, Machine: string(p.Machine), Ended: p.Ended, Reconnecting: p.Reconnecting}
		if w := a.ownerOf(p.ID); w != nil {
			ep.Window = w.id
		}
		if t := a.terminal(p.ID); t != nil {
			ep.Screen = t.ReadLines(t.Size().Rows).Text
		}
		s := a.slotOf(p.ID)
		ep.Layout, ep.Slot = s.layout, s.slot
		st.Panes = append(st.Panes, ep)
	}
	for _, q := range a.st.Asks {
		st.Asks = append(st.Asks, e2eAsk{ID: q.ID, Title: q.Title, Text: q.Text})
	}
	for _, key := range a.joinedOrder {
		if j := a.joined[key]; j != nil {
			var panes []string
			for _, p := range j.st.Panes {
				panes = append(panes, p.Title)
			}
			st.Joined = append(st.Joined, e2eJoined{Key: key, Name: j.name, Live: j.ended.IsZero() && j.everIn, Panes: panes})
		}
	}
	// Those joined by a code or a key, with their panes as their cards
	// list them.
	cards := map[string][]string{}
	for _, j := range a.machineSharesState() {
		for _, p := range j.Panes {
			cards[j.Key] = append(cards[j.Key], p.Title)
		}
	}
	for _, id := range a.mshareOrder {
		m := a.mshares[id]
		st.Joined = append(st.Joined, e2eJoined{Key: m.key, Name: m.share, Live: m.ended.IsZero(), Panes: cards[m.key]})
	}
	st.Network = e2eNetworkOf(a)
	e2eNoticed.Lock()
	st.Noticed = slices.Clone(e2eNoticed.all)
	e2eNoticed.Unlock()
	for _, n := range a.st.Notices {
		if n.Close {
			continue
		}
		st.Notices = append(st.Notices, n.Title)
		if n.Clipboard != "" {
			st.Copied = n.Clipboard
		}
	}
	if a.settings != nil {
		for _, l := range a.settings.Layouts() {
			st.Layouts = append(st.Layouts, l.Name)
		}
	}
	st.Serving = a.st.Serving
	if a.book != nil {
		for _, h := range a.book.Hosts() {
			if h.Window {
				st.SavedKakels = append(st.SavedKakels, h.Name)
			}
		}
	}
	a.machines.Each(func(id machines.ID, m *machines.Machine) {
		if m.Window == nil && !m.Dropped {
			return
		}
		k := e2eKakel{ID: string(id), Name: a.machines.Name(id), Connected: m.Window != nil, Dropped: m.Dropped, Lost: m.Lost != nil}
		if m.Window != nil {
			k.Opens = len(m.Window.Serve.Opens())
		}
		st.Kakels = append(st.Kakels, k)
	})
	for _, w := range a.liveWins() {
		st.Windows[strconv.Itoa(w.id)] = a.winLayout(w)
		st.Focus[strconv.Itoa(w.id)] = a.focusIn(w)
	}
	return st
}

// e2eNetworkOf is the network as the tests read it: what is built so
// far (#349, #350, #351, #358), the rest left empty.
func e2eNetworkOf(a *app) e2eNetwork {
	a.showNetwork()
	n := a.st.Network
	out := e2eNetwork{ID: n.ID, Name: n.Name, Roster: int(n.Roster), Admin: n.Admin, Sync: n.Sync}
	for _, d := range n.Devices {
		out.Devices = append(out.Devices, e2eDevice{ID: d.ID, Name: d.Name, Role: d.Role, This: d.This, Online: d.Online, Path: d.Path, Via: d.Via, ForwardAgent: d.ForwardAgent,
			Direct: a.netDirects(d.ID)})
	}
	for _, rl := range n.Relays {
		out.Relays = append(out.Relays, e2eNetRelay{Name: rl.Name, Address: rl.Address, Pin: rl.Fingerprint, Reached: rl.Reached, WireGuard: rl.WireGuard})
	}
	for _, id := range slices.Sorted(mapsKeys(a.netsh.machines)) {
		sm := a.netsh.machines[id]
		out.Machines = append(out.Machines, e2eSharedMachine{ID: id, Name: sm.Body.Name, Address: sm.Body.Address})
	}
	for _, p := range n.Ports {
		e := e2ePort{Kakel: p.Kakel, Name: p.Name, On: p.On, AtStart: p.AtStart}
		if p.On {
			e.Local = p.Local
		}
		out.Ports = append(out.Ports, e)
	}
	for _, sh := range a.shownState() {
		out.Machines = append(out.Machines, e2eSharedMachine{ID: string(sh.ID), Name: sh.Name, Address: sh.Address, Kakel: sh.Kakel})
	}
	for _, k := range n.Keys.Lend {
		out.Lend = append(out.Lend, e2eLend{Fingerprint: k.Fingerprint, Mode: k.Mode})
	}
	for _, srcs := range a.lentList() {
		if len(srcs) > 0 {
			out.Borrowed = append(out.Borrowed, ssh.FingerprintSHA256(srcs[0].pub))
		}
	}
	slices.Sort(out.Borrowed)
	out.Carried = map[string][]string{}
	for device, keys := range a.net.keys.auth.Carried {
		for _, k := range keys {
			out.Carried[device] = append(out.Carried[device], k.Print)
		}
	}
	e2ePhonesOf(a, &out)
	if h := n.Hub; h != nil && h.Runs {
		out.HubPort = h.Port
	}
	return out
}
