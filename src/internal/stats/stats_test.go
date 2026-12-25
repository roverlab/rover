package stats

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// fixedStore 建一个钉住时钟的统计库，方便测试跨分钟与范围过滤。
func fixedStore(t testing.TB, now time.Time) *Store {
	t.Helper()
	s := NewMemory()
	s.now = func() time.Time { return now }
	return s
}

func connection(id string, up, down int64) []map[string]any {
	return []map[string]any{{
		"id": id, "upload": float64(up), "download": float64(down),
		"metadata": map[string]any{"processPath": `C:\Apps\chrome.exe`, "host": "cdn.example.com"},
	}}
}

// snapshot 组一份内核快照：连接明细加上内核自己的累计计数器。
func snapshot(items []map[string]any, kernelUp, kernelDown int64) map[string]any {
	raw := make([]any, 0, len(items))
	for _, item := range items {
		raw = append(raw, item)
	}
	return map[string]any{
		"connections":   raw,
		"uploadTotal":   float64(kernelUp),
		"downloadTotal": float64(kernelDown),
	}
}

// snapshotOf 用连接明细组一份内核快照，累计计数器取各连接之和。
func snapshotOf(items []map[string]any) map[string]any {
	var up, down int64
	for _, item := range items {
		up += int64Of(item["upload"])
		down += int64Of(item["download"])
	}
	return snapshot(items, up, down)
}

// TestIngestCreditsFullCounterOnFirstSight 首次见到的连接要计入它诞生以来的
// 全部流量：内核的计数器从 0 起算，当前值就是这条连接的真实总量。
func TestIngestCreditsFullCounterOnFirstSight(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, now)
	s.Ingest(snapshotOf(connection("c1", 100, 200)))
	view := s.Snapshot("1h")
	if view.Totals.Up != 100 || view.Totals.Down != 200 {
		t.Fatalf("first sighting not credited: %+v", view.Totals)
	}
	if len(view.Apps) != 1 || view.Apps[0].Name != "chrome.exe" || view.Apps[0].Total != 300 {
		t.Fatalf("app ranking mismatch: %+v", view.Apps)
	}
	if len(view.Domains) != 1 || view.Domains[0].Name != "cdn.example.com" || view.Domains[0].Up != 100 {
		t.Fatalf("domain ranking mismatch: %+v", view.Domains)
	}
	// 之后只记增量。
	s.Ingest(snapshotOf(connection("c1", 150, 400)))
	view = s.Snapshot("1h")
	if view.Totals.Up != 150 || view.Totals.Down != 400 {
		t.Fatalf("delta not credited: %+v", view.Totals)
	}
	if len(view.Series) != 1 || view.Series[0].Up != 150 || view.Series[0].Down != 400 {
		t.Fatalf("series mismatch: %+v", view.Series)
	}
}

// TestIngestHandlesCounterRollback 计数器回退说明内核重启并复用了同一 ID，
// 按新连接重新起算，重启期间的流量不能丢。
func TestIngestHandlesCounterRollback(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, now)
	s.Ingest(snapshotOf(connection("c1", 100, 100)))
	s.Ingest(snapshotOf(connection("c1", 200, 200)))
	view := s.Snapshot("1h")
	if view.Totals.Up != 200 || view.Totals.Down != 200 {
		t.Fatalf("pre-restart totals mismatch: %+v", view.Totals)
	}
	// 内核重启：同一 ID 的计数器从 0 重新开始。
	s.Ingest(snapshotOf(connection("c1", 30, 40)))
	view = s.Snapshot("1h")
	if view.Totals.Up != 230 || view.Totals.Down != 240 {
		t.Fatalf("rollback not re-based: %+v", view.Totals)
	}
	if view.Restarts != 1 {
		t.Fatalf("kernel restart not counted: %d", view.Restarts)
	}
	// 回退之后继续按增量走。
	s.Ingest(snapshotOf(connection("c1", 50, 60)))
	view = s.Snapshot("1h")
	if view.Totals.Up != 250 || view.Totals.Down != 260 {
		t.Fatalf("post-restart delta mismatch: %+v", view.Totals)
	}
}

