package hidbridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"sync"
	"testing"
	"time"
)

type fakePort struct {
	pending, reply []byte
	sent           [][]byte
	fragment       int
	respond        func([]byte, []byte) []byte
	blockWrite     chan struct{}
	blockRead      chan struct{}
	writeErr       error
	closeCount     int
}

func (p *fakePort) write(ctx context.Context, b []byte) (int, error) {
	if p.writeErr != nil {
		p.pending = append(p.pending, b[0])
		return 1, p.writeErr
	}
	if p.blockWrite != nil {
		close(p.blockWrite)
		<-ctx.Done()
		return 0, ctx.Err()
	}
	if p.fragment > 0 {
		b = b[:min(len(b), p.fragment)]
	}
	p.pending = append(p.pending, b...)
	f := p.pending
	if len(f) < 2 || len(f) < int(f[1])+3 {
		return len(b), nil
	}
	p.pending = nil
	if len(f) != int(f[1])+3 || f[0] != marker || crc8(f[1:len(f)-1]) != f[len(f)-1] {
		return 0, errFrame
	}
	p.sent = append(p.sent, f)
	c := Command{kind: ack, data: []byte{f[2], 0}}
	if f[2] == ping {
		c = Command{kind: version, data: []byte{1, 0, 0x3f, 0, 0}}
	}
	p.reply = frame(binary.LittleEndian.Uint64(f[3:]), binary.LittleEndian.Uint32(f[11:]), c)
	if p.respond != nil {
		p.reply = p.respond(f, p.reply)
	}
	return len(b), nil
}

func (p *fakePort) read(ctx context.Context, b []byte) (int, error) {
	if p.blockRead != nil {
		close(p.blockRead)
		<-ctx.Done()
		return 0, ctx.Err()
	}
	if p.fragment > 0 {
		b = b[:min(len(b), p.fragment)]
	}
	if len(p.reply) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(b, p.reply)
	p.reply = p.reply[n:]
	return n, nil
}

func (p *fakePort) close() error {
	p.closeCount++
	return nil
}

func recalc(b []byte) []byte {
	b[len(b)-1] = crc8(b[1 : len(b)-1])
	return b
}

