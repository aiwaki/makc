package makc

// Use the same physical identity for mapping and for paired cleanup.
func hidPhysicalKey(k Key) Key {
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

// Keyboard/Keypad page (0x07). In particular, VK values are not usage
// IDs, and keypad keys are distinct from the main number row.
func hidUsage(k Key) byte {
	switch {
	case k >= KeyA && k <= KeyZ:
		return 0x04 + byte(k-KeyA)
	case k >= Key1 && k <= Key9:
		return 0x1e + byte(k-Key1)
	case k >= KeyF1 && k <= KeyF12:
		return 0x3a + byte(k-KeyF1)
	case k >= KeyNumpad1 && k <= KeyNumpad9:
		return 0x59 + byte(k-KeyNumpad1)
	default:
		return hidUsages[hidPhysicalKey(k)]
	}
}

var hidUsages = map[Key]byte{
	Key0: 0x27, KeyEnter: 0x28, KeyEscape: 0x29, KeyBackspace: 0x2a,
	KeyTab: 0x2b, KeySpace: 0x2c, KeyMinus: 0x2d, KeyEquals: 0x2e,
	KeyLeftSquareBracket: 0x2f, KeyRightSquareBracket: 0x30, KeyBackslash: 0x31,
	KeySemicolon: 0x33, KeySingleQuote: 0x34, KeyBackQuote: 0x35,
	KeyComma: 0x36, KeyDot: 0x37, KeySlash: 0x38, KeyCapsLock: 0x39,
	KeyPrintScreen: 0x46, KeyScrollLock: 0x47, KeyPause: 0x48,
	KeyInsert: 0x49, KeyHome: 0x4a, KeyPageUp: 0x4b, KeyDelete: 0x4c,
	KeyEnd: 0x4d, KeyPageDown: 0x4e, KeyRight: 0x4f, KeyLeft: 0x50,
	KeyDown: 0x51, KeyUp: 0x52, KeyNumLock: 0x53, KeyDivide: 0x54,
	KeyMultiply: 0x55, KeySubtract: 0x56, KeyAdd: 0x57,
	KeyNumpad0: 0x62, KeyDecimal: 0x63, KeyApps: 0x65,
	KeyExecute: 0x74, KeyHelp: 0x75, KeySelect: 0x77,
	KeyLeftControl: 0xe0, KeyLeftShift: 0xe1, KeyLeftAlt: 0xe2, KeyLeftWindows: 0xe3,
	KeyRightControl: 0xe4, KeyRightShift: 0xe5, KeyRightAlt: 0xe6, KeyRightWindows: 0xe7,
}
