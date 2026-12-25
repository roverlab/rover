//go:build !windows

package rover

// The frame watchdog samples window pixels and kicks the renderer, both of
// which are Windows-specific here. On other platforms openWindowCapture
// returns nil, so the watchdog cycle exits without ever sampling or kicking.
type windowCapture struct{}

func openWindowCapture(hwnd uintptr) *windowCapture { return nil }

func (c *windowCapture) hash() (uint64, bool) { return 0, false }

func (c *windowCapture) close() {}

func kickWindowResize(hwnd uintptr) bool { return false }

func trimWorkingSet() {}
