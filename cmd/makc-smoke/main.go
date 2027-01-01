package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aiwaki/makc"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (runErr error) {
	var backendName string
	var keyboardBackendName string
	var inputTagName string
	var listenBackendName string
	var buttonName string
	var tapKey string
	var comboKeys string
	var typeText string
	var typeProfileName string
	var scanCode uint
	var scanExtended bool
	var listen bool
	var capabilities bool
	var portalAbsolute bool
	var runtimeInfoOnly bool
	var listenCount int
	var includeInjected bool
	var normalizeOwnInjected bool
	var scrubInjectedFlags bool
	var inject bool
	var click bool
	var clickCount int
	var absolute bool
	var wheel int
	var hwheel int
	var drag bool
	var profileName string
	var steps int
	var jitter int
	var seed int64
	var duration time.Duration
	var tapHold time.Duration
	var clickHold time.Duration
	var clickInterval time.Duration
	var typeDelay time.Duration
	var typeMinDelay time.Duration
	var typeMaxDelay time.Duration
	var typeSeed int64
	var dx int
	var dy int
	var wait time.Duration

	flag.StringVar(&backendName, "backend", "auto", "mouse injection backend: auto, sendinput, injectmouseinput, cgevent, uinput, xdgportal")
	flag.StringVar(&keyboardBackendName, "keyboard-backend", "auto", "keyboard injection backend: auto, sendinput, injectkeyboardinput, cgevent, uinput, xdgportal")
	flag.StringVar(&inputTagName, "input-tag", "", "backend tag for injected inputs where supported; empty uses the per-client default, 0 disables tagging")
	flag.StringVar(&listenBackendName, "listen-backend", "auto", "listener backend: auto, hook, rawinput, evdev, cgeventtap")
	flag.StringVar(&buttonName, "button", "left", "mouse button: left, right, middle, x1, x2")
	flag.StringVar(&tapKey, "tap", "", "keyboard key to tap")
	flag.StringVar(&comboKeys, "combo", "", "keyboard combo such as control+a")
	flag.StringVar(&typeText, "type", "", "Unicode text to type")
	flag.StringVar(&typeProfileName, "type-profile", "instant", "typing profile used with -type: instant, fixed, variable")
	flag.UintVar(&scanCode, "scan", 0, "scan code to tap")
	flag.BoolVar(&scanExtended, "scan-extended", false, "mark -scan as an extended key")
	flag.BoolVar(&listen, "listen", false, "listen for low-level mouse and keyboard events")
	flag.BoolVar(&capabilities, "capabilities", false, "report configured backend capabilities")
	flag.BoolVar(&portalAbsolute, "portal-absolute", false, "request one monitor for XDG portal absolute mouse coordinates")
	flag.BoolVar(&runtimeInfoOnly, "runtime-info", false, "print runtime diagnostics without opening an input backend")
	flag.IntVar(&listenCount, "listen-count", 4, "number of events to print before stopping")
	flag.BoolVar(&includeInjected, "include-injected", false, "include injected events in listener output")
	flag.BoolVar(&normalizeOwnInjected, "normalize-own-injected", false, "clear injected markers in makc output for events tagged by this client")
	flag.BoolVar(&scrubInjectedFlags, "scrub-injected-flags", false, "clear Win32 injected bits from low-level hook payloads before the next hook")
	flag.BoolVar(&inject, "inject", false, "inject a small relative mouse move")
	flag.BoolVar(&absolute, "absolute", false, "treat dx and dy as absolute coordinates instead of a relative delta")
	flag.BoolVar(&click, "click", false, "click the left mouse button; requires -inject")
	flag.IntVar(&clickCount, "click-count", 1, "number of clicks to inject with -click")
	flag.IntVar(&wheel, "wheel", 0, "vertical wheel detents to inject")
	flag.IntVar(&hwheel, "hwheel", 0, "horizontal wheel detents to inject")
	flag.BoolVar(&drag, "drag", false, "drag from the current position by dx,dy")
	flag.StringVar(&profileName, "profile", "ease", "movement profile used with -drag: instant, linear, ease, natural")
	flag.IntVar(&steps, "steps", 8, "movement profile steps used with -drag")
	flag.IntVar(&jitter, "jitter", 0, "natural movement max path jitter in pixels; 0 chooses a distance-based value")
	flag.Int64Var(&seed, "seed", 1, "natural movement seed used with -profile natural")
	flag.DurationVar(&duration, "duration", 120*time.Millisecond, "movement profile duration used with -drag")
	flag.DurationVar(&tapHold, "tap-hold", 0, "hold duration used with -tap")
	flag.DurationVar(&clickHold, "click-hold", 0, "button hold duration used with -click")
	flag.DurationVar(&clickInterval, "click-interval", 0, "between-click interval used when -click-count is greater than 1")
	flag.DurationVar(&typeDelay, "type-delay", 0, "fixed delay between runes used with -type-profile fixed")
	flag.DurationVar(&typeMinDelay, "type-min-delay", 0, "minimum delay between runes used with -type-profile variable")
	flag.DurationVar(&typeMaxDelay, "type-max-delay", 0, "maximum delay between runes used with -type-profile variable")
	flag.Int64Var(&typeSeed, "type-seed", 1, "typing profile seed used with -type-profile variable")
	flag.IntVar(&dx, "dx", 1, "relative X movement used with -inject")
	flag.IntVar(&dy, "dy", 1, "relative Y movement used with -inject")
	flag.DurationVar(&wait, "wait", 100*time.Millisecond, "delay before reading position after injection")
	flag.Parse()

	runtimeInfo := makc.InspectRuntime()
	if runtimeInfoOnly {
		fmt.Printf("runtime=%s/%s\n", runtimeInfo.OS, runtimeInfo.Arch)
		printRuntimeInfo(runtimeInfo)
		return nil
	}

	backend, err := parseBackend(backendName)
	if err != nil {
		return err
	}
	profile, err := parseMovementProfile(profileName, steps, duration, jitter, seed)
	if err != nil {
		return err
	}
	typingProfile, err := parseTypingProfile(typeProfileName, typeDelay, typeMinDelay, typeMaxDelay, typeSeed)
	if err != nil {
		return err
	}
	keyboardBackend, err := parseKeyboardBackend(keyboardBackendName)
	if err != nil {
		return err
	}
	button, err := parseButton(buttonName)
	if err != nil {
		return err
	}
	inputTag, hasInputTag, err := parseInputTag(inputTagName)
	if err != nil {
		return err
	}
	listenBackend, err := parseListenBackend(listenBackendName)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	opts := []makc.Option{
		makc.WithMouseInjection(backend),
		makc.WithKeyboardInjection(keyboardBackend),
	}
	if hasInputTag {
		opts = append(opts, makc.WithInputTag(inputTag))
	}
	if portalAbsolute {
		opts = append(opts, makc.WithPortalAbsolutePointer())
	}
	client, err := makc.OpenContext(ctx, opts...)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, client.Close()) }()

	fmt.Printf("runtime=%s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Printf("mouse_injection=%s\n", client.Mouse.InjectionBackend())
	fmt.Printf("keyboard_injection=%s\n", client.Keyboard.InjectionBackend())
	fmt.Printf("input_tag=0x%X\n", client.InputTag())
	if capabilities {
		printRuntimeInfo(runtimeInfo)
		caps, err := client.Capabilities(ctx)
		if err != nil {
			return err
		}
		printCapabilities(os.Stdout, caps, listenBackend)
		return nil
	}

	pos, hasPos := readPoint("position", func() (makc.Point, error) {
		return client.Mouse.Position(ctx)
	})
	readPoint("screen", func() (makc.Point, error) {
		return client.Mouse.ScreenSize(ctx)
	})
	readBool("left_button_down", func() (bool, error) {
		return client.Mouse.Down(ctx, makc.ButtonLeft)
	})
	readBool("key_a_down", func() (bool, error) {
		return client.Keyboard.Down(ctx, makc.KeyA)
	})

	if listen {
		if err := runListenSmoke(ctx, client, listenBackend, listenCount, includeInjected, normalizeOwnInjected, scrubInjectedFlags); err != nil {
			return err
		}
		return nil
	}

	if tapKey != "" {
		key, err := parseKey(tapKey)
		if err != nil {
			return err
		}
		if err := client.Keyboard.TapWithHold(ctx, key, tapHold); err != nil {
			return err
		}
		if tapHold > 0 {
			fmt.Printf("tapped=%s hold=%s\n", key, tapHold)
		} else {
			fmt.Printf("tapped=%s\n", key)
		}
	}
	if comboKeys != "" {
		keys, err := parseKeys(comboKeys)
		if err != nil {
			return err
		}
		if err := client.Keyboard.Combo(ctx, keys...); err != nil {
			return err
		}
		fmt.Printf("combo=%s\n", comboKeys)
	}
	if scanCode != 0 {
		if err := client.Keyboard.ScanTap(ctx, uint16(scanCode), scanExtended); err != nil {
			return err
		}
		fmt.Printf("scan=0x%X extended=%v\n", scanCode, scanExtended)
	}
	if typeText != "" {
		if typingProfileName(typeProfileName) == "instant" {
			if err := client.Keyboard.TypeText(ctx, typeText); err != nil {
				return err
			}
			fmt.Printf("typed_runes=%d\n", len([]rune(typeText)))
		} else {
			if err := client.Keyboard.TypeTextWithProfile(ctx, typeText, typingProfile); err != nil {
				return err
			}
			fmt.Printf("typed_runes=%d profile=%s\n", len([]rune(typeText)), typeProfileName)
		}
	}

	if wheel != 0 {
		if err := client.Mouse.Wheel(ctx, wheel); err != nil {
			return err
		}
		fmt.Printf("wheel=%d\n", wheel)
	}
	if hwheel != 0 {
		if err := client.Mouse.HWheel(ctx, hwheel); err != nil {
			return err
		}
		fmt.Printf("hwheel=%d\n", hwheel)
	}
	if drag {
		if !hasPos {
			return errors.New("drag requires readable cursor position")
		}
		before := pos
		if err := client.Mouse.DragBy(ctx, button, dx, dy, profile); err != nil {
			return err
		}
		time.Sleep(wait)
		pos, err = client.Mouse.Position(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("dragged=%d,%d profile=%s steps=%d duration=%s\n", dx, dy, profileName, steps, duration)
		fmt.Printf("position_after=%d,%d\n", pos.X, pos.Y)
		fmt.Printf("drag_verified=%v\n", pos != before)
		return nil
	}

	if !inject {
		return nil
	}

	move := makc.Rel(dx, dy)
	if absolute {
		move = makc.Abs(dx, dy)
	}
	if err := client.Mouse.Move(ctx, move); err != nil {
		return err
	}
	fmt.Printf("moved=%d,%d absolute=%v\n", dx, dy, absolute)
	time.Sleep(wait)

	posAfter, hasPosAfter := readPoint("position_after", func() (makc.Point, error) {
		return client.Mouse.Position(ctx)
	})
	if hasPos && hasPosAfter {
		fmt.Printf("move_verified=%v\n", posAfter != pos)
	}

	if click {
		if clickCount <= 1 && clickHold <= 0 && clickInterval <= 0 {
			if err := client.Mouse.Click(ctx, button); err != nil {
				return err
			}
			fmt.Printf("clicked=%s\n", button)
		} else {
			if clickCount < 1 {
				clickCount = 1
			}
			if clickHold < 0 {
				clickHold = 0
			}
			clickProfile := makc.MultiClick(clickCount, clickHold, makc.FixedInterval(clickInterval))
			if err := client.Mouse.ClickWithProfile(ctx, button, clickProfile); err != nil {
				return err
			}
			fmt.Printf("clicked=%s count=%d hold=%s interval=%s\n", button, clickCount, clickHold, clickInterval)
		}
	}
	return nil
}

func readPoint(name string, read func() (makc.Point, error)) (makc.Point, bool) {
	point, err := read()
	if err != nil {
		fmt.Printf("%s_error=%v\n", name, err)
		return makc.Point{}, false
	}
	fmt.Printf("%s=%d,%d\n", name, point.X, point.Y)
	return point, true
}

func readBool(name string, read func() (bool, error)) bool {
	value, err := read()
	if err != nil {
		fmt.Printf("%s_error=%v\n", name, err)
		return false
	}
	fmt.Printf("%s=%v\n", name, value)
	return true
}

func printRuntimeInfo(info makc.RuntimeInfo) {
	fmt.Printf("display_server=%s\n", info.Display.Server)
	if info.Display.SessionType != "" {
		fmt.Printf("display_session_type=%s\n", info.Display.SessionType)
	}
	if info.Display.CurrentDesktop != "" {
		fmt.Printf("display_current_desktop=%s\n", info.Display.CurrentDesktop)
	}
	if info.Display.DesktopSession != "" {
		fmt.Printf("display_desktop_session=%s\n", info.Display.DesktopSession)
	}
	if info.Display.Display != "" {
		fmt.Printf("display_x11=%s\n", info.Display.Display)
	}
	if info.Display.WaylandDisplay != "" {
		fmt.Printf("display_wayland=%s\n", info.Display.WaylandDisplay)
	}
	if info.OS != "linux" {
		return
	}
	fmt.Printf("linux_uinput_exists=%v\n", info.Linux.UInput.Exists)
	fmt.Printf("linux_uinput_readable=%v\n", info.Linux.UInput.Readable)
	fmt.Printf("linux_uinput_writable=%v\n", info.Linux.UInput.Writable)
	if info.Linux.UInput.Error != "" {
		fmt.Printf("linux_uinput_error=%s\n", info.Linux.UInput.Error)
	}
	fmt.Printf("linux_evdev_devices=%d\n", info.Linux.EvdevDevices)
	printDependency("linux_lib_x11", info.Linux.X11)
	printDependency("linux_lib_wayland_client", info.Linux.WaylandClient)
	printDependency("linux_lib_libei", info.Linux.LibEI)
	printDependency("linux_lib_oeffis", info.Linux.LibOeffis)
	fmt.Printf("linux_portal_session_bus=%v\n", info.Linux.Portal.SessionBus)
	fmt.Printf("linux_portal_remote_desktop_hint=%v\n", info.Linux.Portal.RemoteDesktopHint)
}

func printDependency(name string, dep makc.RuntimeDependency) {
	fmt.Printf("%s_available=%v\n", name, dep.Available)
	if dep.Name != "" {
		fmt.Printf("%s_name=%s\n", name, dep.Name)
	}
	if dep.Error != "" {
		fmt.Printf("%s_error=%s\n", name, dep.Error)
	}
}

func printCapabilities(out io.Writer, caps makc.Capabilities, listenBackend makc.ListenBackend) {
	listen := slices.Contains(caps.ListenBackends, listenBackend)
	switch listenBackend {
	case makc.ListenBackendAuto:
		listen = len(caps.ListenBackends) != 0
	case makc.ListenBackendLowLevelHook:
		listen = listen || slices.Contains(caps.ListenBackends, makc.ListenBackendCGEventTap)
	}
	fmt.Fprintf(out, "cap_relative_move=%t\ncap_absolute_move=%t\ncap_listen=%t\n", caps.RelativeMove, caps.AbsoluteMove, listen)
	fmt.Fprintf(out, "cap_mouse_buttons=%t\ncap_key_input=%t\n", caps.MouseButtons, caps.KeyInput)
	fmt.Fprintf(out, "cap_cursor_position=%t\ncap_screen_size=%t\n", caps.CursorPosition, caps.ScreenSize)
	fmt.Fprintf(out, "cap_unicode_text=%t\ncap_pointer_speed=%t\n", caps.UnicodeText, caps.PointerSpeed)
	listeners := make([]string, 0, len(caps.ListenBackends))
	for _, backend := range caps.ListenBackends {
		listeners = append(listeners, backend.String())
	}
	fmt.Fprintf(out, "cap_listen_backends=%s\n", strings.Join(listeners, ","))
}

func runListenSmoke(ctx context.Context, client *makc.Client, backend makc.ListenBackend, count int, includeInjected bool, normalizeOwnInjected bool, scrubInjectedFlags bool) error {
	if count <= 0 {
		count = 1
	}

	listenCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	listener, err := client.Listen(listenCtx, makc.ListenOptions{
		Backend:              backend,
		Mask:                 makc.ListenAll,
		Buffer:               32,
		IncludeInjected:      includeInjected,
		NormalizeOwnInjected: normalizeOwnInjected,
		ScrubInjectedFlags:   scrubInjectedFlags,
	})
	if err != nil {
		return err
	}
	defer listener.Close()

	if includeInjected || normalizeOwnInjected {
		if err := client.Mouse.Move(ctx, makc.Rel(20, 0)); err != nil {
			return err
		}
		if err := client.Keyboard.Tap(ctx, makc.KeyShift); err != nil {
			return err
		}
	}

	seen := 0
	for seen < count {
		select {
		case event, ok := <-listener.Events:
			if !ok {
				return listener.Wait()
			}
			fmt.Printf("event=%s raw=%v device=0x%X injected=%v lower=%v own=%v extra=0x%X %s\n",
				inputEventKindName(event.Kind),
				event.Raw,
				event.Device,
				event.Injected,
				event.LowerIntegrityInjected,
				event.Own,
				event.ExtraInfo,
				inputEventDetail(event),
			)
			seen++
		case <-listenCtx.Done():
			listener.Close()
			_ = listener.Wait()
			fmt.Printf("listen_timeout=true seen=%d\n", seen)
			return nil
		}
	}

	listener.Close()
	if err := listener.Wait(); err != nil {
		return err
	}
	fmt.Printf("listen_seen=%d\n", seen)
	return nil
}

func inputEventKindName(kind makc.InputEventKind) string {
	switch kind {
	case makc.InputEventMouseMove:
		return "mouse_move"
	case makc.InputEventMouseButton:
		return "mouse_button"
	case makc.InputEventMouseWheel:
		return "mouse_wheel"
	case makc.InputEventMouseHWheel:
		return "mouse_hwheel"
	case makc.InputEventKey:
		return "key"
	default:
		return "unknown"
	}
}

func inputEventDetail(event makc.InputEvent) string {
	switch event.Kind {
	case makc.InputEventMouseMove:
		detail := fmt.Sprintf("pos=%d,%d", event.Mouse.Position.X, event.Mouse.Position.Y)
		if event.Raw || event.Mouse.Move.X != 0 || event.Mouse.Move.Y != 0 {
			detail += fmt.Sprintf(" move=%s:%d,%d", moveKind(event.Mouse.Move), event.Mouse.Move.X, event.Mouse.Move.Y)
		}
		return detail
	case makc.InputEventMouseButton:
		return fmt.Sprintf("button=%s state=%s pos=%d,%d", event.Mouse.Button, event.Mouse.State, event.Mouse.Position.X, event.Mouse.Position.Y)
	case makc.InputEventMouseWheel, makc.InputEventMouseHWheel:
		return fmt.Sprintf("delta=%d pos=%d,%d", event.Mouse.Delta, event.Mouse.Position.X, event.Mouse.Position.Y)
	case makc.InputEventKey:
		return fmt.Sprintf("key=%s scan=0x%X state=%s", event.Keyboard.Key, event.Keyboard.ScanCode, event.Keyboard.State)
	default:
		return ""
	}
}

func moveKind(move makc.MouseMove) string {
	if move.Relative {
		return "rel"
	}
	return "abs"
}

func parseKeys(value string) ([]makc.Key, error) {
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == '+' || r == ',' || r == ' '
	})
	keys := make([]makc.Key, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		key, err := parseKey(part)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("no keys in %q", value)
	}
	return keys, nil
}

