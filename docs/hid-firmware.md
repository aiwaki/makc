# HID companion: firmware contract

The controller is the Go client. The target is the computer receiving USB
reports. Use an authorized, isolated target. Firmware sources and board
builds belong in the separate
[makc-hid-firmware](https://github.com/aiwaki/makc-hid-firmware) repository. The Go
module neither bundles nor flashes firmware.

## Compatibility

| Controller | Companion | Result |
| --- | --- | --- |
| makc 0.5.0 | [Reference RP2040 firmware](https://github.com/aiwaki/makc-hid-firmware/tree/8a1b3f59edb7bc7c0921ad2e71d202ae65407b0b), wire 1.0, flags 0x003f | Protocol tested in software; physical USB pending |
| Wire 1.0 client | 1.x, all six required flags and unchanged v1 frames | Negotiate; ignore extra flags |
| Wire 1.0 client | Other major or missing flag | Refuse before input, wrapping `ErrUnsupported` |
| Wire 1.0 client | Disarmed board or no valid VERSION | Fail open operation; never fall back to OS input |

Release each project independently. Record the board, firmware revision,
protocol version and capability mask in qualification results. A board
model alone, including any stock KMBox, is not a compatibility claim.

## Reference design

The RP2040 Pico reference is a composite USB CDC and HID device named
**makc HID Companion**. A single USB cable puts the serial port and HID
interfaces on the same host. A two-computer KVM needs a separate serial
link to the controller and USB to the target; the reference USB CDC build
does not implement a second physical link.

Use a normally open local switch from GP14 to GND with the pull-up enabled.
After neutral reports complete, release and hold the switch to enable the
board. The onboard LED indicates that input is enabled. Do not latch the
switch in software. On boot, reset or session termination, require a new
release/press cycle. Serial commands cannot arm the device.

1. Open a dedicated serial port at 115200 8N1 with no flow control. The
   CDC reference uses DTR for connection state. Keep other readers off
   this port. CRC detects corruption, not an unauthorized controller.
2. Exchange PING and VERSION using the [wire contract](adr/0001-hid-backend.md#wire-contract-10).
   The session starts neutral. Only one request may be outstanding.
3. For each accepted input, transfer one report and wait for USB completion
   before ACK. Do not acknowledge mere queuing. A known rejection has no
   input effect. If delivery is uncertain, abort and neutralize without
   sending a definitive rejection. Never repeat a report to recover a
   lost ACK.
4. Send neutral keyboard and mouse reports before acknowledging END.
   On disarm, serial loss, USB suspend, reset or 1500 ms of inactivity,
   discard the session and release autonomously. If USB is unavailable,
   neutral reports must complete before arming again. The controller
   renews every 300 ms and allows at most 500 ms per exchange.
5. If an active raw `Inject` or `Release` is canceled before a requested
   release is confirmed, the controller ends the lease. A standalone press
   is still the caller's responsibility. A request canceled before it starts
   has no effect, including a release submitted with an expired context.
6. After a fault, call `Close`, inspect the target, re-arm and call
   `OpenHID` again. The new session does not restore holds, replay failed
   events or inherit sequence numbers. Power loss or USB removal cannot
   guarantee the target application's state.

The reference keyboard uses report ID 1, an eight-bit modifier mask, a
reserved byte and six non-modifier slots on page 0x07. An additional
distinct non-modifier returns status 3 without altering the report.
[The controller mapping](../hid_keys.go) converts VKs to usages, not
characters. Keyboard layout is determined by the target.

Mouse report ID 2 carries one button byte (left, right, middle, X1, X2,
three zero bits) then four signed little-endian 16-bit values: relative
X, Y, wheel and AC Pan. Motion and wheel values are transient. Preserve
held buttons in every report, including scroll. The target can scale
motion: counts are not pixels.

## Interoperability vectors

Hex bytes, including CRC, using a fixed session ID for testing only:

```text
PING          a50f010102030405060708000000000100a2
VERSION       a5128101020304050607080000000001003f000035
MOVE(-1, +1)  a51110010203040506070801000000ffff010033
ACK           a50f8001020304050607080100000010007d
```

## Qualification

`go test ./...` uses test peers, not physical hardware. On an isolated
target with an enabled board, substitute the actual port below:

```sh
MAKC_TEST_HID=1 MAKC_HID_PORT=/dev/ttyACM0 go test -count=1 -v -run '^TestHIDLive$' .
```

This opt-in test opens a real port, requests a one-count relative move
and checks shutdown. Verify the report independently on the target.
Before qualifying a board, also check the following manually:

- Disarm before open, then during a hold. Verify the LED and both neutral
  reports. Verify that holding the switch through reset does not re-arm.
- Check every button, both scroll axes, signed motion, modifiers and the
  seventh non-modifier rejection. Check ACK ordering and round-trip time.
- Keep the board powered with a key and button held. Stop the controller
  without closing it, then repeat with the serial connection interrupted.
  Verify autonomous release without relying on Go cleanup.
- Disconnect USB, reconnect and check neutral startup, a fresh handshake
  and no replay. Test on each controller/target OS being claimed.

**Hardware status: not run.** Software protocol tests cannot qualify the
physical switch, USB descriptors, CDC drivers or actual release timing.
