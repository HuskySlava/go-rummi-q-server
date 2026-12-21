// Package clock is the time as the rest of the server sees it. Tests replace it
// with the fake in clocktest.
package clock

import "time"

// Clock tells the time and starts timers.
type Clock interface {
	Now() time.Time
	// AfterFunc calls f once, after d. It never calls f itself, so the caller may
	// hold locks that f needs.
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer is a started timer. Stop reports whether it kept the function from
// being called.
type Timer interface{ Stop() bool }

// Real returns the clock of the machine.
func Real() Clock { return realClock{} }

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }
