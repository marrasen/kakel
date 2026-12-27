package relay

import (
	"context"
	"net"
)

// DialPage opens the browser's WebSocket at u, of binary messages that are
// the far end's from the start, as kakel's page on a phone opens one to a
// computer through its hub (/to/<device>, wgkakel.go). It returns once the
// WebSocket is open. closed is the error a close with code and reason is,
// before or after it opened, nil for one that is no refusal: a read then
// says the stream ended, or was lost. The URL has no secret.
func DialPage(ctx context.Context, u string, closed func(code int, reason string) error) (net.Conn, error) {
	c, err := newPageConn(u, "the computer", false, closed)
	if err != nil {
		return nil, err
	}
	select {
	case <-c.joined:
		return c, nil
	case <-c.over:
	case <-ctx.Done():
		_ = c.Close()
		return nil, ctx.Err()
	}
	select {
	case <-c.joined:
		// Open, and closed right after: it is for its reader to find.
		return c, nil
	default:
		return nil, c.why
	}
}
