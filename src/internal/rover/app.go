// Package rover is the Go backend behind the TSX views: database access,
// kernel config generation, runtime control, policies and platform services.
package rover

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/store"
)

// Root keeps the session available from the tray when the main window closes.
func Root(cx *core.Scope, tsxRoot func(*core.Scope) core.Node, trayIcon []byte) core.Node {
	// Keep the native window title aligned with the product name rather than the
	// framework default (which otherwise appears as "NSGo" on Windows).
	desktop.SetTitle(cx, "Rover")
	// 进入托盘（或最小化到后台）2.5 秒后手动触发 GC 并归还 Go 堆空闲页；期间
	// 回到前台会取消尚未触发的回收。只使用 Go 运行时原生能力，不调用系统内存 API。
	reclaim := newTrayMemoryReclaimer(trayMemoryReleaseDelay, releaseIdleMemory)
	cx.Cleanup(reclaim.stop)
	cx.Effect(func() {
		background := cx.Env().Lifecycle() == core.LifecycleBackground
		reclaim.setBackground(background)
		if background {
			// The TSX tree is unmounted by the Show below; drop the handler it
			// registered so the old JS runtime can be collected, and stop
			// page-driven backend polling for the hidden UI.
			clearTrayHandler()
			_ = appSetRuntimePage("hidden")
		}
	})
	window := cx.CurrentWindow()
	if window != nil {
		window.OnClosing(cx, func(event *core.WindowClosing) {
			event.Cancel()
			window.Hide()
			// Align with Electron's macOS close handler: the window goes to
			// the tray and the app leaves the Dock, leaving only the tray icon.
			setDockVisible(cx, false)
		})
	}
	createNativeTray(cx, trayIcon)
	// Electron's activate handler restores both the window and the Dock icon
	// when the app is reopened from the Dock or launched a second time.
	desktop.OnReopen(cx, func() { restoreMainWindow(cx, window) })
	// Hide keeps the native window alive but drops the whole TSX subtree while
	// in the tray; restoring mounts a fresh TSX runtime. Page state is not
	// preserved by design.
	return core.Show{
		When: func() bool { return cx.Env().Lifecycle() != core.LifecycleBackground },
		Then: func(scope *core.Scope) core.Node { return tsxRoot(scope) },
		Else: func(*core.Scope) core.Node {
			return core.View{Class: "flex-1", TestID: "tray-blank"}
		},
	}
}

