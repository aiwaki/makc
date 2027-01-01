//go:build windows

package makc

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	whMouseLL    = 14
	whKeyboardLL = 13

	wmQuit  = 0x0012
	wmInput = 0x00FF

	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	wmMButtonDown = 0x0207
	wmMButtonUp   = 0x0208
	wmXButtonDown = 0x020B
	wmXButtonUp   = 0x020C
	wmMouseWheel  = 0x020A
	wmMouseHWheel = 0x020E
	wmKeyDown     = 0x0100
	wmKeyUp       = 0x0101
	wmSysKeyDown  = 0x0104
	wmSysKeyUp    = 0x0105

	llmhfInjected               = 0x00000001
	llmhfLowerIntegrityInjected = 0x00000002
	llkhfExtended               = 0x00000001
	llkhfLowerIntegrityInjected = 0x00000002
	llkhfInjected               = 0x00000010
	llkhfAltDown                = 0x00000020

	ridInput = 0x10000003

	rimInput        = 0
	rimTypeMouse    = 0
	rimTypeKeyboard = 1

	ridevRemove    = 0x00000001
	ridevInputSink = 0x00000100

	hidUsagePageGeneric = 0x01
	hidUsageMouse       = 0x02
	hidUsageKeyboard    = 0x06

	rawMouseMoveAbsolute   = 0x0001
	rawMouseVirtualDesktop = 0x0002

	rawMouseLeftButtonDown   = 0x0001
	rawMouseLeftButtonUp     = 0x0002
	rawMouseRightButtonDown  = 0x0004
	rawMouseRightButtonUp    = 0x0008
	rawMouseMiddleButtonDown = 0x0010
	rawMouseMiddleButtonUp   = 0x0020
	rawMouseButton4Down      = 0x0040
	rawMouseButton4Up        = 0x0080
	rawMouseButton5Down      = 0x0100
	rawMouseButton5Up        = 0x0200
	rawMouseWheel            = 0x0400
	rawMouseHWheel           = 0x0800

	rawKeyBreak = 0x0001
	rawKeyE0    = 0x0002
	rawKeyE1    = 0x0004
)

func (b *winBackend) listenChord(ctx context.Context, opts ListenOptions, chord chordState) (*Listener, error) {
	return listenIdleTrigger(ctx, b, opts, chord)
}

func (b *winBackend) ListenInput(ctx context.Context, opts ListenOptions) (*Listener, error) {
	opts = normalizeListenOptions(opts)
	switch opts.Backend {
	case ListenBackendAuto, ListenBackendLowLevelHook:
		return b.listenWithRunner(ctx, opts, b.runHookInputListener)
	case ListenBackendRawInput:
		return b.listenWithRunner(ctx, opts, b.runRawInputListener)
	case ListenBackendEvdev:
		return nil, unsupported("evdev listening is only available on Linux")
	default:
		return nil, unsupported("unknown listen backend")
	}
}

type winHookRoute struct {
	backend            *winBackend
	emit               func(InputEvent)
	scrubInjectedFlags bool
}

var winHookRoutes sync.Map // thread ID -> winHookRoute

var winHookCallbacks struct {
	sync.Once
	mouse, keyboard uintptr
}

// NewCallback slots last for the process. Low-level hooks invoke their
// callbacks on the installing thread, which identifies the temporary route.
func ensureWinHookCallbacks(api *winAPI) {
	winHookCallbacks.Do(func() {
		next := api.procCallNextHookEx
		winHookCallbacks.mouse = windows.NewCallback(func(nCode int32, wParam uintptr, lParam *msllHookStruct) uintptr {
			if nCode >= 0 && lParam != nil {
				dispatchWinMouseHook(windows.GetCurrentThreadId(), uint32(wParam), lParam)
			}
			r, _, _ := next.Call(0, uintptr(nCode), wParam, uintptr(unsafe.Pointer(lParam)))
			return r
		})
		winHookCallbacks.keyboard = windows.NewCallback(func(nCode int32, wParam uintptr, lParam *kbdllHookStruct) uintptr {
			if nCode >= 0 && lParam != nil {
				dispatchWinKeyboardHook(windows.GetCurrentThreadId(), uint32(wParam), lParam)
			}
			r, _, _ := next.Call(0, uintptr(nCode), wParam, uintptr(unsafe.Pointer(lParam)))
			return r
		})
	})
}

