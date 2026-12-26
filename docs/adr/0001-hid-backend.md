# ADR 0001: Explicit, leased USB HID companion

**Status:** Implemented as an experimental backend in 0.5.0. Protocol 1.0;
hardware qualification pending.

## Context and goals

A test rig, accessible workstation or KVM may have a separate controller
connected to a board over serial (including USB CDC). The board is an
identified USB keyboard and mouse on the authorized target. The controller
and target need not share an OS. Require explicit selection, observable
execution, bounded waits and a safe idle state even if the controller dies.

Non-goals: device discovery, identity spoofing, hiding input, anti-cheat
evasion, aim assistance, input capture, target feedback, firmware flashing,
a network service, and compatibility with arbitrary vendor commands. An
RP2040 or KMBox is a candidate only with compatible companion firmware.

## Decision and public contract

```go
func OpenHID(port string) (*Client, error)
func OpenHIDContext(ctx context.Context, port string) (*Client, error)
```

The only setting is an explicit device path (e.g. /dev/ttyACM0 or
/dev/cu.usbmodem123) or COM number (e.g. COM10). Fixed 115200 baud,
8N1, no flow control. No Option, borrowed descriptor, automatic selection,
mixed client, implicit reconnect or OS fallback. A nil context means
background. The opening context bounds startup, not the client lifetime.
Each operation has its own context. As with other device APIs the OS
open/configuration syscalls themselves may not be interruptible; check
cancellation before and after them. No input until negotiation succeeds.
Open/OpenContext reject either diagnostic enum, even if both are HID.

| Operation | v1 |
| --- | --- |
| MouseBackend / KeyboardBackend | MouseInjectionHID / KeyboardInjectionHID ("hid") |
| RelativeMove / MouseButtons / KeyInput | true / true / true |
| AbsoluteMove / CursorPosition / ScreenSize / PointerSpeed / UnicodeText | false |
| ListenBackends / InputTag | none / 0 |
| KeyState / MouseButtonState / scan codes / listening | ErrUnsupported |
| Wheel / HWheel | whole vertical / horizontal detents |

Unsupported operations, mappings and incompatible versions or features
wrap ErrUnsupported. Invalid ports fail during open. Relative axes or wheel
values outside the wire domain return ErrHIDRange. Transport and context
errors preserve errors.Is/As. A lost session
reports ErrHIDDisconnected, even during cleanup. After Client.Close normal
client methods return ErrClosed. Never infer desktop delivery from an ACK.

### Translation

