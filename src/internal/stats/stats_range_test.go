package stats

import (
	"fmt"
	"testing"
	"time"
)

// TestParseRangeCoversRelativeAndAbsolute 范围键要能表达相对快捷范围、全部，
// 以及按本地时区的绝对日期区间。
func TestParseRangeCoversRelativeAndAbsolute(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 30, 0, 0, time.UTC)
	hour := ParseRange("1h", now)
	if hour.Key != "1h" {
		t.Fatalf("range key not kept: %s", hour.Key)
	}
	// 近一小时含当前分钟：起点是 09:31，终点是当前时刻。
	if want := now.Add(-59 * time.Minute).UnixMilli(); hour.Start != want {
		t.Fatalf("1h start mismatch: %d, want %d", hour.Start, want)
	}
	if hour.End != now.UnixMilli() {
		t.Fatalf("1h end mismatch: %d", hour.End)
	}
	all := ParseRange("all", now)
	if all.Start != 0 || all.End != unboundedEnd {
		t.Fatalf("all range not unbounded: %+v", all)
	}
	// 绝对日期区间含首尾两天，按传入时区解释。
	day := ParseRange("days:2026-12-20:2026-12-22", now)
	if want := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).UnixMilli(); day.Start != want {
		t.Fatalf("day range start mismatch: %d, want %d", day.Start, want)
	}
	// 右端是最后一天的最后一毫秒，22 日整天都算在内。
	if want := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC).Add(-time.Millisecond).UnixMilli(); day.End != want {
		t.Fatalf("day range end mismatch: %d, want %d", day.End, want)
	}
	// 起止写反了要能自己纠正。
	reversed := ParseRange("days:2026-12-22:2026-12-20", now)
	if reversed.Start != day.Start || reversed.End != day.End {
		t.Fatalf("reversed day range not normalized: %+v", reversed)
	}
	// 认不出来的键回退到 1h，非法日期也一样。
	if got := ParseRange("bogus", now); got.Key != "1h" {
		t.Fatalf("unknown range not normalized: %+v", got)
	}
	if got := ParseRange("days:2026-13-01:2026-13-02", now); got.Key != "1h" {
		t.Fatalf("invalid day range not normalized: %+v", got)
	}
	if NormalizeRange("days:2026-12-20:2026-12-22") != "days:2026-12-20:2026-12-22" {
		t.Fatalf("valid day range not kept by normalize")
	}
	if NormalizeRange("days:nope:nope") != "1h" {
		t.Fatalf("invalid day range not normalized")
	}
}

// TestSnapshotFiltersByDayRange 按日期区间查，只该拿到区间里的数据。
func TestSnapshotFiltersByDayRange(t *testing.T) {
	base := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	s.Ingest(snapshotOf(connection("c1", 100, 100)))
	// 隔一天再记一段。
	next := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return next }
	s.Ingest(snapshotOf(connection("c2", 500, 500)))

	day := s.Snapshot("days:2026-12-24:2026-12-24")
	if day.Totals.Up != 100 || day.Totals.Down != 100 {
		t.Fatalf("day range picked wrong data: %+v", day.Totals)
	}
	if day.Buckets != 1 {
		t.Fatalf("day range bucket count mismatch: %d", day.Buckets)
	}
	// 两天都要时，两段都在。
	both := s.Snapshot("days:2026-12-24:2026-12-25")
	if both.Totals.Up != 600 || both.Totals.Down != 600 {
		t.Fatalf("two day range mismatch: %+v", both.Totals)
	}
	// 快捷范围不受影响。
	hour := s.Snapshot("1h")
	if hour.Totals.Up != 500 {
		t.Fatalf("relative range mismatch: %+v", hour.Totals)
	}
}

