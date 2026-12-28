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
	app := nsgotest.Start(t, Root, nsgotest.Size(defaultWindowWidth, defaultWindowHeight))
	app.WaitFor("id:dashboard-toggle", 5*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:settings-port", 5*time.Second)

	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Settle()
	if app.Exists("id:settings-port") {
		t.Fatal("main UI is still mounted in the tray")
	}
	if !app.Exists("id:tray-blank") {
		t.Fatal("blank tray view is missing")
	}

	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Settle()
	app.WaitFor("id:settings-port", 5*time.Second)
	if app.Exists("id:tray-blank") {
		t.Fatal("blank tray view is still mounted after restore")
	}
	if app.Exists("id:dashboard-toggle") {
		t.Fatal("restored shell did not remember the settings page")
	}
}
