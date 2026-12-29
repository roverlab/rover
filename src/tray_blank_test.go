package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestTrayBlankReplacesUI checks that entering the tray unmounts the TSX tree
// down to the blank view and that returning to the foreground mounts a fresh
// UI that still works.
func TestTrayBlankReplacesUI(t *testing.T) {
	freshState(t)
	var window *core.Window
	var app *nsgotest.App
	if nsgotest.Target() != "" {
		app = nsgotest.StartApp(t, func(cx *core.Scope) {
			cx.SetMainView(func(view *core.Scope) core.Node {
				window = view.CurrentWindow()
				return Root(view)
			})
		}, nsgotest.Size(defaultWindowWidth, defaultWindowHeight))
	} else {
		app = nsgotest.Start(t, Root, nsgotest.Size(defaultWindowWidth, defaultWindowHeight))
	}
	app.WaitFor("id:dashboard-toggle", 5*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:settings-port", 5*time.Second)

	if nsgotest.Target() != "" {
		if window == nil {
			t.Fatal("requires a native window")
		}
		app.Post(window.Hide)
	} else {
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	}
	app.WaitFor("id:tray-blank", 5*time.Second)
	if app.Exists("id:settings-port") {
		t.Fatal("main UI is still mounted in the tray")
	}
	if !app.Exists("id:tray-blank") {
		t.Fatal("blank tray view is missing")
	}

	if nsgotest.Target() != "" {
		app.Post(window.Focus)
	} else {
		app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	}
	app.WaitFor("id:settings-port", 5*time.Second)
	if app.Exists("id:tray-blank") {
		t.Fatal("blank tray view is still mounted after restore")
	}
	if app.Exists("id:dashboard-toggle") {
		t.Fatal("restored shell did not remember the settings page")
	}
}
