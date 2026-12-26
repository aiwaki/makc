//go:build linux

package makc

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
	"unsafe"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

func TestOpenContextCancelsPortalAuthentication(t *testing.T) {
	address := &net.UnixAddr{Name: filepath.Join(t.TempDir(), "bus"), Net: "unix"}
	server, err := net.ListenUnix("unix", address)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+dbus.EscapeBusAddressValue(address.Name))
	if err := server.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		c, err := OpenContext(ctx, WithMouseXDGPortal(), WithKeyboardXDGPortal())
		if c != nil {
			_ = c.Close()
		}
		done <- err
	}()
	peer, err := server.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	input := bufio.NewReader(peer)
	if _, err := input.ReadString('\n'); err != nil {
		t.Fatalf("waiting for D-Bus authentication to start: %v", err)
	}
	// This local test peer deliberately never answers the authentication request.
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("OpenContext returned %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OpenContext remained blocked in authentication after cancellation")
	}
	if _, err := input.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("D-Bus authentication socket was not closed: %v", err)
	}
}

func TestPortalCanceledReplyReleasesPairedDown(t *testing.T) {
	for _, tt := range []struct {
		name, method string
		run          func(*Client, context.Context) error
	}{
		{"key", "NotifyKeyboardKeycode", func(c *Client, ctx context.Context) error {
			return c.Keyboard.Tap(ctx, KeyA)
		}},
		{"scan code", "NotifyKeyboardKeycode", func(c *Client, ctx context.Context) error {
			return c.Keyboard.ScanTap(ctx, 30, false)
		}},
		{"mouse", "NotifyPointerButton", func(c *Client, ctx context.Context) error {
			return c.Mouse.Click(ctx, ButtonLeft)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var states []uint32
			b := testLinuxPortal(func(callCtx context.Context, method string, args ...any) error {
				if method != tt.method || len(args) != 4 {
					t.Fatalf("unexpected portal call: %s %v", method, args)
				}
				state := args[3].(uint32)
				states = append(states, state)
				if state == portalKeyStateDown {
					cancel() // Down arrived, but the reply has not.
					return callCtx.Err()
				}
				if callCtx.Err() != nil {
					t.Fatal("cleanup used the canceled context")
				}
				return nil
			})
			err := tt.run(managedTestClient(b), ctx)
			if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(states, []uint32{portalKeyStateDown, portalKeyStateUp}) {
				t.Fatalf("states = %v, error = %v", states, err)
			}
		})
	}
}

func TestPortalDoesNotReleaseManualOrRejectedDown(t *testing.T) {
	for _, manual := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		rejected := errors.New("portal rejected button")
		var calls int
		b := testLinuxPortal(func(ctx context.Context, _ string, _ ...any) error {
			calls++
			if manual {
				cancel()
				return ctx.Err()
			}
			return rejected
		})
		c := managedTestClient(b)
		if manual {
			if err := c.Mouse.Press(ctx, ButtonLeft); !errors.Is(err, context.Canceled) {
				t.Fatalf("Press returned %v", err)
			}
		} else if err := c.Mouse.Click(ctx, ButtonLeft); !errors.Is(err, rejected) {
			t.Fatalf("Click returned %v", err)
		}
		if calls != 1 {
			t.Fatalf("manual=%v: got %d calls, want only Down", manual, calls)
		}
	}
}

func testLinuxPortal(call func(context.Context, string, ...any) error) *linuxBackend {
	return &linuxBackend{
		mouseInjection: MouseInjectionXDGPortal, keyboardInjection: KeyboardInjectionXDGPortal,
		portal: &portalInjector{hasPointer: true, hasKeyboard: true, callNotify: call},
	}
}

type testPortalRemoteDesktop struct {
	states    chan uint32
	replyDown chan struct{}
}

func (p *testPortalRemoteDesktop) NotifyPointerButton(_ dbus.ObjectPath, _ map[string]dbus.Variant, _ int32, state uint32) *dbus.Error {
	p.states <- state
	if state == portalKeyStateDown {
		<-p.replyDown
	}
	return nil
}

