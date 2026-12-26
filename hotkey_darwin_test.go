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