// TestSeriesMergesLargeRange 区间大的时候曲线必须合并：点数不超过
// seriesPoints，且合并后的总量与原始总量一致。
func TestSeriesMergesLargeRange(t *testing.T) {
	base := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	minutes := int64(72 * 60)
	for minute := int64(0); minute < minutes; minute++ {
		at := base.Add(time.Duration(minute) * time.Minute)
		s.now = func() time.Time { return at }
		// 每分钟一条新连接：短连接的流量正是账本首次见到时要全额计入的。
		s.Ingest(snapshotOf(connection(fmt.Sprintf("c%d", minute), 10, 20)))
	}
	s.now = func() time.Time { return base.Add(time.Duration(minutes) * time.Minute) }
	view := s.Snapshot("all")
	if len(view.Series) > seriesPoints {
		t.Fatalf("series not merged: %d points", len(view.Series))
	}
	if len(view.Series) < 2 {
		t.Fatalf("series too short: %d points", len(view.Series))
	}
	// 合并不能丢量。
	var up, down int64
	for _, point := range view.Series {
		up += point.Up
		down += point.Down
	}
	if up != minutes*10 || down != minutes*20 {
		t.Fatalf("merged series lost traffic: up=%d down=%d", up, down)
	}
	// 点要按时间递增。
	for i := 1; i < len(view.Series); i++ {
		if view.Series[i].Time <= view.Series[i-1].Time {
			t.Fatalf("series not ascending at %d", i)
		}
	}
	// 第一个点就是数据的起点，不该因为对齐而多出一个空点。
	if view.Series[0].Time != base.UnixMilli() {
		t.Fatalf("series does not start at data start: %d", view.Series[0].Time)
	}
}

// TestSeriesOverSevenDaysUsesDailyPoints 范围超过 7 天时曲线一定按自然日
// 给点：最近 7 天的分钟明细按当天求和，更早的日子取日统计，每天一个点。
func TestSeriesOverSevenDaysUsesDailyPoints(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	// 10 天前的一天会被汇总进日统计。
	old := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return old }
	s.Ingest(snapshotOf(connection("c1", 300, 400)))
	// 最近几天各记一分钟，仍在明细窗口里。
	recent := []struct {
		at       time.Time
		up, down int64
	}{
		{time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC), 10, 20},
		{time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC), 30, 40},
		{time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC), 50, 60},
	}
	for i, item := range recent {
		at := item.at
		s.now = func() time.Time { return at }
		s.Ingest(snapshotOf(connection(fmt.Sprintf("r%d", i), item.up, item.down)))
	}
	s.now = func() time.Time { return base }
	view := s.Snapshot("all")
	// 每天一个点：12/15、12/23、12/24、12/25。
	if len(view.Series) != 4 {
		t.Fatalf("expected daily points, got %d: %+v", len(view.Series), view.Series)
	}
	want := []Point{
		{Time: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC).UnixMilli(), Up: 300, Down: 400},
		{Time: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC).UnixMilli(), Up: 10, Down: 20},
		{Time: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).UnixMilli(), Up: 30, Down: 40},
		{Time: time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC).UnixMilli(), Up: 50, Down: 60},
	}
	for i, point := range want {
		if view.Series[i] != point {
			t.Fatalf("daily point %d mismatch: %+v want %+v", i, view.Series[i], point)
		}
	}
	// 指定超过 7 天的日期区间也一样按天。
	rangeView := s.Snapshot("days:2026-12-15:2026-12-25")
	if len(rangeView.Series) != 4 || rangeView.Series[0] != want[0] {
		t.Fatalf("day range over 7 days not daily: %+v", rangeView.Series)
	}
	// 7 天以内仍按分钟明细给点。
	oneDay := s.Snapshot("days:2026-12-24:2026-12-24")
	if len(oneDay.Series) != 1 || oneDay.Series[0].Up != 30 || oneDay.Series[0].Down != 40 {
		t.Fatalf("short range changed: %+v", oneDay.Series)
	}
}

// TestTotalMatchesSnapshotTotals 只取总量的 Total 与 Snapshot 的合计一致，
// 按自然日区间过滤，今天的范围不会混入前一天。
func TestTotalMatchesSnapshotTotals(t *testing.T) {
	base := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	s := fixedStore(t, base)
	s.Ingest(snapshotOf(connection("c1", 100, 200)))
	next := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return next }
	s.Ingest(snapshotOf(connection("c2", 500, 700)))

	if got := s.Total("days:2026-12-24:2026-12-24"); got.Up != 100 || got.Down != 200 {
		t.Fatalf("first day total mismatch: %+v", got)
	}
	today := s.Total("days:2026-12-25:2026-12-25")
	if today.Up != 500 || today.Down != 700 {
		t.Fatalf("today total mismatch: %+v", today)
	}
	all := s.Total("all")
	if all.Up != 600 || all.Down != 900 {
		t.Fatalf("all total mismatch: %+v", all)
	}
	if span := s.Snapshot("days:2026-12-25:2026-12-25"); span.Totals != today {
		t.Fatalf("total disagrees with snapshot: %+v vs %+v", today, span.Totals)
	}
	empty := s.Total("days:2026-12-20:2026-12-20")
	if empty.Up != 0 || empty.Down != 0 {
		t.Fatalf("empty range total should be zero: %+v", empty)
	}
}
