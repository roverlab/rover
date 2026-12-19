//go:build !windows

package rover

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

func serviceLoaded() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	_, err := os.Stat("/Library/LaunchDaemons/RoverService.plist")
	return err == nil
}

func listSystemSingboxProcesses(expectedPath string) []int {
	if runtime.GOOS != "linux" {
		return nil
	}
	expected := strings.ToLower(expectedPath)
	out, err := exec.Command("pgrep", "-x", "sing-box").Output()
	if err != nil {
		return nil
	}
	pids := []int{}
	for _, line := range strings.Split(string(out), "\n") {
		pid, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil {
			continue
		}
		link, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
		if err == nil && strings.ToLower(link) == expected {
			pids = append(pids, pid)
		}
	}
	return pids
}

func killProcessTree(pid int) error {
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return process.Kill()
}

func setWindowsAutoLaunch(bool) error         { return nil }
func windowsAutoLaunchEnabled() (bool, error) { return false, nil }

func windowsLauncherInstalled() (bool, error) { return false, nil }

func windowsLauncherAction(string) (map[string]any, error) {
	return map[string]any{"success": false, "error": "当前平台没有启动器任务"}, nil
}

// hideCommandWindow is a no-op outside Windows.
func hideCommandWindow(cmd *exec.Cmd) {}
