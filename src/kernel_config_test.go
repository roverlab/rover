package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/rover"
	"roverlab.dev/rover/nsgo-tsx-rover/internal/store"
)

func TestKernelConfigWithRealSingbox(t *testing.T) {
	st := freshState(t)
	if err := st.DB.ReplacePolicies(nil); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(st.DB.Path())
	st.SetConfigPath(filepath.Join(dir, "config.json"))
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("profile.yaml", `proxies:
  - {name: US demo, type: socks5, server: 127.0.0.1, port: 1080}
  - {name: JP demo, type: socks5, server: 127.0.0.1, port: 1081}
proxy-groups:
  - {name: Ignored, type: select, proxies: [US demo]}
`)
	if err := st.DB.SetProfiles([]map[string]any{{"id": "1", "name": "Fixture", "path": "profile.yaml"}}); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"api-url": "127.0.0.1:19090", "mixed-port": "17891", "allow-lan": "true", "global-group-rules": "All = select, US, JP\nUS = url-test, policy-regex-filter=^US\nJP = url-test, policy-regex-filter=^JP", "proxy-selections": `{"selector_out":"JP"}`, "hosts-override": `["192.0.2.51 local.test", "192.0.2.50 *.example.test"]`} {
		if err := st.DB.SetSetting(key, value); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := st.GenerateKernelConfig()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, each := range rover.SliceValue(cfg["outbounds"]) {
		o := rover.MapValue(each)
		out[rover.StringValue(o["tag"])] = o
	}
	if out["Fixture | JP demo"]["type"] != "socks" || out["selector_out"]["default"] != "JP" || len(rover.StringSlice(out["All"]["outbounds"])) != 2 || out["Ignored"] != nil {
		t.Fatalf("outbounds = %#v", out)
	}
	mixed := rover.MapValue(rover.SliceValue(cfg["inbounds"])[0])
	if mixed["listen_port"] != 17891 || mixed["listen"] != "0.0.0.0" {
		t.Fatalf("mixed = %#v", mixed)
	}
	binary := rover.FindSingboxBinary()
	if binary == "" {
		t.Skip("本地没有 sing-box，跳过内核配置校验")
	}
	if err := st.WriteGeneratedConfig(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "check", "-c", st.ConfigPath())
	cmd.Dir = dir
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sing-box check: %v\n%s", err, log)
	}
}

func TestGroupOptionsChainDNSAndTunConfig(t *testing.T) {
	st := freshState(t)
	dir := filepath.Dir(st.DB.Path())
	path := filepath.Join(dir, "group.yaml")
	if err := os.WriteFile(path, []byte(`proxies:
  - {name: US demo, type: socks5, server: 127.0.0.1, port: 1080}
  - {name: JP demo, type: socks5, server: 127.0.0.1, port: 1081}
`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.SetProfiles([]map[string]any{{"id": "fixture", "name": "Fixture", "path": path}}); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.SetProviders([]map[string]any{{"id": "localrules", "name": "Local", "enabled": true, "type": "local", "path": "rulesets/local.json"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "rulesets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rulesets", "local.json"), []byte(`{"version":3,"rules":[{"domain":["example.test"]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	_ = st.DB.SetSetting("global-group-rules", "USA = url-test, policy-regex-filter=US, interval=60, tolerance=25\nJPN = select, policy-regex-filter=JP")
	_ = st.DB.SetSetting("proxy-selections", `{"selector_out":"USA"}`)
	_ = st.DB.SetSetting("chain-proxy", `{"front":{"enabled":true,"server":"front.test","server_port":1080,"bind_interface":"Ethernet"},"back":{"enabled":true,"server":"back.test","server_port":1081,"username":"u","password":"p"}}`)
	_ = st.DB.SetSetting("dashboard-tun-mode", "true")
	_ = st.DB.SetSetting("tun-exclude-address", `["10.20.0.0/16"]`)
	_ = st.DB.SetSetting("allow-lan", "true")
	_ = st.DB.SetSetting("dns-server-enabled", "true")
	if err := st.DB.ReplaceRecords("dnsServers", []map[string]any{{"id": "rover-dns", "type": "rover", "server_port": 5353, "enabled": true}}); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.ReplaceRecords("dnsPolicies", []map[string]any{{"id": "example", "name": "Example", "enabled": true, "server": "rover-dns", "order": 0, "ruleSet": []string{"localrules"}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.SetProfiles(st.DB.Records("profiles")); err != nil {
		t.Fatal(err)
	}
	cfg, err := st.GenerateKernelConfig()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, raw := range rover.SliceValue(cfg["outbounds"]) {
		o := rover.MapValue(raw)
		out[rover.StringValue(o["tag"])] = o
	}
	if out["Fixture | US demo"]["detour"] != "chain_front_out" || out["Fixture | US demo"]["bind_interface"] != nil {
		t.Fatalf("front chain: %#v", out["Fixture | US demo"])
	}
	if out["selector_out"]["default"] != "USA" || out["chain_back_out"]["detour"] != "selector_out" {
		t.Fatalf("proxy groups or back chain: %#v", out)
	}
	if _, ok := out["USA"]["interval"]; !ok {
		t.Fatalf("group options: %#v", out["USA"])
	}
	foundTun, foundInbound := false, false
	for _, raw := range rover.SliceValue(cfg["inbounds"]) {
		in := rover.MapValue(raw)
		if in["type"] == "tun" {
			foundTun = true
			if !slices.Contains(rover.StringSlice(in["route_exclude_address"]), "10.20.0.0/16") {
				t.Fatal("TUN exclusion missing")
			}
		}
		if in["listen"] == "0.0.0.0" {
			foundInbound = true
		}
	}
	if !foundTun || !foundInbound {
		t.Fatal("TUN or LAN inbound missing")
	}
	sets := rover.SliceValue(rover.MapValue(cfg["route"])["rule_set"])
	dns := rover.MapValue(cfg["dns"])
	dnsServers := rover.SliceValue(dns["servers"])
	foundRoverDNS := false
	for _, value := range dnsServers {
		server := rover.MapValue(value)
		if server["tag"] == "rover-dns" {
			foundRoverDNS = true
			if server["type"] != "https" || server["path"] != "/dns-query" {
				t.Fatalf("Rover DNS server: %#v", server)
			}
		}
	}
	if !foundRoverDNS {
		t.Fatalf("DNS server missing: %#v", dnsServers)
	}
	dnsRules := rover.SliceValue(dns["rules"])
	if len(dnsRules) != 1 || rover.MapValue(dnsRules[0])["domain"] != nil || !slices.Contains(rover.StringSlice(rover.MapValue(dnsRules[0])["rule_set"]), "localrules") {
		t.Fatalf("DNS policy: %#v", dnsRules)
	}
	foundLocalRules := false
	for _, set := range sets {
		if rover.MapValue(set)["tag"] == "localrules" {
			foundLocalRules = true
		}
	}
	if !foundLocalRules {
		t.Fatalf("local ruleset missing: %#v", sets)
	}
	if err := st.SaveSettings(`{"global-group-rules":"bad group definition"}`); err == nil {
		t.Fatal("invalid group rules accepted")
	}
}

func TestGeneratedConfigRuleSetsOnlyInRuleMode(t *testing.T) {
	st := freshState(t)
	dir := filepath.Dir(st.DB.Path())
	for _, path := range []string{"acl/Apple.srs", "geosite/geolocation-!cn.srs", "geosite/google.srs", "geoip/google.srs", "acl/ProxyGFWlist.srs"} {
		full := filepath.Join(dir, "rulesets", filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("stub"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tags := func(cfg map[string]any) map[string]bool {
		sets := rover.SliceValue(rover.MapValue(cfg["route"])["rule_set"])
		out := map[string]bool{}
		for _, set := range sets {
			out[rover.StringValue(rover.MapValue(set)["tag"])] = true
		}
		return out
	}
	want := []string{"acl:Apple", "geosite:geolocation-!cn", "geosite:google", "geoip:google", "acl:ProxyGFWlist"}
	for _, mode := range []string{"rule", "global", "direct"} {
		if err := st.DB.SetSetting("dashboard-mode", mode); err != nil {
			t.Fatal(err)
		}
		cfg, err := st.GenerateKernelConfig()
		if err != nil {
			t.Fatal(err)
		}
		got := tags(cfg)
		if mode == "rule" {
			for _, tag := range want {
				if !got[tag] {
					t.Fatalf("mode=%s missing rule set %s: %#v", mode, tag, got)
				}
			}
			if len(got) != len(want) {
				t.Fatalf("mode=%s rule sets = %#v", mode, got)
			}
			continue
		}
		if len(got) != 0 {
			t.Fatalf("mode=%s should not depend on policy rule sets: %#v", mode, got)
		}
		route := rover.MapValue(cfg["route"])
		for _, item := range rover.SliceValue(route["rules"]) {
			rule := rover.MapValue(item)
			if _, ok := rule["rule_set"]; ok {
				t.Fatalf("mode=%s kept policy rules: %#v", mode, rule)
			}
		}
		if mode == "direct" {
			if route["final"] != "direct_out" || rover.MapValue(cfg["dns"])["final"] != "dns_direct_out" {
				t.Fatalf("direct mode finals: route=%#v dns=%#v", route["final"], rover.MapValue(cfg["dns"])["final"])
			}
		} else if route["final"] != "selector_out" || rover.MapValue(cfg["dns"])["final"] != "dns_selector_out" {
			t.Fatalf("global mode finals: route=%#v dns=%#v", route["final"], rover.MapValue(cfg["dns"])["final"])
		}
	}
}

func TestServiceInstanceOwnership(t *testing.T) {
	base := t.TempDir()
	config := filepath.Join(base, "config.json")
	if owned, err := rover.CheckServiceOwner(map[string]any{"running": true, "configPath": config}, "configPath", config, false); err != nil || !owned {
		t.Fatalf("own kernel: owned=%t, err=%v", owned, err)
	}
	cert := filepath.Join(base, "dns", "cert.pem")
	if owned, err := rover.CheckServiceOwner(map[string]any{"running": true, "cert_path": cert}, "cert_path", filepath.Dir(cert), true); err != nil || !owned {
		t.Fatalf("own DNS: owned=%t, err=%v", owned, err)
	}
	if owned, err := rover.CheckServiceOwner(map[string]any{"running": true, "configPath": config}, "configPath", filepath.Join(base, "other.json"), false); err == nil || owned {
		t.Fatalf("foreign kernel: owned=%t, err=%v", owned, err)
	}
	if owned, err := rover.CheckServiceOwner(map[string]any{"running": false}, "configPath", config, false); err != nil || owned {
		t.Fatalf("stopped kernel: owned=%t, err=%v", owned, err)
	}
	if _, err := rover.CheckServiceOwner(map[string]any{}, "configPath", config, false); err == nil {
		t.Fatal("accepted unknown service status")
	}
}

func TestFetchAPIProxyOrderStable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"proxies":{"Zulu":{"type":"selector","all":["a"]},"Alpha":{"type":"selector","all":["b"]},"Mike":{"type":"selector","all":["c"]}}}`)
	}))
	defer server.Close()
	for i := 0; i < 10; i++ {
		out, err := rover.FetchAPI(server.URL, "", "/proxies")
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, item := range out {
			names = append(names, rover.StringValue(item["name"]))
		}
		if got := strings.Join(names, ","); got != "Alpha,Mike,Zulu" {
			t.Fatalf("proxy order unstable on call %d: %s", i, got)
		}
	}
}

func TestServiceErrorKeepsMessage(t *testing.T) {
	// RoverService omits "error" when there is no underlying cause; the reason
	// is in "message". Tauri's client reads message first so the 409 retry in
	// core_controller can recognise "sing-box is already running".
	cases := []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"success": false, "message": "sing-box is already running"}, "sing-box is already running"},
		{map[string]any{"success": false, "message": "sing-box started but exited immediately", "error": "exit status 1"}, "sing-box started but exited immediately"},
		{map[string]any{"success": false, "error": "exit status 1"}, "exit status 1"},
		{map[string]any{"success": false}, ""},
	}
	for _, item := range cases {
		if got := rover.ServiceErrorDetail(item.body); got != item.want {
			t.Fatalf("%#v: got %q want %q", item.body, got, item.want)
		}
	}
	if detail := rover.ServiceErrorDetail(map[string]any{"success": false, "message": "sing-box is already running"}); !strings.Contains(strings.ToLower(detail), "already running") {
		t.Fatalf("retry keyword lost: %q", detail)
	}
}

