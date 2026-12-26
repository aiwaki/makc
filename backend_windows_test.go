//go:build windows

package makc

import (
	"errors"
	"math"
	"testing"
)

func TestWindowsTranslationFailureBeforeSend(t *testing.T) {
	b := new(winBackend)
	events := []MouseEvent{MouseMoveEvent(Rel(1, 2)), {Kind: 255}}
	_, keyboardErr := keyboardEventInputs([]KeyboardEvent{KeyDownEvent(KeyA), KeyUpEvent(KeyUnknown)}, 0)
	for _, err := range []error{keyboardErr, b.injectMouseEvents(events), b.sendInputMouseEvents(events)} {
		var failure *batchError
		if !errors.As(err, &failure) || failure.confirmed != 0 || failure.rejectedAt != 1 || failure.uncertain {
			t.Fatalf("unexpected translation result: %+v", err)
		}
	}
}

func TestAbsoluteMouseCoordinateBounds(t *testing.T) {
	for _, tt := range []struct {
		pos  int
		want int32
	}{
		{math.MinInt, 0}, {-1920, 0}, {-1919, 18}, {1919, 65535}, {math.MaxInt, 65535},
	} {
		if got := absoluteMouseCoordinate(tt.pos, -1920, 3840); got != tt.want {
			t.Errorf("coordinate %d = %d, want %d", tt.pos, got, tt.want)
		}
	}
}

func TestWinHookRoutesFollowInstallingThread(t *testing.T) {
	const mouseThread, keyboardThread = uint32(111), uint32(222)
	first, second := &winBackend{}, &winBackend{}
	var mouseEvents, keyEvents int
	winHookRoutes.Store(mouseThread, winHookRoute{first, func(event InputEvent) { mouseEvents++ }})
	winHookRoutes.Store(keyboardThread, winHookRoute{second, func(event InputEvent) { keyEvents++ }})
	t.Cleanup(func() {
		winHookRoutes.Delete(mouseThread)
		winHookRoutes.Delete(keyboardThread)
	})
	dispatchWinMouseHook(mouseThread, wmMouseMove, &msllHookStruct{})
	dispatchWinKeyboardHook(keyboardThread, wmKeyDown, &kbdllHookStruct{VKCode: 0x41})
	winHookRoutes.Delete(mouseThread)
	dispatchWinMouseHook(mouseThread, wmMouseMove, &msllHookStruct{})
	if mouseEvents != 1 || keyEvents != 1 || first.cachedCursor.Load() == nil || second.cachedCursor.Load() != nil {
		t.Fatalf("wrong hook route: mouse=%d keys=%d", mouseEvents, keyEvents)
	}
}

func TestRawMouseAbsoluteAndRelativeCoordinates(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mouse  rawMouse
		origin Point
		size   Point
		want   MouseMove
	}{
		{"primary origin", rawMouse{Flags: rawMouseMoveAbsolute}, Point{}, Point{1920, 1080}, Abs(0, 0)},
		{"virtual origin", rawMouse{Flags: rawMouseMoveAbsolute | rawMouseVirtualDesktop}, Point{-1920, -100}, Point{3840, 1080}, Abs(-1920, -100)},
		{"virtual edge", rawMouse{Flags: rawMouseMoveAbsolute | rawMouseVirtualDesktop, LastX: 65535, LastY: 65535}, Point{-1920, -100}, Point{3840, 1080}, Abs(1919, 979)},
		{"relative", rawMouse{LastX: -4, LastY: 5}, Point{}, Point{}, Rel(-4, 5)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := rawMouseEvents(InputEvent{}, tt.mouse, tt.origin, tt.size)
			if len(got) != 1 || got[0].Kind != InputEventMouseMove || got[0].Mouse.Move != tt.want {
				t.Fatalf("got %+v, want move %+v", got, tt.want)
			}
			if !tt.want.Relative && got[0].Mouse.Position != (Point{tt.want.X, tt.want.Y}) {
				t.Fatalf("wrong position %+v", got[0].Mouse.Position)
			}
		})
	}
}

func TestConfirmedKeyboardEventsWithUnicode(t *testing.T) {
	events := []KeyboardEvent{KeyDownEvent(KeyA), TextEvent("A🙂"), KeyUpEvent(KeyA)}
	for _, tt := range []struct{ sent, want int }{{0, 0}, {1, 1}, {6, 1}, {7, 2}, {8, 3}} {
		got, partial := keyboardProgress(events, tt.sent)
		if got != tt.want {
			t.Errorf("confirmed %d native events as %d, want %d", tt.sent, got, tt.want)
		}
		if partial != (tt.sent == 6) {
			t.Errorf("incorrect partial Unicode flag for %d native events", tt.sent)
		}
	}
}

func TestRawRegistrationsPreserveOtherDeviceClassesAndOwners(t *testing.T) {
	mouse := rawInputDevice{UsagePage: hidUsagePageGeneric, Usage: hidUsageMouse, HwndTarget: 1}
	keyboard := rawInputDevice{UsagePage: hidUsagePageGeneric, Usage: hidUsageKeyboard, HwndTarget: 2}
	replacement := mouse
	replacement.HwndTarget = 3
	if !rawRegistrationConflict(replacement, []rawInputDevice{mouse}) ||
		rawRegistrationConflict(keyboard, []rawInputDevice{mouse}) {
		t.Fatal("Raw Input ownership should be exclusive per device class")
	}
	deleteList := ownedRawRegistrations([]rawInputDevice{mouse, keyboard}, []rawInputDevice{replacement, keyboard})
	if len(deleteList) != 1 || deleteList[0].Usage != hidUsageKeyboard ||
		deleteList[0].Flags != ridevRemove || deleteList[0].HwndTarget != 0 {
		t.Fatalf("unexpected registrations to remove: %+v", deleteList)
	}
}
