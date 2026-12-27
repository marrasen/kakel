//go:build !js

package phoneconn

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"

	"github.com/coder/websocket"
)

// DialWebSocket opens the WebSocket at u as the page does, from the page's
// own origin, over http.DefaultClient.
func DialWebSocket(ctx context.Context, u string) (net.Conn, error) {
	return WebSocketDialer(nil)(ctx, u)
}

// WebSocketDialer is a HubNet's Dial over client, outside a browser, as a
// test reaches a hub through a phone's tunnel. A nil client is
// http.DefaultClient.
func WebSocketDialer(client *http.Client) func(ctx context.Context, u string) (net.Conn, error) {
	return func(ctx context.Context, u string) (net.Conn, error) {
		at, err := url.Parse(u)
		if err != nil {
			return nil, err
		}
		origin := "http://" + at.Host
		if at.Scheme == "wss" {
			origin = "https://" + at.Host
		}
		ws, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {origin}}})
		if err != nil {
			return nil, err
		}
		ws.SetReadLimit(-1)
		// The stream outlives the dial's context: the connection on it
		// does.
		return closedConn{Conn: websocket.NetConn(context.Background(), ws, websocket.MessageBinary), ws: ws}, nil
	}
}

// closedConn is a WebSocket's stream whose first read says why the hub
// closed it, as a *ClosedError for PageRefused.
type closedConn struct {
	net.Conn
	ws *websocket.Conn
}

func (c closedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		var ce websocket.CloseError
		if errors.As(err, &ce) && int(ce.Code) == PageRefused {
			return n, &ClosedError{Reason: ce.Reason}
		}
	}
	return n, err
}
