// Package store keeps the policy page's data away from the TSX view.
// It reads and writes the same JSON shape as Rover's database.json, but only
// a private copy: the real app database is never opened for writing.
package store

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	FinalDirect   = "direct_out"
	FinalBlock    = "block_out"
	FinalSelector = "selector_out"
)

// Policy is one routing rule. Default rules carry an outbound plus rule sets
// and an optional logical rule. Raw rules keep the original JSON object.
type Policy struct {
	ID              string          `json:"id"`
	Type            string          `json:"type"`
	Name            string          `json:"name"`
	Enabled         bool            `json:"enabled"`
	Order           int             `json:"order"`
	CreatedAt       string          `json:"createdAt"`
	UpdatedAt       string          `json:"updatedAt"`
	Outbound        string          `json:"outbound,omitempty"`
	RuleSet         []string        `json:"ruleSet,omitempty"`
	RuleSetBuildIn  []string        `json:"ruleSetBuildIn,omitempty"`
	RuleSetBuildIn2 []string        `json:"rule_set_build_in,omitempty"`
	RuleSetAcl      []string        `json:"ruleSetAcl,omitempty"`
	LogicalRule     json.RawMessage `json:"logical_rule,omitempty"`
	RawData         json.RawMessage `json:"raw_data,omitempty"`
}

// Form is the editor payload. Empty LogicalJSON / RawJSON means "not set".
type Form struct {
	Kind        string
	Name        string
	Outbound    string
	RuleSets    []string
	LogicalJSON string
	RawJSON     string
}

// Template is one preset from resources/presets/templates.json.
type Template struct {
	Name        string
	Description string
	Path        string
	PolicyCount int
}

// Snapshot is the list the window renders. It is a copy; mutating it does
// not change the store until a command is called.
type Snapshot struct {
	Policies      []Policy
	FinalOutbound string
	SourceNote    string
	Path          string
}

type database struct {
	profileCount  int            // Kept alongside the encoded collection, including on import/rollback.
	Policies      []Policy       `json:"policies"`
	Settings      map[string]any `json:"settings"`
	RuleProviders []ruleProvider `json:"ruleProviders"`
	extra         map[string]json.RawMessage
}

type ruleProvider struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	URL         string          `json:"url,omitempty"`
	Type        string          `json:"type,omitempty"`
	Enabled     bool            `json:"enabled"`
	Path        string          `json:"path,omitempty"`
	LastUpdate  string          `json:"last_update,omitempty"`
	ProfileID   string          `json:"profile_id,omitempty"`
	LogicalRule json.RawMessage `json:"logical_rule,omitempty"`
}

// Store owns one database file. All methods are synchronous and not safe for
// concurrent use; the GUI thread is the owner.
type Store struct {
	path       string
	db         database
	providers  map[string]string
	sourceNote string
}

// Open loads path, or creates an empty database when the file is missing.
// A missing file is not filled from the official Rover database or sample policies.
func Open(path, _ string) (*Store, error) {
	s := &Store{path: path, providers: map[string]string{}}
	if path == "" {
		return nil, errors.New("数据文件路径为空")
	}
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := s.decode(raw); err != nil {
			// Tauri db.rs backs the damaged file up once, then falls back to an
			// empty database instead of refusing to start.
			backupCorrupt(path)
			s.db = emptyDatabase()
			s.sourceNote = "数据库损坏，已备份并回退空库 · " + path
		} else {
			s.sourceNote = "当前数据库 · " + path
		}
	case os.IsNotExist(err):
		s.db = emptyDatabase()
		if err := s.persist(); err != nil {
			return nil, err
		}
		s.sourceNote = "新建空数据库 · " + path
	default:
		backupCorrupt(path)
		s.db = emptyDatabase()
		s.sourceNote = "读取数据库失败，已备份并回退空库 · " + path
	}
	s.rebuildProviders()
	s.sortPolicies()
	return s, nil
}

func backupCorrupt(path string) {
	backup := filepath.Join(filepath.Dir(path), "database.corrupt.json.bak")
	if _, err := os.Stat(backup); err == nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(backup), 0o755)
	if raw, err := os.ReadFile(path); err == nil {
		_ = os.WriteFile(backup, raw, 0o644)
	}
}

func (s *Store) ProfileCount() int { return s.db.profileCount }
func (s *Store) PolicyCount() int  { return len(s.db.Policies) }

func (s *Store) Snapshot() Snapshot {
	out := make([]Policy, len(s.db.Policies))
	copy(out, s.db.Policies)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return Snapshot{
		Policies:      out,
		FinalOutbound: s.FinalOutbound(),
		SourceNote:    s.sourceNote,
		Path:          s.path,
	}
}

// HasID reports whether id is used by any collection (Tauri collect_all_ids).
func (s *Store) HasID(id string) bool {
	return s.collectIDs()[id]
}

// UpdatePoliciesOrder mirrors Tauri db::update_policies_order: it updates
// order/updatedAt on the matching records.
func (s *Store) UpdatePoliciesOrder(orders []map[string]any) error {
	for _, order := range orders {
		id := idString(order["id"])
		value := numberToInt(order["order"])
		for i := range s.db.Policies {
			if s.db.Policies[i].ID == id {
				s.db.Policies[i].Order = value
				s.db.Policies[i].UpdatedAt = now()
				break
			}
		}
	}
	sort.SliceStable(s.db.Policies, func(i, j int) bool { return s.db.Policies[i].Order < s.db.Policies[j].Order })
	return s.persist()
}

