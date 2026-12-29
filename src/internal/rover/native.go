package rover

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	yaml "go.yaml.in/yaml/v3"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/stats"
	"roverlab.dev/rover/nsgo-tsx-rover/internal/store"
)

// active is the database the TSX view talks to. main sets it before nsgo.Run;
// Go tests set it before nsgotest.Start. Every handler runs under mu.
var (
	mu     sync.Mutex
	active *appState
)

type appState struct {
	db                    *store.Store
	templates             []store.Template
	running               bool
	startedAt             int64
	binaryPath            string
	configPath            string
	logPath               string
	process               *exec.Cmd
	processDone           chan struct{}
	kernelMu              sync.Mutex
	lastPID               int
	runtime               *runtimeData
	runtimeCtx            context.Context
	runtimeCancel         context.CancelFunc
	statsDB               *stats.Store // 持久化的流量统计库：采集侧写入，统计页只读
	statsErrAt            time.Time
	statsErrMsg           string
	testMode              bool
	testLiveDetails       bool // opt-in local fixture, never enable real system actions
	testServiceInstalled  bool
	testServiceRunning    bool
	testDNSRunning        bool
	testSystemProxy       bool
	testTunMode           bool
	testDownloadDelay     time.Duration
	testNetworkCheckCount int
	testStats             string // 统计页固定数据，TSX 测试注入
	autoStartClaimed      bool
	logLineSnapshot       int
	openedPath            string
	trayRevision          int
	configEvents          []string
	ipLookupURL           string
	lastProfileUpdate     map[string]int64
	lastProviderUpdate    map[string]int64
	configMu              sync.Mutex
	configQueueMu         sync.Mutex
	configQueued          bool
	configRunning         bool
	kernelProbeAt         time.Time
	skipServiceProbe      bool
	// lastPage remembers the shell's current navigation page across tray
	// unmount/remount. It is in-memory only and guarded by mu.
	lastPage string
	// testBinaryPlaceholder marks binaryPath as the config.json placeholder
	// installed by resetTestState so test-mode kernel checks pass without
	// pretending the file is a runnable sing-box binary for rule-set work.
	testBinaryPlaceholder bool
}

// policyView is one policy plus the labels the page shows. TSX renders it
// as-is, so no rule formatting has to be repeated in TypeScript.
type policyView struct {
	ID                string   `json:"id"`
	Type              string   `json:"type"`
	Name              string   `json:"name"`
	Enabled           bool     `json:"enabled"`
	Order             int      `json:"order"`
	Outbound          string   `json:"outbound"`
	OutboundValue     string   `json:"outboundValue"`
	OutboundLabel     string   `json:"outboundLabel"`
	Subtitle          string   `json:"subtitle"`
	RuleCount         int      `json:"ruleCount"`
	RuleSets          []string `json:"ruleSets"`
	RuleSetText       string   `json:"ruleSetText"`
	LogicalText       string   `json:"logicalText"`
	LogicalEditorText string   `json:"logicalEditorText"`
	RawText           string   `json:"rawText"`
	CreatedText       string   `json:"createdText"`
	UpdatedText       string   `json:"updatedText"`
	IsRaw             bool     `json:"isRaw"`
}

type snapshotView struct {
	Policies      []policyView `json:"policies"`
	FinalOutbound string       `json:"finalOutbound"`
	FinalLabel    string       `json:"finalLabel"`
	SourceNote    string       `json:"sourceNote"`
	Path          string       `json:"path"`
	Total         int          `json:"total"`
	Enabled       int          `json:"enabled"`
	Disabled      int          `json:"disabled"`
	Groups        []string     `json:"groups"`
}

type templateView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	PolicyCount int    `json:"policyCount"`
}

type saveInput struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Outbound string `json:"outbound"`
	Rules    string `json:"rules"`
	Logical  string `json:"logical"`
	Raw      string `json:"raw"`
}

// snapshot returns the whole page state as JSON.
func snapshot() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("策略数据库尚未打开")
	}
	snap := active.db.Snapshot()
	groups := []string{}
	if parsed, err := parseKernelGroups(active.db.Setting("global-group-rules", defaultGroupRules)); err == nil {
		for _, group := range parsed {
			groups = append(groups, group.name)
		}
	}
	final := snap.FinalOutbound
	if stored := active.db.Setting("policy-final-outbound", ""); slices.Contains(groups, stored) {
		final = stored
	}
	view := snapshotView{
		Groups:        groups,
		Policies:      make([]policyView, 0, len(snap.Policies)),
		FinalOutbound: final,
		FinalLabel:    store.OutboundLabel(final, false),
		SourceNote:    snap.SourceNote,
		Path:          snap.Path,
		Total:         len(snap.Policies),
	}
	for _, p := range snap.Policies {
		if p.Enabled {
			view.Enabled++
		} else {
			view.Disabled++
		}
		outbound := p.OutboundValue()
		ruleSets := p.RuleSets()
		if ruleSets == nil {
			ruleSets = []string{}
		}
		view.Policies = append(view.Policies, policyView{
			ID:                p.ID,
			Type:              p.Type,
			Name:              p.Name,
			Enabled:           p.Enabled,
			Order:             p.Order,
			Outbound:          p.Outbound,
			OutboundValue:     outbound,
			OutboundLabel:     store.OutboundLabel(outbound, false),
			Subtitle:          p.Subtitle(),
			RuleCount:         p.RuleCount(),
			RuleSets:          ruleSets,
			RuleSetText:       p.RuleSetText(active.db.ProviderName),
			LogicalText:       p.LogicalText(),
			LogicalEditorText: p.LogicalEditorText(),
			RawText:           p.RawText(),
			CreatedText:       p.CreatedText(),
			UpdatedText:       p.UpdatedText(),
			IsRaw:             p.IsRaw(),
		})
	}
	body, err := json.Marshal(view)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// templateList returns the preset templates found beside the app as JSON.
func templateList() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil {
		return "[]", nil
	}
	out := make([]templateView, 0, len(active.templates))
	for _, t := range active.templates {
		out = append(out, templateView{Name: t.Name, Description: t.Description, PolicyCount: t.PolicyCount})
	}
	body, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// savePolicy creates a policy when input.ID is empty, else updates it.
func savePolicy(inputJSON string) error {
	var input saveInput
	if err := json.Unmarshal([]byte(inputJSON), &input); err != nil {
		return errors.New("策略数据格式错误")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("策略数据库尚未打开")
	}
	_, err := active.db.Save(input.ID, store.Form{
		Kind:        input.Kind,
		Name:        input.Name,
		Outbound:    input.Outbound,
		RuleSets:    store.SplitLines(input.Rules),
		LogicalJSON: input.Logical,
		RawJSON:     input.Raw,
	})
	if err == nil {
		requestConfigRefresh(active)
	}
	return err
}

func togglePolicy(id string) error {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("策略数据库尚未打开")
	}
	_, err := active.db.Toggle(id)
	if err == nil {
		requestConfigRefresh(active)
	}
	return err
}

func setPoliciesEnabled(idsJSON string, enabled bool) error {
	ids, err := decodeIDs(idsJSON)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("策略数据库尚未打开")
	}
	err = active.db.SetEnabled(ids, enabled)
	if err == nil {
		requestConfigRefresh(active)
	}
	return err
}

func removePolicies(idsJSON string) error {
	ids, err := decodeIDs(idsJSON)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("策略数据库尚未打开")
	}
	err = active.db.Delete(ids)
	if err == nil {
		requestConfigRefresh(active)
	}
	return err
}

// movePolicy places id at index in the visible order, as the React page does.
func movePolicy(id, visibleJSON string, index int) error {
	visible, err := decodeIDs(visibleJSON)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("策略数据库尚未打开")
	}
	err = active.db.Move(id, visible, index)
	if err == nil {
		requestConfigRefresh(active)
	}
	return err
}

func setFinalOutbound(value string) error {
	switch value {
	case store.FinalDirect, store.FinalBlock, store.FinalSelector:
	default:
		return errors.New("无效的策略最终出口值")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("策略数据库尚未打开")
	}
	err := active.db.SetFinalOutbound(value)
	if err == nil {
		requestConfigRefresh(active)
	}
	return err
}

type templateImportResult struct {
	Success          bool    `json:"success"`
	Message          string  `json:"message"`
	Policies         int     `json:"policies"`
	AddedCount       int     `json:"addedCount"`
	Added            int     `json:"added"`
	Updated          int     `json:"updated"`
	DNSSet           bool    `json:"dnsSet"`
	FinalOutboundSet bool    `json:"finalOutboundSet"`
	FinalOutbound    *string `json:"finalOutbound"`
	TunSet           bool    `json:"tunSet"`
	TunNeedsAdmin    bool    `json:"tunNeedsAdmin"`
	TunValue         *bool   `json:"tunValue"`
	Preset           struct {
		Added   int `json:"added"`
		Updated int `json:"updated"`
	} `json:"presetResult"`
}

// applyTemplate replaces every policy with the named preset. Rule-set tags
// referenced by the imported policies are upserted from the built-in preset
// catalog, matching Tauri's addRuleProvidersFromPreset step. The returned
// JSON reports the policy count plus how many rule sets were added or refreshed.
func applyTemplate(name string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("策略数据库尚未打开")
	}
	for _, t := range active.templates {
		if t.Name == name || t.Path == name || filepath.Base(t.Path) == name {
			if t.Path != "" {
				if raw, readErr := os.ReadFile(t.Path); readErr != nil {
					return "", errors.New("模板文件不存在")
				} else {
					var doc map[string]json.RawMessage
					if json.Unmarshal(raw, &doc) != nil {
						return "", errors.New("模板文件格式错误")
					}
					hasData := false
					count := func(key string) int {
						var list []any
						if json.Unmarshal(doc[key], &list) == nil {
							return len(list)
						}
						return 0
					}
					settingsLen := 0
					if blob, ok := doc["settings"]; ok {
						var settings map[string]json.RawMessage
						if json.Unmarshal(blob, &settings) == nil {
							settingsLen = len(settings)
						}
					}
					hasData = count("policies") > 0 || count("dnsServers") > 0 || count("dnsPolicies") > 0 || settingsLen > 0
					if !hasData {
						body, _ := json.Marshal(map[string]any{"success": false, "message": "该模板没有可导入的策略或 DNS 配置", "addedCount": 0, "policies": 0})
						return string(body), nil
					}
				}
			}
			imported, err := active.db.ApplyTemplate(t)
			if err != nil {
				return "", err
			}
			added, updated, err := importPresetProvidersLocked(active.db, referencedRuleSetIDs(active.db))
			if err != nil {
				return "", err
			}
			tunValue := imported.TunValue
			finalOutbound := imported.FinalOutbound
			var finalOutboundPtr *string
			if imported.FinalOutboundSet {
				finalOutboundPtr = &finalOutbound
			}
			result := templateImportResult{
				Success: true, Message: "模板导入成功",
				Policies: imported.Policies, AddedCount: imported.Policies,
				Added: added, Updated: updated,
				DNSSet:           imported.DNSServers || imported.DNSPolicies,
				FinalOutboundSet: imported.FinalOutboundSet, FinalOutbound: finalOutboundPtr,
				TunSet: imported.TunSet, TunNeedsAdmin: imported.TunSet && imported.TunValue && !serviceInstalledFor(active),
			}
			if imported.TunSet {
				result.TunValue = &tunValue
			}
			result.Preset.Added = added
			result.Preset.Updated = updated
			// Tauri syncs DNS after a template import (dns:syncState). The
			// database lock is still held here, so the service call runs after
			// the result is returned.
			defer func() { go func() { _ = appSyncDNS() }() }()
			requestConfigRefresh(active)
			body, err := json.Marshal(result)
			if err != nil {
				return "", err
			}
			return string(body), nil
		}
	}
	return "", errors.New("没有可导入的模板")
}

