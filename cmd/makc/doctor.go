package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"

	"github.com/aiwaki/makc/scenario"
)

type diagnostics struct {
	Version          string   `json:"version"`
	OS               string   `json:"os"`
	Arch             string   `json:"arch"`
	Go               string   `json:"go"`
	DesktopOpened    bool     `json:"desktopOpened"`
	Checks           []string `json:"checks"`
	HeadlessRecovery bool     `json:"headlessRecovery"`
}

func doctor(out io.Writer, asJSON bool) error {
	d := diagnostics{Version: "dev", OS: runtime.GOOS, Arch: runtime.GOARCH, Go: runtime.Version()}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		d.Version = info.Main.Version
	}
	switch d.OS {
	case "linux":
		// Report only presence, never addresses, paths from the environment,
		// session identifiers or the contents of any input device.
		for _, name := range []string{"DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS"} {
			d.Checks = append(d.Checks, fmt.Sprintf("%s set: %t", name, os.Getenv(name) != ""))
		}
		_, err := os.Stat("/dev/uinput")
		d.Checks = append(d.Checks, fmt.Sprintf("/dev/uinput visible: %t (write access not checked)", err == nil),
			"Wayland portal consent not checked; live Wayland not qualified.")
	case "darwin":
		d.Checks = append(d.Checks, "CGEvent: check Accessibility for sending and Input Monitoring for listening in System Settings.")
	case "windows":
		d.Checks = append(d.Checks, "Windows: check the interactive session and target elevation. Observer samples can miss fast moves.")
	default:
		d.Checks = append(d.Checks, "No native desktop backend for this platform.")
	}
	d.Checks = append(d.Checks, "HID: experimental, no hardware probed or qualified.")
	trace, err := scenario.SimulateVirtual(nil, []scenario.Step{{Kind: "mouse", Action: "click", Button: "left"}}, scenario.Fault{Mode: "partial", Accepted: 1})
	if err != nil {
		return err
	}
	d.HeadlessRecovery = trace.Outcome == "failed" && trace.Accepted == 1 && trace.Released == 1 && len(trace.Held) == 0
	if asJSON {
		if err := json.NewEncoder(out).Encode(d); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintf(out, "makc %s, %s/%s, %s\nOffline checks only. Desktop permissions and event delivery not tested.\nHeadless recovery: %t\n", d.Version, d.OS, d.Arch, d.Go, d.HeadlessRecovery); err != nil {
			return err
		}
		for _, check := range d.Checks {
			if _, err := fmt.Fprintln(out, check); err != nil {
				return err
			}
		}
	}
	if !d.HeadlessRecovery {
		return errors.New("headless recovery failed")
	}
	return nil
}
