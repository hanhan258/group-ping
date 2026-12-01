package server

import (
	"sync"
	"time"
)

// rateLimiter is a simple per-key token bucket.
type rateLimiter struct {
	mu      sync.Mutex
	perMin  float64
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(perMin int) *rateLimiter {
	rl := &rateLimiter{perMin: float64(perMin), buckets: map[string]*bucket{}}
	go rl.gc()
	return rl
}

func (rl *rateLimiter) Allow(key string) bool {
	if rl.perMin <= 0 {
		return true
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	b, ok := rl.buckets[key]
	if !ok {
		b = &bucket{tokens: rl.perMin, last: now}
		rl.buckets[key] = b
	}
	b.tokens += now.Sub(b.last).Minutes() * rl.perMin
	if b.tokens > rl.perMin {
		b.tokens = rl.perMin
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (rl *rateLimiter) gc() {
	for range time.Tick(5 * time.Minute) {
		rl.mu.Lock()
		for k, b := range rl.buckets {
			if time.Since(b.last) > 10*time.Minute {
				delete(rl.buckets, k)
			}
		}
		rl.mu.Unlock()
	}
}
