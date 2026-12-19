package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingDatabaseStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	demo := filepath.Join(dir, "demo", "database.json")
	s, err := Open(demo, filepath.Join(dir, "ignored.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot(); len(got.Policies) != 0 || got.SourceNote == "" {
		t.Fatalf("snapshot = %+v", got)
	}
	if len(s.Records("profiles")) != 0 {
		t.Fatalf("profiles=%v", s.Records("profiles"))
	}
	if _, err := s.Save("", Form{Kind: "default", Name: "新增", Outbound: FinalSelector, RuleSets: []string{"geoip:cn"}}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(demo, "")
	if err != nil {
		t.Fatal(err)
	}
	if policies := reloaded.Snapshot().Policies; len(policies) != 1 || policies[0].Name != "新增" {
		t.Fatalf("policies = %+v", policies)
	}
}

func TestSaveValidationAndReorder(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "database.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("", Form{Name: "  "}); err == nil {
		t.Fatal("empty name accepted")
	}
	if _, err := s.Save("", Form{Kind: "default", Name: "空规则"}); err == nil {
		t.Fatal("empty rule accepted")
	}
	if _, err := s.Save("", Form{Kind: "raw", Name: "坏 JSON", RawJSON: "["}); err == nil {
		t.Fatal("invalid json accepted")
	}
	created, err := s.Save("", Form{Kind: "raw", Name: "原始", RawJSON: `{"outbound":"direct_out"}`})
	if err != nil || !created {
		t.Fatal(err)
	}
	policies := s.Snapshot().Policies
	first := policies[0].ID
	visible := make([]string, len(policies))
	for i, p := range policies {
		visible[i] = p.ID
	}
	if err := s.Move(first, visible, len(visible)-1); err != nil {
		t.Fatal(err)
	}
	moved := s.Snapshot().Policies
	if moved[len(moved)-1].ID != first {
		t.Fatalf("last = %s, want %s", moved[len(moved)-1].ID, first)
	}
	if _, err := s.Toggle(first); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete([]string{first}); err != nil {
		t.Fatal(err)
	}
}

func TestOutboundAndRuleText(t *testing.T) {
	raw := Policy{Type: "raw", RawData: json.RawMessage(`{"action":"resolve","outbound":"dns_out"}`)}
	if raw.OutboundValue() != "" {
		t.Fatalf("action rule outbound = %q", raw.OutboundValue())
	}
	plain := Policy{Type: "raw", RawData: json.RawMessage(`{"ip_is_private":true,"outbound":"direct_out"}`)}
	if plain.OutboundValue() != FinalDirect || OutboundLabel(plain.OutboundValue(), false) != "直连" {
		t.Fatalf("plain raw = %q", plain.OutboundValue())
	}
	logical := Policy{Type: "default", LogicalRule: json.RawMessage(`{"type":"logical","mode":"or","rules":[{"ip_cidr":["1.1.1.1"]},{"type":"logical","mode":"and","rules":[{"port":[53]}]}]}`)}
	if logical.RuleCount() != 2 {
		t.Fatalf("count = %d", logical.RuleCount())
	}
	if !logical.Matches("1.1.1.1") && logical.Subtitle() == "" {
		t.Fatal("subtitle empty")
	}
	if OutboundLabel(FinalSelector, true) != "当前选择" || OutboundLabel(FinalSelector, false) != "代理" {
		t.Fatal("selector label")
	}
}

