package makc

import (
	"context"
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

type winMonitorInfo struct {
	size    uint32
	monitor windows.Rect
	work    windows.Rect
	flags   uint32
}

// EnumDisplayMonitors is synchronous. Pass a pointer-free buffer per call,
// never a client or a Go closure. Windows callback slots cannot be freed.
type winMonitorList struct {
	entries [256]winMonitorInfo
	count   int
	failed  bool
}

var monitorInfoProc = windows.NewLazySystemDLL("user32.dll").NewProc("GetMonitorInfoW")

func collectMonitor(monitor, _ uintptr, _ *windows.Rect, list *winMonitorList) uintptr {
	if list.count == len(list.entries) {
		list.failed = true
		return 0
	}
	entry := &list.entries[list.count]
	entry.size = uint32(unsafe.Sizeof(*entry))
	if ok, _, _ := monitorInfoProc.Call(monitor, uintptr(unsafe.Pointer(entry))); ok == 0 {
		list.failed = true
		return 0
	}
	list.count++
	return 1
}

var monitorCallback = sync.OnceValue(func() uintptr { return windows.NewCallback(collectMonitor) })

func (b *winBackend) displays(ctx context.Context) ([]Display, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	enum := b.api.user32.NewProc("EnumDisplayMonitors")
	if enum.Find() != nil || monitorInfoProc.Find() != nil {
		return nil, unsupported("Windows display enumeration")
	}
	var list winMonitorList
	ok, _, err := enum.Call(0, 0, monitorCallback(), uintptr(unsafe.Pointer(&list)))
	if list.failed {
		return nil, fmt.Errorf("makc: incomplete monitor information")
	}
	if ok == 0 {
		return nil, fmt.Errorf("makc: EnumDisplayMonitors failed: %w", errnoOrDefault(err))
	}
	out := make([]Display, list.count)
	for i, entry := range list.entries[:list.count] {
		r := entry.monitor
		out[i] = Display{
			Origin:  Point{int(r.Left), int(r.Top)},
			Size:    Point{int(r.Right) - int(r.Left), int(r.Bottom) - int(r.Top)},
			Primary: entry.flags&1 != 0, // MONITORINFOF_PRIMARY
		}
	}
	return out, nil
}
