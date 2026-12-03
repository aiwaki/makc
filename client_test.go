package makc

import (
	"context"
	"errors"
	"testing"
)

func TestZeroValueClientClose(t *testing.T) {
	var client Client
	if err := client.Close(); err != nil {
		t.Fatalf("Close() error = %v, want nil", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("second Close() error = %v, want nil", err)
	}
}

func TestOpenContextAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, err := OpenContext(ctx)
	if c != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenContext returned %v, %v", c, err)
	}
}

func TestOpenRejectsAbsolutePortalOptionWithoutPortalMouse(t *testing.T) {
	c, err := Open(WithPortalAbsolutePointer())
	if c != nil || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Open returned %v, %v", c, err)
	}
}
