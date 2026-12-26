// Package hidbridge implements the private controller side of the makc
// companion protocol. It does not open a desktop input backend.
package hidbridge

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	marker       = 0xa5
	maxBody      = 32
	prefix       = 12 // session ID + sequence, excluding type
	major        = 1
	minor        = 0
	requiredCaps = 0x003f

	ping      = 0x01
	keepAlive = 0x02
	end       = 0x03
	move      = 0x10
	buttons   = 0x11
	wheel     = 0x12
	key       = 0x13
	ack       = 0x80
	version   = 0x81
)

var (
	ErrIncompatible = errors.New("hidbridge: incompatible companion")
	ErrDisconnected = errors.New("hidbridge: session disconnected")
	errFrame        = errors.New("hidbridge: invalid response")
)

// Command represents one logical event. The session assigns its sequence.
type Command struct {
	kind    byte
	data    []byte
	release bool
}

func Move(x, y int16) Command {
	b := binary.LittleEndian.AppendUint16(nil, uint16(x))
	return Command{kind: move, data: binary.LittleEndian.AppendUint16(b, uint16(y))}
}

func Button(mask byte, down bool) Command {
	value := byte(0)
	if down {
		value = mask
	}
	return Command{kind: buttons, data: []byte{mask, value}, release: !down}
}

func Wheel(horizontal bool, detents int16) Command {
	axis := byte(0)
	if horizontal {
		axis = 1
	}
	return Command{kind: wheel, data: binary.LittleEndian.AppendUint16([]byte{axis}, uint16(detents))}
}

func Key(usage byte, down bool) Command {
	state := byte(0)
	if down {
		state = 1
	}
	return Command{kind: key, data: []byte{usage, state}, release: !down}
}

func crc8(b []byte) byte {
	var crc byte
	for _, v := range b {
		crc ^= v
		for i := 0; i < 8; i++ {
			if crc&0x80 != 0 {
				crc = crc<<1 ^ 0x07
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func frame(id uint64, seq uint32, c Command) []byte {
	b := []byte{marker, byte(1 + prefix + len(c.data)), c.kind}
	b = binary.LittleEndian.AppendUint64(b, id)
	b = binary.LittleEndian.AppendUint32(b, seq)
	b = append(b, c.data...)
	return append(b, crc8(b[1:]))
}

type transport interface {
	read(context.Context, []byte) (int, error)
	write(context.Context, []byte) (int, error)
	close() error
}

func transfer(ctx context.Context, op func(context.Context, []byte) (int, error), b []byte) error {
	for len(b) != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := op(ctx, b)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(b) {
			return io.ErrNoProgress
		}
		b = b[n:]
	}
	return nil
}

// response returns a definitive board status only for an intact, matching
// reply. All other outcomes are ambiguous once transmission has started.
func response(ctx context.Context, port transport, id uint64, seq uint32, kind byte) (byte, error) {
	var buf [maxBody + 3]byte
	if err := transfer(ctx, port.read, buf[:2]); err != nil {
		return 0, err
	}
	length := int(buf[1])
	if buf[0] != marker || length < 1+prefix || length > maxBody {
		return 0, errFrame
	}
	b := buf[:length+3]
	if err := transfer(ctx, port.read, b[2:]); err != nil {
		return 0, err
	}
	if crc8(b[1:len(b)-1]) != b[len(b)-1] || binary.LittleEndian.Uint64(b[3:]) != id ||
		binary.LittleEndian.Uint32(b[11:]) != seq {
		return 0, errFrame
	}
	data := b[3+prefix : len(b)-1]
	if kind == ping {
		if b[2] != version || len(data) != 5 {
			return 0, errFrame
		}
		if data[0] != major || binary.LittleEndian.Uint16(data[2:])&requiredCaps != requiredCaps {
			return 0, fmt.Errorf("%w: version %d.%d, capabilities %#x", ErrIncompatible, data[0], data[1], binary.LittleEndian.Uint16(data[2:]))
		}
		return data[4], nil
	}
	if b[2] != ack || len(data) != 2 || data[0] != kind {
		return 0, errFrame
	}
	return data[1], nil
}
