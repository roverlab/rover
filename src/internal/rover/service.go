package rover

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type serviceClient struct{}

func (serviceClient) request(ctx context.Context, method, endpoint string, body any) (map[string]any, error) {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	conn, err := dialService(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(10 * time.Second)
	}
	_ = conn.SetDeadline(deadline)
	req, err := http.NewRequestWithContext(ctx, method, "http://roverservice"+endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Close = true
	req.Header.Set("Content-Type", "application/json")
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	var result map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.New("RoverService 返回格式错误")
	}
	if status < 200 || status >= 300 || result["success"] == false {
		detail := serviceErrorDetail(result)
		if detail == "" {
			detail = fmt.Sprintf("HTTP %d", status)
		}
		return result, fmt.Errorf("RoverService: %s", detail)
	}
	if data, ok := result["data"].(map[string]any); ok {
		return data, nil
	}
	return result, nil
}

// serviceErrorDetail mirrors Tauri roverservice::request: human-readable
// failures (e.g. 409 "sing-box is already running") live in "message", while
// "error" only holds the underlying cause and is omitted when empty. Reading
// just "error" turns those into "<nil>" and hides the retryable cases.
func serviceErrorDetail(result map[string]any) string {
	for _, key := range []string{"message", "error"} {
		if value := strings.TrimSpace(stringValue(result[key])); value != "" {
			return value
		}
	}
	return ""
}

func serviceAvailable() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := (serviceClient{}).request(ctx, http.MethodGet, "/status", nil)
	return err == nil
}

// waitForServiceAvailable polls the service socket after install. launchd and
// the Windows Service Control Manager can return from install/start before the
// daemon has created its socket, so callers enabling TUN must wait for it.
func waitForServiceAvailable(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		_, err := (serviceClient{}).request(ctx, http.MethodGet, "/status", nil)
		cancel()
		if err == nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}
func serviceStatus() map[string]any {
	supported := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	status := map[string]any{
		"platform":        runtime.GOOS,
		"supported":       supported,
		"socketAvailable": false,
		"binaryInstalled": serviceBinaryInstalled(),
		"serviceLoaded":   false,
		"running":         false,
		"available":       false,
		"installed":       false,
		"singboxRunning":  false,
	}
	if !supported {
		return status
	}
	loaded := serviceLoaded()
	status["serviceLoaded"] = loaded
	status["installed"] = serviceBinaryInstalled() && loaded
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := (serviceClient{}).request(ctx, http.MethodGet, "/status", nil)
	if err != nil {
		status["error"] = err.Error()
		return status
	}
	status["socketAvailable"] = true
	status["running"] = true
	status["available"] = true
	if pid := result["pid"]; pid != nil {
		status["pid"] = pid
	}
	version := stringValue(result["version"])
	if version != "" {
		status["version"] = version
	}
	status["needsUpgrade"] = !versionSufficient(version, "1.1.0")
	singboxCtx, singboxCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer singboxCancel()
	singbox, singboxErr := (serviceClient{}).request(singboxCtx, http.MethodGet, "/singbox/status", nil)
	if singboxErr != nil {
		return status
	}
	status["singboxRunning"] = singbox["running"] == true
	if pid := singbox["pid"]; pid != nil {
		status["singboxPid"] = pid
	}
	if start := singbox["startTime"]; start != nil {
		status["singboxStartTime"] = start
	}
	return status
}

func versionSufficient(version, expected string) bool {
	parse := func(value string) []int {
		parts := strings.Split(value, ".")
		out := make([]int, 0, len(parts))
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			n := 0
			valid := true
			for _, r := range part {
				if r < '0' || r > '9' {
					valid = false
					break
				}
				n = n*10 + int(r-'0')
			}
			if !valid {
				continue
			}
			out = append(out, n)
		}
		return out
	}
	a, b := parse(version), parse(expected)
	length := len(a)
	if len(b) > length {
		length = len(b)
	}
	for i := 0; i < length; i++ {
		av, bv := 0, 0
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		if av > bv {
			return true
		}
		if av < bv {
			return false
		}
	}
	return true
}

