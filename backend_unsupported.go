//go:build !windows && !darwin && !linux

package makc

import "context"

func newSystemBackend(context.Context, config) (systemBackend, error) {
	return nil, unsupported("only Windows, macOS, and Linux are supported")
}

type unsupportedBackend struct{}

func (unsupportedBackend) capabilities() Capabilities { return Capabilities{} }

func (unsupportedBackend) Close() error                          { return nil }
func (unsupportedBackend) MouseInjection() MouseInjectionBackend { return MouseInjectionAuto }
func (unsupportedBackend) KeyboardInjection() KeyboardInjectionBackend {
	return KeyboardInjectionAuto
}
func (unsupportedBackend) InputTag() uintptr { return 0 }
func (unsupportedBackend) ScreenSize(context.Context) (Point, error) {
	return Point{}, unsupported("listen")
}
func (unsupportedBackend) CursorPos(context.Context) (Point, error) {
	return Point{}, unsupported("cursor position")
}
func (unsupportedBackend) MouseButtonState(context.Context, MouseButton) (State, error) {
	return Up, unsupported("mouse state")
}
func (unsupportedBackend) MouseSystemSpeed(context.Context) (int, error) {
	return 0, unsupported("system mouse speed")
}
func (unsupportedBackend) InjectMouse(context.Context, []MouseEvent) error {
	return unsupported("mouse injection")
}
func (unsupportedBackend) MoveMouse(context.Context, MouseMove) error {
	return unsupported("mouse injection")
}
func (unsupportedBackend) SetMouseButton(context.Context, MouseButton, State) error {
	return unsupported("mouse injection")
}
func (unsupportedBackend) KeyState(context.Context, Key) (State, error) {
	return Up, unsupported("keyboard state")
}
func (unsupportedBackend) InjectKeyboard(context.Context, []KeyboardEvent) error {
	return unsupported("keyboard injection")
}
func (unsupportedBackend) SetKey(context.Context, Key, State) error {
	return unsupported("keyboard injection")
}
func (unsupportedBackend) ListenInput(context.Context, ListenOptions) (*Listener, error) {
	return nil, unsupported("listen")
}
