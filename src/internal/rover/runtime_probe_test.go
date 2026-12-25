package rover

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestTrafficSocketStopsInBackground(t *testing.T) {
	setupPageSnapshot(t)
	appBackground.Store(false)
	t.Cleanup(func() { appBackground.Store(false) })
	active.runtime = &runtimeData{}
	active.running = true
	active.runtimeCtx = t.Context()

	sendSecond := make(chan struct{})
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
		if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"up":10,"down":20}`)); err != nil {
			return
		}
		<-sendSecond
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"up":30,"down":40}`))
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

	currentTraffic := func() trafficPoint {
		r := active.runtime
		r.mu.RLock()
		defer r.mu.RUnlock()
		return r.currentTraffic
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := currentTraffic()
		if got.Up == 10 && got.Down == 20 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("foreground live traffic not recorded: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}

	appBackground.Store(true)
	close(sendSecond)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("traffic socket kept running after entering tray")
	}
	if got := currentTraffic(); got.Up != 10 || got.Down != 20 {
		t.Fatalf("background live traffic was recorded: %+v", got)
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

func TestWaitForegroundBlocksUntilRestore(t *testing.T) {
	appBackground.Store(true)
	t.Cleanup(func() { appBackground.Store(false); uiBroadcast() })
	done := make(chan bool, 1)
	go func() { done <- waitForeground(t.Context()) }()
	select {
	case <-done:
		t.Fatal("waitForeground returned while in tray")
	case <-time.After(50 * time.Millisecond):
	}
	appBackground.Store(false)
	uiBroadcast()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("waitForeground returned false after restore")
		}
	case <-time.After(time.Second):
		t.Fatal("waitForeground did not wake after restore")
	}
}

func TestSleepForegroundAbortsInTray(t *testing.T) {
	appBackground.Store(false)
	uiBroadcast()
	t.Cleanup(func() { appBackground.Store(false); uiBroadcast() })
	time.AfterFunc(30*time.Millisecond, func() {
		appBackground.Store(true)
		uiBroadcast()
	})
	start := time.Now()
	if sleepForeground(t.Context(), 5*time.Second) {
		t.Fatal("sleepForeground kept sleeping after entering tray")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("sleepForeground took too long to abort: %v", elapsed)
	}
}

func TestConnectionRefreshPausedInBackground(t *testing.T) {
	setupPageSnapshot(t)
	active.runtime = &runtimeData{}
	appBackground.Store(true)
	t.Cleanup(func() { appBackground.Store(false); uiBroadcast() })
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		http.NotFound(w, req)
	}))
	defer s.Close()
	if err := active.db.SetSetting("api-url", s.URL); err != nil {
		t.Fatal(err)
	}
	refreshPage(active, "connections", t.Context(), false)
	if hits.Load() != 0 {
		t.Fatalf("background page refresh hit kernel API %d times", hits.Load())
	}
}