func serviceBinaryInstalled() bool {
	path := installedServiceBinary()
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func installedServiceBinary() string {
	name := serviceExeName()
	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("ProgramFiles")
		if base == "" {
			base = `C:\Program Files`
		}
		return filepath.Join(base, "Rover", "Helper", name)
	case "darwin":
		return filepath.Join("/Library/PrivilegedHelperTools", name)
	default:
		return ""
	}
}
func serviceInstance(path, key, expected string, directory bool) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	status, err := (serviceClient{}).request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return false, err
	}
	return checkServiceOwner(status, key, expected, directory)
}

func checkServiceOwner(status map[string]any, key, expected string, directory bool) (bool, error) {
	running, ok := status["running"].(bool)
	if !ok {
		return false, errors.New("无法确认 RoverService 实例状态")
	}
	if !running {
		return false, nil
	}
	owner := stringValue(status[key])
	if directory && owner != "" {
		owner = filepath.Dir(owner)
	}
	matches := filepath.Clean(owner) == filepath.Clean(expected)
	if runtime.GOOS == "windows" {
		matches = strings.EqualFold(filepath.Clean(owner), filepath.Clean(expected))
	}
	if owner == "" || !matches {
		return false, errors.New("RoverService 正由另一个 Rover 实例使用")
	}
	return true, nil
}

func serviceSingboxStart(configPath, binaryPath string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return (serviceClient{}).request(ctx, http.MethodPost, "/singbox/start", map[string]string{"configPath": configPath, "binaryPath": binaryPath})
}
func serviceDNSAction(action string) error {
	endpoint := "/dns/status"
	method := http.MethodGet
	if action == "start" {
		endpoint = "/dns/start"
		method = http.MethodPost
	}
	if action == "stop" {
		endpoint = "/dns/stop"
		method = http.MethodPost
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := (serviceClient{}).request(ctx, method, endpoint, nil)
	return err
}

func serviceSingboxStop() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := (serviceClient{}).request(ctx, http.MethodPost, "/singbox/stop", nil)
	return err
}

func serviceBinaryPath() string {
	return findResource(serviceExeName())
}
func serviceExeName() string {
	if runtime.GOOS == "windows" {
		return "roverservice.exe"
	}
	return "roverservice"
}

func installService(binary string) error {
	if binary == "" {
		return errors.New("RoverService binary not found. Please build it first.")
	}
	if _, err := os.Stat(binary); err != nil {
		return errors.New("RoverService binary not found. Please build it first.")
	}
	if runtime.GOOS == "windows" {
		targetDir := filepath.Dir(installedServiceBinary())
		target := installedServiceBinary()
		script := fmt.Sprintf(
			"$ErrorActionPreference = 'Stop'\nif (-not (Test-Path %s)) { New-Item -ItemType Directory -Path %s -Force | Out-Null }\nCopy-Item -Path %s -Destination %s -Force\nStart-Process -FilePath %s -ArgumentList 'install' -Wait -NoNewWindow\nWrite-Host 'Installation completed successfully'\n",
			psSingleQuote(targetDir), psSingleQuote(targetDir), psSingleQuote(binary), psSingleQuote(target), psSingleQuote(target),
		)
		return runElevatedScript(script, "install")
	}
	if runtime.GOOS == "darwin" {
		return installMacOSHelper(binary)
	}
	return runCommand(binary, "install")
}
func uninstallService(binary string) error {
	if runtime.GOOS == "windows" {
		targetDir := filepath.Dir(installedServiceBinary())
		target := installedServiceBinary()
		script := fmt.Sprintf(
			"$ErrorActionPreference = 'SilentlyContinue'\nif (Test-Path %s) { $proc = Start-Process -FilePath %s -ArgumentList 'uninstall' -Wait -NoNewWindow -PassThru }\nsc stop RoverService 2>$null\nStart-Sleep -Seconds 2\ntaskkill /F /IM roverservice.exe /T 2>$null\nStart-Sleep -Seconds 1\nsc delete RoverService 2>$null\nRemove-Item -Path %s -Force -ErrorAction SilentlyContinue\nRemove-Item -Path %s -Force -Recurse -ErrorAction SilentlyContinue\nWrite-Host 'Uninstallation completed successfully'\n",
			psSingleQuote(target), psSingleQuote(target), psSingleQuote(target), psSingleQuote(targetDir),
		)
		return runElevatedScript(script, "uninstall")
	}
	if runtime.GOOS == "darwin" {
		return runMacOSAdminScript(macOSUninstallScript(), "uninstall")
	}
	if binary == "" {
		return errors.New("未找到 roverservice 可执行文件")
	}
	return runCommand(binary, "uninstall")
}

