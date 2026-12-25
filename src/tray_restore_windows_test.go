package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestTrayRestoreInteraction(t *testing.T) {
	st := freshState(t)
	st.EnableLiveDetails(t.Context())
	var window *core.Window
	a := nsgotest.StartApp(t, func(cx *core.Scope) {
		cx.SetMainView(func(cx *core.Scope) core.Node {
			window = cx.CurrentWindow()
			return Root(cx)
		})
	}, nsgotest.Size(1000, 700))
	a.WaitFor("id:dashboard-traffic", 5*time.Second)
	check := func(page string) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			a.Settle()
			if st.RuntimePage() == page {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("wanted %s, got %s", page, st.RuntimePage())
	}
	check("dashboard")
	st.AddTraffic(1024, 0)
	a.WaitFor("text:1K/s", 3*time.Second)
	// CloseWindow is headless-only; the native OnClosing handler cancels and hides.
	a.Post(window.Hide)
	check("hidden")
	time.Sleep(3 * time.Second) // wait past the delayed tray memory reclaim
	st.AddTraffic(2048, 0)
	a.ClickTrayIndex(0, core.MouseButtonLeft)
	check("dashboard")
	st.AddTraffic(3072, 0)
	a.WaitFor("text:3K/s", 3*time.Second)
	a.Post(func() {
		if !window.Visible() {
			t.Error("tray click left window hidden")
		}
	})
	a.Press("id:nav-settings")
	check("settings")
	a.Post(window.Hide)
	check("hidden")
	a.ClickTrayIndex(0, core.MouseButtonRight)
	a.ChoosePopup("打开仪表盘")
	check("dashboard")
	st.AddTraffic(4096, 0)
	a.WaitFor("text:4K/s", 3*time.Second)
	a.Post(func() {
		if !window.Visible() {
			t.Error("tray restored native window but framework still considers it hidden")
		}
	})
	a.Settle()
}
