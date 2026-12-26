// Package makc provides no-cgo mouse and keyboard control primitives.
//
// A [Client] owns a backend and exposes mouse, keyboard, input sequence,
// diagnostics and listener APIs. Use [Open] for a platform backend or
// [NewTestClient] for in-memory tests. The experimental [OpenHID] backend
// requires a dedicated serial companion. Check [Client.Capabilities] for
// available operations and call [Client.Close] when finished.
//
// [InputSequence.DryRun] and [InputSequence.Preflight] work without a
// client. Use [Client.RunWithReport] to distinguish confirmed events,
// attempted recovery and possible remaining holds. Acknowledgment does
// not prove delivery to an application.
package makc
