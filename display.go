package makc

import (
	"context"
	"fmt"
	"math"
	"slices"
)

// Display describes one addressable surface in absolute pointer coordinates.
// Origin may be negative. Size is measured in the same units as Origin,
// not necessarily in physical pixels. Use keyed literals.
type Display struct {
	Origin  Point
	Size    Point
	Primary bool
}

func validAxis(origin, size int) bool {
	return origin >= math.MinInt32 && origin <= math.MaxInt32 &&
		size > 0 && size <= math.MaxInt32 && int64(origin)+int64(size)-1 <= math.MaxInt32
}

func (d Display) valid() bool {
	return validAxis(d.Origin.X, d.Size.X) && validAxis(d.Origin.Y, d.Size.Y)
}

// Contains reports whether p lies inside d, excluding its right and bottom edges.
func (d Display) Contains(p Point) bool {
	return d.valid() && p.X >= d.Origin.X && p.Y >= d.Origin.Y &&
		int64(p.X) < int64(d.Origin.X)+int64(d.Size.X) &&
		int64(p.Y) < int64(d.Origin.Y)+int64(d.Size.Y)
}

// PointFromImage maps a zero-based pixel in an uncropped image of this
// display to desktop coordinates. Each axis is scaled independently, rounding
// down. The image must have the same orientation as the display. Dimensions
// and desktop coordinates must fit signed 32-bit values. No input is sent.
func (d Display) PointFromImage(pixel, imageSize Point) (Point, error) {
	if !d.valid() || !(Display{Size: imageSize}).Contains(pixel) {
		return Point{}, fmt.Errorf("makc: invalid display, image size or pixel outside image")
	}
	return Point{
		X: d.Origin.X + int(int64(pixel.X)*int64(d.Size.X)/int64(imageSize.X)),
		Y: d.Origin.Y + int(int64(pixel.Y)*int64(d.Size.Y)/int64(imageSize.Y)),
	}, nil
}

type displayProvider interface {
	displays(context.Context) ([]Display, error)
}

// Displays returns a fresh snapshot with the primary surface first. The
// order of other surfaces is not stable. On Windows, use WithMouseMotion
// with MouseMotionVirtualDesk for absolute moves outside the primary.
// X11 exposes its root screen as one surface; a selected portal monitor
// has its own local origin. Backends without geometry and sessions with
// no active display return an error matching ErrUnsupported.
func (m *Mouse) Displays(ctx context.Context) ([]Display, error) {
	release, err := m.acquireBackend(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	provider, ok := m.client.backend.(displayProvider)
	if !ok {
		return nil, unsupported("display geometry")
	}
	ctx, stop := m.client.operationContext(ctx)
	defer stop()
	displays, err := provider.displays(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(displays) == 0 {
		return nil, unsupported("no active display in this session")
	}
	primary := -1
	for i, d := range displays {
		if !d.valid() || (d.Primary && primary >= 0) {
			return nil, fmt.Errorf("makc: inconsistent display geometry")
		}
		if d.Primary {
			primary = i
		}
	}
	if primary < 0 {
		return nil, fmt.Errorf("makc: no primary display available")
	}
	out := slices.Clone(displays)
	out[0], out[primary] = out[primary], out[0]
	return out, nil
}