func dispatchWinMouseHook(threadID, message uint32, hook *msllHookStruct) {
	if hook == nil {
		return
	}
	if value, ok := winHookRoutes.Load(threadID); ok {
		route := value.(winHookRoute)
		route.backend.cachedCursor.Store(&Point{X: int(hook.Pt.X), Y: int(hook.Pt.Y)})
		event, ok := mouseHookEvent(message, hook)
		if route.scrubInjectedFlags {
			hook.Flags &^= llmhfInjected | llmhfLowerIntegrityInjected
		}
		if ok {
			route.emit(event)
		}
	}
}

func dispatchWinKeyboardHook(threadID, message uint32, hook *kbdllHookStruct) {
	if hook == nil {
		return
	}
	if value, ok := winHookRoutes.Load(threadID); ok {
		route := value.(winHookRoute)
		event, ok := keyboardHookEvent(message, hook)
		if route.scrubInjectedFlags {
			hook.Flags &^= llkhfInjected | llkhfLowerIntegrityInjected
		}
		if ok {
			route.emit(event)
		}
	}
}

type inputListenerRunner func(context.Context, ListenOptions, *listenerStats, chan<- InputEvent, chan<- error, chan<- error)

func (b *winBackend) listenWithRunner(ctx context.Context, opts ListenOptions, runner inputListenerRunner) (*Listener, error) {
	ctx, cancel := context.WithCancel(ctx)

	events := make(chan InputEvent, opts.Buffer)
	ready := make(chan error, 1)
	stats := newListenerStats()

	done := startListenerJob(func(result chan<- error) {
		runner(ctx, opts, stats, events, ready, result)
	})

	select {
	case err := <-ready:
		if err != nil {
			cancel()
			<-done
			return nil, err
		}
		return newListener(events, done, cancel, stats), nil
	case <-ctx.Done():
		cancel()
		<-done
		return nil, ctx.Err()
	}
}

func (b *winBackend) runHookInputListener(ctx context.Context, opts ListenOptions, stats *listenerStats, events chan<- InputEvent, ready chan<- error, done chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(events)

	ensureWinHookCallbacks(b.api)
	threadID := windows.GetCurrentThreadId()

	emit := func(event InputEvent) {
		markOwnInputEvent(&event, b.inputTag)
		if !prepareInputEvent(&event, opts) {
			return
		}
		select {
		case events <- event:
			stats.delivered.Add(1)
		default:
			stats.dropped.Add(1)
		}
	}
	winHookRoutes.Store(threadID, winHookRoute{backend: b, emit: emit, scrubInjectedFlags: opts.ScrubInjectedFlags})

	type installed struct {
		hook    uintptr
		release func()
	}
	var hooks []installed
	defer func() {
		winHookRoutes.Delete(threadID)
		for i := len(hooks) - 1; i >= 0; i-- {
			if hooks[i].hook != 0 {
				b.api.unhookWindowsHookEx(hooks[i].hook)
			}
			hooks[i].release()
		}
	}()

	if opts.Mask&ListenMouse != 0 {
		if !b.mouseHookActive.CompareAndSwap(false, true) {
			ready <- errors.New("makc: another mouse hook listener is already active on this client")
			done <- nil
			return
		}
		hook, err := b.api.setWindowsHookEx(whMouseLL, winHookCallbacks.mouse, 0, 0)
		if err != nil {
			b.mouseHookActive.Store(false)
			ready <- err
			done <- nil
			return
		}
		hooks = append(hooks, installed{hook: hook, release: func() {
			b.cachedCursor.Store(nil)
			b.mouseHookActive.Store(false)
		}})
	}

	if opts.Mask&ListenKeyboard != 0 {
		if !b.kbdHookActive.CompareAndSwap(false, true) {
			ready <- errors.New("makc: another keyboard hook listener is already active on this client")
			done <- nil
			return
		}
		hook, err := b.api.setWindowsHookEx(whKeyboardLL, winHookCallbacks.keyboard, 0, 0)
		if err != nil {
			b.kbdHookActive.Store(false)
			ready <- err
			done <- nil
			return
		}
		hooks = append(hooks, installed{hook: hook, release: func() { b.kbdHookActive.Store(false) }})
	}

	if len(hooks) == 0 {
		ready <- unsupported("empty listen mask")
		done <- nil
		return
	}

	stopWake := b.wakeMessageLoopOnCancel(ctx, threadID)
	defer stopWake()

	ready <- nil

	var stopped bool
	var err error
	var msg winMsg
	for ctx.Err() == nil {
		result, getErr := b.api.getMessage(&msg, 0, 0, 0)
		if getErr != nil {
			err = getErr
			break
		}
		if result == 0 {
			stopped = true
			break
		}
	}

	if stopped {
		done <- nil
		return
	}
	done <- err
}

