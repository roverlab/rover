//go:build windows

package rover

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func serviceLoaded() bool {
	manager, err := mgr.Connect()
	if err != nil {
		return false
	}
	defer manager.Disconnect()
	service, err := manager.OpenService("RoverService")
	if err != nil {
		return false
	}
	defer service.Close()
	status, err := service.Query()
	return err == nil && status.State == svc.Running
}

func listSystemSingboxProcesses(expectedPath string) []int {
	if strings.TrimSpace(expectedPath) == "" {
		return nil
	}
	expected := filepath.Clean(expectedPath)
	expectedName := strings.ToLower(filepath.Base(expected))
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil
	}
	pids := []int{}
	for {
		if strings.ToLower(windows.UTF16ToString(entry.ExeFile[:])) == expectedName {
			if path, ok := windowsProcessImagePath(entry.ProcessID); ok && strings.EqualFold(filepath.Clean(path), expected) {
				pids = append(pids, int(entry.ProcessID))
			}
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			break
		}
	}
	return pids
}

// windowsProcessImagePath resolves the full executable path of pid with the
// native API instead of spawning PowerShell/Get-Process on every status poll.
func windowsProcessImagePath(pid uint32) (string, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(handle)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	err = windows.QueryFullProcessImageName(handle, 0, &buf[0], &size)
	if err != nil {
		if size == 0 || size > 32768 {
			return "", false
		}
		buf = make([]uint16, size)
		size = uint32(len(buf))
		if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size); err != nil {
			return "", false
		}
	}
	if size == 0 {
		return "", false
	}
	return windows.UTF16ToString(buf[:size]), true
}

func killProcessTree(pid int) error {
	cmd := exec.Command("taskkill", "/pid", strconv.Itoa(pid), "/f", "/t")
	hideCommandWindow(cmd)
	if err := cmd.Run(); err != nil {
		return err
	}
	return nil
}

const autoLaunchValue = "Rover"

func setWindowsAutoLaunch(enable bool) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if !enable {
		if err := key.DeleteValue(autoLaunchValue); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return key.SetStringValue(autoLaunchValue, `"`+filepath.Clean(exe)+`"`)
}

func windowsLauncherInstalled() (bool, error) {
	cmd := exec.Command("schtasks", "/Query", "/TN", launcherTaskName, "/FO", "LIST")
	hideCommandWindow(cmd)
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	if _, ok := err.(*exec.ExitError); ok {
		return false, nil
	}
	return false, err
}

func windowsLauncherAction(action string) (map[string]any, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	var args []string
	switch action {
	case "install":
		args = []string{"/Create", "/F", "/SC", "ONLOGON", "/RL", "LIMITED", "/TN", launcherTaskName, "/TR", `"` + filepath.Clean(exe) + `"`}
	case "uninstall":
		args = []string{"/Delete", "/F", "/TN", launcherTaskName}
	case "run":
		args = []string{"/Run", "/TN", launcherTaskName}
	default:
		return nil, errors.New("未知启动器操作")
	}
	cmd := exec.Command("schtasks", args...)
	hideCommandWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(decodeWindowsOutput(out))
		if detail == "" {
			detail = err.Error()
		}
		return map[string]any{"success": false, "error": detail}, nil
	}
	return map[string]any{"success": true}, nil
}

func windowsAutoLaunchEnabled() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE)
	if err != nil {
		if err == registry.ErrNotExist {
			return false, nil
		}
		return false, err
	}
	defer key.Close()
	_, _, err = key.GetStringValue(autoLaunchValue)
	if err == registry.ErrNotExist {
		return false, nil
	}
	return err == nil, err
}

// hideCommandWindow keeps helper commands (version probes, rule-set conversion,
// PowerShell dialogs) from flashing a console window in the GUI process. The
// release build uses the GUI subsystem, so spawning a console program without
// CREATE_NO_WINDOW creates a visible console that flashes. HideWindow covers
// processes that ignore the creation flag.
func hideCommandWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000 // CREATE_NO_WINDOW
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
}
