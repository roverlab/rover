package rover

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/store"
)

const defaultLatencyURL = "https://www.gstatic.com/generate_204"
const groupTestOptions = "url=" + defaultLatencyURL + ", interval=1200, tolerance=50"
const groupRegionalRules = `🇭🇰 香港节点 = url-test, policy-regex-filter=(港|HK|Hong.?Kong), ` + groupTestOptions + `
🇺🇸 美国节点 = url-test, policy-regex-filter=(美|US|USA|United.?States|America), ` + groupTestOptions + `
🇯🇵 日本节点 = url-test, policy-regex-filter=(日|JP|Japan), ` + groupTestOptions + `
🇹🇼 台湾节点 = url-test, policy-regex-filter=(台|臺|TW|Taiwan), ` + groupTestOptions + `
🇸🇬 新加坡节点 = url-test, policy-regex-filter=(坡|SG|Singapore), ` + groupTestOptions + `
🇰🇷 韩国节点 = url-test, policy-regex-filter=(韩|韓|KR|Korea), ` + groupTestOptions
const defaultGroupRules = `🚀 节点选择 = select, ♻️ 自动选择, 🇭🇰 香港节点, 🇺🇸 美国节点, 🇯🇵 日本节点, 🇹🇼 台湾节点, 🇸🇬 新加坡节点, 🇰🇷 韩国节点
♻️ 自动选择 = url-test, 🇭🇰 香港节点, 🇺🇸 美国节点, 🇯🇵 日本节点, 🇹🇼 台湾节点, 🇸🇬 新加坡节点, 🇰🇷 韩国节点, ` + groupTestOptions + `
` + groupRegionalRules

var groupOptionSeparator = regexp.MustCompile(`,\s*(?i)([a-z][\w-]*\s*=)`)

// splitGroupOptions mirrors global-groups.ts optionSeparator (a comma followed
// by "key=") without consuming the key itself.
func splitGroupOptions(text string) []string {
	locs := groupOptionSeparator.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return []string{strings.TrimSpace(text)}
	}
	parts := []string{}
	last := 0
	for _, loc := range locs {
		parts = append(parts, strings.TrimSpace(text[last:loc[0]]))
		keyStart := loc[0] + 1
		for keyStart < loc[1] && (text[keyStart] == ' ' || text[keyStart] == '\t') {
			keyStart++
		}
		last = keyStart
	}
	parts = append(parts, strings.TrimSpace(text[last:]))
	return parts
}

// parseProxySelections mirrors global-groups.ts parseProxySelections: invalid
// entries are ignored one by one instead of discarding the whole map.
func parseProxySelections(raw string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var parsed any
	if json.Unmarshal([]byte(raw), &parsed) != nil || parsed == nil {
		return out
	}
	entries, ok := parsed.(map[string]any)
	if !ok {
		return out
	}
	for group, value := range entries {
		if node, ok := value.(string); ok && group != "" && node != "" {
			out[group] = node
		}
	}
	return out
}

// upgradeGroupRules mirrors global-groups.ts: legacy url-latency-benchmark /
// static lines that use server-tag-regex are converted while reading.
func upgradeGroupRules(text string) string {
	legacy := regexp.MustCompile(`(?i)^(url-latency-benchmark|static)\s*=\s*(.+)$`)
	serverTag := regexp.MustCompile(`(?i)^server-tag-regex\s*=`)
	checkInterval := regexp.MustCompile(`(?i)^check-interval\s*=`)
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, raw := range lines {
		match := legacy.FindStringSubmatch(strings.TrimSpace(raw))
		if match == nil {
			continue
		}
		options := splitGroupOptions(match[2])
		head := options[0]
		rest := options[1:]
		hasServerTag := false
		for _, option := range rest {
			if serverTag.MatchString(strings.TrimSpace(option)) {
				hasServerTag = true
				break
			}
		}
		if !hasServerTag {
			continue
		}
		isTest := strings.ToLower(match[1]) != "static"
		parts := make([]string, 0, len(rest)+1)
		for _, option := range rest {
			option = strings.TrimSpace(option)
			option = serverTag.ReplaceAllString(option, "policy-regex-filter=")
			option = checkInterval.ReplaceAllString(option, "interval=")
			parts = append(parts, option)
		}
		if isTest {
			parts = append(parts, "url=http://www.gstatic.com/generate_204")
		}
		kind := "url-test"
		if !isTest {
			kind = "select"
		}
		lines[i] = strings.TrimSpace(head) + " = " + kind + ", " + strings.Join(parts, ", ")
	}
	return strings.Join(lines, "\n")
}

type kernelGroup struct {
	name, kind    string
	line          int
	refs, members []string
	match         *regexp.Regexp
	options       map[string]any
}

