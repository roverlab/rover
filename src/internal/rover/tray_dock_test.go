package rover

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMacOSCloseHidesDockUntilRestored mirrors the Electron macOS behavior:
// closing the main window leaves Rover running with only its tray icon, and
// restoring the window from the tray or reopening the app brings the Dock
// icon back.
func TestMacOSCloseHidesDockUntilRestored(t *testing.T) {
	previous := setDockVisible
	var calls []bool
	setDockVisible = func(_ *core.Scope, visible bool) {
		calls = append(calls, visible)
	}
	t.Cleanup(func() { setDockVisible = previous })

	ui := func(*core.Scope) core.Node {
		return core.Text{Content: "Rover", TestID: "dock-test-ui"}
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return Root(cx, ui, []byte{0x89, 'P', 'N', 'G', 0x01})
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitFor("id:dock-test-ui", 5*time.Second)
	if len(calls) != 0 {
		t.Fatalf("dock visibility changed at startup: %v", calls)
	}

	if app.CloseWindow() {
		t.Fatal("close closed the window instead of hiding it to the tray")
	}
	app.Settle()
	if len(calls) != 1 || calls[0] {
		t.Fatalf("dock calls after close = %v, want [false]", calls)
	}
	if got := lastWindowAction(app); got != nsgotest.WindowHide {
		t.Fatalf("last window action after close = %v, want %v", got, nsgotest.WindowHide)
	}

	app.ClickTray("index:0", core.MouseButtonLeft)
	app.Settle()
	if len(calls) != 2 || !calls[1] {
		t.Fatalf("dock calls after tray click = %v, want [false true]", calls)
	}
	if got := lastWindowAction(app); got != nsgotest.WindowOrderFront {
		t.Fatalf("last window action after tray click = %v, want %v", got, nsgotest.WindowOrderFront)
	}

	if app.CloseWindow() {
		t.Fatal("second close closed the window")
	}
	app.Settle()
	app.Launch(nsgotest.Launch{})
	app.Settle()
	if len(calls) != 4 || calls[2] || !calls[3] {
		t.Fatalf("dock calls after reopen = %v, want [false true false true]", calls)
	}
	if got := lastWindowAction(app); got != nsgotest.WindowOrderFront {
		t.Fatalf("last window action after reopen = %v, want %v", got, nsgotest.WindowOrderFront)
	}
}

func lastWindowAction(app *nsgotest.App) nsgotest.WindowAction {
	if len(app.Window) == 0 {
		return ""
	}
	return app.Window[len(app.Window)-1].Action
}