// appImportPresetProviders upserts the named preset rule sets into the
// private rule-provider list. Unknown ids are skipped. The result reports
// how many were added and how many already existed and were refreshed.
func appImportPresetProviders(idsJSON string) (string, error) {
	var ids []string
	if err := json.Unmarshal([]byte(idsJSON), &ids); err != nil {
		return "", errors.New("规则集列表格式错误")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	added, updated, err := importPresetProvidersLocked(active.db, ids)
	if err != nil {
		return "", err
	}
	if added > 0 || updated > 0 {
		clearSchedulerTimersLocked(active)
		requestConfigRefresh(active)
	}
	body, err := json.Marshal(map[string]int{"added": added, "updated": updated})
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func referencedRuleSetIDs(db *store.Store) []string {
	seen := map[string]bool{}
	var ids []string
	for _, policy := range db.Snapshot().Policies {
		for _, tag := range policyRuleSets(policy) {
			id := presetIDFromTag(tag)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func presetIDFromTag(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" || !strings.Contains(tag, ":") {
		return ""
	}
	return tag
}

func importPresetProvidersLocked(db *store.Store, ids []string) (int, int, error) {
	if len(ids) == 0 {
		return 0, 0, nil
	}
	catalog := map[string]map[string]any{}
	for _, item := range presetRuleSetItems() {
		id := stringValue(item["id"])
		if id != "" {
			catalog[id] = item
		}
	}
	wanted := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if item := catalog[id]; item != nil {
			wanted = append(wanted, item)
		}
	}
	return db.UpsertPresetProviders(wanted)
}

type appSnapshotView struct {
	Running         bool              `json:"running"`
	Port            string            `json:"port"`
	Mode            string            `json:"mode"`
	Profiles        int               `json:"profiles"`
	Policies        int               `json:"policies"`
	DNSPolicies     int               `json:"dnsPolicies"`
	Providers       int               `json:"providers"`
	ProfileItems    []map[string]any  `json:"profileItems"`
	DNSItems        []map[string]any  `json:"dnsItems"`
	DNSServerItems  []map[string]any  `json:"dnsServerItems"`
	ProviderItems   []map[string]any  `json:"providerItems"`
	ProxyItems      []map[string]any  `json:"proxyItems"`
	LogItems        []map[string]any  `json:"logItems"`
	ConnectionItems []map[string]any  `json:"connectionItems"`
	CurrentTraffic  trafficPoint      `json:"currentTraffic"`
	TotalTraffic    trafficPoint      `json:"totalTraffic"`
	TodayTraffic    trafficPoint      `json:"todayTraffic"`
	TrafficHistory  []trafficPoint    `json:"trafficHistory"`
	RuntimeError    string            `json:"runtimeError"`
	PID             int               `json:"pid"`
	StartedAt       int64             `json:"startedAt"`
	ConfigPath      string            `json:"configPath"`
	AppVersion      string            `json:"appVersion"`
	Service         map[string]any    `json:"service"`
	SystemProxy     bool              `json:"systemProxy"`
	TunMode         bool              `json:"tunMode"`
	Settings        map[string]string `json:"settings"`
	TestMode        bool              `json:"testMode"`
	Groups          []string          `json:"groups"`
}

func recordsByOrder(records []map[string]any) []map[string]any {
	out := make([]map[string]any, len(records))
	copy(out, records)
	slices.SortStableFunc(out, func(a, b map[string]any) int {
		ao, bo := portNumber(a["order"]), portNumber(b["order"])
		if ao < bo {
			return -1
		}
		if ao > bo {
			return 1
		}
		return 0
	})
	return out
}

func appSnapshot() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	settings := active.db.AllSettings()
	if strings.TrimSpace(settings["global-group-rules"]) == "" {
		settings["global-group-rules"] = defaultGroupRules
	}
	proxyItems := []map[string]any{}
	connectionItems := []map[string]any{}
	logItems := []map[string]any{}
	var currentTraffic trafficPoint
	trafficHistory := []trafficPoint{}
	var runtimeError string
	if active.runtime != nil {
		proxyItems, connectionItems, logItems, runtimeError = active.runtime.snapshot()
		currentTraffic, trafficHistory = active.runtime.trafficSnapshot()
	}
	totalTraffic, todayTraffic := statsTrafficTotals(active)
	service, proxyEnabled, tunEnabled := serviceSnapshotLocked()
	groups := []string{}
	if parsed, err := parseKernelGroups(settingsOr(settings, "global-group-rules", defaultGroupRules)); err == nil {
		for _, group := range parsed {
			groups = append(groups, group.name)
		}
	}
	// 每个集合只反序列化一次：界面每秒取一次快照，重复解码同一份 blob 会让堆
	// 里的临时对象翻倍。
	profileItems := active.db.Records("profiles")
	dnsPolicyItems := active.db.Records("dnsPolicies")
	dnsServerItems := active.db.Records("dnsServers")
	body, err := json.Marshal(appSnapshotView{
		Running:         active.running,
		Port:            settingsOr(settings, "mixed-port", "7890"),
		Mode:            settingsOr(settings, "dashboard-mode", "rule"),
		Profiles:        countRecords(profileItems),
		Policies:        active.db.PolicyCount(),
		DNSPolicies:     countRecords(dnsPolicyItems),
		Providers:       active.db.ProviderCount(),
		ProfileItems:    profileItems,
		DNSItems:        recordsByOrder(dnsPolicyItems),
		DNSServerItems:  dnsServerItems,
		ProviderItems:   active.db.ProviderRecords(),
		ProxyItems:      proxyItems,
		LogItems:        logItems,
		ConnectionItems: connectionItems,
		CurrentTraffic:  currentTraffic,
		TotalTraffic:    totalTraffic,
		TodayTraffic:    todayTraffic,
		TrafficHistory:  trafficHistory,
		RuntimeError:    runtimeError,
		PID:             active.lastPID,
		StartedAt:       active.startedAt,
		ConfigPath:      active.configPath,
		AppVersion:      resolvedAppVersion(),
		Service:         service,
		SystemProxy:     proxyEnabled,
		TunMode:         tunEnabled,
		Settings:        settings,
		TestMode:        active.testMode,
		Groups:          groups,
	})
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func serviceSnapshotLocked() (map[string]any, bool, bool) {
	if active.testMode {
		return map[string]any{
			"platform": runtime.GOOS, "supported": true, "available": true,
			"socketAvailable": active.testServiceRunning, "binaryInstalled": active.testServiceInstalled,
			"serviceLoaded": active.testServiceInstalled, "installed": active.testServiceInstalled,
			"running": active.testServiceRunning, "dnsRunning": active.testDNSRunning,
			"singboxRunning": active.testServiceRunning && active.running, "singboxStartTime": active.startedAt,
		}, active.testSystemProxy, active.testTunMode
	}
	service := map[string]any{}
	if r := active.runtime; r != nil {
		r.refreshServiceAsync()
		r.mu.RLock()
		service = r.service
		r.mu.RUnlock()
	}
	return service, systemProxyEnabled(), active.db.Setting("dashboard-tun-mode", "false") == "true"
}

// Only collect fields consumed by the active view. Keep the original full
// snapshot bindings for callers that explicitly need multiple collections.
func pageSnapshot(page string) (string, error) {
	mu.Lock()
	view, err := pageViewLocked(page)
	mu.Unlock()
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(view)
	return string(body), err
}

func pageViewLocked(page string) (map[string]any, error) {
	if active == nil || active.db == nil {
		return nil, errors.New("数据库尚未打开")
	}
	db, r := active.db, active.runtime
	view := map[string]any{"running": active.running, "testMode": active.testMode, "port": db.Setting("mixed-port", "7890")}
	switch page {
	case "dashboard", "settings":
		if page == "dashboard" && active.testLiveDetails {
			view["testMode"] = false
		}
		view["service"], view["systemProxy"], view["tunMode"] = serviceSnapshotLocked()
		if page == "settings" {
			view["appVersion"] = resolvedAppVersion()
			break
		}
		view["profiles"], view["policies"] = db.ProfileCount(), db.PolicyCount()
		view["mode"] = db.Setting("dashboard-mode", "rule")
		var current trafficPoint
		history := []trafficPoint{}
		var message string
		if r != nil {
			current, history = r.trafficSnapshot()
			r.mu.RLock()
			message = r.lastError
			r.mu.RUnlock()
		}
		view["currentTraffic"], view["trafficHistory"], view["runtimeError"] = current, history, message
		view["totalTraffic"], view["todayTraffic"] = statsTrafficTotals(active)
	case "logs", "connections", "proxies":
		if active.testLiveDetails {
			view["testMode"] = false // exercise actual UI polling against the fixture
		}
		var proxies, connections, logs []map[string]any
		if r != nil {
			proxies, connections, logs, _ = r.snapshot()
		}
		switch page {
		case "logs":
			view["logItems"] = recordsOrEmpty(logs)
		case "connections":
			view["connectionItems"] = recordsOrEmpty(connections)
		case "proxies":
			view["proxyItems"] = recordsOrEmpty(proxies)
		}
	case "profiles":
		view["profileItems"] = db.Records("profiles")
	case "stats": // 统计页通过 statsSnapshot 绑定自行取数。
	case "dns":
		view["dnsItems"], view["dnsServerItems"] = recordsByOrder(db.Records("dnsPolicies")), db.Records("dnsServers")
	case "providers":
		view["providerItems"] = db.ProviderRecords()
	case "policies": // The policy editor loads its own records.
	default:
		return nil, fmt.Errorf("未知页面: %s", page)
	}
	return view, nil
}

func pageSnapshotAsync(_ context.Context, page string) (string, error) {
	return pageSnapshot(page)
}

// Wait off the UI thread. The timeout also refreshes non-streamed dashboard
// fields when the kernel is stopped. Never hold either lock while waiting.
func nextLiveSnapshot(ctx context.Context, page string) (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.runtime == nil {
		return "", context.Canceled
	}
	r := state.runtime
	r.mu.RLock()
	current, scope, updates := r.activePage, r.pageCtx, r.updates
	r.mu.RUnlock()
	if current != page || scope == nil {
		return "", context.Canceled
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-scope.Done():
		return "", scope.Err()
	case <-updates:
	case <-time.After(time.Second):
	}
	return pageSnapshot(page)
}

func settingsOr(settings map[string]string, key, fallback string) string {
	if value := settings[key]; value != "" {
		return value
	}
	return fallback
}

func countRecords(records []map[string]any) int { return len(records) }

// appNetworkCheckAsync 在独立 goroutine 上访问公网探测接口（leading ctx ->
// Promise），出口检测期间界面保持可交互。
func appNetworkCheckAsync(ctx context.Context, proxy bool) (string, error) {
	mu.Lock()
	state := active
	testMode := state != nil && state.testMode
	if testMode {
		state.testNetworkCheckCount++
	}
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	if testMode {
		if proxy {
			return `{"ip":"198.51.100.8","country":"Proxy","countryCode":"PX"}`, nil
		}
		return `{"ip":"203.0.113.8","country":"Direct","countryCode":"DC"}`, nil
	}
	body, err := fetchPublicIPCtx(ctx, proxy)
	if err != nil {
		return "null", nil
	}
	return body, nil
}
func appNetworkInterfaces() ([]map[string]any, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	type entry struct {
		address string
		family  string
	}
	byName := map[string]entry{}
	for _, item := range interfaces {
		addrs, err := item.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip := ipNet.IP
			if ip.IsLoopback() {
				continue
			}
			family := "IPv6"
			if ip.To4() != nil {
				family = "IPv4"
				ip = ip.To4()
			}
			existing, ok := byName[item.Name]
			if !ok || (existing.family == "IPv6" && family == "IPv4") {
				byName[item.Name] = entry{address: ip.String(), family: family}
			}
		}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, name := range names {
		out = append(out, map[string]any{"name": name, "address": byName[name].address, "family": byName[name].family})
	}
	return out, nil
}
func stripBOM(text string) string {
	return strings.TrimPrefix(text, "\ufeff")
}

// validateProfileContent mirrors rover-core subscription::validate_profile_content.
func validateProfileContent(content string) (string, error) {
	text := strings.TrimSpace(content)
	if text == "" {
		return "", errors.New("配置文件内容为空")
	}
	lower := strings.ToLower(text)
	if strings.HasPrefix(text, "<") || strings.HasPrefix(text, "<!") || strings.HasPrefix(lower, "<?xml") {
		return "", errors.New("文件类型错误：疑似 HTML/XML，非配置文件")
	}
	var raw any
	if err := yaml.Unmarshal([]byte(text), &raw); err != nil {
		return "", fmt.Errorf("配置文件解析失败，非有效的 YAML/JSON 格式: %v", err)
	}
	normalized := normalizeYAML(raw)
	parsed, ok := normalized.(map[string]any)
	if !ok {
		return "", errors.New("配置文件解析结果无效")
	}
	present := func(key string) bool {
		values, ok := parsed[key].([]any)
		return ok && len(values) > 0
	}
	if !present("proxies") && !present("outbounds") {
		return "", errors.New("配置文件必须包含 proxies（Clash）或 outbounds（Sing-box）")
	}
	return text, nil
}

// parseSubscriptionUserinfo mirrors rover-core subscription::userinfo.
func parseSubscriptionUserinfo(raw string) map[string]any {
	if raw == "" {
		return nil
	}
	values := map[string]int64{}
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		eq := strings.Index(part, "=")
		if eq < 0 {
			return nil
		}
		key := strings.ToLower(strings.TrimSpace(part[:eq]))
		value := strings.TrimSpace(part[eq+1:])
		if key == "" {
			continue
		}
		if number, err := strconv.ParseInt(value, 10, 64); err == nil {
			values[key] = number
		} else if key == "expire" && value == "" {
			values[key] = 0
		}
	}
	for _, key := range []string{"upload", "download", "total"} {
		if _, ok := values[key]; !ok {
			return nil
		}
	}
	expire := values["expire"]
	return map[string]any{"upload": values["upload"], "download": values["download"], "total": values["total"], "expire": expire}
}

func profileNameTaken(db *store.Store, name string, excludeID string) bool {
	for _, record := range db.Records("profiles") {
		if excludeID != "" && stringValue(record["id"]) == excludeID {
			continue
		}
		if strings.TrimSpace(stringValue(record["name"])) == name {
			return true
		}
	}
	return false
}

func uniqueProfileName(db *store.Store, base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "订阅"
	}
	if !profileNameTaken(db, base, "") {
		return base
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s (%d)", base, n)
		if !profileNameTaken(db, candidate, "") {
			return candidate
		}
	}
}

func nowISO() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

func relativeProfilePath(db *store.Store, path string) string {
	if path == "" {
		return ""
	}
	dir := db.DataDir()
	rel, err := filepath.Rel(dir, path)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return path
	}
	return filepath.ToSlash(rel)
}

func appImportLocalProfile(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		var err error
		path, err = chooseFile("open")
		if err != nil {
			return err
		}
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content, err := validateProfileContent(stripBOM(string(body)))
	if err != nil {
		return err
	}
	mu.Lock()
	state := active
	if state == nil || state.db == nil {
		mu.Unlock()
		return errors.New("数据库尚未打开")
	}
	fail := func(err error) error {
		mu.Unlock()
		appendAppEvent(state, "error", "Profile", "导入本地配置失败 ("+filepath.Base(path)+"): "+err.Error())
		return err
	}
	id := state.db.NewID()
	filePath := filepath.Join(state.db.DataDir(), "profiles", "profile_"+id)
	if err := os.MkdirAll(filepath.Dir(filePath), 0700); err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filePath, []byte(content), 0600); err != nil {
		return fail(err)
	}
	name := uniqueProfileName(state.db, filepath.Base(path))
	record := map[string]any{
		"id":          id,
		"name":        name,
		"type":        "local",
		"path":        relativeProfilePath(state.db, filePath),
		"last_update": nowISO(),
	}
	records := append(state.db.Records("profiles"), record)
	if err := state.db.SetProfiles(records); err != nil {
		return fail(err)
	}
	mu.Unlock()
	requestConfigRefresh(state)
	appendAppEvent(state, "info", "Profile", "导入本地配置: "+name)
	return nil
}

// decodeDialogPath decodes the path returned by a Windows file dialog. The
// dialog writes it as UTF-8 base64 because PowerShell encodes redirected
// stdout with the console code page, which garbles Chinese paths. The raw
// fallback keeps plain output readable.
func decodeDialogPath(out []byte) string {
	text := strings.TrimSpace(string(out))
	if text == "" {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return text
	}
	return strings.TrimSpace(strings.TrimPrefix(string(decoded), "\ufeff"))
}

// chooseFile opens the platform's native file picker for operations that need
// a real filesystem path. TSX calls it through the ctx-leading async binding so
// the modal picker runs on its own goroutine and never freezes the UI thread.
func chooseFile(mode string) (string, error) {
	switch runtime.GOOS {
	case "windows":
		command := "$ErrorActionPreference='Stop'; Add-Type -AssemblyName System.Windows.Forms; $d=New-Object System.Windows.Forms.OpenFileDialog; $d.Filter='Rover 配置 (*.json;*.yaml;*.yml;*.zip)|*.json;*.yaml;*.yml;*.zip|所有文件 (*.*)|*.*'; $d.Multiselect=$false; if($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK){[Console]::Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($d.FileName)))}"
		if mode == "save" {
			command = "$ErrorActionPreference='Stop'; Add-Type -AssemblyName System.Windows.Forms; $d=New-Object System.Windows.Forms.SaveFileDialog; $d.Filter='Rover 配置 (*.json;*.zip)|*.json;*.zip|所有文件 (*.*)|*.*'; if($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK){[Console]::Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($d.FileName)))}"
		}
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command", command)
		hideCommandWindow(cmd)
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("打开系统文件选择器失败：%w", err)
		}
		path := decodeDialogPath(out)
		if path == "" {
			return "", errors.New("已取消文件选择")
		}
		return path, nil
	case "darwin":
		if mode == "save" {
			out, err := exec.Command("osascript", "-e", `POSIX path of (choose file name with prompt "保存 Rover 配置")`).Output()
			if err != nil {
				return "", errors.New("已取消文件选择")
			}
			return strings.TrimSpace(string(out)), nil
		}
		out, err := exec.Command("osascript", "-e", `POSIX path of (choose file with prompt "选择 Rover 配置")`).Output()
		if err != nil {
			return "", errors.New("已取消文件选择")
		}
		return strings.TrimSpace(string(out)), nil
	default:
		out, err := exec.Command("zenity", "--file-selection", "--title=选择 Rover 配置").Output()
		if err != nil {
			return "", errors.New("已取消文件选择")
		}
		return strings.TrimSpace(string(out)), nil
	}
}

// chooseBackupFile mirrors Tauri's config export/import dialog: zip-only filter,
// default filename rover-config-YYYY-MM-DD.zip on export, and an empty path
// (no error) when the user cancels.
func chooseBackupFile(save bool) (string, error) {
	defaultName := "rover-config-" + time.Now().Format("2006-01-02") + ".zip"
	switch runtime.GOOS {
	case "windows":
		var command string
		if save {
			command = fmt.Sprintf("$ErrorActionPreference='Stop'; Add-Type -AssemblyName System.Windows.Forms; $d=New-Object System.Windows.Forms.SaveFileDialog; $d.Title='导出 Rover 配置'; $d.Filter='Rover 配置备份 (*.zip)|*.zip'; $d.DefaultExt='zip'; $d.AddExtension=$true; $d.FileName='%s'; if($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK){[Console]::Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($d.FileName)))}", defaultName)
		} else {
			command = "$ErrorActionPreference='Stop'; Add-Type -AssemblyName System.Windows.Forms; $d=New-Object System.Windows.Forms.OpenFileDialog; $d.Title='导入 Rover 配置'; $d.Filter='Rover 配置备份 (*.zip)|*.zip'; $d.Multiselect=$false; if($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK){[Console]::Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($d.FileName)))}"
		}
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command", command)
		hideCommandWindow(cmd)
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("打开系统文件选择器失败：%w", err)
		}
		return decodeDialogPath(out), nil
	case "darwin":
		var script string
		if save {
			script = fmt.Sprintf(`POSIX path of (choose file name with prompt "导出 Rover 配置" default name "%s")`, defaultName)
		} else {
			script = `POSIX path of (choose file with prompt "选择 Rover 配置备份" of type {"zip"})`
		}
		out, err := exec.Command("osascript", "-e", script).Output()
		if err != nil {
			// AppleScript reports user cancellation as an error; Tauri treats it as a no-op.
			return "", nil
		}
		return strings.TrimSpace(string(out)), nil
	default:
		args := []string{"--file-selection", "--file-filter=Rover 配置备份 (*.zip) | *.zip"}
		if save {
			args = append(args, "--save", "--confirm-overwrite", "--title=导出 Rover 配置")
			if home, err := os.UserHomeDir(); err == nil {
				args = append(args, "--filename="+filepath.Join(home, defaultName))
			}
		} else {
			args = append(args, "--title=选择 Rover 配置备份")
		}
		out, err := exec.Command("zenity", args...).Output()
		if err != nil {
			return "", nil
		}
		return strings.TrimSpace(string(out)), nil
	}
}

func appProfileNodes(id string) ([]map[string]any, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return nil, errors.New("数据库尚未打开")
	}
	for _, item := range state.db.Records("profiles") {
		if stringValue(item["id"]) != id {
			continue
		}
		path := appDataPath(state.db, stringValue(item["path"]))
		if path == "" {
			path = filepath.Join(state.db.DataDir(), "profiles", "profile_"+id)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return []map[string]any{}, nil
		}
		return parseProxyNodes(string(body)), nil
	}
	return []map[string]any{}, nil
}

func subClashType(kind string) (string, bool) {
	switch strings.ToLower(kind) {
	case "ss":
		return "shadowsocks", true
	case "vmess":
		return "vmess", true
	case "vless":
		return "vless", true
	case "trojan":
		return "trojan", true
	case "hysteria":
		return "hysteria", true
	case "hysteria2":
		return "hysteria2", true
	case "tuic":
		return "tuic", true
	case "anytls":
		return "anytls", true
	case "http":
		return "http", true
	case "socks5":
		return "socks", true
	case "ssh":
		return "ssh", true
	case "wireguard":
		return "wireguard", true
	case "mieru":
		return "mieru", true
	}
	return "", false
}

// parseProxyNodes mirrors rover-core subscription::proxy_nodes.
func parseProxyNodes(content string) []map[string]any {
	content = strings.TrimPrefix(content, "\ufeff")
	var parsed map[string]any
	if strings.HasPrefix(strings.TrimSpace(content), "{") {
		if json.Unmarshal([]byte(content), &parsed) != nil {
			return []map[string]any{}
		}
	} else {
		var err error
		parsed, err = decodeYAMLMap(content)
		if err != nil {
			return []map[string]any{}
		}
	}
	if parsed == nil {
		return []map[string]any{}
	}
	out := []map[string]any{}
	if proxies, ok := parsed["proxies"].([]any); ok {
		for _, item := range proxies {
			proxy := mapValue(item)
			if proxy == nil {
				continue
			}
			name := stringValue(proxy["name"])
			if name == "" {
				continue
			}
			kind, ok := subClashType(stringValue(proxy["type"]))
			if !ok {
				continue
			}
			out = append(out, map[string]any{"name": name, "type": kind})
		}
		return out
	}
	if outbounds, ok := parsed["outbounds"].([]any); ok {
		for _, item := range outbounds {
			outbound := mapValue(item)
			if outbound == nil {
				continue
			}
			tag := stringValue(outbound["tag"])
			if tag == "" {
				continue
			}
			kind := stringValue(outbound["type"])
			switch strings.ToLower(kind) {
			case "direct", "block", "selector", "urltest":
				continue
			}
			out = append(out, map[string]any{"name": tag, "type": kind})
		}
	}
	return out
}