func TestPortKernelLifecycle(t *testing.T) {
	st := freshState(t)
	binary := rover.FindSingboxBinary()
	st.SetTestMode(false)
	st.SetBinaryPath(binary)
	if binary == "" {
		t.Skip("没有本地 sing-box")
	}
	dir := filepath.Dir(st.DB.Path())
	st.SetConfigPath(filepath.Join(dir, "config.json"))
	if err := os.WriteFile(st.ConfigPath(), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	st.SetLogPath(filepath.Join(dir, "kernel.log"))
	st.ResetRuntimeData()
	reserve := func() net.Listener {
		t.Helper()
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	api, mixed := reserve(), reserve()
	apiAddr, mixedAddr := api.Addr().String(), mixed.Addr().(*net.TCPAddr).Port
	api.Close()
	mixed.Close()
	for k, v := range map[string]string{"api-url": apiAddr, "mixed-port": fmt.Sprint(mixedAddr), "dns-server-enabled": "false", "api-secret": "fixture-secret", "dashboard-mode": "direct"} {
		if err := st.DB.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetRunning(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.SetRunning(false) })
	deadline := time.Now().Add(4 * time.Second)
	for {
		p, err := rover.FetchAPI("http://"+apiAddr, "fixture-secret", "/proxies")
		if err == nil && len(p) > 0 {
			break
		}
		if !st.KernelRunning() || time.Now().After(deadline) {
			t.Fatalf("Clash API not ready: %v; logs: %v", err, st.ReadRuntimeLogs(20))
		}
		time.Sleep(30 * time.Millisecond)
	}
	// 轻量模式退出：只断开本进程对内核的跟踪，sing-box 继续运行。
	st.DetachKernel()
	next := rover.NewTestApp(st.DB, st.Templates)
	t.Cleanup(next.Restore)
	next.SetTestMode(false)
	next.SetSkipServiceProbe(true)
	next.SetBinaryPath(binary)
	next.SetConfigPath(st.ConfigPath())
	next.SetLogPath(st.LogPath())
	if running, err := next.IsRunning(); err != nil || !running || !next.KernelRunning() {
		t.Fatalf("relaunch detection running=%v state=%v err=%v", running, next.KernelRunning(), err)
	}
	if started, err := next.StartTime(); err != nil || started <= 0 {
		t.Fatalf("relaunch start time = %d %v", started, err)
	}
	if err := next.SetRunning(false); err != nil || next.KernelRunning() {
		t.Fatalf("stop detected kernel: %v", err)
	}
}

func TestKernelProbeMatchesTauriFallbacks(t *testing.T) {
	st := freshState(t)
	st.SetTestMode(false)
	st.SetSkipServiceProbe(true)
	st.SetBinaryPath("")
	st.SetLogPath(filepath.Join(t.TempDir(), "kernel.log"))
	auth := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/configs" {
			http.NotFound(w, r)
			return
		}
		auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	if err := st.DB.SetSetting("api-url", server.URL); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.SetSetting("api-secret", "probe-secret"); err != nil {
		t.Fatal(err)
	}
	running, err := st.IsRunning()
	if err != nil || !running || !st.KernelRunning() {
		t.Fatalf("api probe running=%v state=%v err=%v", running, st.KernelRunning(), err)
	}
	if auth != "Bearer probe-secret" {
		t.Fatalf("api probe auth = %q", auth)
	}
	if started, err := st.StartTime(); err != nil || started <= 0 {
		t.Fatalf("api probe start time = %d %v", started, err)
	}
	server.Close()
	running, err = st.IsRunning()
	if err != nil || running || st.KernelRunning() {
		t.Fatalf("after api closed running=%v state=%v err=%v", running, st.KernelRunning(), err)
	}
}

func TestScheduleDownloadAndTauriBackup(t *testing.T) {
	st := freshState(t)
	st.SetRuntimeContext(context.Background())
	st.SetLogPath(filepath.Join(filepath.Dir(st.DB.Path()), "kernel.log"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rules" {
			fmt.Fprint(w, "payload: [example.test]")
			return
		}
		if r.Header.Get("User-Agent") != "clash-verge/v2.4.2" {
			t.Errorf("User-Agent=%q", r.Header.Get("User-Agent"))
		}
		w.Header().Set("subscription-userinfo", "total=12345")
		fmt.Fprint(w, "proxies: [{name: Fixture, type: socks5, server: 127.0.0.1, port: 1080}]")
	}))
	defer server.Close()
	if err := st.DB.SetProfiles([]map[string]any{{"id": "testprofile", "type": "remote", "name": "fixture", "url": server.URL + "/profile", "updateInterval": 60}}); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.SetProviders([]map[string]any{{"id": "testrules", "name": "fixture", "type": "clash", "url": server.URL + "/rules", "enabled": true}}); err != nil {
		t.Fatal(err)
	}
	if !st.RunScheduledUpdates(time.Now()) {
		t.Fatal("expected subscription and rule provider updates")
	}
	content, err := st.RuleProviderContent("testrules")
	if err != nil || !strings.Contains(content, "example.test") {
		t.Fatalf("rules: %s %v", content, err)
	}
	nodes, err := st.ProfileNodes("testprofile")
	if err != nil || len(nodes) != 1 || nodes[0]["name"] != "Fixture" || nodes[0]["type"] != "socks" {
		t.Fatalf("nodes: %#v %v", nodes, err)
	}
	target := filepath.Join(filepath.Dir(st.DB.Path()), "backup.zip")
	if err := st.ExportConfig(target); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(target)
	if err != nil {
		t.Fatal(err)
	}
	if len(archive.File) != 2 || archive.File[0].Name != "manifest.json" || archive.File[1].Name != "database.json" {
		t.Fatalf("bad archive entries: %#v", archive.File)
	}
	archive.Close()
	if err := st.DB.SetProfiles(nil); err != nil {
		t.Fatal(err)
	}
	if err := st.ImportConfig(target); err != nil {
		t.Fatal(err)
	}
	if len(st.DB.Records("profiles")) != 1 {
		t.Fatal("profile not restored")
	}
}

