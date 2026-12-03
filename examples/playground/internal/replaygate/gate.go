// Package replaygate coordinates local process start boundaries. The gate
// carries only lifecycle markers, never input events or observer data.
package replaygate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type Dir string
type Signal string

const (
	Request Signal = "replay-ready"
	Arm     Signal = "observe"
	Release Signal = "replay"
	Abort   Signal = "abort"

	Timeout = 8 * time.Second
)

func (d Dir) Notify(s Signal) error {
	f, err := os.OpenFile(filepath.Join(string(d), string(s)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	return f.Close()
}

func (d Dir) Wait(ctx context.Context, want Signal) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if want != Abort {
			if present, err := d.present(Abort); err != nil {
				return err
			} else if present {
				return errors.New("launcher stopped before release")
			}
		}
		if present, err := d.present(want); err != nil || present {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (d Dir) present(s Signal) (bool, error) {
	_, err := os.Stat(filepath.Join(string(d), string(s)))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