// waitTestDownloadDelay pauses async refresh handlers in test mode so TSX
// tests can observe the loading animation while the goroutine is in flight.
func waitTestDownloadDelay() {
	mu.Lock()
	state := active
	delay := time.Duration(0)
	if state != nil && state.testMode {
		delay = state.testDownloadDelay
	}
	mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
}

// appDownloadAllRuleProvidersAsync runs the batch download on its own
// goroutine (leading ctx makes the binding return a Promise) so the page can
// animate the refresh button without freezing.
func appDownloadAllRuleProvidersAsync(ctx context.Context) (string, error) {
	_ = ctx
	waitTestDownloadDelay()
	return appDownloadAllRuleProviders()
}

func appDownloadAllRuleProviders() (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	results := []map[string]any{}
	updated := false
	for _, item := range state.db.ProviderRecords() {
		if enabled, ok := item["enabled"].(bool); ok && !enabled {
			continue
		}
		id := fmt.Sprint(item["id"])
		name := stringValue(item["name"])
		if id == "" {
			continue
		}
		if strings.TrimSpace(stringValue(item["url"])) == "" {
			results = append(results, map[string]any{"id": id, "name": name, "success": false, "error": "No URL"})
			continue
		}
		if err := downloadRuleProviderContent(id); err != nil {
			results = append(results, map[string]any{"id": id, "name": name, "success": false, "error": err.Error()})
			continue
		}
		updated = true
		results = append(results, map[string]any{"id": id, "name": name, "success": true})
	}
	if updated {
		requestConfigRefresh(state)
	}
	body, err := json.Marshal(results)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// appProxyLatency 测速单个节点。带 context 让调用跑在独立 goroutine 上并返回
// Promise，界面可以逐个节点更新结果，并在等待期间显示加载状态。
func appProxyLatency(ctx context.Context, name string) (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	settings := runtimeSettings(state)
	base := clashAPIURL(settings)
	u := base + "/proxies/" + url.PathEscape(name) + "/delay?timeout=2000&url=" + url.QueryEscape("http://www.gstatic.com/generate_204")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	if secret := settings["api-secret"]; secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("测速 HTTP %d", resp.StatusCode)
	}
	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}
	if delay, ok := result["delay"]; ok {
		return fmt.Sprint(delay), nil
	}
	return "超时", nil
}

func appDnsServerRefs(id string) ([]map[string]any, error) {
	id = strings.TrimSpace(id)
	refs := []map[string]any{}
	if id == "" {
		return refs, nil
	}
	mu.Lock()
	state := active
	if state == nil || state.db == nil {
		mu.Unlock()
		return nil, errors.New("数据库尚未打开")
	}
	dnsPolicies := recordsByOrder(state.db.Records("dnsPolicies"))
	servers := state.db.Records("dnsServers")
	settings := state.db.AllSettings()
	snap := state.db.Snapshot()
	mu.Unlock()

	for i, item := range dnsPolicies {
		name := stringValue(item["name"])
		index := portNumber(item["order"]) + 1
		if index <= 0 {
			index = i + 1
		}
		ref := false
		if strings.TrimSpace(stringValue(item["server"])) == id {
			ref = true
		} else if raw := mapValue(item["raw_data"]); raw != nil && strings.TrimSpace(stringValue(raw["server"])) == id {
			ref = true
		}
		if ref {
			refs = append(refs, map[string]any{"source": "dns", "index": index, "name": name})
		}
	}
	for _, policy := range snap.Policies {
		var raw map[string]any
		if len(policy.RawData) > 0 {
			_ = json.Unmarshal(policy.RawData, &raw)
		}
		if strings.TrimSpace(stringValue(raw["server"])) == id {
			refs = append(refs, map[string]any{"source": "route", "index": policy.Order + 1, "name": policy.Name})
		}
	}
	for i, server := range servers {
		if stringValue(server["id"]) == id {
			continue
		}
		if strings.TrimSpace(stringValue(server["domain_resolver"])) == id {
			display := stringValue(server["name"])
			if display == "" {
				display = stringValue(server["id"])
			}
			refs = append(refs, map[string]any{"source": "dns_server", "index": i + 1, "name": display})
		}
	}
	settingKeys := []struct{ key, label string }{
		{"dns-unmatched-server", "未匹配默认DNS服务器"},
		{"dns-resolve-server", "路由resolve默认DNS服务器"},
		{"dns-proxy-server", "代理节点DNS服务器"},
	}
	for i, entry := range settingKeys {
		if strings.TrimSpace(settings[entry.key]) == id {
			refs = append(refs, map[string]any{"source": "setting", "index": i + 1, "name": entry.label})
		}
	}
	return refs, nil
}

func readPresetRuleSetDir(dir string) []map[string]any {
	out := []map[string]any{}
	seen := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	names := []string{}
	for _, entry := range entries {
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var list []map[string]any
		if json.Unmarshal(raw, &list) != nil {
			continue
		}
		for _, item := range list {
			id := stringValue(item["id"])
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			enabled := true
			if value, ok := item["enabled"].(bool); ok {
				enabled = value
			}
			typeName := stringValue(item["type"])
			if typeName == "" {
				typeName = "clash"
			}
			out = append(out, map[string]any{
				"id": id, "name": stringValue(item["name"]), "url": stringValue(item["url"]),
				"type": typeName, "enabled": enabled,
				"path": item["path"], "last_update": item["last_update"],
			})
		}
	}
	return out
}

func ruleSetGroupName(key string) string {
	switch key {
	case "custom":
		return "自定义规则集"
	case "acl":
		return "ACL 规则"
	case "geosite":
		return "GeoSite 规则"
	case "geoip":
		return "GeoIP 规则"
	case "clash":
		return "Clash 规则"
	case "singbox":
		return "SingBox 规则"
	default:
		return "其他"
	}
}

var presetRulesetDir string

func presetRuleSetItems() []map[string]any {
	out := []map[string]any{}
	if presetRulesetDir != "" {
		return readPresetRuleSetDir(presetRulesetDir)
	}
	seen := map[string]bool{}
	presets := store.PresetsDir()
	manifestEntries, manifestErr := os.ReadDir(filepath.Join(presets, "rulesets"))
	if manifestErr == nil {
		names := []string{}
		for _, entry := range manifestEntries {
			if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
				names = append(names, entry.Name())
			}
		}
		slices.Sort(names)
		for _, name := range names {
			raw, err := os.ReadFile(filepath.Join(presets, "rulesets", name))
			if err != nil {
				continue
			}
			var list []map[string]any
			if json.Unmarshal(raw, &list) != nil {
				continue
			}
			for _, item := range list {
				id := stringValue(item["id"])
				if id == "" || seen[id] {
					continue
				}
				seen[id] = true
				enabled := true
				if value, ok := item["enabled"].(bool); ok {
					enabled = value
				}
				typeName := stringValue(item["type"])
				if typeName == "" {
					typeName = "clash"
				}
				out = append(out, map[string]any{
					"id": id, "name": stringValue(item["name"]), "url": stringValue(item["url"]),
					"type": typeName, "enabled": enabled,
					"path": item["path"], "last_update": item["last_update"],
				})
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	root := findResourceDir("rulesets")
	if root == "" {
		root = filepath.Join(filepath.Dir(presets), "rulesets")
	}
	for _, group := range []string{"acl", "geosite", "geoip"} {
		entries, err := os.ReadDir(filepath.Join(root, group))
		if err != nil {
			continue
		}
		names := []string{}
		for _, entry := range entries {
			if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".srs") {
				names = append(names, entry.Name())
			}
		}
		slices.Sort(names)
		for _, name := range names {
			id := group + ":" + strings.TrimSuffix(name, filepath.Ext(name))
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, map[string]any{
				"id": id, "name": id, "url": "", "type": "singbox", "enabled": true,
				"path": group + "/" + name,
			})
		}
	}
	return out
}

func appRuleSetGroups() (string, error) {
	mu.Lock()
	state := active
	if state == nil || state.db == nil {
		mu.Unlock()
		return "", errors.New("数据库尚未打开")
	}
	custom := state.db.ProviderRecords()
	mu.Unlock()
	entries := map[string][]map[string]any{}
	if len(custom) > 0 {
		entries["custom"] = custom
	}
	for _, item := range presetRuleSetItems() {
		key := "other"
		if id := stringValue(item["id"]); strings.Contains(id, ":") {
			if i := strings.Index(id, ":"); i > 0 {
				key = strings.ToLower(id[:i])
			}
		}
		entries[key] = append(entries[key], item)
	}
	order := []string{"custom", "acl", "geosite", "geoip", "clash", "singbox", "other"}
	groups := []map[string]any{}
	seen := map[string]bool{}
	for _, key := range order {
		if items, ok := entries[key]; ok {
			groups = append(groups, map[string]any{"groupKey": key, "displayName": ruleSetGroupName(key), "items": items})
			seen[key] = true
		}
	}
	rest := []string{}
	for key := range entries {
		if !seen[key] {
			rest = append(rest, key)
		}
	}
	slices.Sort(rest)
	for _, key := range rest {
		groups = append(groups, map[string]any{"groupKey": key, "displayName": key, "items": entries[key]})
	}
	body, err := json.Marshal(groups)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appDnsAction(action string) error {
	mu.Lock()
	state := active
	if state == nil {
		mu.Unlock()
		return errors.New("数据库尚未打开")
	}
	if state.testMode {
		defer mu.Unlock()
		switch action {
		case "start":
			if !active.testServiceInstalled {
				return errors.New("测试服务未安装")
			}
			active.testDNSRunning = true
		case "stop":
			active.testDNSRunning = false
		case "status":
		default:
			return errors.New("未知 DNS 操作")
		}
		return nil
	}
	settings := state.db.AllSettings()
	mu.Unlock()
	if action == "status" {
		return serviceDNSAction(action)
	}
	if action != "start" && action != "stop" {
		return errors.New("未知 DNS 操作")
	}
	certDir, err := filepath.Abs(filepath.Join(filepath.Dir(state.db.Path()), "dns"))
	if err != nil {
		return err
	}
	owned, err := serviceInstance("/dns/status", "cert_path", certDir, true)
	if err != nil {
		return err
	}
	if action == "stop" {
		if owned {
			return serviceDNSAction(action)
		}
		return nil
	}
	if owned {
		return nil
	}
	port := settingPort(settings, "dns-server-port", 5353)
	if err := os.MkdirAll(certDir, 0700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err = (serviceClient{}).request(ctx, http.MethodPost, "/dns/start", map[string]any{"address": fmt.Sprintf("127.0.0.1:%d", port), "cert_dir": certDir, "enable_log": false})
	return err
}

func appOpenDataDirectory() error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	path, err := filepath.Abs(filepath.Dir(state.db.Path()))
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	mu.Lock()
	if active != nil {
		active.openedPath = path
	}
	testMode := active != nil && active.testMode
	mu.Unlock()
	if testMode {
		return nil
	}
	return openDesktopTarget(path)
}

func appOpenProjectWebsite() error {
	return openDesktopTarget("https://github.com/roverlab/rover")
}

func openDesktopTarget(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	if strings.Contains(target, "://") {
		if !strings.HasPrefix(target, "https://") && !strings.HasPrefix(target, "http://") {
			return nil
		}
	} else if !filepath.IsAbs(target) && !strings.HasPrefix(target, "/") && !strings.HasPrefix(target, `\\`) {
		// Non-URL, non-path targets (for example javascript:) are ignored,
		// matching Tauri core:openExternalUrl.
		return nil
	}
	mu.Lock()
	testMode := active != nil && active.testMode
	mu.Unlock()
	if testMode && strings.Contains(target, "://") {
		return nil
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer.exe", target)
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func appInstallationStatus() (string, error) {
	info := appBuildInfo()
	service := mapValue(info["service"])
	if service == nil {
		service = map[string]any{}
	}
	body, err := json.Marshal(service)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appBuildInfo() map[string]any {
	return appBuildInfoCtx(context.Background())
}

// appBuildInfoAsync 把构建信息与 DNS 服务状态探测放到后台 goroutine，
// 避免探测超时阻塞界面（leading ctx -> Promise）。
func appBuildInfoAsync(ctx context.Context) (map[string]any, error) {
	return appBuildInfoCtx(ctx), nil
}

func appBuildInfoCtx(parent context.Context) map[string]any {
	versions := currentVersionInfo()
	info := map[string]any{
		"appVersion": versions.AppVersion, "version": versions.AppVersion, "framework": "NSGo + TSX",
		"platform": runtime.GOOS, "mode": "port", "singboxVersion": versions.SingboxVersion,
		"buildTime": versions.BuildTime, "buildNumber": versions.BuildNumber, "commitSha": versions.CommitSha,
	}
	mu.Lock()
	if active != nil && active.testMode {
		info["dns"] = map[string]any{"available": true, "installed": active.testServiceInstalled, "running": active.testDNSRunning}
		info["service"] = map[string]any{
			"platform": runtime.GOOS, "supported": true, "available": active.testServiceInstalled,
			"binaryInstalled": active.testServiceInstalled, "serviceLoaded": active.testServiceInstalled,
			"installed": active.testServiceInstalled, "socketAvailable": active.testServiceRunning,
			"running": active.testServiceRunning, "singboxRunning": active.testServiceRunning && active.running,
		}
		mu.Unlock()
		return info
	}
	mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	status, err := (serviceClient{}).request(ctx, http.MethodGet, "/dns/status", nil)
	if err != nil {
		status = map[string]any{"running": false, "available": false}
	} else {
		status["available"] = true
	}
	info["dns"] = status
	info["service"] = serviceStatus()
	return info
}

func appSaveProviderLogic(body string) error {
	var item map[string]any
	if err := json.Unmarshal([]byte(body), &item); err != nil {
		return errors.New("规则树格式错误")
	}
	logic := mapValue(item["logical_rule"])
	if logic == nil {
		logic = item
	}
	if len(sliceValue(logic["rules"])) == 0 && logic["type"] != "logical" {
		return errors.New("规则树必须包含至少一条规则")
	}
	item["type"] = "local"
	item["logical_rule"] = logic
	encoded, err := json.Marshal(item)
	if err != nil {
		return err
	}
	return appSaveRuleProvider(string(encoded))
}

func appProfileOrder(ids []string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	records := state.db.Records("profiles")
	byID := map[string]map[string]any{}
	for _, item := range records {
		byID[fmt.Sprint(item["id"])] = item
	}
	ordered := make([]map[string]any, 0, len(records))
	for _, id := range ids {
		if item := byID[id]; item != nil {
			ordered = append(ordered, item)
			delete(byID, id)
		}
	}
	for _, item := range records {
		if byID[fmt.Sprint(item["id"])] != nil {
			ordered = append(ordered, item)
		}
	}
	if err := state.db.SetProfiles(ordered); err != nil {
		return err
	}
	requestConfigRefresh(state)
	return nil
}

func appConfig(scene string) (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	noteConfigEvent("generate-start")
	config, err := generateKernelConfig(state)
	if err != nil {
		noteConfigEvent("generate-end")
		return "", err
	}
	applyConfigScene(config, scene)
	noteConfigEvent("generate-end")
	if err != nil {
		return "", err
	}
	body, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// appTakeAutoStart claims the one-shot auto-start used by Tauri core:takeAutoStart.
// A later call in the same process returns false so a refresh cannot start a
// kernel the user already stopped. It also requires the setting and at least one profile.
func appTakeAutoStart() (bool, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return false, errors.New("数据库尚未打开")
	}
	if active.autoStartClaimed {
		return false, nil
	}
	active.autoStartClaimed = true
	if active.db.Setting("auto-start-proxy", "true") == "false" {
		return false, nil
	}
	return len(active.db.Records("profiles")) > 0, nil
}

func appIsRunning() (bool, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return false, errors.New("数据库尚未打开")
	}
	return syncKernelStatus(state, true), nil
}

func appStartTime() (int64, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil {
		return 0, errors.New("数据库尚未打开")
	}
	return active.startedAt, nil
}

// appWriteConfig writes a sing-box config and restarts the kernel when it is
// already running, matching Tauri core:writeConfigFile. A failed restart
// restores the previous file.
func appWriteConfig(body string) (string, error) {
	var config map[string]any
	if err := json.Unmarshal([]byte(body), &config); err != nil || config == nil {
		return "", errors.New("配置必须是 JSON 对象")
	}
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	if strings.TrimSpace(state.configPath) == "" {
		return "", errors.New("配置路径为空")
	}
	state.configMu.Lock()
	defer state.configMu.Unlock()
	if err := writeConfigAndRestart(state, config); err != nil {
		return "", err
	}
	return state.configPath, nil
}

func appConfigRules() (string, error) {
	config, err := readActiveConfig()
	if err != nil {
		return "[]", nil
	}
	rules := []any{}
	if route := mapValue(config["route"]); route != nil {
		if items := sliceValue(route["rules"]); items != nil {
			rules = items
		}
	}
	body, err := json.Marshal(rules)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appAvailableOutbounds() (string, error) {
	config, err := readActiveConfig()
	if err != nil {
		return "[]", nil
	}
	out := []map[string]any{}
	for _, item := range sliceValue(config["outbounds"]) {
		outbound := mapValue(item)
		if outbound == nil {
			continue
		}
		tag := stringValue(outbound["tag"])
		kind := strings.ToLower(stringValue(outbound["type"]))
		if tag == "" || kind == "dns" || kind == "block" {
			continue
		}
		entry := map[string]any{"tag": tag, "type": outbound["type"]}
		if kind == "selector" {
			entry["all"] = sliceValue(outbound["outbounds"])
		}
		out = append(out, entry)
	}
	body, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func readActiveConfig() (map[string]any, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return nil, errors.New("数据库尚未打开")
	}
	if strings.TrimSpace(state.configPath) == "" {
		return map[string]any{}, nil
	}
	raw, err := os.ReadFile(state.configPath)
	if os.IsNotExist(err) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, errors.New("配置文件损坏，请重新生成配置文件")
	}
	if config == nil {
		config = map[string]any{}
	}
	return config, nil
}

func appLogDir() (string, error) {
	return appLogsDirectory()
}

func appLogFiles() (string, error) {
	dir, err := appLogsDirectory()
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return "[]", nil
	}
	if err != nil {
		return "", err
	}
	files := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "app-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		files = append(files, filepath.Join(dir, name))
	}
	slices.Sort(files)
	slices.Reverse(files)
	body, err := json.Marshal(files)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appClearAppLogs() error {
	dir, err := appLogsDirectory()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "app-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func appWriteAppLog(level, module, message string) error {
	return appendAppLog(level, module, message)
}

func appWriteAppLogs(body string) error {
	var entries []map[string]any
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		return errors.New("日志列表格式错误")
	}
	for _, entry := range entries {
		if err := appendAppLog(stringValue(entry["level"]), stringValue(entry["module"]), stringValue(entry["message"])); err != nil {
			return err
		}
	}
	return nil
}

func appendAppLog(level, module, message string) error {
	dir, err := appLogsDirectory()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	level = strings.ToLower(strings.TrimSpace(level))
	switch level {
	case "debug":
		return nil
	case "warn":
		level = "WARN"
	case "error":
		level = "ERROR"
	default:
		level = "INFO"
	}
	now := time.Now()
	line := fmt.Sprintf("[%s] [%s] [%s] %s\n", now.Format("2006-01-02 15:04:05.000"), level, module, message)
	path := filepath.Join(dir, "app-"+now.Format("2006-01-02")+".log")
	const maxFileSize = 10 * 1024 * 1024
	const maxBackupFiles = 5
	if info, err := os.Stat(path); err == nil && info.Size() > maxFileSize {
		timestamp := time.Now().UTC().Format(time.RFC3339)
		timestamp = strings.ReplaceAll(strings.ReplaceAll(timestamp, ":", "-"), ".", "-")
		rotated := filepath.Join(dir, fmt.Sprintf("app-%s-%s.log", now.Format("2006-01-02"), timestamp))
		_ = os.Rename(path, rotated)
		entries, _ := os.ReadDir(dir)
		names := []string{}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() && strings.HasPrefix(name, "app-") && strings.HasSuffix(name, ".log") {
				names = append(names, name)
			}
		}
		sort.Sort(sort.Reverse(sort.StringSlice(names)))
		for _, name := range names[min(maxBackupFiles, len(names)):] {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString(line)
	return err
}

// appLogMarker is the unified prefix concatenated in front of every
// application event's lowercase module (roverapp.kernel, roverapp.config, ...),
// so a single search (roverapp.) finds them in both sing-box.log and
// app-*.log. Plain lowercase text avoids colliding with bracketed kernel log
// text and with ANSI-residue stripping in the Logs page.
const appLogMarker = "roverapp."

func appLogLevelLabel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return "DEBUG"
	case "warn", "warning":
		return "WARN"
	case "error", "fatal", "panic":
		return "ERROR"
	default:
		return "INFO"
	}
}

