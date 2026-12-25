package rover

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/stats"
)

// appBackground reports whether the main window is hidden in the tray.
//
// 进入托盘的任务分两类：
//   - 全局任务（不受托盘影响）：订阅自动更新、规则集自动更新、日志归档/清理/
//     超限轮转（schedulerLoop），统计数据采集（statsWebSocketLoop）。
//   - UI 任务：其余全部循环任务与一次性任务（内核/服务状态探测、实时流量曲线、
//     连接页与日志页轮询、页面快照刷新、帧冻结看门狗、首屏内存回收等）。进入
//     托盘即暂停或中止，回到前台后恢复。
var appBackground atomic.Bool

var (
	uiMu     sync.Mutex
	uiNotify = make(chan struct{})
)

// uiTransition returns a channel closed on the next foreground/background flip.
func uiTransition() <-chan struct{} {
	uiMu.Lock()
	defer uiMu.Unlock()
	return uiNotify
}

func uiBroadcast() {
	uiMu.Lock()
	close(uiNotify)
	uiNotify = make(chan struct{})
	uiMu.Unlock()
}

// waitForeground blocks a UI loop while the window is in the tray and wakes it
// on restore. It returns false if ctx ends first.
func waitForeground(ctx context.Context) bool {
	for appBackground.Load() {
		ch := uiTransition()
		if !appBackground.Load() {
			return ctx.Err() == nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return false
		}
	}
	return ctx.Err() == nil
}

// sleepForeground is a tray-aware sleep for UI tasks: it returns false as soon
// as the window enters the tray or ctx ends, so one-shot work aborts cleanly.
func sleepForeground(ctx context.Context, d time.Duration) bool {
	for {
		if ctx.Err() != nil || appBackground.Load() {
			return false
		}
		ch := uiTransition()
		if ctx.Err() != nil || appBackground.Load() {
			return false
		}
		timer := time.NewTimer(d)
		select {
		case <-timer.C:
			timer.Stop()
			return ctx.Err() == nil && !appBackground.Load()
		case <-ch:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return false
		}
	}
}

// onAppLifecycle flips the background flag from the Root lifecycle effect and
// re-probes the kernel status once when the window comes back, so the first
// snapshot after a tray restore reports fresh 运行中 state immediately.
func onAppLifecycle(background bool) {
	appBackground.Store(background)
	uiBroadcast()
	if background {
		return
	}
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.runtime == nil {
		return
	}
	// Off the scope goroutine: the calls do network I/O. Refresh the shared
	// RoverService cache first so the restored snapshot and the kernel probe
	// read fresh service state instead of pre-tray values.
	go func() {
		if state.runtime != nil {
			state.runtime.refreshServiceStatus()
		}
		syncKernelStatus(state, true)
	}()
}

const (
	// configBackupFormatVersion mirrors Tauri's CONFIG_BACKUP_FORMAT_VERSION.
	// Export writes this schema version and import accepts only the listed
	// versions, so future format changes are made in one place.
	configBackupFormatVersion = 1
	configBackupManifestApp   = "roverlab.rover"
)

var configBackupSupportedFormatVersions = []int{configBackupFormatVersion}

type trafficPoint struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
	Time int64 `json:"time"`
}

type runtimeData struct {
	mu                         sync.RWMutex
	proxies, connections, logs []map[string]any
	// Page-scoped context cancels in-flight requests and sockets on navigation.
	activePage      string
	pageCtx         context.Context
	cancelPage      context.CancelFunc
	updates         chan struct{}
	refreshMu       sync.Mutex
	connectionsWSAt time.Time
	lastError       string
	service         map[string]any
	serviceAt       time.Time
	serviceProbeMu  sync.Mutex
	// currentTraffic / trafficHistory are 界面实时曲线缓存：只由前台 /traffic
	// 推送驱动，窗口隐藏时暂停。累计与今日总量一律读全局统计库。
	currentTraffic trafficPoint
	trafficHistory []trafficPoint
}

func (r *runtimeData) snapshot() (p, c, l []map[string]any, e string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return recordsOrEmpty(r.proxies), recordsOrEmpty(r.connections), recordsOrEmpty(r.logs), r.lastError
}

func recordsOrEmpty(rows []map[string]any) []map[string]any {
	if rows == nil {
		return []map[string]any{}
	}
	return rows
}
func (r *runtimeData) trafficSnapshot() (trafficPoint, []trafficPoint) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	history := append([]trafficPoint{}, r.trafficHistory...)
	return r.currentTraffic, history
}

// serviceStaleAfter 是 RoverService 状态缓存的最长有效期。前台期间 runtimeLoop
// 每秒检查缓存，过期就通过 refreshServiceAsync 刷新；设置页快照也走同一入口，
// 应用外安装/卸载服务后状态会很快更新。
const serviceStaleAfter = 2 * time.Second

// storeServiceStatus 写入缓存结果并记录时间戳；调用方需持有 serviceProbeMu。
func (r *runtimeData) storeServiceStatus(status map[string]any) {
	r.mu.Lock()
	r.service = status
	r.serviceAt = time.Now()
	r.mu.Unlock()
}

// refreshServiceStatus 同步探测一次 RoverService 并更新共享缓存。恢复前台时
// 用它立即拿到新状态再探测内核。
func (r *runtimeData) refreshServiceStatus() map[string]any {
	r.serviceProbeMu.Lock()
	defer r.serviceProbeMu.Unlock()
	status := serviceStatus()
	r.storeServiceStatus(status)
	return status
}

// refreshServiceAsync 在缓存过期时于后台重新检查 RoverService 状态，不阻塞调用方。
// 同一时间只会有一个探测在运行：内核探测（probeKernelStatus）直接读这份缓存，
// 不再单独请求 /singbox/status。
func (r *runtimeData) refreshServiceAsync() {
	if r.serviceFresh() || !r.serviceProbeMu.TryLock() {
		return
	}
	if r.serviceFresh() {
		r.serviceProbeMu.Unlock()
		return
	}
	go func() {
		defer r.serviceProbeMu.Unlock()
		status := serviceStatus()
		r.storeServiceStatus(status)
	}()
}

func (r *runtimeData) serviceFresh() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return time.Since(r.serviceAt) < serviceStaleAfter
}

// API and log readers transfer ownership. Published batches are immutable:
// readers can encode them after unlocking, even during the next refresh.
func (r *runtimeData) publish(ctx context.Context, p, c, l []map[string]any, e string, fetched bool, started time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	r.proxies, r.logs = p, l
	if fetched && r.connectionsWSAt.Before(started) {
		r.connections, r.lastError = c, e
	}
	if r.activePage == "logs" || r.activePage == "connections" {
		r.notifyLocked()
	}
}