func (b *winBackend) runRawInputListener(ctx context.Context, opts ListenOptions, stats *listenerStats, events chan<- InputEvent, ready chan<- error, done chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(events)

	className, err := b.rawInputClass()
	if err != nil {
		ready <- err
		done <- nil
		return
	}

	threadID := windows.GetCurrentThreadId()
	windowName, err := windows.UTF16PtrFromString("makc raw input")
	if err != nil {
		ready <- err
		done <- nil
		return
	}

	hwnd, err := b.api.createWindowEx(0, className, windowName, 0, 0, 0, 0, 0, hwndMessage(), 0, 0, 0)
	if err != nil {
		ready <- err
		done <- nil
		return
	}
	defer b.api.destroyWindow(hwnd)

	devices := rawInputDevices(opts.Mask, hwnd, ridevInputSink)
	if len(devices) == 0 {
		ready <- unsupported("empty listen mask")
		done <- nil
		return
	}
	if err := b.registerRawInputDevices(devices); err != nil {
		ready <- err
		done <- nil
		return
	}
	var loopErr error
	defer func() { done <- joinError(loopErr, b.unregisterRawInputDevices(devices)) }()

	emit := func(event InputEvent) {
		markOwnInputEvent(&event, b.inputTag)
		if !prepareInputEvent(&event, opts) {
			return
		}
		select {
		case events <- event:
			stats.delivered.Add(1)
		default:
			stats.dropped.Add(1)
		}
	}

	stopWake := b.wakeMessageLoopOnCancel(ctx, threadID)
	defer stopWake()

	ready <- nil

	var msg winMsg
	for ctx.Err() == nil {
		result, getErr := b.api.getMessage(&msg, 0, 0, 0)
		if getErr != nil {
			loopErr = getErr
			break
		}
		if result == 0 {
			break
		}
		if msg.Message != wmInput {
			continue
		}
		inputEvents, err := b.rawInputEvents(msg.LParam)
		// Per MSDN WM_INPUT remarks, the application must always call
		// DefWindowProc for cleanup of the raw input data, regardless of
		// whether wParam is RIM_INPUT (foreground) or RIM_INPUTSINK
		// (background). Skipping it for RIM_INPUTSINK leaks kernel
		// buffers — and ridevInputSink is exactly the flag we register
		// with, so most events arrive as RIM_INPUTSINK.
		b.api.defWindowProc(msg.Hwnd, msg.Message, msg.WParam, msg.LParam)
		if err != nil {
			loopErr = err
			break
		}
		for _, event := range inputEvents {
			emit(event)
		}
	}

	runtime.KeepAlive(windowName)

}

