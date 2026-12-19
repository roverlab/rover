//go:build windows

package rover

import (
	"fmt"
	"strconv"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const internetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

var internetSetOption = windows.NewLazySystemDLL("wininet.dll").NewProc("InternetSetOptionW")

func setWindowsSystemProxy(enable bool, host string, port int) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, internetSettingsKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	value := uint32(0)
	if enable {
		value = 1
		if err := key.SetStringValue("ProxyServer", fmt.Sprintf("%s:%d", host, port)); err != nil {
			return err
		}
	}
	if err := key.SetDWordValue("ProxyEnable", value); err != nil {
		return err
	}
	const settingsChanged, refresh = 39, 37
	internetSetOption.Call(0, settingsChanged, 0, 0)
	internetSetOption.Call(0, refresh, 0, 0)
	return nil
}

func windowsSystemProxyEnabled() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue("ProxyEnable")
	return err == nil && value == 1
}

func windowsSystemProxyValue() string {
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil {
		return ""
	}
	return strconv.FormatUint(value, 10)
}