// TestIngestKeepsVanishedConnectionLedger 连接短暂从快照里消失又回来时按增量
// 续上，不会被当成新连接重复计入。
func TestIngestKeepsVanishedConnectionLedger(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, now)
	s.Ingest(snapshotOf(connection("c1", 100, 100)))
	// 这一拍快照里没有 c1，但内核的累计流量没变。
	s.Ingest(snapshot(nil, 100, 100))
	s.Ingest(snapshotOf(connection("c1", 130, 130)))
	view := s.Snapshot("1h")
	if view.Totals.Up != 130 || view.Totals.Down != 130 {
		t.Fatalf("reappearing connection double counted: %+v", view.Totals)
	}
}

// TestIngestCountsOneRestartPerSnapshot 内核重启时很多条连接会同时回退，
// 但那只是一次重启，重启计数只能加一次。
func TestIngestCountsOneRestartPerSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, now)
	s.Ingest(snapshotOf([]map[string]any{
		{"id": "c1", "upload": float64(100), "download": float64(100)},
		{"id": "c2", "upload": float64(200), "download": float64(200)},
		{"id": "c3", "upload": float64(300), "download": float64(300)},
	}))
	s.Ingest(snapshotOf([]map[string]any{
		{"id": "c1", "upload": float64(10), "download": float64(10)},
		{"id": "c2", "upload": float64(20), "download": float64(20)},
		{"id": "c3", "upload": float64(30), "download": float64(30)},
	}))
	if got := s.Snapshot("1h").Restarts; got != 1 {
		t.Fatalf("restart counted %d times, want 1", got)
	}
}

// TestRolloverPersistsCompletedMinute 分钟推进时上一分钟的桶落盘。
func TestRolloverPersistsCompletedMinute(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	s.Ingest(snapshotOf(connection("c1", 100, 100)))
	next := base.Add(90 * time.Second)
	s.now = func() time.Time { return next }
	s.Ingest(snapshotOf(connection("c1", 200, 200)))
	view := s.Snapshot("1h")
	if view.Totals.Up != 200 || view.Totals.Down != 200 {
		t.Fatalf("cross-minute totals mismatch: %+v", view.Totals)
	}
	if len(view.Series) != 2 {
		t.Fatalf("expected one bucket per minute: %+v", view.Series)
	}
}

// TestSnapshotRanges 范围过滤与曲线点数上限。
func TestSnapshotRanges(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, now)
	for minute := int64(0); minute < 100; minute++ {
		at := now.Add(-time.Duration(minute) * time.Minute)
		s.now = func() time.Time { return at }
		s.Ingest(snapshotOf(connection(fmt.Sprintf("c%d", minute), 10, 5)))
	}
	s.now = func() time.Time { return now }
	view := s.Snapshot("1h")
	if view.Buckets != 60 {
		t.Fatalf("1h should hold 60 minute buckets: %d", view.Buckets)
	}
	if len(view.Series) > seriesPoints {
		t.Fatalf("series exceeds target points: %d", len(view.Series))
	}
	for i := 1; i < len(view.Series); i++ {
		if view.Series[i].Time <= view.Series[i-1].Time {
			t.Fatalf("series not ascending at %d", i)
		}
	}
	ten := s.Snapshot("10m")
	if ten.Buckets != 10 {
		t.Fatalf("10m window bucket count mismatch: %d", ten.Buckets)
	}
	all := s.Snapshot("all")
	if all.Buckets != 100 {
		t.Fatalf("all window bucket count mismatch: %d", all.Buckets)
	}
	// 未知范围回退到 1h。
	if fallback := s.Snapshot("bogus"); fallback.Range != "1h" {
		t.Fatalf("unknown range not normalized: %s", fallback.Range)
	}
}

