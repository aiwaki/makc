package makc

import (
	"context"
	"sync"
	"time"
)

// WithVirtualTime replaces programmed waits in a test client with immediate
// advances of its own clock. Context deadlines and callbacks still use real
// time. No timers or goroutines are started by the clock.
func WithVirtualTime() TestOption {
	return func(b *testInputBackend) { b.clock = &virtualClock{} }
}

// VirtualTime reports cumulative simulated time, capped at the maximum
// duration. It returns zero for a client without WithVirtualTime.
func (r *TestRecorder) VirtualTime() time.Duration {
	if r == nil || r.backend == nil || r.backend.clock == nil {
		return 0
	}
	c := r.backend.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total
}

// CancelAfter schedules context.Canceled after d of programmed delays in
// the next input operation. TimeoutAfter and CancelAfter replace each other.
// A nonpositive duration stops the operation before it starts. The schedule
// expires with that operation. Returns false if virtual time is disabled.
func (r *TestRecorder) CancelAfter(d time.Duration) bool {
	return r.schedule(d, context.Canceled)
}

// TimeoutAfter is like CancelAfter but returns context.DeadlineExceeded
// from the operation. Neither method cancels the caller's context.
func (r *TestRecorder) TimeoutAfter(d time.Duration) bool {
	return r.schedule(d, context.DeadlineExceeded)
}

func (r *TestRecorder) schedule(d time.Duration, err error) bool {
	if r == nil || r.backend == nil || r.backend.clock == nil {
		return false
	}
	c := r.backend.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next = virtualStop{max(d, 0), err}
	return true
}

type virtualStop struct {
	after time.Duration
	err   error
}

type virtualClock struct {
	mu    sync.Mutex
	total time.Duration
	next  virtualStop
	// Serialized by Client.withInput, including the report snapshot.
	active  virtualStop
	elapsed time.Duration
}

func (c *virtualClock) begin() error {
	c.mu.Lock()
	c.active, c.next = c.next, virtualStop{}
	c.mu.Unlock()
	c.elapsed = 0
	if c.active.after == 0 {
		return c.active.err
	}
	return nil
}

func (c *virtualClock) advance(d time.Duration) error {
	d = max(0, d)
	var err error
	if c.active.err != nil && d >= c.active.after-c.elapsed {
		d = c.active.after - c.elapsed
		err = c.active.err
	}
	c.elapsed = addSequencePause(c.elapsed, d)
	c.mu.Lock()
	c.total = addSequencePause(c.total, d)
	c.mu.Unlock()
	return err
}
