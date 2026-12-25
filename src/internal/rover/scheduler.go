package rover

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func clearSchedulerTimersLocked(state *appState) {
	if state == nil {
		return
	}
	state.lastProfileUpdate = nil
	state.lastProviderUpdate = nil
}

func resetSchedulerTimers(state *appState) {
	if state == nil {
		return
	}
	mu.Lock()
	clearSchedulerTimersLocked(state)
	mu.Unlock()
}

func parseUpdateTime(value string) (int64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05"} {
		if stamp, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return stamp.Unix(), true
		}
	}
	return 0, false
}

func updateDue(last any, seconds int, now time.Time) bool {
	if seconds <= 0 {
		return false
	}
	stamp, ok := parseUpdateTime(stringValue(last))
	if !ok {
		return true
	}
	return now.Unix()-stamp >= int64(seconds)
}

// Scheduler attempt timestamps live in appState and are shared with manual
// refresh handlers, so every access holds mu. A failed attempt is recorded too:
// otherwise an unreachable subscription would be retried on every one-minute
// tick instead of waiting for its interval.
func scheduledAttempt(state *appState, profiles bool, id string) int64 {
	mu.Lock()
	defer mu.Unlock()
	if profiles {
		return state.lastProfileUpdate[id]
	}
	return state.lastProviderUpdate[id]
}

func markScheduledAttempt(state *appState, profiles bool, id string, at int64) {
	mu.Lock()
	defer mu.Unlock()
	if profiles {
		if state.lastProfileUpdate == nil {
			state.lastProfileUpdate = map[string]int64{}
		}
		state.lastProfileUpdate[id] = at
		return
	}
	if state.lastProviderUpdate == nil {
		state.lastProviderUpdate = map[string]int64{}
	}
	state.lastProviderUpdate[id] = at
}

func recordProfileRefreshLocked(state *appState, id string) {
	if state.lastProfileUpdate == nil {
		state.lastProfileUpdate = map[string]int64{}
	}
	state.lastProfileUpdate[id] = time.Now().Unix()
}

func recordProviderRefreshLocked(state *appState, id string) {
	if state.lastProviderUpdate == nil {
		state.lastProviderUpdate = map[string]int64{}
	}
	state.lastProviderUpdate[id] = time.Now().Unix()
}

func runScheduledUpdates(state *appState, now time.Time) bool {
	mu.Lock()
	profiles, providers := state.db.Records("profiles"), state.db.ProviderRecords()
	raw := state.db.Setting("rule-provider-update-interval", "86400")
	mu.Unlock()
	interval, err := strconv.Atoi(raw)
	if err != nil {
		interval = 86400
	}
	changed := false
	nowSecs := now.Unix()
	for _, p := range profiles {
		if stringValue(p["type"]) != "remote" {
			continue
		}
		seconds := portNumber(p["updateInterval"])
		id := stringValue(p["id"])
		if id == "" || stringValue(p["url"]) == "" || seconds <= 0 {
			continue
		}
		last := scheduledAttempt(state, true, id)
		if nowSecs-last < int64(seconds) {
			continue
		}
		if last == 0 && !updateDue(p["last_update"], seconds, now) {
			continue
		}
		if state.runtimeCtx != nil && state.runtimeCtx.Err() != nil {
			return changed
		}
		label := updateLabel(p, id)
		appendAppEvent(state, "info", "Scheduler", "订阅到期，开始自动更新: "+label)
		err := refreshSubscriptionContent(id)
		markScheduledAttempt(state, true, id, nowSecs)
		if err == nil {
			appendAppEvent(state, "info", "Scheduler", "自动更新订阅成功: "+label)
			changed = true
		} else {
			appendAppEvent(state, "warn", "Scheduler", "自动更新订阅失败: "+label+" ("+err.Error()+")")
		}
	}
	if interval <= 0 {
		return changed
	}
	for _, p := range providers {
		id := stringValue(p["id"])
		if id == "" || stringValue(p["url"]) == "" || p["enabled"] != true {
			continue
		}
		if _, hasProfileID := p["profile_id"].(string); hasProfileID {
			continue
		}
		last := scheduledAttempt(state, false, id)
		if nowSecs-last < int64(interval) {
			continue
		}
		if last == 0 && !updateDue(p["last_update"], interval, now) {
			continue
		}
		if state.runtimeCtx != nil && state.runtimeCtx.Err() != nil {
			return changed
		}
		label := updateLabel(p, id)
		appendAppEvent(state, "info", "Scheduler", "规则集到期，开始自动更新: "+label)
		err := downloadRuleProviderContent(id)
		markScheduledAttempt(state, false, id, nowSecs)
		if err == nil {
			appendAppEvent(state, "info", "Scheduler", "自动更新规则集成功: "+label)
			changed = true
		} else {
			appendAppEvent(state, "warn", "Scheduler", "自动更新规则集失败: "+label+" ("+err.Error()+")")
		}
	}
	return changed
}