// Coalesce bursts without losing an update published before the UI starts waiting.
func (r *runtimeData) notifyLocked() {
	select {
	case r.updates <- struct{}{}:
	default:
	}
}

// setConnections replaces only the connection list. The connections WebSocket
// delivers a full list on every message, so cloning the proxy and log records
// next to it would triple the allocation for nothing.
func (r *runtimeData) setConnections(ctx context.Context, c []map[string]any) {
	r.mu.Lock()
	if ctx.Err() == nil {
		r.connections, r.connectionsWSAt, r.lastError = c, time.Now(), ""
		r.notifyLocked()
	}
	r.mu.Unlock()
}

func (r *runtimeData) setPage(parent context.Context, page string) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if page == r.activePage {
		return nil
	}
	if r.cancelPage != nil {
		r.cancelPage()
	}
	r.activePage = page
	r.pageCtx, r.cancelPage = context.WithCancel(parent)
	r.updates = make(chan struct{}, 1)
	if page != "proxies" && page != "profiles" {
		r.proxies = nil
	}
	r.connections, r.logs = nil, nil
	r.connectionsWSAt = time.Time{}
	r.lastError = ""
	return r.pageCtx
}
func (r *runtimeData) addTraffic(up, down int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UnixMilli()
	r.currentTraffic = trafficPoint{Up: up, Down: down, Time: now}
	if r.activePage == "dashboard" {
		r.notifyLocked()
	}
	r.trafficHistory = append(r.trafficHistory, r.currentTraffic)
	if len(r.trafficHistory) > 40 {
		r.trafficHistory = r.trafficHistory[len(r.trafficHistory)-40:]
	}
}
func cloneRecords(in []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(in))
	for _, item := range in {
		c := map[string]any{}
		for k, v := range item {
			c[k] = v
		}
		out = append(out, c)
	}
	return out
}

func runtimeSettings(state *appState) map[string]string {
	mu.Lock()
	defer mu.Unlock()
	return state.db.AllSettings()
}

func kernelRunning(state *appState) bool {
	mu.Lock()
	defer mu.Unlock()
	return state.running
}

// lightweightModeEnabled matches Tauri: missing or any value other than
// "false" keeps the kernel running after the app quits.
func lightweightModeEnabled(state *appState) bool {
	if state == nil || state.db == nil {
		return true
	}
	mu.Lock()
	defer mu.Unlock()
	return state.db.Setting("lightweight-mode", "true") != "false"
}

// kernelProbeResult is the outcome of probing for a kernel this process does
// not own: RoverService status, a detached system sing-box process, or a
// Clash API endpoint that answers /configs.
type kernelProbeResult struct {
	running   bool
	startedAt int64
	pid       int
}

func runtimeNumber(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return f, err == nil
	}
	return 0, false
}

