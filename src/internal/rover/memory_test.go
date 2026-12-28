package rover

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestTrayMemoryReclaimer(t *testing.T) {
	t.Run("releases after entering tray", func(t *testing.T) {
		done := make(chan struct{}, 1)
		r := newTrayMemoryReclaimer(10*time.Millisecond, func() {
			done <- struct{}{}
		})
		r.setBackground(true)
		defer r.stop()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("tray memory release did not fire")
		}
	})

	t.Run("restore cancels pending release", func(t *testing.T) {
		var fired atomic.Bool
		r := newTrayMemoryReclaimer(40*time.Millisecond, func() { fired.Store(true) })
		r.setBackground(true)
		r.setBackground(false)
		time.Sleep(120 * time.Millisecond)
		if fired.Load() {
			t.Fatal("tray memory release fired after returning to foreground")
		}
	})

	t.Run("repeated tray entry keeps one pending release", func(t *testing.T) {
		var count atomic.Int32
		done := make(chan struct{}, 1)
		r := newTrayMemoryReclaimer(30*time.Millisecond, func() {
			count.Add(1)
			done <- struct{}{}
		})
		r.setBackground(true)
		r.setBackground(true)
		r.setBackground(true)
		defer r.stop()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("tray memory release did not fire")
		}
		time.Sleep(80 * time.Millisecond)
		if got := count.Load(); got != 1 {
			t.Fatalf("release count = %d, want 1", got)
		}
	})

	t.Run("restore is not blocked by a running release", func(t *testing.T) {
		started := make(chan struct{})
		unblock := make(chan struct{})
		r := newTrayMemoryReclaimer(0, func() {
			close(started)
			<-unblock
		})
		r.setBackground(true)
		select {
		case <-started:
		case <-time.After(time.Second):
			close(unblock)
			t.Fatal("tray memory release did not start")
		}

		restored := make(chan struct{})
		go func() {
			r.setBackground(false)
			close(restored)
		}()
		select {
		case <-restored:
		case <-time.After(time.Second):
			close(unblock)
			t.Fatal("restore blocked on running tray memory release")
		}
		close(unblock)
	})
}