// UpdateDNSPoliciesOrder mirrors Tauri db::update_dns_policies_order.
func (s *Store) UpdateDNSPoliciesOrder(orders []map[string]any) error {
	records := s.Records("dnsPolicies")
	for _, order := range orders {
		id := idString(order["id"])
		value := numberToInt(order["order"])
		for _, record := range records {
			if idString(record["id"]) == id {
				record["order"] = value
				record["updatedAt"] = now()
				break
			}
		}
	}
	sort.SliceStable(records, func(i, j int) bool {
		return numberToInt(records[i]["order"]) < numberToInt(records[j]["order"])
	})
	return s.ReplaceRecords("dnsPolicies", records)
}

func idString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case int:
		return strconv.Itoa(typed)
	default:
		return ""
	}
}

func numberToInt(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case int64:
		return int(typed)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(typed))
		return n
	default:
		return 0
	}
}

func (s *Store) FinalOutbound() string {
	value, _ := s.db.Settings["policy-final-outbound"].(string)
	if !validFinal(value) {
		return FinalSelector
	}
	return value
}

func (s *Store) SetFinalOutbound(value string) error {
	if !validFinal(value) {
		return errors.New("无效的出站选项")
	}
	if s.db.Settings == nil {
		s.db.Settings = map[string]any{}
	}
	s.db.Settings["policy-final-outbound"] = value
	return s.persist()
}

// Records exposes the non-policy collections used by the full Rover shell.
// Records are copied through JSON so callers cannot mutate the store without
// going through ReplaceRecords.
func (s *Store) Records(collection string) []map[string]any {
	blob, ok := s.db.extra[collection]
	if !ok {
		return []map[string]any{}
	}
	var records []map[string]any
	if json.Unmarshal(blob, &records) != nil || records == nil {
		return []map[string]any{}
	}
	return records
}

func (s *Store) ReplaceRecords(collection string, records []map[string]any) error {
	if strings.TrimSpace(collection) == "" {
		return errors.New("集合名称不能为空")
	}
	if records == nil {
		records = []map[string]any{}
	}
	blob, err := json.Marshal(records)
	if err != nil {
		return fmt.Errorf("序列化数据失败：%w", err)
	}
	if s.db.extra == nil {
		s.db.extra = map[string]json.RawMessage{}
	}
	s.db.extra[collection] = blob
	if collection == "profiles" {
		s.db.profileCount = len(records)
	}
	return s.persist()
}

func (s *Store) Setting(key, fallback string) string {
	if value, ok := s.db.Settings[key].(string); ok {
		return value
	}
	return fallback
}

func (s *Store) SetSetting(key, value string) error {
	return s.SetSettings(map[string]string{key: value})
}

func (s *Store) SetSettings(values map[string]string) error {
	previous := s.db.Settings
	next := make(map[string]any, len(previous)+len(values))
	for key, value := range previous {
		next[key] = value
	}
	for key, value := range values {
		next[key] = value
	}
	s.db.Settings = next
	if err := s.persist(); err != nil {
		s.db.Settings = previous
		return err
	}
	return nil
}

func (s *Store) AllSettings() map[string]string {
	out := map[string]string{}
	for key, value := range s.db.Settings {
		if text, ok := value.(string); ok {
			out[key] = text
		}
	}
	return out
}

