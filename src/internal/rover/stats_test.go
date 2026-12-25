package rover

import (
	"encoding/json"
	"testing"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/stats"
)

// useTestStatsStore 给测试装一个内存统计库，并返回清理函数。
func useTestStatsStore(t *testing.T) *stats.Store {
	t.Helper()
	store := stats.NewMemory()
	mu.Lock()
	state := active
	if state != nil {
		state.statsDB = store
	}
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		state := active
		if state != nil {
			state.statsDB = nil
		}
		mu.Unlock()
	})
	return store
}

// TestAppStatsSnapshotAcceptsDateRange 绑定要认日期区间：范围键原样传下去，
// 非法键回退到 1h。
func TestAppStatsSnapshotAcceptsDateRange(t *testing.T) {
	setupPageSnapshot(t)
	raw, err := appStatsSnapshot("days:2026-12-20:2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	var view map[string]any
	if json.Unmarshal([]byte(raw), &view) != nil || view["range"] != "days:2026-12-20:2026-12-22" {
		t.Fatalf("date range not passed through: %s", raw)
	}
	raw, _ = appStatsSnapshot("days:2026-13-40:2026-13-41")
	if json.Unmarshal([]byte(raw), &view) != nil || view["range"] != "1h" {
		t.Fatalf("invalid date range not normalized: %s", raw)
	}
}

func TestAppStatsSnapshotBinding(t *testing.T) {
	setupPageSnapshot(t)
	raw, err := appStatsSnapshot("6h")
	if err != nil {
		t.Fatal(err)
	}
	var view map[string]any
	if json.Unmarshal([]byte(raw), &view) != nil || view["range"] != "6h" {
		t.Fatalf("empty snapshot mismatch: %s", raw)
	}
	fixture := `{"range":"1h","series":[{"time":1,"up":2,"down":3}],"apps":[{"name":"a","up":2,"down":3,"total":5}],"domains":[],"totals":{"up":2,"down":3},"since":0,"buckets":1}`
	if err := appSetTestStats(fixture); err != nil {
		t.Fatal(err)
	}
	raw, err = appStatsSnapshot("10m")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if json.Unmarshal([]byte(raw), &got) != nil || got["series"] == nil {
		t.Fatalf("fixture not served: %s", raw)
	}
	if err := appSetTestStats(""); err != nil {
		t.Fatal(err)
	}
	raw, _ = appStatsSnapshot("1h")
	if json.Unmarshal([]byte(raw), &view) != nil || view["range"] != "1h" {
		t.Fatalf("fixture not cleared: %s", raw)
	}
}

// TestAppStatsSnapshotReadsStore 统计页的绑定只读统计库：库里有什么就返回
// 什么，不掺实时数据。
func TestAppStatsSnapshotReadsStore(t *testing.T) {
	setupPageSnapshot(t)
	store := useTestStatsStore(t)
	store.Ingest(map[string]any{
		"connections": []any{map[string]any{
			"id": "c1", "upload": float64(1200), "download": float64(3400),
			"metadata": map[string]any{"processPath": `C:\Apps\chrome.exe`, "host": "cdn.example.com"},
		}},
		"uploadTotal":   float64(1200),
		"downloadTotal": float64(3400),
	})
	raw, err := appStatsSnapshot("1h")
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		Range  string                   `json:"range"`
		Totals struct{ Up, Down int64 } `json:"totals"`
		Apps   []struct {
			Name  string
			Total int64
		} `json:"apps"`
		Domains []struct {
			Name  string
			Total int64
		} `json:"domains"`
	}
	if json.Unmarshal([]byte(raw), &view) != nil {
		t.Fatalf("snapshot not decodable: %s", raw)
	}
	if view.Range != "1h" {
		t.Fatalf("range mismatch: %s", view.Range)
	}
	if view.Totals.Up != 1200 || view.Totals.Down != 3400 {
		t.Fatalf("totals not read from store: %+v", view.Totals)
	}
	if len(view.Apps) != 1 || view.Apps[0].Name != "chrome.exe" || view.Apps[0].Total != 4600 {
		t.Fatalf("app ranking not read from store: %+v", view.Apps)
	}
	if len(view.Domains) != 1 || view.Domains[0].Name != "cdn.example.com" {
		t.Fatalf("domain ranking not read from store: %+v", view.Domains)
	}
}

// TestDashboardTodayTrafficReadsStore 首页仪表盘的流量统计（今日与累计）只读
// 统计库，不受界面实时流（addTraffic）影响；实时流只驱动当前速率与曲线。
func TestDashboardTodayTrafficReadsStore(t *testing.T) {
	setupPageSnapshot(t)
	store := useTestStatsStore(t)
	store.Ingest(map[string]any{
		"connections": []any{map[string]any{
			"id": "c1", "upload": float64(1200), "download": float64(3400),
			"metadata": map[string]any{"processPath": `C:\Apps\chrome.exe`, "host": "cdn.example.com"},
		}},
		"uploadTotal":   float64(1200),
		"downloadTotal": float64(3400),
	})
	// 实时流的值与统计库不同，首页的今日与累计都必须取统计库。
	active.runtime = &runtimeData{}
	active.runtime.addTraffic(99, 88)
	check := func(name string, raw string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			TodayTraffic struct {
				Up   int64 `json:"up"`
				Down int64 `json:"down"`
			} `json:"todayTraffic"`
			TotalTraffic struct {
				Up   int64 `json:"up"`
				Down int64 `json:"down"`
			} `json:"totalTraffic"`
			CurrentTraffic struct {
				Up   int64 `json:"up"`
				Down int64 `json:"down"`
			} `json:"currentTraffic"`
		}
		if json.Unmarshal([]byte(raw), &view) != nil {
			t.Fatalf("%s snapshot not decodable: %s", name, raw)
		}
		if view.TodayTraffic.Up != 1200 || view.TodayTraffic.Down != 3400 {
			t.Fatalf("%s todayTraffic not read from stats store: %+v", name, view.TodayTraffic)
		}
		if view.TotalTraffic.Up != 1200 || view.TotalTraffic.Down != 3400 {
			t.Fatalf("%s totalTraffic not read from stats store: %+v", name, view.TotalTraffic)
		}
		if view.CurrentTraffic.Up != 99 || view.CurrentTraffic.Down != 88 {
			t.Fatalf("%s currentTraffic should stay live: %+v", name, view.CurrentTraffic)
		}
	}
	raw, err := pageSnapshot("dashboard")
	check("dashboard", raw, err)
	raw, err = appSnapshot()
	check("full", raw, err)
}
