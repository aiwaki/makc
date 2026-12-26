//go:build windows || darwin

package makc

import (
	"context"
	"os"
	"testing"
)

func TestDisplayNative(t *testing.T) {
	if os.Getenv("MAKC_TEST_DISPLAYS") != "1" {
		t.Skip("set MAKC_TEST_DISPLAYS=1 in a graphical session")
	}
	c, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	list, err := c.Mouse.Displays(ctx)
	if err != nil {
		t.Fatal(err)
	}
	size, err := c.Mouse.ScreenSize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !list[0].Primary || !list[0].Contains(Point{}) {
		t.Fatalf("bad primary %v", list)
	}
	t.Logf("surfaces=%+v ScreenSize=%v", list, size)
}
