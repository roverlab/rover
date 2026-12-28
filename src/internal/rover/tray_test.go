package rover

import (
	"context"
	"testing"
)

func TestTrayCommandsWithoutUIRuntime(t *testing.T) {
	setupPageSnapshot(t)
	_ = appRegisterTrayHandler(context.Background(), func(string) {
		t.Fatal("old TSX tray handler must not run after unmount")
	})
	clearTrayHandler()
	if trayCommandHook.fn != nil {
		t.Fatal("clearTrayHandler kept the old callback")
	}

	dispatchTrayCommand("mode:global")
	if got := active.db.Setting("dashboard-mode", ""); got != "global" {
		t.Fatalf("mode after tray command = %q, want global", got)
	}
	dispatchTrayCommand("mode:direct")
	if got := active.db.Setting("dashboard-mode", ""); got != "direct" {
		t.Fatalf("mode after tray command = %q, want direct", got)
	}

	if err := appSetRuntimePage("settings"); err != nil {
		t.Fatal(err)
	}
	if err := appSetRuntimePage("hidden"); err != nil {
		t.Fatal(err)
	}
	if err := appSetRuntimePage("paused"); err != nil {
		t.Fatal(err)
	}
	if got := appInitialPage(); got != "settings" {
		t.Fatalf("remembered page after hidden/paused = %q, want settings", got)
	}
	dispatchTrayCommand("dashboard")
	if got := appInitialPage(); got != "dashboard" {
		t.Fatalf("remembered page after tray dashboard command = %q, want dashboard", got)
	}

	if err := active.db.SetSetting("mixed-port", "7891"); err != nil {
		t.Fatal(err)
	}
	if got, want := trayProxyEnvText(), "HTTP_PROXY=http://127.0.0.1:7891\nHTTPS_PROXY=http://127.0.0.1:7891\nALL_PROXY=socks5://127.0.0.1:7891"; got != want {
		t.Fatalf("proxy env = %q, want %q", got, want)
	}
}
