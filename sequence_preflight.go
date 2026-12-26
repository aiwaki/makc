package makc

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// Target is an offline input profile. It describes a configuration, not
// whether a device, display, permission or session is currently available.
type Target string

const (
	TargetWindows            Target = "windows"
	TargetMacOS              Target = "macos"
	TargetLinuxUInput        Target = "linux-uinput"
	TargetLinuxX11           Target = "linux-uinput-x11"
	TargetLinuxPortal        Target = "linux-portal"
	TargetLinuxPortalMonitor Target = "linux-portal-monitor"
	TargetHID                Target = "hid"
	TargetTest               Target = "test"
)

// PreflightReport lists all invalid or unsupported events in sequence order.
// It excludes input text. A nil error means no known incompatibilities.
type PreflightReport struct {
	Issues []*SequenceValidationError
}

// Preflight checks a sequence against a target without opening a backend,
// waiting for pauses, requesting permissions or sending input. Use DryRun
// separately for unpaired controls, timing and requirement summaries.
func (s InputSequence) Preflight(target Target) (PreflightReport, error) {
	caps := Capabilities{RelativeMove: true, AbsoluteMove: true, MouseButtons: true, KeyInput: true, UnicodeText: true}
	switch target {
	case TargetWindows:
		caps.MouseBackend, caps.KeyboardBackend = MouseInjectionSendInput, KeyboardInjectionSendInput
	case TargetMacOS:
		caps.MouseBackend, caps.KeyboardBackend = MouseInjectionCGEvent, KeyboardInjectionCGEvent
	case TargetLinuxX11, TargetLinuxUInput:
		caps.MouseBackend, caps.KeyboardBackend = MouseInjectionUInput, KeyboardInjectionUInput
		caps.AbsoluteMove, caps.UnicodeText = target == TargetLinuxX11, false
	case TargetLinuxPortal, TargetLinuxPortalMonitor:
		caps.MouseBackend, caps.KeyboardBackend = MouseInjectionXDGPortal, KeyboardInjectionXDGPortal
		caps.AbsoluteMove, caps.UnicodeText = target == TargetLinuxPortalMonitor, false
	case TargetHID:
		caps.MouseBackend, caps.KeyboardBackend = MouseInjectionHID, KeyboardInjectionHID
		caps.AbsoluteMove, caps.UnicodeText = false, false
	case TargetTest:
		caps.MouseBackend, caps.KeyboardBackend = MouseInjectionTest, KeyboardInjectionTest
	default:
		return PreflightReport{}, unsupported("unknown preflight target")
	}
	return s.preflight(context.Background(), caps)
}

// Preflight checks the actual configuration of an open client. This includes
// selected portal devices and X11 availability. It does not send input.
func (c *Client) Preflight(ctx context.Context, s InputSequence) (PreflightReport, error) {
	caps, err := c.Capabilities(ctx)
	if err != nil {
		return PreflightReport{}, err
	}
	return s.preflight(contextOrBackground(ctx), caps)
}

// RunChecked rejects the entire sequence before execution if Preflight
// detects any incompatibility. Runtime failures can still interrupt a run.
func (c *Client) RunChecked(ctx context.Context, s InputSequence) error {
	return c.withInput(ctx, func(ctx context.Context) error {
		if _, err := s.preflight(ctx, c.inputCapabilities()); err != nil {
			return err
		}
		return c.runInput(ctx, s.Steps)
	})
}

func (s InputSequence) preflight(ctx context.Context, caps Capabilities) (PreflightReport, error) {
	var report PreflightReport
	var failures []error
	record := func(i, j int, err error) {
		if err == nil {
			return
		}
		issue := &SequenceValidationError{StepIndex: i, EventIndex: j, Err: err}
		report.Issues = append(report.Issues, issue)
		failures = append(failures, issue)
	}
	for i, step := range s.Steps {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		switch step.Kind {
		case InputStepNone, InputStepPause:
		case InputStepMouse:
			for j, e := range step.Mouse {
				if err := ctx.Err(); err != nil {
					return report, err
				}
				record(i, j, caps.checkMouse(e))
			}
		case InputStepKeyboard:
			for j, e := range step.Keyboard {
				if err := ctx.Err(); err != nil {
					return report, err
				}
				record(i, j, caps.checkKeyboard(e))
			}
		default:
			record(i, -1, invalidStepError(step.Kind))
		}
	}
	return report, errors.Join(failures...)
}

func (caps Capabilities) checkMouse(e MouseEvent) error {
	if err := validateMouseEvent(e); err != nil || e.Kind == MouseEventPause {
		return err
	}
	if caps.MouseBackend == MouseInjectionHID {
		return validateHIDMouse(e)
	}
	windows := caps.MouseBackend == MouseInjectionSendInput || caps.MouseBackend == MouseInjectionInjectMouseInput
	switch e.Kind {
	case MouseEventMove:
		if e.Move.Relative && !caps.RelativeMove || !e.Move.Relative && !caps.AbsoluteMove {
			return unsupported(string(mouseSequenceRequirement(e)))
		}
		if (windows || caps.MouseBackend == MouseInjectionUInput) && (!fitsInt32(e.Move.X) || !fitsInt32(e.Move.Y)) {
			return unsupported("mouse axes must fit int32")
		}
	case MouseEventButton:
		if !caps.MouseButtons {
			return unsupported("mouse buttons")
		}
	case MouseEventWheel, MouseEventHWheel:
		if !caps.MouseButtons {
			return unsupported("mouse wheel")
		}
		detents := caps.MouseBackend == MouseInjectionCGEvent || caps.MouseBackend == MouseInjectionUInput
		if windows && !fitsInt32(e.Delta) || detents && !fitsInt32(e.Delta/WheelDelta) {
			return unsupported("mouse wheel delta out of range")
		}
	}
	return nil
}

func fitsInt32(n int) bool { return n >= math.MinInt32 && n <= math.MaxInt32 }

func (caps Capabilities) checkKeyboard(e KeyboardEvent) error {
	if err := validateKeyboardEvent(e); err != nil || e.Kind == KeyboardEventPause {
		return err
	}
	if caps.KeyboardBackend == KeyboardInjectionHID {
		_, err := hidKeyUsage(e)
		return err
	}
	if e.Kind == KeyboardEventText {
		if !caps.UnicodeText {
			return unsupported("Unicode text")
		}
		return nil
	}
	if !caps.KeyInput {
		return unsupported("keyboard input")
	}
	if e.Kind == KeyboardEventScanCode {
		if caps.KeyboardBackend == KeyboardInjectionUInput && (e.ScanCode > linuxKeyMax || !linuxUInputKeys[e.ScanCode]) {
			return unsupported(fmt.Sprintf("linux uinput key code %d is not registered", e.ScanCode))
		}
		return nil
	}
	ok := true
	switch caps.KeyboardBackend {
	case KeyboardInjectionCGEvent:
		_, ok = darwinKeyCodes[e.Key]
	case KeyboardInjectionUInput, KeyboardInjectionXDGPortal:
		_, ok = linuxKeyCodes[e.Key]
	case KeyboardInjectionSendInput, KeyboardInjectionInjectKeyboardInput:
		ok = e.Key <= 0xfe
	}
	if !ok {
		return unsupported(fmt.Sprintf("key %#x on %s", uint16(e.Key), caps.KeyboardBackend))
	}
	return nil
}