func parseKernelGroups(text string) ([]*kernelGroup, error) {
	text = upgradeGroupRules(text)
	groups := []*kernelGroup{}
	byName := map[string]*kernelGroup{}
	reserved := map[string]bool{"selector_out": true, "direct_out": true, "block_out": true, "chain_front_out": true, "chain_back_out": true, "GLOBAL": true, "DIRECT": true, "REJECT": true}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.EqualFold(line, "[Proxy Group]") {
			continue
		}
		fail := func(note string) ([]*kernelGroup, error) {
			return nil, fmt.Errorf("第 %d 行：%s", i+1, note)
		}
		head := line
		options := map[string]string{}
		loc := groupOptionSeparator.FindAllStringSubmatchIndex(line, -1)
		if len(loc) > 0 {
			head = line[:loc[0][0]]
		}
		for j, at := range loc {
			end := len(line)
			if j+1 < len(loc) {
				end = loc[j+1][0]
			}
			key := strings.ToLower(strings.TrimSpace(line[at[0]+1 : at[1]-1]))
			value := strings.TrimSpace(line[at[1]:end])
			if _, ok := options[key]; ok {
				return fail("未知或重复参数 " + key)
			}
			switch key {
			case "policy-regex-filter", "url", "interval", "tolerance", "alive-checking", "img-url":
			default:
				return fail("未知或重复参数 " + key)
			}
			if value == "" && key != "img-url" {
				return fail(key + " 不能为空")
			}
			options[key] = value
		}
		fields := strings.Split(head, ",")
		definition := strings.TrimSpace(fields[0])
		header := regexp.MustCompile(`(?i)^([^=]+?)\s*=\s*(url-test|select)$`).FindStringSubmatch(definition)
		if header == nil {
			return fail("请用「组名 = url-test, …」或「组名 = select, …」")
		}
		name := strings.TrimSpace(header[1])
		if name == "" || reserved[name] || byName[name] != nil {
			return fail("分组名称重复或已被占用")
		}
		g := &kernelGroup{name: name, line: i + 1, options: map[string]any{}}
		if strings.EqualFold(header[2], "select") {
			g.kind = "selector"
		} else {
			g.kind = "urltest"
		}
		for _, ref := range fields[1:] {
			ref = strings.TrimSpace(ref)
			if ref == "" || strings.Contains(ref, "=") {
				return fail("请在参数前列出引用的分组名称")
			}
			g.refs = append(g.refs, ref)
		}
		g.refs = uniqueStrings(g.refs)
		pattern := options["policy-regex-filter"]
		if pattern != "" {
			var err error
			g.match, err = regexp.Compile("(?i)" + strings.ReplaceAll(pattern, "(?i)", ""))
			if err != nil {
				return fail("正则表达式无效")
			}
		} else if len(g.refs) == 0 {
			return fail("请提供 policy-regex-filter 或引用其他分组")
		}
		checkURL := options["url"]
		if checkURL == "" {
			checkURL = defaultLatencyURL
		}
		u, err := url.Parse(checkURL)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || strings.ContainsAny(checkURL, " \t\r\n") {
			return fail("测速地址应为有效的 HTTP 或 HTTPS 链接")
		}
		num := func(value string, fallback int) int {
			if value == "" {
				return fallback
			}
			n, err := strconv.Atoi(value)
			if err != nil {
				return -1
			}
			return n
		}
		interval, tolerance := num(options["interval"], 1200), num(options["tolerance"], 50)
		if interval < 1 || interval > 86400 {
			return fail("检测间隔应为 1–86400 秒")
		}
		if tolerance < 0 || tolerance > 65535 {
			return fail("容差应为 0–65535 毫秒")
		}
		alive := true
		switch strings.ToLower(options["alive-checking"]) {
		case "", "true":
		case "false":
			alive = false
		default:
			return fail("alive-checking 仅支持 true / false")
		}
		icon := options["img-url"]
		if icon != "" && (!strings.HasPrefix(strings.ToLower(icon), "https://") || strings.ContainsAny(icon, " \t\r\n")) {
			return fail("图标请使用 HTTPS 链接")
		}
		if g.kind == "urltest" {
			idle := interval
			if alive {
				idle = max(86400, 2*interval)
			}
			g.options = map[string]any{"url": checkURL, "interval": fmt.Sprintf("%ds", interval), "tolerance": tolerance, "idle_timeout": fmt.Sprintf("%ds", idle)}
		}
		byName[name] = g
		groups = append(groups, g)
	}
	if len(groups) == 0 {
		return nil, fmt.Errorf("至少保留一个有效分组")
	}
	marks := map[string]int{}
	var visit func(*kernelGroup) error
	visit = func(g *kernelGroup) error {
		if marks[g.name] == 2 {
			return nil
		}
		marks[g.name] = 1
		for _, name := range g.refs {
			ref := byName[name]
			if ref == nil {
				return fmt.Errorf("第 %d 行：找不到分组「%s」", g.line, name)
			}
			if marks[ref.name] == 1 {
				return fmt.Errorf("第 %d 行：分组「%s」循环引用「%s」", g.line, g.name, name)
			}
			if err := visit(ref); err != nil {
				return err
			}
		}
		marks[g.name] = 2
		return nil
	}
	for _, g := range groups {
		if err := visit(g); err != nil {
			return nil, err
		}
	}
	return groups, nil
}