func parseKey(name string) (makc.Key, error) {
	return makc.ParseKey(name)
}

func parseBackend(name string) (makc.MouseInjectionBackend, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "auto":
		return makc.MouseInjectionAuto, nil
	case "sendinput":
		return makc.MouseInjectionSendInput, nil
	case "injectmouseinput", "inject":
		return makc.MouseInjectionInjectMouseInput, nil
	case "cgevent", "quartz":
		return makc.MouseInjectionCGEvent, nil
	case "uinput":
		return makc.MouseInjectionUInput, nil
	case "portal", "xdgportal":
		return makc.MouseInjectionXDGPortal, nil
	default:
		return makc.MouseInjectionAuto, fmt.Errorf("unknown backend %q", name)
	}
}

func parseKeyboardBackend(name string) (makc.KeyboardInjectionBackend, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "auto":
		return makc.KeyboardInjectionAuto, nil
	case "sendinput":
		return makc.KeyboardInjectionSendInput, nil
	case "injectkeyboardinput", "inject":
		return makc.KeyboardInjectionInjectKeyboardInput, nil
	case "cgevent", "quartz":
		return makc.KeyboardInjectionCGEvent, nil
	case "uinput":
		return makc.KeyboardInjectionUInput, nil
	case "portal", "xdgportal":
		return makc.KeyboardInjectionXDGPortal, nil
	default:
		return makc.KeyboardInjectionAuto, fmt.Errorf("unknown keyboard backend %q", name)
	}
}

