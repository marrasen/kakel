package relay

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// A stream through a hub that breaks under it, as the computer at the other
// end goes away, or the way there, says which computer can't be reached, not
// "failed to get reader: failed to read frame header" (#577, 7): not that it
// doesn't answer, as the line here or the hub may be what broke. What it broke
// with is kept for the log. One that ends as it should still ends with io.EOF.
func TestABrokenStreamSaysWhichComputerCantBeReached(t *testing.T) {
	for _, polite := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			if polite {
				_ = ws.Close(websocket.StatusNormalClosure, "")
				return
			}
			_ = ws.CloseNow()
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		c := stream(ws, linkAddr("d2")).(*wsConn)
		c.device, c.names = "d2", func(id string) string { return map[string]string{"d2": "robin-desktop"}[id] }
		_, err = c.Read(make([]byte, 10))
		var lost *FarLostError
		switch {
		case polite && !errors.Is(err, io.EOF):
			t.Errorf("a stream that ended as it should says %v", err)
		case !polite && (!errors.As(err, &lost) || err.Error() != "robin-desktop can't be reached" || lost.Device != "d2"):
			t.Errorf("a broken stream says %v", err)
		case !polite && !strings.Contains(errors.Unwrap(err).Error(), "failed to get reader"):
			t.Errorf("what it broke with is lost for the log: %v", errors.Unwrap(err))
		}
		_ = c.Close()
		cancel()
		srv.Close()
	}
}

// A stream whose far end has no known name says the computer at the other end
// can't be reached.
func TestABrokenStreamToOneWithNoNameSaysSo(t *testing.T) {
	e := &FarLostError{Err: io.ErrUnexpectedEOF, Device: "d9"}
	if e.Error() != "the computer at the other end can't be reached" {
		t.Errorf("it says %q", e.Error())
	}
}

// The control socket to a hub that breaks under it, as the hub stands down for
// another, says so in plain words, not "failed to read frame header" (#577, 7),
// and keeps those for the log. One the hub closed with a word of its own is as
// it was.
func TestABrokenControlSocketSaysTheHubDoesntAnswer(t *testing.T) {
	for _, polite := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			if polite {
				_ = ws.Close(websocket.StatusPolicyViolation, "removed")
				return
			}
			_ = ws.CloseNow()
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		n := &NetControl{c: &NetworkClient{}, ws: ws, ctx: ctx, cancel: cancel}
		_, err = n.Next(ctx)
		var lost *HubLostError
		switch {
		case polite && (errors.As(err, &lost) || websocket.CloseStatus(err) != websocket.StatusPolicyViolation):
			t.Errorf("a socket the hub closed with a word says %v", err)
		case !polite && (!errors.As(err, &lost) || strings.Contains(err.Error(), "frame header") || !strings.Contains(errors.Unwrap(err).Error(), "failed to get reader")):
			t.Errorf("a broken socket says %v", err)
		}
		_ = n.Close()
		srv.Close()
	}
}

// The name of the kakel at the other end is looked up only when the error is
// said, and once: a lookup reads every device record (#577, 7).
func TestABrokenStreamLooksTheNameUpOnceWhenSaid(t *testing.T) {
	looked := 0
	c := &wsConn{far: linkAddr("d2"), device: "d2", names: func(string) string { looked++; return "robin-desktop" }}
	err := c.lost(io.ErrUnexpectedEOF)
	if looked != 0 {
		t.Fatalf("looked the name up %d times before the error was said", looked)
	}
	for range 3 {
		if err.Error() != "robin-desktop can't be reached" {
			t.Fatalf("it says %q", err.Error())
		}
	}
	if looked != 1 {
		t.Errorf("looked the name up %d times", looked)
	}
}