// clashAPIResponds mirrors Tauri's checkApiAvailable: when no local process is
// known, an answering Clash API also means the kernel is running externally.
func clashAPIResponds(settings map[string]string) bool {
	base := normalizedAPIEndpoint(clashAPIURL(settings))
	req, err := http.NewRequest(http.MethodGet, base+"/configs", nil)
	if err != nil {
		return false
	}
	if secret := strings.TrimSpace(settings["api-secret"]); secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := (&http.Client{Timeout: 500 * time.Millisecond}).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func probeKernelStatus(state *appState) kernelProbeResult {
	mu.Lock()
	binary := state.binaryPath
	skipService := state.skipServiceProbe
	r := state.runtime
	mu.Unlock()
	if !skipService && r != nil {
		// 复用 refreshServiceAsync 维护的 /status 结果（serviceStatus 已同时
		// 查过 /singbox/status），内核探测不再自己请求 RoverService。
		var (
			running   bool
			startTime float64
			startOK   bool
			pid       float64
			pidOK     bool
		)
		r.mu.RLock()
		if status := r.service; status["singboxRunning"] == true {
			running = true
			startTime, startOK = runtimeNumber(status["singboxStartTime"])
			pid, pidOK = runtimeNumber(status["singboxPid"])
		}
		r.mu.RUnlock()
		if running {
			result := kernelProbeResult{running: true}
			if startOK && startTime > 0 {
				if startTime > 1e12 {
					result.startedAt = int64(startTime)
				} else {
					result.startedAt = int64(startTime * 1000)
				}
			}
			if pidOK && pid > 0 {
				result.pid = int(pid)
			}
			return result
		}
	}
	if pids := listSystemSingboxProcesses(binary); len(pids) > 0 {
		return kernelProbeResult{running: true, pid: pids[0]}
	}
	if clashAPIResponds(runtimeSettings(state)) {
		return kernelProbeResult{running: true}
	}
	return kernelProbeResult{}
}

// syncKernelStatus mirrors Tauri core_controller::is_singbox_running for a
// process that owns no local child (fresh launch after a lightweight-mode quit,
// or a RoverService-managed kernel). It adopts an already running kernel so the
// first snapshot after reopening the app reports 运行中 instead of waiting for
// the old process to disappear.
func syncKernelStatus(state *appState, force bool) bool {
	if state == nil {
		return false
	}
	mu.Lock()
	if state.testMode {
		running := state.running
		mu.Unlock()
		return running
	}
	if state.process != nil {
		running := state.running
		mu.Unlock()
		return running
	}
	if !force && !state.kernelProbeAt.IsZero() && time.Since(state.kernelProbeAt) < time.Second {
		running := state.running
		mu.Unlock()
		return running
	}
	mu.Unlock()

	probe := probeKernelStatus(state)

	mu.Lock()
	if state.process != nil {
		running := state.running
		mu.Unlock()
		return running
	}
	state.kernelProbeAt = time.Now()
	if probe.running {
		if probe.startedAt > 0 {
			state.startedAt = probe.startedAt
		} else if !state.running || state.startedAt == 0 {
			state.startedAt = time.Now().UnixMilli()
		}
		state.running = true
		if probe.pid > 0 {
			state.lastPID = probe.pid
		}
	} else {
		state.running = false
		state.startedAt = 0
		state.lastPID = 0
	}
	running := state.running
	mu.Unlock()
	return running
}

// appQuit is the tray "退出" action. It applies the same lightweight-mode
// rule as process exit: keep the kernel when the setting is on, stop it otherwise.
var quitHook func()

func setQuitHook(fn func()) {
	mu.Lock()
	quitHook = fn
	mu.Unlock()
}

func appQuit() error {
	mu.Lock()
	state := active
	hook := quitHook
	mu.Unlock()
	if state == nil {
		return errors.New("数据库尚未打开")
	}
	appendAppEvent(state, "info", "App", "关闭应用")
	if state.testMode {
		shutdownRuntime(state)
		if hook != nil {
			hook()
		}
		return nil
	}
	shutdownRuntime(state)
	os.Exit(0)
	return nil
}

// shutdownRuntime stops background loops, then either leaves the kernel
// running (lightweight mode, the Tauri default) or stops it.
func shutdownRuntime(state *appState) {
	if state == nil {
		return
	}
	if state.runtimeCancel != nil {
		state.runtimeCancel()
	}
	// 退出前把当前分钟的桶和账本落盘，别丢掉最后一分钟。
	if state.statsDB != nil {
		if err := state.statsDB.Flush(); err != nil {
			appendAppEvent(state, "warn", "Stats", "统计数据落盘失败: "+err.Error())
		}
		_ = state.statsDB.Close()
	}
	if lightweightModeEnabled(state) {
		detachPortKernel(state)
		return
	}
	state.kernelMu.Lock()
	defer state.kernelMu.Unlock()
	if kernelRunning(state) {
		if err := setKernelRunning(state, false); err != nil {
			appendAppEvent(state, "error", "Kernel", "关闭内核失败: "+err.Error())
		} else {
			appendAppEvent(state, "info", "Kernel", "关闭内核成功")
		}
	}
}

// detachPortKernel drops the local process handle without killing sing-box,
// so a lightweight-mode quit leaves the port-mode kernel in the background.
// Privileged kernels are owned by RoverService and are not touched here.
func detachPortKernel(state *appState) {
	if state == nil {
		return
	}
	mu.Lock()
	process := state.process
	if process != nil {
		state.process = nil
		state.processDone = nil
	}
	mu.Unlock()
	if process == nil {
		// 测试模式没有真实进程。轻量退出同样只断开本进程对内核的跟踪，
		// 不把 running 清掉，和 Tauri 不 Kill 端口内核一致。
		return
	}
	appendAppEvent(state, "info", "Kernel", "轻量模式退出，sing-box 保持运行")
	go func() { _ = process.Wait() }()
}

func initRuntime(state *appState, binary string) {
	state.binaryPath = binary
	state.configPath = filepath.Join(filepath.Dir(state.db.Path()), "config.json")
	state.logPath = filepath.Join(filepath.Dir(state.db.Path()), "sing-box.log")
	state.logLineSnapshot = countFileLines(state.logPath)
	// 统计库与数据库同目录，SQLite 落盘。目录打不开就退回内存模式，统计页
	// 照常有数据，只是关掉应用后不保留历史。
	statsDir := filepath.Join(filepath.Dir(state.db.Path()), "stats")
	if statsDB, err := stats.Open(statsDir); err != nil {
		appendAppEvent(state, "warn", "Stats", "统计库打开失败，改用内存模式: "+err.Error())
		state.statsDB = stats.NewMemory()
	} else {
		state.statsDB = statsDB
	}
	state.runtime = &runtimeData{}
	state.runtimeCtx, state.runtimeCancel = context.WithCancel(context.Background())
	// 启动即刷新一次 RoverService 缓存；之后 runtimeLoop 在缓存过期时刷新，
	// 内核探测直接复用这份结果。
	state.runtime.refreshServiceAsync()
	go runtimeLoop(state)
	go trafficWebSocketLoop(state.runtimeCtx, state)
	// 全局任务：流量统计采集独立于界面，窗口在托盘或后台时持续记录；
	// schedulerLoop 负责订阅/规则集定时更新与日志归档轮转，不受托盘影响。
	go statsWebSocketLoop(state.runtimeCtx, state)
	go schedulerLoop(state)
}

func trafficWebSocketLoop(ctx context.Context, state *appState) {
	for ctx.Err() == nil {
		// UI 任务：托盘时无实时曲线可画，阻塞等待回到前台，期间不再重连。
		if !waitForeground(ctx) {
			return
		}
		if kernelRunning(state) {
			openTrafficWebSocket(ctx, state)
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return
		}
	}
}

func websocketLoop(ctx context.Context, state *appState) {
	for ctx.Err() == nil {
		// UI 任务：连接列表只在窗口可见时刷新。
		if !waitForeground(ctx) {
			return
		}
		if kernelRunning(state) {
			openConnectionsWebSocket(ctx, state)
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return
		}
	}
}

// statsWebSocketLoop 为流量统计维护一条常驻 /connections WebSocket：每秒读一
// 次全量连接快照，对每条连接的累计上传/下载做差值后记入分钟桶。与连接页的
// websocketLoop 互不影响（两者都是只读订阅）。
//
// 这条订阅与界面无关：窗口在托盘或后台时同样保持运行，统计库才会连续；只有
// 统计页自己读库，不看这里的实时快照。
func statsWebSocketLoop(ctx context.Context, state *appState) {
	for ctx.Err() == nil {
		// 内核没跑的时候没有快照可收，但分钟边界照样要推进，否则上一分钟
		// 的桶会一直留在内存里。
		statsTick(state)
		if kernelRunning(state) {
			openStatsWebSocket(ctx, state)
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return
		}
	}
}

func openStatsWebSocket(ctx context.Context, state *appState) {
	settings := runtimeSettings(state)
	raw := strings.TrimRight(clashAPIURL(settings), "/")
	u, err := url.Parse(raw)
	if err != nil {
		return
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = "/connections"
	if secret := settings["api-secret"]; secret != "" {
		q := u.Query()
		q.Set("token", secret)
		u.RawQuery = q.Encode()
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	for ctx.Err() == nil {
		_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
		_, message, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var payload map[string]any
		if json.Unmarshal(message, &payload) != nil {
			continue
		}
		// 只认带连接明细的快照；没有 connections 的消息（比如只有
		// up/down 的纯总量消息）没有归因信息，直接忽略。
		if _, ok := payload["connections"]; ok {
			statsIngest(state, payload)
		}
	}
}
func runtimeLoop(state *appState) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for state.runtimeCtx.Err() == nil {
		// UI 任务：内核与服务状态只服务界面展示，托盘期间阻塞等待。
		if !waitForeground(state.runtimeCtx) {
			return
		}
		if state.runtime != nil {
			state.runtime.refreshServiceAsync()
		}
		syncKernelStatus(state, false)
		select {
		case <-ticker.C:
		case <-state.runtimeCtx.Done():
			return
		}
	}
}

// Page collection must not wait for service/process probes. Queue the first
// refresh behind a cancelled reader instead of dropping it via TryLock.
func livePageLoop(ctx context.Context, state *appState, page string) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		// UI 任务：日志/连接页轮询在托盘期间暂停，回前台后恢复。
		if !waitForeground(ctx) {
			return
		}
		refreshPage(state, page, ctx, false)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func refreshRuntime(state *appState, manual bool) {
	if state == nil || state.runtime == nil {
		return
	}
	r := state.runtime
	r.mu.RLock()
	page, ctx := r.activePage, r.pageCtx
	r.mu.RUnlock()
	refreshPage(state, page, ctx, manual)
}

func refreshPage(state *appState, page string, ctx context.Context, manual bool) {
	if appBackground.Load() {
		return
	}
	r := state.runtime
	if ctx == nil || ctx.Err() != nil {
		return
	}
	// The proxy view and subscription node dialogs explicitly request data.
	if page != "logs" && page != "connections" && !(manual && (page == "proxies" || page == "profiles")) {
		return
	}
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	started := time.Now()
	var p, c, l []map[string]any
	var message string
	switch page {
	case "proxies", "profiles":
		settings := runtimeSettings(state)
		p, _ = fetchAPIContext(ctx, clashAPIURL(settings), settings["api-secret"], "/proxies")
		if len(p) == 0 && ctx.Err() == nil {
			mu.Lock()
			p = state.db.Records("proxyItems")
			mu.Unlock()
		}
	case "connections":
		r.mu.RLock()
		fresh := started.Sub(r.connectionsWSAt) < 3*time.Second
		r.mu.RUnlock()
		if fresh && !manual {
			return
		}
		settings := runtimeSettings(state)
		var err error
		c, err = fetchAPIContext(ctx, clashAPIURL(settings), settings["api-secret"], "/connections")
		if err != nil && kernelRunning(state) {
			message = err.Error()
		}
	case "logs":
		mu.Lock()
		tun := state.db.Setting("dashboard-tun-mode", "false") == "true"
		mu.Unlock()
		l = readRuntimeLogs(state.logPath, 240)
		serviceLog := filepath.Join(filepath.Dir(state.configPath), "sing-box.log")
		if tun && filepath.Clean(serviceLog) != filepath.Clean(state.logPath) {
			l = append(l, readRuntimeLogs(serviceLog, 240)...)
		}
	}
	r.publish(ctx, p, c, l, message, page == "connections", started)
}
func fetchAPI(base, secret, endpoint string) ([]map[string]any, error) {
	return fetchAPIContext(context.Background(), base, secret, endpoint)
}
func fetchAPIContext(ctx context.Context, base, secret, endpoint string) ([]map[string]any, error) {
	base = normalizedAPIEndpoint(base)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+endpoint, nil)
	if err != nil {
		return nil, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("API HTTP %d", resp.StatusCode)
	}
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	if values, ok := payload["proxies"].(map[string]any); ok {
		for name, value := range values {
			item, _ := value.(map[string]any)
			if item == nil {
				item = map[string]any{}
			}
			item["name"] = name
			out = append(out, item)
		}
		// Go map iteration order is random. Without a stable order the proxy
		// group list is reshuffled on every runtime refresh, making the group
		// tabs in the UI jump around continuously.
		slices.SortFunc(out, func(a, b map[string]any) int {
			return strings.Compare(stringValue(a["name"]), stringValue(b["name"]))
		})
		return out, nil
	}
	if values, ok := payload["connections"].([]any); ok {
		for _, value := range values {
			if item, ok := value.(map[string]any); ok {
				out = append(out, item)
			}
		}
		return out, nil
	}
	return out, nil
}
func apiRequest(state *appState, method, endpoint string, body any) error {
	settings := runtimeSettings(state)
	base := strings.TrimRight(clashAPIURL(settings), "/")
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, base+endpoint, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if secret := settings["api-secret"]; secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("API HTTP %d", resp.StatusCode)
	}
	return nil
}

