//go:build linux

package makc

import (
	"context"
	"errors"
	"os"
	"testing"
	"unsafe"

	"github.com/godbus/dbus/v5"
)

func TestPortalAbsoluteMonitor(t *testing.T) {
	stream := []any{uint32(42), map[string]dbus.Variant{
		"source_type": dbus.MakeVariant(uint32(1)),
		"size":        dbus.MakeVariant([]any{int32(1440), int32(900)}),
	}}
	tests := []struct {
		name    string
		streams [][]any
		granted uint32
		wantErr bool
	}{
		{"selected monitor", [][]any{stream}, portalDevicePointer, false},
		{"missing monitor", nil, portalDevicePointer, true},
		{"missing pointer", [][]any{stream}, portalDeviceKeyboard, true},
		{"invalid stream", [][]any{{uint32(0), map[string]dbus.Variant{}}}, portalDevicePointer, true},
		{"multiple monitors", [][]any{stream, stream}, portalDevicePointer, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := portalResponse{results: map[string]dbus.Variant{"devices": dbus.MakeVariant(tt.granted)}}
			if tt.streams != nil {
				response.results["streams"] = dbus.MakeVariantWithSignature(tt.streams, dbus.ParseSignatureMust("a(ua{sv})"))
			}
			var p portalInjector
			err := p.applyStartResponse(response, portalDevicePointer, true)
			if tt.wantErr {
				if err == nil || p.monitor != nil {
					t.Fatalf("invalid response returned monitor %+v and error %v", p.monitor, err)
				}
				return
			}
			if err != nil || p.monitor == nil || p.monitor.id != 42 || p.monitor.size != (Point{X: 1440, Y: 900}) {
				t.Fatalf("monitor = %+v, error = %v", p.monitor, err)
			}
		})
	}
	var p portalInjector
	if err := p.applyStartResponse(portalResponse{code: 1}, portalDevicePointer, true); err == nil {
		t.Fatal("canceled portal request unexpectedly succeeded")
	}
	if err := p.pointerMotionAbsolute(context.Background(), 1, 1); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("no monitor: got %v, want ErrUnsupported", err)
	}
}

func TestLinuxCapabilitiesUseSelectedBackends(t *testing.T) {
	b := &linuxBackend{
		device:            &uinputDevice{},
		portal:            &portalInjector{hasPointer: true, monitor: &portalMonitor{id: 7}},
		x11:               &linuxX11Display{},
		mouseInjection:    MouseInjectionXDGPortal,
		keyboardInjection: KeyboardInjectionUInput,
	}
	caps, err := managedTestClient(b).Capabilities(context.Background())
	if err != nil || !caps.RelativeMove || !caps.AbsoluteMove || !caps.KeyInput ||
		caps.ScreenSize || caps.CursorPosition || caps.UnicodeText {
		t.Fatalf("Capabilities = %+v, %v", caps, err)
	}
}

func TestEvdevResynchronizesAfterOverrun(t *testing.T) {
	device := &linuxEvdevDevice{fd: 42, relX: 3}
	stats := newListenerStats()
	out := make(chan InputEvent, 4)
	opts := ListenOptions{Mask: ListenAll}
	const keyA = 30
	device.keys[keyA/8] = 1 << (keyA % 8)
	readCount := 0
	readKeys := func(fd int) ([linuxKeyBitsLen]byte, error) {
		readCount++
		if fd != device.fd {
			t.Fatalf("queried fd %d, want %d", fd, device.fd)
		}
		return [linuxKeyBitsLen]byte{}, nil
	}
	for _, event := range []linuxInputEvent{
		{Type: linuxEvSyn, Code: linuxSynDropped},
		{Type: linuxEvRel, Code: linuxRelX, Value: 15},
		{Type: linuxEvSyn, Code: linuxSynReport},
		{Type: linuxEvSyn, Code: linuxSynReport},
	} {
		if err := processEvdevEvent(device, event, opts, stats, out, readKeys); err != nil {
			t.Fatal(err)
		}
	}
	if readCount != 1 || len(out) != 1 || stats.overruns.Load() != 1 || stats.dropped.Load() != 0 {
		t.Fatalf("reads=%d events=%d overruns=%d drops=%d", readCount, len(out), stats.overruns.Load(), stats.dropped.Load())
	}
	if event := <-out; event.Kind != InputEventKey || event.Keyboard.Key != KeyA || event.Keyboard.State != Up {
		t.Fatalf("resync event = %+v", event)
	}
}