func TestTauriParityCommands(t *testing.T) {
	st := freshState(t)
	dir := filepath.Dir(st.DB.Path())
	st.SetConfigPath(filepath.Join(dir, "config.json"))
	st.SetLogPath(filepath.Join(dir, "singbox.log"))

	first, err := st.TakeAutoStart()
	if err != nil || first {
		t.Fatalf("empty profile auto-start = %v %v", first, err)
	}
	second, err := st.TakeAutoStart()
	if err != nil || second {
		t.Fatalf("second claim = %v %v", second, err)
	}

	written, err := st.WriteConfig(`{"route":{"rules":[{"domain":["example.com"],"outbound":"direct_out"}]},"outbounds":[{"type":"selector","tag":"selector_out","outbounds":["direct_out"]},{"type":"direct","tag":"direct_out"},{"type":"block","tag":"block_out"},{"type":"dns","tag":"dns_out"}]}`)
	if err != nil || written == "" {
		t.Fatal(err)
	}
	rules, err := st.ConfigRules()
	if err != nil || !strings.Contains(rules, "example.com") {
		t.Fatalf("rules = %s %v", rules, err)
	}
	outbounds, err := st.AvailableOutbounds()
	if err != nil || !strings.Contains(outbounds, "selector_out") || strings.Contains(outbounds, "block_out") || strings.Contains(outbounds, "dns_out") {
		t.Fatalf("outbounds = %s %v", outbounds, err)
	}

	if err := st.WriteAppLog("info", "Parity", "hello"); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteAppLogs(`[{"level":"warn","module":"Parity","message":"batch"}]`); err != nil {
		t.Fatal(err)
	}
	files, err := st.LogFiles()
	if err != nil || !strings.Contains(files, "app-") {
		t.Fatalf("log files = %s %v", files, err)
	}
	if err := st.ClearAppLogs(); err != nil {
		t.Fatal(err)
	}
	files, err = st.LogFiles()
	if err != nil || files != "[]" {
		t.Fatalf("logs after clear = %s %v", files, err)
	}

	if err := st.DB.SetSetting("dns-server-enabled", "true"); err != nil {
		t.Fatal(err)
	}
	if err := st.SyncDNS(); err != nil {
		t.Fatal(err)
	}
	if st.DNSRunning() {
		t.Fatal("DNS started without an installed service")
	}

	dirPath, err := st.DataDir()
	if err != nil || dirPath != dir {
		t.Fatalf("data dir = %s %v", dirPath, err)
	}
	active, err := st.ActiveConfig()
	if err != nil || !strings.Contains(active, "example.com") {
		t.Fatalf("active config = %s %v", active, err)
	}
	presets, err := st.PresetRulesets()
	if err != nil || !strings.HasPrefix(presets, "[") {
		t.Fatalf("presets = %s %v", presets, err)
	}
	template, err := st.TemplatePolicies("不存在的模板")
	if err != nil || !strings.Contains(template, `"policies":[]`) {
		t.Fatalf("missing template = %s %v", template, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "singbox.log"), []byte("old line\nnew proxy line\nnoise\n"), 0644); err != nil {
		t.Fatal(err)
	}
	st.SetLogLineSnapshot(1)
	count, err := st.KernelLogLineCount()
	if err != nil || !strings.Contains(count, `"lineCount":3`) {
		t.Fatalf("line count = %s %v", count, err)
	}
	logBody, err := st.ReadKernelLog(`{"search":"new proxy","maxResults":10}`)
	if err != nil || !strings.Contains(logBody, "new proxy line") || strings.Contains(logBody, "old line") {
		t.Fatalf("kernel log = %s %v", logBody, err)
	}
	cleared, err := st.ClearKernelLog()
	if err != nil || !strings.Contains(cleared, `"success":true`) {
		t.Fatalf("clear log = %s %v", cleared, err)
	}

	available, err := st.LauncherAvailable()
	if err != nil || !available {
		t.Fatalf("launcher available = %v %v", available, err)
	}
	installed, err := st.LauncherInstalled()
	if err != nil || installed {
		t.Fatalf("launcher installed = %v %v", installed, err)
	}
	ran, err := st.LauncherAction("run")
	if err != nil || !strings.Contains(ran, `"success":false`) {
		t.Fatalf("run before install = %s %v", ran, err)
	}
	installedBody, err := st.LauncherAction("install")
	if err != nil || !strings.Contains(installedBody, `"success":true`) {
		t.Fatalf("install launcher = %s %v", installedBody, err)
	}
	installed, err = st.LauncherInstalled()
	if err != nil || !installed {
		t.Fatalf("launcher after install = %v %v", installed, err)
	}

	global, err := st.Config("global")
	if err != nil || !strings.Contains(global, `"final": "selector_out"`) {
		t.Fatalf("global scene = %s %v", global, err)
	}
	direct, err := st.Config("direct")
	if err != nil || !strings.Contains(direct, `"final": "direct_out"`) || strings.Contains(direct, "example.com") {
		t.Fatalf("direct scene = %s %v", direct, err)
	}
	if err := st.UpdateTray(); err != nil || st.TrayRevision() != 1 {
		t.Fatalf("tray revision = %d %v", st.TrayRevision(), err)
	}
	serviceOn, err := st.ServiceInstalled()
	if err != nil || serviceOn {
		t.Fatalf("service installed = %v %v", serviceOn, err)
	}
	dnsBody, err := st.DNSStatus()
	if err != nil || !strings.Contains(dnsBody, `"success":false`) {
		t.Fatalf("dns status = %s %v", dnsBody, err)
	}
	st.SetTestService(true, true, true)
	if strings.TrimSpace(st.ConfigPath()) == "" || strings.TrimSpace(st.LogPath()) == "" {
		dirReady := filepath.Dir(st.DB.Path())
		st.SetConfigPath(filepath.Join(dirReady, "config.json"))
		st.SetLogPath(filepath.Join(dirReady, "kernel.log"))
	}
	if err := os.WriteFile(st.ConfigPath(), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	st.SetBinaryPath(st.ConfigPath())
	if err := st.SetRunning(true); err != nil {
		t.Fatal(err)
	}
	singboxBody, err := st.SingboxStatus()
	if err != nil || !strings.Contains(singboxBody, `"running":true`) {
		t.Fatalf("singbox status = %s %v", singboxBody, err)
	}

	dirTemplates := filepath.Join(dir, "presets")
	if err := os.MkdirAll(dirTemplates, 0700); err != nil {
		t.Fatal(err)
	}
	templatePath := filepath.Join(dirTemplates, "full.json")
	templateBody := `{
	  "policies": [{"type":"default","name":"导入策略","enabled":true,"outbound":"selector_out","ruleSet":["geosite:cn"]}],
	  "dnsServers": [{"id":"dns-import","name":"导入 DNS","type":"udp","server":"1.1.1.1"}],
	  "dnsPolicies": [{"name":"导入 DNS 策略","enabled":true,"server":"dns-import"}],
	  "settings": {"policy-final-outbound":"direct_out","dashboard-tun-mode":"true"}
	}`
	if err := os.WriteFile(templatePath, []byte(templateBody), 0600); err != nil {
		t.Fatal(err)
	}
	st.Restore()
	full := rover.NewTestApp(st.DB, []store.Template{{Name: "完整模板", Path: templatePath, PolicyCount: 1}})
	t.Cleanup(full.Restore)
	serviceInstalled, serviceErr := full.ServiceInstalled()
	if serviceErr != nil {
		t.Fatal(serviceErr)
	}
	imported, err := full.ApplyTemplate("完整模板")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"success":true`, `"dnsSet":true`, `"finalOutboundSet":true`, `"finalOutbound":"direct_out"`, `"tunSet":true`, `"tunValue":true`} {
		if !strings.Contains(imported, part) {
			t.Fatalf("import %s missing from %s", part, imported)
		}
	}
	wantAdmin := !serviceInstalled
	if strings.Contains(imported, fmt.Sprintf(`"tunNeedsAdmin":%t`, wantAdmin)) == false {
		t.Fatalf("tunNeedsAdmin want %t in %s", wantAdmin, imported)
	}
}

// TestIPCChannelParity checks every invoke channel declared in src/ipc.d.ts.
// A missing backend function fails here instead of being left as a later gap.
func TestIPCChannelParity(t *testing.T) {
	st := freshState(t)
	presetDir := filepath.Join(t.TempDir(), "rulesets")
	if err := os.MkdirAll(presetDir, 0700); err != nil {
		t.Fatal(err)
	}
	presetBody := `[
		{"id":"acl:Apple","name":"Apple","url":"https://example.test/apple","type":"clash","enabled":true},
		{"id":"geosite:cn","name":"中国域名","url":"https://example.test/geosite-cn","type":"singbox","enabled":true},
		{"id":"geoip:cn","name":"中国 IP","url":"https://example.test/geoip-cn","type":"singbox","enabled":false}
	]`
	if err := os.WriteFile(filepath.Join(presetDir, "catalog.json"), []byte(presetBody), 0600); err != nil {
		t.Fatal(err)
	}
	st.SetPresetRulesetDir(presetDir)
	t.Cleanup(func() { st.SetPresetRulesetDir("") })
	lookup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ip":"203.0.113.8","country":"测试","country_code":"TS"}`)
	}))
	defer lookup.Close()
	st.SetIPLookupURL(lookup.URL)
	proxyListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyListener.Close()
	go http.Serve(proxyListener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			fmt.Fprint(w, `{"ip":"203.0.113.8","country":"测试","country_code":"TS"}`)
			return
		}
		target, err := net.Dial("tcp", r.Host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer target.Close()
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		client, _, err := hijacker.Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		fmt.Fprint(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
		done := make(chan struct{}, 2)
		go func() { io.Copy(target, client); done <- struct{}{} }()
		go func() { io.Copy(client, target); done <- struct{}{} }()
		<-done
	}))
	proxyPort := fmt.Sprint(proxyListener.Addr().(*net.TCPAddr).Port)
	if err := st.DB.ReplacePolicies(nil); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name string
		fn   func() error
	}{
		{"db.getProfiles", func() error {
			id, err := st.AddProfile(`{"name":"列表甲","url":"https://example.test/list"}`)
			if err != nil {
				return err
			}
			body, err := st.Profiles()
			if err != nil || !strings.Contains(body, id) || !strings.Contains(body, "列表甲") {
				return fmt.Errorf("profiles = %s %v", body, err)
			}
			return nil
		}},
		{"db.addProfile", func() error {
			id, err := st.AddProfile(`{"name":"甲","url":"https://example.test/a"}`)
			if err != nil || id == "" {
				return fmt.Errorf("id = %s %v", id, err)
			}
			body, err := st.Profiles()
			if err != nil || !strings.Contains(body, "甲") {
				return fmt.Errorf("profiles = %s %v", body, err)
			}
			return nil
		}},
		{"db.deleteProfile", func() error {
			id, err := st.AddProfile(`{"name":"待删除","url":"https://example.test/delete"}`)
			if err != nil || id == "" {
				return fmt.Errorf("id = %s %v", id, err)
			}
			if err := st.DeleteProfile(id); err != nil {
				return err
			}
			body, err := st.Profiles()
			if err != nil || strings.Contains(body, id) {
				return fmt.Errorf("profile %s still present: %s %v", id, body, err)
			}
			return nil
		}},
		{"db.getSetting", func() error {
			got, err := st.GetSetting("mixed-port", "7890")
			if err != nil || got == "" {
				return fmt.Errorf("setting = %s %v", got, err)
			}
			return nil
		}},
		{"db.setSetting", func() error {
			if err := st.SetSetting("mixed-port", "7891"); err != nil {
				return err
			}
			got, err := st.GetSetting("mixed-port", "")
			if err != nil || got != "7891" {
				return fmt.Errorf("mixed-port = %s %v", got, err)
			}
			st.SetTestService(true, true, false)
			if err := st.SetSetting("dns-server-enabled", "true"); err != nil {
				return err
			}
			if !st.DNSRunning() {
				return errors.New("enabling dns did not start the service")
			}
			if err := st.SetSetting("dns-server-enabled", "false"); err != nil {
				return err
			}
			if st.DNSRunning() {
				return errors.New("disabling dns left the service running")
			}
			return nil
		}},
		{"db.setPolicyFinalOutbound", func() error {
			if err := st.SetFinalOutbound("not-an-outbound"); err == nil {
				return errors.New("invalid final outbound was accepted")
			}
			if err := st.SetFinalOutbound("direct_out"); err != nil {
				return err
			}
			got, err := st.GetSetting("policy-final-outbound", "")
			if err != nil || got != "direct_out" {
				return fmt.Errorf("final = %s %v", got, err)
			}
			return nil
		}},
		{"db.updateProfileDetails", func() error {
			id, err := st.AddProfile(`{"name":"乙","url":"https://example.test/b"}`)
			if err != nil {
				return err
			}
			if err := st.UpdateProfile(id, `{"name":"乙改","url":"https://example.test/c","updateInterval":3600}`); err != nil {
				return err
			}
			body, err := st.Profiles()
			if err != nil || !strings.Contains(body, "乙改") || !strings.Contains(body, "example.test/c") {
				return fmt.Errorf("profile = %s %v", body, err)
			}
			return nil
		}},
		{"db.updateProfileInterval", func() error {
			body, err := st.Profiles()
			if err != nil {
				return err
			}
			var records []map[string]any
			if err := json.Unmarshal([]byte(body), &records); err != nil || len(records) == 0 {
				return err
			}
			id := fmt.Sprint(records[0]["id"])
			if err := st.UpdateProfile(id, `{"updateInterval":60}`); err != nil {
				return err
			}
			body, err = st.Profiles()
			if err != nil || !strings.Contains(body, `"updateInterval":60`) && !strings.Contains(body, `"updateInterval": 60`) {
				return fmt.Errorf("interval = %s %v", body, err)
			}
			return nil
		}},
		{"db.updateProfilesOrder", func() error {
			first, err := st.AddProfile(`{"name":"排序甲"}`)
			if err != nil {
				return err
			}
			second, err := st.AddProfile(`{"name":"排序乙"}`)
			if err != nil {
				return err
			}
			if err := st.OrderCollection("profiles", fmt.Sprintf(`[%q,%q]`, second, first)); err != nil {
				return err
			}
			body, err := st.Profiles()
			if err != nil || !strings.Contains(body, second) || strings.Index(body, second) > strings.Index(body, first) {
				return fmt.Errorf("order = %s %v", body, err)
			}
			return nil
		}},
		{"db.updateProfileContent", func() error {
			id, err := st.AddProfile(`{"name":"内容","type":"local"}`)
			if err != nil {
				return err
			}
			if err := st.SaveProfileContent(id, "outbounds:\n  - {type: direct, tag: direct_out}\n"); err != nil {
				return err
			}
			content, err := st.ProfileContent(id)
			if err != nil || !strings.Contains(content, "direct_out") {
				return fmt.Errorf("saved content = %s %v", content, err)
			}
			return nil
		}},
		{"db.getProfileContent", func() error {
			body, err := st.Profiles()
			if err != nil {
				return err
			}
			var records []map[string]any
			if err := json.Unmarshal([]byte(body), &records); err != nil || len(records) == 0 {
				return err
			}
			content, err := st.ProfileContent(fmt.Sprint(records[len(records)-1]["id"]))
			if err != nil || !strings.Contains(content, "direct_out") {
				return fmt.Errorf("content = %s %v", content, err)
			}
			return nil
		}},
		{"db.getAllSettings", func() error {
			body, err := st.AllSettings()
			if err != nil || !strings.Contains(body, "mixed-port") {
				return fmt.Errorf("settings = %s %v", body, err)
			}
			return nil
		}},
		{"db.getRuleProviders", func() error {
			if err := st.SaveRuleProvider(`{"id":"list-rule","name":"列表规则","type":"local","enabled":true}`); err != nil {
				return err
			}
			body, err := st.RuleProviders()
			if err != nil || !strings.Contains(body, "list-rule") || !strings.Contains(body, "列表规则") {
				return fmt.Errorf("providers = %s %v", body, err)
			}
			return nil
		}},
		{"db.updateRuleProvider", func() error {
			if err := st.SaveRuleProvider(`{"id":"parity-rule","name":"旧名","type":"local","enabled":true}`); err != nil {
				return err
			}
			if err := st.UpdateRuleProvider("parity-rule", `{"name":"新名"}`); err != nil {
				return err
			}
			body, err := st.RuleProviders()
			if err != nil || !strings.Contains(body, "新名") {
				return fmt.Errorf("provider = %s %v", body, err)
			}
			return nil
		}},
		{"db.deleteRuleProvider", func() error {
			if err := st.DeleteRuleProvider("parity-rule"); err != nil {
				return err
			}
			body, err := st.RuleProviders()
			if err != nil || strings.Contains(body, "parity-rule") {
				return fmt.Errorf("provider remained = %s %v", body, err)
			}
			return nil
		}},
		{"db.updateRuleProvidersOrder", func() error {
			if err := st.SaveRuleProvider(`{"id":"order-a","name":"甲","type":"local","enabled":true}`); err != nil {
				return err
			}
			if err := st.SaveRuleProvider(`{"id":"order-b","name":"乙","type":"local","enabled":true}`); err != nil {
				return err
			}
			if err := st.OrderCollection("ruleProviders", `["order-b","order-a"]`); err != nil {
				return err
			}
			body, err := st.RuleProviders()
			if err != nil || strings.Index(body, "order-b") > strings.Index(body, "order-a") {
				return fmt.Errorf("provider order = %s %v", body, err)
			}
			return nil
		}},
		{"db.getPolicies", func() error {
			id, err := st.AddPolicy(`{"kind":"default","name":"列表策略","outbound":"direct_out","rules":"geosite:cn"}`)
			if err != nil {
				return err
			}
			body, err := st.Policies()
			if err != nil || !strings.Contains(body, id) || !strings.Contains(body, "列表策略") {
				return fmt.Errorf("policies = %s %v", body, err)
			}
			return nil
		}},
		{"db.addPolicy", func() error {
			id, err := st.AddPolicy(`{"kind":"default","name":"对照策略","outbound":"direct_out","rules":"geosite:cn"}`)
			if err != nil || id == "" {
				return fmt.Errorf("id = %s %v", id, err)
			}
			body, err := st.Policies()
			if err != nil || !strings.Contains(body, "对照策略") {
				return fmt.Errorf("policies = %s %v", body, err)
			}
			return nil
		}},
		{"db.updatePolicy", func() error {
			body, err := st.Policies()
			if err != nil {
				return err
			}
			var records []map[string]any
			if err := json.Unmarshal([]byte(body), &records); err != nil || len(records) == 0 {
				return err
			}
			id := fmt.Sprint(records[len(records)-1]["id"])
			if err := st.UpdatePolicy(id, `{"kind":"default","name":"对照策略改","outbound":"selector_out","rules":"geosite:cn"}`); err != nil {
				return err
			}
			body, err = st.Policies()
			if err != nil || !strings.Contains(body, "对照策略改") {
				return fmt.Errorf("policy = %s %v", body, err)
			}
			return nil
		}},
		{"db.deletePolicy", func() error {
			body, err := st.Policies()
			if err != nil {
				return err
			}
			var records []map[string]any
			if err := json.Unmarshal([]byte(body), &records); err != nil || len(records) == 0 {
				return err
			}
			id := fmt.Sprint(records[len(records)-1]["id"])
			if err := st.DeletePolicy(id); err != nil {
				return err
			}
			body, err = st.Policies()
			if err != nil || strings.Contains(body, id) {
				return fmt.Errorf("policy %s still present: %s %v", id, body, err)
			}
			return nil
		}},
		{"db.addPoliciesBatch", func() error {
			n, err := st.AddPolicies(`[{"kind":"default","name":"批量","outbound":"direct_out","rules":"geosite:cn"}]`, true)
			if err != nil || n != 1 {
				return fmt.Errorf("added = %d %v", n, err)
			}
			body, err := st.Policies()
			if err != nil || !strings.Contains(body, "批量") {
				return fmt.Errorf("policies = %s %v", body, err)
			}
			return nil
		}},
		{"db.updatePoliciesOrder", func() error {
			first, err := st.AddPolicy(`{"kind":"default","name":"排序甲","outbound":"direct_out","rules":"geosite:cn"}`)
			if err != nil {
				return err
			}
			second, err := st.AddPolicy(`{"kind":"default","name":"排序乙","outbound":"direct_out","rules":"geosite:cn"}`)
			if err != nil {
				return err
			}
			if err := st.PolicyOrder(fmt.Sprintf(`[{"id":%q,"order":0},{"id":%q,"order":1}]`, second, first)); err != nil {
				return err
			}
			body, err := st.Policies()
			if err != nil || strings.Index(body, second) > strings.Index(body, first) {
				return fmt.Errorf("policy order = %s %v", body, err)
			}
			return nil
		}},
		{"db.getDnsPolicies", func() error {
			id, err := st.AddRecord("dnsPolicies", `{"name":"列表 DNS 策略","server":"dns-direct"}`)
			if err != nil {
				return err
			}
			body, err := st.Collection("dnsPolicies")
			if err != nil || !strings.Contains(body, id) || !strings.Contains(body, "列表 DNS 策略") {
				return fmt.Errorf("dns policies = %s %v", body, err)
			}
			return nil
		}},
		{"db.addDnsPolicy", func() error {
			id, err := st.AddRecord("dnsPolicies", `{"name":"dns","server":"dns-direct"}`)
			if err != nil || id == "" {
				return fmt.Errorf("id = %s %v", id, err)
			}
			body, err := st.Collection("dnsPolicies")
			if err != nil || !strings.Contains(body, "dns-direct") {
				return fmt.Errorf("dns policies = %s %v", body, err)
			}
			return nil
		}},
		{"db.updateDnsPolicy", func() error {
			id, err := st.AddRecord("dnsPolicies", `{"name":"待改","server":"dns-direct"}`)
			if err != nil {
				return err
			}
			if err := st.UpdateRecord("dnsPolicies", id, `{"name":"已改"}`); err != nil {
				return err
			}
			body, err := st.Collection("dnsPolicies")
			if err != nil || !strings.Contains(body, "已改") {
				return fmt.Errorf("dns policy = %s %v", body, err)
			}
			return nil
		}},
		{"db.deleteDnsPolicy", func() error {
			body, err := st.Collection("dnsPolicies")
			if err != nil {
				return err
			}
			var records []map[string]any
			if err := json.Unmarshal([]byte(body), &records); err != nil || len(records) == 0 {
				return err
			}
			id := fmt.Sprint(records[len(records)-1]["id"])
			if err := st.DeleteRecord("dnsPolicies", id); err != nil {
				return err
			}
			body, err = st.Collection("dnsPolicies")
			if err != nil || strings.Contains(body, id) {
				return fmt.Errorf("dns policy %s still present: %s %v", id, body, err)
			}
			return nil
		}},
		{"db.updateDnsPoliciesOrder", func() error {
			first, err := st.AddRecord("dnsPolicies", `{"name":"序甲","server":"dns-direct"}`)
			if err != nil {
				return err
			}
			second, err := st.AddRecord("dnsPolicies", `{"name":"序乙","server":"dns-direct"}`)
			if err != nil {
				return err
			}
			if err := st.OrderCollection("dnsPolicies", fmt.Sprintf(`[%q,%q]`, second, first)); err != nil {
				return err
			}
			body, err := st.Collection("dnsPolicies")
			if err != nil || strings.Index(body, second) > strings.Index(body, first) {
				return fmt.Errorf("dns policy order = %s %v", body, err)
			}
			return nil
		}},
		{"db.getDnsServers", func() error {
			id, err := st.AddDNSServer(`{"name":"列表 DNS","type":"udp","server":"9.9.9.9"}`)
			if err != nil {
				return err
			}
			body, err := st.DNSServers()
			if err != nil || !strings.Contains(body, id) || !strings.Contains(body, "9.9.9.9") {
				return fmt.Errorf("dns servers = %s %v", body, err)
			}
			return nil
		}},
		{"db.getDnsServerRefs", func() error {
			if _, err := st.AddRecord("dnsPolicies", `{"name":"引用策略","server":"dns-direct"}`); err != nil {
				return err
			}
			refs, err := st.DNSServerRefs("dns-direct")
			if err != nil || len(refs) == 0 {
				return fmt.Errorf("refs = %#v %v", refs, err)
			}
			found := false
			for _, ref := range refs {
				if fmt.Sprint(ref["name"]) == "引用策略" && fmt.Sprint(ref["source"]) == "dns" {
					found = true
				}
			}
			if !found {
				return fmt.Errorf("dns-direct refs = %#v", refs)
			}
			return nil
		}},
		{"db.addDnsServer", func() error {
			id, err := st.AddDNSServer(`{"name":"对照 DNS","type":"udp","server":"1.1.1.1"}`)
			if err != nil || id == "" {
				return fmt.Errorf("id = %s %v", id, err)
			}
			body, err := st.DNSServers()
			if err != nil || !strings.Contains(body, "对照 DNS") {
				return fmt.Errorf("servers = %s %v", body, err)
			}
			return nil
		}},
		{"db.updateDnsServer", func() error {
			id, err := st.AddDNSServer(`{"name":"待改 DNS","type":"udp","server":"1.1.1.1"}`)
			if err != nil {
				return err
			}
			if err := st.UpdateRecord("dnsServers", id, `{"name":"已改 DNS"}`); err != nil {
				return err
			}
			body, err := st.DNSServers()
			if err != nil || !strings.Contains(body, "已改 DNS") {
				return fmt.Errorf("server = %s %v", body, err)
			}
			return nil
		}},
		{"db.deleteDnsServer", func() error {
			body, err := st.DNSServers()
			if err != nil {
				return err
			}
			var records []map[string]any
			if err := json.Unmarshal([]byte(body), &records); err != nil || len(records) == 0 {
				return err
			}
			id := fmt.Sprint(records[len(records)-1]["id"])
			if err := st.DeleteRecord("dnsServers", id); err != nil {
				return err
			}
			body, err = st.DNSServers()
			if err != nil || strings.Contains(body, id) {
				return fmt.Errorf("dns server %s still present: %s %v", id, body, err)
			}
			return nil
		}},
		{"db.toggleDnsServerEnabled", func() error {
			body, err := st.DNSServers()
			if err != nil {
				return err
			}
			var records []map[string]any
			if err := json.Unmarshal([]byte(body), &records); err != nil || len(records) == 0 {
				return err
			}
			id := fmt.Sprint(records[len(records)-1]["id"])
			if missing, err := st.ToggleDNSServer("no-such-dns-server", false); err != nil || missing {
				return fmt.Errorf("missing id returned %v %v", missing, err)
			}
			if found, err := st.ToggleDNSServer(id, false); err != nil || !found {
				return fmt.Errorf("toggle returned %v %v", found, err)
			}
			body, err = st.DNSServers()
			if err != nil || !strings.Contains(body, `"enabled":false`) {
				return fmt.Errorf("servers = %s %v", body, err)
			}
			return nil
		}},
		{"db.updateDnsServersOrder", func() error {
			first, err := st.AddDNSServer(`{"name":"序甲","type":"udp","server":"1.1.1.1"}`)
			if err != nil {
				return err
			}
			second, err := st.AddDNSServer(`{"name":"序乙","type":"udp","server":"8.8.8.8"}`)
			if err != nil {
				return err
			}
			if err := st.OrderCollection("dnsServers", fmt.Sprintf(`[%q,%q]`, second, first)); err != nil {
				return err
			}
			body, err := st.DNSServers()
			if err != nil || strings.Index(body, second) > strings.Index(body, first) {
				return fmt.Errorf("dns server order = %s %v", body, err)
			}
			return nil
		}},
		{"db.getProfileNodes", func() error {
			id, err := st.AddProfile(`{"name":"节点","type":"local"}`)
			if err != nil {
				return err
			}
			if err := st.SaveProfileContent(id, "proxies:\n  - {name: US demo, type: socks5, server: 127.0.0.1, port: 1080}\n"); err != nil {
				return err
			}
			nodes, err := st.ProfileNodes(id)
			if err != nil || len(nodes) != 1 || fmt.Sprint(nodes[0]["name"]) != "US demo" || fmt.Sprint(nodes[0]["type"]) != "socks" {
				return fmt.Errorf("nodes = %#v %v", nodes, err)
			}
			return nil
		}},
		{"core.takeAutoStart", func() error {
			if err := st.DB.SetProfiles(nil); err != nil {
				return err
			}
			fresh := rover.NewTestApp(st.DB, st.Templates)
			t.Cleanup(func() { fresh.Restore(); st = fresh })
			fresh.SetIPLookupURL(lookup.URL)
			claimed, err := fresh.TakeAutoStart()
			if err != nil || claimed {
				return fmt.Errorf("empty auto-start = %v %v", claimed, err)
			}
			if _, err := fresh.AddProfile(`{"name":"自动","url":"https://example.test/auto"}`); err != nil {
				return err
			}
			again, err := fresh.TakeAutoStart()
			if err != nil || again {
				return fmt.Errorf("second claim = %v %v", again, err)
			}
			st = fresh
			return nil
		}},
		{"core.start", func() error {
			cfg := filepath.Join(t.TempDir(), "start-config.json")
			if err := os.WriteFile(cfg, []byte("{}\n"), 0600); err != nil {
				return err
			}
			st.SetConfigPath("")
			if err := st.SetRunning(true); err == nil {
				return errors.New("start without config succeeded")
			}
			st.SetConfigPath(cfg)
			st.SetBinaryPath("")
			if err := st.SetRunning(true); err == nil {
				return errors.New("start without sing-box succeeded")
			}
			st.SetBinaryPath(cfg)
			if err := st.SetRunning(true); err != nil || !st.KernelRunning() {
				return fmt.Errorf("kernel did not start running=%v %v", st.KernelRunning(), err)
			}
			return nil
		}},
		{"core.stop", func() error {
			if err := st.SetRunning(false); err != nil || st.KernelRunning() {
				return fmt.Errorf("kernel did not stop running=%v %v", st.KernelRunning(), err)
			}
			return nil
		}},
		{"core.restart", func() error {
			if err := st.SetRunning(false); err != nil {
				return err
			}
			st.SetConfigPath("")
			if err := st.Restart(); err == nil {
				return errors.New("restart without config succeeded")
			}
			st.SetConfigPath(filepath.Join(t.TempDir(), "missing.json"))
			if err := st.Restart(); err == nil {
				return errors.New("restart with missing config succeeded")
			}
			cfg := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(cfg, []byte("{}\n"), 0600); err != nil {
				return err
			}
			st.SetConfigPath(cfg)
			st.SetBinaryPath("")
			if err := st.Restart(); err == nil {
				return errors.New("restart without sing-box succeeded")
			}
			st.SetBinaryPath(cfg)
			if err := st.Restart(); err != nil || !st.KernelRunning() {
				return fmt.Errorf("restart start running=%v %v", st.KernelRunning(), err)
			}
			before, err := st.StartTime()
			if err != nil || before == 0 {
				return fmt.Errorf("start = %d %v", before, err)
			}
			if err := st.Restart(); err != nil {
				return err
			}
			after, err := st.StartTime()
			if err != nil || !st.KernelRunning() || after < before {
				return fmt.Errorf("restart running=%v before=%d after=%d %v", st.KernelRunning(), before, after, err)
			}
			return nil
		}},
		{"core.isRunning", func() error {
			running, err := st.IsRunning()
			if err != nil || !running {
				return fmt.Errorf("running = %v %v", running, err)
			}
			return nil
		}},
		{"core.getStartTime", func() error {
			stamp, err := st.StartTime()
			if err != nil || stamp <= 0 {
				return fmt.Errorf("start = %d %v", stamp, err)
			}
			return nil
		}},
		{"core.setSystemProxy", func() error {
			if err := st.SetSystemProxy(false); err != nil {
				return err
			}
			off, err := st.SystemProxyStatus()
			if err != nil || off {
				return fmt.Errorf("proxy off = %v %v", off, err)
			}
			if err := st.SetSystemProxy(true); err != nil {
				return err
			}
			on, err := st.SystemProxyStatus()
			if err != nil || !on {
				return fmt.Errorf("proxy = %v %v", on, err)
			}
			return nil
		}},
		{"core.getSystemProxyStatus", func() error {
			on, err := st.SystemProxyStatus()
			if err != nil || !on {
				return fmt.Errorf("proxy = %v %v", on, err)
			}
			return nil
		}},
		{"core.setAutoLaunch", func() error {
			if err := st.SetAutoLaunch(true); err != nil {
				return err
			}
			on, err := st.AutoLaunch()
			if err != nil || !on {
				return fmt.Errorf("autolaunch on = %v %v", on, err)
			}
			if err := st.SetAutoLaunch(false); err != nil {
				return err
			}
			on, err = st.AutoLaunch()
			if err != nil || on {
				return fmt.Errorf("autolaunch = %v %v", on, err)
			}
			return nil
		}},
		{"core.getAutoLaunch", func() error {
			on, err := st.AutoLaunch()
			if err != nil || on {
				return fmt.Errorf("autolaunch = %v %v", on, err)
			}
			return nil
		}},
		{"core.updateProfile", func() error {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, "proxies:\n  - {name: Refresh, type: socks5, server: 127.0.0.1, port: 1080}\n")
			}))
			defer server.Close()
			id, err := st.AddProfile(fmt.Sprintf(`{"name":"远程","type":"remote","url":%q}`, server.URL))
			if err != nil {
				return err
			}
			if err := st.RefreshSubscription(id); err != nil {
				return err
			}
			content, err := st.ProfileContent(id)
			if err != nil || !strings.Contains(content, "Refresh") {
				return fmt.Errorf("refreshed = %s %v", content, err)
			}
			return nil
		}},
		{"core.addSubscriptionProfile", func() error {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("subscription-userinfo", "upload=1; download=2; total=3; expire=4")
				fmt.Fprint(w, "proxies:\n  - {name: Added, type: socks5, server: 127.0.0.1, port: 1080}\n")
			}))
			defer server.Close()
			if err := st.AddSubscription(server.URL); err != nil {
				return err
			}
			body, err := st.Profiles()
			if err != nil || !strings.Contains(body, server.URL) || !strings.Contains(body, `"upload":1`) {
				return fmt.Errorf("profiles = %s %v", body, err)
			}
			var records []map[string]any
			if err := json.Unmarshal([]byte(body), &records); err != nil || len(records) == 0 {
				return err
			}
			content, err := st.ProfileContent(fmt.Sprint(records[len(records)-1]["id"]))
			if err != nil || !strings.Contains(content, "Added") {
				return fmt.Errorf("added content = %s %v", content, err)
			}
			return nil
		}},
		{"core.importLocalProfile", func() error {
			path := filepath.Join(t.TempDir(), "local.yaml")
			if err := os.WriteFile(path, []byte("proxies:\n  - {name: Local, type: socks5, server: 127.0.0.1, port: 1080}\n"), 0600); err != nil {
				return err
			}
			if err := st.ImportLocalProfile(path); err != nil {
				return err
			}
			body, err := st.Profiles()
			if err != nil || !strings.Contains(body, "local.yaml") {
				return fmt.Errorf("profiles = %s %v", body, err)
			}
			var records []map[string]any
			if json.Unmarshal([]byte(body), &records) != nil {
				return errors.New("profiles are not a list")
			}
			content, err := st.ProfileContent(fmt.Sprint(records[len(records)-1]["id"]))
			if err != nil || !strings.Contains(content, "Local") {
				return fmt.Errorf("local content = %s %v", content, err)
			}
			return nil
		}},
		{"core.openUserDataPath", func() error {
			want, err := filepath.Abs(filepath.Dir(st.DB.Path()))
			if err != nil {
				return err
			}
			if err := st.OpenDataDirectory(); err != nil {
				return err
			}
			if st.OpenedPath() != want {
				return fmt.Errorf("opened %s, want %s", st.OpenedPath(), want)
			}
			info, err := os.Stat(st.OpenedPath())
			if err != nil || !info.IsDir() {
				return fmt.Errorf("opened path is not a directory: %v", err)
			}
			return nil
		}},
		{"core.openExternalUrl", func() error {
			if err := st.OpenExternalURL("file:///C:/Windows"); err != nil {
				return fmt.Errorf("non-http url should be ignored: %v", err)
			}
			return st.OpenExternalURL("https://example.test")
		}},
		{"core.writeConfigFile", func() error {
			path := filepath.Join(t.TempDir(), "written.json")
			st.SetConfigPath(path)
			if err := st.SetRunning(false); err != nil {
				return err
			}
			written, err := st.WriteConfig(`{"outbounds":[{"type":"direct","tag":"direct_out"}]}`)
			if err != nil || written != path || st.KernelRunning() {
				return fmt.Errorf("written = %s running=%v %v", written, st.KernelRunning(), err)
			}
			raw, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(raw), "direct_out") {
				return fmt.Errorf("file = %s %v", raw, err)
			}
			if err := st.SetRunning(true); err != nil {
				return err
			}
			before, err := st.StartTime()
			if err != nil {
				return err
			}
			if _, err := st.WriteConfig(`{"outbounds":[{"type":"direct","tag":"direct_out"},{"type":"selector","tag":"selector_out"}]}`); err != nil {
				return err
			}
			after, err := st.StartTime()
			if err != nil || !st.KernelRunning() || after < before {
				return fmt.Errorf("rewrite did not restart before=%d after=%d %v", before, after, err)
			}
			rewritten, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(rewritten), "selector_out") {
				return fmt.Errorf("rewritten = %s %v", rewritten, err)
			}
			return nil
		}},
		{"core.getDataDir", func() error {
			dir, err := st.DataDir()
			want, absErr := filepath.Abs(filepath.Dir(st.DB.Path()))
			if err != nil || absErr != nil || dir != want {
				return fmt.Errorf("dir = %s want %s %v", dir, want, err)
			}
			return nil
		}},
		{"core.getActiveConfig", func() error {
			body, err := st.ActiveConfig()
			if err != nil || !strings.Contains(body, "selector_out") || !strings.Contains(body, "direct_out") {
				return fmt.Errorf("config = %s %v", body, err)
			}
			return nil
		}},
		{"core.generateConfig", func() error {
			global, err := st.Config("global")
			if err != nil || !strings.Contains(global, `"final": "selector_out"`) || strings.Contains(global, `"rules": [`) && strings.Contains(global, "geosite") {
				return fmt.Errorf("global = %s %v", global, err)
			}
			direct, err := st.Config("direct")
			if err != nil || !strings.Contains(direct, `"final": "direct_out"`) {
				return fmt.Errorf("direct = %s %v", direct, err)
			}
			return nil
		}},
		{"core.isServiceInstalled", func() error {
			st.SetTestService(false, false, false)
			on, err := st.ServiceInstalled()
			if err != nil || on {
				return fmt.Errorf("installed = %v %v", on, err)
			}
			st.SetTestService(true, false, false)
			on, err = st.ServiceInstalled()
			if err != nil || !on {
				return fmt.Errorf("installed after = %v %v", on, err)
			}
			return nil
		}},
		{"core.isLauncherTaskInstalled", func() error {
			on, err := st.LauncherInstalled()
			if err != nil || on {
				return fmt.Errorf("launcher unexpectedly installed = %v %v", on, err)
			}
			return nil
		}},
		{"core.isLauncherAvailable", func() error {
			on, err := st.LauncherAvailable()
			if err != nil || !on {
				return fmt.Errorf("available = %v %v", on, err)
			}
			return nil
		}},
		{"core.installLauncherTask", func() error {
			body, err := st.LauncherAction("install")
			if err != nil || !strings.Contains(body, `"success":true`) {
				return fmt.Errorf("install = %s %v", body, err)
			}
			on, err := st.LauncherInstalled()
			if err != nil || !on {
				return fmt.Errorf("installed = %v %v", on, err)
			}
			return nil
		}},
		{"core.uninstallLauncherTask", func() error {
			body, err := st.LauncherAction("uninstall")
			if err != nil || !strings.Contains(body, `"success":true`) {
				return fmt.Errorf("uninstall = %s %v", body, err)
			}
			on, err := st.LauncherInstalled()
			if err != nil || on {
				return fmt.Errorf("installed = %v %v", on, err)
			}
			return nil
		}},
		{"core.runLauncherTaskNow", func() error {
			body, err := st.LauncherAction("run")
			if err != nil || !strings.Contains(body, `"success":false`) || !strings.Contains(body, "启动器任务未安装") {
				return fmt.Errorf("run = %s %v", body, err)
			}
			if _, err := st.LauncherAction("install"); err != nil {
				return err
			}
			body, err = st.LauncherAction("run")
			if err != nil || !strings.Contains(body, `"success":true`) {
				return fmt.Errorf("run installed = %s %v", body, err)
			}
			if _, err := st.LauncherAction("uninstall"); err != nil {
				return err
			}
			return nil
		}},
		{"core.updateTrayMenu", func() error {
			before := st.TrayRevision()
			if err := st.UpdateTray(); err != nil {
				return err
			}
			if st.TrayRevision() != before+1 {
				return fmt.Errorf("revision = %d", st.TrayRevision())
			}
			return nil
		}},
		{"core.getCurrentConfigRules", func() error {
			if _, err := st.WriteConfig(`{"route":{"rules":[{"domain":["parity.example"],"outbound":"direct_out"}]}}`); err != nil {
				return err
			}
			body, err := st.ConfigRules()
			if err != nil || !strings.Contains(body, "parity.example") || !strings.Contains(body, "direct_out") {
				return fmt.Errorf("rules = %s %v", body, err)
			}
			return nil
		}},
		{"core.getBuildInfo", func() error {
			st.SetBinaryPath(filepath.Join(t.TempDir(), "sing-box"))
			info := st.BuildInfo()
			wantVersion := st.AppVersion()
			if fmt.Sprint(info["appVersion"]) != wantVersion || wantVersion == "" || wantVersion == "unknown" || fmt.Sprint(info["platform"]) == "" || fmt.Sprint(info["singboxVersion"]) != "test" || fmt.Sprint(info["framework"]) != "NSGo + TSX" {
				return fmt.Errorf("build info = %#v, want appVersion %q", info, wantVersion)
			}
			return nil
		}},
		{"core.downloadAllRuleProviders", func() error {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, "payload: [all.example]\n")
			}))
			defer server.Close()
			if err := st.SaveRuleProvider(fmt.Sprintf(`{"id":"parity-all","name":"全部下载","type":"clash","url":%q,"enabled":true}`, server.URL)); err != nil {
				return err
			}
			if err := st.SaveRuleProvider(`{"id":"parity-off","name":"未启用","type":"clash","url":"http://127.0.0.1:1/off","enabled":false}`); err != nil {
				return err
			}
			if err := st.SaveRuleProvider(`{"id":"parity-nourl","name":"无地址","type":"local","url":"","enabled":true}`); err != nil {
				return err
			}
			body, err := st.DownloadAllProviders()
			if err != nil || !strings.Contains(body, `"id":"parity-all"`) || !strings.Contains(body, `"success":true`) || !strings.Contains(body, `"id":"parity-nourl"`) || !strings.Contains(body, "No URL") || strings.Contains(body, "parity-off") {
				return fmt.Errorf("downloaded = %s %v", body, err)
			}
			content, err := st.RuleProviderContent("parity-all")
			if err != nil || !strings.Contains(content, "all.example") {
				return fmt.Errorf("content = %s %v", content, err)
			}
			return nil
		}},
		{"core.downloadRuleProvider", func() error {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, "payload: [parity.example]\n")
			}))
			defer server.Close()
			if err := st.SaveRuleProvider(fmt.Sprintf(`{"id":"parity-download","name":"下载","type":"clash","url":%q,"enabled":true}`, server.URL)); err != nil {
				return err
			}
			if err := st.DownloadRuleProvider("parity-download"); err != nil {
				return err
			}
			content, err := st.RuleProviderContent("parity-download")
			if err != nil || !strings.Contains(content, "parity.example") || !strings.Contains(content, `"error":""`) {
				return fmt.Errorf("content = %s %v", content, err)
			}
			return nil
		}},
		{"core.getRuleProviderViewContent", func() error {
			st.SetBinaryPath("")
			dir := filepath.Join(filepath.Dir(st.DB.Path()), "rulesets")
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "parity-srs.srs"), []byte("SRS-not-real"), 0600); err != nil {
				return err
			}
			if err := st.SaveRuleProvider(`{"id":"parity-srs","name":"二进制规则","type":"singbox","url":"https://example.test/parity-srs.srs","enabled":true,"path":"rulesets/parity-srs.srs"}`); err != nil {
				return err
			}
			content, err := st.RuleProviderContent("parity-srs")
			if err != nil || !strings.Contains(content, `"content":null`) || !strings.Contains(content, "sing-box binary not found") {
				return fmt.Errorf("srs view = %s %v", content, err)
			}
			content, err = st.RuleProviderContent("parity-download")
			if err != nil || !strings.Contains(content, `"content"`) || !strings.Contains(content, "parity.example") || !strings.Contains(content, `"error"`) {
				return fmt.Errorf("content = %s %v", content, err)
			}
			return nil
		}},
		{"core.saveRuleProvider", func() error {
			if err := st.SaveRuleProvider(`{"name":"","type":"clash","url":"https://example.test/rules"}`); err == nil {
				return errors.New("empty rule name was accepted")
			}
			if err := st.SaveRuleProvider(`{"name":"缺地址","type":"clash"}`); err == nil {
				return errors.New("remote rule without url was accepted")
			}
			if err := st.SaveRuleProvider(`{"id":"parity-download","name":"缺地址","type":"clash","url":""}`); err == nil {
				return errors.New("remote rule edit without url was accepted")
			}
			before, err := st.RuleProviders()
			if err != nil {
				return err
			}
			if err := st.SaveRuleProvider(`{"name":"下载失败","type":"clash","url":"http://127.0.0.1:1/missing"}`); err == nil {
				return errors.New("failed remote download was kept")
			}
			after, err := st.RuleProviders()
			if err != nil || strings.Contains(after, "下载失败") || after != before {
				return fmt.Errorf("rollback providers = %s %v", after, err)
			}
			if err := st.SaveRuleProvider(`{"name":"对照规则","type":"local","enabled":true,"logical_rule":{"rules":[{"domain":["example.com"]}]}}`); err != nil {
				return err
			}
			body, err := st.RuleProviders()
			if err != nil || !strings.Contains(body, "对照规则") || !strings.Contains(body, "example.com") {
				return fmt.Errorf("providers = %s %v", body, err)
			}
			return nil
		}},
		{"core.getTemplates", func() error {
			body, err := st.TemplateList()
			if err != nil || !strings.Contains(body, "全能分流平衡方案") {
				return fmt.Errorf("templates = %s %v", body, err)
			}
			return nil
		}},
		{"core.getTemplatePolicies", func() error {
			body, err := st.TemplatePolicies("不存在")
			if err != nil || body != `{"policies":[],"dnsServers":[],"dnsPolicies":[],"settings":{}}` {
				return fmt.Errorf("template = %s %v", body, err)
			}
			body, err = st.TemplatePolicies("templates/3.json")
			if err != nil || !strings.Contains(body, "rover_dns_direct") || !strings.Contains(body, `"policies":[`) {
				return fmt.Errorf("balance = %s %v", body, err)
			}
			return nil
		}},
		{"core.importTemplateComplete", func() error {
			path := filepath.Join(t.TempDir(), "mini.json")
			body := `{"policies":[{"type":"default","name":"对照导入","enabled":true,"outbound":"direct_out","ruleSet":["geosite:cn","acl:Apple"]}],"dnsServers":[{"id":"dns-direct","type":"udp","server":"223.5.5.5"}],"dnsPolicies":[{"name":"导入 DNS","server":"dns-direct"}],"settings":{"policy-final-outbound":"selector_out","dashboard-tun-mode":"true"}}`
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				return err
			}
			st.Restore()
			next := rover.NewTestApp(st.DB, []store.Template{{Name: "对照导入模板", Path: path, PolicyCount: 1}})
			next.SetIPLookupURL(lookup.URL)
			next.SetPresetRulesetDir(presetDir)
			next.SetTestService(false, false, false)
			t.Cleanup(next.Restore)
			imported, err := next.ApplyTemplate("对照导入模板")
			if err != nil {
				return err
			}
			var result map[string]any
			if json.Unmarshal([]byte(imported), &result) != nil || result["success"] != true || result["addedCount"] != float64(1) || result["dnsSet"] != true || result["finalOutboundSet"] != true || result["finalOutbound"] != "selector_out" || result["tunSet"] != true || result["tunNeedsAdmin"] != true || result["tunValue"] != true {
				return fmt.Errorf("import = %s %v", imported, err)
			}
			final, err := next.GetSetting("policy-final-outbound", "")
			if err != nil || final != "selector_out" {
				return fmt.Errorf("stored final = %s %v", final, err)
			}
			providers, err := next.RuleProviders()
			if err != nil || !strings.Contains(providers, "geosite:cn") || !strings.Contains(providers, "acl:Apple") {
				return fmt.Errorf("preset providers = %s %v", providers, err)
			}
			st = next
			return nil
		}},
		{"core.getPresetRulesets", func() error {
			body, err := st.PresetRulesets()
			if err != nil {
				return err
			}
			var items []map[string]any
			if err := json.Unmarshal([]byte(body), &items); err != nil || len(items) != 3 {
				return fmt.Errorf("catalog = %s %v", body, err)
			}
			found := map[string]map[string]any{}
			for _, item := range items {
				found[fmt.Sprint(item["id"])] = item
			}
			apple := found["acl:Apple"]
			if apple == nil || apple["name"] != "Apple" || apple["url"] != "https://example.test/apple" || apple["type"] != "clash" || apple["enabled"] != true {
				return fmt.Errorf("acl:Apple = %#v", apple)
			}
			cn := found["geosite:cn"]
			if cn == nil || cn["name"] != "中国域名" || cn["type"] != "singbox" {
				return fmt.Errorf("geosite:cn = %#v", cn)
			}
			ip := found["geoip:cn"]
			if ip == nil || ip["enabled"] != false || ip["url"] != "https://example.test/geoip-cn" {
				return fmt.Errorf("geoip:cn = %#v", ip)
			}
			return nil
		}},
		{"core.getAllRuleSetsGrouped", func() error {
			body, err := st.RuleSetGroups()
			if err != nil {
				return err
			}
			var groups []map[string]any
			if err := json.Unmarshal([]byte(body), &groups); err != nil {
				return err
			}
			seen := map[string]bool{}
			for _, group := range groups {
				key := fmt.Sprint(group["groupKey"])
				seen[key] = true
				items, _ := group["items"].([]any)
				if len(items) == 0 {
					return fmt.Errorf("empty group %s", key)
				}
			}
			for _, key := range []string{"acl", "geosite", "geoip"} {
				if !seen[key] {
					return fmt.Errorf("groups missing %s: %s", key, body)
				}
			}
			if !strings.Contains(body, "acl:Apple") || !strings.Contains(body, "geosite:cn") {
				return fmt.Errorf("grouped catalog missing known items: %s", body)
			}
			return nil
		}},
		{"core.addRuleProvidersFromPreset", func() error {
			body, err := st.ImportPresetProviders(`["geoip:cn","geoip:cn","missing-id"]`)
			if err != nil || !strings.Contains(body, `"added":1`) {
				return fmt.Errorf("preset import = %s %v", body, err)
			}
			again, err := st.ImportPresetProviders(`["geoip:cn"]`)
			if err != nil || !strings.Contains(again, `"updated":1`) || strings.Contains(again, `"added":1`) {
				return fmt.Errorf("preset update = %s %v", again, err)
			}
			providers, err := st.RuleProviders()
			if err != nil || strings.Count(providers, "geoip:cn") != 1 {
				return fmt.Errorf("providers = %s %v", providers, err)
			}
			return nil
		}},
		{"core.getAvailableOutbounds", func() error {
			st.SetConfigPath(filepath.Join(t.TempDir(), "outbounds.json"))
			if _, err := st.WriteConfig(`{"outbounds":[{"type":"selector","tag":"selector_out","outbounds":["direct_out"]},{"type":"direct","tag":"direct_out"},{"type":"block","tag":"block_out"},{"type":"dns","tag":"dns_out"}]}`); err != nil {
				return err
			}
			body, err := st.AvailableOutbounds()
			if err != nil || !strings.Contains(body, "selector_out") || !strings.Contains(body, "direct_out") || strings.Contains(body, "block_out") || strings.Contains(body, "dns_out") {
				return fmt.Errorf("outbounds = %s %v", body, err)
			}
			return nil
		}},
		{"core.fetchIpThroughProxy", func() error {
			st.SetIPLookupURL(lookup.URL)
			if err := st.SetSetting("mixed-port", proxyPort); err != nil {
				return err
			}
			cfg := filepath.Join(t.TempDir(), "proxy-config.json")
			if err := os.WriteFile(cfg, []byte("{}\n"), 0600); err != nil {
				return err
			}
			st.SetConfigPath(cfg)
			st.SetBinaryPath(cfg)
			if !st.KernelRunning() {
				if err := st.SetRunning(true); err != nil {
					return err
				}
			}
			body, err := st.FetchIPThroughProxy()
			if err != nil || !strings.Contains(body, `"ip":"203.0.113.8"`) || !strings.Contains(body, `"country":"测试"`) {
				return fmt.Errorf("proxy ip = %s %v", body, err)
			}
			return nil
		}},
		{"core.fetchIpDirect", func() error {
			st.SetIPLookupURL(lookup.URL)
			body, err := st.FetchIPDirect()
			if err != nil || !strings.Contains(body, `"ip":"203.0.113.8"`) || !strings.Contains(body, `"countryCode":"TS"`) {
				return fmt.Errorf("direct ip = %s %v", body, err)
			}
			return nil
		}},
		{"core.getNetworkInterfaces", func() error {
			items, err := st.NetworkInterfaces()
			if err != nil || len(items) == 0 {
				return fmt.Errorf("interfaces = %#v %v", items, err)
			}
			if fmt.Sprint(items[0]["name"]) == "" || fmt.Sprint(items[0]["address"]) == "" || (items[0]["family"] != "IPv4" && items[0]["family"] != "IPv6") {
				return fmt.Errorf("interface missing name/address/family: %#v", items[0])
			}
			return nil
		}},
		{"config.export", func() error {
			path := filepath.Join(t.TempDir(), "parity.zip")
			if err := st.ExportConfig(path); err != nil {
				return err
			}
			info, err := os.Stat(path)
			if err != nil || info.Size() == 0 {
				return fmt.Errorf("export size = %v %v", info, err)
			}
			reader, err := zip.OpenReader(path)
			if err != nil {
				return err
			}
			defer reader.Close()
			names := map[string]bool{}
			for _, file := range reader.File {
				names[file.Name] = true
			}
			if !names["database.json"] {
				return fmt.Errorf("export entries = %#v", names)
			}
			return nil
		}},
		{"config.import", func() error {
			path := filepath.Join(t.TempDir(), "parity-import.zip")
			if err := st.ExportConfig(path); err != nil {
				return err
			}
			if err := st.DB.SetProfiles(nil); err != nil {
				return err
			}
			if err := st.ImportConfig(path); err != nil {
				return err
			}
			body, err := st.Profiles()
			if err != nil || !strings.Contains(body, "自动") {
				return fmt.Errorf("restored = %s %v", body, err)
			}
			return nil
		}},
		{"logger.getLogDir", func() error {
			dir, err := st.LogDir()
			if err != nil || !strings.HasSuffix(dir, string(filepath.Separator)+"logs") && !strings.HasSuffix(dir, "/logs") {
				return fmt.Errorf("dir = %s %v", dir, err)
			}
			return nil
		}},
		{"logger.getLogFiles", func() error {
			if err := st.WriteAppLog("info", "Parity", "listed"); err != nil {
				return err
			}
			body, err := st.LogFiles()
			if err != nil || !strings.Contains(body, "app-") || !strings.Contains(body, ".log") {
				return fmt.Errorf("files = %s %v", body, err)
			}
			var files []string
			if json.Unmarshal([]byte(body), &files) != nil || len(files) == 0 {
				return fmt.Errorf("files = %s", body)
			}
			raw, err := os.ReadFile(files[0])
			if err != nil || !strings.Contains(string(raw), "[INFO]") || !strings.Contains(string(raw), "[Parity]") || !strings.Contains(string(raw), "listed") {
				return fmt.Errorf("log body = %s %v", raw, err)
			}
			return nil
		}},
		{"logger.clearAllLogs", func() error {
			if err := st.ClearAppLogs(); err != nil {
				return err
			}
			body, err := st.LogFiles()
			if err != nil || body != "[]" {
				return fmt.Errorf("files = %s %v", body, err)
			}
			return nil
		}},
		{"logger.log", func() error {
			if err := st.WriteAppLog("warn", "Parity", "one"); err != nil {
				return err
			}
			body, err := st.LogFiles()
			if err != nil {
				return err
			}
			var files []string
			if json.Unmarshal([]byte(body), &files) != nil || len(files) != 1 {
				return fmt.Errorf("files = %s", body)
			}
			raw, err := os.ReadFile(files[0])
			if err != nil || !strings.Contains(string(raw), "[WARN]") || !strings.Contains(string(raw), "one") {
				return fmt.Errorf("log body = %s %v", raw, err)
			}
			return nil
		}},
		{"logger.logBatch", func() error {
			if err := st.WriteAppLogs(`[{"level":"error","module":"Parity","message":"two"}]`); err != nil {
				return err
			}
			body, err := st.LogFiles()
			if err != nil {
				return err
			}
			var files []string
			if json.Unmarshal([]byte(body), &files) != nil || len(files) != 1 {
				return fmt.Errorf("files = %s", body)
			}
			raw, err := os.ReadFile(files[0])
			if err != nil || !strings.Contains(string(raw), "[ERROR]") || !strings.Contains(string(raw), "two") {
				return fmt.Errorf("log body = %s %v", raw, err)
			}
			return nil
		}},
		{"singbox.getInitialLogLineCount", func() error {
			path := filepath.Join(t.TempDir(), "count.log")
			if err := os.WriteFile(path, []byte("one\ntwo\n"), 0644); err != nil {
				return err
			}
			st.SetLogPath(path)
			body, err := st.KernelLogLineCount()
			if err != nil || !strings.Contains(body, `"lineCount":2`) {
				return fmt.Errorf("count = %s %v", body, err)
			}
			return nil
		}},
		{"singbox.readLog", func() error {
			path := filepath.Join(t.TempDir(), "kernel.log")
			if err := os.WriteFile(path, []byte("old hidden\nproxy accepted parity\n"), 0644); err != nil {
				return err
			}
			st.SetLogPath(path)
			st.SetLogLineSnapshot(1)
			body, err := st.ReadKernelLog(`{"search":"proxy accepted"}`)
			if err != nil || !strings.Contains(body, "proxy accepted parity") || strings.Contains(body, "old hidden") {
				return fmt.Errorf("log = %s %v", body, err)
			}
			return nil
		}},
		{"singbox.clearLog", func() error {
			path := filepath.Join(t.TempDir(), "singbox.log")
			if err := os.WriteFile(path, []byte("stale\n"), 0644); err != nil {
				return err
			}
			st.SetLogPath(path)
			body, err := st.ClearKernelLog()
			if err != nil || !strings.Contains(body, `"success":true`) {
				return fmt.Errorf("clear = %s %v", body, err)
			}
			raw, err := os.ReadFile(path)
			if err != nil || len(raw) != 0 {
				return fmt.Errorf("cleared file = %q %v", raw, err)
			}
			return nil
		}},
		{"roverservice.getInstallationStatus", func() error {
			st.SetTestService(true, true, false)
			body, err := st.InstallationStatus()
			if err != nil || !strings.Contains(body, `"installed":true`) || !strings.Contains(body, `"running":true`) || !strings.Contains(body, `"binaryInstalled":true`) || !strings.Contains(body, `"platform":"`) || !strings.Contains(body, `"supported":true`) {
				return fmt.Errorf("installation = %s %v", body, err)
			}
			return nil
		}},
		{"roverservice.getDnsStatus", func() error {
			st.SetTestService(true, true, true)
			body, err := st.DNSStatus()
			if err != nil || !strings.Contains(body, `"success":true`) || !strings.Contains(body, `"running":true`) {
				return fmt.Errorf("dns = %s %v", body, err)
			}
			st.SetTestService(true, true, false)
			body, err = st.DNSStatus()
			if err != nil || !strings.Contains(body, `"running":false`) {
				return fmt.Errorf("dns stopped = %s %v", body, err)
			}
			return nil
		}},
		{"roverservice.getSingboxStatus", func() error {
			st.SetTestService(true, true, false)
			if err := st.SetRunning(true); err != nil {
				return err
			}
			body, err := st.SingboxStatus()
			if err != nil || !strings.Contains(body, `"success":true`) || !strings.Contains(body, `"running":true`) || !strings.Contains(body, `"pid"`) || !strings.Contains(body, `"startTime"`) {
				return fmt.Errorf("singbox = %s %v", body, err)
			}
			return nil
		}},
		{"roverservice.install", func() error {
			st.SetTestService(false, false, false)
			if err := st.ServiceAction("install"); err != nil {
				return err
			}
			on, err := st.ServiceInstalled()
			if err != nil || !on {
				return fmt.Errorf("installed = %v %v", on, err)
			}
			return nil
		}},
		{"roverservice.uninstall", func() error {
			if err := st.ServiceAction("uninstall"); err != nil {
				return err
			}
			on, err := st.ServiceInstalled()
			if err != nil || on {
				return fmt.Errorf("installed = %v %v", on, err)
			}
			body, err := st.DNSStatus()
			if err != nil || !strings.Contains(body, `"success":false`) {
				return fmt.Errorf("dns after uninstall = %s %v", body, err)
			}
			return nil
		}},
		{"dns.syncState", func() error {
			st.SetTestService(true, true, false)
			if err := st.SetSetting("dns-server-enabled", "false"); err != nil {
				return err
			}
			if err := st.SyncDNS(); err != nil || st.DNSRunning() {
				return fmt.Errorf("dns stayed running=%v %v", st.DNSRunning(), err)
			}
			if err := st.SetSetting("dns-server-enabled", "true"); err != nil {
				return err
			}
			if err := st.SyncDNS(); err != nil || !st.DNSRunning() {
				return fmt.Errorf("dns did not start running=%v %v", st.DNSRunning(), err)
			}
			return nil
		}},
		{"app.quit", func() error {
			if err := st.SetRunning(true); err != nil {
				return err
			}
			if err := st.DB.SetSetting("lightweight-mode", "true"); err != nil {
				return err
			}
			quit := false
			st.SetQuitHook(func() { quit = true })
			if err := st.Quit(); err != nil || !quit || !st.KernelRunning() {
				return fmt.Errorf("lightweight quit=%v running=%v %v", quit, st.KernelRunning(), err)
			}
			if err := st.DB.SetSetting("lightweight-mode", "false"); err != nil {
				return err
			}
			quit = false
			if err := st.Quit(); err != nil || !quit || st.KernelRunning() {
				return fmt.Errorf("full quit=%v running=%v %v", quit, st.KernelRunning(), err)
			}
			return nil
		}},
		{"roverservice.onConfigGenerateStart", func() error {
			_, err := st.Config("direct")
			if err != nil {
				return err
			}
			body, err := st.ConfigEvents()
			if err != nil || !strings.Contains(body, "generate-start") || !strings.Contains(body, "generate-end") || strings.Index(body, "generate-start") > strings.Index(body, "generate-end") {
				return fmt.Errorf("events = %s %v", body, err)
			}
			return nil
		}},
		{"roverservice.onConfigGenerateEnd", func() error {
			body, err := st.ConfigEvents()
			if err != nil || body != "[]" {
				return fmt.Errorf("events were not consumed: %s %v", body, err)
			}
			return nil
		}},
		{"roverservice.onConfigImportStep", func() error {
			path := filepath.Join(t.TempDir(), "events.zip")
			if err := st.ExportConfig(path); err != nil {
				return err
			}
			if err := st.ImportConfig(path); err != nil {
				return err
			}
			body, err := st.ConfigEvents()
			if err != nil || strings.Count(body, "import-step") != 2 {
				return fmt.Errorf("events = %s %v", body, err)
			}
			return nil
		}},
	}
	// ipcParityChecksEnd marks the end of the channel assertion list.
	seen := map[string]bool{}
	for _, check := range checks {
		if seen[check.name] {
			t.Fatalf("duplicate channel %s", check.name)
		}
		seen[check.name] = true
		if err := check.fn(); err != nil {
			t.Fatalf("%s: %v", check.name, err)
		}
	}
	required := []string{
		"db.getProfiles", "db.addProfile", "db.deleteProfile", "db.getSetting", "db.setSetting", "db.setPolicyFinalOutbound",
		"db.updateProfileDetails", "db.updateProfileInterval", "db.updateProfilesOrder", "db.updateProfileContent", "db.getProfileContent", "db.getAllSettings",
		"db.getRuleProviders", "db.updateRuleProvider", "db.deleteRuleProvider", "db.updateRuleProvidersOrder",
		"db.getPolicies", "db.addPolicy", "db.updatePolicy", "db.deletePolicy", "db.addPoliciesBatch", "db.updatePoliciesOrder",
		"db.getDnsPolicies", "db.addDnsPolicy", "db.updateDnsPolicy", "db.deleteDnsPolicy", "db.updateDnsPoliciesOrder",
		"db.getDnsServers", "db.getDnsServerRefs", "db.addDnsServer", "db.updateDnsServer", "db.deleteDnsServer", "db.toggleDnsServerEnabled", "db.updateDnsServersOrder", "db.getProfileNodes",
		"core.takeAutoStart", "core.start", "core.stop", "core.restart", "core.writeConfigFile", "core.getDataDir", "core.isRunning", "core.getStartTime", "core.setSystemProxy", "core.getSystemProxyStatus",
		"core.setAutoLaunch", "core.getAutoLaunch", "core.updateProfile", "core.addSubscriptionProfile", "core.importLocalProfile",
		"core.openUserDataPath", "core.openExternalUrl", "core.getActiveConfig", "core.generateConfig", "core.isServiceInstalled",
		"core.isLauncherTaskInstalled", "core.isLauncherAvailable", "core.installLauncherTask", "core.uninstallLauncherTask", "core.runLauncherTaskNow",
		"core.updateTrayMenu", "core.getCurrentConfigRules", "core.getBuildInfo", "core.downloadAllRuleProviders", "core.downloadRuleProvider", "core.getRuleProviderViewContent", "core.saveRuleProvider",
		"core.getTemplates", "core.getTemplatePolicies", "core.importTemplateComplete", "core.getPresetRulesets", "core.getAllRuleSetsGrouped", "core.addRuleProvidersFromPreset",
		"core.getAvailableOutbounds", "core.fetchIpThroughProxy", "core.fetchIpDirect", "core.getNetworkInterfaces",
		"config.export", "config.import", "logger.getLogDir", "logger.getLogFiles", "logger.clearAllLogs", "logger.log", "logger.logBatch",
		"singbox.getInitialLogLineCount", "singbox.readLog", "singbox.clearLog",
		"roverservice.getInstallationStatus", "roverservice.getDnsStatus", "roverservice.getSingboxStatus", "roverservice.install", "roverservice.uninstall",
		"dns.syncState", "app.quit", "roverservice.onConfigGenerateStart", "roverservice.onConfigGenerateEnd", "roverservice.onConfigImportStep",
	}
	for _, name := range required {
		if !seen[name] {
			t.Fatalf("ipc channel %s has no parity check", name)
		}
	}
	source, err := os.ReadFile("kernel_config_test.go")
	if os.IsNotExist(err) {
		t.Skip("源码目录不可用：-target 测试在独立目录运行，此元测试只在默认目标执行")
	}
	if err != nil {
		t.Fatal(err)
	}
	body := string(source)
	start := strings.Index(body, "func TestIPCChannelParity")
	stop := strings.Index(body[start:], "ipcParityChecksEnd")
	section := body[start : start+stop]
	for _, name := range required {
		marker := `{"` + name + `"`
		at := strings.Index(section, marker)
		if at < 0 {
			t.Fatalf("%s check source missing", name)
		}
		next := strings.Index(section[at+len(marker):], "\n\t\t{")
		chunk := section[at:]
		if next >= 0 {
			chunk = section[at : at+len(marker)+next]
		}
		if !strings.Contains(chunk, "fmt.Errorf") && !strings.Contains(chunk, "errors.New") {
			t.Fatalf("%s does not assert a concrete result", name)
		}
		if needle := semanticNeedles[name]; needle != "" && !strings.Contains(chunk, needle) {
			t.Fatalf("%s does not assert Tauri result %q", name, needle)
		}
	}
}

