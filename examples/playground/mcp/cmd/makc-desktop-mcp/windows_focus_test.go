package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

var errFixtureFocus = errors.New("not_focused: the test window is not in the foreground; run the test in an unlocked interactive session and keep its window in front")

// Only the live test client polls. Never repeat an action or return a ref
// from a previous observation while waiting for the fixture to become active.
func readFocusedFixture(ctx context.Context, read func(context.Context) (windowsSnapshot, error)) (windowsSnapshot, error) {
	first, err := read(ctx)
	if err != nil || first.ActionStatus != "not_focused" {
		return first, err
	}
	wait, cancel := context.WithTimeoutCause(ctx, 3*time.Second, errFixtureFocus)
	defer cancel()
	for {
		select {
		case <-wait.Done():
			return windowsSnapshot{}, context.Cause(wait)
		case <-time.After(100 * time.Millisecond):
		}
		next, err := read(wait)
		if cause := context.Cause(wait); cause != nil {
			return windowsSnapshot{}, cause
		}
		if err != nil || next.ActionStatus != "not_focused" {
			return next, err
		}
	}
}

func TestWindowsFixtureFocus(t *testing.T) {
	t.Run("other outcomes are not retried", func(t *testing.T) {
		failure := errors.New("observer failed")
		for _, want := range []error{nil, failure} {
			calls := 0
			got, err := readFocusedFixture(t.Context(), func(context.Context) (windowsSnapshot, error) {
				calls++
				return windowsSnapshot{ActionStatus: "tree_changed"}, want
			})
			if err != want || calls != 1 || got.ActionStatus != "tree_changed" {
				t.Fatalf("unexpected result after %d calls: %+v, %v", calls, got, err)
			}
		}
	})
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		read := func(context.Context) (windowsSnapshot, error) {
			calls++
			if calls < 3 {
				return windowsSnapshot{ActionStatus: "not_focused"}, nil
			}
			return windowsSnapshot{Focused: true, ActionStatus: "ready", SnapshotID: "fresh"}, nil
		}
		got, err := readFocusedFixture(t.Context(), read)
		if err != nil || got.SnapshotID != "fresh" || calls != 3 || time.Since(start) != 200*time.Millisecond {
			t.Fatalf("unexpected recovery after %d calls: %+v, %v", calls, got, err)
		}
	})
	for _, tt := range []struct {
		name              string
		deadline, elapsed time.Duration
		block             bool
		want              error
	}{
		{"persistent loss", time.Minute, 3 * time.Second, false, errFixtureFocus},
		{"blocked observer", time.Minute, 3 * time.Second, true, errFixtureFocus},
		{"caller timeout", 250 * time.Millisecond, 250 * time.Millisecond, true, context.DeadlineExceeded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), tt.deadline)
				defer cancel()
				start := time.Now()
				got, err := readFocusedFixture(ctx, func(ctx context.Context) (windowsSnapshot, error) {
					if !tt.block || time.Since(start) == 0 {
						return windowsSnapshot{ActionStatus: "not_focused"}, nil
					}
					<-ctx.Done()
					return windowsSnapshot{Focused: true, SnapshotID: "too late"}, nil
				})
				if !errors.Is(err, tt.want) || got.SnapshotID != "" || time.Since(start) != tt.elapsed {
					t.Fatalf("expected bounded focus wait, got %v after %v", err, time.Since(start))
				}
			})
		})
	}
}