func TestPortalCanceledReplyDBusIntegration(t *testing.T) {
	if os.Getenv("MAKC_TEST_PORTAL_BUS") != "1" {
		t.Skip("requires an isolated session bus from dbus-run-session")
	}
	server, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if owner, err := server.RequestName(portalDestination, dbus.NameFlagDoNotQueue); err != nil || owner != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("test must own its isolated portal bus name: %v, %v", owner, err)
	}
	remote := &testPortalRemoteDesktop{states: make(chan uint32, 2), replyDown: make(chan struct{})}
	defer close(remote.replyDown)
	if err := server.Export(remote, portalObjectPath, portalRemoteDesktop); err != nil {
		t.Fatal(err)
	}
	startup, endStartup := context.WithCancel(context.Background())
	client, err := connectPortalSessionBus(startup)
	endStartup()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	b := testLinuxPortal(bindPortalNotify(client))
	b.portal.sessionPath = "/org/freedesktop/portal/desktop/session/test/hold"
	c := managedTestClient(b)

	timeout, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Mouse.Click(ctx, ButtonLeft) }()
	waitFor := func(want uint32) {
		t.Helper()
		select {
		case state := <-remote.states:
			if state != want {
				t.Fatalf("portal received %d, want %d", state, want)
			}
		case <-timeout.Done():
			t.Fatalf("portal did not receive state %d: %v", want, timeout.Err())
		}
	}
	waitFor(portalKeyStateDown)
	cancel()
	waitFor(portalKeyStateUp)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Click returned %v, want context.Canceled", err)
		}
	case <-timeout.Done():
		t.Fatal("Click did not finish after releasing the button")
	}
}

func TestEvdevStateCacheRefreshesAfterDisconnect(t *testing.T) {
	var cache linuxEvdevStateCache
	now := time.Now()
	ctx := context.Background()
	disconnected := false
	opens := 0
	open := func(ListenMask) ([]*linuxEvdevDevice, error) {
		opens++
		return []*linuxEvdevDevice{{fd: -1}}, nil
	}
	read := func(int, uint16) (bool, error) {
		if disconnected && opens == 1 {
			return false, unix.ENODEV
		}
		return opens > 1, nil
	}
	query := func(at time.Time, want State, wantErr error) {
		t.Helper()
		if state, err := cache.keyState(ctx, 30, at, open, read); state != want || !errors.Is(err, wantErr) {
			t.Fatalf("keyState() = %v, %v; want %v, %v", state, err, want, wantErr)
		}
	}
	query(now, Up, nil)
	disconnected = true
	query(now.Add(time.Millisecond), Up, ErrUnsupported)
	query(now.Add(2*time.Millisecond), Up, ErrUnsupported)
	query(now.Add(linuxEvdevRefreshInterval), Down, nil)
	if opens != 2 {
		t.Fatalf("opened evdev %d times, want 2", opens)
	}
}

func TestUInputScanTapRejectsUnregisteredKeys(t *testing.T) {
	b := &linuxBackend{device: &uinputDevice{fd: -1}}
	c := managedTestClient(b)
	for _, code := range []uint16{linuxKeyMax, linuxKeyMax + 1} {
		if err := c.Keyboard.ScanTap(context.Background(), code, false); !errors.Is(err, ErrUnsupported) {
			t.Errorf("ScanTap(%d) returned %v, want ErrUnsupported", code, err)
		}
	}
}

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

func TestLinuxHotkeyRequiresAdvertisedCodes(t *testing.T) {
	for _, tt := range []struct {
		name  string
		keys  []Key
		codes []uint16
		want  bool
	}{
		{"mouse", []Key{KeyEscape}, []uint16{0x110, 0x111}, false},
		{"other", []Key{KeyEscape}, []uint16{30}, false},
		{"keyboard", []Key{KeyEscape}, []uint16{1}, true},
		{makcUInputName, []Key{KeyEscape}, []uint16{1}, false},
		{"ioctl error", []Key{KeyEscape}, nil, false},
		{"no modifier", []Key{KeyControl, KeyEscape}, []uint16{1}, false},
		{"right", []Key{KeyControl, KeyEscape}, []uint16{1, 97}, true},
		{"wrong side", []Key{KeyLeftControl, KeyEscape}, []uint16{1, 97}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chord, err := newChord(tt.keys)
			if err != nil {
				t.Fatal(err)
			}
			fd, err := unix.Open("/dev/null", unix.O_RDONLY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			dev := &linuxEvdevDevice{fd: fd, name: tt.name}
			list := []*linuxEvdevDevice{dev}
			defer closeLinuxEvdevDevices(list)
			got, err := selectChordDevices(list, chord, func(actual int) ([linuxKeyBitsLen]byte, error) {
				if actual != fd {
					t.Fatal("wrong descriptor")
				}
				var bits [linuxKeyBitsLen]byte
				if tt.codes == nil {
					return bits, unix.EACCES
				}
				for _, code := range tt.codes {
					bits[code/8] |= 1 << (code % 8)
				}
				return bits, nil
			})
			if tt.want {
				if err != nil || len(got) != 1 || got[0] != dev || dev.fd != fd {
					t.Fatalf("selection: %v, %v", got, err)
				}
			} else if !errors.Is(err, ErrUnsupported) || len(got) != 0 || dev.fd != -1 {
				t.Fatalf("rejected device: %v, %v, fd=%d", got, err, dev.fd)
			}
		})
	}
}