func openFake(t *testing.T, p *fakePort) *Session {
	t.Helper()
	s, err := connect(context.Background(), p, time.Second, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestGoldenFrames(t *testing.T) {
	if crc8([]byte("123456789")) != 0xf4 {
		t.Fatal("wrong CRC-8/SMBUS")
	}
	for _, tt := range []struct {
		c    Command
		seq  uint32
		want string
	}{
		{Command{kind: ping, data: []byte{1, 0}}, 0, "a50f010102030405060708000000000100a2"},
		{Command{kind: version, data: []byte{1, 0, 63, 0, 0}}, 0, "a5128101020304050607080000000001003f000035"},
		{Move(-1, 1), 1, "a51110010203040506070801000000ffff010033"},
		{Command{kind: ack, data: []byte{move, 0}}, 1, "a50f8001020304050607080100000010007d"},
	} {
		got := hex.EncodeToString(frame(0x0807060504030201, tt.seq, tt.c))
		if got != tt.want {
			t.Fatalf("%s != %s", got, tt.want)
		}
	}
}

func TestFragmentedSession(t *testing.T) {
	p := &fakePort{fragment: 1}
	ctx, cancel := context.WithCancel(context.Background())
	s, err := connect(ctx, p, time.Second, time.Hour)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []Command{Move(-32768, 32767), Button(16, true), Wheel(true, -1), Key(4, true), Key(4, false), Button(16, false)} {
		if uncertain, err := s.Send(context.Background(), cmd); err != nil || uncertain {
			t.Fatalf("send: %v %v", uncertain, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	want := [][]byte{{ping, 1, 0}, {move, 0, 128, 255, 127}, {buttons, 16, 16}, {wheel, 1, 255, 255}, {key, 4, 1}, {key, 4, 0}, {buttons, 16, 0}, {end}}
	if len(p.sent) != len(want) {
		t.Fatalf("%d frames", len(p.sent))
	}
	for i, f := range p.sent {
		if !bytes.Equal(f[3:11], p.sent[0][3:11]) || binary.LittleEndian.Uint32(f[11:]) != uint32(i) ||
			!bytes.Equal(append([]byte{f[2]}, f[15:len(f)-1]...), want[i]) {
			t.Fatalf("frame %d: %x", i, f)
		}
	}
}

func TestNegotiation(t *testing.T) {
	for _, tt := range []struct {
		name  string
		index int
		value byte
		want  error
	}{
		{"wrong major", 15, 2, ErrIncompatible},
		{"missing watchdog", 17, 0x2f, ErrIncompatible},
		{"no physical enable", 17, 0x1f, ErrIncompatible},
		{"missing keys", 17, 0x37, ErrIncompatible},
		{"disarmed", 19, 4, ErrDisconnected},
		{"wrong type", 2, ack, errFrame},
		{"new minor", 16, 1, nil},
		{"extra features", 18, 0x80, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakePort{respond: func(f, r []byte) []byte {
				if f[2] == ping {
					r[tt.index] = tt.value
				}
				return recalc(r)
			}}
			s, err := connect(context.Background(), p, time.Second, time.Hour)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
			if s != nil {
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if p.closeCount != 1 || tt.want != nil && len(p.sent) != 1 {
				t.Fatal("negotiation leaked a port or sent input")
			}
		})
	}
}

func TestAmbiguousReplyEndsSession(t *testing.T) {
	for name, damage := range map[string]func([]byte) []byte{
		"bad CRC":        func(r []byte) []byte { r[len(r)-1] ^= 1; return r },
		"bad marker":     func(r []byte) []byte { r[0]++; return r },
		"short":          func(r []byte) []byte { r[1] = 0; return r },
		"large":          func(r []byte) []byte { r[1] = 255; return r },
		"truncated":      func(r []byte) []byte { return r[:len(r)-2] },
		"extra":          func(r []byte) []byte { r[1]++; return recalc(append(r, 0)) },
		"stale session":  func(r []byte) []byte { r[3]++; return recalc(r) },
		"stale sequence": func(r []byte) []byte { r[11]--; return recalc(r) },
		"wrong type":     func(r []byte) []byte { r[2]++; return recalc(r) },
		"wrong request":  func(r []byte) []byte { r[15]++; return recalc(r) },
		"unknown status": func(r []byte) []byte { r[16] = 255; return recalc(r) },
	} {
		t.Run(name, func(t *testing.T) {
			p := new(fakePort)
			s := openFake(t, p)
			p.respond = func(_, r []byte) []byte { return damage(r) }
			maybe, err := s.Send(context.Background(), Key(4, true))
			if !maybe || !errors.Is(err, ErrDisconnected) {
				t.Fatalf("uncertain=%t err=%v", maybe, err)
			}
			if maybe, err = s.Send(context.Background(), Key(4, false)); maybe || !errors.Is(err, ErrDisconnected) {
				t.Fatalf("cleanup %t %v", maybe, err)
			}
			if !errors.Is(s.Close(), ErrDisconnected) || len(p.sent) != 2 || p.closeCount != 1 {
				t.Fatal("retried input or leaked port")
			}
		})
	}
}

func TestDefiniteNACKAndRefusedRelease(t *testing.T) {
	p := new(fakePort)
	s := openFake(t, p)
	p.respond = func(_, r []byte) []byte { r[16] = 3; return recalc(r) }
	if maybe, err := s.Send(context.Background(), Key(5, true)); maybe || err == nil || errors.Is(err, ErrDisconnected) {
		t.Fatalf("rejection %t %v", maybe, err)
	}
	if maybe, err := s.Send(context.Background(), Key(4, false)); maybe || !errors.Is(err, ErrDisconnected) {
		t.Fatalf("release %t %v", maybe, err)
	}
	if len(p.sent) != 3 || p.sent[2][11] != 2 || p.closeCount != 1 {
		t.Fatal("refusal must consume seq and stop renewal")
	}
}

func TestCancellationAndTimeout(t *testing.T) {
	for _, write := range []bool{false, true} {
		for _, timeout := range []bool{false, true} {
			p := new(fakePort)
			s := openFake(t, p)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if maybe, err := s.Send(ctx, Move(1, 2)); maybe || !errors.Is(err, context.Canceled) || len(p.sent) != 1 {
				t.Fatal("pre-canceled input")
			}
			ctx, cancel = context.WithCancel(context.Background())
			started := make(chan struct{})
			if write {
				p.blockWrite = started
			} else {
				p.blockRead = started
			}
			want := context.Canceled
			if timeout {
				s.timeout = 30 * time.Millisecond
				want = context.DeadlineExceeded
			}
			result := make(chan error, 1)
			go func() {
				maybe, err := s.Send(ctx, Key(4, true))
				if !maybe {
					err = errors.New("expected uncertain delivery")
				}
				result <- err
			}()
			<-started
			if !timeout {
				cancel()
			}
			select {
			case err := <-result:
				if !errors.Is(err, want) || !errors.Is(err, ErrDisconnected) {
					t.Errorf("got %v, want %v", err, want)
				}
			case <-time.After(2 * time.Second):
				t.Error("blocked transfer did not stop")
			}
			cancel()
		}
	}
}

func TestPartialWriteClosesWithoutRetry(t *testing.T) {
	p := new(fakePort)
	s := openFake(t, p)
	p.writeErr = io.ErrClosedPipe
	maybe, err := s.Send(context.Background(), Button(1, true))
	if !maybe || !errors.Is(err, io.ErrClosedPipe) || !errors.Is(err, ErrDisconnected) {
		t.Fatalf("partial write: uncertain=%t err=%v", maybe, err)
	}
	if !errors.Is(s.Close(), io.ErrClosedPipe) || len(p.pending) != 1 || len(p.sent) != 1 || p.closeCount != 1 {
		t.Fatal("sent more bytes or lost the original fault")
	}
}

func TestHeartbeatFailureStopsRenewal(t *testing.T) {
	p := &fakePort{respond: func(f, r []byte) []byte {
		if f[2] == keepAlive {
			r[len(r)-1] ^= 1
		}
		return r
	}}
	s, err := connect(context.Background(), p, time.Second, 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case <-s.done:
	case <-time.After(time.Second):
		t.Fatal("heartbeat did not stop after a corrupt ACK")
	}
	if maybe, err := s.Send(context.Background(), Key(4, true)); maybe ||
		!errors.Is(err, ErrDisconnected) || !errors.Is(err, errFrame) {
		t.Fatalf("send after heartbeat failure: uncertain=%t err=%v", maybe, err)
	}
	if !errors.Is(s.Close(), ErrDisconnected) || len(p.sent) != 2 || p.closeCount != 1 {
		t.Fatal("renewed a failed lease or sent END after losing the link")
	}
}

func TestHeartbeatAndConcurrentClose(t *testing.T) {
	seen := make(chan struct{}, 1)
	p := &fakePort{respond: func(f, r []byte) []byte {
		if f[2] == keepAlive {
			select {
			case seen <- struct{}{}:
			default:
			}
		}
		return r
	}}
	s, err := connect(context.Background(), p, time.Second, 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-seen:
	case <-time.After(time.Second):
		t.Fatal("no keepalive")
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := s.Send(context.Background(), Move(1, 1)); !errors.Is(err, ErrDisconnected) {
		t.Fatal(err)
	}
	if p.closeCount != 1 || p.sent[len(p.sent)-1][2] != end {
		t.Fatal("expected a single orderly shutdown")
	}
}

func TestConcurrentCloseDuringExchange(t *testing.T) {
	p := new(fakePort)
	s := openFake(t, p)
	p.blockRead = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		maybe, err := s.Send(ctx, Key(4, true))
		if !maybe {
			err = errors.New("lost pending press")
		}
		result <- err
	}()
	<-p.blockRead
	closed := make(chan error, 8)
	for i := 0; i < cap(closed); i++ {
		go func() { closed <- s.Close() }()
	}
	<-s.stop
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) || !errors.Is(err, ErrDisconnected) {
		t.Fatalf("interrupted press: %v", err)
	}
	for i := 0; i < cap(closed); i++ {
		if err := <-closed; !errors.Is(err, context.Canceled) || !errors.Is(err, ErrDisconnected) {
			t.Fatalf("Close lost the exchange failure: %v", err)
		}
	}
	if p.closeCount != 1 || len(p.sent) != 2 {
		t.Fatal("duplicate close or write after an unacknowledged press")
	}
}

func TestHeartbeatTimeoutBeforeWriteInvalidatesSession(t *testing.T) {
	p := new(fakePort)
	s := openFake(t, p)
	s.timeout = 0
	maybe, err := s.Send(context.Background(), Command{kind: keepAlive})
	if maybe || !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrDisconnected) ||
		p.closeCount != 1 || len(p.sent) != 1 {
		t.Fatalf("failed renewal left the session usable: %v", err)
	}
}

func TestHandshakeTimeoutAndSequenceExhaustion(t *testing.T) {
	p := &fakePort{blockRead: make(chan struct{})}
	if s, err := connect(context.Background(), p, 20*time.Millisecond, time.Hour); s != nil || !errors.Is(err, context.DeadlineExceeded) || p.closeCount != 1 {
		t.Fatalf("handshake %v", err)
	}
	p = new(fakePort)
	s := openFake(t, p)
	s.seq = math.MaxUint32
	if maybe, err := s.Send(context.Background(), Move(1, 1)); maybe || !errors.Is(err, ErrDisconnected) || len(p.sent) != 1 {
		t.Fatal("sequence wrapped")
	}
}
