package rover

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRuntimePageDemand(t *testing.T) {
	setupPageSnapshot(t)
	var proxies, connections atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/proxies":
			proxies.Add(1)
			fmt.Fprint(w, `{"proxies":{"server":{"type":"ss"}}}`)
		case "/connections":
			connections.Add(1)
			fmt.Fprint(w, `{"connections":[{"id":"http"}]}`)
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
		}
	}))
	defer s.Close()
	if err := active.db.SetSetting("api-url", s.URL); err != nil {
		t.Fatal(err)
	}
	r := &runtimeData{}
	active.runtime = r
	active.testMode = false
	active.runtimeCtx = t.Context()
	active.logPath = filepath.Join(t.TempDir(), "sing-box.log")
	active.configPath = filepath.Join(filepath.Dir(active.logPath), "config.json")
	if err := os.WriteFile(active.logPath, []byte("sample\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, page := range []string{"", "dashboard", "dns", "settings", "providers", "policies"} {
		if err := appSetRuntimePage(page); err != nil {
			t.Fatal(err)
		}
		refreshRuntime(active, false)
		if proxies.Load()+connections.Load() != 0 || r.logs != nil {
			t.Fatalf("unexpected collection for %q", page)
		}
	}
	if err := appSetRuntimePage("proxies"); err != nil {
		t.Fatal(err)
	}
	if err := appRuntimeAction("refresh"); err != nil || len(r.proxies) != 1 || proxies.Load() != 1 {
		t.Fatalf("manual proxy refresh: %v %+v", err, r.proxies)
	}
	r.setPage(t.Context(), "profiles")
	refreshRuntime(active, false)
	if proxies.Load() != 1 {
		t.Fatal("idle profiles page polled proxy details")
	}
	refreshRuntime(active, true)
	if len(r.proxies) != 1 || proxies.Load() != 2 || connections.Load() != 0 || r.logs != nil {
		t.Fatal("profile node lookup must collect only proxies")
	}
	ctx := r.setPage(t.Context(), "connections")
	refreshRuntime(active, false)
	if len(r.connections) != 1 || r.proxies != nil || r.logs != nil || connections.Load() != 1 {
		t.Fatal("connections page should fetch only HTTP fallback")
	}
	r.setConnections(ctx, []map[string]any{{"id": "socket"}})
	refreshRuntime(active, false)
	if connections.Load() != 1 || r.connections[0]["id"] != "socket" {
		t.Fatal("fresh socket data should suppress HTTP")
	}
	r.connectionsWSAt = time.Now().Add(-4 * time.Second)
	refreshRuntime(active, false)
	if connections.Load() != 2 || r.connections[0]["id"] != "http" {
		t.Fatal("stale socket data should fall back to HTTP")
	}
	r.setPage(t.Context(), "logs")
	refreshRuntime(active, false)
	r.setConnections(ctx, []map[string]any{{"id": "stale"}})
	r.publish(ctx, nil, nil, nil, "stale", true, time.Now())
	if len(r.logs) != 1 || r.connections != nil || r.lastError != "" || proxies.Load()+connections.Load() != 4 {
		t.Fatal("stale socket/HTTP changed logs page")
	}
	if err := appRuntimeAction("clearLogs"); err != nil || len(r.logs) != 0 {
		t.Fatalf("clear logs: %v", err)
	}
	refreshRuntime(active, false)
	if len(r.logs) != 0 {
		t.Fatal("log refresh after clear restored old records")
	}
}

func TestLeaveConnectionsClosesIdleSocket(t *testing.T) {
	setupPageSnapshot(t)
	upgraded := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, req, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		close(upgraded)
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _, _ = conn.ReadMessage()
	}))
	defer s.Close()
	if err := active.db.SetSetting("api-url", s.URL); err != nil {
		t.Fatal(err)
	}
	active.runtime = &runtimeData{}
	ctx := active.runtime.setPage(t.Context(), "connections")
	done := make(chan struct{})
	go func(state *appState) {
		openConnectionsWebSocket(ctx, state)
		close(done)
	}(active)
	select {
	case <-upgraded:
	case <-time.After(2 * time.Second):
		t.Fatal("websocket did not connect")
	}
	active.runtime.setPage(t.Context(), "hidden")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("idle socket remained open after navigation")
	}
}
