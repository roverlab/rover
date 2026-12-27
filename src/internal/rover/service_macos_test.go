package rover

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func scriptPathFromAppleScript(t *testing.T, appleScript string) string {
	t.Helper()
	const prefix = `do shell script "/bin/sh '`
	const suffix = `'" with administrator privileges`
	if !strings.HasPrefix(appleScript, prefix) || !strings.HasSuffix(appleScript, suffix) {
		t.Fatalf("unexpected AppleScript: %q", appleScript)
	}
	return strings.TrimSuffix(strings.TrimPrefix(appleScript, prefix), suffix)
}

func TestMacOSInstallScript(t *testing.T) {
	script := macOSInstallScript("/tmp/roverservice-temp-123")
	for _, want := range []string{
		"set -e",
		"mkdir -p '/Library/PrivilegedHelperTools'",
		"cp '/tmp/roverservice-temp-123' '/Library/PrivilegedHelperTools/roverservice'",
		"chmod 755 '/Library/PrivilegedHelperTools/roverservice'",
		"chown root:wheel '/Library/PrivilegedHelperTools/roverservice'",
		"codesign --sign - '/Library/PrivilegedHelperTools/roverservice' 2>/dev/null || true",
		"'/Library/PrivilegedHelperTools/roverservice' install",
		"rm -f '/tmp/roverservice-temp-123'",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("install script missing %q:\n%s", want, script)
		}
	}
	if got := shellSingleQuote("/tmp/rover's app/binary"); got != `'/tmp/rover'\''s app/binary'` {
		t.Fatalf("shellSingleQuote = %q", got)
	}
}

func TestMacOSUninstallScript(t *testing.T) {
	script := macOSUninstallScript()
	for _, want := range []string{
		"'/Library/PrivilegedHelperTools/roverservice' uninstall 2>/dev/null || true",
		"rm -f '/Library/PrivilegedHelperTools/roverservice'",
		"rm -f '/var/run/roverservice.sock'",
		"rm -f '/var/run/roverservice.pid'",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("uninstall script missing %q:\n%s", want, script)
		}
	}
}

func TestMacOSAppleScript(t *testing.T) {
	got := macOSAppleScript("/tmp/rover-install-123.sh")
	want := `do shell script "/bin/sh '/tmp/rover-install-123.sh'" with administrator privileges`
	if got != want {
		t.Fatalf("appleScript = %q, want %q", got, want)
	}
}

func TestIsElevationCanceled(t *testing.T) {
	cases := []struct {
		output string
		want   bool
	}{
		{"execution error: User canceled. (-128)\n", true},
		{"用户已取消。 (-128)\n", true},
		{"用户取消授权 (-128)\n", true},
		{"User cancelled. (-128)\n", true},
		{"execution error: RoverService must be run as root. (1)\n", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isElevationCanceled([]byte(tc.output)); got != tc.want {
			t.Errorf("isElevationCanceled(%q) = %v, want %v", tc.output, got, tc.want)
		}
	}
}

func TestRunMacOSAdminScript(t *testing.T) {
	oldTempDir, oldRunner := macOSTempDir, runOSAScript
	t.Cleanup(func() { macOSTempDir, runOSAScript = oldTempDir, oldRunner })
	macOSTempDir = t.TempDir()

	var capturedScript, appleScript string
	runOSAScript = func(script string) ([]byte, error) {
		appleScript = script
		path := scriptPathFromAppleScript(t, script)
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		capturedScript = string(body)
		return nil, nil
	}

	if err := runMacOSAdminScript(macOSUninstallScript(), "uninstall"); err != nil {
		t.Fatalf("runMacOSAdminScript = %v", err)
	}
	if want := strings.TrimSpace(macOSUninstallScript()) + "\n"; capturedScript != want {
		t.Fatalf("temp script content = %q, want %q", capturedScript, want)
	}
	if _, err := os.Stat(scriptPathFromAppleScript(t, appleScript)); !os.IsNotExist(err) {
		t.Fatalf("temp script was not cleaned up: %q", appleScript)
	}

	runOSAScript = func(string) ([]byte, error) {
		return []byte("execution error: User canceled. (-128)\n"), errors.New("exit status 1")
	}
	if err := runMacOSAdminScript(macOSUninstallScript(), "uninstall"); !errors.Is(err, errElevationCanceled) {
		t.Fatalf("canceled authorization = %v, want errElevationCanceled", err)
	}

	runOSAScript = func(string) ([]byte, error) {
		return []byte("Failed to install service: permission denied\n"), errors.New("exit status 1")
	}
	if err := runMacOSAdminScript(macOSUninstallScript(), "uninstall"); err == nil || errors.Is(err, errElevationCanceled) || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("failed authorization = %v, want underlying error", err)
	}
}

func TestInstallMacOSHelperCopiesTempBinary(t *testing.T) {
	oldTempDir, oldRunner := macOSTempDir, runOSAScript
	t.Cleanup(func() { macOSTempDir, runOSAScript = oldTempDir, oldRunner })
	macOSTempDir = t.TempDir()

	source := filepath.Join(t.TempDir(), "roverservice")
	if err := os.WriteFile(source, []byte("helper-binary"), 0755); err != nil {
		t.Fatal(err)
	}

	var capturedScript, tempPath string
	runOSAScript = func(script string) ([]byte, error) {
		path := scriptPathFromAppleScript(t, script)
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		capturedScript = string(body)
		// The temp script must install from the copied temp binary, not the app bundle.
		for _, line := range strings.Split(capturedScript, "\n") {
			if strings.HasPrefix(line, "cp '") {
				tempPath = strings.Trim(strings.Split(line, " ")[1], "'")
				content, err := os.ReadFile(tempPath)
				if err != nil || string(content) != "helper-binary" {
					return []byte("temp binary mismatch"), errors.New("exit status 1")
				}
			}
		}
		return nil, nil
	}

	if err := installMacOSHelper(source); err != nil {
		t.Fatalf("installMacOSHelper = %v", err)
	}
	if !strings.Contains(capturedScript, "'/Library/PrivilegedHelperTools/roverservice' install") {
		t.Fatalf("install script did not invoke helper install:\n%s", capturedScript)
	}
	if tempPath == "" {
		t.Fatalf("install script did not copy a temp binary:\n%s", capturedScript)
	}
	if _, err := os.Stat(tempPath); !os.IsNotExist(err) {
		t.Fatalf("temp binary was not cleaned up: %s", tempPath)
	}
}
