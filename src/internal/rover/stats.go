package rover

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/stats"
)

// 流量统计：采集侧把内核的连接快照写进持久化的统计库，统计页只按时间范围
// 读库，不再自己消费内核的实时数据。库里每分钟的桶与连接账本写在同一行，
// 应用重启后既不会重复计入已计入的流量，也不会丢掉内核重启期间的流量。

// statsIngest 把一份内核的 /connections 快照写进统计库。
func statsIngest(state *appState, payload map[string]any) {
	if state == nil || state.statsDB == nil {
		return
	}
	statsLogError(state, state.statsDB.Ingest(payload))
}

// statsLogError 记录写库失败，并抑制重复刷屏：同一错误一分钟最多报一次。
// 写库失败时统计库会把内存账本回滚，下一次快照重新记这段流量。
func statsLogError(state *appState, err error) {
	if state == nil || err == nil {
		return
	}
	msg := err.Error()
	mu.Lock()
	now := time.Now()
	if state.statsErrMsg == msg && now.Sub(state.statsErrAt) < time.Minute {
		mu.Unlock()
		return
	}
	state.statsErrMsg, state.statsErrAt = msg, now
	mu.Unlock()
	appendAppEvent(state, "warn", "Stats", "统计数据落盘失败: "+msg)
}

// statsTrafficTotals 从统计库汇总累计（全部时间）与今天（本地自然日）的
// 上传/下载字节数。统计库由全局采集协程持续写入，与窗口是否打开、是否在
// 托盘无关；首页快照和完整快照的总量都从这里取，不再依赖界面侧实时流量流。
func statsTrafficTotals(state *appState) (total, today trafficPoint) {
	if state == nil || state.statsDB == nil {
		return trafficPoint{}, trafficPoint{}
	}
	now := time.Now()
	day := now.Format("2006-01-02")
	all := state.statsDB.Total("all")
	dayTotal := state.statsDB.Total("days:" + day + ":" + day)
	stamp := now.UnixMilli()
	return trafficPoint{Up: all.Up, Down: all.Down, Time: stamp},
		trafficPoint{Up: dayTotal.Up, Down: dayTotal.Down, Time: stamp}
}

// statsTick 推进统计库的分钟边界。内核没有流量时也要滚动，否则分钟桶会
// 一直停在内存里不落盘。
func statsTick(state *appState) {
	if state == nil || state.statsDB == nil {
		return
	}
	state.statsDB.Tick()
}

// emptyStatsSnapshot 是统计库还没有任何数据时的空视图。
func emptyStatsSnapshot(rangeKey string) stats.View {
	rangeKey = stats.NormalizeRange(rangeKey)
	return stats.View{
		Range:   rangeKey,
		Series:  []stats.Point{},
		Apps:    []stats.Ranked{},
		Domains: []stats.Ranked{},
		Groups:  []stats.Ranked{},
		Nodes:   []stats.Ranked{},
	}
}

// appStatsSnapshot 是统计页的数据绑定：按时间范围返回曲线序列与应用、
// 域名排名。数据来自统计库，不是内核的实时快照。
func appStatsSnapshot(rangeKey string) (string, error) {
	mu.Lock()
	state := active
	fixture := ""
	if state != nil {
		fixture = state.testStats
	}
	mu.Unlock()
	if fixture != "" {
		return fixture, nil
	}
	if state == nil || state.db == nil || state.statsDB == nil {
		body, err := json.Marshal(emptyStatsSnapshot(rangeKey))
		return string(body), err
	}
	body, err := json.Marshal(state.statsDB.Snapshot(rangeKey))
	return string(body), err
}

func appStatsSnapshotAsync(_ context.Context, rangeKey string) (string, error) {
	return appStatsSnapshot(rangeKey)
}

// appSetTestStats 给 TSX 测试注入统计页固定数据。Test mode only.
func appSetTestStats(body string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	if !state.testMode {
		return errors.New("仅测试模式可写入统计数据")
	}
	mu.Lock()
	state.testStats = strings.TrimSpace(body)
	mu.Unlock()
	return nil
}
