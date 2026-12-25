package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestVisualBaseline captures each top-level page and the policy editor/detail
// surfaces at the same desktop viewport used by the original Tauri window.
// Run with: go tool nsgo test -target windows_x64 -run TestVisualBaseline .
// The target stores PNGs under .nsgo/test/screenshots/<target>/.
func TestVisualBaseline(t *testing.T) {
	freshState(t)
	app := nsgotest.Start(t, Root, nsgotest.Size(defaultWindowWidth, defaultWindowHeight))
	pages := []struct {
		id   string
		file string
	}{
		{"dashboard", "visual/dashboard.png"},
		{"proxies", "visual/proxies.png"},
		{"profiles", "visual/profiles.png"},
		{"logs", "visual/logs.png"},
		{"connections", "visual/connections.png"},
		{"stats", "visual/stats.png"},
		{"policies", "visual/policies.png"},
		{"dns", "visual/dns-policies.png"},
		{"providers", "visual/rule-providers.png"},
		{"settings", "visual/settings.png"},
	}
	for _, page := range pages {
		app.Press("id:nav-" + page.id)
		app.WaitFor("id:"+map[string]string{
			"dashboard": "dashboard-toggle", "proxies": "proxies-test-all", "profiles": "profiles-add", "logs": "logs-search",
			"connections": "connections-search", "stats": "stats-empty", "policies": "open-create", "dns": "dns-add", "providers": "providers-add", "settings": "settings-port",
		}[page.id], 5*time.Second)
		if page.id == "dashboard" {
			app.WaitFor("id:dashboard-traffic", 5*time.Second)
		}
		app.Screenshot(page.file)
	}

	app.Press("id:nav-policies")
	app.WaitFor("id:open-create", 5*time.Second)
	app.Press("id:open-create")
	app.WaitFor("id:editor-modal", 5*time.Second)
	app.Screenshot("visual/policy-editor.png")
	app.Press("id:editor-cancel")
	app.Press("id:more-sample01")
	app.WaitFor("id:detail-sample01", 5*time.Second)
	app.Press("id:detail-sample01")
	app.WaitFor("id:detail-modal", 5*time.Second)
	app.Screenshot("visual/policy-detail.png")
	app.Press("id:detail-close")
	app.Press("id:more-sample01")
	app.WaitFor("id:delete-sample01", 5*time.Second)
	app.Press("id:delete-sample01")
	app.WaitFor("id:delete-modal", 5*time.Second)
	app.Screenshot("visual/policy-delete.png")
	app.Press("id:delete-modal-cancel")

	app.Press("id:nav-dns")
	app.WaitFor("id:dns-add", 5*time.Second)
	app.Press("id:dns-servers-add")
	app.WaitFor("id:dns-servers-dialog", 5*time.Second)
	app.Screenshot("visual/dns-servers-dialog.png")
	app.Press("id:dns-server-add")
	app.WaitFor("id:dns-server-form-dialog", 5*time.Second)
	app.Screenshot("visual/dns-server-form.png")
	app.Press("id:dns-server-cancel")
	app.Press("id:dns-servers-dialog-x")
	app.Press("id:dns-add")
	app.WaitFor("id:dns-dialog", 5*time.Second)
	app.Screenshot("visual/dns-policy-form.png")
	app.Press("id:dns-dialog-x")

	app.Press("id:nav-policies")
	app.WaitFor("id:open-create", 5*time.Second)
	app.Press("id:open-create")
	app.WaitFor("id:editor-modal", 5*time.Second)
	app.Press("id:editor-open-rule-editor")
	app.WaitFor("id:policy-rule-editor", 5*time.Second)
	app.Screenshot("visual/policy-rule-editor.png")
	app.Press("id:policy-rule-editor-cancel")
	app.Press("id:editor-cancel")

	app.Press("id:nav-settings")
	app.WaitFor("id:settings-theme-dark", 5*time.Second)
	app.Press("id:settings-theme-dark")
	app.Press("id:nav-dashboard")
	app.WaitFor("id:dashboard-traffic", 5*time.Second)
	app.Screenshot("visual/dashboard-dark.png")
}
