//go:build windows

package rover

import (
	"syscall"
	"time"
	"unsafe"
)

// Frame-freeze detection needs three things from user32/gdi32: read the
// window's current pixels (PrintWindow with PW_RENDERFULLCONTENT), tell
// whether it is visible, and kick the renderer with a 1px resize round trip.
var frameUser32 = syscall.NewLazyDLL("user32.dll")
var frameGdi32 = syscall.NewLazyDLL("gdi32.dll")

var (
	procFrameIsVisible    = frameUser32.NewProc("IsWindowVisible")
	procFrameClientRect   = frameUser32.NewProc("GetClientRect")
	procFrameWindowRect   = frameUser32.NewProc("GetWindowRect")
	procFrameGetDC        = frameUser32.NewProc("GetDC")
	procFrameReleaseDC    = frameUser32.NewProc("ReleaseDC")
	procFramePrintWindow  = frameUser32.NewProc("PrintWindow")
	procFrameSetWindowPos = frameUser32.NewProc("SetWindowPos")
	procFrameCurrentProc  = syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentProcess")
	procFrameTrimWS       = syscall.NewLazyDLL("kernel32.dll").NewProc("SetProcessWorkingSetSize")

	procFrameCompatDC   = frameGdi32.NewProc("CreateCompatibleDC")
	procFrameDeleteDC   = frameGdi32.NewProc("DeleteDC")
	procFrameDIBSection = frameGdi32.NewProc("CreateDIBSection")
	procFrameSelectObj  = frameGdi32.NewProc("SelectObject")
	procFrameDeleteObj  = frameGdi32.NewProc("DeleteObject")
)

// trimWorkingSet asks the OS to drop the process's resident pages. In the
// tray the maintenance tick only touches ~30MB of task pages; without a trim
// the ~30MB of UI-only pages (JS engine, renderer) also stay resident
// forever. Trimming once on entering the tray evicts them permanently — the
// working set settles at the tick's ~30MB floor instead of ~60MB.
func trimWorkingSet() {
	const low, high = ^uintptr(0), ^uintptr(0) // -1, -1: trim everything
	p, _, _ := procFrameCurrentProc.Call()
	procFrameTrimWS.Call(p, low, high)
}

type frameRect struct {
	Left, Top, Right, Bottom int32
}

type frameBitmapInfoHeader struct {
	Size          int32
	Width         int32
	Height        int32 // negative: top-down rows
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type frameBitmapInfo struct {
	Header frameBitmapInfoHeader
	Colors [1]uint32 // unused for 32bpp BI_RGB, but required by the C layout
}

// windowCapture holds one full-window DIB reused across all samples of a
// watchdog cycle. Creating a full-window bitmap costs ~3MB of process memory
// per capture; reusing one capture for the whole cycle keeps the transient
// footprint to a single buffer instead of one per sample.
type windowCapture struct {
	hwnd       uintptr
	dc, mem    uintptr
	bmp        uintptr
	bits       unsafe.Pointer
	w, h       int
}

// openWindowCapture sizes the capture to the window's current client area.
// It returns nil when the window is not ready to sample.
func openWindowCapture(hwnd uintptr) *windowCapture {
	if hwnd == 0 {
		return nil
	}
	if vis, _, _ := procFrameIsVisible.Call(hwnd); vis == 0 {
		return nil
	}
	var rc frameRect
	if r, _, _ := procFrameClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return nil
	}
	w, h := int(rc.Right-rc.Left), int(rc.Bottom-rc.Top)
	if w <= 0 || h <= 0 {
		return nil
	}
	hdc, _, _ := procFrameGetDC.Call(hwnd)
	if hdc == 0 {
		return nil
	}
	mem, _, _ := procFrameCompatDC.Call(hdc)
	if mem == 0 {
		procFrameReleaseDC.Call(hwnd, hdc)
		return nil
	}
	var bmi frameBitmapInfo
	bmi.Header = frameBitmapInfoHeader{
		Size:     int32(unsafe.Sizeof(bmi.Header)),
		Width:    int32(w),
		Height:   -int32(h),
		Planes:   1,
		BitCount: 32,
	}
	var bits unsafe.Pointer
	bmp, _, _ := procFrameDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bmi)), 0,
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		procFrameDeleteDC.Call(mem)
		procFrameReleaseDC.Call(hwnd, hdc)
		return nil
	}
	if sel, _, _ := procFrameSelectObj.Call(mem, bmp); sel == 0 {
		procFrameDeleteObj.Call(bmp)
		procFrameDeleteDC.Call(mem)
		procFrameReleaseDC.Call(hwnd, hdc)
		return nil
	}
	return &windowCapture{hwnd: hwnd, dc: hdc, mem: mem, bmp: bmp, bits: bits, w: w, h: h}
}

// hash renders the window's current content into the held DIB and returns an
// FNV-1a hash of the 32bpp pixel buffer. ok is false when the window is
// hidden, minimized or the capture failed: the watchdog only judges visible
// windows. An identical hash does NOT prove the renderer is stuck — a
// committed frame with unchanged content hashes the same. Identical hashes
// only prove a freeze when the shell was required to repaint (data changed,
// lists were repopulated).
func (c *windowCapture) hash() (uint64, bool) {
	if c == nil {
		return 0, false
	}
	if vis, _, _ := procFrameIsVisible.Call(c.hwnd); vis == 0 {
		return 0, false
	}
	if ok, _, _ := procFramePrintWindow.Call(c.hwnd, c.mem, 2); ok == 0 {
		return 0, false
	}
	buf := unsafe.Slice((*byte)(c.bits), c.w*c.h*4)
	hash := uint64(14695981039346656037)
	for _, b := range buf {
		hash ^= uint64(b)
		hash *= 1099511628211
	}
	return hash, true
}

// close releases the held bitmap and DCs.
func (c *windowCapture) close() {
	if c == nil {
		return
	}
	procFrameDeleteObj.Call(c.bmp)
	procFrameDeleteDC.Call(c.mem)
	procFrameReleaseDC.Call(c.hwnd, c.dc)
	c.bmp, c.mem, c.dc, c.bits = 0, 0, 0, nil
}

// kickWindowResize grows the window by 1px and back. WM_SIZE reaches the
// engine's resize path, which re-evaluates the frame state and requests a new
// frame: it reopens a frame gate that stalled. The round trip is a 1px
// jiggle, invisible in practice.
func kickWindowResize(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	if vis, _, _ := procFrameIsVisible.Call(hwnd); vis == 0 {
		return false
	}
	var r frameRect
	if g, _, _ := procFrameWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); g == 0 {
		return false
	}
	w, h := int32(r.Right-r.Left), int32(r.Bottom-r.Top)
	if w <= 0 || h <= 0 {
		return false
	}
	// SWP_NOMOVE | SWP_NOZORDER | SWP_NOACTIVATE
	const flags = 0x2 | 0x4 | 0x10
	if ok, _, _ := procFrameSetWindowPos.Call(hwnd, 0, 0, 0,
		uintptr(w+1), uintptr(h), flags); ok == 0 {
		return false
	}
	time.Sleep(200 * time.Millisecond)
	procFrameSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(w), uintptr(h), flags)
	return true
}
