package hidbridge

import (
	"context"
	"testing"
)

// A successful decode must match the session, sequence and command even
// when reads are fragmented or a second frame follows the first.
func FuzzResponse(f *testing.F) {
	const id, seq = 0x0102030405060708, 42
	f.Add(frame(id, seq, Command{kind: ack, data: []byte{move, 0}}), byte(move), byte(1))
	f.Add(frame(id, seq, Command{kind: version, data: []byte{major, minor, 0x3f, 0, 0}}), byte(ping), byte(3))
	f.Add(frame(id, seq+1, Command{kind: ack, data: []byte{move, 0}}), byte(move), byte(2))
	f.Add([]byte{marker, 0xff}, byte(move), byte(0))
	f.Fuzz(func(t *testing.T, b []byte, kind, fragment byte) {
		p := &fakePort{reply: b, fragment: int(fragment)}
		status, err := response(context.Background(), p, id, seq, kind)
		if err != nil {
			return
		}
		used := len(b) - len(p.reply)
		if used < 18 || used != int(b[1])+3 || b[0] != marker || crc8(b[1:used-1]) != b[used-1] {
			t.Fatalf("invalid frame: %x", b[:used])
		}
		if kind == ping {
			if used != 21 || b[2] != version || b[15] != major || b[17]&0x3f != 0x3f || status != b[19] {
				t.Fatal("invalid handshake")
			}
		} else if used != 18 || b[2] != ack || b[15] != kind || status != b[16] {
			t.Fatal("invalid acknowledgment")
		}
		for _, wrong := range []*fakePort{{reply: b}, {reply: b, fragment: 1}} {
			if _, err := response(context.Background(), wrong, id+uint64(wrong.fragment), seq+1-uint32(wrong.fragment), kind); err == nil {
				t.Fatal("accepted mismatched session or sequence")
			}
		}
	})
}
