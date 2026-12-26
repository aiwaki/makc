package makc

import (
	"context"
	"errors"
	"testing"
)

func TestEmergencyStopRejectsUnmappedDarwinTrigger(t *testing.T) {
	c := newClient(&darwinBackend{})
	defer c.Close()
	ctx, stop, err := c.WithEmergencyStop(context.Background(), KeyApps)
	if !errors.Is(err, ErrUnsupported) || ctx != nil || stop != nil {
		t.Fatalf("unexpected guard: %v, %v", ctx, err)
	}
}

func TestDarwinTapInterruptionDisarmsHotkey(t *testing.T) {
	for _, event := range []uint32{cgEventTapDisabledByTimeout, cgEventTapDisabledByUserInput} {
		stats := newListenerStats()
		l := &Listener{stats: stats}
		enabled := false
		d := &tapDispatcher{stats: stats, api: &darwinListenAPI{cgEventTapEnable: func(_ uintptr, on bool) {
			enabled = on
			if !chordLost(l) {
				t.Fatal("gap not recorded before re-enable")
			}
		}}}
		ref := registerDarwinTap(d)
		dispatchDarwinTap(0, event, 0, ref)
		darwinTapRoutes.Delete(ref)
		if !enabled || !chordLost(l) || l.Stats().Dropped != 0 || l.Overruns() != 0 {
			t.Fatal("tap interruption lost")
		}
	}
}
