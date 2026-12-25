//go:build windows

package rover

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// instanceLockFile 持有应用实例锁的文件句柄，进程存活期间一直打开；进程
// 退出（包括崩溃）时由系统自动释放，不会留下需要手工清理的锁。
var instanceLockFile *os.File

// acquireInstanceLock 用独占文件锁保证同一份数据目录只有一个应用实例。
// 第二个实例拿不到锁时返回 false，由调用方提示并从托盘打开已有窗口。
func acquireInstanceLock(dbPath string) (bool, error) {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "rover.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return false, err
	}
	var overlapped windows.Overlapped
	err = windows.LockFileEx(
		windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &overlapped,
	)
	if err != nil {
		_ = file.Close()
		// 锁被其他实例占着：这不是错误，调用方只需提示用户。
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return false, nil
		}
		return false, err
	}
	instanceLockFile = file
	return true, nil
}

// releaseInstanceLock 释放实例锁，测试用；正常运行时随进程退出释放。
func releaseInstanceLock() {
	if instanceLockFile == nil {
		return
	}
	var overlapped windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(instanceLockFile.Fd()), 0, 1, 0, &overlapped)
	_ = instanceLockFile.Close()
	instanceLockFile = nil
}

// notifyAlreadyRunning 提示用户应用已经在运行（多半在托盘里）。
func notifyAlreadyRunning() {
	text, _ := windows.UTF16PtrFromString("Rover 已经在运行，请从系统托盘图标打开窗口。")
	caption, _ := windows.UTF16PtrFromString("Rover")
	_, _ = windows.MessageBox(0, text, caption, windows.MB_OK|windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND)
}
