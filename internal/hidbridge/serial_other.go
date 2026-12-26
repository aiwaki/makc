//go:build !linux && !darwin && !windows

package hidbridge

import "fmt"

func openPort(string) (transport, error) {
	return nil, fmt.Errorf("%w: serial transport unavailable on this platform", ErrIncompatible)
}
