package rover

import (
	"context"
	"runtime"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// Tray commands that act on the TSX shell's own view state are forwarded to
// the handler the shell registers on mount. The tray itself lives in Go so
// macOS can use a template icon that follows the menu bar's appearance.
var trayCommandHook struct {
	mu sync.Mutex
	fn func(string)
}

// appRegisterTrayHandler receives the TSX shell's tray command handler.
// It is async so nsgo-tsx converts the JS callback into a Go func that
// calls back on the engine goroutine.
func appRegisterTrayHandler(_ context.Context, handler func(string)) error {
	trayCommandHook.mu.Lock()
	trayCommandHook.fn = handler
	trayCommandHook.mu.Unlock()
	return nil
}

// clearTrayHandler drops the shell callback when its TSX runtime is unmounted
// for the tray, so the old runtime is not retained by Go.
func clearTrayHandler() {
	trayCommandHook.mu.Lock()
	trayCommandHook.fn = nil
	trayCommandHook.mu.Unlock()
}

// dispatchTrayCommand runs the TSX shell's handler for command when mounted;
// otherwise commands that do not depend on view state are handled in Go.
func dispatchTrayCommand(command string) {
	trayCommandHook.mu.Lock()
	fn := trayCommandHook.fn
	trayCommandHook.mu.Unlock()
	if fn != nil {
		fn(command)
		return
	}
	if command == "dashboard" {
		rememberShellPage("dashboard")
		return
	}
	if mode, ok := strings.CutPrefix(command, "mode:"); ok {
		switch mode {
		case "rule", "global", "direct":
			_ = appSetSetting("dashboard-mode", mode)
		}
	}
}

// copyProxyEnv writes the proxy environment text from the tray without
// needing the TSX runtime mounted.
func copyProxyEnv(cx *core.Scope) {
	if cx == nil {
		return
	}
	cx.SetClipboard(trayProxyEnvText())
}

func trayProxyEnvText() string {
	mu.Lock()
	state := active
	mu.Unlock()
	port := "7890"
	if state != nil && state.db != nil {
		if value := strings.TrimSpace(state.db.Setting("mixed-port", "7890")); value != "" {
			port = value
		}
	}
	url := "http://127.0.0.1:" + port
	return "HTTP_PROXY=" + url + "\nHTTPS_PROXY=" + url + "\nALL_PROXY=socks5://127.0.0.1:" + port
}

// createNativeTray adds the native tray icon and its menu. On macOS the PNG
// is used as a template image so the system draws it in the menu bar's
// colors; Windows and Linux use the image as-is.
func createNativeTray(cx *core.Scope, icon []byte) *desktop.Tray {
	if len(icon) == 0 {
		return nil
	}
	// Pair Window.Hide in OnClosing with Focus: OrderFront alone leaves
	// Window.Visible false even after Windows has shown the native window.
	window := cx.CurrentWindow()
	restore := func() { restoreMainWindow(cx, window) }
	return desktop.NewTray(cx, desktop.TrayOptions{
		Icon:     icon,
		Template: runtime.GOOS == "darwin",
		Tooltip:  "Rover",
		OnClick:  restore,
		Menu: func() []desktop.MenuItem {
			mode := trayCurrentMode()
			return []desktop.MenuItem{
				{Label: "打开仪表盘", OnSelect: func() { restore(); dispatchTrayCommand("dashboard") }},
				{Separator: true},
				{Label: "规则模式", Checked: mode == "rule", OnSelect: func() { dispatchTrayCommand("mode:rule") }},
				{Label: "全局模式", Checked: mode == "global", OnSelect: func() { dispatchTrayCommand("mode:global") }},
				{Label: "直连模式", Checked: mode == "direct", OnSelect: func() { dispatchTrayCommand("mode:direct") }},
				{Separator: true},
				{Label: "复制代理环境变量", OnSelect: func() { copyProxyEnv(cx) }},
				{Label: "退出", OnSelect: func() { _ = appQuit() }},
			}
		},
	})
}

// setDockVisible mirrors Electron's app.dock.show/hide on macOS: closing the
// window to the tray removes the Dock icon, and showing the window brings it
// back. Other platforms have no Dock; tests replace it to record calls.
var setDockVisible = func(cx *core.Scope, visible bool) {
	if runtime.GOOS == "darwin" {
		desktop.SetDockVisible(cx, visible)
	}
}

// restoreMainWindow brings the hidden main window back, then restores its
// Dock icon on macOS, matching Electron's tray, activate and second-instance
// handlers.
func restoreMainWindow(cx *core.Scope, window *desktop.Window) {
	if window != nil {
		window.Focus()
	} else {
		desktop.OrderFront(cx)
	}
	setDockVisible(cx, true)
}

// trayCurrentMode reads the mode the same way the snapshot does, so the
// check marks follow changes made from either the UI or the tray menu.
func trayCurrentMode() string {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "rule"
	}
	switch mode := strings.ToLower(strings.TrimSpace(state.db.Setting("dashboard-mode", "rule"))); mode {
	case "global", "direct":
		return mode
	default:
		return "rule"
	}
}
