package hidbridge

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type serialPort struct {
	handle windows.Handle
}

func portName(port string) (string, error) {
	const prefix = "\\\\.\\"
	name := strings.ToUpper(strings.TrimPrefix(port, prefix))
	number, ok := strings.CutPrefix(name, "COM")
	n, err := strconv.ParseUint(number, 10, 16)
	if !ok || err != nil || n == 0 || number[0] == '0' {
		return "", errors.New("expected a serial port such as COM10")
	}
	return prefix + name, nil
}

func openPort(port string) (transport, error) {
	name, err := portName(port)
	if err != nil {
		return nil, err
	}
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	p := &serialPort{handle: h}
	if err := p.configure(); err != nil {
		return nil, errors.Join(err, p.close())
	}
	return p, nil
}

// x/sys supplies DCB masks, not the unshifted Win32 field values.
const serialFlags = 1 | windows.DTR_CONTROL_ENABLE | windows.RTS_CONTROL_ENABLE

func (p *serialPort) configure() error {
	var dcb windows.DCB
	dcb.DCBlength = uint32(unsafe.Sizeof(dcb))
	if err := windows.GetCommState(p.handle, &dcb); err != nil {
		return err
	}
	dcb.BaudRate, dcb.ByteSize = windows.CBR_115200, 8
	dcb.Parity, dcb.StopBits = windows.NOPARITY, windows.ONESTOPBIT
	dcb.Flags = serialFlags
	if err := windows.SetCommState(p.handle, &dcb); err != nil {
		return err
	}
	// The exchange context normally cancels first. Also bound driver waits.
	timeouts := windows.CommTimeouts{ReadTotalTimeoutConstant: 1000, WriteTotalTimeoutConstant: 1000}
	if err := windows.SetCommTimeouts(p.handle, &timeouts); err != nil {
		return err
	}
	return windows.PurgeComm(p.handle, windows.PURGE_RXCLEAR|windows.PURGE_TXCLEAR)
}

func (p *serialPort) close() error { return windows.CloseHandle(p.handle) }

func (p *serialPort) read(ctx context.Context, b []byte) (int, error) {
	return p.io(ctx, b, windows.ReadFile)
}

func (p *serialPort) write(ctx context.Context, b []byte) (int, error) {
	return p.io(ctx, b, windows.WriteFile)
}

func (p *serialPort) io(ctx context.Context, b []byte,
	start func(windows.Handle, []byte, *uint32, *windows.Overlapped) error) (int, error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	op := &windows.Overlapped{HEvent: event}
	var n uint32
	err = start(p.handle, b, &n, op)
	if err == windows.ERROR_IO_PENDING {
		// Arm cancellation only after submission. Drain both completion and
		// cancellation before the handle or overlapped storage can be reused.
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			_ = windows.CancelIoEx(p.handle, op)
			close(done)
		})
		err = windows.GetOverlappedResult(p.handle, op, &n, true)
		if !stop() {
			<-done
		}
		runtime.KeepAlive(b)
		if err != nil && ctx.Err() != nil {
			err = errors.Join(ctx.Err(), err)
		}
	}
	return int(n), err
}
