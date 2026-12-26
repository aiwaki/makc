package hidbridge

import "golang.org/x/sys/unix"

const getTermios = unix.TIOCGETA
const setTermios = unix.TIOCSETA

func configure(fd int, raw *unix.Termios) error {
	raw.Ispeed, raw.Ospeed = unix.B115200, unix.B115200
	if err := unix.IoctlSetTermios(fd, setTermios, raw); err != nil {
		return err
	}
	return unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, unix.TCIOFLUSH)
}