func TestLinuxHotkeyChecksEveryTriggerBeforeRegistration(t *testing.T) {
	devices := []*linuxEvdevDevice{{fd: 3}, {fd: 4}}
	for _, tt := range []struct {
		held bool
		err  error
	}{{true, nil}, {false, unix.EIO}, {false, nil}} {
		calls := 0
		err := checkIdleTrigger(devices, KeyEscape, func(fd int, code uint16) (bool, error) {
			calls++
			if code != 1 {
				t.Fatalf("unexpected key code %d", code)
			}
			if fd == 4 {
				return tt.held, tt.err
			}
			return false, nil
		})
		if calls != 2 || (err != nil) != (tt.held || tt.err != nil) || (tt.err != nil && !errors.Is(err, tt.err)) {
			t.Fatalf("check %+v: %d reads, err %v", tt, calls, err)
		}
	}
}

func TestLinuxHotkeyLostOnParticipatingDisconnect(t *testing.T) {
	// A second, still-open descriptor must not keep the guard armed.
	devices := make([]*linuxEvdevDevice, 2)
	defer closeLinuxEvdevDevices(devices)
	for i := range devices {
		var fds [2]int
		if err := unix.Pipe2(fds[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
			t.Fatal(err)
		}
		devices[i] = &linuxEvdevDevice{fd: fds[0], chord: true}
		if i == 0 {
			unix.Close(fds[1])
		} else {
			defer unix.Close(fds[1])
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	events := make(chan InputEvent)
	runLinuxEvdevListener(ctx, ListenOptions{Mask: ListenKeyboard}, newListenerStats(), devices, events, done)
	if err := <-done; !errors.Is(err, ErrHotkeyLost) || devices[0].fd != -1 || devices[1].fd != -1 {
		t.Fatalf("loss %v: %v", err, devices)
	}
}

func TestLinuxHotkeyDoesNotStartOnAutorepeat(t *testing.T) {
	out := make(chan InputEvent, 2)
	press := linuxInputEvent{Type: linuxEvKey, Code: 1, Value: 2}
	for _, guard := range []bool{true, false} {
		linuxEvdevEvent(&linuxEvdevDevice{chord: guard}, press, ListenOptions{Mask: ListenKeyboard}, newListenerStats(), out)
		if guard && len(out) != 0 {
			t.Fatal("repeat reached chord")
		}
	}
	if len(out) != 1 {
		t.Fatal("ordinary listener lost repeat")
	}
}

func TestDisplaysUseSelectedPortalOnly(t *testing.T) {
	b := &linuxBackend{
		portal:         &portalInjector{hasPointer: true},
		x11:            &linuxX11Display{}, // must not fall through to X11
		mouseInjection: MouseInjectionXDGPortal,
	}
	c := managedTestClient(b)
	ctx := context.Background()
	if _, err := c.Mouse.Displays(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	b.portal.monitor = &portalMonitor{id: 7}
	if _, err := c.Mouse.Displays(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	size := Point{1440, 900}
	b.portal.monitor.size = size
	list, err := c.Mouse.Displays(ctx)
	if err != nil || len(list) != 1 || list[0] != (Display{Size: size, Primary: true}) {
		t.Fatalf("displays = %v, %v", list, err)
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