// migrateConfigMode mirrors Tauri config_file::migrate_config_mode: an old
// root-level "mode" is moved into experimental.clash_api.default_mode.
func migrateConfigMode(state *appState) {
	if state == nil || strings.TrimSpace(state.configPath) == "" {
		return
	}
	raw, err := os.ReadFile(state.configPath)
	if err != nil {
		return
	}
	var config map[string]any
	if json.Unmarshal(raw, &config) != nil || config == nil {
		return
	}
	mode, ok := config["mode"]
	if !ok {
		return
	}
	delete(config, "mode")
	experimental, _ := config["experimental"].(map[string]any)
	if experimental == nil {
		experimental = map[string]any{}
		config["experimental"] = experimental
	}
	clashAPI, _ := experimental["clash_api"].(map[string]any)
	if clashAPI == nil {
		clashAPI = map[string]any{}
		experimental["clash_api"] = clashAPI
	}
	clashAPI["default_mode"] = mode
	_ = writeJSONFile(state.configPath, config)
}

func writeGeneratedConfig(state *appState) error {
	config, err := generateKernelConfig(state)
	if err != nil {
		return err
	}
	return writeJSONFile(state.configPath, config)
}
func writeJSONFile(path string, value any) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0644)
}

// configAffectingSetting reports whether a setting is read by
// generateKernelConfig. Non-config settings (theme, language, autostart,
// user agent, lightweight mode, layout...) must not restart the kernel.
func configAffectingSetting(key string) bool {
	switch key {
	case "log-level", "allow-lan", "mixed-port", "dns-server-enabled",
		"dns-proxy-port", "dns-server-port", "ipv6", "dashboard-tun-mode",
		"tun-exclude-address", "api-url", "api-secret", "dashboard-mode",
		"policy-final-outbound", "dns-unmatched-server", "dns-resolve-server",
		"dns-proxy-server", "hosts-override", "global-group-rules",
		"proxy-selections", "chain-proxy":
		return true
	}
	return false
}

func collectionAffectsConfig(name string) bool {
	switch name {
	case "profiles", "ruleProviders", "policies", "dnsServers", "dnsPolicies":
		return true
	}
	return false
}

// requestConfigRefresh mirrors Tauri's renderer generateConfig() call made
// after a mutation: rebuild config.json and, when the kernel is running,
// restart it. The work runs off the UI thread and coalesces rapid mutations
// into one serialized regeneration (Tauri chains calls through generationQueue).
func requestConfigRefresh(state *appState) {
	if state == nil || state.db == nil {
		return
	}
	if state.testMode && state.runtime == nil {
		return
	}
	if strings.TrimSpace(state.configPath) == "" {
		return
	}
	state.configQueueMu.Lock()
	if state.configQueued || state.configRunning {
		state.configQueued = true
		state.configQueueMu.Unlock()
		return
	}
	state.configQueued = true
	state.configQueueMu.Unlock()
	go configRefreshWorker(state)
}

func configRefreshWorker(state *appState) {
	// Give one UI action's consecutive database writes a chance to coalesce.
	time.Sleep(60 * time.Millisecond)
	for {
		state.configQueueMu.Lock()
		if !state.configQueued {
			state.configRunning = false
			state.configQueueMu.Unlock()
			return
		}
		state.configQueued = false
		state.configRunning = true
		state.configQueueMu.Unlock()
		if err := applyKernelConfig(state); err != nil {
			appendAppEvent(state, "warn", "Config", "重新生成配置失败: "+err.Error())
		}
	}
}