// appendAppEvent records one application event in both log sinks: the daily
// app-YYYY-MM-DD.log and sing-box.log (the file the Logs page reads). Both
// lines carry the "roverapp.<module>" tag so they are easy to filter out of
// kernel noise. Callers must not hold the global mu lock: appendAppLog takes it
// to resolve the log directory.
func appendAppEvent(state *appState, level, module, message string) {
	label := appLogLevelLabel(level)
	module = strings.ToLower(strings.TrimSpace(module))
	if module == "" {
		module = "app"
	}
	message = strings.TrimSpace(message)
	// app-YYYY-MM-DD.log keeps its "[time] [LEVEL] [module] message" layout
	// with the tag as the module name: "[roverapp.kernel] 开启内核".
	_ = appendAppLog(strings.ToLower(label), appLogMarker+module, message)
	if state == nil || strings.TrimSpace(state.logPath) == "" {
		return
	}
	// sing-box.log uses the "LEVEL:" prefix the Logs page parses for severity:
	// "2026-12-19 22:00:00 INFO: roverapp.kernel 开启内核".
	appendRuntimeLog(state.logPath, fmt.Sprintf("%s: %s%s %s", label, appLogMarker, module, message))
}

// modeLabel renders dashboard-mode values for user-facing log lines.
func modeLabel(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "rule":
		return "规则模式"
	case "global":
		return "全局模式"
	case "direct":
		return "直连模式"
	case "":
		return "默认(rule)"
	default:
		return mode
	}
}

// settingLogValue masks sensitive setting values before they reach the logs.
func settingLogValue(key, value string) string {
	lower := strings.ToLower(key)
	if strings.Contains(lower, "secret") || strings.Contains(lower, "password") || strings.Contains(lower, "token") {
		if strings.TrimSpace(value) == "" {
			return ""
		}
		return "***"
	}
	return value
}

func appDataDir() (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	return filepath.Abs(filepath.Dir(state.db.Path()))
}

func appActiveConfig() (string, error) {
	config, err := readActiveConfig()
	if err != nil {
		return "", err
	}
	if len(config) == 0 {
		return "null", nil
	}
	body, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appPresetRulesets() (string, error) {
	body, err := json.Marshal(presetRuleSetItems())
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appTemplatePolicies(name string) (string, error) {
	empty := `{"policies":[],"dnsServers":[],"dnsPolicies":[],"settings":{}}`
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return "", errors.New("数据库尚未打开")
	}
	var path string
	for _, item := range state.templates {
		if item.Name == name || item.Path == name || filepath.Base(item.Path) == name {
			path = item.Path
			break
		}
	}
	if path == "" {
		candidate := filepath.Join(store.PresetsDir(), filepath.FromSlash(name))
		if _, err := os.Stat(candidate); err == nil {
			path = candidate
		}
	}
	if path == "" {
		return empty, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return empty, nil
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil || data == nil {
		return empty, nil
	}
	out := map[string]any{
		"policies":    valueOrEmpty(data["policies"]),
		"dnsServers":  valueOrEmpty(data["dnsServers"]),
		"dnsPolicies": valueOrEmpty(data["dnsPolicies"]),
		"settings":    mapValue(data["settings"]),
	}
	if out["settings"] == nil {
		out["settings"] = map[string]any{}
	}
	body, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func valueOrEmpty(value any) any {
	if list, ok := value.([]any); ok && list != nil {
		return list
	}
	return []any{}
}

func appKernelLogLineCount() (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return "", errors.New("数据库尚未打开")
	}
	body, err := json.Marshal(map[string]int{"lineCount": countFileLines(state.logPath)})
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// appReadKernelLogAsync runs the log scan on its own goroutine so searching a
// large sing-box log file backwards doesn't block the UI (leading ctx -> Promise).
func appReadKernelLogAsync(ctx context.Context, options string) (string, error) {
	_ = ctx
	return appReadKernelLog(options)
}

func appReadKernelLog(options string) (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return "", errors.New("数据库尚未打开")
	}
	var query map[string]any
	if strings.TrimSpace(options) != "" {
		if err := json.Unmarshal([]byte(options), &query); err != nil {
			return "", errors.New("日志查询格式错误")
		}
	}
	body, err := json.Marshal(readKernelLog(state, query))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appClearKernelLog() (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return "", errors.New("数据库尚未打开")
	}
	result := map[string]any{"success": true}
	if err := os.WriteFile(state.logPath, nil, 0644); err != nil {
		result = map[string]any{"success": false, "error": err.Error()}
	} else {
		mu.Lock()
		state.logLineSnapshot = 0
		mu.Unlock()
	}
	body, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func applyConfigScene(config map[string]any, scene string) {
	switch strings.ToLower(strings.TrimSpace(scene)) {
	case "", "rule":
		return
	case "direct":
		clearSceneRules(config)
		setSceneFinal(config, "direct_out", "dns_direct_out")
	case "global":
		clearSceneRules(config)
		setSceneFinal(config, "selector_out", "dns_selector_out")
	}
}

func clearSceneRules(config map[string]any) {
	route := mapValue(config["route"])
	if route == nil {
		route = map[string]any{}
		config["route"] = route
	}
	route["rules"] = []any{}
	route["rule_set"] = []any{}
	dns := mapValue(config["dns"])
	if dns == nil {
		dns = map[string]any{}
		config["dns"] = dns
	}
	dns["rules"] = []any{}
}

func setSceneFinal(config map[string]any, routeFinal, dnsFinal string) {
	route := mapValue(config["route"])
	if route == nil {
		route = map[string]any{}
		config["route"] = route
	}
	dns := mapValue(config["dns"])
	if dns == nil {
		dns = map[string]any{}
		config["dns"] = dns
	}
	route["final"] = routeFinal
	route["default_domain_resolver"] = dnsFinal
	dns["final"] = dnsFinal
}

func appServiceInstalled() (bool, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return false, errors.New("数据库尚未打开")
	}
	if state.testMode {
		return state.testServiceInstalled, nil
	}
	return serviceInstalledNow(), nil
}

func serviceInstalledFor(state *appState) bool {
	if state != nil && state.testMode {
		return state.testServiceInstalled
	}
	return serviceInstalledNow()
}

func serviceInstalledNow() bool {
	return serviceBinaryInstalled() && serviceLoaded()
}

func appUpdateTray() error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return errors.New("数据库尚未打开")
	}
	state.trayRevision++
	return nil
}