// semanticNeedles is the concrete Tauri result each ipc.rs channel must prove.
// A check that only looks at a shared function name fails here.
var semanticNeedles = map[string]string{
	"db.getProfiles": "列表甲", "db.addProfile": "甲", "db.deleteProfile": "still present",
	"db.getSetting": "setting =", "db.setSetting": "enabling dns did not start", "db.setPolicyFinalOutbound": "invalid final outbound",
	"db.updateProfileDetails": "乙改", "db.updateProfileInterval": "updateInterval", "db.updateProfilesOrder": "order =",
	"db.updateProfileContent": "direct_out", "db.getProfileContent": "direct_out", "db.getAllSettings": "mixed-port",
	"db.getRuleProviders": "列表规则", "db.updateRuleProvider": "新名", "db.deleteRuleProvider": "parity-rule",
	"db.updateRuleProvidersOrder": "order-b", "db.getPolicies": "列表策略", "db.addPolicy": "对照策略",
	"db.updatePolicy": "对照策略改", "db.deletePolicy": "still present", "db.addPoliciesBatch": "批量", "db.updatePoliciesOrder": "order =",
	"db.getDnsPolicies": "列表 DNS 策略", "db.addDnsPolicy": "dns-direct", "db.updateDnsPolicy": "已改",
	"db.deleteDnsPolicy": "still present", "db.updateDnsPoliciesOrder": "order =",
	"db.getDnsServers": "9.9.9.9", "db.getDnsServerRefs": "引用策略", "db.addDnsServer": "对照 DNS",
	"db.updateDnsServer": "已改 DNS", "db.deleteDnsServer": "still present", "db.toggleDnsServerEnabled": `"enabled":false`,
	"db.updateDnsServersOrder": "order =", "db.getProfileNodes": "US demo",
	"core.takeAutoStart": "empty auto-start", "core.start": "start without config", "core.stop": "kernel did not stop",
	"core.restart": "restart without sing-box", "core.writeConfigFile": "rewrite did not restart", "core.getDataDir": "dir =",
	"core.isRunning": "running =", "core.getStartTime": "start =", "core.setSystemProxy": "proxy off",
	"core.getSystemProxyStatus": "proxy =", "core.setAutoLaunch": "autolaunch on", "core.getAutoLaunch": "autolaunch =",
	"core.updateProfile": "Refresh", "core.addSubscriptionProfile": `"upload":1`, "core.importLocalProfile": "Local",
	"core.openUserDataPath": "opened", "core.openExternalUrl": "non-http url", "core.getActiveConfig": "selector_out",
	"core.generateConfig": `"final": "direct_out"`, "core.isServiceInstalled": "installed after",
	"core.isLauncherTaskInstalled": "launcher unexpectedly installed", "core.isLauncherAvailable": "available =",
	"core.installLauncherTask": `"success":true`, "core.uninstallLauncherTask": "installed =", "core.runLauncherTaskNow": "启动器任务未安装",
	"core.updateTrayMenu": "revision =", "core.getCurrentConfigRules": "parity.example", "core.getBuildInfo": "NSGo + TSX",
	"core.downloadAllRuleProviders": "No URL", "core.downloadRuleProvider": "parity.example", "core.getRuleProviderViewContent": "sing-box binary not found",
	"core.saveRuleProvider": "failed remote download was kept", "core.getTemplates": "全能分流平衡方案", "core.getTemplatePolicies": "rover_dns_direct",
	"core.importTemplateComplete": "tunNeedsAdmin", "core.getPresetRulesets": "中国域名", "core.getAllRuleSetsGrouped": "empty group",
	"core.addRuleProvidersFromPreset": `"added":1`, "core.getAvailableOutbounds": "dns_out",
	"core.fetchIpThroughProxy": "203.0.113.8", "core.fetchIpDirect": "203.0.113.8", "core.getNetworkInterfaces": "name",
	"config.export": "database.json", "config.import": "自动", "logger.getLogDir": "logs", "logger.getLogFiles": "[Parity]",
	"logger.clearAllLogs": `"[]"`, "logger.log": "[WARN]", "logger.logBatch": "[ERROR]",
	"singbox.getInitialLogLineCount": `"lineCount":2`, "singbox.readLog": "proxy accepted parity", "singbox.clearLog": "cleared file",
	"roverservice.getInstallationStatus": `"binaryInstalled":true`, "roverservice.getDnsStatus": `"running":false`,
	"roverservice.getSingboxStatus": `"startTime"`, "roverservice.install": "installed =", "roverservice.uninstall": `"success":false`,
	"dns.syncState": "dns stayed running", "app.quit": "lightweight quit",
	"roverservice.onConfigGenerateStart": "generate-start", "roverservice.onConfigGenerateEnd": "events were not consumed",
	"roverservice.onConfigImportStep": "import-step",
}