func (b *winBackend) wakeMessageLoopOnCancel(ctx context.Context, threadID uint32) func() {
	// PeekMessage creates the thread's queue before cancellation can post.
	b.api.peekQuitMessage(0)
	stop, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		select {
		case <-ctx.Done():
		case <-stop:
			return
		}
		retry := time.NewTicker(10 * time.Millisecond)
		defer retry.Stop()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if b.api.postThreadMessage(threadID, wmQuit, 0, 0) {
				return
			}
			select {
			case <-stop:
				return
			case <-retry.C:
			}
		}
	}()
	return func() {
		close(stop)
		<-finished
		b.api.peekQuitMessage(1)
	}
}

var rawWindowClass struct {
	sync.Once
	name *uint16
	err  error
}

// Each raw input listener owns its window. The window class and the callback
// outlive all of those windows and are shared across clients in the process.
func (b *winBackend) rawInputClass() (*uint16, error) {
	rawWindowClass.Do(func() {
		name, err := windows.UTF16PtrFromString(fmt.Sprintf("makcRawInput%d", windows.GetCurrentProcessId()))
		if err != nil {
			rawWindowClass.err = err
			return
		}
		api := b.api
		windowProc := windows.NewCallback(func(hwnd uintptr, message uint32, wParam uintptr, lParam uintptr) uintptr {
			return api.defWindowProc(hwnd, message, wParam, lParam)
		})
		wc := wndClassEx{
			CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
			LpfnWndProc:   windowProc,
			LpszClassName: name,
		}
		_, rawWindowClass.err = api.registerClassEx(&wc)
		rawWindowClass.name = name
	})
	return rawWindowClass.name, rawWindowClass.err
}

func rawInputDevices(mask ListenMask, hwnd uintptr, flags uint32) []rawInputDevice {
	devices := make([]rawInputDevice, 0, 2)
	if mask&ListenMouse != 0 {
		devices = append(devices, rawInputDevice{
			UsagePage:  hidUsagePageGeneric,
			Usage:      hidUsageMouse,
			Flags:      flags,
			HwndTarget: hwnd,
		})
	}
	if mask&ListenKeyboard != 0 {
		devices = append(devices, rawInputDevice{
			UsagePage:  hidUsagePageGeneric,
			Usage:      hidUsageKeyboard,
			Flags:      flags,
			HwndTarget: hwnd,
		})
	}
	return devices
}

var rawRegistrationsMu sync.Mutex

func (b *winBackend) registerRawInputDevices(devices []rawInputDevice) error {
	rawRegistrationsMu.Lock()
	defer rawRegistrationsMu.Unlock()
	registered, err := b.api.registeredRawInputDevices()
	if err != nil {
		return err
	}
	for _, requested := range devices {
		if rawRegistrationConflict(requested, registered) {
			return fmt.Errorf("makc: Raw Input device class %d:%d already registered in this process", requested.UsagePage, requested.Usage)
		}
	}
	return b.api.registerRawInputDevices(&devices[0], uint32(len(devices)), uint32(unsafe.Sizeof(rawInputDevice{})))
}

func rawRegistrationConflict(requested rawInputDevice, registered []rawInputDevice) bool {
	const pageOnly = 0x20
	for _, existing := range registered {
		if existing.UsagePage == requested.UsagePage &&
			(existing.Usage == requested.Usage || existing.Usage == 0 && existing.Flags&pageOnly != 0) {
			return true
		}
	}
	return false
}

func (b *winBackend) unregisterRawInputDevices(devices []rawInputDevice) error {
	rawRegistrationsMu.Lock()
	defer rawRegistrationsMu.Unlock()
	registered, err := b.api.registeredRawInputDevices()
	if err != nil {
		return err
	}
	remove := ownedRawRegistrations(devices, registered)
	if len(remove) == 0 {
		return nil
	}
	return b.api.registerRawInputDevices(&remove[0], uint32(len(remove)), uint32(unsafe.Sizeof(rawInputDevice{})))
}

func ownedRawRegistrations(devices, registered []rawInputDevice) []rawInputDevice {
	var remove []rawInputDevice
	for _, device := range devices {
		for _, current := range registered {
			if current.UsagePage == device.UsagePage && current.Usage == device.Usage && current.HwndTarget == device.HwndTarget {
				remove = append(remove, rawInputDevice{UsagePage: device.UsagePage, Usage: device.Usage, Flags: ridevRemove})
				break
			}
		}
	}
	return remove
}