// Main runs the native Rover window with the TSX root built by the main package.
func Main(root func(*core.Scope) core.Node, width, height core.Points) {
	// 界面每秒取一份 JSON 快照，后台每两秒刷新运行态并扫描内核日志。默认的
	// GOGC=100 会让堆涨到活跃对象的两倍才回收，这里压低回收目标并给堆设上限，
	// 避免进程长期占着已经不再需要的内存。
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(512 << 20)

	dbFlag := flag.String("db", "", "数据库 JSON 路径；默认写入本应用自己的配置目录，文件不存在时创建空库")
	singboxFlag := flag.String("singbox", "", "sing-box 可执行文件路径；默认寻找 resources/sing-box.exe")
	probeFlag := flag.Bool("probe-privileged", false, "只读取生产特权接口状态，不执行安装、启停或配置修改")
	flag.Parse()
	if *probeFlag {
		result := map[string]any{"platform": runtime.GOOS, "service": serviceStatus(), "serviceBinary": serviceBinaryPath(), "systemProxy": systemProxyEnabled()}
		for name, endpoint := range map[string]string{"dns": "/dns/status", "singbox": "/singbox/status"} {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			status, err := (serviceClient{}).request(ctx, http.MethodGet, endpoint, nil)
			cancel()
			if err != nil {
				status = map[string]any{"error": err.Error()}
			}
			result[name] = status
		}
		body, _ := json.MarshalIndent(result, "", "  ")
		fmt.Println(string(body))
		return
	}

	path := *dbFlag
	if path == "" {
		var err error
		path, err = store.DemoPath()
		if err != nil {
			log.Fatal(err)
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		log.Fatal(err)
	}
	// 同一份数据目录只允许一个实例：两个进程同时订阅内核并写同一个统计库
	// 会把流量重复记一遍，还会互相覆盖连接账本。托盘常驻时再启动一次很容
	// 易走到这里，拿不到锁就提示用户从托盘打开已有窗口。
	acquired, err := acquireInstanceLock(path)
	if err != nil {
		log.Fatal(err)
	}
	if !acquired {
		notifyAlreadyRunning()
		return
	}
	db, err := store.Open(path, "")
	if err != nil {
		log.Fatal(err)
	}

	active = &appState{db: db, templates: store.LoadTemplates(store.PresetsDir())}
	binary := *singboxFlag
	if binary == "" {
		binary = findSingboxBinary()
	}
	initRuntime(active, binary)
	state := active
	defer shutdownRuntime(state)
	appendAppEvent(state, "info", "App", fmt.Sprintf("冷启动应用 (平台 %s, 数据目录 %s)", runtime.GOOS, filepath.Dir(path)))
	syncBuiltinRulesets(state)
	migrateConfigMode(state)
	// Tauri detects a lightweight-mode kernel left by the previous instance via
	// is_singbox_running (service status, system process, Clash API) before the
	// first UI snapshot; adopt it here so reopening the app shows 运行中 at once.
	syncKernelStatus(state, true)
	// Tauri calls dns::ensure_rover_dns during setup, before the window and
	// before the kernel auto-start. A missing service only logs; it must not
	// block startup. It runs to completion here so a TUN kernel does not come
	// up while 127.0.0.1:5353 is still closed.
	ensureRoverDNS()
	// Tauri starts unless auto-start-proxy is explicitly "false". Older seeds
	// stored "false" by default, so treat a missing value as enabled.
	if state.db.Setting("auto-start-proxy", "") == "" {
		_ = state.db.SetSetting("auto-start-proxy", "true")
	}
	if ok, err := appTakeAutoStart(); err != nil {
		appendAppEvent(state, "error", "Startup", "自动启动检查失败: "+err.Error())
	} else if ok {
		// Tauri takeAutoStart: generateConfig() writes the config and restarts
		// a kernel that is already running (including a lightweight-mode one),
		// then start() only when isRunning() is still false.
		if err := applyKernelConfig(state); err != nil {
			appendAppEvent(state, "error", "Config", "生成启动配置失败: "+err.Error())
		} else if running, runErr := appIsRunning(); runErr == nil && !running {
			if err := appSetRunning(true); err != nil {
				appendAppEvent(state, "error", "Kernel", "自动启动内核失败: "+err.Error())
			}
		}
	}
	var reclaim sync.Once
	nsgo.Run(func(cx *core.Scope) core.Node {
		node := root(cx)
		// Wait until the initial TSX mount is complete. FreeOSMemory already
		// runs a GC; never force another one on subsequent renders or polls.
		// UI one-shot task: skip if the window already went to the tray.
		reclaim.Do(func() {
			time.AfterFunc(3*time.Second, func() {
				debug.FreeOSMemory()
			})
		})
		return node
	}, nsgo.WindowSize(width, height), nsgo.WindowTitleBar(core.TitleBarHidden, 40))
	appendAppEvent(state, "info", "App", "关闭应用")
}

func findSingboxBinary() string {
	name := "sing-box"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return findResource(name)
}

// currentAppVersion resolves the app version dynamically instead of relying on
// a literal in the UI or manifest. Packaged/dev/test builds get it from
// nsgo.yaml through core.App(); plain `go run .` falls back to nsgo.yaml next
// to the working directory or executable.
func currentAppVersion() string {
	if version := strings.TrimSpace(core.App().Version); version != "" {
		return version
	}
	candidates := []string{}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "nsgo.yaml"),
			filepath.Join(wd, "src", "nsgo.yaml"),
		)
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for up := 0; up < 4; up++ {
			candidates = append(candidates, filepath.Join(dir, "nsgo.yaml"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	for _, path := range candidates {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
			if !strings.HasPrefix(line, "version:") {
				continue
			}
			version := strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "version:")), `"'`)
			if version != "" {
				return version
			}
		}
	}
	return ""
}

func readBuildJSON() map[string]any {
	path := findResource("build.json")
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var meta map[string]any
	if json.Unmarshal(raw, &meta) != nil {
		return nil
	}
	return meta
}

// versionInfo is the single source for every version the app exposes: the UI
// snapshot, the build info API and the config backup manifest all read it.
type versionInfo struct {
	AppVersion     string
	SingboxVersion string
	BuildTime      string
	BuildNumber    string
	CommitSha      string
}

func resolvedAppVersion() string {
	if version := currentAppVersion(); version != "" {
		return version
	}
	return "unknown"
}

func currentVersionInfo() versionInfo {
	info := versionInfo{
		AppVersion:     resolvedAppVersion(),
		SingboxVersion: currentSingboxVersion(),
		BuildNumber:    "dev",
	}
	if exe, err := os.Executable(); err == nil {
		if stat, err := os.Stat(exe); err == nil {
			info.BuildTime = stat.ModTime().UTC().Format(time.RFC3339)
		}
	}
	if meta := readBuildJSON(); meta != nil {
		if value := stringValue(meta["buildTime"]); value != "" {
			info.BuildTime = value
		}
		if value := stringValue(meta["buildNumber"]); value != "" {
			info.BuildNumber = value
		}
		if value := stringValue(meta["commitSha"]); value != "" {
			info.CommitSha = value
		}
	}
	return info
}

