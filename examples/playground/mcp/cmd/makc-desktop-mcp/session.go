package main

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"sync"
	"time"
)

// The native action helpers are short-lived. One additional, windowless
// helper listens between calls and latches transitions until the next check.
// Its private pipe carries no window, action, or input data.
type sessionWatch struct {
	helper string
	mu     sync.Mutex // also serializes shutdown with any outstanding check
	closed bool
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    io.ReadCloser
}

func (w *sessionWatch) start() error {
	cmd := observerCommand(context.Background(), w.helper, "--watch-session")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	w.cmd, w.in, w.out = cmd, in, out
	return nil
}

func (w *sessionWatch) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.cmd != nil {
		w.stop()
	}
}

func (w *sessionWatch) stop() {
	p := w.cmd.Process
	_ = w.in.Close()
	timer := time.AfterFunc(time.Second, func() { _ = p.Kill() })
	_ = w.cmd.Wait()
	timer.Stop()
	w.cmd, w.in, w.out = nil, nil, nil
}

var errSessionWatch = errors.New("desktop session tracking unavailable; take a fresh observation")

func (w *sessionWatch) changed(ctx context.Context) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false, errSessionWatch
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	timeout := 2 * time.Second
	if w.cmd == nil {
		if err := w.start(); err != nil {
			return false, errSessionWatch
		}
		timeout = helperTimeout("--observe")
	}
	probe, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// Never reuse a pipe after cancellation: a delayed reply would belong
	// to the wrong observation. Killing this child also unblocks ReadFull.
	p := w.cmd.Process
	stop := context.AfterFunc(probe, func() { _ = p.Kill() })
	var reply [1]byte
	_, err := w.in.Write([]byte{'?'})
	if err == nil {
		_, err = io.ReadFull(w.out, reply[:])
	}
	if !stop() || probe.Err() != nil || err != nil || (reply[0] != '.' && reply[0] != '!') {
		w.stop()
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, errSessionWatch
	}
	return reply[0] == '!', nil
}

type sessionCheck func(context.Context) (bool, error)

// Only a new first page can cross a session boundary. A change during
// capture also discards that capture, even if the UI looks identical.
func (s *observations) checkSession(ctx context.Context, stale error) error {
	if s.check == nil {
		s.latest, s.page = nil, nil
		return errSessionWatch
	}
	changed, err := s.check(ctx)
	if err == nil && !changed {
		return nil
	}
	s.latest = nil
	s.page = nil
	if err != nil {
		return err
	}
	return stale
}

var errSessionChanged = errors.New("desktop session changed during capture; start a fresh observation")
