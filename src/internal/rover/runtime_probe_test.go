package rover

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestTrafficSocketRecordsForegroundTraffic(t *testing.T) {
	setupPageSnapshot(t)
	active.runtime = &runtimeData{}
	active.running = true
	active.runtimeCtx = t.Context()

	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/traffic" {
			http.NotFound(w, req)
			return
		}
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, req, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"up":10,"down":20}`))
	}))
	defer s.Close()
	if err := active.db.SetSetting("api-url", s.URL); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		openTrafficWebSocket(ctx, active)
		close(done)
	}()

	r := active.runtime
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.RLock()
		got := r.currentTraffic
		r.mu.RUnlock()
		if got.Up == 10 && got.Down == 20 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("foreground live traffic not recorded: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("traffic socket ignored context cancellation")
	}
}

func TestKernelProbeReusesServiceStatus(t *testing.T) {
	state := &appState{
		runtime: &runtimeData{
			service: map[string]any{
				"singboxRunning":   true,
				"singboxPid":       float64(4321),
				"singboxStartTime": float64(1_700_000_000),
			},
			serviceAt: time.Now(),
		},
	}
	probe := probeKernelStatus(state)
	if !probe.running || probe.pid != 4321 || probe.startedAt != 1_700_000_000_000 {
		t.Fatalf("probe did not reuse cached service status: %+v", probe)
	}
}
