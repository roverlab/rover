package rover

import (
	"path/filepath"
	"testing"
)

// TestInstanceLockRejectsSecondInstance 同一份数据目录只能拿到一次实例锁：
// 第二个实例拿不到锁，退出后（释放锁）才能重新获取。
func TestInstanceLockRejectsSecondInstance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.json")
	first, err := acquireInstanceLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if !first {
		t.Fatal("first instance should acquire the lock")
	}
	defer releaseInstanceLock()

	second, err := acquireInstanceLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if second {
		releaseInstanceLock()
		t.Fatal("second instance must not acquire the lock")
	}
	// 释放第一个实例的锁之后，别的实例才能拿到。
	releaseInstanceLock()
	again, err := acquireInstanceLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if !again {
		t.Fatal("lock should be acquirable again after release")
	}
	releaseInstanceLock()
}