// TestSnapshotRanksAppsAndDomains 排名按总流量倒序，并截断到上限。
func TestSnapshotRanksAppsAndDomains(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, now)
	var kernelUp int64
	for index := 0; index < appLimit+5; index++ {
		amount := int64(1000 - index)
		kernelUp += amount
		item := []map[string]any{{
			"id": string(rune('a' + index)), "upload": float64(amount), "download": float64(1),
			"metadata": map[string]any{"processPath": "app" + string(rune('a'+index)), "host": "h.example"},
		}}
		s.Ingest(snapshot(item, kernelUp, int64(index+1)))
	}
	view := s.Snapshot("1h")
	if len(view.Apps) != appLimit {
		t.Fatalf("app ranking not truncated: %d", len(view.Apps))
	}
	if view.Apps[0].Name != "appa" {
		t.Fatalf("app ranking not sorted by traffic: %+v", view.Apps[0])
	}
	if len(view.Domains) != 1 || view.Domains[0].Name != "h.example" {
		t.Fatalf("domain ranking mismatch: %+v", view.Domains)
	}
}

// TestPersistenceSurvivesRestart 落盘后重开：已计入的流量不丢，账本恢复后
// 不重复计入。库里的总量应该正好等于内核累计计数器的总和。
func TestPersistenceSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first.now = func() time.Time { return base }
	// 内核的累计计数器按当前活着的连接算。
	first.Ingest(snapshot(connection("c1", 100, 200), 100, 200))
	first.Ingest(snapshot(connection("c2", 50, 50), 150, 250))
	// 推进一分钟，让这一分钟带着账本落盘。
	first.now = func() time.Time { return base.Add(time.Minute) }
	first.Ingest(snapshot(connection("c1", 150, 250), 200, 300))
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	second.now = func() time.Time { return base.Add(time.Minute) }
	view := second.Snapshot("1h")
	// 每一拍快照都实时落盘，第二分钟里的增量也已经在库里。
	if view.Totals.Up != 200 || view.Totals.Down != 300 {
		t.Fatalf("persisted totals mismatch: %+v", view.Totals)
	}
	// 账本恢复后继续按增量走，不重复计入重启前已经记过的量。内核的累计
	// 计数器最后是 250 和 370，库里对得上就说明既没重复也没丢。
	second.Ingest(snapshot(connection("c1", 180, 300), 230, 350))
	second.Ingest(snapshot(connection("c2", 70, 70), 250, 370))
	view = second.Snapshot("1h")
	if view.Totals.Up != 250 || view.Totals.Down != 370 {
		t.Fatalf("post-restart totals mismatch: %+v", view.Totals)
	}
}

// TestPersistenceKeepsConnectionLedgerAcrossRestart 内核重启后连接 ID 复用时，
// 落盘的账本要能识别计数器回退，而不是当成新连接重新起算。
func TestPersistenceKeepsConnectionLedgerAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first.now = func() time.Time { return base }
	first.Ingest(snapshotOf(connection("c1", 500, 500)))
	first.now = func() time.Time { return base.Add(time.Minute) }
	first.Ingest(snapshotOf(connection("c1", 600, 600)))
	_ = first.Close()

	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	second.now = func() time.Time { return base.Add(time.Minute) }
	// 内核重启后复用了同一个 ID，计数器从头开始。
	second.Ingest(snapshotOf(connection("c1", 10, 10)))
	view := second.Snapshot("1h")
	// 已落盘的 600 加上新内核的这 10。
	if view.Totals.Up != 610 || view.Totals.Down != 610 {
		t.Fatalf("rollback after restart not re-based: %+v", view.Totals)
	}
	if view.Restarts != 1 {
		t.Fatalf("kernel restart not counted: %d", view.Restarts)
	}
}