func (s *Store) PortConfig() map[string]any {
	settings := s.AllSettings()
	port := settingsOr(settings, "mixed-port", "7890")
	final := s.FinalOutbound()
	rules := make([]any, 0, len(s.db.Policies))
	for _, policy := range s.db.Policies {
		if !policy.Enabled {
			continue
		}
		if policy.Type == "raw" && len(policy.RawData) > 0 {
			var raw map[string]any
			if json.Unmarshal(policy.RawData, &raw) == nil {
				rules = append(rules, raw)
			}
			continue
		}
		if len(policy.LogicalRule) > 0 {
			var logical map[string]any
			if json.Unmarshal(policy.LogicalRule, &logical) == nil && len(logical) > 0 {
				if len(policy.RuleSet) > 0 {
					logical = map[string]any{"type": "logical", "mode": "and", "rules": []any{map[string]any{"rule_set": policy.RuleSet}, logical}}
				}
				logical["outbound"] = policy.Outbound
				rules = append(rules, logical)
				continue
			}
		}
		if len(policy.RuleSet) > 0 {
			rules = append(rules, map[string]any{"rule_set": policy.RuleSet, "outbound": policy.Outbound})
		}
	}
	mode := settingsOr(settings, "dashboard-mode", "rule")
	routeFinal := final
	switch mode {
	case "global":
		rules = []any{}
		routeFinal = FinalSelector
	case "direct":
		rules = []any{}
		routeFinal = FinalDirect
	}
	return map[string]any{
		"log":          map[string]any{"level": settingsOr(settings, "log-level", "warn")},
		"inbounds":     []any{map[string]any{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": port}},
		"route":        map[string]any{"final": routeFinal, "auto_detect_interface": true, "rules": rules, "mode": mode},
		"experimental": map[string]any{"cache_file": map[string]any{"enabled": true}},
	}
}

func settingsOr(settings map[string]string, key, fallback string) string {
	if value := settings[key]; value != "" {
		return value
	}
	return fallback
}

func (s *Store) Toggle(id string) (bool, error) {
	p := s.find(id)
	if p == nil {
		return false, errors.New("未找到该策略")
	}
	p.Enabled = !p.Enabled
	p.UpdatedAt = now()
	return p.Enabled, s.persist()
}

func (s *Store) SetEnabled(ids []string, enabled bool) error {
	if len(ids) == 0 {
		return nil
	}
	stamp := now()
	found := 0
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for i := range s.db.Policies {
		if want[s.db.Policies[i].ID] {
			s.db.Policies[i].Enabled = enabled
			s.db.Policies[i].UpdatedAt = stamp
			found++
		}
	}
	if found == 0 {
		return errors.New("未找到要更新的策略")
	}
	return s.persist()
}

// ResetSample restores the private store to deterministic built-in data.
// It is used by isolated UI tests and never touches the official Rover database.
func (s *Store) ResetSample() error {
	s.db = sampleDatabase()
	s.rebuildProviders()
	s.sortPolicies()
	return s.persist()
}

// ReplacePolicies swaps the whole list. Tests use it to start from an empty page.
func (s *Store) ReplacePolicies(policies []Policy) error {
	if policies == nil {
		policies = []Policy{}
	}
	s.db.Policies = policies
	s.reindex()
	return s.persist()
}

func (s *Store) Delete(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	drop := map[string]bool{}
	for _, id := range ids {
		drop[id] = true
	}
	kept := s.db.Policies[:0]
	for _, p := range s.db.Policies {
		if !drop[p.ID] {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(s.db.Policies) {
		return nil
	}
	s.db.Policies = kept
	s.reindex()
	return s.persist()
}

// Move places id at index inside the currently visible order. Hidden policies
// keep their relative positions among the rows that stay put.
func (s *Store) Move(id string, visible []string, index int) error {
	fromVis := indexOf(visible, id)
	if fromVis < 0 {
		return errors.New("未找到该策略")
	}
	if index < 0 || index >= len(visible) {
		return errors.New("排序位置无效")
	}
	if fromVis == index {
		return nil
	}
	next := append([]string(nil), visible...)
	item := next[fromVis]
	next = append(next[:fromVis], next[fromVis+1:]...)
	if index > len(next) {
		index = len(next)
	}
	next = append(next[:index], append([]string{item}, next[index:]...)...)

	byID := map[string]Policy{}
	for _, p := range s.db.Policies {
		byID[p.ID] = p
	}
	visibleSet := map[string]bool{}
	for _, id := range next {
		visibleSet[id] = true
	}
	cursor := 0
	reordered := make([]Policy, 0, len(s.db.Policies))
	for _, p := range s.db.Policies {
		if visibleSet[p.ID] {
			moved, ok := byID[next[cursor]]
			if !ok {
				return errors.New("排序数据异常")
			}
			reordered = append(reordered, moved)
			cursor++
			continue
		}
		reordered = append(reordered, p)
	}
	s.db.Policies = reordered
	s.reindex()
	return s.persist()
}

func (s *Store) Save(editingID string, form Form) (bool, error) {
	name := strings.TrimSpace(form.Name)
	if name == "" {
		return false, errors.New("策略名称不能为空")
	}
	kind := "default"
	if form.Kind == "raw" {
		kind = "raw"
	}
	var logical json.RawMessage
	var raw json.RawMessage
	if kind == "default" && strings.TrimSpace(form.LogicalJSON) != "" {
		parsed, err := objectJSON(form.LogicalJSON)
		if err != nil {
			return false, fmt.Errorf("高级规则：%w", err)
		}
		if len(parsed) == 0 || string(parsed) == "{}" || string(parsed) == "null" {
			return false, errors.New("高级规则必须是非空对象")
		}
		logical = parsed
	}
	if kind == "raw" {
		text := strings.TrimSpace(form.RawJSON)
		if text == "" {
			text = "{}"
		}
		parsed, err := objectJSON(text)
		if err != nil {
			return false, errors.New("JSON 格式错误，请检查输入")
		}
		raw = parsed
	} else if len(cleanList(form.RuleSets)) == 0 && len(logical) == 0 {
		return false, errors.New("请至少填写一个规则集，或改用原始 JSON 模式")
	}
	outbound := strings.TrimSpace(form.Outbound)
	if outbound == "" {
		outbound = FinalDirect
	}
	stamp := now()
	if editingID != "" {
		p := s.find(editingID)
		if p == nil {
			return false, errors.New("未找到要编辑的策略")
		}
		p.Name = name
		p.Type = kind
		p.UpdatedAt = stamp
		applyKind(p, kind, outbound, cleanList(form.RuleSets), logical, raw)
		return false, s.persist()
	}
	p := Policy{
		ID:        s.newID(),
		Type:      kind,
		Name:      name,
		Enabled:   true,
		Order:     len(s.db.Policies),
		CreatedAt: stamp,
		UpdatedAt: stamp,
	}
	applyKind(&p, kind, outbound, cleanList(form.RuleSets), logical, raw)
	s.db.Policies = append(s.db.Policies, p)
	return true, s.persist()
}

// TemplateImport is the outcome of one preset import, including the DNS,
// final outbound and TUN flags Tauri reports from importTemplateComplete.
type TemplateImport struct {
	Policies         int
	DNSServers       bool
	DNSPolicies      bool
	FinalOutbound    string
	FinalOutboundSet bool
	TunSet           bool
	TunValue         bool
}

func (s *Store) ApplyTemplate(t Template) (TemplateImport, error) {
	count, err := s.applyTemplate(t)
	if err != nil {
		return TemplateImport{}, err
	}
	result := TemplateImport{Policies: count}
	if t.Path == "" {
		return result, nil
	}
	raw, err := os.ReadFile(t.Path)
	if err != nil {
		return result, nil
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return result, nil
	}
	if blob := doc["dnsServers"]; len(blob) > 2 && string(blob) != "null" && string(blob) != "[]" {
		result.DNSServers = true
	}
	if blob := doc["dnsPolicies"]; len(blob) > 2 && string(blob) != "null" && string(blob) != "[]" {
		result.DNSPolicies = true
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(doc["settings"], &settings) == nil {
		if value, ok := settings["policy-final-outbound"]; ok && string(value) != "null" {
			text := strings.Trim(string(value), `"`)
			result.FinalOutbound = text
			result.FinalOutboundSet = text != ""
		}
		if value, ok := settings["dashboard-tun-mode"]; ok {
			var text string
			if json.Unmarshal(value, &text) == nil && (text == "true" || text == "false") {
				result.TunSet = true
				result.TunValue = text == "true"
			}
		}
	}
	return result, nil
}

func (s *Store) applyTemplate(t Template) (int, error) {
	var doc map[string]json.RawMessage
	var incoming []Policy
	if t.Path == "" {
		incoming = builtinPolicyTemplate(t.Name)
		doc = map[string]json.RawMessage{}
	} else {
		raw, err := os.ReadFile(t.Path)
		if err != nil {
			return 0, fmt.Errorf("读取模板文件失败：%w", err)
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return 0, fmt.Errorf("解析模板文件失败：%w", err)
		}
		if blob, ok := doc["policies"]; ok {
			if err := json.Unmarshal(blob, &incoming); err != nil {
				return 0, fmt.Errorf("解析模板策略失败：%w", err)
			}
		}
	}
	if len(incoming) == 0 && t.Path == "" {
		incoming = builtinPolicyTemplate(t.Name)
	}
	if incoming == nil {
		incoming = []Policy{}
	}
	stamp := now()
	used := map[string]bool{}
	if t.Path != "" && len(incoming) == 0 {
		// Tauri allows DNS/settings-only templates and reports success:false
		// only when every section is empty; that is decided by the caller.
	}
	for i := range incoming {
		p := &incoming[i]
		for {
			id := s.newID()
			if !used[id] {
				p.ID = id
				used[id] = true
				break
			}
		}
		if p.Type != "raw" {
			p.Type = "default"
		}
		p.Order = i
		if p.CreatedAt == "" {
			p.CreatedAt = stamp
		}
		p.UpdatedAt = stamp
		if p.Type == "raw" {
			p.RuleSet = nil
			p.RuleSetBuildIn = nil
			p.RuleSetBuildIn2 = nil
			p.RuleSetAcl = nil
			p.Outbound = ""
		}
	}
	previous := s.db
	s.db.Policies = incoming
	s.db.extra = maps.Clone(previous.extra)
	if s.db.extra == nil {
		s.db.extra = make(map[string]json.RawMessage)
	}
	if err := s.applyTemplateDNS(doc); err != nil {
		s.db = previous
		return 0, err
	}
	s.db.Settings = maps.Clone(previous.Settings)
	if s.db.Settings == nil {
		s.db.Settings = make(map[string]any)
	}
	if blob, ok := doc["settings"]; ok {
		var settings map[string]json.RawMessage
		if err := json.Unmarshal(blob, &settings); err != nil {
			s.db = previous
			return 0, fmt.Errorf("解析模板设置失败：%w", err)
		}
		for key, value := range settings {
			if string(value) == "null" {
				continue
			}
			var text string
			if json.Unmarshal(value, &text) != nil {
				text = string(value)
			}
			s.db.Settings[key] = text
		}
	}
	if err := s.persist(); err != nil {
		s.db = previous
		return 0, err
	}
	return len(incoming), nil
}

func (s *Store) ProviderCount() int { return len(s.db.RuleProviders) }

func (s *Store) ProviderRecords() []map[string]any {
	out := make([]map[string]any, 0, len(s.db.RuleProviders))
	for _, provider := range s.db.RuleProviders {
		record := map[string]any{"id": provider.ID, "name": provider.Name, "url": provider.URL, "enabled": provider.Enabled, "type": provider.Type, "path": provider.Path, "last_update": provider.LastUpdate}
		if provider.ProfileID != "" {
			record["profile_id"] = provider.ProfileID
		}
		if len(provider.LogicalRule) > 0 && string(provider.LogicalRule) != "null" {
			var logical any
			if json.Unmarshal(provider.LogicalRule, &logical) == nil {
				record["logical_rule"] = logical
			}
		}
		out = append(out, record)
	}
	return out
}

// UpsertPresetProviders writes preset rule sets into the provider list.
// An id that already exists is refreshed in place; a new id is appended.
// Entries without an id are ignored. It returns how many were added and
// how many were updated.
func (s *Store) UpsertPresetProviders(items []map[string]any) (int, int, error) {
	if len(items) == 0 {
		return 0, 0, nil
	}
	records := s.ProviderRecords()
	index := map[string]int{}
	for i, record := range records {
		if id, _ := record["id"].(string); id != "" {
			index[id] = i
		}
	}
	added, updated := 0, 0
	changed := false
	for _, item := range items {
		id, _ := item["id"].(string)
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		name, _ := item["name"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		typeName, _ := item["type"].(string)
		if typeName == "" {
			typeName = "clash"
		}
		enabled := true
		if value, ok := item["enabled"].(bool); ok {
			enabled = value
		}
		urlText, _ := item["url"].(string)
		if i, ok := index[id]; ok {
			records[i]["name"] = name
			records[i]["url"] = urlText
			records[i]["type"] = typeName
			records[i]["enabled"] = enabled
			if path, _ := item["path"].(string); path != "" {
				records[i]["path"] = path
			}
			updated++
			changed = true
			continue
		}
		record := map[string]any{"id": id, "name": name, "url": urlText, "type": typeName, "enabled": enabled}
		if path, _ := item["path"].(string); path != "" {
			record["path"] = path
		}
		index[id] = len(records)
		records = append(records, record)
		added++
		changed = true
	}
	if !changed {
		return 0, 0, nil
	}
	if err := s.SetProviders(records); err != nil {
		return 0, 0, err
	}
	return added, updated, nil
}

func (s *Store) SetProviders(records []map[string]any) error {
	providers := make([]ruleProvider, 0, len(records))
	for _, record := range records {
		id, _ := record["id"].(string)
		name, _ := record["name"].(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		provider := ruleProvider{ID: id, Name: name}
		if value, ok := record["url"].(string); ok {
			provider.URL = value
		}
		if value, ok := record["type"].(string); ok {
			provider.Type = value
		}
		if value, ok := record["enabled"].(bool); ok {
			provider.Enabled = value
		}
		if value, ok := record["path"].(string); ok {
			provider.Path = value
		}
		if value, ok := record["last_update"].(string); ok {
			provider.LastUpdate = value
		}
		if value, ok := record["profile_id"].(string); ok {
			provider.ProfileID = value
		}
		if value, ok := record["logical_rule"]; ok && value != nil {
			provider.LogicalRule, _ = json.Marshal(value)
		}
		providers = append(providers, provider)
	}
	s.db.RuleProviders = providers
	s.rebuildProviders()
	return s.persist()
}

func (s *Store) SetProfiles(records []map[string]any) error {
	return s.ReplaceRecords("profiles", records)
}
func (s *Store) SetDNSPolicies(records []map[string]any) error {
	return s.ReplaceRecords("dnsPolicies", records)
}

func (s *Store) ProviderName(raw string) string {
	name := strings.TrimPrefix(raw, "acl:")
	if mapped, ok := s.providers[name]; ok && mapped != "" {
		return mapped
	}
	if i := strings.IndexByte(raw, ':'); i >= 0 {
		return raw[i+1:]
	}
	return raw
}

func (s *Store) find(id string) *Policy {
	for i := range s.db.Policies {
		if s.db.Policies[i].ID == id {
			return &s.db.Policies[i]
		}
	}
	return nil
}

func (s *Store) decode(raw []byte) error {
	var bag map[string]json.RawMessage
	if err := json.Unmarshal(raw, &bag); err != nil {
		return err
	}
	// Tauri db.rs normalize(false) keeps only these six collections.
	known := map[string]bool{"profiles": true, "settings": true, "ruleProviders": true, "policies": true, "dnsServers": true, "dnsPolicies": true}
	s.db = database{Settings: map[string]any{}, extra: map[string]json.RawMessage{}}
	if blob, ok := bag["policies"]; ok {
		records, err := normalizeRecords(blob, []string{"preferred_outbound", "preferredOutbound"})
		if err != nil {
			return err
		}
		data, err := json.Marshal(records)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &s.db.Policies); err != nil {
			return err
		}
	}
	if blob, ok := bag["settings"]; ok {
		if err := json.Unmarshal(blob, &s.db.Settings); err != nil {
			return err
		}
	}
	if blob, ok := bag["ruleProviders"]; ok {
		records, err := normalizeRecords(blob, nil)
		if err != nil {
			return err
		}
		data, err := json.Marshal(records)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &s.db.RuleProviders); err != nil {
			return err
		}
	}
	legacyProfileKeys := []string{"nodes", "proxySelections", "proxySelection", "selected", "usedRuleProviderIds", "policies", "dnsPolicies", "dnsServerDetours"}
	for _, key := range []string{"profiles", "dnsServers", "dnsPolicies"} {
		blob, ok := bag[key]
		if !ok {
			continue
		}
		var records []map[string]any
		if err := json.Unmarshal(blob, &records); err != nil {
			return err
		}
		for _, record := range records {
			if record == nil {
				continue
			}
			if id, ok := record["id"]; ok {
				record["id"] = normalizeAnyID(id)
			}
			if key == "profiles" {
				for _, drop := range legacyProfileKeys {
					delete(record, drop)
				}
			}
		}
		if records == nil {
			records = []map[string]any{}
		}
		data, err := json.Marshal(records)
		if err != nil {
			return err
		}
		s.db.extra[key] = data
		if key == "profiles" {
			s.db.profileCount = len(records)
		}
	}
	for key, blob := range bag {
		if !known[key] {
			continue
		}
		if key == "profiles" || key == "dnsServers" || key == "dnsPolicies" {
			continue
		}
		if key == "policies" || key == "settings" || key == "ruleProviders" {
			continue
		}
		s.db.extra[key] = blob
	}
	if s.db.Policies == nil {
		s.db.Policies = []Policy{}
	}
	if s.db.Settings == nil {
		s.db.Settings = map[string]any{}
	}
	return nil
}

func normalizeRecords(raw json.RawMessage, drop []string) ([]map[string]any, error) {
	var records []map[string]any
	if err := json.Unmarshal(raw, &records); err != nil {
		return nil, err
	}
	for _, record := range records {
		if record == nil {
			continue
		}
		record["id"] = normalizeAnyID(record["id"])
		for _, key := range drop {
			delete(record, key)
		}
	}
	if records == nil {
		records = []map[string]any{}
	}
	return records, nil
}

func normalizeAnyID(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

// DataDir returns the directory that owns database.json.
func (s *Store) DataDir() string { return filepath.Dir(s.path) }

// NewID allocates a Tauri-compatible short id unused by this database.
func (s *Store) NewID() string { return s.newID() }

func (s *Store) applyTemplateDNS(doc map[string]json.RawMessage) error {
	// Tauri importTemplateComplete merges DNS servers even when the template
	// has none (existing ones are kept but disabled), and clears DNS policies
	// before adding the template's list.
	var servers []map[string]any
	if blob, ok := doc["dnsServers"]; ok {
		if err := json.Unmarshal(blob, &servers); err != nil {
			return fmt.Errorf("解析模板 DNS 服务器失败：%w", err)
		}
	}
	existing := make(map[string]map[string]any)
	previous := s.Records("dnsServers")
	for _, server := range previous {
		id, _ := server["id"].(string)
		existing[id] = server
	}
	merged := make([]map[string]any, 0, len(servers)+len(previous))
	seen := make(map[string]bool)
	for _, server := range servers {
		id, _ := server["id"].(string)
		if id == "" || seen[id] {
			continue
		}
		entry := existing[id]
		if entry == nil {
			entry = make(map[string]any)
		}
		maps.Copy(entry, server)
		entry["order"] = len(merged)
		merged = append(merged, entry)
		seen[id] = true
	}
	for _, server := range previous {
		id, _ := server["id"].(string)
		if !seen[id] {
			server["enabled"] = false
			merged = append(merged, server)
		}
	}
	serverData, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	s.db.extra["dnsServers"] = serverData

	var policies []map[string]any
	if raw, ok := doc["dnsPolicies"]; ok {
		if err := json.Unmarshal(raw, &policies); err != nil {
			return fmt.Errorf("解析模板 DNS 策略失败：%w", err)
		}
	}
	used := map[string]bool{}
	stamp := now()
	for i, policy := range policies {
		if policy == nil {
			return errors.New("模板 DNS 策略必须为对象")
		}
		if policy["type"] == "raw" {
			delete(policy, "ruleSet")
			delete(policy, "ruleSetBuildIn")
			delete(policy, "ruleSetAcl")
		}
		for {
			id := s.newID()
			if !used[id] {
				policy["id"] = id
				used[id] = true
				break
			}
		}
		policy["order"] = i
		policy["createdAt"] = stamp
		policy["updatedAt"] = stamp
	}
	if policies == nil {
		policies = []map[string]any{}
	}
	policyData, err := json.Marshal(policies)
	if err != nil {
		return err
	}
	s.db.extra["dnsPolicies"] = policyData
	return nil
}

func (s *Store) rebuildProviders() {
	s.providers = map[string]string{}
	for _, p := range s.db.RuleProviders {
		if p.Name == "" {
			continue
		}
		if p.ID != "" {
			s.providers[p.ID] = p.Name
		}
		s.providers[p.Name] = p.Name
	}
}

// AddPolicyRecord mirrors Tauri db::add_policy for raw policy objects.
func (s *Store) AddPolicyRecord(raw map[string]any) (string, error) {
	blob, err := json.Marshal(raw)
	if err != nil {
		return "", err
	}
	var policy Policy
	if err := json.Unmarshal(blob, &policy); err != nil {
		return "", err
	}
	if policy.Type == "raw" {
		policy.RuleSet = nil
		policy.RuleSetBuildIn = nil
		policy.RuleSetBuildIn2 = nil
		policy.RuleSetAcl = nil
		policy.Outbound = ""
	}
	policy.ID = s.newID()
	nowStamp := now()
	policy.CreatedAt = nowStamp
	policy.UpdatedAt = nowStamp
	s.db.Policies = append(s.db.Policies, policy)
	return policy.ID, s.persist()
}

// UpdatePolicyRecord mirrors Tauri db::update_policy for raw policy objects.
func (s *Store) UpdatePolicyRecord(id string, updates map[string]any) error {
	for i := range s.db.Policies {
		if s.db.Policies[i].ID != id {
			continue
		}
		blob, err := json.Marshal(s.db.Policies[i])
		if err != nil {
			return err
		}
		var merged map[string]any
		if err := json.Unmarshal(blob, &merged); err != nil {
			return err
		}
		isRaw := stringValue(merged["type"]) == "raw" || stringValue(updates["type"]) == "raw"
		for key, value := range updates {
			if isRaw && (key == "ruleSet" || key == "outbound") {
				continue
			}
			if key == "id" {
				continue
			}
			merged[key] = value
		}
		merged["updatedAt"] = now()
		blob, err = json.Marshal(merged)
		if err != nil {
			return err
		}
		var updated Policy
		if err := json.Unmarshal(blob, &updated); err != nil {
			return err
		}
		s.db.Policies[i] = updated
		return s.persist()
	}
	return nil
}

// AddPolicyRecords mirrors Tauri db::add_policies_batch.
func (s *Store) AddPolicyRecords(items []map[string]any, clearFirst bool) (int, error) {
	if clearFirst {
		s.db.Policies = []Policy{}
	}
	added := 0
	for _, raw := range items {
		if !clearFirst {
			name := stringValue(raw["name"])
			if name != "" {
				duplicate := false
				for _, existing := range s.db.Policies {
					if existing.Name == name {
						duplicate = true
						break
					}
				}
				if duplicate {
					continue
				}
			}
		}
		blob, err := json.Marshal(raw)
		if err != nil {
			return added, err
		}
		var policy Policy
		if err := json.Unmarshal(blob, &policy); err != nil {
			return added, err
		}
		if policy.Type == "raw" {
			policy.RuleSet = nil
			policy.RuleSetBuildIn = nil
			policy.RuleSetBuildIn2 = nil
			policy.RuleSetAcl = nil
			policy.Outbound = ""
		}
		policy.ID = s.newID()
		stamp := now()
		policy.CreatedAt = stamp
		policy.UpdatedAt = stamp
		s.db.Policies = append(s.db.Policies, policy)
		added++
	}
	return added, s.persist()
}

func stringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	default:
		return ""
	}
}

func (s *Store) sortPolicies() {
	sort.SliceStable(s.db.Policies, func(i, j int) bool {
		return s.db.Policies[i].Order < s.db.Policies[j].Order
	})
	s.reindex()
}

func (s *Store) reindex() {
	for i := range s.db.Policies {
		s.db.Policies[i].Order = i
	}
}

func (s *Store) persist() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("创建数据目录失败：%w", err)
	}
	body, err := s.marshal()
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return fmt.Errorf("写入数据文件失败：%w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("替换数据文件失败：%w", err)
	}
	return nil
}

func (s *Store) marshal() ([]byte, error) {
	root := map[string]any{}
	for key, blob := range s.db.extra {
		var value any
		if json.Unmarshal(blob, &value) == nil {
			root[key] = value
		}
	}
	root["policies"] = s.db.Policies
	settings := s.db.Settings
	if settings == nil {
		settings = map[string]any{}
	}
	root["settings"] = settings
	if s.db.RuleProviders != nil {
		root["ruleProviders"] = s.db.RuleProviders
	} else {
		root["ruleProviders"] = []ruleProvider{}
	}
	for _, key := range []string{"profiles", "dnsServers", "dnsPolicies"} {
		if _, ok := root[key]; !ok {
			root[key] = []any{}
		}
	}
	body, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("序列化数据失败：%w", err)
	}
	return append(body, '\n'), nil
}

func applyKind(p *Policy, kind, outbound string, sets []string, logical, raw json.RawMessage) {
	if kind == "raw" {
		p.Outbound = ""
		p.RuleSet = nil
		p.LogicalRule = nil
		p.RawData = raw
		return
	}
	p.RawData = nil
	p.Outbound = outbound
	p.RuleSet = sets
	p.LogicalRule = logical
}

func objectJSON(text string) (json.RawMessage, error) {
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return nil, err
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, errors.New("必须是对象")
	}
	body, err := json.Marshal(value)
	return body, err
}