type singboxVersionCacheEntry struct {
	size    int64
	modTime int64
	version string
}

var (
	singboxVersionMu    sync.Mutex
	singboxVersionCache = map[string]singboxVersionCacheEntry{}
)

// currentSingboxVersion asks the kernel binary for its own version instead of
// reading hardcoded metadata. Results are cached per binary path and file
// identity so UI refreshes do not keep spawning processes.
func currentSingboxVersion() string {
	mu.Lock()
	state := active
	binary := ""
	testPlaceholder := false
	if state != nil {
		binary = strings.TrimSpace(state.binaryPath)
		// Test states point binaryPath at a placeholder file that cannot run.
		testPlaceholder = state.testMode && binary != ""
	}
	mu.Unlock()
	if testPlaceholder {
		return "test"
	}
	if binary == "" {
		binary = findSingboxBinary()
	}
	if binary == "" {
		return "unknown"
	}
	info, err := os.Stat(binary)
	if err != nil || info.IsDir() {
		return "unknown"
	}
	singboxVersionMu.Lock()
	if cached, ok := singboxVersionCache[binary]; ok && cached.size == info.Size() && cached.modTime == info.ModTime().UnixNano() {
		singboxVersionMu.Unlock()
		return cached.version
	}
	singboxVersionMu.Unlock()
	version := probeSingboxVersion(binary)
	if version == "" {
		version = "unknown"
	}
	singboxVersionMu.Lock()
	singboxVersionCache[binary] = singboxVersionCacheEntry{size: info.Size(), modTime: info.ModTime().UnixNano(), version: version}
	singboxVersionMu.Unlock()
	return version
}

func probeSingboxVersion(binary string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "version")
	hideCommandWindow(cmd)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(strings.TrimSpace(strings.TrimSuffix(line, "\r")))
		if len(fields) >= 3 && strings.EqualFold(fields[0], "sing-box") && strings.EqualFold(fields[1], "version") {
			return strings.TrimSpace(fields[2])
		}
	}
	return ""
}

// resourceCandidates lists where name, relative to a resources directory, may
// live: beside the executable or working directory (packaged builds), or up
// the tree under resources/ and resources/.staged/ (source and test runs,
// where heavy assets stay staged until a build).
func resourceCandidates(name string) []string {
	var candidates []string
	add := func(base string) {
		candidates = append(candidates,
			filepath.Join(base, "resources", name),
			filepath.Join(base, "resources", ".staged", name),
		)
	}
	if exe, err := os.Executable(); err == nil {
		base := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(base, "resources", name),
			filepath.Join(base, "..", "Resources", name),
			filepath.Join(base, name),
		)
		for dir, up := base, 0; up < 6; up++ {
			add(dir)
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if wd, err := os.Getwd(); err == nil {
		for dir, up := wd, 0; up < 6; up++ {
			add(dir)
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return append(candidates, filepath.Join("..", "resources", name), filepath.Join("resources", name))
}

func findResource(name string) string {
	for _, candidate := range resourceCandidates(name) {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			absolute, err := filepath.Abs(candidate)
			if err == nil {
				return absolute
			}
			return candidate
		}
	}
	return ""
}

func findResourceDir(name string) string {
	for _, candidate := range resourceCandidates(name) {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			absolute, err := filepath.Abs(candidate)
			if err == nil {
				return absolute
			}
			return candidate
		}
	}
	return ""
}

// syncBuiltinRulesets mirrors Tauri paths::sync_builtin_rulesets_to_user_data:
// built-in .srs files are copied to the user ruleset directory when stale.
func syncBuiltinRulesets(state *appState) {
	if state == nil || state.db == nil {
		return
	}
	source := findResourceDir("rulesets")
	if source == "" {
		return
	}
	target := filepath.Join(state.db.DataDir(), "rulesets")
	var copyDir func(src, dst string)
	copyDir = func(src, dst string) {
		entries, err := os.ReadDir(src)
		if err != nil {
			return
		}
		for _, entry := range entries {
			from := filepath.Join(src, entry.Name())
			to := filepath.Join(dst, entry.Name())
			if entry.IsDir() {
				_ = os.MkdirAll(to, 0700)
				copyDir(from, to)
				continue
			}
			if !strings.EqualFold(filepath.Ext(entry.Name()), ".srs") {
				continue
			}
			sourceInfo, err := os.Stat(from)
			if err != nil {
				continue
			}
			targetInfo, targetErr := os.Stat(to)
			stale := targetErr != nil || sourceInfo.Size() != targetInfo.Size() || sourceInfo.ModTime().After(targetInfo.ModTime())
			if !stale {
				continue
			}
			body, err := os.ReadFile(from)
			if err != nil {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
				continue
			}
			_ = os.WriteFile(to, body, 0600)
		}
	}
	_ = os.MkdirAll(target, 0700)
	copyDir(source, target)
}