// TestFlushPersistsCurrentMinute 退出前的 Flush 要把当前分钟的桶写进去。
func TestFlushPersistsCurrentMinute(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first.now = func() time.Time { return base }
	first.Ingest(snapshotOf(connection("c1", 100, 100)))
	if err := first.Flush(); err != nil {
		t.Fatal(err)
	}
	_ = first.Close()

	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	second.now = func() time.Time { return base }
	view := second.Snapshot("1h")
	if view.Totals.Up != 100 || view.Totals.Down != 100 {
		t.Fatalf("flushed minute not restored: %+v", view.Totals)
	}
}

// TestRollupKeepsOldDaysAsDailyStats 超出明细窗口的日子要汇总成日统计再删
// 掉分钟明细：明细表里不再有那天的行，日统计里留着那天的合计，查询「全部」
// 时旧数据仍然算得进来。
func TestRollupKeepsOldDaysAsDailyStats(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// 8 天前的一分钟：整日都落在 7 天明细窗口之外，会被汇总。
	old := base.Add(-8 * 24 * time.Hour)
	first.now = func() time.Time { return old }
	first.Ingest(snapshotOf(connection("c1", 100, 100)))
	first.now = func() time.Time { return base }
	first.Ingest(snapshotOf(connection("c1", 120, 120)))
	if err := first.Flush(); err != nil {
		t.Fatal(err)
	}
	// 查询会顺带整理过期数据。
	view := first.Snapshot("all")
	if view.Totals.Up != 120 || view.Totals.Down != 120 {
		t.Fatalf("rolled up totals lost: %+v", view.Totals)
	}
	if view.Since != time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("since should point at the rolled up day: %d", view.Since)
	}
	// 旧日子的分钟明细已经删掉，只剩今天这一分钟。
	var detailMinutes int
	if err := first.db.QueryRow(`SELECT COUNT(*) FROM traffic WHERE minute < ?`, base.Add(-DetailRetention).UnixMilli()).Scan(&detailMinutes); err != nil {
		t.Fatal(err)
	}
	if detailMinutes != 0 {
		t.Fatalf("expired detail buckets not removed: %d", detailMinutes)
	}
	var dayUp int64
	if err := first.db.QueryRow(`SELECT up FROM day_totals WHERE day = '2026-12-17'`).Scan(&dayUp); err != nil {
		t.Fatal(err)
	}
	if dayUp != 100 {
		t.Fatalf("daily rollup mismatch: %d", dayUp)
	}
	// 按日期查旧日子直接走日统计，排名也还在。
	day := first.Snapshot("days:2026-12-17:2026-12-17")
	if day.Totals.Up != 100 || day.Totals.Down != 100 {
		t.Fatalf("day range did not read rollup: %+v", day.Totals)
	}
	if day.Buckets != 1 {
		t.Fatalf("rollup day should count as one bucket: %d", day.Buckets)
	}
	if len(day.Series) != 1 || day.Series[0].Up != 100 || day.Series[0].Time != time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("rollup day series mismatch: %+v", day.Series)
	}
	if len(day.Apps) != 1 || day.Apps[0].Name != "chrome.exe" || day.Apps[0].Total != 200 {
		t.Fatalf("rollup day app ranking mismatch: %+v", day.Apps)
	}
	// 全部范围里旧日与新明细合起来排名，总量也对得上。
	if len(view.Apps) != 1 || view.Apps[0].Total != 240 {
		t.Fatalf("combined app ranking mismatch: %+v", view.Apps)
	}
	if view.Buckets != 2 {
		t.Fatalf("bucket count should be one day rollup plus one minute: %d", view.Buckets)
	}
	_ = first.Close()

	// 重开之后日统计还在，明细也没被重新写回来。
	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	second.now = func() time.Time { return base }
	again := second.Snapshot("all")
	if again.Totals.Up != 120 || again.Totals.Down != 120 {
		t.Fatalf("rollup lost after restart: %+v", again.Totals)
	}
}