func parseListenBackend(name string) (makc.ListenBackend, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "auto":
		return makc.ListenBackendAuto, nil
	case "hook", "lowlevelhook", "low-level-hook":
		return makc.ListenBackendLowLevelHook, nil
	case "rawinput", "raw":
		return makc.ListenBackendRawInput, nil
	case "evdev":
		return makc.ListenBackendEvdev, nil
	case "cgeventtap":
		return makc.ListenBackendCGEventTap, nil
	default:
		return makc.ListenBackendAuto, fmt.Errorf("unknown listen backend %q", name)
	}
}

func parseMovementProfile(name string, steps int, duration time.Duration, jitter int, seed int64) (makc.MovementProfile, error) {
	if steps < 1 || steps > makc.MaxMovementSteps {
		return makc.MovementProfile{}, fmt.Errorf("-steps must be between 1 and %d", makc.MaxMovementSteps)
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "ease", "easeinout", "ease-in-out":
		return makc.EaseInOutMovement(steps, duration), nil
	case "instant":
		return makc.InstantMovement, nil
	case "linear":
		return makc.LinearMovement(steps, duration), nil
	case "natural":
		return makc.NaturalMovementWithJitter(steps, duration, jitter, seed), nil
	default:
		return makc.MovementProfile{}, fmt.Errorf("unknown movement profile %q", name)
	}
}

func parseTypingProfile(name string, delay, minDelay, maxDelay time.Duration, seed int64) (makc.TypingProfile, error) {
	switch typingProfileName(name) {
	case "instant":
		return makc.InstantTyping, nil
	case "fixed":
		return makc.FixedTyping(delay), nil
	case "variable", "natural":
		return makc.VariableTyping(minDelay, maxDelay, seed), nil
	default:
		return makc.TypingProfile{}, fmt.Errorf("unknown typing profile %q", name)
	}
}

func typingProfileName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return "instant"
	}
	return name
}

func parseInputTag(name string) (uintptr, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, false, nil
	}
	value, err := strconv.ParseUint(name, 0, 0)
	if err != nil {
		return 0, false, fmt.Errorf("unknown input tag %q", name)
	}
	return uintptr(value), true, nil
}

func parseButton(name string) (makc.MouseButton, error) {
	return makc.ParseMouseButton(name)
}
