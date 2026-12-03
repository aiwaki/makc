//go:build windows

package makc

import (
	"math"
	"testing"
)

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

func TestConfirmedKeyboardEventsWithUnicode(t *testing.T) {
	events := []KeyboardEvent{KeyDownEvent(KeyA), TextEvent("A🙂"), KeyUpEvent(KeyA)}
	for _, tt := range []struct{ sent, want int }{{0, 0}, {1, 1}, {6, 1}, {7, 2}, {8, 3}} {
		if got := confirmedKeyboardEvents(events, tt.sent); got != tt.want {
			t.Errorf("confirmed %d native events as %d, want %d", tt.sent, got, tt.want)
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
