package makc

// Point is a coordinate or extent in the units of the operation.
type Point struct {
	// X is the horizontal component.
	X int

	// Y is the vertical component.
	Y int
}

// State describes whether a key or mouse button is up or down.
type State uint8

const (
	Up State = iota
	Down
)

func (s State) Bool() bool {
	return s == Down
}

func (s State) String() string {
	switch s {
	case Up:
		return "up"
	case Down:
		return "down"
	default:
		return "unknown"
	}
}

func (s State) valid() bool {
	return s == Up || s == Down
}

// MouseMove describes one mouse movement operation.
type MouseMove struct {
	// X is either the absolute horizontal coordinate or relative delta.
	X int

	// Y is either the absolute vertical coordinate or relative delta.
	Y int

	// Relative reports whether X and Y are deltas instead of screen
	// coordinates.
	Relative bool
}

// Abs moves the cursor to an absolute screen coordinate.
func Abs(x, y int) MouseMove {
	return MouseMove{X: x, Y: y}
}

// Rel moves the cursor by a relative delta.
// With [OpenHID], each axis is a signed 16-bit device count, not a pixel
// distance. Larger deltas return [ErrHIDRange] when sent, without splitting.
func Rel(dx, dy int) MouseMove {
	return MouseMove{X: dx, Y: dy, Relative: true}
}
