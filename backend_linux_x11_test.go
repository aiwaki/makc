//go:build linux

package makc

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLinuxX11SerializesClientsAndCancelsWait(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	first := &linuxX11Display{display: 1, api: &linuxX11API{
		xQueryPointer: func(uintptr, uintptr, *uintptr, *uintptr, *int32, *int32, *int32, *int32, *uint32) int32 {
			close(entered)
			<-release
			return 1
		},
	}}
	firstDone := make(chan error, 1)
	go func() {
		_, err := first.cursorPos(context.Background())
		firstDone <- err
	}()
	defer func() {
		close(release)
		if err := <-firstDone; err != nil {
			t.Errorf("first X11 call failed: %v", err)
		}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first client did not enter X11")
	}

	calls := 0
	size := func(uintptr, int32) int32 { calls++; return 100 }
	second := &linuxX11Display{display: 2, api: &linuxX11API{xDisplayWidth: size, xDisplayHeight: size}}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := second.screenSize(ctx); !errors.Is(err, context.DeadlineExceeded) || calls != 0 {
		t.Fatalf("second client made %d native calls and returned %v while the first was in X11", calls, err)
	}
}