// updateLabel renders the item's display name for applog lines, falling back
// to the id only when a record somehow has no name.
func updateLabel(p map[string]any, id string) string {
	if name := strings.TrimSpace(stringValue(p["name"])); name != "" {
		return name
	}
	return id
}

func maintenanceLoop(state *appState) {
	const dayLayout = "2006-01-02"
	last := time.Now().Format(dayLayout)
	dir := filepath.Join(filepath.Dir(state.logPath), "logs")
	pruneLogArchives(dir, time.Now())
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-state.runtimeCtx.Done():
			return
		case now := <-ticker.C:
			// Tray: the /traffic stream is paused; credit the kernel's
			// cumulative counters so 累计流量 keeps counting (1 HTTP/min).
			if appBackground.Load() {
				reconcileTrayTraffic(state, false)
			}
			if today := now.Format(dayLayout); today != last {
				if err := archiveRuntimeLog(state.logPath, dir, today); err != nil {
					appendAppEvent(state, "warn", "Log", "sing-box 日志归档失败: "+err.Error())
				}
				last = today
				pruneLogArchives(dir, now)
			} else if runtimeLogOversized(state.logPath) {
				// 一天的 TUN 流量能把 sing-box.log 写到几百 MB；到达上限就按当天
				// 归档名轮转，覆盖当天早先的归档，保持磁盘占用有界。
				if err := archiveRuntimeLog(state.logPath, dir, now.Format(dayLayout)); err != nil {
					appendAppEvent(state, "warn", "Log", "sing-box 日志大小轮转失败: "+err.Error())
				}
			}
			if runScheduledUpdates(state, now) && state.runtimeCtx != nil && state.runtimeCtx.Err() == nil {
				if err := reloadRunningKernel(state); err != nil {
					appendAppEvent(state, "warn", "Kernel", "定时更新后重新载入内核失败: "+err.Error())
				} else {
					appendAppEvent(state, "info", "Kernel", "定时更新完成，已重新载入内核")
				}
			}
		}
	}
}

// maxRuntimeLogBytes caps sing-box.log between daily archives. The kernel
// writes four INFO lines per connection, so an active TUN day grows the file
// past any useful size and every runtime refresh has to walk it.
const maxRuntimeLogBytes = 32 * 1024 * 1024

func runtimeLogOversized(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Size() > maxRuntimeLogBytes
}

func archiveRuntimeLog(source, dir, day string) error {
	runtimeLogMu.Lock()
	defer runtimeLogMu.Unlock()
	src, err := os.Open(source)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// 流式复制：归档一个几百 MB 的日志不能把它整个读进堆里。
	dest, err := os.OpenFile(filepath.Join(dir, "singbox-"+day+".log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dest, src); err != nil {
		dest.Close()
		return err
	}
	if err := dest.Close(); err != nil {
		return err
	}
	// 内核的 stderr 写入句柄仍然打开，Windows 上不能改名或删除，只能截断。
	return os.Truncate(source, 0)
}

// dailyArchiveDate extracts the date from singbox-YYYY-MM-DD.log and
// app-YYYY-MM-DD.log. Size-rotated app-YYYY-MM-DD-<timestamp>.log files do not
// parse as a bare date, so they are left alone, matching Tauri's
// extract_daily_archive_date.
func dailyArchiveDate(name string) (time.Time, bool) {
	stem := strings.TrimSuffix(name, ".log")
	if stem == name {
		return time.Time{}, false
	}
	for _, prefix := range []string{"singbox-", "app-"} {
		if strings.HasPrefix(stem, prefix) {
			day, err := time.Parse("2006-01-02", strings.TrimPrefix(stem, prefix))
			return day, err == nil
		}
	}
	return time.Time{}, false
}

func pruneLogArchives(dir string, now time.Time) {
	cutoff := now.AddDate(0, 0, -7).Format("2006-01-02")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() {
			continue
		}
		if day, ok := dailyArchiveDate(name); ok && day.Format("2006-01-02") < cutoff {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func reloadRunningKernel(state *appState) error {
	if state == nil || state.db == nil {
		return nil
	}
	if state.testMode && state.runtime == nil {
		return nil
	}
	if len(state.db.Records("profiles")) == 0 {
		return nil
	}
	return applyKernelConfig(state)
}
