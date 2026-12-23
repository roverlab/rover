package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"golang.org/x/sys/windows"
)

// Run each case in a fresh Windows target process. TestMain supplies a
// disposable store, without starting the real proxy or its background jobs.
// go tool nsgo test -target windows_x64 -run '^TestWindowMemory$' -env ROVER_MEM_CASE=dashboard -v
func TestWindowMemory(t *testing.T) {
	mode := os.Getenv("ROVER_MEM_CASE")
	if mode == "" {
		t.Skip("opt-in memory measurement: native, tsx, dashboard or tray")
	}
	oldGC := debug.SetGCPercent(50)
	defer debug.SetGCPercent(oldGC)
	oldLimit := debug.SetMemoryLimit(512 << 20)
	defer debug.SetMemoryLimit(oldLimit)
	root := tsxRoot
	var window *core.Window
	var demand func() string
	var requests atomic.Int32
	switch mode {
	case "native":
		root = func(*core.Scope) core.Node { return core.Box("flex-1") }
	case "tsx":
		root = tsx.App("empty.js", `require("nsgo").mount(() => null);`)
	case "dashboard":
	case "tray":
		fixture := freshState(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/connections" {
				http.NotFound(w, req)
				return
			}
			requests.Add(1)
			fmt.Fprint(w, `{"connections":[`)
			for i := range 64 {
				if i != 0 {
					fmt.Fprint(w, ",")
				}
				fmt.Fprintf(w, `{"id":"%d","host":"host%d.example","chains":["🇭🇰 test"]}`, i, i)
			}
			fmt.Fprint(w, `]}`)
		}))
		t.Cleanup(server.Close)
		if err := fixture.DB.SetSetting("api-url", server.URL); err != nil {
			t.Fatal(err)
		}
		fixture.EnableLiveDetails(t.Context())
		demand = fixture.RuntimePage
		root = func(cx *core.Scope) core.Node {
			window = cx.CurrentWindow()
			return Root(cx)
		}
	default:
		t.Fatal("unknown case", mode)
	}
	// PROCESS_MEMORY_COUNTERS_EX2 (Windows 11 22H2 or newer).
	type counters struct {
		Size, Faults                                         uint32
		PeakWS, WS, PeakPaged, Paged, PeakNonPaged, NonPaged uintptr
		Pagefile, PeakPagefile, Private, PrivateWS           uintptr
		SharedCommit                                         uint64
	}
	get := windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	sample := func(stage string) {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		var c counters
		c.Size = uint32(unsafe.Sizeof(c))
		ok, _, err := get.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&c)), uintptr(c.Size))
		if ok == 0 || c.PrivateWS == 0 || c.PrivateWS > c.WS {
			t.Fatalf("process memory unavailable: %+v %v", c, err)
		}
		const mib = 1 << 20
		t.Logf("%s pid=%d %s MiB: privateWS=%.2f WS=%.2f peakWS=%.2f heap=%.2f GoSysMinusReleased=%.2f", mode, os.Getpid(), stage, float64(c.PrivateWS)/mib, float64(c.WS)/mib, float64(c.PeakWS)/mib, float64(m.HeapAlloc)/mib, float64(m.Sys-m.HeapReleased)/mib)
	}
	sample("before")
	var a *nsgotest.App
	size := nsgotest.Size(defaultWindowWidth, defaultWindowHeight)
	if mode == "tray" {
		a = nsgotest.StartApp(t, func(cx *core.Scope) { cx.SetMainView(root) }, size)
	} else {
		a = nsgotest.Start(t, root, size)
	}
	if mode == "dashboard" || mode == "tray" {
		a.WaitFor("id:dashboard-traffic", 5*time.Second)
	}
	a.Settle()
	time.Sleep(3 * time.Second)
	sample("idle")
	if mode == "tray" {
		if window == nil {
			t.Fatal("requires native test window")
		}
		a.Press("id:nav-connections")
		a.WaitFor("id:connections-pause", 5*time.Second)
		check := func(want string) {
			t.Helper()
			for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
				a.Settle()
				if demand() == want {
					return
				}
				time.Sleep(25 * time.Millisecond)
			}
			t.Fatalf("expected demand %s, got %s", want, demand())
		}
		check("connections")
		time.Sleep(750 * time.Millisecond)
		if requests.Load() == 0 {
			t.Fatal("connections page did not request details")
		}
		a.Press("id:connections-pause")
		check("paused")
		a.Press("id:connections-pause")
		check("connections")
		time.Sleep(750 * time.Millisecond)
		sample("visible")
		a.Post(window.Hide)
		check("hidden")
		before := requests.Load()
		time.Sleep(2500 * time.Millisecond)
		if requests.Load() != before {
			t.Fatal("hidden view requested details")
		}
		sample("hidden")
		a.Post(window.Show)
		check("connections")
		time.Sleep(750 * time.Millisecond)
		if requests.Load() <= before {
			t.Fatal("restore failed to request new data")
		}
		sample("restored")
	}
	runtime.GC()
	sample("gc")
	debug.FreeOSMemory()
	time.Sleep(300 * time.Millisecond)
	sample("returned")
	if path := os.Getenv("ROVER_MEM_PROFILE"); path != "" {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := pprof.WriteHeapProfile(f); err != nil {
			t.Fatal(err)
		}
	}
	runtime.KeepAlive(a)
}
