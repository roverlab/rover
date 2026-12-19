package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// OutboundLabel matches the React page: selector_out reads as 代理 in a row
// and as 当前选择 when it is the unmatched-traffic fallback.
func OutboundLabel(outbound string, finalMode bool) string {
	switch outbound {
	case FinalDirect:
		return "直连"
	case FinalBlock:
		return "拦截"
	case FinalSelector:
		if finalMode {
			return "当前选择"
		}
		return "代理"
	case "":
		return "未设置"
	default:
		return outbound
	}
}

// OutboundTone is 1 accent, 2 success, 3 danger. Empty outbound is 0.
func OutboundTone(outbound string) int {
	switch outbound {
	case "":
		return 0
	case FinalDirect:
		return 2
	case FinalBlock:
		return 3
	default:
		return 1
	}
}

func (p Policy) IsRaw() bool { return p.Type == "raw" }

// Outbound follows the React page: raw rules that carry an action do not show
// an outbound chip. Other raw rules read raw_data.outbound.
func (p Policy) OutboundValue() string {
	if p.IsRaw() {
		var raw map[string]any
		if json.Unmarshal(p.RawData, &raw) != nil {
			return ""
		}
		if _, ok := raw["action"]; ok {
			return ""
		}
		value, _ := raw["outbound"].(string)
		return value
	}
	return p.Outbound
}

func (p Policy) RuleSets() []string {
	if p.IsRaw() || len(p.RuleSet) == 0 {
		return nil
	}
	out := make([]string, 0, len(p.RuleSet))
	for _, value := range p.RuleSet {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}
	return out
}

func (p Policy) RuleCount() int {
	if p.IsRaw() {
		return 0
	}
	if n := countLogical(p.LogicalRule); n > 0 {
		return n
	}
	return len(p.RuleSets())
}

func (p Policy) Subtitle() string {
	if p.IsRaw() {
		return "原始 JSON"
	}
	return fmt.Sprintf("共 %d 个规则", p.RuleCount())
}

func (p Policy) Matches(query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return true
	}
	fields := []string{p.Name, p.OutboundValue(), OutboundLabel(p.OutboundValue(), false)}
	fields = append(fields, p.RuleSets()...)
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), query) {
			return true
		}
	}
	return false
}

func (p Policy) RuleSetText(lookup func(string) string) string {
	sets := p.RuleSets()
	if len(sets) == 0 {
		return ""
	}
	lines := make([]string, 0, len(sets))
	for _, set := range sets {
		name := set
		if lookup != nil {
			name = lookup(set)
		}
		lines = append(lines, "规则集 · "+name)
	}
	return strings.Join(lines, "\n")
}

func (p Policy) LogicalText() string {
	if len(p.LogicalRule) == 0 || string(p.LogicalRule) == "null" {
		return ""
	}
	var logical map[string]any
	if json.Unmarshal(p.LogicalRule, &logical) != nil {
		return string(p.LogicalRule)
	}
	mode, _ := logical["mode"].(string)
	if mode == "" {
		mode = "or"
	}
	lines := []string{fmt.Sprintf("逻辑模式 %s · 共 %d 条规则", strings.ToUpper(mode), countLogical(p.LogicalRule))}
	if rules, ok := logical["rules"].([]any); ok {
		for _, rule := range rules {
			describeRule(rule, 1, &lines)
		}
	}
	return strings.Join(lines, "\n")
}

func (p Policy) RawText() string {
	if len(p.RawData) == 0 {
		return "{}"
	}
	var value any
	if json.Unmarshal(p.RawData, &value) != nil {
		return string(p.RawData)
	}
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return string(p.RawData)
	}
	return string(body)
}

func (p Policy) LogicalEditorText() string {
	if len(p.LogicalRule) == 0 || string(p.LogicalRule) == "null" {
		return ""
	}
	var value any
	if json.Unmarshal(p.LogicalRule, &value) != nil {
		return string(p.LogicalRule)
	}
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return string(p.LogicalRule)
	}
	return string(body)
}

func (p Policy) CreatedText() string { return formatTime(p.CreatedAt) }
func (p Policy) UpdatedText() string { return formatTime(p.UpdatedAt) }

func countLogical(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var logical struct {
		Rules []json.RawMessage `json:"rules"`
	}
	if json.Unmarshal(raw, &logical) != nil || len(logical.Rules) == 0 {
		return 0
	}
	total := 0
	for _, rule := range logical.Rules {
		var typed struct {
			Type  string            `json:"type"`
			Rules []json.RawMessage `json:"rules"`
		}
		if json.Unmarshal(rule, &typed) == nil && typed.Type == "logical" && len(typed.Rules) > 0 {
			total += countLogical(rule)
			continue
		}
		total++
	}
	return total
}

func describeRule(rule any, depth int, lines *[]string) {
	obj, ok := rule.(map[string]any)
	if !ok {
		return
	}
	pad := strings.Repeat("  ", depth)
	if obj["type"] == "logical" {
		mode, _ := obj["mode"].(string)
		if mode == "" {
			mode = "or"
		}
		*lines = append(*lines, fmt.Sprintf("%s• 逻辑组 (%s)", pad, strings.ToUpper(mode)))
		if rules, ok := obj["rules"].([]any); ok {
			for _, sub := range rules {
				describeRule(sub, depth+1, lines)
			}
		}
		return
	}
	parts := make([]string, 0, len(obj))
	for key, value := range obj {
		if key == "type" {
			continue
		}
		parts = append(parts, key+": "+renderValue(value))
	}
	if len(parts) > 0 {
		*lines = append(*lines, pad+"• "+strings.Join(parts, "；"))
	}
}

func renderValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			parts = append(parts, renderValue(item))
		}
		return strings.Join(parts, ", ")
	default:
		body, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(body)
	}
}

func formatTime(iso string) string {
	if iso == "" {
		return "—"
	}
	parsed, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, iso)
	}
	if err != nil {
		return iso
	}
	return parsed.In(time.Local).Format("2006-01-02 15:04:05")
}

// SplitLines keeps non-empty trimmed lines, used by the rule-set editor.
func SplitLines(text string) []string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
