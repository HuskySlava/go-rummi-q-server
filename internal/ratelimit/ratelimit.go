// Package ratelimit has token buckets: a Bucket for one client, and a Limiter
// with a bucket per key. It never reads the time itself.
package ratelimit

import (
	"sync"
	"time"
)

// sweepInterval is how often a Limiter looks for buckets to drop.
const sweepInterval = time.Minute

// Bucket is a token bucket that starts full. It stores only when it will be full
// again, so the arithmetic is exact. It is not safe for concurrent use.
type Bucket struct {
	cost time.Duration // how long one token takes to come back
	size time.Duration // how long all tokens take
	full time.Time
}

// NewBucket returns a bucket of limit tokens that takes per to fill up. The limit
// must be positive.
func NewBucket(limit int, per time.Duration) *Bucket {
	cost := per / time.Duration(limit)
	// Not per: after a rounded division that could be room for one token more.
	return &Bucket{cost: cost, size: cost * time.Duration(limit)}
}

// Take uses one token, or returns how long to wait for one. A refused call uses
// nothing.
func (b *Bucket) Take(now time.Time) (wait time.Duration, ok bool) {
	full := b.full
	if full.Before(now) {
		full = now
	}
	full = full.Add(b.cost)
	if wait := full.Sub(now) - b.size; wait > 0 {
		return wait, false
	}
	b.full = full
	return 0, true
}

// Limiter has a bucket for every key. It is safe for concurrent use.
type Limiter struct {
	limit int
	per   time.Duration
	now   func() time.Time

	mu      sync.Mutex // guards everything below
	buckets map[string]*Bucket
	swept   time.Time
}

// NewLimiter returns a Limiter that allows every key limit calls at once, and
// limit calls per the time in the long run.
func NewLimiter(limit int, per time.Duration, now func() time.Time) *Limiter {
	return &Limiter{limit: limit, per: per, now: now, buckets: make(map[string]*Bucket), swept: now()}
}

// Allow takes a token of the key, or returns how long the key has to wait.
func (l *Limiter) Allow(key string) (wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.swept) >= sweepInterval {
		l.sweep(now)
	}
	b := l.buckets[key]
	if b == nil {
		b = NewBucket(l.limit, l.per)
		l.buckets[key] = b
	}
	return b.Take(now)
}

// sweep drops the full buckets: a new one would be the same. It needs mu to be
// held.
func (l *Limiter) sweep(now time.Time) {
	l.swept = now
	for key, b := range l.buckets {
		if !b.full.After(now) {
			delete(l.buckets, key)
		}
	}
}