// powerShellUTF8Prefix makes PowerShell emit redirected output as UTF-8
// instead of the console code page, so Go reads non-ASCII (Chinese) text back
// without mojibake. Failure to set it (e.g. no attached console) is harmless.
const powerShellUTF8Prefix = "try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch {}; "

// writePowerShellScript writes a .ps1 file that Windows PowerShell 5.1 parses
// as UTF-8. PowerShell 5.1 treats BOM-less scripts as the system ANSI code
// page, which corrupts Chinese paths embedded in the script.
func writePowerShellScript(path, script string) error {
	body := append([]byte("\xef\xbb\xbf"), []byte(powerShellUTF8Prefix+script)...)
	return os.WriteFile(path, body, 0600)
}

// runElevatedScript matches Tauri roverservice::run_elevated: write a temp
// script, then ask PowerShell to launch it elevated and wait.
func runElevatedScript(script, kind string) error {
	tempDir := os.TempDir()
	scriptPath := filepath.Join(tempDir, fmt.Sprintf("rover-%s-%d.ps1", kind, os.Getpid()))
	if err := writePowerShellScript(scriptPath, script); err != nil {
		return errors.New("Failed to write temp script")
	}
	defer os.Remove(scriptPath)
	elevate := fmt.Sprintf(`%sStart-Process powershell -ArgumentList '-NoProfile -ExecutionPolicy Bypass -File "%s"' -Verb RunAs -Wait`, powerShellUTF8Prefix, scriptPath)
	cmd := exec.Command("powershell", "-NoProfile", "-Command", elevate)
	hideCommandWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(decodeWindowsOutput(out))
		if detail == "" {
			detail = err.Error()
		}
		return errors.New(detail)
	}
	return nil
}

// runElevatedService 以管理员权限运行 roverservice。必须传入绝对路径：
// Start-Process -Verb RunAs 通过 ShellExecute 提权，相对路径会被解析到错误目录。
func runElevatedService(binary, action string) error {
	script := fmt.Sprintf("$ErrorActionPreference='Stop'; $p=Start-Process -FilePath %s -ArgumentList %s -Verb RunAs -Wait -PassThru; exit $p.ExitCode", psSingleQuote(binary), psSingleQuote(action))
	return runElevatedPowerShell(script)
}

func psSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
func runCommand(binary string, args ...string) error {
	cmd := exec.Command(binary, args...)
	hideCommandWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %s", err, strings.TrimSpace(decodeWindowsOutput(out)))
	}
	return nil
}
func runElevatedPowerShell(script string) error {
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", powerShellUTF8Prefix+script)
	hideCommandWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("提权操作失败：%s %s", err, strings.TrimSpace(decodeWindowsOutput(out)))
	}
	return nil
}

// errElevationCanceled marks a dismissed macOS administrator authorization
// dialog. Callers treat it as a no-op instead of showing an error, matching
// Electron's isUserCanceled result.
var errElevationCanceled = errors.New("用户已取消授权")

const (
	macOSHelperDir    = "/Library/PrivilegedHelperTools"
	macOSHelperBinary = macOSHelperDir + "/roverservice"
	macOSSocketPath   = "/var/run/roverservice.sock"
	macOSPidPath      = "/var/run/roverservice.pid"
)

// macOSTempDir is /tmp in production; overridden in tests.
var macOSTempDir = "/tmp"

// shellSingleQuote quotes a path for /bin/sh, escaping embedded single quotes.
func shellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func macOSInstallScript(tempBinary string) string {
	temp := shellSingleQuote(tempBinary)
	dir := shellSingleQuote(macOSHelperDir)
	target := shellSingleQuote(macOSHelperBinary)
	return fmt.Sprintf(`set -e
if [ ! -f %s ]; then
    echo "Error: Temp binary not found: %s" >&2
    exit 1
fi
mkdir -p %s
cp %s %s
chmod 755 %s
chown root:wheel %s
codesign --sign - %s 2>/dev/null || true
%s install
rm -f %s
`, temp, temp, dir, temp, target, target, target, target, target, temp)
}