// applyKernelConfig generates config.json from current data, writes it and
// restarts a running kernel, matching Tauri's generateConfig + writeConfigFile
// + restart_kernel_if_running sequence. Emits the generate events used by the
// global loading animation.
func applyKernelConfig(state *appState) error {
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	if strings.TrimSpace(state.configPath) == "" {
		return errors.New("配置路径为空")
	}
	state.configMu.Lock()
	defer state.configMu.Unlock()
	noteConfigEvent("generate-start")
	config, err := generateKernelConfig(state)
	if err == nil {
		err = writeConfigAndRestart(state, config)
	}
	noteConfigEvent("generate-end")
	return err
}

// writeConfigAndRestart is Tauri config_file::write_config_and_restart: write
// the given config, restart the kernel when it is running, and restore the
// previous file if the restart fails.
func writeConfigAndRestart(state *appState, config map[string]any) error {
	if strings.TrimSpace(state.configPath) == "" {
		return errors.New("配置路径为空")
	}
	previous, readErr := os.ReadFile(state.configPath)
	hadPrevious := readErr == nil
	rollback := func() {
		if hadPrevious {
			_ = os.WriteFile(state.configPath, previous, 0644)
		}
	}
	if err := writeJSONFile(state.configPath, config); err != nil {
		return err
	}
	running := kernelRunning(state)
	if !running && !state.testMode {
		if detected, detectErr := appIsRunning(); detectErr == nil {
			running = detected
		}
	}
	if !running {
		return nil
	}
	state.kernelMu.Lock()
	defer state.kernelMu.Unlock()
	if err := setKernelRunningWithMode(state, false, false); err != nil {
		rollback()
		return err
	}
	if !state.testMode {
		time.Sleep(600 * time.Millisecond)
	}
	if err := setKernelRunningWithMode(state, true, false); err != nil {
		rollback()
		return err
	}
	return nil
}

func appendKernelLogRaw(path, text string) {
	runtimeLogMu.Lock()
	defer runtimeLogMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(text)
}

func readLastFatalFromLog(path string) string {
	lines, err := readTailLines(path, 2)
	if err != nil {
		return ""
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if detail := extractFatalDetail(lines[i]); detail != "" {
			return detail
		}
	}
	return ""
}

// readTailLines returns at most max lines from the end of path, in file order,
// without reading the whole file: it walks back in fixed blocks until it holds
// enough newlines to cut max lines out of the tail. sing-box.log grows to
// hundreds of megabytes on an active TUN day, so the callers that only need the
// newest lines must never load it whole.
func readTailLines(path string, max int) ([]string, error) {
	if max < 1 {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size <= 0 {
		return nil, nil
	}
	const blockSize = 64 * 1024
	// A final newline ends the last line instead of starting an empty one, so
	// max lines need one newline more than max.
	needed := max
	last := make([]byte, 1)
	if _, err := file.ReadAt(last, size-1); err == nil && last[0] == '\n' {
		needed = max + 1
	}
	blocks := [][]byte{}
	found := 0
	offset := size
	for offset > 0 && found < needed {
		readSize := int64(blockSize)
		if offset < readSize {
			readSize = offset
		}
		offset -= readSize
		block := make([]byte, readSize)
		if _, err := file.ReadAt(block, offset); err != nil && err != io.EOF {
			return nil, err
		}
		found += bytes.Count(block, []byte{'\n'})
		blocks = append(blocks, block)
	}
	total := 0
	for _, block := range blocks {
		total += len(block)
	}
	tail := make([]byte, 0, total)
	for i := len(blocks) - 1; i >= 0; i-- {
		tail = append(tail, blocks[i]...)
	}
	if offset > 0 {
		// The window starts inside an earlier line; drop that fragment.
		index := bytes.IndexByte(tail, '\n')
		if index < 0 {
			return nil, nil
		}
		tail = tail[index+1:]
	}
	lines := strings.Split(strings.TrimRight(string(tail), "\r\n"), "\n")
	if len(lines) > max {
		lines = lines[len(lines)-max:]
	}
	return lines, nil
}

func extractFatalDetail(line string) string {
	noANSI := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(line, "")
	var cleaned strings.Builder
	for _, r := range noANSI {
		if r >= 0x20 || r == ' ' || r == '\t' {
			cleaned.WriteRune(r)
		}
	}
	text := strings.TrimSpace(cleaned.String())
	if text == "" {
		return ""
	}
	if !regexp.MustCompile(`(?i)\b(FATAL|ERROR)\b`).MatchString(text) {
		return ""
	}
	if match := regexp.MustCompile(`(?i)\b(?:FATAL|ERROR)\b\s*\[\d+\]\s*(.*)`).FindStringSubmatch(text); len(match) > 1 {
		after := strings.TrimSpace(match[1])
		if after != "" {
			if pathMatch := regexp.MustCompile(`^(?:at\s+)?[^\s:]+(?:[\\/][^\s:]+)*:\s(.+)`).FindStringSubmatch(after); len(pathMatch) > 1 {
				if detail := strings.TrimSpace(pathMatch[1]); detail != "" {
					return detail
				}
			}
			return after
		}
	}
	return text
}

func startPortKernel(state *appState, regenerate bool) error {
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	mu.Lock()
	owned := state.process != nil
	running := state.running
	mu.Unlock()
	if running && owned {
		return nil
	}
	if regenerate {
		if err := writeGeneratedConfig(state); err != nil {
			return err
		}
	}
	if state.binaryPath == "" {
		return errors.New("未找到 sing-box，请使用 --singbox 指定可执行文件")
	}
	if _, err := os.Stat(state.binaryPath); err != nil {
		return fmt.Errorf("sing-box 不存在：%s", state.binaryPath)
	}
	if pids := listSystemSingboxProcesses(state.binaryPath); len(pids) > 0 {
		_ = killProcessTree(pids[0])
		time.Sleep(600 * time.Millisecond)
	}
	if err := os.MkdirAll(filepath.Dir(state.logPath), 0755); err != nil {
		return err
	}
	if _, err := os.Stat(state.logPath); err == nil {
		file, openErr := os.OpenFile(state.logPath, os.O_APPEND|os.O_WRONLY, 0644)
		if openErr != nil {
			_ = os.Remove(state.logPath)
			_ = os.WriteFile(state.logPath, nil, 0644)
		} else {
			file.Close()
		}
	} else {
		_ = os.WriteFile(state.logPath, nil, 0644)
	}
	cmd := exec.Command(state.binaryPath, "run", "-c", state.configPath)
	hideCommandWindow(cmd)
	cmd.Dir = filepath.Dir(state.configPath)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		msg := "Failed to start sing-box: " + err.Error()
		appendKernelLogRaw(state.logPath, "ERROR: "+msg+"\n")
		return errors.New(msg)
	}
	startTime := time.Now().UnixMilli()
	go func(reader io.Reader) {
		file, err := os.OpenFile(state.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return
		}
		defer file.Close()
		_, _ = io.Copy(file, reader)
	}(stderr)
	done := make(chan struct{})
	exitCh := make(chan error, 1)
	mu.Lock()
	state.process = cmd
	state.processDone = done
	state.running = true
	state.startedAt = startTime
	state.lastPID = cmd.Process.Pid
	mu.Unlock()
	go func() {
		err := cmd.Wait()
		exitCh <- err
		mu.Lock()
		if state.process == cmd {
			state.running = false
			state.process = nil
			state.processDone = nil
			state.lastPID = 0
			state.startedAt = 0
		}
		mu.Unlock()
		close(done)
	}()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case exitErr := <-exitCh:
			code := 0
			if exit, ok := exitErr.(*exec.ExitError); ok {
				code = exit.ExitCode()
			}
			appendKernelLogRaw(state.logPath, fmt.Sprintf("EXIT: status %d\n", code))
			if detail := readLastFatalFromLog(state.logPath); detail != "" {
				return errors.New(detail)
			}
			return errors.New("sing-box 启动后立即退出，请检查配置与内核日志")
		case <-time.After(100 * time.Millisecond):
		}
	}
	applyMacOSTunDNS(state)
	return nil
}
func setPrivilegedKernelRunning(state *appState, running bool, regenerate bool) error {
	owned, err := serviceInstance("/singbox/status", "configPath", state.configPath, false)
	if err != nil {
		return err
	}
	if running {
		if state.binaryPath == "" {
			return errors.New("未找到 sing-box")
		}
		if regenerate {
			if err := writeGeneratedConfig(state); err != nil {
				return err
			}
		}
		data, startErr := serviceSingboxStart(state.configPath, state.binaryPath)
		if startErr != nil && strings.Contains(strings.ToLower(startErr.Error()), "already running") {
			_ = serviceSingboxStop()
			time.Sleep(600 * time.Millisecond)
			data, startErr = serviceSingboxStart(state.configPath, state.binaryPath)
		}
		if startErr != nil {
			if detail := readLastFatalFromLog(state.logPath); detail != "" {
				return errors.New(detail)
			}
			return startErr
		}
		startedAt := time.Now().UnixMilli()
		if data != nil {
			if value, ok := data["startTime"].(float64); ok && value > 0 {
				startedAt = int64(value * 1000)
			}
		}
		mu.Lock()
		state.running = true
		state.startedAt = startedAt
		mu.Unlock()
		applyMacOSTunDNS(state)
		return nil
	}
	clearMacOSTunDNS(state)
	if owned {
		if stopErr := serviceSingboxStop(); stopErr != nil && !strings.Contains(strings.ToLower(stopErr.Error()), "not running") {
			return stopErr
		}
	}
	mu.Lock()
	state.running = false
	state.startedAt = 0
	mu.Unlock()
	return nil
}

