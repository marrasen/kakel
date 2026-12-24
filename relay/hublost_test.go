//go:build !js

package relay

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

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
