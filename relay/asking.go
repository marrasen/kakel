package relay

import (
	"context"
	"io"
)

type askingKey struct{}

// WithAsking has began called as each request a NetworkClient makes with
// the context it returns starts. What began returns is called as that
// request goes on: heard each time the relay is known to have got further
// with it, as it takes the connection, answers the handshake, takes more
// of the body or says more of its answer, and over once it is over, its
// answer read. So who holds something up meanwhile knows how long it has
// waited for a relay, and whether the relay is slow or silent. Both may be
// called from any goroutine, and heard after over.
func WithAsking(ctx context.Context, began func() (heard, over func())) context.Context {
	return context.WithValue(ctx, askingKey{}, began)
}

// asking calls what WithAsking put in ctx, if anything.
func asking(ctx context.Context) (heard, over func()) {
	if began, ok := ctx.Value(askingKey{}).(func() (heard, over func())); ok {
		return began()
	}
	return func() {}, func() {}
}

// heardReader is a request's or an answer's body, which calls heard as it
// is read.
type heardReader struct {
	io.ReadCloser
	heard func()
}

func (r heardReader) Read(b []byte) (int, error) {
	n, err := r.ReadCloser.Read(b)
	if n > 0 {
		r.heard()
	}
	return n, err
}