func appServiceEndpointStatus(path string) (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return "", errors.New("数据库尚未打开")
	}
	var result map[string]any
	if state.testMode {
		data := map[string]any{"running": false}
		switch path {
		case "/dns/status":
			data["running"] = state.testDNSRunning
		case "/singbox/status":
			data["running"] = state.running && state.testServiceRunning
			if state.running {
				data["pid"] = state.lastPID
				data["startTime"] = state.startedAt
			}
		}
		result = map[string]any{"success": state.testServiceInstalled, "data": data}
		if !state.testServiceInstalled {
			result["error"] = "RoverService 未安装"
		}
	} else {
		timeout := 5 * time.Second
		if path == "/singbox/status" {
			timeout = 10 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		data, err := (serviceClient{}).request(ctx, http.MethodGet, path, nil)
		if err != nil {
			result = map[string]any{"success": false, "error": err.Error()}
		} else {
			result = map[string]any{"success": true, "data": data}
		}
	}
	body, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func collectionJSON(name string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	var records []map[string]any
	switch name {
	case "ruleProviders":
		records = active.db.ProviderRecords()
	case "policies":
		body, err := json.Marshal(active.db.Snapshot().Policies)
		return string(body), err
	case "dnsPolicies":
		records = recordsByOrder(active.db.Records(name))
	default:
		records = active.db.Records(name)
	}
	body, err := json.Marshal(records)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appGetSetting(key, fallback string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	return active.db.Setting(key, fallback), nil
}

func appAllSettings() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	body, err := json.Marshal(active.db.AllSettings())
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appAddProfile(body string) (string, error) {
	var record map[string]any
	if err := json.Unmarshal([]byte(body), &record); err != nil || record == nil {
		return "", errors.New("订阅数据格式错误")
	}
	name := strings.TrimSpace(stringValue(record["name"]))
	if name == "" {
		return "", errors.New("订阅名称不能为空")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	if profileNameTaken(active.db, name, "") {
		return "", errors.New("订阅名称不能重复")
	}
	id := active.db.NewID()
	entry := map[string]any{
		"id":          id,
		"name":        name,
		"type":        record["type"],
		"last_update": nowISO(),
	}
	if value, ok := record["url"].(string); ok && value != "" {
		entry["url"] = value
	}
	if value, ok := record["path"].(string); ok && value != "" {
		entry["path"] = relativeProfilePath(active.db, value)
	}
	records := append(active.db.Records("profiles"), entry)
	if err := active.db.SetProfiles(records); err != nil {
		return "", err
	}
	requestConfigRefresh(active)
	return id, nil
}

func appUpdateProfileRecord(id, body string) error {
	var patch map[string]any
	if err := json.Unmarshal([]byte(body), &patch); err != nil {
		return errors.New("订阅数据格式错误")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	_, hasName := patch["name"]
	_, hasURL := patch["url"]
	if !hasName && !hasURL {
		if value, ok := patch["updateInterval"]; ok {
			records := active.db.Records("profiles")
			for _, record := range records {
				if stringValue(record["id"]) == id {
					record["updateInterval"] = numberValue(value)
					if err := active.db.SetProfiles(records); err != nil {
						return err
					}
					clearSchedulerTimersLocked(active)
					return nil
				}
			}
		}
		clearSchedulerTimersLocked(active)
		return nil
	}
	name := strings.TrimSpace(stringValue(patch["name"]))
	if name == "" {
		return errors.New("订阅名称不能为空")
	}
	if profileNameTaken(active.db, name, id) {
		return errors.New("订阅名称不能重复")
	}
	records := active.db.Records("profiles")
	for _, record := range records {
		if stringValue(record["id"]) != id {
			continue
		}
		record["name"] = name
		record["url"] = stringValue(patch["url"])
		if value, ok := patch["updateInterval"]; ok && value != nil {
			record["updateInterval"] = numberValue(value)
		}
		if err := active.db.SetProfiles(records); err != nil {
			return err
		}
		clearSchedulerTimersLocked(active)
		requestConfigRefresh(active)
		return nil
	}
	clearSchedulerTimersLocked(active)
	return nil
}

func numberValue(value any) any {
	switch typed := value.(type) {
	case float64:
		if typed == float64(int64(typed)) {
			return int64(typed)
		}
		return typed
	case int:
		return typed
	case int64:
		return typed
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64); err == nil {
			if parsed == float64(int64(parsed)) {
				return int64(parsed)
			}
			return parsed
		}
	}
	return value
}

func appProfileInterval(id string, seconds int) error {
	body, err := json.Marshal(map[string]any{"updateInterval": seconds})
	if err != nil {
		return err
	}
	return appUpdateProfileRecord(id, string(body))
}

// appSaveRuleProviderAsync keeps the modal responsive while a new remote rule
// set is downloaded and converted (leading ctx makes the binding a Promise).
func appSaveRuleProviderAsync(ctx context.Context, body string) error {
	_ = ctx
	return appSaveRuleProvider(body)
}

func appUpdateRuleProvider(id, body string) error {
	var patch map[string]any
	if err := json.Unmarshal([]byte(body), &patch); err != nil {
		return errors.New("规则集数据格式错误")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	records := active.db.ProviderRecords()
	for i, record := range records {
		if stringValue(record["id"]) != id {
			continue
		}
		for key, value := range patch {
			if key == "id" {
				continue
			}
			records[i][key] = value
		}
		if err := active.db.SetProviders(records); err != nil {
			return err
		}
		clearSchedulerTimersLocked(active)
		requestConfigRefresh(active)
		return nil
	}
	clearSchedulerTimersLocked(active)
	return nil
}

func isFormPolicyInput(raw map[string]any) bool {
	if raw == nil {
		return false
	}
	for _, key := range []string{"kind", "rules", "logical", "raw"} {
		if _, ok := raw[key]; ok {
			return true
		}
	}
	return false
}

func appAddPolicyRecord(body string) (string, error) {
	var rawMap map[string]any
	if err := json.Unmarshal([]byte(body), &rawMap); err != nil || rawMap == nil {
		return "", errors.New("策略数据格式错误")
	}
	if isFormPolicyInput(rawMap) {
		var input saveInput
		blob, _ := json.Marshal(rawMap)
		if err := json.Unmarshal(blob, &input); err != nil {
			return "", errors.New("策略数据格式错误")
		}
		input.ID = ""
		raw, err := json.Marshal(input)
		if err != nil {
			return "", err
		}
		if err := savePolicy(string(raw)); err != nil {
			return "", err
		}
		mu.Lock()
		defer mu.Unlock()
		policies := active.db.Snapshot().Policies
		if len(policies) == 0 {
			return "", errors.New("策略没有写入")
		}
		return policies[len(policies)-1].ID, nil
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	id, err := active.db.AddPolicyRecord(rawMap)
	if err == nil {
		requestConfigRefresh(active)
	}
	return id, err
}

func appUpdatePolicyRecord(id, body string) error {
	var rawMap map[string]any
	if err := json.Unmarshal([]byte(body), &rawMap); err != nil || rawMap == nil {
		return errors.New("策略数据格式错误")
	}
	if isFormPolicyInput(rawMap) {
		var input saveInput
		blob, _ := json.Marshal(rawMap)
		if err := json.Unmarshal(blob, &input); err != nil {
			return errors.New("策略数据格式错误")
		}
		input.ID = id
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		return savePolicy(string(raw))
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	err := active.db.UpdatePolicyRecord(id, rawMap)
	if err == nil {
		requestConfigRefresh(active)
	}
	return err
}

func appAddPolicies(body string, clearFirst bool) (int, error) {
	var rawItems []map[string]any
	if err := json.Unmarshal([]byte(body), &rawItems); err != nil {
		return 0, errors.New("策略列表格式错误")
	}
	allForm := len(rawItems) > 0
	for _, item := range rawItems {
		if !isFormPolicyInput(item) {
			allForm = false
			break
		}
	}
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return 0, errors.New("数据库尚未打开")
	}
	if !allForm {
		mu.Lock()
		defer mu.Unlock()
		added, err := state.db.AddPolicyRecords(rawItems, clearFirst)
		if err == nil {
			requestConfigRefresh(state)
		}
		return added, err
	}
	var items []saveInput
	blob, _ := json.Marshal(rawItems)
	if err := json.Unmarshal(blob, &items); err != nil {
		return 0, errors.New("策略列表格式错误")
	}
	if clearFirst {
		if err := state.db.ReplacePolicies(nil); err != nil {
			return 0, err
		}
	}
	added := 0
	for _, item := range items {
		if !clearFirst && strings.TrimSpace(item.Name) != "" {
			duplicate := false
			for _, existing := range state.db.Snapshot().Policies {
				if existing.Name == strings.TrimSpace(item.Name) {
					duplicate = true
					break
				}
			}
			if duplicate {
				continue
			}
		}
		item.ID = ""
		raw, err := json.Marshal(item)
		if err != nil {
			return added, err
		}
		if err := savePolicy(string(raw)); err != nil {
			return added, err
		}
		added++
	}
	if added > 0 || clearFirst {
		requestConfigRefresh(state)
	}
	return added, nil
}

func appPolicyOrder(body string) error {
	var orders []map[string]any
	if err := json.Unmarshal([]byte(body), &orders); err != nil {
		return errors.New("策略顺序格式错误")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	err := active.db.UpdatePoliciesOrder(orders)
	if err == nil {
		requestConfigRefresh(active)
	}
	return err
}

func appDNSPolicyOrder(body string) error {
	var orders []map[string]any
	if err := json.Unmarshal([]byte(body), &orders); err != nil {
		// Fall back to a plain ordered id list.
		var ids []string
		if jsonErr := json.Unmarshal([]byte(body), &ids); jsonErr != nil {
			return errors.New("顺序格式错误")
		}
		orders = make([]map[string]any, 0, len(ids))
		for i, id := range ids {
			orders = append(orders, map[string]any{"id": id, "order": i})
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	err := active.db.UpdateDNSPoliciesOrder(orders)
	if err == nil {
		requestConfigRefresh(active)
	}
	return err
}

func appAddRecord(collection, body string) (string, error) {
	var record map[string]any
	if err := json.Unmarshal([]byte(body), &record); err != nil || record == nil {
		return "", errors.New("记录格式错误")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	records := active.db.Records(collection)
	existingIDs := map[string]bool{}
	for _, item := range records {
		existingIDs[stringValue(item["id"])] = true
	}
	switch collection {
	case "dnsServers":
		provided := strings.TrimSpace(stringValue(record["id"]))
		id := ""
		if provided == "" {
			id = active.db.NewID()
		} else if active.db.HasID(provided) {
			return "", fmt.Errorf("DNS 服务器 ID %q 已存在", provided)
		} else {
			id = provided
		}
		record["id"] = id
		if value, ok := record["enabled"]; !ok || value == nil {
			record["enabled"] = true
		}
		records = append(records, record)
		if err := active.db.ReplaceRecords(collection, records); err != nil {
			return "", err
		}
		requestConfigRefresh(active)
		return id, nil
	case "dnsPolicies":
		if record["type"] == "raw" {
			delete(record, "ruleSet")
			delete(record, "ruleSetBuildIn")
			delete(record, "ruleSetAcl")
		}
		id := active.db.NewID()
		stamp := nowISO()
		record["id"] = id
		record["createdAt"] = stamp
		record["updatedAt"] = stamp
		records = append(records, record)
		if err := active.db.ReplaceRecords(collection, records); err != nil {
			return "", err
		}
		if collectionAffectsConfig(collection) {
			requestConfigRefresh(active)
		}
		return id, nil
	default:
		id := strings.TrimSpace(stringValue(record["id"]))
		if id == "" {
			id = active.db.NewID()
			record["id"] = id
		}
		records = append(records, record)
		if err := active.db.ReplaceRecords(collection, records); err != nil {
			return "", err
		}
		if collectionAffectsConfig(collection) {
			requestConfigRefresh(active)
		}
		return id, nil
	}
}

func appUpdateRecord(collection, id, body string) error {
	var patch map[string]any
	if err := json.Unmarshal([]byte(body), &patch); err != nil || patch == nil {
		return errors.New("记录格式错误")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	records := active.db.Records(collection)
	for i, record := range records {
		if stringValue(record["id"]) != id {
			continue
		}
		switch collection {
		case "dnsServers":
			merged := cloneAnyMap(patch)
			merged["id"] = id
			if order, ok := record["order"]; ok {
				merged["order"] = order
			}
			if enabled, ok := record["enabled"]; ok {
				merged["enabled"] = enabled
			}
			records[i] = merged
		default:
			if collection == "dnsPolicies" && (record["type"] == "raw" || patch["type"] == "raw") {
				delete(patch, "ruleSet")
				delete(patch, "server")
			}
			for key, value := range patch {
				if key == "id" {
					continue
				}
				records[i][key] = value
			}
			if collection == "dnsPolicies" {
				records[i]["updatedAt"] = nowISO()
			}
		}
		if err := active.db.ReplaceRecords(collection, records); err != nil {
			return err
		}
		if collectionAffectsConfig(collection) {
			requestConfigRefresh(active)
		}
		return nil
	}
	return nil
}

func appToggleDNSServer(id string, enabled bool) (bool, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return false, errors.New("数据库尚未打开")
	}
	records := active.db.Records("dnsServers")
	for i, record := range records {
		if stringValue(record["id"]) != id {
			continue
		}
		updated := cloneAnyMap(record)
		updated["enabled"] = enabled
		records[i] = updated
		if err := active.db.ReplaceRecords("dnsServers", records); err != nil {
			return false, err
		}
		requestConfigRefresh(active)
		return true, nil
	}
	return false, nil
}

func appOrderCollection(collection, body string) error {
	var ids []string
	if err := json.Unmarshal([]byte(body), &ids); err != nil {
		return errors.New("顺序格式错误")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	records := active.db.Records(collection)
	if collection == "ruleProviders" {
		records = active.db.ProviderRecords()
	}
	byID := map[string]map[string]any{}
	for _, record := range records {
		byID[stringValue(record["id"])] = record
	}
	ordered := make([]map[string]any, 0, len(records))
	for _, id := range ids {
		if record := byID[id]; record != nil {
			ordered = append(ordered, record)
			delete(byID, id)
		}
	}
	for _, record := range records {
		if byID[stringValue(record["id"])] != nil {
			ordered = append(ordered, record)
		}
	}
	var err error
	if collection == "ruleProviders" {
		err = active.db.SetProviders(ordered)
	} else {
		err = active.db.ReplaceRecords(collection, ordered)
	}
	if err == nil && collectionAffectsConfig(collection) {
		requestConfigRefresh(active)
	}
	return err
}

func appSystemProxyStatus() (bool, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return false, errors.New("数据库尚未打开")
	}
	if state.testMode {
		return state.testSystemProxy, nil
	}
	return systemProxyEnabled(), nil
}

func appFetchIPThroughProxy() (string, error) {
	body, err := fetchPublicIP(true)
	if err != nil {
		return "null", nil
	}
	return body, nil
}

func appFetchIPDirect() (string, error) {
	body, err := fetchPublicIP(false)
	if err != nil {
		return "null", nil
	}
	return body, nil
}

func fetchPublicIP(throughProxy bool) (string, error) {
	return fetchPublicIPCtx(context.Background(), throughProxy)
}

func fetchPublicIPCtx(ctx context.Context, throughProxy bool) (string, error) {
	mu.Lock()
	state := active
	lookupOverride := ""
	port := 7890
	if state != nil {
		lookupOverride = state.ipLookupURL
		if state.db != nil {
			port = mustPort(state.db.Setting("mixed-port", "7890"))
		}
	}
	mu.Unlock()
	client := &http.Client{Timeout: 8 * time.Second}
	if throughProxy {
		proxyURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
		if err != nil {
			return "", err
		}
		client.Transport = &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	}
	endpoints := []string{"https://ipapi.co/json/", "https://ipwho.is/"}
	if lookupOverride != "" {
		endpoints = []string{lookupOverride}
	}
	var fallback map[string]any
	for _, endpoint := range endpoints {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		var payload map[string]any
		decodeErr := json.NewDecoder(resp.Body).Decode(&payload)
		status := resp.StatusCode
		resp.Body.Close()
		if status != http.StatusOK || decodeErr != nil {
			continue
		}
		ip := strings.TrimSpace(stringValue(payload["ip"]))
		if ip == "" {
			continue
		}
		country := stringValue(payload["country_name"])
		if country == "" {
			country = stringValue(payload["country"])
		}
		if country == "" {
			country = "—"
		}
		code := strings.ToUpper(stringValue(payload["country_code"]))
		if strings.TrimSpace(country) != "" && strings.TrimSpace(country) != "—" && strings.TrimSpace(code) != "" {
			body, err := json.Marshal(map[string]any{"ip": ip, "country": country, "countryCode": code})
			return string(body), err
		}
		unknownCountry := country
		if strings.TrimSpace(country) == "" || unknownCountry == "—" {
			unknownCountry = "未知地区"
		}
		if code == "" {
			code = "UN"
		}
		fallback = map[string]any{"ip": ip, "country": unknownCountry, "countryCode": code}
	}
	if fallback != nil {
		body, err := json.Marshal(fallback)
		return string(body), err
	}
	return "", errors.New("出口检测失败")
}

func appConfigEvents() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil {
		return "", errors.New("数据库尚未打开")
	}
	events := append([]string(nil), active.configEvents...)
	active.configEvents = nil
	if events == nil {
		events = []string{}
	}
	body, err := json.Marshal(events)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func appNoteConfigEvent(name string) error {
	switch name {
	case "generate-start", "generate-end", "import-step":
	default:
		return errors.New("未知配置事件")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil {
		return errors.New("数据库尚未打开")
	}
	active.configEvents = append(active.configEvents, name)
	return nil
}

func noteConfigEvent(name string) {
	mu.Lock()
	if active != nil {
		active.configEvents = append(active.configEvents, name)
	}
	mu.Unlock()
}

func appLauncherAvailable() (bool, error) {
	return launcherAvailable(), nil
}

func appLauncherInstalled() (bool, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state != nil && state.testMode {
		return state.db.Setting("launcher-task", "false") == "true", nil
	}
	return launcherInstalled()
}

func appLauncherAction(action string) (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	if !launcherAvailable() && !(state.testMode && action != "run") {
		body, err := json.Marshal(map[string]any{"success": false, "error": "当前平台没有启动器任务"})
		return string(body), err
	}
	var result map[string]any
	var err error
	if state.testMode {
		result, err = testLauncherAction(state, action)
	} else {
		result, err = launcherAction(action)
	}
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func testLauncherAction(state *appState, action string) (map[string]any, error) {
	switch action {
	case "install":
		if err := state.db.SetSetting("launcher-task", "true"); err != nil {
			return nil, err
		}
		return map[string]any{"success": true}, nil
	case "uninstall":
		if err := state.db.SetSetting("launcher-task", "false"); err != nil {
			return nil, err
		}
		return map[string]any{"success": true}, nil
	case "run":
		if state.db.Setting("launcher-task", "false") != "true" {
			return map[string]any{"success": false, "error": "启动器任务未安装"}, nil
		}
		return map[string]any{"success": true}, nil
	default:
		return nil, errors.New("未知启动器操作")
	}
}

func appLogsDirectory() (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	dir := filepath.Join(state.db.DataDir(), "logs")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	return dir, nil
}

// ensureRoverDNS matches Tauri dns::ensure_rover_dns: when DNS is enabled
// (a missing setting counts as enabled) it starts Rover DNS if the service
// is up. Failures are logged and do not block the caller. A disabled
// setting leaves an already running DNS server alone.
func ensureRoverDNS() {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil || state.testMode {
		return
	}
	if state.db.Setting("dns-server-enabled", "true") == "false" {
		return
	}
	if err := appDnsAction("start"); err != nil {
		appendAppEvent(state, "warn", "DNS", "Rover DNS 未能启动: "+err.Error())
	}
}

// appSyncDNS starts or stops Rover DNS to match dns-server-enabled.
// Missing setting means enabled, matching Tauri dns:syncState.
func appSyncDNS() error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	if state.testMode {
		mu.Lock()
		defer mu.Unlock()
		state.testDNSRunning = state.db.Setting("dns-server-enabled", "true") != "false" && state.testServiceInstalled
		return nil
	}
	action := "start"
	if state.db.Setting("dns-server-enabled", "true") == "false" {
		action = "stop"
	}
	if err := appDnsAction(action); err != nil {
		appendAppEvent(state, "warn", "DNS", "Rover DNS 同步失败: "+err.Error())
	}
	return nil
}

func appSetRunning(running bool) (err error) {
	action := "关闭内核"
	if running {
		action = "开启内核"
	}
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	appendAppEvent(state, "info", "Kernel", action)
	// Registered before the mutex defers below so it runs after they release,
	// keeping appendAppEvent (which takes mu to resolve the app log dir) safe.
	defer func() {
		if err != nil {
			appendAppEvent(state, "error", "Kernel", action+"失败: "+err.Error())
			return
		}
		appendAppEvent(state, "info", "Kernel", action+"成功")
	}()
	state.configMu.Lock()
	defer state.configMu.Unlock()
	state.kernelMu.Lock()
	defer state.kernelMu.Unlock()
	if running {
		if strings.TrimSpace(state.configPath) == "" {
			return errors.New("未找到 config.json，请先生成配置。")
		}
		if _, err := os.Stat(state.configPath); err != nil {
			return errors.New("未找到 config.json，请先生成配置。")
		}
		migrateConfigMode(state)
		if strings.TrimSpace(state.binaryPath) == "" {
			return fmt.Errorf("未找到 sing-box 可执行文件: %s", state.binaryPath)
		}
		if _, err := os.Stat(state.binaryPath); err != nil {
			return fmt.Errorf("未找到 sing-box 可执行文件: %s", state.binaryPath)
		}
	}
	return setKernelRunning(state, running)
}

// appSetRunningAsync 让启动/停止内核跑在独立 goroutine 上并返回 Promise，
// 界面可以在等待期间显示加载状态。
func appSetRunningAsync(ctx context.Context, running bool) error {
	return appSetRunning(running)
}

// appRestart stops a running kernel and starts it again with the existing
// config.json, matching Tauri core:restart. A background kernel left by a
// previous instance is detected and stopped first.
func appRestart() (err error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	appendAppEvent(state, "info", "Kernel", "重启内核")
	defer func() {
		if err != nil {
			appendAppEvent(state, "error", "Kernel", "重启内核失败: "+err.Error())
			return
		}
		appendAppEvent(state, "info", "Kernel", "重启内核成功")
	}()
	state.configMu.Lock()
	defer state.configMu.Unlock()
	state.kernelMu.Lock()
	defer state.kernelMu.Unlock()
	wasRunning := kernelRunning(state)
	if !wasRunning && !state.testMode {
		if detected, err := appIsRunning(); err == nil {
			wasRunning = detected
		}
	}
	if wasRunning {
		if err := setKernelRunningWithMode(state, false, false); err != nil {
			return err
		}
		time.Sleep(2 * time.Second)
	}
	if strings.TrimSpace(state.configPath) == "" {
		return errors.New("未找到 config.json，请先生成配置。")
	}
	if _, err := os.Stat(state.configPath); err != nil {
		return errors.New("未找到 config.json，请先生成配置。")
	}
	if strings.TrimSpace(state.binaryPath) == "" {
		return fmt.Errorf("未找到 sing-box 可执行文件: %s", state.binaryPath)
	}
	if _, err := os.Stat(state.binaryPath); err != nil {
		return fmt.Errorf("未找到 sing-box 可执行文件: %s", state.binaryPath)
	}
	return setKernelRunningWithMode(state, true, false)
}

func setKernelRunning(state *appState, running bool) error {
	return setKernelRunningWithMode(state, running, true)
}

func setKernelRunningWithMode(state *appState, running bool, regenerate bool) error {
	mu.Lock()
	if state.testMode {
		state.running = running
		if running && state.startedAt == 0 {
			state.startedAt = time.Now().UnixMilli()
		}
		if !running {
			state.startedAt = 0
		}
		mu.Unlock()
		return nil
	}
	tun := state.db.Setting("dashboard-tun-mode", "false") == "true"
	mu.Unlock()
	if !tun {
		if running {
			return startPortKernel(state, regenerate)
		}
		return stopPortKernel(state)
	}
	return setPrivilegedKernelRunning(state, running, regenerate)
}

func appReplaceCollection(collection, body string) error {
	var records []map[string]any
	if err := json.Unmarshal([]byte(body), &records); err != nil {
		return fmt.Errorf("数据格式错误：%w", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	var err error
	if collection == "ruleProviders" {
		err = active.db.SetProviders(records)
	} else {
		err = active.db.ReplaceRecords(collection, records)
	}
	if err == nil && collectionAffectsConfig(collection) {
		requestConfigRefresh(active)
	}
	return err
}

func ruleProviderFileBaseName(providerID string) string {
	var safe strings.Builder
	for _, r := range providerID {
		if strings.ContainsRune("<>:\"/\\|?*", r) {
			safe.WriteRune('_')
		} else {
			safe.WriteRune(r)
		}
	}
	return "ruleset_" + safe.String()
}

func collectRuleSetRefsFromRule(rule map[string]any, refs *[]string) {
	if rule == nil {
		return
	}
	for _, item := range stringSlice(rule["rule_set"]) {
		*refs = append(*refs, item)
	}
	if rule["type"] == "logical" {
		for _, sub := range sliceValue(rule["rules"]) {
			collectRuleSetRefsFromRule(mapValue(sub), refs)
		}
	}
}

func policyRuleSetRefsForDelete(policy store.Policy) []string {
	if len(policy.RuleSet) > 0 {
		return policy.RuleSet
	}
	if len(policy.LogicalRule) > 0 {
		var logical map[string]any
		if json.Unmarshal(policy.LogicalRule, &logical) == nil && logical != nil {
			refs := []string{}
			collectRuleSetRefsFromRule(logical, &refs)
			if len(refs) > 0 {
				return refs
			}
		}
	}
	refs := append([]string{}, policy.RuleSetBuildIn...)
	refs = append(refs, policy.RuleSetBuildIn2...)
	refs = append(refs, policy.RuleSetAcl...)
	return refs
}

func referencedRuleProviderIDs(refs []string) []string {
	out := []string{}
	for _, item := range refs {
		if rest, ok := strings.CutPrefix(item, "acl:"); ok {
			out = append(out, rest)
		} else if !strings.HasPrefix(item, "geosite:") && !strings.HasPrefix(item, "geoip:") {
			out = append(out, item)
		}
	}
	return out
}

func ruleProviderReferenceError(db *store.Store, providerID string) error {
	policyNames := []string{}
	for _, policy := range db.Snapshot().Policies {
		for _, ref := range referencedRuleProviderIDs(policyRuleSetRefsForDelete(policy)) {
			if ref == providerID {
				policyNames = append(policyNames, policy.Name)
				break
			}
		}
	}
	dnsNames := []string{}
	for _, policy := range db.Records("dnsPolicies") {
		refs := stringSlice(policy["ruleSet"])
		for _, ref := range refs {
			if ref == providerID {
				dnsNames = append(dnsNames, stringValue(policy["name"]))
				break
			}
		}
	}
	profileNames := []string{}
	for _, provider := range db.ProviderRecords() {
		if stringValue(provider["id"]) != providerID {
			continue
		}
		profileID := stringValue(provider["profile_id"])
		if profileID == "" {
			continue
		}
		for _, profile := range db.Records("profiles") {
			if stringValue(profile["id"]) == profileID {
				profileNames = append(profileNames, stringValue(profile["name"]))
				break
			}
		}
	}
	if len(policyNames) == 0 && len(dnsNames) == 0 && len(profileNames) == 0 {
		return nil
	}
	parts := []string{}
	if len(policyNames) > 0 {
		parts = append(parts, "路由策略: "+strings.Join(policyNames, ", "))
	}
	if len(dnsNames) > 0 {
		parts = append(parts, "DNS 策略: "+strings.Join(dnsNames, ", "))
	}
	if len(profileNames) > 0 {
		parts = append(parts, "订阅配置: "+strings.Join(profileNames, ", "))
	}
	return fmt.Errorf("无法删除规则集：被以下项目引用 - %s", strings.Join(parts, "; "))
}

func appDeleteCollection(collection, id string) error {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	state := active
	switch collection {
	case "profiles":
		var target map[string]any
		for _, record := range state.db.Records("profiles") {
			if stringValue(record["id"]) == id {
				target = record
				break
			}
		}
		if target != nil {
			kept := []map[string]any{}
			for _, record := range state.db.Records("profiles") {
				if stringValue(record["id"]) != id {
					kept = append(kept, record)
				}
			}
			if err := state.db.SetProfiles(kept); err != nil {
				return err
			}
		}
		dir := filepath.Join(state.db.DataDir(), "profiles")
		stdFile := filepath.Join(dir, "profile_"+id)
		if _, err := os.Stat(stdFile); err == nil {
			_ = os.Remove(stdFile)
		}
		if target != nil {
			if custom := appDataPath(state.db, stringValue(target["path"])); custom != "" {
				if info, err := os.Stat(custom); err == nil && !info.IsDir() && filepath.Clean(custom) != filepath.Clean(stdFile) {
					_ = os.Remove(custom)
				}
			}
		}
		clearSchedulerTimersLocked(state)
		requestConfigRefresh(state)
		return nil
	case "ruleProviders":
		if err := ruleProviderReferenceError(state.db, id); err != nil {
			return err
		}
		var target map[string]any
		kept := []map[string]any{}
		for _, record := range state.db.ProviderRecords() {
			if stringValue(record["id"]) == id {
				target = record
				continue
			}
			kept = append(kept, record)
		}
		if err := state.db.SetProviders(kept); err != nil {
			return err
		}
		dir := filepath.Join(state.db.DataDir(), "rulesets")
		base := ruleProviderFileBaseName(id)
		for _, ext := range []string{"srs", "json"} {
			path := filepath.Join(dir, base+"."+ext)
			if _, err := os.Stat(path); err == nil {
				_ = os.Remove(path)
			}
		}
		if target != nil {
			if custom := appDataPath(state.db, stringValue(target["path"])); custom != "" {
				if info, err := os.Stat(custom); err == nil && !info.IsDir() {
					_ = os.Remove(custom)
				}
			}
		}
		clearSchedulerTimersLocked(state)
		requestConfigRefresh(state)
		return nil
	case "ruleProvidersOrder":
		return nil
	}
	records := state.db.Records(collection)
	if collection == "ruleProviders" {
		records = state.db.ProviderRecords()
	}
	kept := make([]map[string]any, 0, len(records))
	for _, record := range records {
		if stringValue(record["id"]) == id {
			continue
		}
		kept = append(kept, record)
	}
	var err error
	if collection == "ruleProviders" {
		err = state.db.SetProviders(kept)
	} else {
		err = state.db.ReplaceRecords(collection, kept)
	}
	if err == nil && collectionAffectsConfig(collection) {
		requestConfigRefresh(state)
	}
	return err
}

func appSetAutoLaunch(enable bool) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	if !state.testMode {
		if err := setAutoLaunch(enable); err != nil {
			return err
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return state.db.SetSetting("launch-at-login", strconv.FormatBool(enable))
}

func appGetAutoLaunch() (bool, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return false, errors.New("数据库尚未打开")
	}
	if state.testMode {
		return runtimeSettings(state)["launch-at-login"] == "true", nil
	}
	return autoLaunchEnabled()
}

func appSetSetting(key, value string) error {
	if key == "global-group-rules" && strings.TrimSpace(value) != "" {
		if _, err := parseKernelGroups(value); err != nil {
			return err
		}
	}
	mu.Lock()
	if active == nil || active.db == nil {
		mu.Unlock()
		return errors.New("数据库尚未打开")
	}
	state := active
	previous := state.db.Setting(key, "")
	if err := state.db.SetSetting(key, value); err != nil {
		mu.Unlock()
		appendAppEvent(state, "error", "Settings", "保存设置失败 ("+key+"): "+err.Error())
		return err
	}
	if key == "rule-provider-update-interval" {
		state.lastProfileUpdate = nil
		state.lastProviderUpdate = nil
	}
	mu.Unlock()
	if key == "dashboard-mode" && previous != value {
		appendAppEvent(state, "info", "Mode", "切换模式: "+modeLabel(previous)+" -> "+modeLabel(value))
	} else {
		appendAppEvent(state, "info", "Settings", "保存设置 "+key+"="+settingLogValue(key, value))
	}
	if key == "dns-server-enabled" {
		action := "stop"
		if value == "true" {
			action = "start"
		}
		if dnsErr := appDnsAction(action); dnsErr != nil && !state.testMode {
			appendAppEvent(state, "warn", "DNS", "Rover DNS 操作失败: "+dnsErr.Error())
		}
	}
	if previous != value && configAffectingSetting(key) {
		requestConfigRefresh(state)
	}
	return nil
}

func appSaveSettings(body string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	fail := func(err error) error {
		appendAppEvent(state, "error", "Settings", "保存设置失败: "+err.Error())
		return err
	}
	var next map[string]string
	if err := json.Unmarshal([]byte(body), &next); err != nil || next == nil {
		return fail(errors.New("设置格式错误"))
	}
	if raw := next["global-group-rules"]; strings.TrimSpace(raw) != "" {
		if _, err := parseKernelGroups(raw); err != nil {
			return fail(err)
		}
	}
	if raw := next["chain-proxy"]; strings.TrimSpace(raw) != "" {
		var entries map[string]any
		if json.Unmarshal([]byte(raw), &entries) != nil || entries == nil {
			return fail(errors.New("链式代理设置必须为 JSON 对象"))
		}
	}
	mu.Lock()
	prev := map[string]string{}
	configChanged := false
	for k, v := range next {
		prev[k] = state.db.Setting(k, "")
		if configAffectingSetting(k) && prev[k] != v {
			configChanged = true
		}
	}
	err := state.db.SetSettings(next)
	mu.Unlock()
	if err != nil {
		return fail(err)
	}
	keys := make([]string, 0, len(next))
	for k := range next {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	appendAppEvent(state, "info", "Settings", "保存设置: "+strings.Join(keys, ", "))
	if mode, ok := next["dashboard-mode"]; ok && prev["dashboard-mode"] != mode {
		appendAppEvent(state, "info", "Mode", "切换模式: "+modeLabel(prev["dashboard-mode"])+" -> "+modeLabel(mode))
	}
	if enabled, present := next["dashboard-tun-mode"]; present && prev["dashboard-tun-mode"] != enabled {
		if enabled == "true" {
			appendAppEvent(state, "info", "Mode", "开启 TUN 模式")
		} else {
			appendAppEvent(state, "info", "Mode", "关闭 TUN 模式")
		}
	}
	if enabled, present := next["dns-server-enabled"]; present {
		action := "stop"
		if enabled == "true" {
			action = "start"
		}
		if dnsErr := appDnsAction(action); dnsErr != nil && !state.testMode {
			appendAppEvent(state, "warn", "DNS", "Rover DNS 操作失败: "+dnsErr.Error())
		}
	}
	if configChanged {
		requestConfigRefresh(state)
	}
	return nil
}

// appResetTestState gives TSX cases an isolated, deterministic private store.
// It is intentionally unavailable to the production UI.
func appResetTestState() error {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.db == nil {
		return errors.New("数据库尚未打开")
	}
	if !active.testMode {
		return errors.New("仅测试模式可重置数据")
	}
	active.testServiceInstalled = false
	active.testServiceRunning = false
	active.testDNSRunning = false
	active.testSystemProxy = false
	active.testTunMode = false
	active.testDownloadDelay = 0
	active.testNetworkCheckCount = 0
	active.testStats = ""
	active.configEvents = nil
	// A fresh test state opens on the default dashboard page; without this the
	// previously remembered page leaks into the next TSX test and its initial
	// page assertions wait on the wrong screen.
	active.lastPage = ""
	// The kernel start/restart checks require an existing config file and a
	// binary path. Test mode never launches a process, so a placeholder is enough.
	if strings.TrimSpace(active.configPath) == "" {
		active.configPath = filepath.Join(filepath.Dir(active.db.Path()), "config.json")
	}
	if _, err := os.Stat(active.configPath); err != nil {
		if err := os.MkdirAll(filepath.Dir(active.configPath), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(active.configPath, []byte("{}\n"), 0600); err != nil {
			return err
		}
	}
	if strings.TrimSpace(active.binaryPath) == "" {
		active.binaryPath = active.configPath
		active.testBinaryPlaceholder = true
	}
	return active.db.ResetSample()
}

// appSetTestKernelLog points the kernel log reader at a throwaway file with
// the given content so TSX tests can exercise log search without a kernel.
func appSetTestKernelLog(content string) error {
	mu.Lock()
	state := active
	if state == nil || state.db == nil {
		mu.Unlock()
		return errors.New("数据库尚未打开")
	}
	if !state.testMode {
		mu.Unlock()
		return errors.New("仅测试模式可写入内核日志")
	}
	path := filepath.Join(filepath.Dir(state.db.Path()), "test-sing-box.log")
	defer mu.Unlock()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return err
	}
	state.logPath = path
	state.logLineSnapshot = 0
	// Test pages do not run the production log collector. Seed the same
	// bounded tail synchronously, like the proxy and connection fixtures.
	if state.runtime == nil {
		state.runtime = &runtimeData{}
	}
	state.runtime.mu.Lock()
	state.runtime.logs = readRuntimeLogs(path, 240)
	state.runtime.mu.Unlock()
	return nil
}

// appTestNetworkCheckCount reports how many exit-IP checks the UI requested so
// TSX tests can assert the dashboard only auto-detects on entering the page.
func appTestNetworkCheckCount() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || !active.testMode {
		return "", errors.New("仅测试模式可用")
	}
	return strconv.Itoa(active.testNetworkCheckCount), nil
}

// appSetTestProxies feeds the proxy list the snapshot serves so TSX tests can
// exercise the proxies page without a running Clash API. Test mode only.
func appSetTestProxies(body string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	if !state.testMode {
		return errors.New("仅测试模式可写入代理")
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		return errors.New("代理数据格式错误")
	}
	if state.runtime == nil {
		state.runtime = &runtimeData{}
	}
	state.runtime.mu.Lock()
	state.runtime.proxies = cloneRecords(items)
	state.runtime.mu.Unlock()
	return nil
}

// appSetTestDownloadDelay makes async subscription/rule-provider refreshes wait
// in test mode so TSX tests can assert the loading animation is visible.
func appSetTestDownloadDelay(ms string) error {
	value, err := strconv.Atoi(strings.TrimSpace(ms))
	if err != nil || value < 0 {
		return errors.New("无效的下载延迟")
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || !active.testMode {
		return errors.New("仅测试模式可设置下载延迟")
	}
	active.testDownloadDelay = time.Duration(value) * time.Millisecond
	return nil
}

// appSetTestConnections feeds the connection list the snapshot serves so TSX
// tests can exercise live pages without a running Clash API. Test mode only.
func appSetTestConnections(body string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	if !state.testMode {
		return errors.New("仅测试模式可写入连接")
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		return errors.New("连接数据格式错误")
	}
	if state.runtime == nil {
		state.runtime = &runtimeData{}
	}
	state.runtime.mu.Lock()
	state.runtime.connections = cloneRecords(items)
	state.runtime.mu.Unlock()
	return nil
}

func appRuntimeAction(action string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return errors.New("数据库尚未打开")
	}
	switch action {
	case "refresh":
		refreshRuntime(state, true)
		return nil
	case "clearLogs":
		if state.testMode {
			if state.runtime != nil {
				state.runtime.mu.Lock()
				state.runtime.logs = nil
				state.runtime.mu.Unlock()
			}
			return nil
		}
		// A refresh already reading the old tail must publish before we clear it.
		if state.runtime != nil {
			state.runtime.refreshMu.Lock()
			defer state.runtime.refreshMu.Unlock()
		}
		runtimeLogMu.Lock()
		err := os.WriteFile(state.logPath, nil, 0600)
		serviceLog := filepath.Join(filepath.Dir(state.configPath), "sing-box.log")
		if file, openErr := os.OpenFile(serviceLog, os.O_WRONLY|os.O_TRUNC, 0600); openErr == nil {
			err = errors.Join(err, file.Close())
		} else if !os.IsNotExist(openErr) {
			err = errors.Join(err, openErr)
		}
		runtimeLogMu.Unlock()
		if err != nil {
			return err
		}
		if state.runtime != nil {
			state.runtime.mu.Lock()
			state.runtime.logs = nil
			state.runtime.mu.Unlock()
		}
		return nil
	case "start":
		return appSetRunning(true)
	case "stop":
		return appSetRunning(false)
	case "reload":
		return reloadRunningKernel(state)
	case "service-start", "service-stop":
		return appServiceAction(strings.TrimPrefix(action, "service-"))
	default:
		return errors.New("未知运行操作")
	}
}

// appSetRuntimePage is called by the UI when a page becomes active. Runtime
// detail collection is demand-driven so an idle dashboard does not retain or
// repeatedly decode proxy, connection, and log lists.
func appSetRuntimePage(page string) error {
	mu.Lock()
	state := active
	defer mu.Unlock()
	if state == nil {
		return errors.New("运行时尚未初始化")
	}
	if validShellPage(page) {
		state.lastPage = page
	}
	// Fixtures supply their own data without a running kernel or background I/O.
	if state.testMode && !state.testLiveDetails {
		return nil
	}
	if state.runtime == nil || state.runtimeCtx == nil {
		return nil
	}
	ctx := state.runtime.setPage(state.runtimeCtx, page)
	if ctx == nil {
		return nil
	}
	if page == "connections" {
		go websocketLoop(ctx, state)
	}
	if page == "dashboard" {
		// 实时流量曲线只服务仪表盘：页面切换时 ctx 取消，循环随之退出。
		go trafficWebSocketLoop(ctx, state)
	}
	if page == "logs" || page == "connections" {
		go livePageLoop(ctx, state, page)
	}
	return nil
}

func validShellPage(page string) bool {
	switch page {
	case "dashboard", "proxies", "profiles", "logs", "connections", "stats", "policies", "dns", "providers", "settings":
		return true
	}
	return false
}

// appInitialPage returns the page the freshly mounted shell should show.
func appInitialPage() string {
	mu.Lock()
	state := active
	defer mu.Unlock()
	if state != nil && validShellPage(state.lastPage) {
		return state.lastPage
	}
	return "dashboard"
}

// rememberShellPage records a tray command that chooses a page without the
// shell mounted.
func rememberShellPage(page string) {
	if !validShellPage(page) {
		return
	}
	mu.Lock()
	if active != nil {
		active.lastPage = page
	}
	mu.Unlock()
}
func appAddSubscription(urlText string) error { return appAddNamedSubscription(urlText, "") }

func subscriptionUserAgent(state *appState) string {
	value := strings.TrimSpace(runtimeSettings(state)["subscription-user-agent"])
	if value == "" {
		return "clash-verge/v2.4.2"
	}
	return value
}

func fetchSubscription(urlText, userAgent string) (string, map[string]any, error) {
	req, err := http.NewRequest(http.MethodGet, urlText, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil, err
	}
	content, err := validateProfileContent(stripBOM(string(body)))
	if err != nil {
		return "", nil, err
	}
	return content, parseSubscriptionUserinfo(resp.Header.Get("subscription-userinfo")), nil
}

func appAddNamedSubscription(urlText, name string) error {
	urlText = strings.TrimSpace(urlText)
	if urlText == "" {
		return errors.New("订阅地址不能为空")
	}
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	ua := subscriptionUserAgent(state)
	content, info, err := fetchSubscription(urlText, ua)
	if err != nil {
		return err
	}
	parsedURL, _ := url.Parse(urlText)
	baseName := strings.TrimSpace(name)
	if baseName == "" {
		if parsedURL != nil && parsedURL.Hostname() != "" {
			baseName = parsedURL.Hostname()
		} else {
			baseName = "New Profile"
		}
	}
	mu.Lock()
	defer mu.Unlock()
	id := state.db.NewID()
	if _, err := writeManagedProfile(state, id, []byte(content)); err != nil {
		return err
	}
	records := state.db.Records("profiles")
	for _, record := range records {
		if strings.TrimSpace(stringValue(record["name"])) == baseName {
			baseName = uniqueProfileName(state.db, baseName)
			break
		}
	}
	item := map[string]any{
		"id": id, "name": baseName, "type": "remote", "url": urlText,
		"path": "profiles/profile_" + id, "last_update": nowISO(),
	}
	if info != nil {
		item["subscriptionUserinfo"] = info
	}
	records = append(records, item)
	if err := state.db.SetProfiles(records); err != nil {
		return err
	}
	recordProfileRefreshLocked(state, id)
	requestConfigRefresh(state)
	return nil
}

func appSaveProfileContent(id, body string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	content, err := validateProfileContent(stripBOM(body))
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	records := state.db.Records("profiles")
	for _, item := range records {
		if stringValue(item["id"]) != id {
			continue
		}
		path, err := writeManagedProfile(state, id, []byte(content))
		if err != nil {
			return err
		}
		item["path"] = path
		item["last_update"] = nowISO()
		if err := state.db.SetProfiles(records); err != nil {
			return err
		}
		requestConfigRefresh(state)
		return nil
	}
	return errors.New("订阅不存在")
}

func appSaveConnectionRule(body string) error {
	var payload struct {
		Name    string `json:"name"`
		Host    string `json:"host"`
		IP      string `json:"ip"`
		Process string `json:"process"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return errors.New("连接规则数据格式错误")
	}
	name := strings.TrimSpace(payload.Name)
	if name == "" {
		return errors.New("规则名称不能为空")
	}
	rules := map[string]any{"outbound": store.FinalSelector}
	host := strings.TrimSpace(payload.Host)
	if host != "" && net.ParseIP(host) == nil {
		rules["domain"] = []string{host}
	} else {
		if host == "" {
			host = strings.TrimSpace(payload.IP)
		}
		if ip := net.ParseIP(host); ip != nil {
			prefix := "/128"
			if ip.To4() != nil {
				prefix = "/32"
			}
			rules["ip_cidr"] = []string{ip.String() + prefix}
		}
	}
	if process := strings.TrimSpace(payload.Process); process != "" {
		rules["process_name"] = []string{filepath.Base(process)}
	}
	if len(rules) == 1 {
		return errors.New("连接没有可提取的进程、域名或 IP")
	}
	mu.Lock()
	defer mu.Unlock()
	state := active
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	raw, _ := json.Marshal(rules)
	_, err := state.db.Save("", store.Form{Kind: "raw", Name: name, RawJSON: string(raw)})
	if err == nil {
		requestConfigRefresh(state)
	}
	return err
}

func appProfileContent(id string) (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	for _, item := range state.db.Records("profiles") {
		if fmt.Sprint(item["id"]) != id {
			continue
		}
		path := appDataPath(state.db, stringValue(item["path"]))
		if path == "" {
			path = filepath.Join(state.db.DataDir(), "profiles", "profile_"+id)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return "", errors.New("订阅尚未下载")
		}
		return stripBOM(string(body)), nil
	}
	return "", errors.New("订阅不存在")
}

// appAddNamedSubscriptionAsync runs the subscription download on its own
// goroutine so the TSX binding returns a Promise and the UI can animate a
// loading state while the remote file downloads.
func appAddNamedSubscriptionAsync(ctx context.Context, urlText, name string) error {
	_ = ctx
	return appAddNamedSubscription(urlText, name)
}

// appRefreshSubscriptionAsync keeps the profiles page responsive while the
// subscription downloads (leading ctx -> Promise).
func appRefreshSubscriptionAsync(ctx context.Context, id string) error {
	_ = ctx
	waitTestDownloadDelay()
	return appRefreshSubscription(id)
}

func appRefreshSubscription(id string) error {
	if err := refreshSubscriptionContent(id); err != nil {
		return err
	}
	mu.Lock()
	state := active
	mu.Unlock()
	requestConfigRefresh(state)
	return nil
}

// refreshSubscriptionContent updates one remote profile without triggering a
// config regeneration; scheduler and config import batch the refresh instead.
func refreshSubscriptionContent(id string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return errors.New("数据库尚未打开")
	}
	mu.Lock()
	var urlText string
	found := false
	for _, item := range state.db.Records("profiles") {
		if fmt.Sprint(item["id"]) != id {
			continue
		}
		found = true
		urlText = strings.TrimSpace(stringValue(item["url"]))
		break
	}
	mu.Unlock()
	if !found {
		return errors.New("未找到订阅")
	}
	if urlText == "" {
		return errors.New("订阅没有 URL")
	}
	ua := subscriptionUserAgent(state)
	content, info, err := fetchSubscription(urlText, ua)
	if err != nil {
		return fmt.Errorf("更新失败: %w", err)
	}
	mu.Lock()
	defer mu.Unlock()
	current := state.db.Records("profiles")
	for _, p := range current {
		if fmt.Sprint(p["id"]) != id {
			continue
		}
		path, err := writeManagedProfile(state, id, []byte(content))
		if err != nil {
			return err
		}
		p["path"] = path
		p["last_update"] = nowISO()
		if info != nil {
			p["subscriptionUserinfo"] = info
		}
		if err := state.db.SetProfiles(current); err != nil {
			return err
		}
		recordProfileRefreshLocked(state, id)
		return nil
	}
	return errors.New("未找到订阅")
}

func writeManagedProfile(state *appState, id string, body []byte) (string, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\\:`) {
		return "", errors.New("无效的订阅 ID")
	}
	rel := filepath.Join("profiles", "profile_"+id)
	path := appDataPath(state.db, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(filepath.Dir(path), "profile-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(body)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}
func appSelectProxy(group, proxy string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return errors.New("数据库尚未打开")
	}
	if err := runtimeSelectProxy(state, group, proxy); err != nil {
		appendAppEvent(state, "error", "Proxy", "切换节点失败 ("+group+" -> "+proxy+"): "+err.Error())
		return err
	}
	mu.Lock()
	selected := parseProxySelections(state.db.Setting("proxy-selections", ""))
	selected[group] = proxy
	data, _ := json.Marshal(selected)
	err := state.db.SetSetting("proxy-selections", string(data))
	mu.Unlock()
	if err != nil {
		appendAppEvent(state, "error", "Proxy", "保存节点选择失败 ("+group+" -> "+proxy+"): "+err.Error())
		return err
	}
	appendAppEvent(state, "info", "Proxy", "切换节点: "+group+" -> "+proxy)
	return nil
}
func appCloseConnection(id string) error {
	mu.Lock()
	state := active
	mu.Unlock()
	return runtimeCloseConnection(state, id)
}
func appCloseAllConnections() error {
	mu.Lock()
	state := active
	mu.Unlock()
	return runtimeCloseAllConnections(state)
}

func fetchRuleProviderBytes(urlText string) ([]byte, error) {
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Get(urlText)
	if err != nil {
		return nil, fmt.Errorf("Download failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Download failed: HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// appDownloadRuleProviderAsync keeps the rule providers page responsive while a
// remote rule set downloads and converts (leading ctx -> Promise).
func appDownloadRuleProviderAsync(ctx context.Context, id string) error {
	_ = ctx
	waitTestDownloadDelay()
	return appDownloadRuleProvider(id)
}

func appDownloadRuleProvider(id string) error {
	if err := downloadRuleProviderContent(id); err != nil {
		return err
	}
	mu.Lock()
	state := active
	mu.Unlock()
	requestConfigRefresh(state)
	return nil
}

// downloadRuleProviderContent downloads one provider without triggering a
// config regeneration; scheduler and download-all batch the refresh instead.
func downloadRuleProviderContent(id string) error {
	mu.Lock()
	state := active
	if state == nil || state.db == nil {
		mu.Unlock()
		return errors.New("数据库尚未打开")
	}
	var target map[string]any
	for _, item := range state.db.ProviderRecords() {
		if stringValue(item["id"]) == id {
			target = item
			break
		}
	}
	mu.Unlock()
	if target == nil {
		return errors.New("未找到规则集")
	}
	urlText := strings.TrimSpace(stringValue(target["url"]))
	if urlText == "" {
		return errors.New("规则集没有 URL")
	}
	providerType := stringValue(target["type"])
	if providerType == "" {
		providerType = "clash"
	}
	data, err := fetchRuleProviderBytes(urlText)
	if err != nil {
		return err
	}
	path, err := downloadAndConvertRuleSet(state, id, urlText, providerType, data)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	current := state.db.ProviderRecords()
	for j, provider := range current {
		if stringValue(provider["id"]) == id {
			current[j]["path"] = relativeProfilePath(state.db, path)
			current[j]["last_update"] = nowISO()
			if err := state.db.SetProviders(current); err != nil {
				return err
			}
			recordProviderRefreshLocked(state, id)
			return nil
		}
	}
	return errors.New("未找到规则集")
}

func appRuleProviderContent(id string) (string, error) {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	for _, item := range state.db.ProviderRecords() {
		if stringValue(item["id"]) != id {
			continue
		}
		if stringValue(item["type"]) == "local" {
			if logical := mapValue(item["logical_rule"]); logical != nil {
				body, err := json.MarshalIndent(logical, "", "  ")
				if err != nil {
					return "", err
				}
				encoded, _ := json.Marshal(map[string]any{"content": string(body), "error": ""})
				return string(encoded), nil
			}
		}
		path := appDataPath(state.db, stringValue(item["path"]))
		if path == "" {
			return "", errors.New("规则集文件不存在，请刷新以下载")
		}
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			return "", errors.New("规则集文件不存在，请刷新以下载")
		}
		payload := map[string]any{"content": nil, "error": ""}
		if strings.EqualFold(filepath.Ext(path), ".srs") {
			binary := strings.TrimSpace(state.binaryPath)
			if state.testMode && state.testBinaryPlaceholder {
				binary = ""
			}
			if binary == "" {
				payload["error"] = "sing-box binary not found"
			} else if info, statErr := os.Stat(binary); statErr != nil || info.IsDir() {
				payload["error"] = "sing-box binary not found"
			} else if text, err := decompileRuleSet(binary, path); err != nil {
				payload["error"] = err.Error()
			} else {
				payload["content"] = text
			}
		} else if body, err := os.ReadFile(path); err != nil {
			payload["error"] = err.Error()
		} else {
			payload["content"] = string(body)
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		return string(encoded), nil
	}
	return "", errors.New("未找到规则集")
}

func appSaveRuleProvider(body string) error {
	var item map[string]any
	if err := json.Unmarshal([]byte(body), &item); err != nil {
		return errors.New("规则集数据格式错误")
	}
	name := strings.TrimSpace(stringValue(item["name"]))
	if name == "" {
		return errors.New("规则集名称不能为空")
	}
	typeName := stringValue(item["type"])
	if typeName == "" {
		typeName = "clash"
	}
	enabled := true
	if value, ok := item["enabled"].(bool); ok {
		enabled = value
	}
	id := strings.TrimSpace(stringValue(item["id"]))
	logical := mapValue(item["logical_rule"])
	hasLogic := logical != nil && len(sliceValue(logical["rules"])) > 0

	if typeName == "local" {
		if id == "" && !hasLogic {
			return errors.New("本地规则集必须包含至少一条规则")
		}
		mu.Lock()
		defer mu.Unlock()
		if active == nil || active.db == nil {
			return errors.New("数据库尚未打开")
		}
		state := active
		records := state.db.ProviderRecords()
		index := -1
		if id != "" {
			for i, record := range records {
				if stringValue(record["id"]) == id {
					index = i
					break
				}
			}
		}
		if index >= 0 {
			records[index]["name"] = name
			if hasLogic {
				path, err := compileLocalRuleSetFromLogic(state, id, logical)
				if err != nil {
					return err
				}
				records[index]["logical_rule"] = logical
				if path != "" {
					records[index]["path"] = relativeProfilePath(state.db, path)
				}
				records[index]["last_update"] = nowISO()
			}
			if err := state.db.SetProviders(records); err != nil {
				return err
			}
			requestConfigRefresh(state)
			return nil
		}
		newID := id
		if newID == "" {
			newID = state.db.NewID()
		}
		record := map[string]any{"id": newID, "name": name, "url": "", "type": "local", "enabled": enabled}
		records = append(records, record)
		if err := state.db.SetProviders(records); err != nil {
			return err
		}
		if hasLogic {
			path, err := compileLocalRuleSetFromLogic(state, newID, logical)
			if err != nil {
				return err
			}
			records[len(records)-1]["logical_rule"] = logical
			if path != "" {
				records[len(records)-1]["path"] = relativeProfilePath(state.db, path)
			}
			records[len(records)-1]["last_update"] = nowISO()
			if err := state.db.SetProviders(records); err != nil {
				return err
			}
		}
		requestConfigRefresh(state)
		return nil
	}

	urlText := strings.TrimSpace(stringValue(item["url"]))
	if urlText == "" {
		return errors.New("远程规则集 URL 不能为空")
	}
	mu.Lock()
	state := active
	if state == nil || state.db == nil {
		mu.Unlock()
		return errors.New("数据库尚未打开")
	}
	records := state.db.ProviderRecords()
	if id != "" {
		for i, record := range records {
			if stringValue(record["id"]) == id {
				records[i]["name"] = name
				records[i]["url"] = urlText
				records[i]["type"] = typeName
				err := state.db.SetProviders(records)
				mu.Unlock()
				if err == nil {
					requestConfigRefresh(state)
				}
				return err
			}
		}
		// NSGo pages allocate an id client-side for new providers.
		record := map[string]any{"id": id, "name": name, "url": urlText, "type": typeName, "enabled": enabled}
		if path := stringValue(item["path"]); path != "" {
			record["path"] = relativeProfilePath(state.db, path)
		}
		if update := stringValue(item["last_update"]); update != "" {
			record["last_update"] = update
		}
		if logical != nil {
			record["logical_rule"] = logical
		}
		records = append(records, record)
		err := state.db.SetProviders(records)
		mu.Unlock()
		if err == nil {
			requestConfigRefresh(state)
		}
		return err
	}
	mu.Unlock()

	// Tauri allocates the id, downloads/converts, then adds the provider.
	newID := state.db.NewID()
	data, err := fetchRuleProviderBytes(urlText)
	if err != nil {
		return err
	}
	path, err := downloadAndConvertRuleSet(state, newID, urlText, typeName, data)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	records = state.db.ProviderRecords()
	record := map[string]any{
		"id": newID, "name": name, "url": urlText, "type": typeName, "enabled": enabled,
		"path": relativeProfilePath(state.db, path), "last_update": nowISO(),
	}
	records = append(records, record)
	if err := state.db.SetProviders(records); err != nil {
		return err
	}
	clearSchedulerTimersLocked(state)
	requestConfigRefresh(state)
	return nil
}

func appServiceAction(action string) error {
	mu.Lock()
	state := active
	if active != nil && active.testMode {
		defer mu.Unlock()
		switch action {
		case "install":
			active.testServiceInstalled = true
		case "uninstall":
			active.testServiceInstalled = false
			active.testServiceRunning = false
			active.testDNSRunning = false
			active.testTunMode = false
			_ = active.db.SetSetting("dashboard-tun-mode", "false")
		case "start":
			if !active.testServiceInstalled {
				return errors.New("RoverService 未安装")
			}
			active.testServiceRunning = true
		case "stop":
			active.testServiceRunning = false
		case "status":
		default:
			return errors.New("未知服务操作")
		}
		return nil
	}
	mu.Unlock()
	if state == nil {
		return errors.New("数据库尚未打开")
	}
	binary := serviceBinaryPath()
	refreshStatus := func() {
		if state.runtime != nil {
			state.runtime.refreshServiceStatus()
		}
	}
	switch action {
	case "install":
		err := installService(binary)
		if errors.Is(err, errElevationCanceled) {
			return nil
		}
		if err == nil {
			// 安装命令成功后 launchd/Windows Service 可能还在创建 socket，
			// 等待就绪再返回，避免紧接着开启 TUN 时误判服务未启动。
			waitForServiceAvailable(15 * time.Second)
		}
		refreshStatus()
		// Tauri syncs DNS and regenerates config after roverservice:install succeeds.
		if err == nil {
			go func() { _ = appSyncDNS() }()
			requestConfigRefresh(state)
		}
		return err
	case "uninstall":
		if serviceAvailable() {
			if _, err := serviceInstance("/singbox/status", "configPath", state.configPath, false); err != nil {
				return err
			}
			certDir := filepath.Join(filepath.Dir(state.db.Path()), "dns")
			if _, err := serviceInstance("/dns/status", "cert_path", certDir, true); err != nil {
				return err
			}
		}
		err := uninstallService(binary)
		if errors.Is(err, errElevationCanceled) {
			return nil
		}
		refreshStatus()
		if err == nil {
			mu.Lock()
			_ = state.db.SetSetting("dashboard-tun-mode", "false")
			mu.Unlock()
			go func() { _ = appSyncDNS() }()
			requestConfigRefresh(state)
		}
		return err
	case "status":
		if !serviceAvailable() {
			return errors.New("RoverService 不可用")
		}
		return nil
	case "start", "stop":
		running := action == "start"
		state.configMu.Lock()
		state.kernelMu.Lock()
		err := setPrivilegedKernelRunning(state, running, true)
		state.kernelMu.Unlock()
		state.configMu.Unlock()
		op := "关闭内核"
		if running {
			op = "开启内核"
		}
		if err != nil {
			appendAppEvent(state, "error", "Kernel", op+"失败 (特权服务): "+err.Error())
		} else {
			appendAppEvent(state, "info", "Kernel", op+"成功 (特权服务)")
		}
		return err
	default:
		return errors.New("未知服务操作")
	}
}
func appSystemProxy(enable bool) error {
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil {
		return errors.New("数据库尚未打开")
	}
	if state.testMode {
		mu.Lock()
		state.testSystemProxy = enable
		mu.Unlock()
		return nil
	}
	mu.Lock()
	port := mustPort(state.db.Setting("mixed-port", "7890"))
	mu.Unlock()
	err := setSystemProxy(enable, "127.0.0.1", port)
	if err != nil {
		appendAppEvent(state, "error", "Proxy", "切换系统代理失败: "+err.Error())
		return err
	}
	if enable {
		appendAppEvent(state, "info", "Proxy", "开启系统代理")
	} else {
		appendAppEvent(state, "info", "Proxy", "关闭系统代理")
	}
	return nil
}
func appTunMode(enable bool) error {
	mu.Lock()
	state := active
	if state == nil {
		mu.Unlock()
		return errors.New("数据库尚未打开")
	}
	if state.testMode {
		if enable && !state.testServiceInstalled {
			mu.Unlock()
			return errors.New("启用 TUN 前需要先安装 RoverService")
		}
		state.testTunMode = enable
		mu.Unlock()
		return nil
	}
	mu.Unlock()
	mu.Lock()
	previous := state.db.Setting("dashboard-tun-mode", "false") == "true"
	mu.Unlock()
	if previous == enable {
		return nil
	}
	// 对齐 Electron：开启 TUN 只校验 helper 是否已安装（plist / 可执行文件），
	// 不以 socket 探测为前置条件；服务就绪由安装后的等待保证，配置刷新时再启动内核。
	if enable && !serviceBinaryInstalled() {
		err := errors.New("启用 TUN 前需要先安装 RoverService")
		appendAppEvent(state, "error", "Mode", "开启 TUN 模式失败: "+err.Error())
		return err
	}
	mu.Lock()
	err := state.db.SetSetting("dashboard-tun-mode", strconv.FormatBool(enable))
	mu.Unlock()
	if err != nil {
		appendAppEvent(state, "error", "Mode", "切换 TUN 模式失败: "+err.Error())
		return err
	}
	if enable {
		appendAppEvent(state, "info", "Mode", "开启 TUN 模式")
	} else {
		appendAppEvent(state, "info", "Mode", "关闭 TUN 模式")
	}
	// Tauri saves the setting then calls generateConfig: config.json is
	// rewritten and a running kernel restarts into the new mode.
	requestConfigRefresh(state)
	return nil
}
func mustPort(value string) int {
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return 7890
	}
	return port
}
func appExportConfig(target string) (string, error) {
	if strings.TrimSpace(target) == "" {
		path, err := chooseBackupFile(true)
		if err != nil || path == "" {
			return "", err
		}
		target = path
		if filepath.Ext(target) == "" {
			target += ".zip"
		}
	}
	mu.Lock()
	state := active
	mu.Unlock()
	if err := exportRuntimeConfig(state, target); err != nil {
		return "", err
	}
	return target, nil
}
func appImportConfig(source string) (string, error) {
	if strings.TrimSpace(source) == "" {
		path, err := chooseBackupFile(false)
		if err != nil || path == "" {
			return "", err
		}
		source = path
	}
	mu.Lock()
	state := active
	mu.Unlock()
	if state == nil || state.db == nil {
		return "", errors.New("数据库尚未打开")
	}
	appendAppEvent(state, "info", "Config", "开始导入配置: "+filepath.Base(source))
	if err := importRuntimeConfig(state, source); err != nil {
		appendAppEvent(state, "error", "Config", "导入配置失败: "+err.Error())
		return "", err
	}
	resetSchedulerTimers(state)
	noteConfigEvent("generate-start")
	noteConfigEvent("import-step")
	// Tauri imports then re-downloads every remote subscription before the
	// renderer regenerates the global config.
	profiles := state.db.Records("profiles")
	remoteIDs := []string{}
	for _, profile := range profiles {
		if stringValue(profile["type"]) != "remote" {
			continue
		}
		id := stringValue(profile["id"])
		if id == "" || strings.TrimSpace(stringValue(profile["url"])) == "" {
			continue
		}
		remoteIDs = append(remoteIDs, id)
	}
	if len(remoteIDs) > 0 {
		var wg sync.WaitGroup
		for _, id := range remoteIDs {
			wg.Add(1)
			go func(profileID string) {
				defer wg.Done()
				if err := refreshSubscriptionContent(profileID); err != nil {
					appendAppEvent(state, "warn", "Profile", "导入配置后更新订阅失败 ("+profileID+"): "+err.Error())
				}
			}(id)
		}
		wg.Wait()
	}
	noteConfigEvent("import-step")
	noteConfigEvent("generate-end")
	if len(profiles) > 0 {
		// Tauri's import_config emits profile-updated("__import__") and the
		// renderer then regenerates + writes config.json.
		requestConfigRefresh(state)
	}
	appendAppEvent(state, "info", "Config", fmt.Sprintf("导入配置完成: %s (配置档案 %d 个)", filepath.Base(source), len(profiles)))
	return source, nil
}

func decodeIDs(body string) ([]string, error) {
	var ids []string
	if err := json.Unmarshal([]byte(body), &ids); err != nil {
		return nil, fmt.Errorf("策略列表格式错误：%w", err)
	}
	return ids, nil
}

// 以下带 leading ctx 的版本让绑定返回 Promise，调用在独立 goroutine 上执行，
// 把网络请求、进程调用、系统对话框、注册表读取与配置生成移出 UI 线程。
func appSnapshotAsync(ctx context.Context) (string, error) {
	_ = ctx
	return appSnapshot()
}

func appNetworkInterfacesAsync(ctx context.Context) ([]map[string]any, error) {
	_ = ctx
	return appNetworkInterfaces()
}

func appGetAutoLaunchAsync(ctx context.Context) (bool, error) {
	_ = ctx
	return appGetAutoLaunch()
}

func appSetAutoLaunchAsync(ctx context.Context, enable bool) error {
	_ = ctx
	return appSetAutoLaunch(enable)
}

func appConfigAsync(ctx context.Context, scene string) (string, error) {
	_ = ctx
	return appConfig(scene)
}

func appChooseFileAsync(ctx context.Context, mode string) (string, error) {
	_ = ctx
	return chooseFile(mode)
}

func appImportLocalProfileAsync(ctx context.Context, path string) error {
	_ = ctx
	return appImportLocalProfile(path)
}

func appProfileNodesAsync(ctx context.Context, id string) ([]map[string]any, error) {
	_ = ctx
	return appProfileNodes(id)
}

func appProfileContentAsync(ctx context.Context, id string) (string, error) {
	_ = ctx
	return appProfileContent(id)
}

func appSaveProfileContentAsync(ctx context.Context, id, body string) error {
	_ = ctx
	return appSaveProfileContent(id, body)
}

func appRuleProviderContentAsync(ctx context.Context, id string) (string, error) {
	_ = ctx
	return appRuleProviderContent(id)
}

func appSaveProviderLogicAsync(ctx context.Context, body string) error {
	_ = ctx
	return appSaveProviderLogic(body)
}

func appRuleSetGroupsAsync(ctx context.Context) (string, error) {
	_ = ctx
	return appRuleSetGroups()
}

func appExportConfigAsync(ctx context.Context, target string) (string, error) {
	_ = ctx
	return appExportConfig(target)
}

func appImportConfigAsync(ctx context.Context, source string) (string, error) {
	_ = ctx
	return appImportConfig(source)
}

func appServiceActionAsync(ctx context.Context, action string) error {
	_ = ctx
	return appServiceAction(action)
}

func appSystemProxyAsync(ctx context.Context, enable bool) error {
	_ = ctx
	return appSystemProxy(enable)
}

func appTunModeAsync(ctx context.Context, enable bool) error {
	_ = ctx
	return appTunMode(enable)
}

func appRuntimeActionAsync(ctx context.Context, action string) error {
	_ = ctx
	return appRuntimeAction(action)
}

func appSelectProxyAsync(ctx context.Context, group, proxy string) error {
	_ = ctx
	return appSelectProxy(group, proxy)
}

func appCloseConnectionAsync(ctx context.Context, id string) error {
	_ = ctx
	return appCloseConnection(id)
}

func appCloseAllConnectionsAsync(ctx context.Context) error {
	_ = ctx
	return appCloseAllConnections()
}

func appOpenDataDirectoryAsync(ctx context.Context) error {
	_ = ctx
	return appOpenDataDirectory()
}

func appOpenProjectWebsiteAsync(ctx context.Context) error {
	_ = ctx
	return appOpenProjectWebsite()
}

func appDnsServerRefsAsync(ctx context.Context, id string) ([]map[string]any, error) {
	_ = ctx
	return appDnsServerRefs(id)
}

// 策略页的写操作同样放到后台 goroutine：模板导入会读取模板与规则集文件，
// 批量启停/删除可能涉及较多记录，都不应占用 UI 线程。
func savePolicyAsync(ctx context.Context, inputJSON string) error {
	_ = ctx
	return savePolicy(inputJSON)
}

func togglePolicyAsync(ctx context.Context, id string) error {
	_ = ctx
	return togglePolicy(id)
}

func setPoliciesEnabledAsync(ctx context.Context, idsJSON string, enabled bool) error {
	_ = ctx
	return setPoliciesEnabled(idsJSON, enabled)
}

func removePoliciesAsync(ctx context.Context, idsJSON string) error {
	_ = ctx
	return removePolicies(idsJSON)
}

func movePolicyAsync(ctx context.Context, id, visibleJSON string, index int) error {
	_ = ctx
	return movePolicy(id, visibleJSON, index)
}

func setFinalOutboundAsync(ctx context.Context, value string) error {
	_ = ctx
	return setFinalOutbound(value)
}

func applyTemplateAsync(ctx context.Context, name string) (string, error) {
	_ = ctx
	return applyTemplate(name)
}

func importPresetProvidersAsync(ctx context.Context, idsJSON string) (string, error) {
	_ = ctx
	return appImportPresetProviders(idsJSON)
}

func init() {
	tsx.RegisterFunctions("app/rover", map[string]any{
		"snapshot":             appSnapshot,
		"snapshotAsync":        appSnapshotAsync,
		"pageSnapshot":         pageSnapshot,
		"pageSnapshotAsync":    pageSnapshotAsync,
		"statsSnapshot":        appStatsSnapshotAsync,
		"nextLiveSnapshot":     nextLiveSnapshot,
		"setSetting":           appSetSetting,
		"saveSettings":         appSaveSettings,
		"setAutoLaunch":        appSetAutoLaunchAsync,
		"getAutoLaunch":        appGetAutoLaunchAsync,
		"resetTestState":       appResetTestState,
		"setTestConnections":   appSetTestConnections,
		"setTestProxies":       appSetTestProxies,
		"setTestStats":         appSetTestStats,
		"setTestDownloadDelay": appSetTestDownloadDelay,
		"setTestKernelLog":     appSetTestKernelLog,
		"networkCheckCount":    appTestNetworkCheckCount,
		"replaceCollection":    appReplaceCollection,
		"deleteCollection":     appDeleteCollection,
		"setRunning":           appSetRunningAsync,
		"restart":              appRestart,
		"config":               appConfigAsync,
		"serviceInstalled":     appServiceInstalled,
		"updateTray":           appUpdateTray,
		"registerTrayHandler":  appRegisterTrayHandler,
		"dnsStatus":            func() (string, error) { return appServiceEndpointStatus("/dns/status") },
		"singboxStatus":        func() (string, error) { return appServiceEndpointStatus("/singbox/status") },
		"installationStatus":   appInstallationStatus,
		"networkCheck":         appNetworkCheckAsync,
		"networkInterfaces":    appNetworkInterfacesAsync,
		"importLocalProfile":   appImportLocalProfileAsync,
		"chooseFile":           appChooseFileAsync,
		"profileNodes":         appProfileNodesAsync,
		"downloadAllProviders": appDownloadAllRuleProvidersAsync,
		"proxyLatency":         appProxyLatency,
		"saveProviderLogic":    appSaveProviderLogicAsync,
		"profileOrder":         appProfileOrder,
		"dnsServerRefs":        appDnsServerRefsAsync,
		"dnsAction":            appDnsAction,
		"buildInfo":            appBuildInfoAsync,
		"openDataDirectory":    appOpenDataDirectoryAsync,
		"openProjectWebsite":   appOpenProjectWebsiteAsync,
		"runtimeAction":        appRuntimeActionAsync,
		"setRuntimePage":       appSetRuntimePage,
		"initialPage":          appInitialPage,
		"serviceAction":        appServiceActionAsync,
		"systemProxy":          appSystemProxyAsync,
		"tunMode":              appTunModeAsync,
		"addSubscription":      appAddSubscription,
		"addNamedSubscription": appAddNamedSubscriptionAsync,
		"refreshSubscription":  appRefreshSubscriptionAsync,
		"profileContent":       appProfileContentAsync,
		"saveProfileContent":   appSaveProfileContentAsync,
		"ruleSetGroups":        appRuleSetGroupsAsync,
		"saveConnectionRule":   appSaveConnectionRule,
		"selectProxy":          appSelectProxyAsync,
		"closeConnection":      appCloseConnectionAsync,
		"closeAllConnections":  appCloseAllConnectionsAsync,
		"downloadRuleProvider": appDownloadRuleProviderAsync,
		"ruleProviderContent":  appRuleProviderContentAsync,
		"saveRuleProvider":     appSaveRuleProviderAsync,
		"exportConfig":         appExportConfigAsync,
		"importConfig":         appImportConfigAsync,
		"chooseSavePath":       func() (string, error) { return chooseFile("save") },
		"quit":                 appQuit,
		"takeAutoStart":        appTakeAutoStart,
		"isRunning":            appIsRunning,
		"startTime":            appStartTime,
		"writeConfig":          appWriteConfig,
		"configRules":          appConfigRules,
		"availableOutbounds":   appAvailableOutbounds,
		"logDir":               appLogDir,
		"logFiles":             appLogFiles,
		"clearAppLogs":         appClearAppLogs,
		"writeAppLog":          appWriteAppLog,
		"writeAppLogs":         appWriteAppLogs,
		"syncDNS":              appSyncDNS,
		"dataDir":              appDataDir,
		"activeConfig":         appActiveConfig,
		"presetRulesets":       appPresetRulesets,
		"templatePolicies":     appTemplatePolicies,
		"kernelLogLineCount":   appKernelLogLineCount,
		"readKernelLog":        appReadKernelLogAsync,
		"clearKernelLog":       appClearKernelLog,
		"launcherAvailable":    appLauncherAvailable,
		"launcherInstalled":    appLauncherInstalled,
		"installLauncher":      func() (string, error) { return appLauncherAction("install") },
		"uninstallLauncher":    func() (string, error) { return appLauncherAction("uninstall") },
		"runLauncher":          func() (string, error) { return appLauncherAction("run") },
		"profiles":             func() (string, error) { return collectionJSON("profiles") },
		"addProfile":           appAddProfile,
		"deleteProfile":        func(id string) error { return appDeleteCollection("profiles", id) },
		"getSetting":           appGetSetting,
		"allSettings":          appAllSettings,
		"updateProfile":        appUpdateProfileRecord,
		"profileInterval":      appProfileInterval,
		"ruleProviders":        func() (string, error) { return collectionJSON("ruleProviders") },
		"updateRuleProvider":   appUpdateRuleProvider,
		"deleteRuleProvider":   func(id string) error { return appDeleteCollection("ruleProviders", id) },
		"ruleProviderOrder":    func(body string) error { return appOrderCollection("ruleProviders", body) },
		"policies":             func() (string, error) { return collectionJSON("policies") },
		"addPolicy":            appAddPolicyRecord,
		"updatePolicy":         appUpdatePolicyRecord,
		"deletePolicy":         func(id string) error { return removePolicies("[" + strconv.Quote(id) + "]") },
		"addPolicies":          appAddPolicies,
		"policyOrder":          appPolicyOrder,
		"dnsPolicies":          func() (string, error) { return collectionJSON("dnsPolicies") },
		"addDnsPolicy":         func(body string) (string, error) { return appAddRecord("dnsPolicies", body) },
		"updateDnsPolicy":      func(id, body string) error { return appUpdateRecord("dnsPolicies", id, body) },
		"deleteDnsPolicy":      func(id string) error { return appDeleteCollection("dnsPolicies", id) },
		"dnsPolicyOrder":       appDNSPolicyOrder,
		"dnsServers":           func() (string, error) { return collectionJSON("dnsServers") },
		"addDnsServer":         func(body string) (string, error) { return appAddRecord("dnsServers", body) },
		"updateDnsServer":      func(id, body string) error { return appUpdateRecord("dnsServers", id, body) },
		"deleteDnsServer":      func(id string) error { return appDeleteCollection("dnsServers", id) },
		"toggleDnsServer":      appToggleDNSServer,
		"dnsServerOrder":       func(body string) error { return appOrderCollection("dnsServers", body) },
		"systemProxyStatus":    appSystemProxyStatus,
		"fetchIpDirect":        appFetchIPDirect,
		"configEvents":         appConfigEvents,
		"noteConfigEvent":      appNoteConfigEvent,
	})
	tsx.RegisterFunctions("app/policies", map[string]any{
		"snapshot":              snapshot,
		"templateList":          templateList,
		"savePolicy":            savePolicyAsync,
		"togglePolicy":          togglePolicyAsync,
		"setPoliciesEnabled":    setPoliciesEnabledAsync,
		"removePolicies":        removePoliciesAsync,
		"movePolicy":            movePolicyAsync,
		"setFinalOutbound":      setFinalOutboundAsync,
		"applyTemplate":         applyTemplateAsync,
		"importPresetProviders": importPresetProvidersAsync,
	})
}
