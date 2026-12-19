package rover

// Clash / Mihomo 配置与规则集到 sing-box 的转换。
// 与 src/services/singbox.ts、crates/rover-core 的 clash_rule_set.rs 保持一致。

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	yaml "go.yaml.in/yaml/v3"
)

var clashTypeMap = map[string]string{
	"ss":        "shadowsocks",
	"socks5":    "socks",
	"http":      "http",
	"vmess":     "vmess",
	"vless":     "vless",
	"trojan":    "trojan",
	"hysteria2": "hysteria2",
	"tuic":      "tuic",
	"anytls":    "anytls",
}

func stringValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case bool:
		return strconv.FormatBool(t)
	default:
		return fmt.Sprint(t)
	}
}

func mapValue(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func sliceValue(v any) []any {
	var out []any
	switch s := v.(type) {
	case []any:
		return s
	case []string:
		for _, item := range s {
			out = append(out, item)
		}
	case []int:
		for _, item := range s {
			out = append(out, item)
		}
	case []map[string]any:
		for _, item := range s {
			out = append(out, item)
		}
	}
	return out
}

func stringSlice(v any) []string {
	if items, ok := v.([]string); ok {
		return items
	}
	items := sliceValue(v)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		} else if item != nil {
			out = append(out, stringValue(item))
		}
	}
	return out
}

func portNumber(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err == nil {
			return n
		}
	}
	return 0
}