// TestIPCHandlerDiff reads every channel from src-tauri/src/ipc.rs and requires
// the parity test to execute a content assertion for that channel. Looking up
// a Go function name is not treated as a semantic diff.
func TestIPCHandlerDiff(t *testing.T) {
	ipc, err := os.ReadFile(filepath.Join("..", "src-tauri", "src", "ipc.rs"))
	if os.IsNotExist(err) {
		t.Skip("源码目录不可用：-target 测试在独立目录运行，此元测试只在默认目标执行")
	}
	if err != nil {
		t.Fatal(err)
	}
	channels := []string{}
	seenChannel := map[string]bool{}
	for _, match := range regexp.MustCompile(`"((?:db|core|config|logger|singbox|roverservice|dns|app):[a-zA-Z0-9]+)"`).FindAllStringSubmatch(string(ipc), -1) {
		if !seenChannel[match[1]] {
			seenChannel[match[1]] = true
			channels = append(channels, match[1])
		}
	}
	if len(channels) != 88 {
		t.Fatalf("ipc.rs channel count = %d, want 88: %v", len(channels), channels)
	}
	source, err := os.ReadFile("kernel_config_test.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(source)
	sectionStart := strings.Index(body, "func TestIPCChannelParity")
	sectionStop := strings.Index(body[sectionStart:], "ipcParityChecksEnd")
	section := body[sectionStart : sectionStart+sectionStop]
	for _, channel := range channels {
		name := strings.ReplaceAll(channel, ":", ".")
		marker := `{"` + name + `"`
		at := strings.Index(section, marker)
		if at < 0 {
			t.Fatalf("%s has no executed content assertion", channel)
		}
		next := strings.Index(section[at+len(marker):], "\n\t\t{")
		chunk := section[at:]
		if next >= 0 {
			chunk = section[at : at+len(marker)+next]
		}
		if !strings.Contains(chunk, "fmt.Errorf") && !strings.Contains(chunk, "errors.New") {
			t.Fatalf("%s does not check a concrete result", channel)
		}
		needle := semanticNeedles[name]
		if needle == "" || !strings.Contains(chunk, needle) {
			t.Fatalf("%s does not assert its Tauri result %q", channel, needle)
		}
	}
	for _, channel := range channels {
		if semanticNeedles[strings.ReplaceAll(channel, ":", ".")] == "" {
			t.Fatalf("%s has no semantic needle", channel)
		}
	}
}

// TestPruneLogArchivesMatchesTauri follows scheduler.rs: daily singbox- and
// app- archives older than 7 days are removed, while recent dailies and
// size-rotated app-DATE-<timestamp>.log files stay.
func TestPruneLogArchivesMatchesTauri(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local)
	files := map[string]bool{
		"singbox-2026-12-01.log":        false,
		"app-2026-12-01.log":            false,
		"singbox-2026-12-15.log":        true,
		"app-2026-12-15.log":            true,
		"app-2026-01-01-1700000000.log": true,
		"singbox-not-a-date.log":        true,
		"app-2026-12-01.txt":            true,
		"other-2026-12-01.log":          true,
	}
	for name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rover.PruneLogArchives(dir, now)
	for name, keep := range files {
		_, err := os.Stat(filepath.Join(dir, name))
		if keep && err != nil {
			t.Fatalf("%s was removed: %v", name, err)
		}
		if !keep && err == nil {
			t.Fatalf("%s was not pruned", name)
		}
	}
}

