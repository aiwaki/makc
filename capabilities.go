package makc

import "context"

// Capabilities describes operations implemented by an open client's configured
// backends. Desktop permissions, devices, and sessions can change afterwards.
// A companion opened by [OpenHID] supports RelativeMove, MouseButtons and
// KeyInput, but cannot query state or listen to the target.
type Capabilities struct {
	MouseBackend    MouseInjectionBackend
	KeyboardBackend KeyboardInjectionBackend
	RelativeMove    bool
	AbsoluteMove    bool
	MouseButtons    bool
	KeyInput        bool
	CursorPosition  bool
	ScreenSize      bool
	UnicodeText     bool
	PointerSpeed    bool
	ListenBackends  []ListenBackend
}

// Capabilities reports configured support without sending input or starting a
// listener. The returned list is independent of the client.
func (c *Client) Capabilities(ctx context.Context) (Capabilities, error) {
	release, err := c.acquireBackend(ctx)
	if err != nil {
		return Capabilities{}, err
	}
	defer release()
	return c.inputCapabilities(), nil
}

func (c *Client) inputCapabilities() Capabilities {
	caps := c.backend.capabilities()
	caps.MouseBackend = c.backend.MouseInjection()
	caps.KeyboardBackend = c.backend.KeyboardInjection()
	return caps
}
