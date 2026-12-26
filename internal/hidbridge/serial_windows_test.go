package hidbridge

import "testing"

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