// TestDetailWindowKeepsBoundaryDay 边界日（还没整天超出 7 天窗口）继续保留
// 分钟明细，等第二天再汇总。
func TestDetailWindowKeepsBoundaryDay(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	// 7 天前的 11:00：当天还没完全超出窗口，不汇总。
	at := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at }
	s.Ingest(snapshotOf(connection("c1", 100, 100)))
	s.now = func() time.Time { return base }
	view := s.Snapshot("all")
	if view.Totals.Up != 100 {
		t.Fatalf("boundary day lost: %+v", view.Totals)
	}
	var minutes, days int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM traffic`).Scan(&minutes); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM day_totals`).Scan(&days); err != nil {
		t.Fatal(err)
	}
	if minutes != 1 || days != 0 {
		t.Fatalf("boundary day should stay detailed: minutes=%d days=%d", minutes, days)
	}
	// 再过一天，这一天整日都超出窗口了，才汇总成日统计。
	later := base.Add(24 * time.Hour)
	s.now = func() time.Time { return later }
	view = s.Snapshot("all")
	if view.Totals.Up != 100 {
		t.Fatalf("boundary day lost after rollup: %+v", view.Totals)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM traffic`).Scan(&minutes); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM day_totals`).Scan(&days); err != nil {
		t.Fatal(err)
	}
	if minutes != 0 || days != 1 {
		t.Fatalf("boundary day not rolled up next day: minutes=%d days=%d", minutes, days)
	}
}

