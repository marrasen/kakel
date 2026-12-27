package phoneconn

import (
	"context"
	"net"

	"github.com/marrasen/kakel/relay"
)

// DialWebSocket opens the browser's WebSocket at u. The browser sends the
// page's own origin, which the hub checks.
func DialWebSocket(ctx context.Context, u string) (net.Conn, error) {
	return relay.DialPage(ctx, u, func(code int, reason string) error {
		if code == PageRefused {
			return &ClosedError{Reason: reason}
		}
		return nil
	})
}