func aggregateKernelNodes(db *store.Store, profiles []map[string]any, settings map[string]string) ([]map[string]any, []string, error) {
	text := strings.TrimSpace(settings["global-group-rules"])
	if text == "" {
		text = defaultGroupRules
	}
	groups, err := parseKernelGroups(text)
	if err != nil {
		return nil, nil, err
	}
	if len(profiles) == 0 {
		return []map[string]any{}, []string{}, nil
	}
	used := map[string]bool{}
	byName := map[string]*kernelGroup{}
	for _, g := range groups {
		used[g.name] = true
		byName[g.name] = g
	}
	nodes := []map[string]any{}
	nodeTags := []string{}
	var firstErr error
	baseFound := false
	for _, p := range profiles {
		path := appDataPath(db, stringValue(p["path"]))
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		cfg, err := decodeConfigContent(string(data))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if _, ok := cfg["outbounds"].([]any); !ok {
			continue
		}
		prefix := strings.TrimSpace(stringValue(p["name"]))
		if prefix == "" {
			prefix = stringValue(p["id"])
		}
		local := map[string]string{}
		start := len(nodes)
		removed := map[string]bool{}
		for _, item := range sliceValue(cfg["outbounds"]) {
			n := mapValue(item)
			if n == nil {
				continue
			}
			kind := stringValue(n["type"])
			original, hasTag := n["tag"].(string)
			if kind == "" || !hasTag || strings.TrimSpace(original) == "" {
				if kind == "selector" || kind == "urltest" {
					removed[original] = true
				}
				continue
			}
			switch kind {
			case "selector", "urltest":
				removed[original] = true
				continue
			case "direct", "block", "dns", "reject":
				continue
			}
			base := prefix + " | " + original
			tag := base
			for suffix := 2; used[tag]; suffix++ {
				tag = fmt.Sprintf("%s [%d]", base, suffix)
			}
			used[tag] = true
			if local[original] == "" {
				local[original] = tag
			}
			n["tag"] = tag
			nodes = append(nodes, n)
			nodeTags = append(nodeTags, tag)
			for _, g := range groups {
				if g.match != nil && g.match.MatchString(original) {
					g.members = append(g.members, tag)
				}
			}
		}
		if len(nodes) == start {
			continue
		}
		baseFound = true
		for _, n := range nodes[start:] {
			if detour := stringValue(n["detour"]); local[detour] != "" {
				n["detour"] = local[detour]
			} else if removed[detour] {
				return nil, nil, fmt.Errorf("订阅节点依赖已移除的源分组，请先调整订阅中的 detour")
			}
		}
	}
	if !baseFound {
		if firstErr != nil {
			return nil, nil, firstErr
		}
		return nil, nil, fmt.Errorf("没有可用的订阅节点")
	}
	resolved := map[string]bool{}
	var resolve func(*kernelGroup)
	resolve = func(g *kernelGroup) {
		if resolved[g.name] {
			return
		}
		refs := []string{}
		for _, name := range g.refs {
			ref := byName[name]
			resolve(ref)
			if len(ref.members) > 0 {
				refs = append(refs, name)
			}
		}
		g.members = append(refs, g.members...)
		resolved[g.name] = true
	}
	groupTags := []string{}
	for _, g := range groups {
		resolve(g)
		if len(g.members) == 0 {
			continue
		}
		groupTags = append(groupTags, g.name)
		g.options["type"], g.options["tag"], g.options["outbounds"] = g.kind, g.name, g.members
		nodes = append(nodes, g.options)
	}
	if len(groupTags) > 0 {
		return nodes, groupTags, nil
	}
	trimmed := strings.TrimSpace(text)
	if trimmed != strings.TrimSpace(defaultGroupRules) && trimmed != strings.TrimSpace(groupRegionalRules) {
		return nil, nil, fmt.Errorf("没有分组匹配可用节点，请检查分组规则")
	}
	return nodes, nodeTags, nil
}