func (a *winAPI) registeredRawInputDevices() ([]rawInputDevice, error) {
	const failed = ^uint32(0)
	const size = unsafe.Sizeof(rawInputDevice{})
	for attempt := 0; attempt < 3; attempt++ {
		var count uint32
		n, _, e := a.procGetRegisteredRawInput.Call(0, uintptr(unsafe.Pointer(&count)), size)
		if uint32(n) == failed && !errors.Is(e, windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil, fmt.Errorf("makc: query Raw Input registration count: %w", errnoOrDefault(e))
		}
		if count == 0 {
			return nil, nil
		}
		devices := make([]rawInputDevice, count)
		n, _, e = a.procGetRegisteredRawInput.Call(uintptr(unsafe.Pointer(&devices[0])), uintptr(unsafe.Pointer(&count)), size)
		if uint32(n) != failed && n <= uintptr(len(devices)) {
			return devices[:n], nil
		}
		if !errors.Is(e, windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil, fmt.Errorf("makc: read Raw Input registrations: %w", errnoOrDefault(e))
		}
	}
	return nil, errors.New("makc: Raw Input registrations changed during enumeration")
}

func (b *winBackend) rawInputEvents(handle uintptr) ([]InputEvent, error) {
	var size uint32
	headerSize := uint32(unsafe.Sizeof(rawInputHeader{}))
	if _, err := b.api.getRawInputData(handle, ridInput, nil, &size, headerSize); err != nil {
		return nil, fmt.Errorf("makc: GetRawInputData(size) failed: %w", err)
	}
	if size == 0 {
		return nil, nil
	}

	buf := make([]byte, size)
	if _, err := b.api.getRawInputData(handle, ridInput, unsafe.Pointer(&buf[0]), &size, headerSize); err != nil {
		return nil, fmt.Errorf("makc: GetRawInputData(input) failed: %w", err)
	}
	return b.parseRawInputEvents(buf), nil
}

func (b *winBackend) parseRawInputEvents(buf []byte) []InputEvent {
	if len(buf) < int(unsafe.Sizeof(rawInputHeader{})) {
		return nil
	}

	header := (*rawInputHeader)(unsafe.Pointer(&buf[0]))
	data := unsafe.Pointer(uintptr(unsafe.Pointer(&buf[0])) + unsafe.Sizeof(rawInputHeader{}))
	base := InputEvent{
		Time:   time.Now(),
		Raw:    true,
		Device: header.HDevice,
	}

	switch header.Type {
	case rimTypeMouse:
		if len(buf) < int(unsafe.Sizeof(rawInputHeader{})+unsafe.Sizeof(rawMouse{})) {
			return nil
		}
		mouse := *(*rawMouse)(data)
		var origin, size Point
		if mouse.Flags&rawMouseMoveAbsolute != 0 {
			origin, size = b.rawInputDesktopBounds(mouse.Flags&rawMouseVirtualDesktop != 0)
		}
		return rawMouseEvents(base, mouse, origin, size)
	case rimTypeKeyboard:
		if len(buf) < int(unsafe.Sizeof(rawInputHeader{})+unsafe.Sizeof(rawKeyboard{})) {
			return nil
		}
		if event, ok := rawKeyboardEvent(base, *(*rawKeyboard)(data)); ok {
			return []InputEvent{event}
		}
	}
	return nil
}

func (b *winBackend) rawInputDesktopBounds(virtual bool) (origin, size Point) {
	metric := func(index int32) int { return int(b.api.getSystemMetrics(index)) }
	if virtual {
		return Point{X: metric(smXVirtualScreen), Y: metric(smYVirtualScreen)},
			Point{X: metric(smCXVirtualScreen), Y: metric(smCYVirtualScreen)}
	}
	return Point{}, Point{X: metric(smCXScreen), Y: metric(smCYScreen)}
}

