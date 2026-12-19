package rover

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// setAutoLaunch mirrors the Tauri autostart lifecycle without enabling it in
// test mode. Windows uses the current-user Run key; other platforms use the
// conventional desktop autostart file when available.
func setAutoLaunch(enable bool) error {
	switch runtime.GOOS {
	case "windows":
		return setWindowsAutoLaunch(enable)
	case "darwin":
		path, err := macLaunchAgentPath()
		if err != nil {
			return err
		}
		if !enable {
			err := os.Remove(path)
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		var escaped strings.Builder
		if err := xml.EscapeText(&escaped, []byte(exe)); err != nil {
			return err
		}
		data := `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>Label</key><string>dev.nsgo.rover</string><key>ProgramArguments</key><array><string>` + escaped.String() + `</string></array><key>RunAtLoad</key><true/></dict></plist>`
		return os.WriteFile(path, []byte(data), 0600)
	case "linux":
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		path := filepath.Join(base, "autostart", "rover.desktop")
		if !enable {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		return os.WriteFile(path, []byte("[Desktop Entry]\nType=Application\nName=Rover\nExec=\""+exe+"\"\nX-GNOME-Autostart-enabled=true\n"), 0644)
	default:
		return errors.New("当前平台不支持自动启动")
	}
}

func autoLaunchEnabled() (bool, error) {
	switch runtime.GOOS {
	case "windows":
		return windowsAutoLaunchEnabled()
	case "darwin":
		path, err := macLaunchAgentPath()
		if err != nil {
			return false, err
		}
		_, err = os.Stat(path)
		if os.IsNotExist(err) {
			return false, nil
		}
		return err == nil, err
	case "linux":
		base, err := os.UserConfigDir()
		if err != nil {
			return false, err
		}
		_, err = os.Stat(filepath.Join(base, "autostart", "rover.desktop"))
		return err == nil, nil
	default:
		return false, nil
	}
}

func macLaunchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", "dev.nsgo.rover.plist"), nil
}

const launcherTaskName = "RoverLauncher"

func launcherAvailable() bool { return runtime.GOOS == "windows" }

func launcherInstalled() (bool, error) {
	if !launcherAvailable() {
		return false, nil
	}
	return windowsLauncherInstalled()
}

func launcherAction(action string) (map[string]any, error) {
	if !launcherAvailable() {
		return map[string]any{"success": false, "error": "当前平台没有启动器任务"}, nil
	}
	return windowsLauncherAction(action)
}

func boolString(value bool) string     { return strconv.FormatBool(value) }
func cleanCommand(value string) string { return strings.TrimSpace(value) }
