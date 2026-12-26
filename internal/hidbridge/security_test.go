package hidbridge

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSecurityRejectsCrossSessionReplay(t *testing.T) {
	// Same command and sequence, different session. Even a valid fresh ACK
	// behind the replay must not turn ambiguous input into a success.
	ctx := context.Background()
	p := new(fakePort)
	first := openFake(t, p)
	if _, err := first.Send(ctx, Key(4, true)); err != nil {
		t.Fatal(err)
	}
	stale := frame(first.id, 1, Command{kind: ack, data: []byte{key, 0}})
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	p = new(fakePort)
	next := openFake(t, p)
	p.respond = func(_, fresh []byte) []byte {
		return append(stale, fresh...)
	}
	maybe, err := next.Send(ctx, Key(4, true))
	if !maybe || !errors.Is(err, errFrame) || !errors.Is(err, ErrDisconnected) {
		t.Fatalf("replayed ACK: uncertain=%t err=%v", maybe, err)
	}
	if _, err := next.Send(ctx, Key(4, false)); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("session survived replay: %v", err)
	}
	if len(p.sent) != 2 || p.closeCount != 1 || len(p.reply) != len(stale) {
		t.Fatal("retried input, read past the replay, or kept the port open")
	}
}

func TestSecurityRequiresAllCompanionCapabilities(t *testing.T) {
	// The protocol requires all six capabilities independently. Extra
	// features and a newer minor version cannot substitute for any of them.
	for bit := 0; bit < 6; bit++ {
		p := &fakePort{respond: func(_, reply []byte) []byte {
			reply[16] = 1
			reply[17], reply[18] = 0xff&^(1<<bit), 0xff
			return recalc(reply)
		}}
		s, err := connect(context.Background(), p, time.Second, time.Hour)
		if s != nil {
			_ = s.Close()
			t.Fatalf("opened with missing capability bit %d", bit)
		}
		if !errors.Is(err, ErrIncompatible) || len(p.sent) != 1 || p.closeCount != 1 {
			t.Fatalf("missing bit %d: err=%v frames=%d closes=%d", bit, err, len(p.sent), p.closeCount)
		}
	}
}