func rawMouseEvents(base InputEvent, mouse rawMouse, origin, size Point) []InputEvent {
	base.ExtraInfo = uintptr(mouse.ExtraInformation)
	events := make([]InputEvent, 0, 4)

	if mouse.Flags&rawMouseMoveAbsolute != 0 {
		if size.X > 0 && size.Y > 0 {
			event := base
			event.Kind = InputEventMouseMove
			x := rawMousePixel(mouse.LastX, origin.X, size.X)
			y := rawMousePixel(mouse.LastY, origin.Y, size.Y)
			event.Mouse.Move = Abs(x, y)
			event.Mouse.Position = Point{X: x, Y: y}
			events = append(events, event)
		}
	} else if mouse.LastX != 0 || mouse.LastY != 0 {
		event := base
		event.Kind = InputEventMouseMove
		event.Mouse.Move = Rel(int(mouse.LastX), int(mouse.LastY))
		events = append(events, event)
	}

	addButton := func(flag uint16, button MouseButton, state State) {
		if mouse.ButtonFlags&flag == 0 {
			return
		}
		event := base
		event.Kind = InputEventMouseButton
		event.Mouse.Button = button
		event.Mouse.State = state
		events = append(events, event)
	}
	addButton(rawMouseLeftButtonDown, ButtonLeft, Down)
	addButton(rawMouseLeftButtonUp, ButtonLeft, Up)
	addButton(rawMouseRightButtonDown, ButtonRight, Down)
	addButton(rawMouseRightButtonUp, ButtonRight, Up)
	addButton(rawMouseMiddleButtonDown, ButtonMiddle, Down)
	addButton(rawMouseMiddleButtonUp, ButtonMiddle, Up)
	addButton(rawMouseButton4Down, ButtonX1, Down)
	addButton(rawMouseButton4Up, ButtonX1, Up)
	addButton(rawMouseButton5Down, ButtonX2, Down)
	addButton(rawMouseButton5Up, ButtonX2, Up)

	if mouse.ButtonFlags&rawMouseWheel != 0 {
		event := base
		event.Kind = InputEventMouseWheel
		event.Mouse.Delta = int(int16(mouse.ButtonData))
		events = append(events, event)
	}
	if mouse.ButtonFlags&rawMouseHWheel != 0 {
		event := base
		event.Kind = InputEventMouseHWheel
		event.Mouse.Delta = int(int16(mouse.ButtonData))
		events = append(events, event)
	}

	return events
}

func rawMousePixel(normalized int32, origin, size int) int {
	const endpoint = 65535
	coordinate := int64(min(max(normalized, 0), endpoint))
	return origin + int((coordinate*int64(size-1)+endpoint/2)/endpoint)
}

func rawKeyboardEvent(base InputEvent, keyboard rawKeyboard) (InputEvent, bool) {
	event := base
	event.Kind = InputEventKey
	event.ExtraInfo = uintptr(keyboard.ExtraInformation)
	event.Keyboard = KeyboardInputEvent{
		Key:      Key(keyboard.VKey),
		ScanCode: keyboard.MakeCode,
		Extended: keyboard.Flags&(rawKeyE0|rawKeyE1) != 0,
	}

	switch keyboard.Message {
	case wmKeyDown, wmSysKeyDown:
		event.Keyboard.State = Down
	case wmKeyUp, wmSysKeyUp:
		event.Keyboard.State = Up
	default:
		if keyboard.Flags&rawKeyBreak != 0 {
			event.Keyboard.State = Up
		} else {
			event.Keyboard.State = Down
		}
	}

	return event, true
}

func hwndMessage() uintptr {
	return ^uintptr(2)
}

