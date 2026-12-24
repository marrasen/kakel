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
// end goes away, says so in words, not as "failed to get reader: failed to read
// frame header" (#577, 7). One that ends as it should still ends with io.EOF.
func TestABrokenStreamSaysTheOtherEndDoesntAnswer(t *testing.T) {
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
		c := stream(ws, linkAddr("robin-desktop"))
		_, err = c.Read(make([]byte, 10))
		var lost *FarLostError
		switch {
		case polite && !errors.Is(err, io.EOF):
			t.Errorf("a stream that ended as it should says %v", err)
		case !polite && (!errors.As(err, &lost) || err.Error() != "the computer at the other end doesn't answer"):
			t.Errorf("a broken stream says %v", err)
		case !polite && !strings.Contains(errors.Unwrap(err).Error(), "failed to get reader"):
			t.Errorf("what it broke with is lost for the log: %v", errors.Unwrap(err))
		}
		_ = c.Close()
		cancel()
		srv.Close()
	}
}
