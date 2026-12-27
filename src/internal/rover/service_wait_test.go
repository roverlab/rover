package rover

import (
	"testing"
	"time"
)

func TestWaitForServiceAvailableReturnsPromptly(t *testing.T) {
	start := time.Now()
	_ = waitForServiceAvailable(300 * time.Millisecond)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("wait took too long: %v", elapsed)
	}
}
