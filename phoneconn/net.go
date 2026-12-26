package phoneconn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Net is the way to the hub: its list of computers, and a stream to each.
// HubNet is the page's own; a test has its own.
type Net interface {
	// Computers is the hub's list of the computers this phone may use, in
	// the roster's order.
	Computers(ctx context.Context) ([]Listed, error)
	// Reach opens a stream to the computer device: the bytes of one serve
	// connection. A stream the hub can't open is a *ClosedError.
	Reach(ctx context.Context, device string) (net.Conn, error)
}

// Listed is one computer of the hub's list.
type Listed struct {
	// ID is the computer's device ID: the hub knows it by nothing else.
	ID string
	// Online says its kakel is on the hub now.
	Online bool
	// Seen is when it was on the hub last, zero for never since the hub
	// started.
	Seen time.Time
	// Page says its kakel takes the page's connections.
	Page bool
}

// Why the hub closes a stream it can't open, after code PageRefused, as
// relay says them (relay/wgkakel.go, the Page… reasons).
const (
	ClosedOffline       = "offline"
	ClosedOld           = "old"
	ClosedNotAllowed    = "not-allowed"
	ClosedBehind        = "behind"
	ClosedEverythingOff = "everything-off"
	ClosedBusy          = "busy"
)

// PageRefused is the WebSocket close code of a stream the hub can't open.
const PageRefused = 4000

// ClosedError is a stream to a computer that the hub closed with
// PageRefused, and the reason it gave: one of the Closed… words, or one of
// a newer hub.
type ClosedError struct{ Reason string }

func (e *ClosedError) Error() string {
	return fmt.Sprintf("the hub can't reach that computer: %s", e.Reason)
}

// kindOf is the Kind a stream the hub closed for reason is.
func kindOf(reason string) Kind {
	switch reason {
	case ClosedOffline:
		return Offline
	case ClosedOld:
		return Old
	case ClosedBehind:
		return Behind
	case ClosedEverythingOff:
		return EverythingOff
	case ClosedBusy:
		return Busy
	}
	// not-allowed, and any word a newer hub has that this page hasn't.
	return NotAllowed
}

// listed is what GET /computers answers (relay.PageComputers).
type listed struct {
	Computers []struct {
		ID     string `json:"id"`
		Online bool   `json:"online"`
		Seen   int64  `json:"seen"`
		Page   bool   `json:"page"`
	} `json:"computers"`
}

// mostList is the most of the hub's list that is read.
const mostList = 1 << 20

// mostID is the longest device ID that is taken from the hub's list.
const mostID = 128

// parseList reads the hub's list.
func parseList(r io.Reader) ([]Listed, error) {
	var l listed
	if err := json.NewDecoder(io.LimitReader(r, mostList)).Decode(&l); err != nil {
		return nil, fmt.Errorf("the hub's list of computers can't be read: %w", err)
	}
	out := make([]Listed, 0, len(l.Computers))
	seen := map[string]bool{}
	for _, c := range l.Computers {
		if c.ID == "" || len(c.ID) > mostID || seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		at := time.Time{}
		if c.Seen > 0 {
			at = time.UnixMilli(c.Seen)
		}
		out = append(out, Listed{ID: c.ID, Online: c.Online, Seen: at, Page: c.Page})
	}
	return out, nil
}

// HubNet is the way to the hub that showed the page, at its address Base,
// as http://10.98.100.1.
type HubNet struct {
	Base string
	// Client asks for the list. A nil one is http.DefaultClient, which in
	// a browser is its fetch.
	Client *http.Client
	// Dial opens the WebSocket at a URL, as ws://10.98.100.1/to/<device>,
	// returning a *ClosedError for one closed with PageRefused. A nil one
	// is DialWebSocket.
	Dial func(ctx context.Context, url string) (net.Conn, error)
}

// Computers implements Net.
func (h HubNet) Computers(ctx context.Context) ([]Listed, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.Base+"/computers", nil)
	if err != nil {
		return nil, err
	}
	c := h.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the hub didn't answer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, &HubStatusError{Status: resp.StatusCode}
	}
	return parseList(resp.Body)
}

// HubStatusError is the hub's list refused with an HTTP status, as a hub
// that no longer shows kakel to this phone refuses it (403).
type HubStatusError struct{ Status int }

func (e *HubStatusError) Error() string {
	return fmt.Sprintf("the hub answered %d for its list of computers", e.Status)
}

// Reach implements Net.
func (h HubNet) Reach(ctx context.Context, device string) (net.Conn, error) {
	u, err := url.Parse(h.Base)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return nil, errors.New("the hub's address is no web page's")
	}
	u = u.JoinPath("to", device)
	dial := h.Dial
	if dial == nil {
		dial = DialWebSocket
	}
	return dial(ctx, u.String())
}
