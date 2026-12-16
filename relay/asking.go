package relay

import "context"

type askingKey struct{}

// WithAsking has began called as each request a NetworkClient makes with
// the context it returns starts, and what began returned as that request
// is over, its answer read: so who holds something up meanwhile knows how
// long it has waited for a relay.
func WithAsking(ctx context.Context, began func() (over func())) context.Context {
	return context.WithValue(ctx, askingKey{}, began)
}

// asking calls what WithAsking put in ctx, if anything.
func asking(ctx context.Context) (over func()) {
	if began, ok := ctx.Value(askingKey{}).(func() func()); ok {
		return began()
	}
	return func() {}
}
