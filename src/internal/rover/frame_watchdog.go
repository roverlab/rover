package rover

import (
	"context"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// Frame-freeze watchdog.
//
// The renderer can lose its frame gate: the engine keeps processing messages
// and running JS, but no frame is ever committed again, so the screen stays
// on whatever was last drawn (diagnosis of the tray-restore freeze: the
// frame clock slept from process start with no deadlock anywhere). The gate
// reopens on the same Windows notifications that follow a hide/show round
// trip, and on a resize.
//
// Detection needs no new plumbing: right after the window becomes active
// again (startup, or restored from the tray) a repaint is guaranteed,
// because the shell clears its proxy/log/connection lists while hidden and
// repopulates them once the next snapshot arrives. Sample the window pixels
// three times over ~4.2s; if nothing changed the renderer is stuck. The
// kick is a 1px resize round trip, falling back to a hide/show round trip,
// which runs the platform's WM_SHOWWINDOW path exactly like a normal
// restore. A false positive costs a 1px jiggle, so the watchdog errs on the
// side of kicking.
//
// Verifying a kick is subtle: a committed frame with unchanged content
// hashes the same as the previous frame, so identical pixels do NOT mean
// the kick failed — they only mean nothing repainted yet. Observed in the
// field (2025-12-25 06:00): the kick recovered the window, but the log
// claimed failure because the page was static; the window repainted minutes
// later when new data arrived. So after a kick, report what actually
// happened: success on any pixel change, otherwise a neutral message plus
// one delayed recheck, never a "failed" claim.

var frameWatchdogBusy atomic.Bool

// startFrameWatchdog runs one detection cycle when the lifecycle leaves
// "background" (or at startup). Cycles overlap-dedup via frameWatchdogBusy.
func startFrameWatchdog(cx *core.Scope, window *core.Window) {
	if window == nil || window.Closed() {
		return
	}
	if !frameWatchdogBusy.CompareAndSwap(false, true) {
		return
	}
	// NativeHandle reads a signal, and signals are only readable on the
	// scope goroutine: capture the HWND here, before the watchdog goroutine.
	hwnd := frameHWND(window)
	if hwnd == 0 {
		frameWatchdogBusy.Store(false)
		return
	}
	go func() {
		defer frameWatchdogBusy.Store(false)
		cap := openWindowCapture(hwnd)
		if cap == nil {
			return
		}
		defer func() {
			cap.close()
			// Return the pages the sampling touched right away instead of
			// waiting for the background scavenger.
			debug.FreeOSMemory()
		}()
		// Let the restored shell fetch its snapshot and repaint once. Sleeps are
		// tray-aware: if the window goes back to the tray mid-cycle, abort so a
		// late resize/hide-show kick never acts on a hidden window.
		if !sleepForeground(context.Background(), 1200*time.Millisecond) {
			return
		}
		a, ok := cap.hash()
		if !ok {
			return
		}
		if !sleepForeground(context.Background(), 1500*time.Millisecond) {
			return
		}
		b, ok := cap.hash()
		if !ok || b != a {
			return
		}
		if !sleepForeground(context.Background(), 1500*time.Millisecond) {
			return
		}
		c, ok := cap.hash()
		if !ok || c != b {
			return
		}
		frameWatchdogLog(cx, "检测到窗口像素 4.2 秒内无变化，渲染可能已冻结，尝试强制刷新")
		if kickWindowResize(hwnd) && watchedRecovery(cap, c, 10*time.Second) {
			frameWatchdogLog(cx, "resize 强制刷新成功，窗口恢复重绘")
			return
		}
		if appBackground.Load() {
			return
		}
		// Hide/show walks the same WM_SHOWWINDOW route that opens the frame
		// gate after a normal tray restore. Window methods touch signals,
		// so they are posted back to the scope goroutine.
		cx.Post(func() { window.Hide() })
		if !sleepForeground(context.Background(), 400*time.Millisecond) {
			return
		}
		cx.Post(func() { window.Show() })
		if watchedRecovery(cap, c, 10*time.Second) {
			frameWatchdogLog(cx, "hide/show 强制刷新成功，窗口恢复重绘")
			return
		}
		if appBackground.Load() {
			return
		}
		frameWatchdogLog(cx, "已执行强制刷新，10 秒内未见画面变化；画面静止不代表未恢复，稍后自动复查")
		if !sleepForeground(context.Background(), 60*time.Second) {
			return
		}
		if d, ok := cap.hash(); ok && d != c {
			frameWatchdogLog(cx, "延迟复查确认：窗口已恢复重绘")
			return
		}
		// One more kick as a last resort; kicks are invisible and harmless.
		kickWindowResize(hwnd)
		frameWatchdogLog(cx, "延迟复查未见重绘，已再次执行 resize 强制刷新")
	}()
}

// watchedRecovery polls for a repaint different from base within total.
// It cannot prove recovery by itself: a static page stays identical even
// with the gate fully open. It only confirms recovery eagerly when the
// content happens to change.
func watchedRecovery(cap *windowCapture, base uint64, total time.Duration) bool {
	deadline := time.Now().Add(total)
	for time.Now().Before(deadline) {
		if !sleepForeground(context.Background(), time.Second) {
			return false
		}
		if d, ok := cap.hash(); ok && d != base {
			return true
		}
	}
	return false
}

// frameHWND returns the platform window handle for native kick APIs.
func frameHWND(window *core.Window) uintptr {
	h, ok := window.NativeHandle()
	if !ok || h.Kind != core.NativeHandleWin32 {
		return 0
	}
	return h.Handle
}

func frameWatchdogLog(cx *core.Scope, message string) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state != nil {
		appendAppEvent(state, "warn", "FrameWatchdog", message)
	}
}