func stopPortKernel(state *appState) error {
	if state == nil {
		return nil
	}
	clearMacOSTunDNS(state)
	mu.Lock()
	process, done := state.process, state.processDone
	mu.Unlock()
	if process == nil {
		if pids := listSystemSingboxProcesses(state.binaryPath); len(pids) > 0 {
			if err := killProcessTree(pids[0]); err != nil {
				return err
			}
		}
		mu.Lock()
		state.running = false
		state.startedAt = 0
		state.lastPID = 0
		mu.Unlock()
		return nil
	}
	if process.Process == nil {
		return nil
	}
	if err := killProcessTree(process.Process.Pid); err != nil {
		if killErr := process.Process.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
			return killErr
		}
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return errors.New("等待 sing-box 退出超时")
		}
	}
	return nil
}

var runtimeLogMu sync.Mutex

func appendRuntimeLog(path, line string) {
	runtimeLogMu.Lock()
	defer runtimeLogMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, time.Now().Format("2006-01-02 15:04:05")+" "+line)
}
func countFileLines(path string) int {
	file, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer file.Close()
	return countLines(file)
}

// countLines counts the lines r yields without holding them: the log file can
// be hundreds of megabytes, so every pass over it has to stay streaming.
func countLines(r io.Reader) int {
	count := 0
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	for scanner.Scan() {
		count++
	}
	return count
}