func mouseHookEvent(message uint32, hook *msllHookStruct) (InputEvent, bool) {
	if hook == nil {
		return InputEvent{}, false
	}

	event := InputEvent{
		Time:                   time.Now(),
		Injected:               hook.Flags&llmhfInjected != 0,
		LowerIntegrityInjected: hook.Flags&llmhfLowerIntegrityInjected != 0,
		ExtraInfo:              hook.DwExtraInfo,
	}
	event.Mouse.Position = Point{X: int(hook.Pt.X), Y: int(hook.Pt.Y)}

	switch message {
	case wmMouseMove:
		event.Kind = InputEventMouseMove
	case wmLButtonDown:
		event.Kind = InputEventMouseButton
		event.Mouse.Button = ButtonLeft
		event.Mouse.State = Down
	case wmLButtonUp:
		event.Kind = InputEventMouseButton
		event.Mouse.Button = ButtonLeft
		event.Mouse.State = Up
	case wmRButtonDown:
		event.Kind = InputEventMouseButton
		event.Mouse.Button = ButtonRight
		event.Mouse.State = Down
	case wmRButtonUp:
		event.Kind = InputEventMouseButton
		event.Mouse.Button = ButtonRight
		event.Mouse.State = Up
	case wmMButtonDown:
		event.Kind = InputEventMouseButton
		event.Mouse.Button = ButtonMiddle
		event.Mouse.State = Down
	case wmMButtonUp:
		event.Kind = InputEventMouseButton
		event.Mouse.Button = ButtonMiddle
		event.Mouse.State = Up
	case wmXButtonDown:
		event.Kind = InputEventMouseButton
		event.Mouse.Button = xMouseButton(hook.MouseData)
		event.Mouse.State = Down
	case wmXButtonUp:
		event.Kind = InputEventMouseButton
		event.Mouse.Button = xMouseButton(hook.MouseData)
		event.Mouse.State = Up
	case wmMouseWheel:
		event.Kind = InputEventMouseWheel
		event.Mouse.Delta = mouseDataHighWord(hook.MouseData)
	case wmMouseHWheel:
		event.Kind = InputEventMouseHWheel
		event.Mouse.Delta = mouseDataHighWord(hook.MouseData)
	default:
		return InputEvent{}, false
	}

	return event, true
}

func keyboardHookEvent(message uint32, hook *kbdllHookStruct) (InputEvent, bool) {
	if hook == nil {
		return InputEvent{}, false
	}

	event := InputEvent{
		Kind:                   InputEventKey,
		Time:                   time.Now(),
		Injected:               hook.Flags&llkhfInjected != 0,
		LowerIntegrityInjected: hook.Flags&llkhfLowerIntegrityInjected != 0,
		ExtraInfo:              hook.DwExtraInfo,
	}
	event.Keyboard = KeyboardInputEvent{
		Key:      Key(hook.VKCode),
		ScanCode: uint16(hook.ScanCode),
		Extended: hook.Flags&llkhfExtended != 0,
		AltDown:  hook.Flags&llkhfAltDown != 0,
	}

	switch message {
	case wmKeyDown, wmSysKeyDown:
		event.Keyboard.State = Down
	case wmKeyUp, wmSysKeyUp:
		event.Keyboard.State = Up
	default:
		return InputEvent{}, false
	}

	return event, true
}

func xMouseButton(mouseData uint32) MouseButton {
	switch uint16(mouseData >> 16) {
	case xbutton2:
		return ButtonX2
	default:
		return ButtonX1
	}
}

func mouseDataHighWord(mouseData uint32) int {
	return int(int16(mouseData >> 16))
}

type msllHookStruct struct {
	Pt          winPoint
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type kbdllHookStruct struct {
	VKCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type rawInputDevice struct {
	UsagePage  uint16
	Usage      uint16
	Flags      uint32
	HwndTarget uintptr
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type rawInputHeader struct {
	Type    uint32
	Size    uint32
	HDevice uintptr
	WParam  uintptr
}

type rawMouse struct {
	Flags            uint16
	_                uint16
	ButtonFlags      uint16
	ButtonData       uint16
	RawButtons       uint32
	LastX            int32
	LastY            int32
	ExtraInformation uint32
}

type rawKeyboard struct {
	MakeCode         uint16
	Flags            uint16
	Reserved         uint16
	VKey             uint16
	Message          uint32
	ExtraInformation uint32
}
