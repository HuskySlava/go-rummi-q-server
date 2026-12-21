package ratelimit

import (
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go-rummi-q-server/internal/clock/clocktest"
)

var start = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// takeAll takes the tokens, which must all be there, and wants no more after.
func takeAll(t *testing.T, b *Bucket, now time.Time, tokens int) {
	t.Helper()
	for i := range tokens {
		if wait, ok := b.Take(now); !ok || wait != 0 {
			t.Fatalf("token %d of %d: wait %v, ok %v", i+1, tokens, wait, ok)
		}
	}
	if _, ok := b.Take(now); ok {
		t.Fatalf("got more than %d tokens", tokens)
	}
}

func TestBucket(t *testing.T) {
	tests := []struct {
		name  string
		limit int
		per   time.Duration
		cost  time.Duration
	}{
		{"10 per minute", 10, time.Minute, 6 * time.Second},
		{"300 per minute", 300, time.Minute, 200 * time.Millisecond},
		{"20 per second", 20, time.Second, 50 * time.Millisecond},
		{"not divisible", 7, time.Second, time.Second / 7},
		{"one", 1, time.Minute, time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := NewBucket(tt.limit, tt.per)
			takeAll(t, b, start, tt.limit)
			for range 2 { // the refused call before used nothing
				if wait, ok := b.Take(start); ok || wait != tt.cost {
					t.Errorf("wait = %v, ok %v; want %v", wait, ok, tt.cost)
				}
			}

			now := start.Add(tt.cost)
			if wait, ok := b.Take(now.Add(-1)); ok || wait != 1 {
				t.Errorf("just before the refill: wait = %v, ok %v; want 1ns", wait, ok)
			}
			takeAll(t, b, now, 1)
			if tt.limit > 3 {
				now = now.Add(3 * tt.cost)
				takeAll(t, b, now, 3)
			}
			takeAll(t, b, now.Add(24*time.Hour), tt.limit)
		})
	}
}

func TestLimiterKeys(t *testing.T) {
	c := clocktest.New(start)
	l := NewLimiter(2, time.Minute, c.Now)
	for _, key := range []string{"a", "b"} {
		for i, want := range []bool{true, true, false} {
			if _, ok := l.Allow(key); ok != want {
				t.Errorf("call %d of %s: ok = %v, want %v", i+1, key, ok, want)
			}
		}
	}
	c.Advance(30 * time.Second)
	if _, ok := l.Allow("a"); !ok {
		t.Error("refused after the refill")
	}
	if wait, ok := l.Allow("a"); ok || wait != 30*time.Second {
		t.Errorf("wait = %v, ok %v; want 30s", wait, ok)
	}
}

func TestLimiterDropsOldBuckets(t *testing.T) {
	c := clocktest.New(start)
	l := NewLimiter(2, time.Minute, c.Now)
	keys := func() []string { return slices.Sorted(maps.Keys(l.buckets)) }

	l.Allow("old")
	c.Advance(30 * time.Second)
	l.Allow("used")
	l.Allow("used")
	c.Advance(30*time.Second - 1)
	l.Allow("new")
	if got, want := keys(), []string{"new", "old", "used"}; !slices.Equal(got, want) {
		t.Errorf("keys = %v before the sweep, want %v", got, want)
	}

	c.Advance(1)
	l.Allow("new")
	if got, want := keys(), []string{"new", "used"}; !slices.Equal(got, want) {
		t.Errorf("keys = %v after the sweep, want %v", got, want)
	}
	// The sweep took nothing from the used bucket and gave it nothing.
	l.Allow("used")
	if _, ok := l.Allow("used"); ok {
		t.Error("the used bucket was replaced")
	}

	c.Advance(time.Hour)
	l.Allow("last")
	if got, want := keys(), []string{"last"}; !slices.Equal(got, want) {
		t.Errorf("keys = %v after an hour, want %v", got, want)
	}
}

func TestLimiterInParallel(t *testing.T) {
	c := clocktest.New(start)
	l := NewLimiter(50, time.Minute, c.Now)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 20 {
				if _, ok := l.Allow("a"); ok {
					allowed.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if got := allowed.Load(); got != 50 {
		t.Errorf("%d calls allowed, want 50", got)
	}
}
