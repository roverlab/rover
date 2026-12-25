package rover

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/store"
)

func setupPageSnapshot(t testing.TB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "db.json")
	db, err := store.Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceRecords("profiles", []map[string]any{{"id": "1", "name": "fixture"}}); err != nil || db.ProfileCount() != 1 {
		t.Fatalf("replace profiles: %v", err)
	}
	db, err = store.Open(path, "")
	if err != nil || db.ProfileCount() != 1 {
		t.Fatalf("reopen profiles: %v", err)
	}
	t.Cleanup(UseTestState(db, nil))
}

func TestPageSnapshot(t *testing.T) {
	setupPageSnapshot(t)
	pages := map[string][]string{
		"dashboard": {"profiles", "policies", "mode", "service", "systemProxy", "tunMode", "runtimeError", "trafficHistory", "currentTraffic", "totalTraffic", "todayTraffic"},
		"settings":  {"service", "systemProxy", "tunMode", "appVersion"},
		"logs":      {"logItems"}, "connections": {"connectionItems"}, "proxies": {"proxyItems"},
		"profiles": {"profileItems"}, "providers": {"providerItems"}, "dns": {"dnsItems", "dnsServerItems"}, "policies": {}, "stats": {},
	}
	check := func() {
		raw, err := appSnapshot()
		var full map[string]any
		if err != nil || json.Unmarshal([]byte(raw), &full) != nil {
			t.Fatalf("full snapshot: %v", err)
		}
		for page, fields := range pages {
			want := map[string]any{}
			for _, key := range append(fields, "running", "port", "testMode") {
				want[key] = full[key]
			}
			raw, err := pageSnapshotAsync(t.Context(), page)
			var got map[string]any
			if err != nil || json.Unmarshal([]byte(raw), &got) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: %v got %s, want %v", page, err, raw, want)
			}
		}
	}
	check()
	active.runtime = &runtimeData{}
	active.running, active.testSystemProxy, active.testTunMode = true, true, true
	active.runtime.addTraffic(1, 2)
	active.runtime.publish(t.Context(), []map[string]any{{"name": "a"}}, []map[string]any{{"id": "b"}}, []map[string]any{{"message": "c"}}, "offline", true, time.Now())
	check()
	active.runtime = &runtimeData{}
	if err := active.db.ReplaceRecords("profiles", nil); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestConnectionBatchOrdering(t *testing.T) {
	r := &runtimeData{}
	r.setConnections(t.Context(), []map[string]any{{"id": "fresh"}})
	r.publish(t.Context(), nil, nil, nil, "stale", true, r.connectionsWSAt.Add(-time.Second))
	r.publish(t.Context(), nil, nil, nil, "", false, time.Now())
	_, c, _, message := r.snapshot()
	if len(c) != 1 || c[0]["id"] != "fresh" || message != "" {
		t.Fatal("stale or skipped HTTP request replaced socket data")
	}
	r.publish(t.Context(), nil, nil, nil, "offline", true, r.connectionsWSAt.Add(4*time.Second))
	if len(r.connections) != 0 || r.lastError != "offline" {
		t.Fatal("HTTP fallback did not replace stale socket data")
	}
}

func BenchmarkPageSnapshot(b *testing.B) {
	setupPageSnapshot(b)
	rows := func(n int) []map[string]any {
		out := make([]map[string]any, n)
		for i := range out {
			out[i] = map[string]any{"id": i, "message": strings.Repeat("x", 128)}
		}
		return out
	}
	active.runtime = &runtimeData{}
	active.runtime.publish(b.Context(), rows(1000), rows(500), rows(240), "", true, time.Now())
	for i := range 40 {
		active.runtime.addTraffic(int64(i), 100)
	}
	for _, page := range []string{"full", "dashboard", "settings", "logs", "connections"} {
		b.Run(page, func(b *testing.B) {
			get := func() (string, error) { return pageSnapshot(page) }
			if page == "full" {
				get = appSnapshot
			}
			b.ReportAllocs()
			var result string
			for b.Loop() {
				var err error
				result, err = get()
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(result)), "payload-B")
		})
	}
}