func cleanLogLine(line string) string {
	var b strings.Builder
	for _, r := range line {
		if r == '\t' || r >= 0x20 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// scanLinesReverse walks file from the end in fixed blocks, invoking visit for
// each non-empty line newest-first with CR/LF stripped. Returning false from
// visit stops the scan early, so searching only reads the tail it needs.
func scanLinesReverse(file *os.File, size int64, visit func(line string) bool) error {
	const blockSize = 64 * 1024
	var carry []byte
	pos := size
	for pos > 0 {
		readSize := int64(blockSize)
		if pos < readSize {
			readSize = pos
		}
		pos -= readSize
		block := make([]byte, readSize)
		if _, err := file.ReadAt(block, pos); err != nil && err != io.EOF {
			return err
		}
		buf := block
		if len(carry) > 0 {
			combined := make([]byte, 0, len(block)+len(carry))
			combined = append(combined, block...)
			combined = append(combined, carry...)
			buf = combined
		}
		parts := bytes.Split(buf, []byte{'\n'})
		for i := len(parts) - 1; i >= 1; i-- {
			line := strings.TrimRight(string(parts[i]), "\r")
			if line == "" {
				continue
			}
			if !visit(line) {
				return nil
			}
		}
		first := bytes.TrimRight(parts[0], "\r")
		if pos == 0 {
			if len(first) > 0 && !visit(string(first)) {
				return nil
			}
			carry = nil
		} else {
			carry = append(carry[:0], first...)
		}
	}
	return nil
}

// readKernelLog matches Tauri singbox:readLog for live reads: lines written
// before this process started are hidden and the newest match is returned
// first. Searching covers the complete current sing-box log file instead,
// scanning from the end backwards and stopping after maxResults matches
// (search is still an AND of words).
func readKernelLog(state *appState, options map[string]any) map[string]any {
	empty := map[string]any{"lines": []string{}, "totalLines": 0, "isSearch": false}
	if state == nil || strings.TrimSpace(state.logPath) == "" {
		return empty
	}
	file, err := os.Open(state.logPath)
	if err != nil {
		return empty
	}
	defer file.Close()
	fromLine := -1
	if value, ok := options["fromLine"].(float64); ok {
		fromLine = int(value)
	}
	search := strings.TrimSpace(stringValue(options["search"]))
	words := []string{}
	if search != "" {
		for _, word := range strings.Fields(strings.ToLower(search)) {
			words = append(words, word)
		}
	}
	maxResults := 200
	if value, ok := options["maxResults"].(float64); ok {
		maxResults = int(value)
		if maxResults < 1 {
			maxResults = 1
		}
	}
	isSearch := len(words) > 0
	if isSearch {
		info, statErr := file.Stat()
		if statErr != nil || info.Size() <= 0 {
			return map[string]any{"lines": []string{}, "totalLines": 0, "isSearch": true}
		}
		matched := make([]string, 0, maxResults)
		_ = scanLinesReverse(file, info.Size(), func(line string) bool {
			cleaned := cleanLogLine(line)
			if strings.TrimSpace(cleaned) == "" {
				return true
			}
			lower := strings.ToLower(cleaned)
			for _, word := range words {
				if !strings.Contains(lower, word) {
					return true
				}
			}
			matched = append(matched, cleaned)
			return len(matched) < maxResults
		})
		return map[string]any{"lines": matched, "totalLines": 0, "isSearch": true}
	}
	// 第一遍只统计行数，不把整个日志读进内存。
	total := countLines(file)
	mu.Lock()
	if total < state.logLineSnapshot {
		state.logLineSnapshot = 0
	}
	initial := state.logLineSnapshot
	mu.Unlock()
	start := initial
	if !isSearch && fromLine > start {
		start = fromLine
	}
	if start >= total {
		return map[string]any{"lines": []string{}, "totalLines": total, "isSearch": isSearch}
	}
	// 第二遍流式扫描，只保留最新的 maxResults 条匹配行。
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return map[string]any{"lines": []string{}, "totalLines": total, "isSearch": isSearch}
	}
	matched := []string{}
	scanner := bufio.NewScanner(file)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	index := 0
	for scanner.Scan() {
		if index < start {
			index++
			continue
		}
		index++
		cleaned := cleanLogLine(strings.TrimRight(scanner.Text(), "\r\n"))
		if strings.TrimSpace(cleaned) == "" {
			continue
		}
		if isSearch {
			lower := strings.ToLower(cleaned)
			hit := true
			for _, word := range words {
				if !strings.Contains(lower, word) {
					hit = false
					break
				}
			}
			if !hit {
				continue
			}
		}
		matched = append(matched, cleaned)
		if len(matched) > maxResults {
			matched = matched[1:]
		}
	}
	slices.Reverse(matched)
	return map[string]any{"lines": matched, "totalLines": total, "isSearch": isSearch}
}

func readRuntimeLogs(path string, max int) []map[string]any {
	lines, err := readTailLines(path, max)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(lines))
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			out = append(out, map[string]any{"id": i, "message": line, "time": time.Now().Format(time.RFC3339)})
		}
	}
	return out
}
func runtimeSelectProxy(state *appState, group, proxy string) error {
	return apiRequest(state, http.MethodPut, "/proxies/"+url.PathEscape(group), map[string]string{"name": proxy})
}
func runtimeCloseConnection(state *appState, id string) error {
	return apiRequest(state, http.MethodDelete, "/connections/"+url.PathEscape(id), nil)
}
func runtimeCloseAllConnections(state *appState) error {
	return apiRequest(state, http.MethodDelete, "/connections", nil)
}
func openTrafficWebSocket(ctx context.Context, state *appState) {
	settings := runtimeSettings(state)
	raw := strings.TrimRight(clashAPIURL(settings), "/")
	u, err := url.Parse(raw)
	if err != nil {
		return
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = "/traffic"
	if secret := settings["api-secret"]; secret != "" {
		q := u.Query()
		q.Set("token", secret)
		u.RawQuery = q.Encode()
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	for ctx.Err() == nil {
		if appBackground.Load() {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
		_, message, err := conn.ReadMessage()
		if err != nil {
			return
		}
		// 托盘里没有界面展示实时曲线，断开这条仅服务界面的流即可；
		// 统计数据由全局 statsWebSocketLoop 持续写入统计库，与此无关。
		if appBackground.Load() {
			return
		}
		var payload struct {
			Up   int64 `json:"up"`
			Down int64 `json:"down"`
		}
		if json.Unmarshal(message, &payload) == nil {
			state.runtime.addTraffic(payload.Up, payload.Down)
		}
	}
}

func openConnectionsWebSocket(ctx context.Context, state *appState) {
	settings := runtimeSettings(state)
	raw := strings.TrimRight(clashAPIURL(settings), "/")
	u, err := url.Parse(raw)
	if err != nil {
		return
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = "/connections"
	if secret := settings["api-secret"]; secret != "" {
		q := u.Query()
		q.Set("token", secret)
		u.RawQuery = q.Encode()
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	for ctx.Err() == nil {
		// UI 任务：连接列表只服务连接页，进入托盘即断开，不刷新后台列表。
		if appBackground.Load() {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
		_, message, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if appBackground.Load() {
			return
		}
		var payload map[string]any
		if json.Unmarshal(message, &payload) != nil {
			continue
		}
		items, ok := payload["connections"].([]any)
		if !ok {
			continue
		}
		connections := make([]map[string]any, 0, len(items))
		for _, item := range items {
			if m, ok := item.(map[string]any); ok {
				connections = append(connections, m)
			}
		}
		state.runtime.setConnections(ctx, connections)
	}
}

func exportRuntimeConfig(state *appState, target string) error {
	if strings.TrimSpace(target) == "" {
		return errors.New("导出路径不能为空")
	}
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	file, err := os.Create(target)
	if err != nil {
		return err
	}
	defer file.Close()
	zw := zip.NewWriter(file)
	defer zw.Close()
	add := func(name string, data []byte) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	versions := currentVersionInfo()
	manifest, err := json.MarshalIndent(map[string]any{
		"formatVersion":  configBackupFormatVersion,
		"createdAt":      time.Now().UTC().Format(time.RFC3339),
		"app":            configBackupManifestApp,
		"appVersion":     versions.AppVersion,
		"singboxVersion": versions.SingboxVersion,
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := add("manifest.json", manifest); err != nil {
		return err
	}
	mu.Lock()
	database, err := os.ReadFile(state.db.Path())
	mu.Unlock()
	if err != nil {
		return errors.New("数据库文件不存在，无法导出")
	}
	if err := add("database.json", database); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return file.Close()
}
func importRuntimeConfig(state *appState, source string) error {
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	r, err := zip.OpenReader(source)
	if err != nil {
		if os.IsNotExist(err) {
			return errors.New("备份文件不存在")
		}
		return err
	}
	defer r.Close()
	var database, manifest []byte
	for _, item := range r.File {
		name := item.Name
		if name != "database.json" && name != "manifest.json" {
			continue
		}
		reader, err := item.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			return err
		}
		if name == "database.json" {
			if database != nil {
				return errors.New("压缩包内含重复的 database.json")
			}
			database = data
		} else {
			if manifest != nil {
				return errors.New("压缩包内含重复的 manifest.json")
			}
			manifest = data
		}
	}
	if len(manifest) == 0 || len(database) == 0 {
		return errors.New("无效的备份文件：缺少 manifest.json 或 database.json")
	}
	var metaValue any
	if err := json.Unmarshal(manifest, &metaValue); err != nil {
		return errors.New("无效的备份文件：manifest.json 格式错误")
	}
	meta, _ := metaValue.(map[string]any)
	rawVersion, ok := meta["formatVersion"].(float64)
	if !ok || rawVersion != float64(int(rawVersion)) || rawVersion < 0 {
		return errors.New("无效的备份文件：缺少格式版本")
	}
	if !slices.Contains(configBackupSupportedFormatVersions, int(rawVersion)) {
		return fmt.Errorf("Unsupported format version: %d", int(rawVersion))
	}
	var dbValue any
	if err := json.Unmarshal(database, &dbValue); err != nil {
		return errors.New("无效的备份文件：database.json 格式错误")
	}
	if _, ok := dbValue.(map[string]any); !ok {
		return errors.New("无效的备份文件：database.json 格式错误")
	}
	mu.Lock()
	defer mu.Unlock()
	return state.db.ImportJSON(database)
}
func decodeConfigContent(content string) (map[string]any, error) {
	value, err := decodeYAMLMap(content)
	if err != nil {
		return nil, err
	}
	if _, ok := value["outbounds"].([]any); ok {
		return value, nil
	}
	if _, ok := value["proxies"].([]any); ok {
		return convertClashToSingbox(value, true), nil
	}
	return nil, errors.New("订阅必须包含 proxies 或 outbounds 数组")
}
func rulesetPaths(state *appState, id string) (dir, srsPath, jsonPath string) {
	dir = filepath.Join(state.db.DataDir(), "rulesets")
	base := ruleProviderFileBaseName(id)
	return dir, filepath.Join(dir, base+".srs"), filepath.Join(dir, base+".json")
}

// downloadAndConvertRuleSet mirrors Tauri subscription::download_and_convert_rule_set.
// Without a usable sing-box binary the NSGo build keeps the converted JSON so
// downloads still work in isolated tests.
func downloadAndConvertRuleSet(state *appState, id, sourceURL, providerType string, data []byte) (string, error) {
	dir, srsPath, jsonPath := rulesetPaths(state, id)
	urlLower := strings.ToLower(sourceURL)
	isBinary := providerType == "singbox" && (strings.HasSuffix(urlLower, ".srs") || strings.Contains(urlLower, ".srs?"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if isBinary {
		if err := os.WriteFile(srsPath, data, 0600); err != nil {
			return "", err
		}
		binary := strings.TrimSpace(state.binaryPath)
		if state.testMode && state.testBinaryPlaceholder {
			binary = ""
		}
		if binary != "" {
			if _, err := os.Stat(binary); err == nil {
				cmd := exec.Command(binary, "rule-set", "decompile", srsPath)
				hideCommandWindow(cmd)
				if out, err := cmd.CombinedOutput(); err != nil {
					_ = os.Remove(srsPath)
					detail := strings.TrimSpace(string(out))
					if detail == "" {
						detail = err.Error()
					}
					return "", fmt.Errorf("文件类型错误：非有效的 sing-box .srs 规则集格式: %s", detail)
				}
			}
		}
		return srsPath, nil
	}
	content := strings.TrimPrefix(string(data), "\ufeff")
	converted := clashRuleSetToSingbox(content)
	if converted == nil || len(sliceValue(converted["rules"])) == 0 {
		return "", errors.New("文件类型错误：非有效的 Clash 规则集格式（未找到有效规则）")
	}
	if err := writeJSONFile(jsonPath, converted); err != nil {
		return "", err
	}
	binary := strings.TrimSpace(state.binaryPath)
	if state.testMode && state.testBinaryPlaceholder {
		binary = ""
	}
	if binary == "" {
		return jsonPath, nil
	}
	if _, err := os.Stat(binary); err != nil {
		return jsonPath, nil
	}
	if err := compileRuleSet(binary, jsonPath, srsPath); err != nil {
		_ = os.Remove(jsonPath)
		return "", err
	}
	_ = os.Remove(jsonPath)
	return srsPath, nil
}

func compileLocalRuleSetFromLogic(state *appState, id string, logic map[string]any) (string, error) {
	rules := sliceValue(logic["rules"])
	if logic["type"] == "logical" {
		rules = []any{logic}
	}
	if len(rules) == 0 {
		return "", errors.New("Rules data is empty")
	}
	dir, srsPath, jsonPath := rulesetPaths(state, id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if err := writeJSONFile(jsonPath, map[string]any{"version": 3, "rules": rules}); err != nil {
		return "", err
	}
	binary := strings.TrimSpace(state.binaryPath)
	if state.testMode && state.testBinaryPlaceholder {
		binary = ""
	}
	if binary == "" {
		return jsonPath, nil
	}
	if _, err := os.Stat(binary); err != nil {
		return jsonPath, nil
	}
	if err := compileRuleSet(binary, jsonPath, srsPath); err != nil {
		_ = os.Remove(jsonPath)
		return "", err
	}
	_ = os.Remove(jsonPath)
	return srsPath, nil
}

func compileRuleSet(binary, source, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	cmd := exec.Command(binary, "rule-set", "compile", "--output", target, source)
	hideCommandWindow(cmd)
	msg, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(target)
		detail := strings.TrimSpace(string(msg))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("SRS compilation failed: %s", detail)
	}
	return nil
}

func decompileRuleSet(binary, path string) (string, error) {
	file, err := os.CreateTemp("", "rover-srs-*.json")
	if err != nil {
		return "", err
	}
	name := file.Name()
	file.Close()
	defer os.Remove(name)
	cmd := exec.Command(binary, "rule-set", "decompile", path, "-o", name)
	hideCommandWindow(cmd)
	if msg, err := cmd.CombinedOutput(); err != nil {
		detail := strings.TrimSpace(string(msg))
		if detail == "" {
			detail = err.Error()
		}
		return "", errors.New(detail)
	}
	body, err := os.ReadFile(name)
	return string(body), err
}

func normalizeYAML(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, item := range v {
			out[k] = normalizeYAML(item)
		}
		return out
	case map[any]any:
		out := map[string]any{}
		for k, item := range v {
			out[fmt.Sprint(k)] = normalizeYAML(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = normalizeYAML(item)
		}
		return out
	default:
		return value
	}
}
