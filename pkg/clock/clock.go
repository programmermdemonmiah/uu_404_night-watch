package clock

import "time"

// Timer abstracts time.Timer so tests can drive gap timeouts deterministically without sleeping.
type Timer interface {
	Stop() bool
}

// Clock abstracts wall-clock time and timer creation.
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) Timer
}

// RealClock uses the Go standard library time package.
type RealClock struct{}

func NewRealClock() Clock {
	return RealClock{}
}

func (RealClock) Now() time.Time {
	return time.Now()
}

func (RealClock) AfterFunc(d time.Duration, f func()) Timer {
	return time.AfterFunc(d, f)
}