func cleanList(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func validFinal(value string) bool {
	return value == FinalDirect || value == FinalBlock || value == FinalSelector
}

func indexOf(values []string, id string) int {
	for i, value := range values {
		if value == id {
			return i
		}
	}
	return -1
}

func now() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

var idAlphabet = "0123456789abcdefghijklmnopqrstuvwxyz"

// newID matches rover-core db::short_id: four hex digits from the timestamp
// tail plus four random base36 characters, retried until unused.
func (s *Store) newID() string {
	existing := s.collectIDs()
	for {
		millis := time.Now().UnixMilli() % 1679616
		timePart := strconv.FormatInt(millis, 16)
		if len(timePart) > 4 {
			timePart = timePart[len(timePart)-4:]
		}
		buf := make([]byte, 4)
		_, _ = rand.Read(buf)
		var random strings.Builder
		for _, b := range buf {
			random.WriteByte(idAlphabet[int(b)%len(idAlphabet)])
		}
		id := timePart + random.String()
		if !existing[id] {
			return id
		}
	}
}

func (s *Store) collectIDs() map[string]bool {
	ids := map[string]bool{}
	for _, p := range s.db.Policies {
		ids[p.ID] = true
	}
	for _, p := range s.db.RuleProviders {
		ids[p.ID] = true
	}
	for _, key := range []string{"profiles", "dnsServers", "dnsPolicies"} {
		for _, record := range s.Records(key) {
			if id, _ := record["id"].(string); id != "" {
				ids[id] = true
			}
		}
	}
	return ids
}

func newID() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		n := time.Now().UnixNano()
		for i := range buf {
			buf[i] = chars[int(n)%len(chars)]
			n /= int64(len(chars))
		}
		return string(buf)
	}
	for i := range buf {
		buf[i] = chars[int(buf[i])%len(chars)]
	}
	return string(buf)
}