// TestRollupKeepsOldDaysForever 日统计不设过期：很久以前的日子汇总后一直
// 留着，「全部」范围还算得到它。
func TestRollupKeepsOldDaysForever(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	old := base.Add(-400 * 24 * time.Hour)
	s.now = func() time.Time { return old }
	s.Ingest(snapshotOf(connection("c1", 500, 500)))
	s.now = func() time.Time { return base }
	s.Ingest(snapshotOf(connection("c2", 20, 20)))
	view := s.Snapshot("all")
	if view.Totals.Up != 520 || view.Totals.Down != 520 {
		t.Fatalf("old day rollup lost: %+v", view.Totals)
	}
	var days int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM day_totals`).Scan(&days); err != nil {
		t.Fatal(err)
	}
	if days != 1 {
		t.Fatalf("old day rollup removed: %d", days)
	}
}

// TestSnapshotMergesDetailAndRollup 明细与日统计在 SQL 里先合并再排序：
// 同一条目两段都有时合计排名，不会因为某段没进前几名而漏掉。
func TestSnapshotMergesDetailAndRollup(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	old := base.Add(-9 * 24 * time.Hour)
	s.now = func() time.Time { return old }
	s.Ingest(snapshotOf([]map[string]any{{
		"id": "c1", "upload": float64(300), "download": float64(300),
		"metadata": map[string]any{"processPath": "old.exe", "host": "old.example"},
	}}))
	s.now = func() time.Time { return base }
	s.Ingest(snapshotOf([]map[string]any{{
		"id": "c2", "upload": float64(100), "download": float64(100),
		"metadata": map[string]any{"processPath": "new.exe", "host": "new.example"},
	}}))
	view := s.Snapshot("all")
	if view.Totals.Up != 400 || view.Totals.Down != 400 {
		t.Fatalf("merged totals mismatch: %+v", view.Totals)
	}
	if len(view.Apps) != 2 || view.Apps[0].Name != "old.exe" || view.Apps[0].Total != 600 || view.Apps[1].Name != "new.exe" {
		t.Fatalf("merged app ranking mismatch: %+v", view.Apps)
	}
	if len(view.Domains) != 2 || view.Domains[0].Name != "old.example" {
		t.Fatalf("merged domain ranking mismatch: %+v", view.Domains)
	}
	// 日统计与明细的曲线点合起来不丢量。
	var up, down int64
	for _, point := range view.Series {
		up += point.Up
		down += point.Down
	}
	if up != 400 || down != 400 {
		t.Fatalf("merged series lost traffic: up=%d down=%d", up, down)
	}
	for i := 1; i < len(view.Series); i++ {
		if view.Series[i].Time <= view.Series[i-1].Time {
			t.Fatalf("merged series not ascending at %d", i)
		}
	}
}

// TestRollupSurvivesRestart 汇总过的日统计与账本一起落盘，重开应用后总量与
// 排名都还在，继续记账也不重复。
func TestRollupSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := base.Add(-10 * 24 * time.Hour)
	first.now = func() time.Time { return old }
	first.Ingest(snapshotOf(connection("c1", 100, 100)))
	first.now = func() time.Time { return base }
	first.Ingest(snapshotOf(connection("c1", 120, 120)))
	_ = first.Snapshot("all")
	_ = first.Close()

	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	second.now = func() time.Time { return base }
	view := second.Snapshot("all")
	if view.Totals.Up != 120 || view.Totals.Down != 120 {
		t.Fatalf("rollup lost after restart: %+v", view.Totals)
	}
	// 账本也恢复了：同一连接继续按增量记。
	second.Ingest(snapshotOf(connection("c1", 150, 150)))
	view = second.Snapshot("all")
	if view.Totals.Up != 150 || view.Totals.Down != 150 {
		t.Fatalf("ledger not restored with rollup: %+v", view.Totals)
	}
}

// TestRawDetailKeepsOriginalConnection 明细要尽量原始：连接对象原样 JSON、
// 进程路径、各级域名来源与出站链路都按内核给的值保存，流量按连接每分钟
// 记增量，不在写入时固化归因结果。
func TestRawDetailKeepsOriginalConnection(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	item := map[string]any{
		"id": "c1", "upload": float64(100), "download": float64(200),
		"chains": []any{"🇭🇰 HK", "🚀 节点选择", "selector_out"},
		"metadata": map[string]any{
			"processPath":   `C:\Apps\chrome.exe`,
			"process":       "chrome",
			"host":          "cdn.example.com",
			"sniffHost":     "sniff.example.com",
			"destinationIP": "1.2.3.4",
			"destination":   "1.2.3.4:443",
		},
	}
	s.Ingest(snapshotOf([]map[string]any{item}))

	// connections 保留原样 JSON 与原始字段。
	var raw, appPath, process, host, sniffHost, destIP, dest, chains string
	if err := s.db.QueryRow(`SELECT raw, app_path, process, host, sniff_host, destination_ip, destination, chains FROM connections WHERE conn_id = 'c1'`).
		Scan(&raw, &appPath, &process, &host, &sniffHost, &destIP, &dest, &chains); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("raw connection is not valid json: %v", err)
	}
	if decoded["id"] != "c1" || decoded["upload"] != float64(100) {
		t.Fatalf("raw connection lost original fields: %s", raw)
	}
	if appPath != `C:\Apps\chrome.exe` || process != "chrome" || host != "cdn.example.com" ||
		sniffHost != "sniff.example.com" || destIP != "1.2.3.4" || dest != "1.2.3.4:443" {
		t.Fatalf("raw columns mismatch: %q %q %q %q %q %q", appPath, process, host, sniffHost, destIP, dest)
	}
	var gotChains []string
	if err := json.Unmarshal([]byte(chains), &gotChains); err != nil || len(gotChains) != 3 || gotChains[0] != "🇭🇰 HK" || gotChains[1] != "🚀 节点选择" {
		t.Fatalf("raw chains mismatch: %s (%v)", chains, err)
	}

	// traffic 按连接每分钟记增量；同一分钟再见到只累加，连接记录仍是一条，
	// 原始 JSON 保持首次见到的样子。
	item["upload"] = float64(150)
	item["download"] = float64(400)
	s.Ingest(snapshotOf([]map[string]any{item}))
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM connections`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("connection row duplicated: %d (%v)", count, err)
	}
	var up, down int64
	var rawAfter string
	if err := s.db.QueryRow(`SELECT up, down FROM traffic WHERE minute = ? AND conn_id = 'c1'`, base.UnixMilli()).
		Scan(&up, &down); err != nil {
		t.Fatal(err)
	}
	if up != 150 || down != 400 {
		t.Fatalf("traffic delta mismatch: up=%d down=%d", up, down)
	}
	if err := s.db.QueryRow(`SELECT raw FROM connections WHERE conn_id = 'c1'`).Scan(&rawAfter); err != nil {
		t.Fatal(err)
	}
	if rawAfter != raw {
		t.Fatalf("first-seen raw connection was overwritten: %s", rawAfter)
	}
}

