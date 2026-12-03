//go:build linux

package makc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPortalWaylandReleaseIntegration(t *testing.T) {
	if os.Getenv("MAKC_TEST_WAYLAND_INPUT") != "1" {
		t.Skip("requires an interactive Wayland session and wev")
	}
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Fatal("run this test in a terminal in the Wayland desktop session")
	}
	wev, err := exec.LookPath("wev")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client, err := OpenContext(ctx, WithMouseXDGPortal(), WithKeyboardXDGPortal())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()

	probeCtx, stopProbe := context.WithCancel(ctx)
	defer stopProbe()
	probe := exec.CommandContext(probeCtx, "stdbuf", "-oL", wev, "-f", "wl_pointer:button", "-f", "wl_keyboard:key")
	probe.Stderr = os.Stderr
	output, err := probe.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := probe.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stopProbe()
		_ = probe.Wait()
	}()

	events := make(chan waylandProbeEvent, 16)
	go func() {
		defer close(events)
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			if event, ok := parseWaylandProbeEvent(scanner.Text()); ok {
				select {
				case events <- event:
				case <-probeCtx.Done():
					return
				}
			}
		}
	}()

	t.Log("Click once inside the wev window, then leave the mouse and keyboard alone until the test finishes.")
	for _, state := range []State{Down, Up} {
		if err := waitWaylandProbeEvent(ctx, events, waylandProbeEvent{"left button", state}); err != nil {
			t.Fatalf("waiting for your click in wev: %v", err)
		}
	}

	const hold = 15 * time.Second
	for _, tc := range []struct {
		control string
		run     func(context.Context) error
	}{
		{"left button", func(ctx context.Context) error {
			return client.Mouse.ClickWithProfile(ctx, ButtonLeft, ClickProfile{Count: 1, Hold: hold})
		}},
		{"left Shift", func(ctx context.Context) error {
			return client.Keyboard.TapWithHold(ctx, KeyLeftShift, hold)
		}},
	} {
		t.Run(tc.control, func(t *testing.T) {
			deadline, stop := context.WithTimeout(ctx, 5*time.Second)
			defer stop()
			opCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- tc.run(opCtx) }()

			if err := waitWaylandProbeEvent(deadline, events, waylandProbeEvent{tc.control, Down}); err != nil {
				t.Fatal(err)
			}
			cancel()
			if err := waitWaylandProbeEvent(deadline, events, waylandProbeEvent{tc.control, Up}); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("expected a canceled operation, got %v", err)
				}
			case <-deadline.Done():
				t.Fatal("operation did not return after release")
			}
			t.Logf("Wayland client received %s Down and Up before the portal session closed", tc.control)
		})
		if t.Failed() {
			return
		}
	}
}

type waylandProbeEvent struct {
	control string
	state   State
}

func waitWaylandProbeEvent(ctx context.Context, events <-chan waylandProbeEvent, want waylandProbeEvent) error {
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return errors.New("wev stopped reporting events")
			}
			if event == want {
				return nil
			}
		case <-ctx.Done():
			return fmt.Errorf("did not observe %s %s: %w", want.control, want.state, ctx.Err())
		}
	}
}

func parseWaylandProbeEvent(line string) (waylandProbeEvent, bool) {
	header, payload, _ := strings.Cut(line, "] ")
	_, iface, _ := strings.Cut(header, ":")
	iface = strings.TrimSpace(iface)
	var control string
	switch {
	case iface == "wl_pointer" && strings.HasPrefix(payload, "button: ") && strings.Contains(payload, "; button: 272 "):
		control = "left button"
	case iface == "wl_keyboard" && strings.HasPrefix(payload, "key: ") && strings.Contains(payload, "; key: 50;"):
		control = "left Shift" // wev prints the evdev key code plus 8 for XKB.
	default:
		return waylandProbeEvent{}, false
	}
	_, state, _ := strings.Cut(payload, "state: ")
	switch {
	case strings.HasPrefix(state, "1 ("):
		return waylandProbeEvent{control, Down}, true
	case strings.HasPrefix(state, "0 ("):
		return waylandProbeEvent{control, Up}, true
	}
	return waylandProbeEvent{}, false
}

func TestWaylandProbeEventParsing(t *testing.T) {
	for _, tc := range []struct {
		line string
		want waylandProbeEvent
	}{
		{"[11:      wl_pointer] button: serial: 3; time: 23; button: 272 (left), state: 1 (pressed)", waylandProbeEvent{"left button", Down}},
		{"[11:      wl_pointer] button: serial: 4; time: 24; button: 272 (left), state: 0 (released)", waylandProbeEvent{"left button", Up}},
		{"[13:     wl_keyboard] key: serial: 5; time: 25; key: 50; state: 1 (pressed)", waylandProbeEvent{"left Shift", Down}},
		{"[13:     wl_keyboard] key: serial: 6; time: 26; key: 50; state: 0 (released)", waylandProbeEvent{"left Shift", Up}},
		{"[13:     wl_keyboard] key: serial: 7; time: 27; key: 62; state: 0 (released)", waylandProbeEvent{}},
	} {
		if got, ok := parseWaylandProbeEvent(tc.line); got != tc.want || ok != (tc.want.control != "") {
			t.Errorf("parseWaylandProbeEvent(%q) = %v, %v; want %v", tc.line, got, ok, tc.want)
		}
	}
}
