package relay

import (
	"context"
	"io"
)

type (
	askingKey  struct{}
	furtherKey struct{}
)

// WithFurther has heard called each time the relay is known to have got
// further with a request made with the context it returns, as WithAsking's
// heard is, beside whatever WithAsking put there.
func WithFurther(ctx context.Context, heard func()) context.Context {
	return context.WithValue(ctx, furtherKey{}, heard)
}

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

// asking calls what WithAsking and WithFurther put in ctx, if anything.
func asking(ctx context.Context) (heard, over func()) {
	heard, over = func() {}, func() {}
	if began, ok := ctx.Value(askingKey{}).(func() (heard, over func())); ok {
		heard, over = began()
	}
	if too, ok := ctx.Value(furtherKey{}).(func()); ok {
		said := heard
		heard = func() { said(); too() }
	}
	return heard, over
}

// heardPart is how much a heardReader reads before it calls heard.
const heardPart = 16 << 10

// heardReader is a request's or an answer's body, which calls heard as it
// is read.
type heardReader struct {
	io.ReadCloser
	heard func()
}

func (r heardReader) Read(b []byte) (int, error) {
	// A little at a time: an answer sent in chunks fills all of b before it
	// returns, and a slow line would seem silent meanwhile.
	n, err := r.ReadCloser.Read(b[:min(len(b), heardPart)])
	if n > 0 {
		r.heard()
	}
	return n, err
}
