//go:build linux || darwin

package hidbridge

import (
	"context"
	"errors"
	"io"

	"golang.org/x/sys/unix"
)

type serialPort struct {
	fd    int
	saved *unix.Termios
}

func openPort(path string) (transport, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	saved, err := unix.IoctlGetTermios(fd, getTermios)
	if err == nil {
		err = unix.IoctlSetInt(fd, unix.TIOCEXCL, 0)
	}
	if err != nil {
		return nil, errors.Join(err, unix.Close(fd))
	}
	p := &serialPort{fd, saved}
	raw := &unix.Termios{Cflag: unix.CS8 | unix.CREAD | unix.CLOCAL}
	raw.Cc[unix.VMIN] = 1
	if err := configure(fd, raw); err != nil {
		return nil, errors.Join(err, p.close())
	}
	return p, nil
}

func (p *serialPort) close() error {
	return errors.Join(unix.IoctlSetTermios(p.fd, setTermios, p.saved),
		unix.IoctlSetInt(p.fd, unix.TIOCNXCL, 0), unix.Close(p.fd))
}

func (p *serialPort) read(ctx context.Context, b []byte) (int, error) {
	return p.io(ctx, b, unix.POLLIN, unix.Read)
}

func (p *serialPort) write(ctx context.Context, b []byte) (int, error) {
	return p.io(ctx, b, unix.POLLOUT, unix.Write)
}

func (p *serialPort) io(ctx context.Context, b []byte, event int16, op func(int, []byte) (int, error)) (int, error) {
	fds := []unix.PollFd{{Fd: int32(p.fd), Events: event}}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		// Limit idle cancellation latency without a helper goroutine or
		// racing a close against a recycled descriptor.
		n, err := unix.Poll(fds, 10)
		if err == unix.EINTR || err == nil && n == 0 {
			continue
		}
		if err != nil {
			return 0, err
		}
		if fds[0].Revents&event == 0 {
			return 0, io.ErrUnexpectedEOF
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err = op(p.fd, b)
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err == nil && n == 0 {
			return 0, io.ErrUnexpectedEOF
		}
		return n, err
	}
}
