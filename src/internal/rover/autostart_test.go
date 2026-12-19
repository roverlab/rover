package rover

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMacLaunchAgentLifecycle(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS-only LaunchAgent contract test")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := setAutoLaunch(true); err != nil {
		t.Fatal(err)
	}
	enabled, err := autoLaunchEnabled()
	if err != nil || !enabled {
		t.Fatalf("enabled=%v err=%v", enabled, err)
	}
	data, err := os.ReadFile(filepath.Join(home, "Library", "LaunchAgents", "dev.nsgo.rover.plist"))
	if err != nil || !strings.Contains(string(data), "<key>RunAtLoad</key><true/>") {
		t.Fatalf("plist=%s err=%v", data, err)
	}
	if err := setAutoLaunch(false); err != nil {
		t.Fatal(err)
	}
	enabled, err = autoLaunchEnabled()
	if err != nil || enabled {
		t.Fatalf("enabled after disable=%v err=%v", enabled, err)
	}
}
