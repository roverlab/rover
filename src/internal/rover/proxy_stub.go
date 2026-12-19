//go:build !windows

package rover

import "errors"

func setWindowsSystemProxy(enable bool, host string, port int) error {
	return errors.New("当前平台不支持 Windows 系统代理注册表接口")
}

func windowsSystemProxyEnabled() bool { return false }
func windowsSystemProxyValue() string { return "" }