Use USB HID Keyboard/Keypad page 0x07 (see the
[USB-IF usage tables](https://usb.org/sites/default/files/hut1_5.pdf)).
makc.Key is a Windows VK, not a usage. Map A-Z to 04-1d, 1-9 to 1e-26,
0 to 27, F1-F12 to 3a-45, keypad 1-9 to 59-61, keypad 0 to 62.
Use an explicit table for editing, navigation, punctuation, keypad
operators, locks, menu and modifiers (e0-e7). Generic Control, Shift and
Alt alias the left usages. Aliases refer to the same physical key.
Reject unmapped VKs including mouse VKs and Sleep; never truncate, guess
from a layout or synthesize text. Use the target layout for key interpretation.

Each relative axis must fit signed int16. Reject overflow, do not split:
an event then has exactly one ACK, no partially completed chunk or unbounded
expansion. Five buttons use left/right/middle/X1/X2 bit order. Send a
single-bit change mask and its new value, not a guessed complete state.
Wheel events use signed int16 detents (positive up/right); reject raw
deltas not divisible by WheelDelta (120) and out-of-range values. Validate
each contiguous batch before its first command. Pauses stay in Go. As on
other backends, offline validation is backend independent.

## Architecture

A thin root backend_hid.go satisfies the private systemBackend and uses
the existing client gate, sequence validation, batch prefix and release
machinery. internal/hidbridge owns serial I/O, framing and a session.
One transaction at a time, including heartbeats. A private transport
accepts contexts for reads and writes. Use the existing x/sys: nonblocking
termios and bounded poll on Linux/Darwin, exclusive CreateFile, SetCommState
and overlapped I/O on Windows. Cancel pending Windows operations with
CancelIoEx and reap completion before freeing their buffers. No cgo or
additional module dependencies. Other platforms reject opening.

## Wire contract 1.0

All integers little endian. Frame = A5 | len:u8 | type:u8 | payload | crc:u8.
Length counts type plus payload (13..32). CRC-8/SMBUS covers len, type and
payload, polynomial 07, initial 00, no reflection or final XOR (check
"123456789" -> f4). Reject a bad marker, length, CRC, extra payload,
unexpected response or mismatched identifiers; never scan through an
ambiguous response looking for a later success.

Every payload begins with a fresh host-generated 8-byte random session ID
and u32 sequence number. The session ID is a correlation token, not
authentication. The fields below follow that prefix. No pipelining.

| Type (hex) | Fields | Meaning |
| --- | --- | --- |
| 01 PING | major:u8, minor:u8 | seq 0 only, request 1.0 |
| 81 VERSION | major:u8, minor:u8, caps:u16, status:u8 | echo seq 0 and session |
| 02 KEEPALIVE | none | renew lease, no report |
| 03 END | none | neutralize both devices and end session |
| 10 REL_MOVE | dx:i16, dy:i16 | relative counts |
| 11 BUTTONS | mask:u8, value:u8 | one changed button, value = mask or zero |
| 12 WHEEL | axis:u8, detents:i16 | 0 vertical, 1 horizontal |
| 13 KEY | usage:u8, down:u8 | 1 down, 0 up |
| 80 ACK | request type:u8, status:u8 | exact session and seq, after execution |

Capabilities bits 0..5: relative XY, five buttons, both wheels, keyboard,
autonomous release watchdog and physical enable. Require all six, status
zero and major 1. Minor revisions may add optional features without changing
v1 frames. Ignore unknown feature bits. The operator must arm the board
locally; it must visibly indicate enabled operation. PING cannot arm it.
VERSION success starts a neutral session. No TEXT or raw report command.

Status 0 means the board completed the report transfer (not application
acceptance); 1 unsupported, 2 invalid payload, 3 rollover/full, 4 disarmed,
5 session/sequence error, 6 device fault. A nonzero status guarantees
**no effect** for that request. If uncertain, the device must abort and
neutralize instead of issuing a definitive rejection. Status 1..3 on a
non-release input consumes its number and permits cleanup using the next
number. A refused release, heartbeat failure, other status, corrupt reply
or I/O failure terminates the lease. Unknown codes fail closed.

## Failure model

Start at seq 1. Accept only the next sequence; advance exactly once,
including definitive rejections. Never execute duplicates, skip numbers,
wrap, retry input or replay after reset. Stop before reuse of a sequence.
The host budgets 500 ms per exchange including writes (shorter caller
deadlines win). Send KEEPALIVE every 300 ms, including during Go pauses.
Firmware expires the session independently after 1500 ms without a valid
command. Enforce expiry before processing buffered bytes. On serial loss,
timeout, disarm, reset or END, drop queued commands, clear all held state,
and issue neutral keyboard and mouse reports. If USB is unavailable,
send neutral reports before enabling a new session. USB unplug and host
power loss preclude a guarantee of application state. See the [firmware
contract](../hid-firmware.md) for the conformance procedure.

Count only successful matching ACKs in batchError.confirmed. A Down whose
transmission may have started but lacks a trustworthy reply sets possibleDown;
a pre-send cancellation or definitive rejection does not. Never count an
uncertain Up. Run still attempts releases using its independent cleanup
context, in reverse order. A lost link must return a release error, not
pretend neutralization was confirmed. Pair modifier aliases by physical
key during execution. If cleanup expires before a release can start, stop
renewal and attempt END. A failed heartbeat interrupts both step and event
pauses. Preserve the execution and cleanup errors separately. Close cancels
client input, stops the heartbeat, attempts bounded END on a healthy link,
and closes the transport exactly once. Reconnect only by explicitly opening
a fresh, locally enabled session. No held state survives reconnect.

## Firmware ownership, rollout and alternatives

This repository publishes a reference specification only. Maintain board
source and binaries in a separate repository on their own release cadence;
compatibility is by wire major and advertised features, not Go tags.
Land the design first, then protocol/transport, client adapter, tests and
documentation. Keep this explicit and experimental until hardware passes.
Changing Auto, sharing a platform backend, writing directly to an OS HID
device or assuming proprietary board commands would remove the negotiated
safety boundary. A serial dependency would duplicate existing x/sys support.

## Test plan and risks

Use deterministic fake peers for golden frames, fragmented I/O, negotiation,
CRC, malformed replies, stale IDs, dropped ACKs, partial batches, timeouts,
cancellation, hold cleanup and concurrent Close. Exercise the real transport
without hardware where possible. Build and vet Linux, Darwin and Windows
arm64; run native race tests. A separately gated live test checks negotiation
and a small relative move only on a dedicated target. Qualify USB loss,
serial unplug with USB still powered, reset, disarm, rollover and fresh
sessions on hardware. Record not run when no board is available.

Open questions: which board/descriptor combinations pass all reports and
what latency distribution leaves enough margin for the fixed watchdog?
Serial access is trusted; CRC is not authentication. A nonconforming device
could lie about safety features. Restrict physical and port access.

## Review

- A serial disconnect is not a USB detach. Host cleanup alone cannot release
  a stuck key. Require a board watchdog, idle traffic and explicit neutral END.
- A matching sequence alone does not reject stale replies after reopening.
  Bind replies to the session and request type, and forbid sequence wrap.
- A write error can follow delivery. Mark an ambiguous Down conservatively,
  distinguish NACK from missing ACK and never retry.
- A rejected Up must not leave the heartbeat renewing a stuck control.
  Invalidate the link in that case, even if the NACK was well formed.
- A timed-out I/O goroutine cannot own a buffer after Close. Require
  interruptible transport calls and joined shutdown instead of detached I/O.
