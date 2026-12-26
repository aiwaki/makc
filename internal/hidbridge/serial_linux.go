package hidbridge

import "golang.org/x/sys/unix"

const getTermios = unix.TCGETS
const setTermios = unix.TCSETS

func configure(fd int, raw *unix.Termios) error {
	raw.Cflag |= unix.B115200
	if err := unix.IoctlSetTermios(fd, setTermios, raw); err != nil {
		return err
	}
	return unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIOFLUSH)
}
