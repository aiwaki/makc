package hidbridge

import "testing"

func TestSerialControlLines(t *testing.T) {
	// fBinary at bit 0, fDtrControl at 4..5, fRtsControl at 12..13.
	if serialFlags != 1|1<<4|1<<12 {
		t.Fatalf("unexpected DCB flags: %#x", serialFlags)
	}
}

func TestSerialPortNames(t *testing.T) {
	for _, name := range []string{"com10", "COM10", "\\\\.\\COM10"} {
		if path, err := portName(name); err != nil || path != "\\\\.\\COM10" {
			t.Fatalf("%q: %v", path, err)
		}
	}
	for _, name := range []string{"", "COM", "COM0", "COM01", "COM1:", "COM3/file", "COM65536", "NUL", "\\\\.\\PhysicalDrive0"} {
		if _, err := portName(name); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
}