// TestAttributionComputedFromRawDetail 归因口径在查询时现算：改了原始字段
// 之后查询结果跟着变，说明最近 7 天的明细没有把归因结果写死，后续升级
// 口径可以直接重算。
func TestAttributionComputedFromRawDetail(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	s.Ingest(snapshotOf([]map[string]any{{
		"id": "c1", "upload": float64(100), "download": float64(200),
		"chains":   []any{"🇭🇰 HK", "🚀 节点选择", "selector_out"},
		"metadata": map[string]any{"processPath": `C:\Apps\chrome.exe`, "host": "cdn.example.com"},
	}}))
	view := s.Snapshot("1h")
	if len(view.Apps) != 1 || view.Apps[0].Name != "chrome.exe" || view.Domains[0].Name != "cdn.example.com" {
		t.Fatalf("initial attribution mismatch: %+v %+v", view.Apps, view.Domains)
	}
	// 模拟后续升级改了口径：把连接记录的原始字段换掉，不碰 traffic。
	if _, err := s.db.Exec(`UPDATE connections SET app_path = ?, host = ?, chains = ? WHERE conn_id = 'c1'`,
		`D:\Tools\edge.exe`, "edge.example.com", `["🇯🇵 JP","♻️ 自动选择","selector_out"]`); err != nil {
		t.Fatal(err)
	}
	view = s.Snapshot("1h")
	if len(view.Apps) != 1 || view.Apps[0].Name != "edge.exe" || view.Apps[0].Total != 300 {
		t.Fatalf("recomputed app attribution mismatch: %+v", view.Apps)
	}
	if len(view.Domains) != 1 || view.Domains[0].Name != "edge.example.com" {
		t.Fatalf("recomputed domain attribution mismatch: %+v", view.Domains)
	}
	if len(view.Groups) != 1 || view.Groups[0].Name != "♻️ 自动选择" || len(view.Nodes) != 1 || view.Nodes[0].Name != "🇯🇵 JP" {
		t.Fatalf("recomputed route attribution mismatch: %+v %+v", view.Groups, view.Nodes)
	}
}

// TestRawDetailRefreshesLateSniffedHost 内核后来才嗅探出域名时，connections
// 里的原始字段要跟着刷新，归因与原始 JSON 都用补全后的信息。
func TestRawDetailRefreshesLateSniffedHost(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	item := map[string]any{
		"id": "c1", "upload": float64(100), "download": float64(200),
		"metadata": map[string]any{"processPath": `C:\\Apps\\chrome.exe`, "destinationIP": "1.2.3.4"},
	}
	s.Ingest(snapshotOf([]map[string]any{item}))
	if view := s.Snapshot("1h"); len(view.Domains) != 1 || view.Domains[0].Name != "1.2.3.4" {
		t.Fatalf("fallback domain mismatch: %+v", view.Domains)
	}
	// 下一拍内核补上了嗅探域名。
	item["upload"] = float64(150)
	item["metadata"] = map[string]any{"processPath": `C:\\Apps\\chrome.exe`, "destinationIP": "1.2.3.4", "sniffHost": "sniffed.example.com"}
	s.Ingest(snapshotOf([]map[string]any{item}))
	view := s.Snapshot("1h")
	if len(view.Domains) != 1 || view.Domains[0].Name != "sniffed.example.com" || view.Domains[0].Total != 350 {
		t.Fatalf("late sniffed host not used: %+v", view.Domains)
	}
	var raw, sniffHost string
	if err := s.db.QueryRow(`SELECT raw, sniff_host FROM connections WHERE conn_id = 'c1'`).Scan(&raw, &sniffHost); err != nil {
		t.Fatal(err)
	}
	if sniffHost != "sniffed.example.com" || !json.Valid([]byte(raw)) || !strings.Contains(raw, "sniffed.example.com") {
		t.Fatalf("raw detail not refreshed: %s", raw)
	}
}

