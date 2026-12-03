package guest

import "github.com/marrasen/kakel/internal/ratelimit"

// limit is how much of something one connection may do: so much at once,
// and so much a second after that.
type limit = ratelimit.Limit

func newLimit(burst, rate float64) *limit { return ratelimit.New(burst, rate) }
