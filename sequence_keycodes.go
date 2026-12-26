package makc

// HID, CGEvent and both Linux translators map a generic modifier and
// the corresponding left modifier to one physical control.
func leftModifierKey(k Key) Key {
	switch k {
	case KeyControl:
		return KeyLeftControl
	case KeyShift:
		return KeyLeftShift
	case KeyAlt:
		return KeyLeftAlt
	default:
		return k
	}
}

// Shared by the native translators and offline sequence preflight.
const (
	linuxBtnLeft   = 0x110
	linuxBtnRight  = 0x111
	linuxBtnMiddle = 0x112
	linuxBtnSide   = 0x113
	linuxBtnExtra  = 0x114
	linuxKeyMax    = 0x2ff
)

var linuxKeyCodes = map[Key]uint16{
	KeyEscape: 1,
	Key1:      2, Key2: 3, Key3: 4, Key4: 5, Key5: 6, Key6: 7, Key7: 8, Key8: 9, Key9: 10, Key0: 11,
	KeyMinus: 12, KeyEquals: 13, KeyBackspace: 14, KeyTab: 15,
	KeyQ: 16, KeyW: 17, KeyE: 18, KeyR: 19, KeyT: 20, KeyY: 21, KeyU: 22, KeyI: 23, KeyO: 24, KeyP: 25,
	KeyLeftSquareBracket: 26, KeyRightSquareBracket: 27, KeyEnter: 28,
	KeyControl: 29, KeyLeftControl: 29,
	KeyA: 30, KeyS: 31, KeyD: 32, KeyF: 33, KeyG: 34, KeyH: 35, KeyJ: 36, KeyK: 37, KeyL: 38,
	KeySemicolon: 39, KeySingleQuote: 40, KeyBackQuote: 41, KeyShift: 42, KeyLeftShift: 42,
	KeyBackslash: 43, KeyZ: 44, KeyX: 45, KeyC: 46, KeyV: 47, KeyB: 48, KeyN: 49, KeyM: 50,
	KeyComma: 51, KeyDot: 52, KeySlash: 53, KeyRightShift: 54,
	KeyMultiply: 55, KeyAlt: 56, KeyLeftAlt: 56, KeySpace: 57, KeyCapsLock: 58,
	KeyF1: 59, KeyF2: 60, KeyF3: 61, KeyF4: 62, KeyF5: 63, KeyF6: 64, KeyF7: 65, KeyF8: 66, KeyF9: 67, KeyF10: 68,
	KeyNumLock: 69, KeyScrollLock: 70,
	KeyNumpad7: 71, KeyNumpad8: 72, KeyNumpad9: 73, KeySubtract: 74,
	KeyNumpad4: 75, KeyNumpad5: 76, KeyNumpad6: 77, KeyAdd: 78,
	KeyNumpad1: 79, KeyNumpad2: 80, KeyNumpad3: 81, KeyNumpad0: 82, KeyDecimal: 83,
	KeyF11: 87, KeyF12: 88, KeyRightControl: 97, KeyDivide: 98,
	KeyRightAlt: 100, KeyHome: 102, KeyUp: 103, KeyPageUp: 104, KeyLeft: 105, KeyRight: 106,
	KeyEnd: 107, KeyDown: 108, KeyPageDown: 109, KeyInsert: 110, KeyDelete: 111,
	KeyPause: 119, KeyLeftWindows: 125, KeyRightWindows: 126, KeyApps: 127,
}

var linuxUInputKeys = func() [linuxKeyMax + 1]bool {
	keys := [linuxKeyMax + 1]bool{
		linuxBtnLeft:   true,
		linuxBtnRight:  true,
		linuxBtnMiddle: true,
		linuxBtnSide:   true,
		linuxBtnExtra:  true,
	}
	for _, code := range linuxKeyCodes {
		keys[code] = true
	}
	return keys
}()

var darwinKeyCodes = map[Key]uint16{
	KeyA: 0x00, KeyS: 0x01, KeyD: 0x02, KeyF: 0x03, KeyH: 0x04, KeyG: 0x05,
	KeyZ: 0x06, KeyX: 0x07, KeyC: 0x08, KeyV: 0x09, KeyB: 0x0B, KeyQ: 0x0C,
	KeyW: 0x0D, KeyE: 0x0E, KeyR: 0x0F, KeyY: 0x10, KeyT: 0x11,
	Key1: 0x12, Key2: 0x13, Key3: 0x14, Key4: 0x15, Key6: 0x16, Key5: 0x17,
	KeyEquals: 0x18, Key9: 0x19, Key7: 0x1A, KeyMinus: 0x1B, Key8: 0x1C, Key0: 0x1D,
	KeyRightSquareBracket: 0x1E, KeyO: 0x1F, KeyU: 0x20, KeyLeftSquareBracket: 0x21,
	KeyI: 0x22, KeyP: 0x23, KeyEnter: 0x24, KeyL: 0x25, KeyJ: 0x26,
	KeySingleQuote: 0x27, KeyK: 0x28, KeySemicolon: 0x29, KeyBackslash: 0x2A,
	KeyComma: 0x2B, KeySlash: 0x2C, KeyN: 0x2D, KeyM: 0x2E, KeyDot: 0x2F,
	KeyTab: 0x30, KeySpace: 0x31, KeyBackQuote: 0x32, KeyBackspace: 0x33, KeyEscape: 0x35,
	KeyRightWindows: 0x36, KeyLeftWindows: 0x37, KeyShift: 0x38, KeyLeftShift: 0x38,
	KeyCapsLock: 0x39, KeyAlt: 0x3A, KeyLeftAlt: 0x3A, KeyControl: 0x3B, KeyLeftControl: 0x3B,
	KeyRightShift: 0x3C, KeyRightAlt: 0x3D, KeyRightControl: 0x3E,
	KeyDecimal: 0x41, KeyMultiply: 0x43, KeyAdd: 0x45, KeyClear: 0x47,
	KeyDivide: 0x4B, KeySubtract: 0x4E,
	KeyNumpad0: 0x52, KeyNumpad1: 0x53, KeyNumpad2: 0x54, KeyNumpad3: 0x55, KeyNumpad4: 0x56,
	KeyNumpad5: 0x57, KeyNumpad6: 0x58, KeyNumpad7: 0x59, KeyNumpad8: 0x5B, KeyNumpad9: 0x5C,
	KeyF5: 0x60, KeyF6: 0x61, KeyF7: 0x62, KeyF3: 0x63, KeyF8: 0x64, KeyF9: 0x65,
	KeyF11: 0x67, KeyF10: 0x6D, KeyF12: 0x6F, KeyHelp: 0x72, KeyHome: 0x73,
	KeyPageUp: 0x74, KeyDelete: 0x75, KeyF4: 0x76, KeyEnd: 0x77, KeyF2: 0x78,
	KeyPageDown: 0x79, KeyF1: 0x7A, KeyLeft: 0x7B, KeyRight: 0x7C, KeyDown: 0x7D, KeyUp: 0x7E,
}