func parseMbps(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case string:
		re := regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)\s*(?:mbps|mb/s)?$`)
		m := re.FindStringSubmatch(strings.TrimSpace(t))
		if m == nil {
			return 0, false
		}
		n, err := strconv.ParseFloat(m[1], 64)
		return n, err == nil
	}
	return 0, false
}

func mapOutboundTag(tag string) string {
	switch strings.ToUpper(tag) {
	case "DIRECT":
		return "direct_out"
	case "REJECT", "BLOCK":
		return "block_out"
	default:
		return tag
	}
}

func buildTransport(network string, wsOpts, grpcOpts map[string]any) map[string]any {
	network = strings.ToLower(network)
	if network == "" || network == "tcp" {
		return nil
	}
	switch network {
	case "ws":
		t := map[string]any{"type": "ws"}
		if wsOpts != nil {
			if p := stringValue(wsOpts["path"]); p != "" {
				t["path"] = p
			}
			if headers := mapValue(wsOpts["headers"]); len(headers) > 0 {
				cp := map[string]any{}
				for k, v := range headers {
					cp[k] = stringValue(v)
				}
				t["headers"] = cp
			}
		}
		return t
	case "grpc":
		name := ""
		if grpcOpts != nil {
			name = stringValue(grpcOpts["grpc-service-name"])
		}
		return map[string]any{"type": "grpc", "service_name": name}
	case "h2":
		return map[string]any{"type": "http"}
	}
	return nil
}

var pluginFieldOrder = []string{"mode", "host", "path", "tls", "mux", "skip-cert-verify", "obfs", "obfs-host"}
var pluginBoolAsString = map[string]bool{"skip-cert-verify": true, "tls": true}

func buildShadowsocksPluginOpts(opts map[string]any) string {
	parts := []string{}
	seen := map[string]bool{}
	appendKey := func(key string, value any) {
		if value == nil || value == "" {
			return
		}
		if b, ok := value.(bool); ok {
			if !b {
				return
			}
			if pluginBoolAsString[key] {
				parts = append(parts, key+"=true")
			} else {
				parts = append(parts, key+"=1")
			}
			return
		}
		parts = append(parts, key+"="+stringValue(value))
	}
	for _, key := range pluginFieldOrder {
		value, ok := opts[key]
		if !ok {
			continue
		}
		seen[key] = true
		appendKey(key, value)
	}
	extra := make([]string, 0)
	for key := range opts {
		if !seen[key] {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)
	for _, key := range extra {
		appendKey(key, opts[key])
	}
	return strings.Join(parts, ";")
}

func convertProxyNodeToOutbound(node map[string]any) map[string]any {
	kind := strings.ToLower(stringValue(node["type"]))
	singboxType, ok := clashTypeMap[kind]
	if !ok {
		return nil
	}
	name := stringValue(node["name"])
	server := stringValue(node["server"])
	port := portNumber(node["port"])
	tfo := false
	if b, ok := node["tfo"].(bool); ok {
		tfo = b
	}
	skipCert := false
	if b, ok := node["skip-cert-verify"].(bool); ok {
		skipCert = b
	}
	fingerprint := stringValue(node["client-fingerprint"])
	applyAgentTLS := func(tls map[string]any) {
		if fingerprint != "" {
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": fingerprint}
		}
	}
	switch kind {
	case "ss":
		out := map[string]any{"type": singboxType, "tag": name, "server": server, "server_port": port, "method": stringValue(node["cipher"])}
		if pw := stringValue(node["password"]); pw != "" {
			out["password"] = pw
		}
		if tfo {
			out["tcp_fast_open"] = true
		}
		plugin := stringValue(node["plugin"])
		if plugin == "v2ray-plugin" || plugin == "obfs-local" {
			out["plugin"] = plugin
			if opts := mapValue(node["plugin-opts"]); opts != nil {
				out["plugin_opts"] = buildShadowsocksPluginOpts(opts)
			}
		}
		return out
	case "socks5":
		out := map[string]any{"type": singboxType, "tag": name, "server": server, "server_port": port, "version": "5"}
		if v := stringValue(node["username"]); v != "" {
			out["username"] = v
		}
		if v := stringValue(node["password"]); v != "" {
			out["password"] = v
		}
		return out
	case "http":
		out := map[string]any{"type": singboxType, "tag": name, "server": server, "server_port": port}
		if v := stringValue(node["username"]); v != "" {
			out["username"] = v
		}
		if v := stringValue(node["password"]); v != "" {
			out["password"] = v
		}
		return out
	case "vmess":
		out := map[string]any{"type": singboxType, "tag": name, "server": server, "server_port": port, "uuid": stringValue(node["uuid"]), "alter_id": portNumber(node["alterId"]), "security": stringValue(node["cipher"])}
		if tr := buildTransport(stringValue(node["network"]), mapValue(node["ws-opts"]), mapValue(node["grpc-opts"])); tr != nil {
			out["transport"] = tr
		}
		if raw, ok := node["skip-cert-verify"]; ok && raw != nil {
			tls := map[string]any{"enabled": true, "insecure": skipCert}
			applyAgentTLS(tls)
			out["tls"] = tls
		}
		if tfo {
			out["tcp_fast_open"] = true
		}
		return out
	case "vless":
		out := map[string]any{"type": singboxType, "tag": name, "server": server, "server_port": port, "uuid": stringValue(node["uuid"])}
		if flow := stringValue(node["flow"]); flow != "" {
			out["flow"] = flow
		}
		if tr := buildTransport(stringValue(node["network"]), mapValue(node["ws-opts"]), mapValue(node["grpc-opts"])); tr != nil {
			out["transport"] = tr
		}
		if truthy(node["tls"]) {
			tls := map[string]any{"enabled": true, "insecure": skipCert, "server_name": stringValue(node["servername"])}
			if ro := mapValue(node["reality-opts"]); ro != nil {
				pk := stringValue(ro["public-key"])
				sid := stringValue(ro["short-id"])
				if pk != "" && sid != "" {
					tls["reality"] = map[string]any{"enabled": true, "public_key": pk, "short_id": sid}
				}
			}
			applyAgentTLS(tls)
			out["tls"] = tls
		}
		if tfo {
			out["tcp_fast_open"] = true
		}
		return out
	case "hysteria2":
		out := map[string]any{
			"type": singboxType, "tag": name, "server": server, "server_port": port,
			"tls": map[string]any{"enabled": true, "insecure": skipCert, "server_name": stringValue(node["sni"])},
		}
		if v := stringValue(node["password"]); v != "" {
			out["password"] = v
		}
		if up, ok := parseMbps(node["up"]); ok {
			out["up_mbps"] = up
		}
		if down, ok := parseMbps(node["down"]); ok {
			out["down_mbps"] = down
		}
		if tfo {
			out["tcp_fast_open"] = true
		}
		return out
	case "tuic":
		tls := map[string]any{"enabled": true, "insecure": skipCert, "server_name": stringValue(node["sni"])}
		if alpn := stringSlice(node["alpn"]); len(alpn) > 0 {
			tls["alpn"] = alpn
		}
		out := map[string]any{"type": singboxType, "tag": name, "server": server, "server_port": port, "uuid": stringValue(node["uuid"]), "tls": tls}
		if v := stringValue(node["password"]); v != "" {
			out["password"] = v
		}
		if v := stringValue(node["congestion-controller"]); v != "" {
			out["congestion_control"] = v
		}
		if v := stringValue(node["udp-relay-mode"]); v != "" {
			out["udp_relay_mode"] = v
		}
		if tfo {
			out["tcp_fast_open"] = true
		}
		return out
	case "trojan":
		out := map[string]any{
			"type": singboxType, "tag": name, "server": server, "server_port": port,
			"tls": map[string]any{"enabled": true, "insecure": skipCert, "server_name": stringValue(node["sni"])},
		}
		if v := stringValue(node["password"]); v != "" {
			out["password"] = v
		}
		if tr := buildTransport(stringValue(node["network"]), mapValue(node["ws-opts"]), mapValue(node["grpc-opts"])); tr != nil {
			out["transport"] = tr
		}
		if tfo {
			out["tcp_fast_open"] = true
		}
		return out
	case "anytls":
		tls := map[string]any{"enabled": true, "insecure": skipCert, "server_name": stringValue(node["sni"])}
		applyAgentTLS(tls)
		if alpn := stringSlice(node["alpn"]); len(alpn) > 0 {
			tls["alpn"] = alpn
		}
		out := map[string]any{"type": singboxType, "tag": name, "server": server, "server_port": port, "password": stringValue(node["password"]), "tls": tls}
		if v, ok := node["idle-session-check-interval"]; ok && v != nil {
			out["idle_session_check_interval"] = stringValue(v) + "s"
		}
		if v, ok := node["idle-session-timeout"]; ok && v != nil {
			out["idle_session_timeout"] = stringValue(v) + "s"
		}
		if v, ok := node["min-idle-session"]; ok && v != nil {
			out["min_idle_session"] = v
		}
		if tfo {
			out["tcp_fast_open"] = true
		}
		return out
	}
	return nil
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t == "true" || t == "1"
	case float64:
		return t != 0
	}
	return false
}

func mapGroupType(kind string) string {
	switch kind {
	case "select":
		return "selector"
	case "url-test", "fallback":
		return "urltest"
	default:
		return kind
	}
}

func convertProxyGroupToOutbound(group map[string]any) map[string]any {
	kind := stringValue(group["type"])
	singboxType := mapGroupType(kind)
	proxies := stringSlice(group["proxies"])
	base := map[string]any{"type": singboxType, "tag": stringValue(group["name"]), "outbounds": proxies}
	if singboxType == "urltest" {
		base["url"] = "http://www.gstatic.com/generate_204"
		if interval, ok := group["interval"]; ok && interval != nil {
			if n, ok2 := interval.(float64); ok2 && n > 0 {
				if n > 600 {
					n = 600
				}
				base["interval"] = fmt.Sprintf("%ss", strconv.FormatFloat(n, 'f', -1, 64))
			} else if n, ok3 := interval.(int); ok3 && n > 0 {
				if n > 600 {
					n = 600
				}
				base["interval"] = fmt.Sprintf("%ds", n)
			}
		}
		if kind == "url-test" {
			tolerance := portNumber(group["tolerance"])
			if tolerance == 0 {
				tolerance = 50
			}
			base["tolerance"] = tolerance
		}
	}
	return base
}

func buildClashOutbounds(config map[string]any) []any {
	loadBalanceNames := map[string]bool{}
	groups := sliceValue(config["proxy-groups"])
	for _, item := range groups {
		group := mapValue(item)
		if group != nil && stringValue(group["type"]) == "load-balance" {
			loadBalanceNames[stringValue(group["name"])] = true
		}
	}

	proxies := []any{}
	validProxyTags := map[string]bool{}
	for _, item := range sliceValue(config["proxies"]) {
		node := mapValue(item)
		if node == nil {
			continue
		}
		out := convertProxyNodeToOutbound(node)
		if out == nil {
			continue
		}
		proxies = append(proxies, out)
		validProxyTags[stringValue(out["tag"])] = true
	}

	candidates := []map[string]any{}
	validGroupTags := map[string]bool{}
	for _, item := range groups {
		group := mapValue(item)
		if group == nil || stringValue(group["type"]) == "load-balance" {
			continue
		}
		candidates = append(candidates, group)
		validGroupTags[stringValue(group["name"])] = true
	}

	outbounds := append([]any{}, proxies...)
	for _, group := range candidates {
		refs := []string{}
		for _, name := range stringSlice(group["proxies"]) {
			if loadBalanceNames[name] {
				continue
			}
			if validProxyTags[name] || validGroupTags[name] {
				refs = append(refs, mapOutboundTag(name))
			}
		}
		if len(refs) == 0 {
			refs = []string{"direct_out"}
		}
		clone := map[string]any{}
		for k, v := range group {
			clone[k] = v
		}
		clone["proxies"] = refs
		outbounds = append(outbounds, convertProxyGroupToOutbound(clone))
	}
	return outbounds
}

var domainSuffixStrip = regexp.MustCompile(`^[+.]*`)

func normalizeDomainSuffix(value string) (string, bool) {
	t := strings.ToLower(strings.TrimSpace(value))
	t = domainSuffixStrip.ReplaceAllString(t, "")
	if t == "" {
		return "", false
	}
	return "." + t, true
}

func splitNetworkValue(value string) []string {
	parts := regexp.MustCompile(`[/:]`).Split(value, -1)
	out := []string{}
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func convertClashRuleToRouteRule(line string, requireOutbound bool) map[string]any {
	rawParts := strings.Split(line, ",")
	segments := []string{}
	for _, p := range rawParts {
		if p = strings.TrimSpace(p); p != "" {
			segments = append(segments, p)
		}
	}
	if len(segments) == 0 {
		return nil
	}
	ruleType := strings.ToUpper(segments[0])
	if ruleType == "MATCH" {
		return nil
	}
	minSegments := 2
	if requireOutbound {
		minSegments = 3
	}
	if len(segments) < minSegments {
		return nil
	}
	value := segments[1]
	rule := map[string]any{}
	if requireOutbound {
		rule["outbound"] = mapOutboundTag(segments[2])
	}
	switch ruleType {
	case "DOMAIN":
		rule["domain"] = []string{value}
	case "DOMAIN-SUFFIX":
		suffix, ok := normalizeDomainSuffix(value)
		if !ok {
			return nil
		}
		rule["domain_suffix"] = []string{suffix}
	case "DOMAIN-KEYWORD":
		rule["domain_keyword"] = []string{value}
	case "DOMAIN-REGEX":
		rule["domain_regex"] = []string{value}
	case "GEOSITE":
		rule["rule_set"] = []string{"geosite:" + strings.ToLower(value)}
	case "GEOIP":
		val := strings.ToLower(value)
		if val == "lan" || val == "private" {
			rule["ip_is_private"] = true
		} else {
			rule["rule_set"] = []string{"geoip:" + val}
		}
	case "IP-CIDR", "IP-CIDR6":
		rule["ip_cidr"] = []string{value}
	case "SRC-IP-CIDR":
		rule["source_ip_cidr"] = []string{value}
	case "SRC-PORT":
		port, err := strconv.Atoi(value)
		if err != nil || port < 0 || port > 65535 {
			return nil
		}
		rule["source_port"] = []int{port}
	case "DST-PORT":
		port, err := strconv.Atoi(value)
		if err != nil || port < 0 || port > 65535 {
			return nil
		}
		rule["port"] = []int{port}
	case "PORT-RANGE":
		if !strings.Contains(value, ":") {
			return nil
		}
		rule["port_range"] = []string{value}
	case "PROCESS-NAME":
		rule["process_name"] = []string{value}
	case "PROCESS-PATH":
		rule["process_path"] = []string{value}
	case "NETWORK":
		rule["network"] = splitNetworkValue(value)
	case "RULE-SET":
		rule["rule_set"] = []string{value}
	default:
		// 未知规则类型：路由模式下保留原始信息，规则集模式下跳过
		return rule
	}
	return rule
}

// convertClashRuleToHeadless mirrors rover-core's convert_clash_rule_to_headless,
// used by Tauri subscription::download_and_convert_rule_set. Unlike the route
// converter it keeps the bare domain suffix (no leading dot) and skips
// unknown rule types.
func convertClashRuleToHeadless(line string) map[string]any {
	rawParts := strings.Split(line, ",")
	segments := []string{}
	for _, p := range rawParts {
		if p = strings.TrimSpace(p); p != "" {
			segments = append(segments, p)
		}
	}
	if len(segments) == 0 {
		return nil
	}
	ruleType := strings.ToUpper(segments[0])
	if ruleType == "MATCH" || len(segments) < 2 {
		return nil
	}
	value := segments[1]
	rule := map[string]any{}
	switch ruleType {
	case "DOMAIN":
		rule["domain"] = []string{value}
	case "DOMAIN-SUFFIX":
		suffix := strings.TrimSpace(value)
		for strings.HasPrefix(suffix, "+.") || strings.HasPrefix(suffix, ".") {
			if strings.HasPrefix(suffix, "+.") {
				suffix = suffix[2:]
			} else {
				suffix = suffix[1:]
			}
		}
		if suffix == "" {
			return nil
		}
		rule["domain_suffix"] = []string{suffix}
	case "DOMAIN-KEYWORD":
		rule["domain_keyword"] = []string{value}
	case "DOMAIN-REGEX":
		rule["domain_regex"] = []string{value}
	case "GEOSITE":
		rule["rule_set"] = []string{"geosite:" + strings.ToLower(value)}
	case "GEOIP":
		val := strings.ToLower(value)
		if val == "lan" || val == "private" {
			rule["ip_is_private"] = true
		} else {
			rule["rule_set"] = []string{"geoip:" + val}
		}
	case "IP-CIDR", "IP-CIDR6":
		rule["ip_cidr"] = []string{value}
	case "SRC-IP-CIDR":
		rule["source_ip_cidr"] = []string{value}
	case "SRC-PORT":
		port, err := strconv.Atoi(value)
		if err != nil || port < 0 || port > 65535 {
			return nil
		}
		rule["source_port"] = []int{port}
	case "DST-PORT":
		port, err := strconv.Atoi(value)
		if err != nil || port < 0 || port > 65535 {
			return nil
		}
		rule["port"] = []int{port}
	case "PORT-RANGE":
		if !strings.Contains(value, ":") {
			return nil
		}
		rule["port_range"] = []string{value}
	case "PROCESS-NAME":
		rule["process_name"] = []string{value}
	case "PROCESS-PATH":
		rule["process_path"] = []string{value}
	case "NETWORK":
		out := []string{}
		for _, p := range strings.Split(value, "|") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		rule["network"] = out
	case "RULE-SET":
		rule["rule_set"] = []string{value}
	default:
		return nil
	}
	return rule
}

var mergeableRuleKeys = map[string]bool{
	"domain": true, "domain_suffix": true, "domain_keyword": true, "geosite": true, "geoip": true,
	"ip_cidr": true, "source_ip_cidr": true, "source_port": true, "port": true,
	"process_name": true, "process_path": true, "network": true, "rule_set": true,
}

func mergeRouteRules(rules []map[string]any) []map[string]any {
	if len(rules) <= 1 {
		return rules
	}
	simpleKey := func(rule map[string]any) string {
		keys := []string{}
		for k := range rule {
			if k != "outbound" {
				keys = append(keys, k)
			}
		}
		if len(keys) == 1 && mergeableRuleKeys[keys[0]] {
			return keys[0]
		}
		return ""
	}
	result := []map[string]any{}
	for _, rule := range rules {
		key := simpleKey(rule)
		if key == "" {
			result = append(result, rule)
			continue
		}
		if len(result) > 0 {
			last := result[len(result)-1]
			if simpleKey(last) == key && stringValue(last["outbound"]) == stringValue(rule["outbound"]) {
				merged := mergeUniqueValues(last[key], rule[key])
				last[key] = merged
				continue
			}
		}
		result = append(result, rule)
	}
	return result
}

// mergeUniqueValues 合并相邻同类型规则的数组值并去重（保留首次出现顺序）。
func mergeUniqueValues(a, b any) []any {
	seen := map[string]bool{}
	out := []any{}
	appendOne := func(v any) {
		if items, ok := v.([]any); ok {
			for _, item := range items {
				key := fmt.Sprintf("%T:%v", item, item)
				if !seen[key] {
					seen[key] = true
					out = append(out, item)
				}
			}
			return
		}
		if items, ok := v.([]string); ok {
			for _, item := range items {
				key := "s:" + item
				if !seen[key] {
					seen[key] = true
					out = append(out, item)
				}
			}
			return
		}
		if items, ok := v.([]int); ok {
			for _, item := range items {
				key := fmt.Sprintf("i:%d", item)
				if !seen[key] {
					seen[key] = true
					out = append(out, item)
				}
			}
			return
		}
		if v != nil {
			key := fmt.Sprintf("%T:%v", v, v)
			if !seen[key] {
				seen[key] = true
				out = append(out, v)
			}
		}
	}
	appendOne(a)
	appendOne(b)
	return out
}

func resolveClashFinalOutbound(config map[string]any) string {
	mode := strings.ToLower(stringValue(config["mode"]))
	if mode == "direct" {
		return "direct_out"
	}
	groups := sliceValue(config["proxy-groups"])
	if mode == "global" {
		if len(groups) > 0 {
			return mapOutboundTag(stringValue(mapValue(groups[0])["name"]))
		}
		if proxies := sliceValue(config["proxies"]); len(proxies) > 0 {
			return mapOutboundTag(stringValue(mapValue(proxies[0])["name"]))
		}
		return "direct_out"
	}
	for _, item := range stringSlice(config["rules"]) {
		parts := []string{}
		for _, p := range strings.Split(item, ",") {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) > 0 && strings.ToUpper(parts[0]) == "MATCH" {
			if len(parts) > 1 && parts[1] != "" {
				return mapOutboundTag(parts[1])
			}
			return "direct_out"
		}
	}
	if len(groups) > 0 {
		return mapOutboundTag(stringValue(mapValue(groups[0])["name"]))
	}
	return "direct_out"
}

// convertClashToSingbox 将 Clash 配置转换为只含 outbounds（以及可选的 route）的 sing-box 配置。
func convertClashToSingbox(config map[string]any, skipRules bool) map[string]any {
	outbounds := buildClashOutbounds(config)
	result := map[string]any{}
	if len(outbounds) > 0 {
		result["outbounds"] = outbounds
	} else {
		result["outbounds"] = []any{}
	}
	if skipRules {
		return result
	}
	rawRules := []map[string]any{}
	for _, item := range stringSlice(config["rules"]) {
		if rule := convertClashRuleToRouteRule(item, true); rule != nil {
			rawRules = append(rawRules, rule)
		}
	}
	rules := mergeRouteRules(rawRules)
	final := resolveClashFinalOutbound(config)
	route := map[string]any{"rule_set": []any{}}
	if len(rules) > 0 {
		route["rules"] = rules
	}
	if final != "" {
		route["final"] = final
	}
	result["route"] = route
	return result
}

// decodeYAMLMap 解析 YAML 或 JSON 文档为 map[string]any（键统一转成字符串）。
func decodeYAMLMap(content string) (map[string]any, error) {
	var raw any
	if err := yaml.Unmarshal([]byte(strings.TrimPrefix(content, "\ufeff")), &raw); err != nil {
		return nil, err
	}
	normalized, ok := normalizeYAML(raw).(map[string]any)
	if !ok {
		return nil, fmt.Errorf("配置根节点不是对象")
	}
	return normalized, nil
}

// ===== Clash 规则集 → sing-box 规则集 JSON =====

type ruleSetFormat int

const (
	ruleSetClassical ruleSetFormat = iota
	ruleSetDomain
	ruleSetIPCIDR
)

func isClassicalRuleLine(line string) bool {
	upper := strings.ToUpper(line)
	for _, prefix := range []string{"DOMAIN-SUFFIX,", "DOMAIN-KEYWORD,", "DOMAIN,", "DOMAIN-REGEX,", "IP-CIDR,", "IP-CIDR6,", "SRC-IP-CIDR,", "SRC-PORT,", "DST-PORT,", "PORT-RANGE,", "GEOIP,", "MATCH,", "PROCESS-NAME,"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

var ipv4Pattern = regexp.MustCompile(`^(\d+\.){3}\d+(/\d+)?$`)
var ipv6Pattern = regexp.MustCompile(`^[0-9a-fA-F:]+(/\d+)?$`)

func detectRuleSetFormat(lines []string) ruleSetFormat {
	classical, domain, ipcidr := 0, 0, 0
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if isClassicalRuleLine(t) {
			classical++
		} else if ipv4Pattern.MatchString(t) || ipv6Pattern.MatchString(t) {
			ipcidr++
		} else {
			domain++
		}
	}
	if classical >= domain && classical >= ipcidr {
		return ruleSetClassical
	}
	if domain >= ipcidr {
		return ruleSetDomain
	}
	return ruleSetIPCIDR
}

func compactRuleSetRules(rules []map[string]any) []map[string]any {
	keys := []string{"domain_suffix", "domain_keyword", "domain", "domain_regex", "ip_cidr", "source_ip_cidr", "port", "port_range", "source_port", "source_port_range", "process_name"}
	result := []map[string]any{}
	for _, key := range keys {
		items := []any{}
		seen := map[string]bool{}
		for _, rule := range rules {
			if stringValue(rule["type"]) == "logical" {
				continue
			}
			value, ok := rule[key]
			if !ok {
				continue
			}
			for _, item := range sliceValue(value) {
				keyStr := stringValue(item)
				if !seen[keyStr] {
					seen[keyStr] = true
					items = append(items, item)
				}
			}
		}
		if len(items) > 0 {
			result = append(result, map[string]any{key: items})
		}
	}
	return result
}

// clashRuleSetToSingbox 智能识别 Clash 规则集格式并转换为 sing-box 规则集 JSON。
func clashRuleSetToSingbox(content string) map[string]any {
	doc, err := decodeYAMLMap(content)
	if err != nil {
		return nil
	}
	values, ok := doc["payload"].([]any)
	if !ok {
		return nil
	}
	lines := make([]string, 0, len(values))
	for _, value := range values {
		if text, ok := value.(string); ok {
			lines = append(lines, text)
		}
	}
	switch detectRuleSetFormat(lines) {
	case ruleSetDomain:
		suffixes := []string{}
		domains := []string{}
		for _, line := range lines {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "+.") {
				if d := t[2:]; d != "" {
					suffixes = append(suffixes, d)
				}
			} else if strings.HasPrefix(t, ".") {
				if d := t[1:]; d != "" {
					suffixes = append(suffixes, d)
				}
			} else if strings.Contains(t, ".") && !ipv4Pattern.MatchString(t) && !ipv6Pattern.MatchString(t) {
				domains = append(domains, t)
			}
		}
		rules := []map[string]any{}
		if len(suffixes) > 0 {
			sort.Strings(suffixes)
			rules = append(rules, map[string]any{"domain_suffix": uniqueStrings(suffixes)})
		}
		if len(domains) > 0 {
			sort.Strings(domains)
			rules = append(rules, map[string]any{"domain": uniqueStrings(domains)})
		}
		return map[string]any{"version": 3, "rules": compactRuleSetRules(rules)}
	case ruleSetIPCIDR:
		cidrs := []string{}
		for _, line := range lines {
			cidrs = append(cidrs, strings.TrimSpace(line))
		}
		sort.Strings(cidrs)
		cidrs = uniqueStrings(cidrs)
		rules := []map[string]any{}
		if len(cidrs) > 0 {
			rules = append(rules, map[string]any{"ip_cidr": cidrs})
		}
		return map[string]any{"version": 3, "rules": compactRuleSetRules(rules)}
	default:
		rules := []map[string]any{}
		for _, line := range lines {
			if rule := convertClashRuleToHeadless(strings.TrimSpace(line)); rule != nil {
				rules = append(rules, rule)
			}
		}
		return map[string]any{"version": 3, "rules": compactRuleSetRules(rules)}
	}
}

func uniqueStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
