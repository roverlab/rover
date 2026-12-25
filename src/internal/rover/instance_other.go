//go:build !windows

package rover

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// instanceLockFile 持有应用实例锁的文件句柄，进程存活期间一直打开；进程
// 退出（包括崩溃）时由系统自动释放，不会留下需要手工清理的锁。
var instanceLockFile *os.File

// acquireInstanceLock 用独占文件锁保证同一份数据目录只有一个应用实例。
func acquireInstanceLock(dbPath string) (bool, error) {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "rover.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return false, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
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
	_ = unix.Flock(int(instanceLockFile.Fd()), unix.LOCK_UN)
	_ = instanceLockFile.Close()
	instanceLockFile = nil
}

// notifyAlreadyRunning 提示用户应用已经在运行（多半在托盘里）。
func notifyAlreadyRunning() {
	fmt.Fprintln(os.Stderr, "Rover 已经在运行，请从系统托盘图标打开窗口。")
}