// TestRetiredLedgerPreventsRecredit 被淘汰不久又在内核快照里出现的连接要按
// 旧账本续记，不能当成新连接把累计值整段再记一遍。
func TestRetiredLedgerPreventsRecredit(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	if err := s.Ingest(snapshotOf(connection("c1", 100, 200))); err != nil {
		t.Fatal(err)
	}
	// 连续若干份快照漏掉这条连接，触发淘汰进待定表。
	for i := 0; i < ledgerMissLimit; i++ {
		if err := s.Ingest(snapshot(nil, 100, 200)); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := s.ledger["c1"]; ok {
		t.Fatal("connection should have been evicted from ledger")
	}
	if _, ok := s.retired["c1"]; !ok {
		t.Fatal("evicted connection should stay in retired table")
	}
	// 连接重新出现且累计值增长：只记新增的 50/60，而不是 150/260。
	if err := s.Ingest(snapshotOf(connection("c1", 150, 260))); err != nil {
		t.Fatal(err)
	}
	view := s.Snapshot("all")
	if view.Totals.Up != 150 || view.Totals.Down != 260 {
		t.Fatalf("reappearing connection double counted: %+v", view.Totals)
	}
	if len(view.Apps) != 1 || view.Apps[0].Total != 410 {
		t.Fatalf("app ranking double counted: %+v", view.Apps)
	}
	if _, ok := s.retired["c1"]; ok {
		t.Fatal("retired entry should be consumed after reappearing")
	}
}

// TestRetiredLedgerPruned 待定表的条目过了保留时长要清掉，内存占用有界。
func TestRetiredLedgerPruned(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	if err := s.Ingest(snapshotOf(connection("c1", 100, 200))); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < ledgerMissLimit; i++ {
		if err := s.Ingest(snapshot(nil, 100, 200)); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := s.retired["c1"]; !ok {
		t.Fatal("connection should be retired")
	}
	later := base.Add(ledgerRetireTTL + time.Minute)
	s.now = func() time.Time { return later }
	s.Tick()
	if _, ok := s.retired["c1"]; ok {
		t.Fatal("expired retired entry not pruned")
	}
}

// TestCommitFailureRollsBackMemory 写库失败时内存账本要退回提交前，下一次
// 快照还能把这段流量重新记上，不留半截状态。
func TestCommitFailureRollsBackMemory(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	if err := s.Ingest(snapshotOf(connection("c1", 100, 200))); err != nil {
		t.Fatal(err)
	}
	before, ok := s.ledger["c1"]
	if !ok {
		t.Fatal("c1 missing from ledger")
	}
	// 让下一次事务失败（关掉底层连接池，Begin 会报错）。
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Ingest(snapshotOf(connection("c1", 150, 260))); err == nil {
		t.Fatal("expected commit failure after closing database")
	}
	after, ok := s.ledger["c1"]
	if !ok || after.Up != before.Up || after.Down != before.Down {
		t.Fatalf("ledger not rolled back: before=%+v after=%+v ok=%v", before, after, ok)
	}
}
