package server

import (
	"sync"
	"time"
)

// limiter allows each key burst attempts at once and one more every
// interval. It keeps, per key, the time at which the key's bucket is
// full again (the generic cell rate algorithm), so the arithmetic is
// exact. Full buckets are forgotten.
type limiter struct {
	mu        sync.Mutex
	interval  time.Duration
	burst     int
	buckets   map[string]time.Time // when each bucket is full again
	lastPrune time.Time
}

func newLimiter(perMinute, burst int) *limiter {
	return &limiter{interval: time.Minute / time.Duration(perMinute), burst: burst, buckets: map[string]time.Time{}}
}

// allow takes one attempt for key at now. When none is left it returns
// the number of whole seconds until the next one, rounded up.
func (l *limiter) allow(key string, now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastPrune) >= time.Minute {
		for k, full := range l.buckets {
			if !full.After(now) {
				delete(l.buckets, k)
			}
		}
		l.lastPrune = now
	}
	full, ok := l.buckets[key]
	if !ok || full.Before(now) {
		full = now
	}
	// After the clock steps back, "full" can be further ahead than an
	// empty bucket allows; it then counts as just emptied.
	if most := now.Add(time.Duration(l.burst) * l.interval); full.After(most) {
		full = most
		l.buckets[key] = full
	}
	// The bucket holds burst attempts; each one moves "full" on by one
	// interval. It is empty when "full" is burst intervals ahead.
	if wait := full.Sub(now) - time.Duration(l.burst-1)*l.interval; wait > 0 {
		return false, int((wait + time.Second - 1) / time.Second)
	}
	l.buckets[key] = full.Add(l.interval)
	return true, 0
}
