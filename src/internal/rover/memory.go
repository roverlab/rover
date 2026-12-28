package rover

import (
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

// trayMemoryReleaseDelay lets the hide transition settle before forcing a GC.
// A quick tray round-trip restores the window before the timer fires and skips
// the reclaim entirely.
const trayMemoryReleaseDelay = 2500 * time.Millisecond

// releaseIdleMemory explicitly forces a Go garbage collection, then asks the
// runtime to return idle Go heap pages to the OS.
func releaseIdleMemory() {
	runtime.GC()
	debug.FreeOSMemory()
}

// trayMemoryReclaimer returns idle Go heap pages to the OS after the window
// has stayed in the tray for delay. Restoring the window cancels a pending
// release; only live allocations survive, so background tasks are unaffected.
type trayMemoryReclaimer struct {
	delay   time.Duration
	release func()

	mu     sync.Mutex
	inTray bool
	timer  *time.Timer
}

func newTrayMemoryReclaimer(delay time.Duration, release func()) *trayMemoryReclaimer {
	return &trayMemoryReclaimer{delay: delay, release: release}
}

// setBackground arms or disarms the delayed release as the window enters or
// leaves the tray.
func (r *trayMemoryReclaimer) setBackground(background bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inTray = background
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if background {
		r.timer = time.AfterFunc(r.delay, r.fire)
	}
}

func (r *trayMemoryReclaimer) stop() {
	r.setBackground(false)
}

func (r *trayMemoryReclaimer) fire() {
	r.mu.Lock()
	if !r.inTray {
		r.mu.Unlock()
		return
	}
	r.inTray = false
	r.timer = nil
	release := r.release
	r.mu.Unlock()
	// Run outside the lock: restoring the window must never wait for a GC that
	// is already in progress.
	release()
}