func emptyDatabase() database {
	return database{
		Policies:      []Policy{},
		Settings:      map[string]any{},
		RuleProviders: []ruleProvider{},
		extra:         map[string]json.RawMessage{},
	}
}

func sampleDatabase() database {
	stamp := now()
	return database{
		Policies: []Policy{
			{ID: "sample01", Type: "default", Name: "Bootstrap DNS直连", Outbound: FinalDirect, Enabled: true, Order: 0, CreatedAt: stamp, UpdatedAt: stamp, LogicalRule: json.RawMessage(`{"type":"logical","mode":"or","rules":[{"ip_cidr":["223.5.5.5"]},{"ip_cidr":["120.53.53.53"]}]}`)},
			{ID: "sample02", Type: "raw", Name: "私有网络", Enabled: true, Order: 1, CreatedAt: stamp, UpdatedAt: stamp, RawData: json.RawMessage(`{"ip_is_private":true,"outbound":"direct_out"}`)},
			{ID: "sample03", Type: "default", Name: "苹果服务", Outbound: FinalDirect, Enabled: true, Order: 2, CreatedAt: stamp, UpdatedAt: stamp, RuleSet: []string{"acl:Apple"}},
			{ID: "sample04", Type: "default", Name: "国外穿墙", Outbound: FinalSelector, Enabled: true, Order: 3, CreatedAt: stamp, UpdatedAt: stamp, RuleSet: []string{"geosite:geolocation-!cn", "geosite:google", "geoip:google", "acl:ProxyGFWlist"}},
			{ID: "sample05", Type: "default", Name: "国内域名直连", Outbound: FinalDirect, Enabled: false, Order: 4, CreatedAt: stamp, UpdatedAt: stamp, RuleSet: []string{"acl:ChinaDomain", "acl:SteamCN"}},
		},
		Settings:      map[string]any{"policy-final-outbound": FinalSelector},
		RuleProviders: []ruleProvider{{ID: "Apple", Name: "Apple"}},
		extra:         map[string]json.RawMessage{},
	}
}

