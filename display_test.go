package makc

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestDisplayImageMapping(t *testing.T) {
	left := Display{Origin: Point{-1440, -200}, Size: Point{1440, 900}}
	for _, tc := range []struct{ pixel, size, want Point }{
		{Point{}, Point{2880, 1800}, left.Origin},
		{Point{2879, 1799}, Point{2880, 1800}, Point{-1, 699}},
		{Point{720, 450}, Point{1440, 900}, Point{-720, 250}},
		{Point{500, 100}, Point{1000, 900}, Point{-720, -100}},
		{Point{1, 1}, Point{3, 7}, Point{-960, -72}},
	} {
		got, err := left.PointFromImage(tc.pixel, tc.size)
		if err != nil || got != tc.want || !left.Contains(got) {
			t.Fatalf("%+v => %v, %v", tc, got, err)
		}
	}
	for _, p := range []Point{{-1441, 0}, {0, 0}, {-1, 700}, {-1, -201}} {
		if left.Contains(p) {
			t.Fatalf("included %v", p)
		}
	}
	for _, p := range []Point{{-1, 0}, {1, 0}, {0, 1}, {0, -1}} {
		if _, err := left.PointFromImage(p, Point{1, 1}); err == nil {
			t.Fatalf("accepted %v", p)
		}
	}
	for _, d := range []Display{{}, {Size: Point{-1, 1}}, {Origin: Point{math.MaxInt32, 0}, Size: Point{2, 1}}} {
		if _, err := d.PointFromImage(Point{}, Point{1, 1}); err == nil {
			t.Fatalf("accepted %v", d)
		}
	}
	if _, err := left.PointFromImage(Point{}, Point{}); err == nil {
		t.Fatal("accepted empty image")
	}
	huge := Display{Size: Point{math.MaxInt32, 1}}
	last := Point{math.MaxInt32 - 1, 0}
	if got, err := huge.PointFromImage(last, huge.Size); got != last || err != nil {
		t.Fatalf("overflow: %v %v", got, err)
	}
}

type displayBackend struct {
	*testInputBackend
	list []Display
}

func (b *displayBackend) displays(context.Context) ([]Display, error) { return b.list, nil }

func TestDisplaysSnapshot(t *testing.T) {
	main := Display{Size: Point{1200, 900}, Primary: true}
	other := Display{Origin: Point{-500, 0}, Size: Point{500, 400}}
	b := &displayBackend{&testInputBackend{}, []Display{other, main}}
	c := newClient(b)
	defer c.Close()
	got, err := c.Mouse.Displays(nil)
	if err != nil || len(got) != 2 || got[0] != main || got[1] != other {
		t.Fatalf("%v %v", got, err)
	}
	got[1].Size.X = 0
	if b.list[0] != other || b.list[1] != main {
		t.Fatal("mutated backend geometry")
	}
	b.list = nil
	if _, err := c.Mouse.Displays(nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("no active displays: %v", err)
	}
	for _, list := range [][]Display{{other}, {main, main}, {main, {}}} {
		b.list = list
		if _, err := c.Mouse.Displays(nil); err == nil {
			t.Fatalf("accepted %v", list)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Mouse.Displays(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	c.Close()
	if _, err := c.Mouse.Displays(nil); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	headless, _ := NewTestClient(nil)
	defer headless.Close()
	if _, err := headless.Mouse.Displays(nil); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
}
