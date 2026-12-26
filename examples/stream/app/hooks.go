package app

import (
	"context"
	"sync"
	"time"
)

// Controls allows tests to gate each late section deterministically without sleeps.
type Controls struct {
	WaitSlow   func(context.Context) error
	WaitFast   func(context.Context) error
	WaitRows   func(context.Context) error
	WaitBroken func(context.Context) error
}

var (
	controlsMu sync.RWMutex
	controls   Controls
)

// SetControls replaces the active delay hooks and returns a restore function.
func SetControls(c Controls) func() {
	controlsMu.Lock()
	prev := controls
	controls = c
	controlsMu.Unlock()
	return func() {
		controlsMu.Lock()
		controls = prev
		controlsMu.Unlock()
	}
}

func getControls() Controls {
	controlsMu.RLock()
	defer controlsMu.RUnlock()
	return controls
}

func waitDelay(ctx context.Context, fn func(context.Context) error, fallback time.Duration) error {
	if fn != nil {
		return fn(ctx)
	}
	timer := time.NewTimer(fallback)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