func TestLinuxBackendStrings(t *testing.T) {
	if got := MouseInjectionUInput.String(); got != "uinput" {
		t.Fatalf("MouseInjectionUInput.String() = %q, want uinput", got)
	}
	if got := KeyboardInjectionUInput.String(); got != "uinput" {
		t.Fatalf("KeyboardInjectionUInput.String() = %q, want uinput", got)
	}
}

func TestLinuxMouseButton(t *testing.T) {
	tests := map[MouseButton]uint16{
		ButtonLeft:   linuxBtnLeft,
		ButtonRight:  linuxBtnRight,
		ButtonMiddle: linuxBtnMiddle,
		ButtonX1:     linuxBtnSide,
		ButtonX2:     linuxBtnExtra,
	}
	for button, want := range tests {
		got, err := linuxMouseButton(button)
		if err != nil {
			t.Fatalf("linuxMouseButton(%s) error = %v", button, err)
		}
		if got != want {
			t.Fatalf("linuxMouseButton(%s) = %d, want %d", button, got, want)
		}
	}
}

func TestLinuxKeyCode(t *testing.T) {
	tests := map[Key]uint16{
		KeyA:            30,
		KeyEnter:        28,
		KeyLeftControl:  29,
		KeyRightControl: 97,
		KeyRightAlt:     100,
		KeyF12:          88,
		KeyLeft:         105,
	}
	for key, want := range tests {
		got, err := linuxKeyCode(key)
		if err != nil {
			t.Fatalf("linuxKeyCode(%s) error = %v", key, err)
		}
		if got != want {
			t.Fatalf("linuxKeyCode(%s) = %d, want %d", key, got, want)
		}
	}
}

func TestLinuxKeyFromCode(t *testing.T) {
	tests := map[uint16]Key{
		30:  KeyA,
		42:  KeyLeftShift,
		54:  KeyRightShift,
		97:  KeyRightControl,
		100: KeyRightAlt,
		105: KeyLeft,
	}
	for code, want := range tests {
		got, ok := linuxKeyFromCode(code)
		if !ok {
			t.Fatalf("linuxKeyFromCode(%d) ok = false", code)
		}
		if got != want {
			t.Fatalf("linuxKeyFromCode(%d) = %s, want %s", code, got, want)
		}
	}
}

func TestLinuxMouseButtonFromCode(t *testing.T) {
	tests := map[uint16]MouseButton{
		linuxBtnLeft:   ButtonLeft,
		linuxBtnRight:  ButtonRight,
		linuxBtnMiddle: ButtonMiddle,
		linuxBtnSide:   ButtonX1,
		linuxBtnExtra:  ButtonX2,
	}
	for code, want := range tests {
		got, ok := linuxMouseButtonFromCode(code)
		if !ok {
			t.Fatalf("linuxMouseButtonFromCode(%d) ok = false", code)
		}
		if got != want {
			t.Fatalf("linuxMouseButtonFromCode(%d) = %s, want %s", code, got, want)
		}
	}
}

func TestLinuxBitSet(t *testing.T) {
	bits := []byte{0b0000_0010, 0b1000_0000}
	if !bitSet(bits, 1) {
		t.Fatal("bitSet(bits, 1) = false, want true")
	}
	if !bitSet(bits, 15) {
		t.Fatal("bitSet(bits, 15) = false, want true")
	}
	if bitSet(bits, 2) {
		t.Fatal("bitSet(bits, 2) = true, want false")
	}
	if bitSet(bits, 16) {
		t.Fatal("bitSet(bits, 16) = true, want false")
	}
}

func TestLinuxUInputConstants(t *testing.T) {
	if uiDevCreate != 0x5501 {
		t.Fatalf("uiDevCreate = 0x%X, want 0x5501", uiDevCreate)
	}
	if uiSetEvBit != 0x40045564 {
		t.Fatalf("uiSetEvBit = 0x%X, want 0x40045564", uiSetEvBit)
	}
	if unsafe.Sizeof(uinputUserDev{}) != 1116 {
		t.Fatalf("sizeof(uinputUserDev) = %d, want 1116", unsafe.Sizeof(uinputUserDev{}))
	}
	if evIOCGKey(96) != 0x80604518 {
		t.Fatalf("evIOCGKey(96) = 0x%X, want 0x80604518", evIOCGKey(96))
	}
}

func TestLinuxUInputDeviceOpenIntegration(t *testing.T) {
	if os.Getenv("MAKC_TEST_UINPUT") != "1" {
		t.Skip("set MAKC_TEST_UINPUT=1 to open /dev/uinput")
	}

	device, err := newUInputDevice(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := device.Close(); err != nil {
		t.Fatal(err)
	}
}