func TestTemplateReplacesPolicies(t *testing.T) {
	dir := t.TempDir()
	preset := filepath.Join(dir, "templates")
	if err := os.MkdirAll(preset, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"policies":[{"id":"old","type":"default","name":"模板策略","outbound":"selector_out","enabled":true}],"settings":{"policy-final-outbound":"direct_out","dns-unmatched-server":"template-dns","dns-server-enabled":false},"dnsServers":[{"id":"template-dns","type":"local","enabled":true}],"dnsPolicies":[{"id":"old-dns","server":"template-dns","enabled":true}]}`
	if err := os.WriteFile(filepath.Join(preset, "one.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(preset, "templates.json"), []byte(`[{"name":"方案","description":"说明","path":"one.json"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	templates := LoadTemplates(preset)
	if len(templates) != 1 || templates[0].PolicyCount != 1 {
		t.Fatalf("templates = %+v", templates)
	}
	s, err := Open(filepath.Join(dir, "database.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceRecords("dnsServers", []map[string]any{{"id": "existing", "enabled": true}}); err != nil {
		t.Fatal(err)
	}
	imported, err := s.ApplyTemplate(templates[0])
	if err != nil || imported.Policies != 1 {
		t.Fatal(err)
	}
	got := s.Snapshot()
	if len(got.Policies) != 1 || got.Policies[0].ID == "old" || got.FinalOutbound != FinalDirect {
		t.Fatalf("snapshot = %+v", got)
	}
	servers := s.Records("dnsServers")
	if len(servers) != 2 || servers[0]["id"] != "template-dns" || servers[1]["enabled"] != false {
		t.Fatalf("servers = %+v", servers)
	}
	if policies := s.Records("dnsPolicies"); len(policies) != 1 || policies[0]["id"] == "old-dns" {
		t.Fatalf("DNS policies = %+v", policies)
	}
	if s.Setting("dns-unmatched-server", "") != "template-dns" || s.Setting("dns-server-enabled", "") != "false" {
		t.Fatalf("DNS settings = %+v", s.AllSettings())
	}
	if err := s.SetSetting("dns-server-enabled", "true"); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.Path(), "")
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Setting("dns-server-enabled", "") != "true" {
		t.Fatal("template settings overwrote a later edit")
	}
}

func TestLoadNormalizesLegacyIDsAndFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "database.json")
	body := `{
		"profiles":[{"id":1,"name":"old","nodes":[],"proxySelections":{}}],
		"ruleProviders":[{"id":2,"name":"rule","enabled":true}],
		"policies":[{"id":3,"type":"default","name":"legacy","outbound":"direct_out","preferred_outbound":"x","preferredOutbound":"y","order":0}],
		"dnsServers":[{"id":4,"name":"dns"}],
		"dnsPolicies":[{"id":5,"name":"dns-policy","server":"4"}],
		"settings":{"mixed-port":"7890"}
	}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "database.corrupt.json.bak")); err == nil {
		t.Fatal("legacy database was backed up as corrupt")
	}
	policies := s.Snapshot().Policies
	if len(policies) != 1 || policies[0].ID != "3" {
		t.Fatalf("policies = %+v", policies)
	}
	if profiles := s.Records("profiles"); len(profiles) != 1 || profiles[0]["id"] != "1" {
		t.Fatalf("profiles = %+v", profiles)
	}
	if _, ok := s.Records("profiles")[0]["nodes"]; ok {
		t.Fatalf("legacy profile field kept: %+v", s.Records("profiles")[0])
	}
	if providers := s.ProviderRecords(); len(providers) != 1 || providers[0]["id"] != "2" {
		t.Fatalf("providers = %+v", providers)
	}
	if servers := s.Records("dnsServers"); len(servers) != 1 || servers[0]["id"] != "4" {
		t.Fatalf("dns servers = %+v", servers)
	}
	if dnsPolicies := s.Records("dnsPolicies"); len(dnsPolicies) != 1 || dnsPolicies[0]["id"] != "5" {
		t.Fatalf("dns policies = %+v", dnsPolicies)
	}
	// Saving must not write back preferred_outbound/preferredOutbound.
	if err := s.SetSetting("mixed-port", "7891"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "preferred_outbound") || strings.Contains(string(raw), "preferredOutbound") {
		t.Fatalf("legacy policy fields written back: %s", raw)
	}
	reopened, err := Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Snapshot().Policies) != 1 || reopened.Snapshot().Policies[0].ID != "3" {
		t.Fatalf("reopened = %+v", reopened.Snapshot().Policies)
	}
}

func TestTemplateWithoutPoliciesKeepsEmptyArray(t *testing.T) {
	dir := t.TempDir()
	preset := filepath.Join(dir, "settings-only.json")
	body := `{"settings":{"policy-final-outbound":"direct_out"}}`
	if err := os.WriteFile(preset, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "database.json")
	s, err := Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("", Form{Kind: "default", Name: "旧", Outbound: FinalDirect, RuleSets: []string{"geoip:cn"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyTemplate(Template{Name: "仅设置", Path: preset}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(parsed["policies"])) != "[]" {
		t.Fatalf("policies field = %s", parsed["policies"])
	}
}

func TestUpsertPresetProviders(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "database.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetProviders([]map[string]any{{"id": "acl:Apple", "name": "旧名称", "url": "https://old.example/apple", "type": "clash", "enabled": false}}); err != nil {
		t.Fatal(err)
	}
	added, updated, err := s.UpsertPresetProviders([]map[string]any{
		{"id": "acl:Apple", "name": "Apple", "url": "https://example.test/apple", "type": "clash", "enabled": true},
		{"id": "geosite:cn", "name": "cn", "url": "", "type": "singbox", "enabled": true, "path": "geosite/cn.srs"},
		{"id": "", "name": "跳过"},
		{"id": "acl:NoName", "name": "  "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if added != 1 || updated != 1 {
		t.Fatalf("added=%d updated=%d", added, updated)
	}
	records := s.ProviderRecords()
	if len(records) != 2 {
		t.Fatalf("providers = %+v", records)
	}
	apple := records[0]
	if apple["name"] != "Apple" || apple["url"] != "https://example.test/apple" || apple["enabled"] != true {
		t.Fatalf("updated provider = %+v", apple)
	}
	cn := records[1]
	if cn["id"] != "geosite:cn" || cn["path"] != "geosite/cn.srs" || cn["type"] != "singbox" {
		t.Fatalf("added provider = %+v", cn)
	}
	again, refreshed, err := s.UpsertPresetProviders([]map[string]any{{"id": "missing", "name": " "}})
	if err != nil || again != 0 || refreshed != 0 {
		t.Fatalf("noop import added=%d updated=%d err=%v", again, refreshed, err)
	}
}
