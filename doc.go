// Package makc provides no-cgo mouse and keyboard control primitives.
//
// A [Client] owns a backend and exposes mouse, keyboard, input sequence,
// diagnostics and listener APIs. Use [Open] for a platform backend,
// [NewTestClient] for in-memory tests, or [OpenHID] for a dedicated serial
// companion. Check [Client.Capabilities] for available operations and call
// [Client.Close] when finished.
package makc
