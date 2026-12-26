package hidbridge

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

const (
	exchangeTimeout   = 500 * time.Millisecond
	heartbeatInterval = 300 * time.Millisecond
)

// Session owns a single negotiated connection. gate serializes heartbeats,
// commands and shutdown, including the final disposition of the transport.
type Session struct {
	port      transport
	id        uint64
	seq       uint32
	timeout   time.Duration
	gate      chan struct{}
	stop      chan struct{}
	done      chan struct{}
	fault     error
	closeOnce sync.Once
	closeErr  error
}

func Open(ctx context.Context, port string) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if port == "" {
		return nil, errors.New("hidbridge: serial port is required")
	}
	p, err := openPort(port)
	if err != nil {
		return nil, fmt.Errorf("hidbridge: open %q: %w", port, err)
	}
	return connect(ctx, p, exchangeTimeout, heartbeatInterval)
}

func connect(ctx context.Context, p transport, timeout, interval time.Duration) (*Session, error) {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, errors.Join(err, p.close())
	}
	s := &Session{
		port: p, id: binary.LittleEndian.Uint64(nonce[:]), timeout: timeout,
		gate: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
	_, err := s.exchange(ctx, Command{kind: ping, data: []byte{major, minor}})
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if s.fault == nil {
			err = errors.Join(err, p.close())
		}
		return nil, fmt.Errorf("hidbridge: handshake: %w", err)
	}
	go s.heartbeat(interval)
	return s, nil
}

func (s *Session) heartbeat(interval time.Duration) {
	defer close(s.done)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			if _, err := s.Send(context.Background(), Command{kind: keepAlive}); err != nil {
				return
			}
		}
	}
}

// Done closes when renewal stops, including during idle periods when the
// client has no input commands to report a broken link.
func (s *Session) Done() <-chan struct{} { return s.done }

// Send reports uncertainty only when an event could have reached the board
// without a definitive response. It never retries input.
func (s *Session) Send(ctx context.Context, c Command) (bool, error) {
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-s.stop:
		return false, ErrDisconnected
	case s.gate <- struct{}{}:
	}
	defer func() { <-s.gate }()
	select {
	case <-s.stop:
		return false, ErrDisconnected
	default:
	}
	if s.fault != nil {
		return false, s.fault
	}
	return s.exchange(ctx, c)
}

// exchange runs under gate, or before the session is published.
func (s *Session) exchange(ctx context.Context, c Command) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.seq == math.MaxUint32 {
		return false, s.disconnect(errors.New("hidbridge: sequence exhausted"))
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	packet := frame(s.id, s.seq, c)
	started := false
	err := transfer(ctx, func(ctx context.Context, b []byte) (int, error) {
		started = true
		return s.port.write(ctx, b)
	}, packet)
	if !started {
		// A missed renewal stops the heartbeat even when the deadline
		// elapsed before the first byte. Do not leave a usable session.
		if c.kind == keepAlive {
			return false, s.disconnect(err)
		}
		return false, err
	}
	var status byte
	if err == nil {
		status, err = response(ctx, s.port, s.id, s.seq, c.kind)
	}
	if err != nil {
		return true, s.disconnect(err)
	}
	s.seq++
	if status == 0 {
		return false, nil
	}
	err = fmt.Errorf("hidbridge: command %#x rejected (status %d)", c.kind, status)
	if status == 1 {
		err = errors.Join(ErrIncompatible, err)
	}
	if status > 6 {
		return true, s.disconnect(errFrame)
	}
	if status >= 4 || c.release || c.kind == ping || c.kind == keepAlive || c.kind == end {
		return false, s.disconnect(err)
	}
	return false, err
}

func (s *Session) disconnect(err error) error {
	s.fault = errors.Join(ErrDisconnected, err, s.port.close())
	return s.fault
}

// Close stops renewal before sending END. Never reconnect for cleanup.
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		close(s.stop)
		<-s.done
		s.gate <- struct{}{}
		defer func() { <-s.gate }()
		if s.fault != nil {
			s.closeErr = s.fault
			return
		}
		_, s.closeErr = s.exchange(context.Background(), Command{kind: end})
		if s.fault == nil {
			s.closeErr = errors.Join(s.closeErr, s.port.close())
		}
	})
	return s.closeErr
}
