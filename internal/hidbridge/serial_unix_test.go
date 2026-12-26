//go:build darwin || linux

package hidbridge

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestSerialPseudoTerminal(t *testing.T) {
	master, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(master)
	path := slavePath(t, master)
	p, err := openPort(path)
	if err != nil {
		t.Fatal(err)
	}
	peer := &serialPort{fd: master}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	func() {
		defer func() {
			if err := p.close(); err != nil {
				t.Error(err)
			}
		}()
		want := []byte{0xa5, 0, 3, 10, 13, 17, 19, 255}
		for _, pair := range [][2]transport{{p, peer}, {peer, p}} {
			if err := transfer(ctx, pair[0].write, want); err != nil {
				t.Fatal(err)
			}
			got := make([]byte, len(want))
			if err := transfer(ctx, pair[1].read, got); err != nil || !bytes.Equal(got, want) {
				t.Fatalf("raw transfer %x %v", got, err)
			}
		}
		wait, stop := context.WithTimeout(ctx, 20*time.Millisecond)
		defer stop()
		if _, err := p.read(wait, make([]byte, 1)); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("idle read: %v", err)
		}
		// Leave a stale response queued as the next opener would find it.
		if err := transfer(ctx, peer.write, []byte{0xa5, 0x0f, 0x80}); err != nil {
			t.Fatal(err)
		}
		fd := p.(*serialPort).fd
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		if n, err := unix.Poll(fds, 500); err != nil || n != 1 {
			t.Fatalf("stale response not queued: %d %v", n, err)
		}
		raw, err := unix.IoctlGetTermios(fd, getTermios)
		if err != nil {
			t.Fatal(err)
		}
		if err := configure(fd, raw); err != nil {
			t.Fatal(err)
		}
		if n, err := unix.Poll(fds, 0); err != nil || n != 0 {
			t.Fatalf("stale response after configuration: %d %v", n, err)
		}
	}()
	p, err = openPort(path)
	if err != nil {
		t.Fatalf("reopen after close: %v", err)
	}
	if err := p.close(); err != nil {
		t.Fatal(err)
	}
}
