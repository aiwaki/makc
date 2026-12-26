package makc

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// batchError records a confirmed prefix and an optional unacknowledged Down
// immediately after it, which may still require a matching Up on cleanup.
type batchError struct {
	confirmed     int
	possibleDown  bool
	uncertain     bool
	unknownPrefix bool // Backend exposes no progress count on failure.
	rejectedAt    int  // Event offset for a translation failure before sending.
	err           error
}

func (e *batchError) Error() string { return e.err.Error() }
func (e *batchError) Unwrap() error { return e.err }

func batchProgress(confirmed int, err error) error {
	if err == nil {
		return err
	}
	return &batchError{confirmed: confirmed, err: err}
}

func (c *Client) withInput(ctx context.Context, run func(context.Context) error) error {
	release, err := c.acquireBackend(ctx)
	if err != nil {
		return err
	}
	defer release()
	ctx, stop := c.operationContext(ctx)
	defer stop()
	select {
	case c.input <- struct{}{}:
		defer func() { <-c.input }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if b, ok := c.backend.(*testInputBackend); ok && b.clock != nil {
		if err := b.clock.begin(); err != nil {
			return err
		}
	}
	return run(ctx)
}

func (c *Client) pauseInput(ctx context.Context, duration time.Duration) error {
	if b, ok := c.backend.(*testInputBackend); ok && b.clock != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		return b.clock.advance(duration)
	}
	var lost <-chan struct{}
	if b, ok := c.backend.(*hidBackend); ok {
		lost = b.link.Done()
	}
	return sleepUntil(ctx, duration, lost)
}

// Raw Inject has no sequence cleanup. On HID, a cancellation that skips a
// requested release must stop lease renewal, even across a pause. Unpaired
// presses and cancellations after the last release stay caller-managed.
func sendRawBatches[T any](ctx context.Context, c *Client, events []T, validate func(T) error,
	pause func(T) (time.Duration, bool), inject func(context.Context, []T) error,
	control func(T) (inputControl, State, bool)) error {
	b, hid := c.backend.(*hidBackend)
	if !hid {
		return sendBatches(ctx, c, events, validate, pause, inject, nil, nil)
	}
	confirmedUps := 0
	err := sendBatches(ctx, c, events, validate, pause, inject, func(event T) {
		if _, state, ok := control(event); ok && state == Up {
			confirmedUps++
		}
	}, nil)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		for _, event := range events {
			if _, state, ok := control(event); ok && state == Up {
				if confirmedUps == 0 {
					return b.recoveryResult(Up, err)
				}
				confirmedUps--
			}
		}
	}
	return err
}

// sendBatches passes consecutive events directly to the backend and reports
// their confirmed prefix before handling pauses or propagating errors.
func sendBatches[T any](ctx context.Context, c *Client, events []T, validate func(T) error,
	pause func(T) (time.Duration, bool), inject func(context.Context, []T) error, confirm func(T), trace *executionTrace) error {
	start := 0
	send := func(batch []T) error {
		if err := ctx.Err(); err != nil || len(batch) == 0 {
			return err
		}
		err := inject(ctx, batch)
		if confirm != nil {
			n := len(batch)
			possibleDown := false
			if err != nil {
				n = 0
				var partial *batchError
				if errors.As(err, &partial) {
					n = min(max(0, partial.confirmed), len(batch))
					possibleDown = partial.possibleDown
					if trace != nil {
						trace.DeliveryUncertain = trace.DeliveryUncertain || partial.uncertain || possibleDown
						if partial.unknownPrefix {
							for _, e := range batch {
								trace.possiblePress(e)
							}
						} else if n < len(batch) {
							trace.FailedEvent = start + max(n, partial.rejectedAt)
						}
					}
				}
			}
			if trace != nil {
				trace.ConfirmedEvents += n
			}
			if possibleDown && n < len(batch) {
				n++
			}
			for _, event := range batch[:n] {
				confirm(event)
			}
		}
		return err
	}
	for i, event := range events {
		if validate != nil {
			if err := validate(event); err != nil {
				return err
			}
		}
		if duration, ok := pause(event); ok {
			if err := send(events[start:i]); err != nil {
				return err
			}
			if err := c.pauseInput(ctx, duration); err != nil {
				if trace != nil {
					trace.FailedEvent = i
				}
				return err
			}
			start = i + 1
		}
	}
	return send(events[start:])
}

func mousePause(event MouseEvent) (time.Duration, bool) {
	return event.Duration, event.Kind == MouseEventPause
}

func keyboardPause(event KeyboardEvent) (time.Duration, bool) {
	return event.Duration, event.Kind == KeyboardEventPause
}

type inputControl struct {
	mouse    bool
	button   MouseButton
	key      Key
	scan     uint16
	extended bool
}

func mouseControl(event MouseEvent) (inputControl, State, bool) {
	return inputControl{mouse: true, button: event.Button}, event.State, event.Kind == MouseEventButton
}

func keyboardControl(event KeyboardEvent) (inputControl, State, bool) {
	switch event.Kind {
	case KeyboardEventKey:
		return inputControl{key: event.Key}, event.State, true
	case KeyboardEventScanCode:
		return inputControl{scan: event.ScanCode, extended: event.Extended}, event.State, true
	default:
		return inputControl{}, Up, false
	}
}

type inputHolds struct {
	trace       *executionTrace
	physicalKey func(Key) Key
	up          map[inputControl]int
	held        map[inputControl]int
	order       []inputControl
}

func (h *inputHolds) keyboardControl(event KeyboardEvent) (inputControl, State, bool) {
	if h.physicalKey != nil && event.Kind == KeyboardEventKey {
		event.Key = h.physicalKey(event.Key)
	}
	return keyboardControl(event)
}

func (h *inputHolds) expect(control inputControl, state State, ok bool) {
	if ok && state == Up {
		if h.up == nil {
			h.up = make(map[inputControl]int)
		}
		h.up[control]++
	}
}

func (h *inputHolds) confirm(control inputControl, state State, ok bool) {
	if !ok {
		return
	}
	if h.trace != nil {
		h.trace.observe(control, state)
	}
	if state == Up {
		if h.up[control] > 0 {
			h.up[control]--
		}
		delete(h.held, control)
		return
	}
	if h.up[control] == 0 || h.held[control] != 0 {
		return
	}
	if h.held == nil {
		h.held = make(map[inputControl]int)
	}
	h.order = append(h.order, control)
	h.held[control] = len(h.order)
}

func (h *inputHolds) release(ctx context.Context, backend systemBackend) error {
	if len(h.held) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	var result error
	for i := len(h.order) - 1; i >= 0; i-- {
		control := h.order[i]
		if h.held[control] != i+1 {
			continue
		}
		var err error
		switch {
		case control.mouse:
			err = backend.SetMouseButton(ctx, control.button, Up)
		case control.scan != 0:
			err = backend.InjectKeyboard(ctx, []KeyboardEvent{ScanCodeEvent(control.scan, Up, control.extended)})
		default:
			err = backend.SetKey(ctx, control.key, Up)
		}
		if h.trace != nil {
			h.trace.recovery(control, err)
		}
		result = joinError(result, err)
	}
	if result != nil {
		return fmt.Errorf("makc: release held input: %w", result)
	}
	return nil
}
