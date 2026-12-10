package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxListedWindows = 128
	maxWindowTitle   = 512
	maxSelectionFile = 4096
)

type windowSelection struct {
	PID       int    `json:"pid"`
	Title     string `json:"title"`
	WindowID  uint32 `json:"windowID"`
	StartedAt uint64 `json:"processStartUS"`
}

func (s windowSelection) validTarget() bool {
	return s.PID > 0 && s.PID <= math.MaxInt32 && validWindowLabel(s.Title)
}

func (s windowSelection) valid() bool {
	return s.validTarget() && s.WindowID != 0 && s.StartedAt != 0
}

func validWindowLabel(label string) bool {
	return label != "" && len(label) <= maxWindowTitle && utf8.ValidString(label) && !strings.ContainsRune(label, 0)
}

type listedWindow struct {
	windowSelection
	App string `json:"app"`
}

func loadWindowSelection(path string) (windowSelection, error) {
	var s windowSelection
	if !filepath.IsAbs(path) {
		return s, errors.New("--window-file must be an absolute path")
	}
	info, err := os.Stat(path)
	if err != nil {
		return s, fmt.Errorf("open window selection: %w", err)
	}
	if !info.Mode().IsRegular() {
		return s, errors.New("window selection must be a regular file")
	}
	f, err := openSelectionFile(path)
	if err != nil {
		return s, fmt.Errorf("open window selection: %w", err)
	}
	defer f.Close()
	if err := validateSelectionFile(f, info); err != nil {
		return s, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSelectionFile+1))
	if err != nil {
		return s, fmt.Errorf("read window selection: %w", err)
	}
	if len(data) > maxSelectionFile || !utf8.Valid(data) {
		return s, errors.New("invalid window selection size or encoding")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil || !s.valid() {
		return windowSelection{}, errors.New("invalid window selection; create it with select-window")
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		return windowSelection{}, errors.New("unexpected data after the window selection")
	}
	return s, nil
}

func validateSelectionFile(file *os.File, before os.FileInfo) error {
	actual, err := file.Stat()
	if err != nil {
		return fmt.Errorf("stat opened window selection: %w", err)
	}
	if !actual.Mode().IsRegular() {
		return errors.New("window selection must be a regular file")
	}
	if compareSelectionIdentity && !os.SameFile(before, actual) {
		return errors.New("window selection changed while opening; try again")
	}
	return nil
}

func saveWindowSelection(path string, s windowSelection) error {
	if !s.valid() {
		return errors.New("cannot save an invalid window selection")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".makc-window-*")
	if err != nil {
		return fmt.Errorf("create window selection: %w", err)
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(s)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return fmt.Errorf("write window selection: %w", err)
	}
	// Publish only the completed file, without replacing an earlier selection.
	if err := os.Link(f.Name(), path); err != nil {
		return fmt.Errorf("save window selection: %w", err)
	}
	return nil
}

func listWindows(ctx context.Context, helper, app string) ([]listedWindow, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	args := []string{"--list-windows"}
	if app != "" {
		args = append(args, "--app", app)
	}
	cmd := exec.CommandContext(ctx, helper, args...)
	out, diagnostic := &limitedOutput{limit: maxHelperBytes}, &limitedOutput{limit: 1024}
	cmd.Stdout, cmd.Stderr = out, diagnostic
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if msg, ok := strings.CutPrefix(strings.TrimSpace(diagnostic.buf.String()), "makc-observe: "); ok {
			return nil, errors.New(msg)
		}
		return nil, errors.New("could not list visible windows")
	}
	var windows []listedWindow
	if err := json.Unmarshal(out.buf.Bytes(), &windows); err != nil || windows == nil || len(windows) > maxListedWindows {
		return nil, errors.New("invalid window list from the native observer")
	}
	for _, w := range windows {
		if !w.valid() || !validWindowLabel(w.App) {
			return nil, errors.New("invalid entry in the native window list")
		}
	}
	return windows, nil
}

func chooseWindow(input io.Reader, output io.Writer, windows []listedWindow) (windowSelection, error) {
	if len(windows) == 0 {
		return windowSelection{}, errors.New("no matching visible windows")
	}
	for i, w := range windows {
		if _, err := fmt.Fprintf(output, "%3d. %s: %s\n", i+1, strconv.QuoteToGraphic(w.App), strconv.QuoteToGraphic(w.Title)); err != nil {
			return windowSelection{}, err
		}
	}
	if _, err := fmt.Fprint(output, "Select a window by number (Enter to cancel): "); err != nil {
		return windowSelection{}, err
	}
	line, err := bufio.NewReaderSize(input, 64).ReadSlice('\n')
	if errors.Is(err, io.EOF) {
		return windowSelection{}, errors.New("window selection cancelled")
	}
	if err != nil {
		return windowSelection{}, fmt.Errorf("read window choice: %w", err)
	}
	raw := strings.TrimSpace(string(line))
	if raw == "" {
		return windowSelection{}, errors.New("window selection cancelled")
	}
	index, err := strconv.ParseUint(raw, 10, 8)
	if err != nil || index == 0 || index > uint64(len(windows)) {
		return windowSelection{}, errors.New("invalid window number")
	}
	return windows[index-1].windowSelection, nil
}

func runWindowSelector(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("select-window", flag.ContinueOnError)
	output := flags.String("output", "", "absolute path for the new window selection file")
	app := flags.String("app", "", "show only this app name or bundle identifier")
	pid := flags.Int("pid", 0, "list windows in this process (Windows)")
	helper := flags.String("helper", "", "absolute path to makc-observe (default: next to this executable)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !filepath.IsAbs(*output) {
		return errors.New("select-window requires --output <absolute path>")
	}
	if *app != "" && !validWindowLabel(*app) {
		return errors.New("invalid --app filter")
	}
	if runtime.GOOS == "windows" {
		if *pid <= 0 || *pid > math.MaxInt32 || *app != "" {
			return errors.New("on Windows, select-window requires --pid <positive process ID> without --app")
		}
	} else if *pid != 0 {
		return errors.New("--pid is only a select-window filter on Windows")
	}
	if _, err := os.Lstat(*output); err == nil {
		return errors.New("selection file already exists; choose a different --output path")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	input, outputTTY, closeTTY, err := openSelectionTerminal()
	if err != nil {
		return errors.New("select-window requires an interactive terminal")
	}
	defer closeTTY()
	path, err := observerFor(ctx, *helper)
	if err != nil {
		return err
	}
	var windows []listedWindow
	if runtime.GOOS == "windows" {
		windows, err = listWindowsForPID(ctx, path, *pid)
	} else {
		windows, err = listWindows(ctx, path, *app)
	}
	if err != nil {
		return err
	}
	selection, err := chooseWindow(input, outputTTY, windows)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if err := saveWindowSelection(*output, selection); err != nil {
		return err
	}
	_, err = fmt.Fprintf(outputTTY, "Saved window selection to %q\n", *output)
	return err
}

func openSelectionTerminal() (input, output *os.File, close func(), err error) {
	if runtime.GOOS == "windows" {
		input, err = os.Open("CONIN$")
		if err != nil {
			return
		}
		output, err = os.OpenFile("CONOUT$", os.O_WRONLY, 0)
		if err != nil {
			input.Close()
			return
		}
		close = func() { input.Close(); output.Close() }
		return
	}
	input, err = os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return
	}
	return input, input, func() { input.Close() }, nil
}