func macOSUninstallScript() string {
	target := shellSingleQuote(macOSHelperBinary)
	return fmt.Sprintf(`%s uninstall 2>/dev/null || true
rm -f %s
rm -f %s
rm -f %s
`, target, target, shellSingleQuote(macOSSocketPath), shellSingleQuote(macOSPidPath))
}

func macOSAppleScript(scriptPath string) string {
	return fmt.Sprintf(`do shell script "/bin/sh %s" with administrator privileges`, shellSingleQuote(scriptPath))
}

func isElevationCanceled(output []byte) bool {
	text := string(output)
	return strings.Contains(text, "User canceled") ||
		strings.Contains(text, "User cancelled") ||
		strings.Contains(text, "用户取消") ||
		strings.Contains(text, "用户已取消") ||
		strings.Contains(text, "(-128)")
}

var runOSAScript = func(appleScript string) ([]byte, error) {
	return exec.Command("osascript", "-e", appleScript).CombinedOutput()
}

// runMacOSAdminScript mirrors Electron's runWithAdminPrivileges: write a temp
// script and let osascript run it with administrator privileges, which shows
// the system authorization dialog. The script file keeps shell quoting simple.
func runMacOSAdminScript(script, kind string) error {
	tempScript, err := os.CreateTemp(macOSTempDir, "rover-"+kind+"-*.sh")
	if err != nil {
		return fmt.Errorf("Failed to write temp script: %w", err)
	}
	scriptPath := tempScript.Name()
	defer os.Remove(scriptPath)
	if err := tempScript.Chmod(0700); err != nil {
		tempScript.Close()
		return fmt.Errorf("Failed to write temp script: %w", err)
	}
	if _, err := tempScript.WriteString(strings.TrimSpace(script) + "\n"); err != nil {
		tempScript.Close()
		return fmt.Errorf("Failed to write temp script: %w", err)
	}
	if err := tempScript.Close(); err != nil {
		return fmt.Errorf("Failed to write temp script: %w", err)
	}
	out, err := runOSAScript(macOSAppleScript(scriptPath))
	if err == nil {
		return nil
	}
	if isElevationCanceled(out) {
		return errElevationCanceled
	}
	detail := strings.TrimSpace(string(out))
	if detail == "" {
		detail = err.Error()
	}
	return errors.New(detail)
}

// installMacOSHelper mirrors Electron's installMacOS. The binary is first
// copied to /tmp as the normal user so the privileged script can read it
// without hitting macOS TCC restrictions on user directories.
func installMacOSHelper(binary string) error {
	tempBinary, err := os.CreateTemp(macOSTempDir, "roverservice-temp-")
	if err != nil {
		return fmt.Errorf("Failed to prepare binary for installation: %w", err)
	}
	tempPath := tempBinary.Name()
	defer os.Remove(tempPath)
	source, err := os.Open(binary)
	if err != nil {
		tempBinary.Close()
		return fmt.Errorf("Failed to prepare binary for installation: %w", err)
	}
	defer source.Close()
	if _, err := io.Copy(tempBinary, source); err != nil {
		tempBinary.Close()
		return fmt.Errorf("Failed to prepare binary for installation: %w", err)
	}
	if err := tempBinary.Close(); err != nil {
		return fmt.Errorf("Failed to prepare binary for installation: %w", err)
	}
	return runMacOSAdminScript(macOSInstallScript(tempPath), "install")
}

func setSystemProxy(enable bool, host string, port int) error {
	if runtime.GOOS == "windows" {
		return setWindowsSystemProxy(enable, host, port)
	}
	if runtime.GOOS == "darwin" {
		state := "off"
		if enable {
			state = "on"
		}
		for _, kind := range []string{"-setwebproxy", "-setsecurewebproxy", "-setsocksfirewallproxy"} {
			if err := runCommand("networksetup", kind, "Wi-Fi", host, strconv.Itoa(port)); err != nil {
				return err
			}
		}
		for _, kind := range []string{"-setwebproxystate", "-setsecurewebproxystate", "-setsocksfirewallproxystate"} {
			if err := runCommand("networksetup", kind, "Wi-Fi", state); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.New("当前平台不支持系统代理")
}
func systemProxyEnabled() bool {
	if runtime.GOOS != "windows" {
		return false
	}
	return windowsSystemProxyEnabled()
}