// LoadTemplates reads the preset manifest. Missing files yield an empty list.
func LoadTemplates(dir string) []Template {
	raw, err := os.ReadFile(filepath.Join(dir, "templates.json"))
	if err != nil {
		return builtinTemplates()
	}
	var list []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Path        string `json:"path"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	out := make([]Template, 0, len(list))
	for _, item := range list {
		path := filepath.Join(dir, filepath.FromSlash(item.Path))
		count := 0
		if body, err := os.ReadFile(path); err == nil {
			var doc struct {
				Policies []Policy `json:"policies"`
			}
			if json.Unmarshal(body, &doc) == nil {
				count = len(doc.Policies)
			}
		}
		name := item.Name
		if name == "" {
			name = "未命名模板"
		}
		out = append(out, Template{Name: name, Description: item.Description, Path: path, PolicyCount: count})
	}
	return out
}

// Path returns the private database path.
func (s *Store) Path() string { return s.path }

// WritePortConfig writes the safe port-mode sing-box configuration.
func (s *Store) WritePortConfig(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("配置路径为空")
	}
	body, err := json.MarshalIndent(s.PortConfig(), "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o644)
}

// ImportJSON replaces the private database after validating its JSON shape.
func (s *Store) ImportJSON(raw []byte) error {
	if err := s.decode(raw); err != nil {
		return fmt.Errorf("解析导入数据库失败：%w", err)
	}
	s.rebuildProviders()
	s.sortPolicies()
	return s.persist()
}

// DemoPath is the private database used when the user does not pass --db.
func builtinPolicyTemplate(name string) []Policy {
	stamp := now()
	switch name {
	case "🌍 国外代理+其余直连":
		return []Policy{{Type: "default", Name: "国外站点代理", Enabled: true, Outbound: FinalSelector, RuleSet: []string{"geosite:geolocation-!cn"}, CreatedAt: stamp, UpdatedAt: stamp}, {Type: "default", Name: "国内直连", Enabled: true, Outbound: FinalDirect, RuleSet: []string{"geosite:cn"}, CreatedAt: stamp, UpdatedAt: stamp}}
	case "🔒 国内直连+其余代理":
		return []Policy{{Type: "default", Name: "国内域名直连", Enabled: true, Outbound: FinalDirect, RuleSet: []string{"geosite:cn"}, CreatedAt: stamp, UpdatedAt: stamp}, {Type: "default", Name: "国内 IP 直连", Enabled: true, Outbound: FinalDirect, RuleSet: []string{"geoip:cn"}, CreatedAt: stamp, UpdatedAt: stamp}}
	default:
		return []Policy{{Type: "default", Name: "私有网络直连", Enabled: true, Outbound: FinalDirect, RuleSet: []string{"private"}, CreatedAt: stamp, UpdatedAt: stamp}, {Type: "default", Name: "国内站点直连", Enabled: true, Outbound: FinalDirect, RuleSet: []string{"geosite:cn"}, CreatedAt: stamp, UpdatedAt: stamp}, {Type: "default", Name: "国外站点代理", Enabled: true, Outbound: FinalSelector, RuleSet: []string{"geosite:geolocation-!cn"}, CreatedAt: stamp, UpdatedAt: stamp}}
	}
}

func builtinTemplates() []Template {
	return []Template{
		{Name: "🌍 国外代理+其余直连", Description: "已知国外站点走代理，其余流量直连。", PolicyCount: 2},
		{Name: "🔒 国内直连+其余代理", Description: "国内流量直连，其余流量走代理。", PolicyCount: 2},
		{Name: "🚀 全能分流平衡方案", Description: "国内直连、国外代理的综合分流方案。", PolicyCount: 3},
	}
}

func DemoPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "roverlab.rover", "data", "database.json"), nil
}

// PresetsDir looks for resources/presets next to the executable and up the
// tree (the repository's shared resources/ directory), then in the working
// directory.
func PresetsDir() string {
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for up := 0; up < 6; up++ {
			candidates = append(candidates, filepath.Join(dir, "resources", "presets"), filepath.Join(dir, "presets"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for up := 0; up < 6; up++ {
			candidates = append(candidates, filepath.Join(dir, "resources", "presets"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	candidates = append(candidates,
		filepath.Join("..", "resources", "presets"),
		filepath.Join("resources", "presets"),
	)
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, "templates.json")); err == nil {
			abs, absErr := filepath.Abs(dir)
			if absErr == nil {
				return abs
			}
			return dir
		}
	}
	if len(candidates) == 0 {
		return filepath.Join("resources", "presets")
	}
	return candidates[len(candidates)-1]
}