func TestWriteConfigPreservesProvidedFileWhileRestarting(t *testing.T) {
	st := freshState(t)
	binary := rover.FindSingboxBinary()
	if binary == "" {
		t.Skip("没有本地 sing-box")
	}
	st.SetTestMode(false)
	st.SetBinaryPath(binary)
	dir := filepath.Dir(st.DB.Path())
	configPath := filepath.Join(dir, "config.json")
	st.SetConfigPath(configPath)
	st.SetLogPath(filepath.Join(dir, "kernel.log"))
	st.ResetRuntimeData()
	reserve := func() net.Listener {
		t.Helper()
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	api, mixed := reserve(), reserve()
	apiAddr, mixedPort := api.Addr().String(), mixed.Addr().(*net.TCPAddr).Port
	api.Close()
	mixed.Close()
	for k, v := range map[string]string{"api-url": apiAddr, "mixed-port": fmt.Sprint(mixedPort), "dns-server-enabled": "false", "api-secret": "fixture", "dashboard-mode": "direct"} {
		if err := st.DB.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(configPath, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRunning(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.SetRunning(false) })
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	route, _ := config["route"].(map[string]any)
	if route == nil {
		route = map[string]any{}
		config["route"] = route
	}
	route["rules"] = []any{map[string]any{"domain": []string{"write-config-marker.example"}, "outbound": "direct_out"}}
	provided, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WriteConfig(string(provided)); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), "write-config-marker.example") {
		t.Fatalf("writeConfigFile was overwritten by generated config: %s", after)
	}
}

