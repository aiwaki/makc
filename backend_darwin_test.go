//go:build darwin

package makc

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/ebitengine/purego"
)

func TestDarwinSharedTapDispatchesBothScrollAxes(t *testing.T) {
	api, err := newDarwinAPI()
	if err != nil {
		t.Fatal(err)
	}
	listen, err := getDarwinListenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var invoke func(uintptr, uint32, uintptr, uintptr) uintptr
	purego.RegisterFunc(&invoke, darwinTapCallback())
	var got []InputEvent
	ref := registerDarwinTap(&tapDispatcher{api: listen, emit: func(e InputEvent) { got = append(got, e) }})
	t.Cleanup(func() { darwinTapRoutes.Delete(ref) })
	for _, vertical := range []int32{0, 2} {
		got = nil
		event := api.cgEventCreateScrollWheelEvent(0, cgScrollEventUnitLine, 2, vertical, -1, 0)
		if event == 0 {
			t.Fatal("CGEventCreateScrollWheelEvent2 returned 0")
		}
		if delta := listen.cgEventGetIntegerValueField(event, cgScrollWheelEventDeltaAxis2); delta != -1 {
			api.cfRelease(event)
			t.Fatalf("native event horizontal delta = %d, want -1", delta)
		}
		returned := invoke(0, cgEventScrollWheel, event, ref)
		api.cfRelease(event)
		if returned != event {
			t.Fatalf("tap returned %v, want unmodified event %v", returned, event)
		}
		if vertical != 0 {
			if len(got) != 2 || got[0].Kind != InputEventMouseWheel || got[0].Mouse.Delta != int(vertical)*WheelDelta {
				t.Fatalf("unexpected diagonal scroll: %+v", got)
			}
			got = got[1:]
		}
		if len(got) != 1 || got[0].Kind != InputEventMouseHWheel || got[0].Mouse.Delta != -WheelDelta {
			t.Fatalf("unexpected horizontal scroll: %+v", got)
		}
	}
	darwinTapRoutes.Delete(ref)
	if result := invoke(0, cgEventScrollWheel, 123, ref); result != 123 || len(got) != 1 {
		t.Fatal("detached tap still dispatches events")
	}
}

func TestDarwinCancelTapIntegration(t *testing.T) {
	if os.Getenv("MAKC_TEST_DARWIN_INPUT") != "1" {
		t.Skip("requires an interactive desktop with Accessibility and Input Monitoring")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	c, err := OpenContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if down, err := c.Keyboard.Down(ctx, KeyLeftShift); err != nil || down {
		t.Fatalf("left Shift must start released, got down=%t, err=%v", down, err)
	}
	listener, err := c.Listen(ctx, ListenOptions{Mask: ListenKeyboard, IncludeInjected: true})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	tapCtx, stopTap := context.WithCancel(ctx)
	defer stopTap()
	done := make(chan error, 1)
	go func() { done <- c.Keyboard.TapWithHold(tapCtx, KeyLeftShift, 2*time.Second) }()

	waitFor := func(state State, earlyResult <-chan error) {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for Shift %s, listener stats: %+v", state, listener.Stats())
			case err := <-earlyResult:
				t.Fatalf("TapWithHold ended before Shift %s: %v (listener stats: %+v)", state, err, listener.Stats())
			case event, ok := <-listener.Events:
				if !ok {
					t.Fatalf("listener stopped: %v", listener.Wait())
				}
				if event.Kind == InputEventKey && event.Keyboard.ScanCode == 0x38 {
					t.Logf("Shift event: state=%s own=%t key=%s", event.Keyboard.State, event.Own, event.Keyboard.Key)
				}
				if event.Own && event.Kind == InputEventKey &&
					event.Keyboard.Key == KeyLeftShift && event.Keyboard.State == state {
					return
				}
			}
		}
	}
	waitFor(Down, done)
	stopTap()
	waitFor(Up, nil)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("TapWithHold returned %v", err)
	}
}

func TestDarwinReportsSidedModifiers(t *testing.T) {
	for scan, want := range map[uint16]Key{0x38: KeyLeftShift, 0x3A: KeyLeftAlt, 0x3B: KeyLeftControl} {
		if got := darwinKeyFromScanCode(scan); got != want {
			t.Errorf("scan %#x -> %v, want %v", scan, got, want)
		}
	}
}

func TestDarwinAPIEventCreation(t *testing.T) {
	api, err := newDarwinAPI()
	if err != nil {
		t.Fatal(err)
	}

	event := api.cgEventCreate(0)
	if event == 0 {
		t.Fatal("CGEventCreate returned 0")
	}
	_ = api.cgEventGetLocation(event)
	api.cfRelease(event)

	event = api.cgEventCreateMouseEvent(0, cgEventMouseMoved, cgPoint{X: 1, Y: 1}, cgMouseButtonLeft)
	if event == 0 {
		t.Fatal("CGEventCreateMouseEvent returned 0")
	}
	api.cgEventSetIntegerValueField(event, cgMouseEventDeltaX, 1)
	api.cgEventSetIntegerValueField(event, cgMouseEventDeltaY, 1)
	api.cfRelease(event)

	source := api.cgEventSourceCreate(cgEventSourceStateHIDSystem)
	if source == 0 {
		t.Fatal("CGEventSourceCreate returned 0")
	}

	event = api.cgEventCreateScrollWheelEvent(source, cgScrollEventUnitLine, 2, 1, 0, 0)
	if event == 0 {
		t.Fatal("CGEventCreateScrollWheelEvent returned 0")
	}
	api.cfRelease(event)

	event = api.cgEventCreateKeyboardEvent(source, 0, true)
	if event == 0 {
		t.Fatal("CGEventCreateKeyboardEvent returned 0")
	}
	units := []uint16{'a'}
	api.cgEventKeyboardSetUnicodeString(event, uintptr(len(units)), &units[0])
	api.cfRelease(event)
	api.cfRelease(source)
}

func TestDarwinKeyCode(t *testing.T) {
	tests := map[Key]uint16{
		KeyA:            0x00,
		KeyEnter:        0x24,
		KeyLeftControl:  0x3B,
		KeyRightControl: 0x3E,
		KeyF1:           0x7A,
		KeyLeft:         0x7B,
	}
	for key, want := range tests {
		got, err := darwinKeyCode(key)
		if err != nil {
			t.Fatalf("darwinKeyCode(%s) error = %v", key, err)
		}
		if got != want {
			t.Fatalf("darwinKeyCode(%s) = 0x%X, want 0x%X", key, got, want)
		}
	}
}

func TestDarwinMouseButton(t *testing.T) {
	tests := map[MouseButton]uint32{
		ButtonLeft:   cgMouseButtonLeft,
		ButtonRight:  cgMouseButtonRight,
		ButtonMiddle: cgMouseButtonCenter,
		ButtonX1:     3,
		ButtonX2:     4,
	}
	for button, want := range tests {
		got, err := darwinMouseButton(button)
		if err != nil {
			t.Fatalf("darwinMouseButton(%s) error = %v", button, err)
		}
		if got != want {
			t.Fatalf("darwinMouseButton(%s) = %d, want %d", button, got, want)
		}
	}
}

func TestDarwinWheelClicks(t *testing.T) {
	tests := map[int]int32{
		0:              0,
		1:              1,
		WheelDelta:     1,
		-WheelDelta:    -1,
		2 * WheelDelta: 2,
	}
	for delta, want := range tests {
		if got := darwinWheelClicks(delta); got != want {
			t.Fatalf("darwinWheelClicks(%d) = %d, want %d", delta, got, want)
		}
	}
}
