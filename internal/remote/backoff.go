package remote

import (
	"math"
	"math/rand"
	"time"
)

// Backoff is the retry delay: exponential from Min to Max with jitter, never shorter than a
// Retry-After the server sent.
type Backoff struct {
	Min, Max time.Duration
	Rand     func() float64 // in [0,1); nil uses math/rand
}

// Delay returns the wait before retry number attempt (0 is the first): max(retryAfter, d) where
// d = min(Max, Min*2^attempt) * (0.5 + 0.5*Rand()).
func (b Backoff) Delay(attempt int, retryAfter time.Duration) time.Duration {
	lo, hi := b.Min, b.Max
	if lo <= 0 {
		lo = time.Second
	}
	if hi <= 0 {
		hi = time.Minute
	}
	if attempt < 0 {
		attempt = 0
	}
	d := hi
	if attempt < 40 {
		if v := float64(lo) * math.Pow(2, float64(attempt)); v < float64(hi) {
			d = time.Duration(v)
		}
	}
	r := rand.Float64
	if b.Rand != nil {
		r = b.Rand
	}
	d = time.Duration(float64(d) * (0.5 + 0.5*r()))
	if retryAfter > d {
		return retryAfter
	}
	return d
}