func waitForConfigContains(t *testing.T, path, needle string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(raw), needle) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("config %s missing %q (err=%v, content=%s)", path, needle, err, raw)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitForConfigEvents(t *testing.T, st *rover.TestApp, want ...string) string {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	collected := ""
	for {
		body, err := st.ConfigEvents()
		if err != nil {
			t.Fatal(err)
		}
		if body != "[]" {
			collected += body
		}
		ready := true
		for _, item := range want {
			if !strings.Contains(collected, item) {
				ready = false
				break
			}
		}
		if ready {
			return collected
		}
		if time.Now().After(deadline) {
			t.Fatalf("config events %v missing; got %s", want, collected)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestConfigMutationsRegenerateAndRestartKernel(t *testing.T) {
	st := freshState(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	st.SetConfigPath(configPath)
	st.SetBinaryPath(configPath)
	st.SetLogPath(filepath.Join(dir, "sing-box.log"))
	st.ResetRuntimeData()
	if err := os.WriteFile(configPath, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRunning(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.SetRunning(false) })
	before, err := st.StartTime()
	if err != nil || before == 0 {
		t.Fatalf("start time = %d %v", before, err)
	}
	if _, err := st.ConfigEvents(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)

	// Policy mutation regenerates config.json and restarts the running kernel.
	if _, err := st.AddPolicy(`{"kind":"default","name":"刷新策略","outbound":"direct_out","rules":"geosite:cn"}`); err != nil {
		t.Fatal(err)
	}
	waitForConfigContains(t, configPath, `"geosite:cn"`)
	waitForConfigEvents(t, st, "generate-start", "generate-end")
	after, err := st.StartTime()
	if err != nil || !st.KernelRunning() || after <= before {
		t.Fatalf("kernel did not restart: running=%v before=%d after=%d %v", st.KernelRunning(), before, after, err)
	}

	// Settings affecting config.json (mixed-port) also trigger it.
	time.Sleep(15 * time.Millisecond)
	mid, _ := st.StartTime()
	if err := st.SetSetting("mixed-port", "18080"); err != nil {
		t.Fatal(err)
	}
	waitForConfigContains(t, configPath, `"listen_port": 18080`)
	waitForConfigEvents(t, st, "generate-start", "generate-end")
	afterSetting, _ := st.StartTime()
	if !st.KernelRunning() || afterSetting <= mid {
		t.Fatalf("kernel did not restart after setting change: before=%d after=%d", mid, afterSetting)
	}

	// DNS server records affect generated DNS config too.
	if _, err := st.AddDNSServer(`{"id":"refresh-dns","name":"刷新 DNS","type":"udp","server":"9.9.9.9","enabled":true}`); err != nil {
		t.Fatal(err)
	}
	waitForConfigContains(t, configPath, `"9.9.9.9"`)
	waitForConfigEvents(t, st, "generate-start", "generate-end")

	// Non-config settings must not regenerate config or restart the kernel.
	time.Sleep(120 * time.Millisecond)
	if _, err := st.ConfigEvents(); err != nil {
		t.Fatal(err)
	}
	beforeNoop, _ := st.StartTime()
	if err := st.SetSetting("app-theme", "dark"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(160 * time.Millisecond)
	events, err := st.ConfigEvents()
	if err != nil || events != "[]" {
		t.Fatalf("non-config setting emitted events: %s %v", events, err)
	}
	afterNoop, _ := st.StartTime()
	if afterNoop != beforeNoop || !st.KernelRunning() {
		t.Fatalf("non-config setting changed kernel state: before=%d after=%d running=%v", beforeNoop, afterNoop, st.KernelRunning())
	}

	// With the kernel stopped, mutations still rewrite config.json without starting it.
	if err := st.SetRunning(false); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("mixed-port", "18081"); err != nil {
		t.Fatal(err)
	}
	waitForConfigContains(t, configPath, `"listen_port": 18081`)
	if st.KernelRunning() {
		t.Fatal("stopped kernel was started by config refresh")
	}
}

func TestStartupMigratesLegacyConfigMode(t *testing.T) {
	st := freshState(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	st.SetConfigPath(configPath)
	legacy := `{"mode":"global","outbounds":[{"type":"direct","tag":"direct_out"}]}`
	if err := os.WriteFile(configPath, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	st.MigrateConfigMode()
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	if _, ok := config["mode"]; ok {
		t.Fatalf("root mode was not removed: %s", raw)
	}
	experimental, _ := config["experimental"].(map[string]any)
	clash, _ := experimental["clash_api"].(map[string]any)
	if clash["default_mode"] != "global" {
		t.Fatalf("default_mode = %#v in %s", clash["default_mode"], raw)
	}
}

func TestImportConfigRefreshesRemoteProfiles(t *testing.T) {
	st := freshState(t)
	dir := filepath.Dir(st.DB.Path())
	st.SetLogPath(filepath.Join(dir, "sing-box.log"))
	content := "proxies: [{name: Old, type: socks5, server: 127.0.0.1, port: 1080}]"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, content)
	}))
	defer server.Close()
	if err := st.DB.SetProfiles([]map[string]any{{"id": "remote-import", "type": "remote", "name": "remote", "url": server.URL}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveProfileContent("remote-import", content); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "backup.zip")
	if err := st.ExportConfig(archive); err != nil {
		t.Fatal(err)
	}
	content = "proxies: [{name: Refreshed, type: socks5, server: 127.0.0.1, port: 1081}]"
	if err := st.DB.SetProfiles(nil); err != nil {
		t.Fatal(err)
	}
	if err := st.ImportConfig(archive); err != nil {
		t.Fatal(err)
	}
	body, err := st.ProfileContent("remote-import")
	if err != nil || !strings.Contains(body, "Refreshed") {
		t.Fatalf("imported remote content = %s %v", body, err)
	}
	events, err := st.ConfigEvents()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(events, "generate-start") || !strings.Contains(events, "generate-end") || strings.Count(events, "import-step") != 2 {
		t.Fatalf("import events = %s %v", events, err)
	}
	if strings.Index(events, "generate-start") > strings.Index(events, "generate-end") {
		t.Fatalf("event order = %s", events)
	}
}

func TestImportConfigFailureLeavesNoEvents(t *testing.T) {
	st := freshState(t)
	if _, err := st.ConfigEvents(); err != nil {
		t.Fatal(err)
	}
	if err := st.ImportConfig(filepath.Join(t.TempDir(), "missing.zip")); err == nil {
		t.Fatal("missing archive was accepted")
	}
	events, err := st.ConfigEvents()
	if err != nil || events != "[]" {
		t.Fatalf("failed import emitted events: %s %v", events, err)
	}
}

func TestClashRuleSetAndInvalidProfile(t *testing.T) {
	for _, fixture := range []string{"payload: [example.org, '+.example.net']", "payload: ['DOMAIN,example.org', 'DST-PORT,443']", "payload: [192.0.2.0/24, '2001:db8::/32']"} {
		if rules := rover.SliceValue(rover.ClashRuleSetToSingbox(fixture)["rules"]); len(rules) == 0 {
			t.Fatalf("no rules for %s", fixture)
		}
	}
	if _, err := rover.DecodeConfigContent("foo: bar"); err == nil {
		t.Fatal("unexpected acceptance of unrelated YAML")
	}
	if err := rover.ParseKernelGroups("A = select, B\nB = select, A"); err == nil {
		t.Fatal("unexpected acceptance of cyclic groups")
	}
}

func TestKernelLogSearchScansFullFileBackward(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sing-box.log")
	var b strings.Builder
	for i := 0; i < 2200; i++ {
		fmt.Fprintf(&b, "+0800 2026-12-19 12:00:00 INFO[0000] noise line %04d padding padding padding padding\n", i)
	}
	// 匹配行在快照之前也必须被搜索到（搜索覆盖完整文件，而不是只搜启动后的新增行）
	b.WriteString("+0800 2026-12-19 12:00:01 INFO[0000] needle alpha oldest\n")
	for i := 0; i < 1500; i++ {
		fmt.Fprintf(&b, "+0800 2026-12-19 12:00:02 INFO[0000] needle alpha middle %04d\n", i)
	}
	// 超过一个扫描块的长行，验证跨块拼接
	long := "+0800 2026-12-19 12:00:03 INFO[0000] needle alpha " + strings.Repeat("x", 70*1024) + " tail\n"
	b.WriteString(long)
	b.WriteString("+0800 2026-12-19 12:00:04 WARN[0000] needle newest\n")
	b.WriteString("+0800 2026-12-19 12:00:05 INFO[0000] needle omega wrong-case\n")
	if err := os.WriteFile(path, []byte(b.String()), 0644); err != nil {
		t.Fatal(err)
	}
	st := freshState(t)
	st.SetLogPath(path)
	st.SetLogLineSnapshot(2000)

	body, err := st.ReadKernelLog(`{"search":"NEEDLE alpha","maxResults":5}`)
	if err != nil {
		t.Fatal(err)
	}
	var limited struct {
		Lines    []string `json:"lines"`
		IsSearch bool     `json:"isSearch"`
	}
	if err := json.Unmarshal([]byte(body), &limited); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	if !limited.IsSearch || len(limited.Lines) != 5 {
		t.Fatalf("limited = %d %v isSearch=%v", len(limited.Lines), limited.Lines, limited.IsSearch)
	}
	if !strings.HasSuffix(limited.Lines[0], "tail") || len(limited.Lines[0]) < 70*1024 {
		t.Fatalf("first match is not the long newest line: len=%d", len(limited.Lines[0]))
	}
	for i := 1; i < 5; i++ {
		want := fmt.Sprintf("middle %04d", 1500-i)
		if !strings.HasSuffix(limited.Lines[i], want) {
			t.Fatalf("line %d = %q, want suffix %q", i, limited.Lines[i], want)
		}
	}

	fullBody, err := st.ReadKernelLog(`{"search":"needle alpha","maxResults":5000}`)
	if err != nil {
		t.Fatal(err)
	}
	var all struct {
		Lines []string `json:"lines"`
	}
	if err := json.Unmarshal([]byte(fullBody), &all); err != nil {
		t.Fatalf("decode full: %v", err)
	}
	if len(all.Lines) != 1502 {
		t.Fatalf("full matches = %d, want 1502", len(all.Lines))
	}
	if !strings.HasSuffix(all.Lines[len(all.Lines)-1], "oldest") {
		t.Fatalf("oldest match before snapshot missing: %q", all.Lines[len(all.Lines)-1])
	}
}
