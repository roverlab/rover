package rover

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/store"
)

func appDataPath(db *store.Store, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(filepath.Dir(db.Path()), filepath.FromSlash(path))
}

func clashAPIURL(settings map[string]string) string {
	value := strings.TrimRight(strings.TrimSpace(settingsOr(settings, "api-url", "127.0.0.1:9090")), "/")
	if !strings.Contains(value, "://") {
		return "http://" + value
	}
	return value
}

func normalizedAPIEndpoint(raw string) string {
	value := strings.TrimRight(strings.TrimSpace(raw), "/")
	if !strings.Contains(value, "://") {
		value = "http://" + value
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" {
		return "http://127.0.0.1:9090"
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "http://127.0.0.1:9090"
	}
	return u.String()
}

func settingPort(settings map[string]string, key string, fallback int) int {
	p := portNumber(settings[key])
	if p < 1 || p > 65535 {
		return fallback
	}
	return p
}

func stripAPIURLScheme(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "http://") {
		return value[len("http://"):]
	}
	if strings.HasPrefix(value, "https://") {
		return value[len("https://"):]
	}
	return value
}

func groupNamesFromSettings(settings map[string]string) []string {
	names := []string{}
	groups, err := parseKernelGroups(settingsOr(settings, "global-group-rules", defaultGroupRules))
	if err != nil {
		return names
	}
	for _, group := range groups {
		names = append(names, group.name)
	}
	return names
}

func isValidOutboundSource(tag string, groupNames []string) bool {
	if tag == "" {
		return false
	}
	if tag == store.FinalSelector || tag == store.FinalDirect || tag == store.FinalBlock {
		return true
	}
	return slicesContains(groupNames, tag)
}

func slicesContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func cloneAnyMap(source map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range source {
		out[key] = value
	}
	return out
}

func settingsLinesJSONArray(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var values []string
	if json.Unmarshal([]byte(raw), &values) != nil {
		return out
	}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func generateKernelConfig(state *appState) (map[string]any, error) {
	// Store instances are GUI-owned; copy a consistent view before reading subscription files.
	mu.Lock()
	db := state.db
	settings := db.AllSettings()
	mode := strings.ToLower(strings.TrimSpace(settings["dashboard-mode"]))
	if mode == "" {
		mode = "rule"
	}
	profiles, providers := db.Records("profiles"), db.ProviderRecords()
	dnsServers := db.Records("dnsServers")
	policies := []store.Policy{}
	dnsPolicies := []map[string]any{}
	if mode == "rule" {
		policies = db.Snapshot().Policies
		dnsPolicies = db.Records("dnsPolicies")
	}
	mu.Unlock()

	outbounds, _, err := aggregateKernelNodes(db, profiles, settings)
	if err != nil {
		return nil, err
	}

	config := map[string]any{}
	config["log"] = map[string]any{
		"level":     settingsOr(settings, "log-level", "warn"),
		"disabled":  false,
		"timestamp": true,
	}

	listen := "127.0.0.1"
	if settings["allow-lan"] == "true" {
		listen = "0.0.0.0"
	}
	mixed := func(tag string, port int) map[string]any {
		return map[string]any{"type": "mixed", "tag": tag, "listen": listen, "listen_port": port}
	}
	dnsProxy := settings["dns-server-enabled"] != "false"
	inbounds := []any{mixed("proxy_in", settingPort(settings, "mixed-port", 7890))}
	if dnsProxy {
		inbounds = append(inbounds, mixed("dns_proxy_in", settingPort(settings, "dns-proxy-port", 17890)))
	}
	ipv6 := settings["ipv6"] == "true"
	tun := settings["dashboard-tun-mode"] == "true"
	if tun {
		addresses := []any{"172.19.0.1/30", "fdfe:dcba:9876::1/126"}
		if !ipv6 {
			addresses = []any{"172.19.0.1/30"}
		}
		excludes := []string{"192.168.0.0/16", "fc00::/7"}
		seenExclude := map[string]bool{}
		for _, line := range excludes {
			seenExclude[line] = true
		}
		for _, line := range settingsLinesJSONArray(settings["tun-exclude-address"]) {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || seenExclude[line] {
				continue
			}
			seenExclude[line] = true
			excludes = append(excludes, line)
		}
		inbounds = append(inbounds, map[string]any{"type": "tun", "tag": "tun_in", "mtu": 1600, "stack": "mixed", "address": addresses, "route_exclude_address": excludes, "auto_route": true, "strict_route": true})
	}
	config["inbounds"] = inbounds

	apiURL := settings["api-url"]
	if apiURL == "" {
		apiURL = "127.0.0.1:9090"
	}
	config["experimental"] = map[string]any{
		"clash_api": map[string]any{
			"external_controller": stripAPIURLScheme(apiURL),
			"secret":              settings["api-secret"],
		},
	}

	groupNames := groupNamesFromSettings(settings)
	dns := map[string]any{}
	enabledServers := []map[string]any{}
	for _, server := range dnsServers {
		if server["enabled"] != false {
			enabledServers = append(enabledServers, server)
		}
	}
	if len(enabledServers) > 0 {
		built := make([]any, 0, len(enabledServers))
		for _, server := range enabledServers {
			obj := buildDNSServer(server, settings, groupNames)
			if obj != nil {
				built = append(built, obj)
			}
		}
		dns["servers"] = built
		enabledPolicies := []map[string]any{}
		for _, policy := range dnsPolicies {
			if truthy(policy["enabled"]) {
				enabledPolicies = append(enabledPolicies, policy)
			}
		}
		if len(enabledPolicies) > 0 {
			sort.SliceStable(enabledPolicies, func(i, j int) bool {
				return portNumber(enabledPolicies[i]["order"]) < portNumber(enabledPolicies[j]["order"])
			})
			rules := make([]any, 0, len(enabledPolicies))
			for _, policy := range enabledPolicies {
				rules = append(rules, dnsPolicyRule(policy))
			}
			dns["rules"] = rules
		}
	}
	if !ipv6 {
		dns["strategy"] = "ipv4_only"
		if servers := sliceValue(dns["servers"]); len(servers) > 0 {
			for _, item := range servers {
				if server := mapValue(item); server != nil && server["type"] == "fakeip" {
					delete(server, "inet6_range")
				}
			}
		}
	}

	// Policies -> route rules (Tauri src/services/policy.ts + config-generation.ts)
	route := map[string]any{}
	ruleList := []map[string]any{}
	for _, policy := range policies {
		if !policy.Enabled {
			continue
		}
		ruleList = append(ruleList, policyToRouteRule(policy))
	}
	validTags := map[string]bool{store.FinalSelector: true, store.FinalDirect: true, store.FinalBlock: true}
	for _, outbound := range outbounds {
		if tag := stringValue(outbound["tag"]); tag != "" {
			validTags[tag] = true
		}
	}
	for _, rule := range ruleList {
		normalizeRuleOutbound(rule, validTags)
	}
	ruleValues := make([]any, 0, len(ruleList))
	for _, rule := range ruleList {
		ruleValues = append(ruleValues, rule)
	}
	route["rules"] = ruleValues
	savedFinal := settings["policy-final-outbound"]
	if savedFinal == "" {
		savedFinal = store.FinalSelector
	}
	if !isValidOutboundSource(savedFinal, groupNames) {
		savedFinal = store.FinalSelector
	}
	route["final"] = savedFinal
	normalizeRuleOutboundsDeep(route["rules"], validTags)
	for _, item := range sliceValue(dns["servers"]) {
		if server := mapValue(item); server != nil {
			if detour := stringValue(server["detour"]); detour != "" && !validTags[detour] {
				server["detour"] = store.FinalSelector
			}
		}
	}

	// Dashboard mode + defaults (applyDashboardModeAsync)
	existingTags := map[string]bool{}
	for _, outbound := range outbounds {
		if tag := stringValue(outbound["tag"]); tag != "" {
			existingTags[tag] = true
		}
	}
	finalValid := isValidOutboundSource(savedFinal, groupNames) &&
		(savedFinal == store.FinalDirect || savedFinal == store.FinalBlock || savedFinal == store.FinalSelector || existingTags[savedFinal])
	finalRouteOutbound := store.FinalSelector
	if finalValid {
		finalRouteOutbound = savedFinal
	}
	finalDNSServer := "dns_direct_out"
	if mode == "rule" {
		if unmatched := settings["dns-unmatched-server"]; unmatched != "" {
			finalDNSServer = unmatched
		}
		domainResolver := finalDNSServer
		if resolve := settings["dns-resolve-server"]; resolve != "" {
			domainResolver = resolve
		}
		route["final"] = finalRouteOutbound
		route["default_domain_resolver"] = domainResolver
		dns["final"] = finalDNSServer
	} else {
		route["rules"] = []any{}
		route["rule_set"] = []any{}
		dns["rules"] = []any{}
		if mode == "direct" {
			finalRouteOutbound = store.FinalDirect
			finalDNSServer = "dns_direct_out"
		} else if mode == "global" {
			finalRouteOutbound = store.FinalSelector
			finalDNSServer = "dns_selector_out"
		}
		route["final"] = finalRouteOutbound
		route["default_domain_resolver"] = finalDNSServer
		dns["final"] = finalDNSServer
	}
	route["auto_detect_interface"] = true

	// Default DNS servers are appended after configured servers. They are
	// added before hosts-override and the chain proxy so both the hosts
	// server and the chain rewrite of selector_out apply like Tauri.
	if current, ok := dns["servers"].([]any); ok {
		dns["servers"] = append(current,
			map[string]any{"tag": "dns_direct_out", "type": "local"},
			map[string]any{"tag": "dns_selector_out", "type": "tls", "server": "8.8.8.8", "detour": store.FinalSelector},
		)
	} else {
		dns["servers"] = []any{
			map[string]any{"tag": "dns_direct_out", "type": "local"},
			map[string]any{"tag": "dns_selector_out", "type": "tls", "server": "8.8.8.8", "detour": store.FinalSelector},
		}
	}

	// hosts-override (addSystemRouteRules)
	hostsLines := []string{}
	if raw := settings["hosts-override"]; strings.TrimSpace(raw) != "" {
		var arr []string
		if json.Unmarshal([]byte(raw), &arr) == nil {
			hostsLines = arr
		}
	}
	if len(hostsLines) > 0 {
		server, hostRules := hostsOverrideToDNSConfig(hostsLines)
		servers := sliceValue(dns["servers"])
		if server != nil {
			filteredServers := make([]any, 0, len(servers)+1)
			filteredServers = append(filteredServers, server)
			for _, item := range servers {
				if s := mapValue(item); s != nil && s["tag"] == "dns_hosts" {
					continue
				}
				filteredServers = append(filteredServers, item)
			}
			dns["servers"] = filteredServers
		}
		if len(hostRules) > 0 {
			existing := sliceValue(dns["rules"])
			dns["rules"] = append(hostRules, existing...)
		}
	}

	// System route rules (addSystemRouteRules)
	appendRules := []any{
		map[string]any{"protocol": "dns", "action": "hijack-dns"},
		map[string]any{"inbound": "proxy_in", "action": "sniff"},
	}
	if tun {
		appendRules = append([]any{map[string]any{"inbound": "tun_in", "action": "sniff"}}, appendRules...)
	}
	if dnsProxy {
		appendRules = append(appendRules, map[string]any{"inbound": "dns_proxy_in", "outbound": store.FinalSelector})
	}
	existingRules := sliceValue(route["rules"])
	route["rules"] = append(appendRules, existingRules...)

	// appendExtraOutbounds + applyChainProxy
	filtered := make([]map[string]any, 0, len(outbounds))
	for _, outbound := range outbounds {
		tag := stringValue(outbound["tag"])
		if tag == store.FinalSelector || tag == store.FinalDirect || tag == store.FinalBlock || tag == "chain_front_out" || tag == "chain_back_out" {
			continue
		}
		kind := strings.ToLower(stringValue(outbound["type"]))
		if kind != "selector" && kind != "urltest" && kind != "block" && kind != "direct" {
			if detour := stringValue(outbound["detour"]); detour == "chain_front_out" || detour == "chain_back_out" {
				delete(outbound, "detour")
			}
			resolver := settings["dns-proxy-server"]
			if resolver == "" {
				resolver = "dns_direct_out"
			}
			outbound["domain_resolver"] = resolver
		}
		filtered = append(filtered, outbound)
	}
	selectorMembers := []string{}
	for _, outbound := range filtered {
		kind := strings.ToLower(stringValue(outbound["type"]))
		tag := stringValue(outbound["tag"])
		if (kind == "selector" || kind == "urltest") && len(sliceValue(outbound["outbounds"])) > 0 && tag != "🌍 全球手动" {
			selectorMembers = append(selectorMembers, tag)
		}
	}
	if len(selectorMembers) == 0 {
		for _, outbound := range filtered {
			if tag := stringValue(outbound["tag"]); tag != "" {
				selectorMembers = append(selectorMembers, tag)
			}
		}
	}
	if len(selectorMembers) == 0 {
		selectorMembers = []string{store.FinalDirect}
	}
	selector := map[string]any{"type": "selector", "tag": store.FinalSelector, "outbounds": selectorMembers, "default": selectorMembers[0]}
	allOutbounds := make([]any, 0, len(filtered)+3)
	for _, outbound := range filtered {
		allOutbounds = append(allOutbounds, outbound)
	}
	allOutbounds = append(allOutbounds,
		selector,
		map[string]any{"type": "direct", "tag": store.FinalDirect},
		map[string]any{"type": "block", "tag": store.FinalBlock},
	)

	// Restore saved selector choices.
	selections := parseProxySelections(settings["proxy-selections"])
	for _, item := range allOutbounds {
		outbound := mapValue(item)
		if outbound == nil || outbound["type"] != "selector" {
			continue
		}
		tag := stringValue(outbound["tag"])
		saved := selections[tag]
		if saved != "" && slicesContains(stringSlice(outbound["outbounds"]), saved) {
			outbound["default"] = saved
		}
	}

	// Chain proxy (types/chain-proxy.ts + applyChainProxy)
	front, back := chainHops(settings["chain-proxy"])
	chainOutbounds := []any{}
	if front != nil {
		chainOutbounds = append(chainOutbounds, front)
	}
	if back != nil {
		chainOutbounds = append(chainOutbounds, back)
	}
	if len(chainOutbounds) > 0 {
		if front != nil {
			excludeTypes := map[string]bool{"selector": true, "urltest": true, "direct": true, "block": true, "dns": true}
			excludeTags := map[string]bool{"chain_front_out": true, "chain_back_out": true, "selector_out": true, "direct_out": true, "block_out": true}
			for _, item := range allOutbounds {
				outbound := mapValue(item)
				if outbound == nil {
					continue
				}
				kind := strings.ToLower(stringValue(outbound["type"]))
				tag := stringValue(outbound["tag"])
				if excludeTypes[kind] || excludeTags[tag] {
					continue
				}
				outbound["detour"] = "chain_front_out"
			}
		}
		allOutbounds = append(chainOutbounds, allOutbounds...)
		if back != nil {
			if route["final"] == store.FinalSelector {
				route["final"] = "chain_back_out"
			}
			for _, item := range sliceValue(route["rules"]) {
				rule := mapValue(item)
				if rule != nil && rule["outbound"] == store.FinalSelector {
					rule["outbound"] = "chain_back_out"
				}
			}
			for _, item := range sliceValue(dns["servers"]) {
				server := mapValue(item)
				if server != nil && server["detour"] == store.FinalSelector {
					server["detour"] = "chain_back_out"
				}
			}
		}
	}
	config["outbounds"] = allOutbounds
	config["dns"] = dns

	// Rule-set definitions only belong to rule mode. Global/direct mode routes
	// everything to a single final outbound, so it stays independent of policies.
	route["rule_set"] = collectRuleSets([]any{route["rules"], dns["rules"]}, providers)
	config["route"] = route
	return config, nil
}

func buildDNSServer(record map[string]any, settings map[string]string, groupNames []string) map[string]any {
	id := stringValue(record["id"])
	kind := stringValue(record["type"])
	groupSet := groupNames
	resolveDetour := func(raw string) string {
		if raw == "" {
			return ""
		}
		if isValidOutboundSource(raw, groupSet) {
			return raw
		}
		return store.FinalSelector
	}
	if kind == "" && stringValue(record["address"]) != "" {
		kind = "udp"
		record = cloneAnyMap(record)
		record["server"] = record["address"]
	}
	if id == "" || kind == "" {
		return nil
	}
	if kind == "raw" {
		if raw := mapValue(record["raw_data"]); raw != nil {
			server := cloneAnyMap(raw)
			server["tag"] = id
			return server
		}
	}
	if kind == "rover" {
		headers := map[string]any{}
		if v := stringValue(record["upstreams"]); v != "" {
			headers["X-Upstreams"] = v
		}
		if truthy(record["use_proxy"]) {
			headers["X-Proxy"] = "socks5"
			headers["X-Proxy-Addr"] = fmt.Sprintf("127.0.0.1:%d", settingPort(settings, "dns-proxy-port", 17890))
		}
		if v := stringValue(record["bootstrap_addrs"]); v != "" {
			headers["X-Bootstrap-Addrs"] = v
		}
		if v := stringValue(record["fallback_addrs"]); v != "" {
			headers["X-Fallback-Addrs"] = v
		}
		server := map[string]any{
			"type": "https", "tag": id, "server": "127.0.0.1",
			"server_port": settingPort(settings, "dns-server-port", 5353),
			"path":        "/dns-query",
			"headers":     headers,
			"tls":         map[string]any{"enabled": true, "insecure": true},
		}
		if detour := resolveDetour(stringValue(record["detour"])); detour != "" {
			server["detour"] = detour
		}
		return server
	}
	server := map[string]any{"type": kind, "tag": id}
	if value := stringValue(record["server"]); value != "" {
		server["server"] = value
	}
	if value, ok := record["server_port"]; ok && value != nil {
		server["server_port"] = value
	}
	if value := stringValue(record["path"]); value != "" {
		server["path"] = value
	}
	if detour := resolveDetour(stringValue(record["detour"])); detour != "" {
		server["detour"] = detour
	}
	if value, ok := record["prefer_go"]; ok && value != nil {
		server["prefer_go"] = value
	}
	if value := stringValue(record["domain_resolver"]); value != "" {
		server["domain_resolver"] = value
	}
	return server
}

func isRuleSetOnlyRule(rule map[string]any) bool {
	if rule == nil {
		return false
	}
	if rule["type"] == "logical" {
		return false
	}
	hasRuleSet := len(stringSlice(rule["rule_set"])) > 0 || (rule["rule_set"] != nil && stringValue(rule["rule_set"]) != "")
	keys := 0
	for key := range rule {
		if key != "rule_set" {
			keys++
		}
	}
	return keys == 0 && hasRuleSet
}

func extractRuleSetFromRule(rule map[string]any) []string {
	if rule == nil {
		return nil
	}
	refs := stringSlice(rule["rule_set"])
	if rule["type"] == "logical" {
		for _, sub := range sliceValue(rule["rules"]) {
			refs = append(refs, extractRuleSetFromRule(mapValue(sub))...)
		}
	}
	return refs
}

func dnsPolicyRuleSets(policy map[string]any) []string {
	if values := stringSlice(policy["ruleSet"]); len(values) > 0 {
		return values
	}
	if logical := mapValue(policy["logical_rule"]); logical != nil {
		refs := []string{}
		for _, ref := range extractRuleSetFromRule(logical) {
			if strings.TrimSpace(ref) != "" {
				refs = append(refs, ref)
			}
		}
		if len(refs) > 0 {
			return refs
		}
	}
	var buildIn any
	if value, ok := policy["ruleSetBuildIn"]; ok && value != nil {
		buildIn = value
	} else {
		buildIn = policy["rule_set_build_in"]
	}
	refs := append([]string{}, stringSlice(buildIn)...)
	refs = append(refs, stringSlice(policy["ruleSetAcl"])...)
	return refs
}

func dnsPolicyRule(policy map[string]any) map[string]any {
	policyType := stringValue(policy["type"])
	if policyType == "raw" {
		if raw := mapValue(policy["raw_data"]); raw != nil {
			rule := map[string]any{}
			for key, value := range raw {
				if key != "name" {
					rule[key] = value
				}
			}
			server := stringValue(policy["server"])
			if server == "" {
				server = "local"
			}
			rule["server"] = server
			return rule
		}
	}
	ruleSets := dnsPolicyRuleSets(policy)
	logical := mapValue(policy["logical_rule"])
	if logical == nil {
		logical = map[string]any{}
	}
	logicalRules := sliceValue(logical["rules"])
	hasRuleSet := len(ruleSets) > 0
	hasLogical := len(logicalRules) > 0
	server := stringValue(policy["server"])
	if hasRuleSet && !hasLogical {
		return map[string]any{"rule_set": ruleSets, "server": server}
	}
	if !hasRuleSet && hasLogical {
		if len(logicalRules) == 1 {
			if first := mapValue(logicalRules[0]); first != nil && first["type"] != "logical" {
				rule := cloneAnyMap(first)
				rule["server"] = server
				return rule
			}
		}
		rule := map[string]any{"type": "logical", "rules": logicalRules, "server": server}
		if mode, ok := logical["mode"]; ok && mode != nil {
			rule["mode"] = mode
		} else {
			rule["mode"] = "or"
		}
		if truthy(logical["invert"]) {
			rule["invert"] = logical["invert"]
		}
		return rule
	}
	if hasRuleSet && hasLogical {
		filtered := []any{}
		for _, sub := range logicalRules {
			if m := mapValue(sub); m != nil && isRuleSetOnlyRule(m) {
				continue
			}
			filtered = append(filtered, sub)
		}
		if len(filtered) == 0 {
			return map[string]any{"rule_set": ruleSets, "server": server}
		}
		logicalPart := map[string]any{"type": "logical", "rules": filtered}
		if mode, ok := logical["mode"]; ok && mode != nil {
			logicalPart["mode"] = mode
		} else {
			logicalPart["mode"] = "and"
		}
		if truthy(logical["invert"]) {
			logicalPart["invert"] = logical["invert"]
		}
		return map[string]any{"rule_set": ruleSets, "type": "logical", "mode": "and", "rules": []any{logicalPart}, "server": server}
	}
	return map[string]any{"server": server}
}

func policyRuleSets(policy store.Policy) []string {
	filtered := []string{}
	for _, value := range policy.RuleSet {
		if value = strings.TrimSpace(value); value != "" {
			filtered = append(filtered, value)
		}
	}
	if len(filtered) > 0 {
		return policy.RuleSet
	}
	if len(policy.LogicalRule) > 0 {
		var logical map[string]any
		if json.Unmarshal(policy.LogicalRule, &logical) == nil {
			refs := []string{}
			for _, ref := range extractRuleSetFromRule(logical) {
				if strings.TrimSpace(ref) != "" {
					refs = append(refs, ref)
				}
			}
			if len(refs) > 0 {
				return refs
			}
		}
	}
	buildIn := policy.RuleSetBuildIn
	if len(buildIn) == 0 {
		buildIn = policy.RuleSetBuildIn2
	}
	refs := append([]string{}, buildIn...)
	refs = append(refs, policy.RuleSetAcl...)
	return refs
}

func policyToRouteRule(policy store.Policy) map[string]any {
	if policy.Type == "raw" && len(policy.RawData) > 0 {
		var raw map[string]any
		if json.Unmarshal(policy.RawData, &raw) == nil {
			if _, hasAction := raw["action"]; hasAction {
				return raw
			}
			outbound := store.FinalSelector
			if value, ok := raw["outbound"]; ok && value != nil {
				outbound = stringValue(value)
			}
			rule := cloneAnyMap(raw)
			rule["outbound"] = outbound
			return rule
		}
	}
	ruleSets := policyRuleSets(policy)
	var logical map[string]any
	if len(policy.LogicalRule) > 0 {
		_ = json.Unmarshal(policy.LogicalRule, &logical)
	}
	if logical == nil {
		logical = map[string]any{}
	}
	logicalRules := sliceValue(logical["rules"])
	hasRuleSet := len(ruleSets) > 0
	hasLogical := len(logicalRules) > 0
	outbound := policy.Outbound
	if hasRuleSet && !hasLogical {
		return map[string]any{"rule_set": ruleSets, "outbound": outbound}
	}
	if !hasRuleSet && hasLogical {
		if len(logicalRules) == 1 {
			if first := mapValue(logicalRules[0]); first != nil && first["type"] != "logical" {
				rule := cloneAnyMap(first)
				rule["outbound"] = outbound
				return rule
			}
		}
		rule := map[string]any{"type": "logical", "rules": logicalRules, "outbound": outbound}
		if mode, ok := logical["mode"]; ok && mode != nil {
			rule["mode"] = mode
		} else {
			rule["mode"] = "or"
		}
		if truthy(logical["invert"]) {
			rule["invert"] = logical["invert"]
		}
		return rule
	}
	if hasRuleSet && hasLogical {
		filtered := []any{}
		for _, sub := range logicalRules {
			if m := mapValue(sub); m != nil && isRuleSetOnlyRule(m) {
				continue
			}
			filtered = append(filtered, sub)
		}
		if len(filtered) == 0 {
			return map[string]any{"rule_set": ruleSets, "outbound": outbound}
		}
		logicalPart := map[string]any{"type": "logical", "rules": filtered}
		if mode, ok := logical["mode"]; ok && mode != nil {
			logicalPart["mode"] = mode
		} else {
			logicalPart["mode"] = "and"
		}
		if truthy(logical["invert"]) {
			logicalPart["invert"] = logical["invert"]
		}
		return map[string]any{"rule_set": ruleSets, "type": "logical", "mode": "and", "rules": []any{logicalPart}, "outbound": outbound}
	}
	return map[string]any{"outbound": outbound}
}

func normalizeRuleOutbound(rule map[string]any, valid map[string]bool) {
	if rule == nil {
		return
	}
	if outbound, ok := rule["outbound"].(string); ok && outbound != "" && !valid[outbound] {
		rule["outbound"] = store.FinalSelector
	}
	for _, sub := range sliceValue(rule["rules"]) {
		normalizeRuleOutbound(mapValue(sub), valid)
	}
}

func normalizeRuleOutboundsDeep(value any, valid map[string]bool) {
	for _, item := range sliceValue(value) {
		normalizeRuleOutbound(mapValue(item), valid)
	}
}

func chainHops(raw string) (map[string]any, map[string]any) {
	var entries map[string]map[string]any
	_ = json.Unmarshal([]byte(raw), &entries)
	hop := func(name string, defaultPort int) map[string]any {
		source := entries[name]
		host := strings.TrimSpace(stringValue(source["server"]))
		if source["enabled"] != true || host == "" {
			return nil
		}
		port := portNumber(source["server_port"])
		if port < 1 || port > 65535 {
			port = defaultPort
		}
		out := map[string]any{"type": "socks", "tag": "chain_" + name + "_out", "server": host, "server_port": port, "version": "5", "domain_resolver": "dns_direct_out"}
		if username := strings.TrimSpace(stringValue(source["username"])); username != "" {
			out["username"] = username
		}
		if password := stringValue(source["password"]); password != "" {
			out["password"] = password
		}
		if iface := strings.TrimSpace(stringValue(source["bind_interface"])); iface != "" {
			out["bind_interface"] = iface
		}
		if name == "back" {
			out["detour"] = store.FinalSelector
		}
		return out
	}
	return hop("front", 1080), hop("back", 1081)
}

func collectRuleSets(sources []any, providers []map[string]any) []any {
	providerPath := map[string]string{}
	for _, provider := range providers {
		if id := stringValue(provider["id"]); id != "" {
			if path := stringValue(provider["path"]); path != "" {
				providerPath[id] = path
			}
		}
	}
	refs := []string{}
	seen := map[string]bool{}
	var visit func(any)
	visit = func(value any) {
		if mapValue(value) != nil {
			rule := mapValue(value)
			var tags []string
			switch raw := rule["rule_set"].(type) {
			case string:
				if trimmed := strings.TrimSpace(raw); trimmed != "" {
					tags = []string{trimmed}
				}
			default:
				tags = stringSlice(raw)
			}
			for _, tag := range tags {
				tag = strings.TrimSpace(tag)
				if tag != "" && !seen[tag] {
					seen[tag] = true
					refs = append(refs, tag)
				}
			}
			if rule["type"] == "logical" {
				for _, sub := range sliceValue(rule["rules"]) {
					visit(sub)
				}
			}
			return
		}
		if s, ok := value.(string); ok {
			tag := strings.TrimSpace(s)
			if tag != "" && !seen[tag] {
				seen[tag] = true
				refs = append(refs, tag)
			}
		}
	}
	for _, source := range sources {
		for _, rule := range sliceValue(source) {
			visit(rule)
		}
	}
	sets := make([]any, 0, len(refs))
	for _, tag := range refs {
		if index := strings.Index(tag, ":"); index >= 0 {
			kind := tag[:index]
			name := tag[index+1:]
			if kind == "geoip" || kind == "geosite" {
				name = strings.ToLower(name)
			}
			sets = append(sets, map[string]any{"tag": tag, "type": "local", "format": "binary", "path": fmt.Sprintf("rulesets/%s/%s.srs", kind, name)})
			continue
		}
		if path := providerPath[tag]; path != "" {
			format := "source"
			if strings.HasSuffix(path, ".srs") {
				format = "binary"
			}
			sets = append(sets, map[string]any{"tag": tag, "type": "local", "format": format, "path": path})
		}
	}
	return sets
}

func hostsOverrideToDNSConfig(lines []string) (map[string]any, []any) {
	type wildcardEntry struct {
		ipv4, ipv6 string
	}
	single := map[string]any{}
	wildcards := []string{}
	wildcardMap := map[string]*wildcardEntry{}
	seenSuffix := map[string]bool{}
	rules := []any{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		ip := parts[0]
		for _, hostname := range parts[1:] {
			if hostname == "" || strings.HasPrefix(hostname, "#") {
				continue
			}
			if strings.HasPrefix(hostname, "*.") {
				suffix := hostname[1:]
				if !strings.HasPrefix(suffix, ".") {
					suffix = "." + suffix
				}
				if !seenSuffix[suffix] {
					seenSuffix[suffix] = true
					wildcards = append(wildcards, suffix)
					wildcardMap[suffix] = &wildcardEntry{}
				}
				if strings.Contains(ip, ":") {
					wildcardMap[suffix].ipv6 = ip
				} else {
					wildcardMap[suffix].ipv4 = ip
				}
			} else {
				single[hostname] = ip
			}
		}
	}
	var server map[string]any
	if len(single) > 0 {
		server = map[string]any{"type": "hosts", "tag": "dns_hosts", "predefined": single}
		rules = append(rules, map[string]any{"ip_accept_any": true, "server": "dns_hosts"})
	}
	type wildcardGroup struct {
		key    string
		ipv4   string
		ipv6   string
		suffix []string
	}
	groups := []wildcardGroup{}
	index := map[string]int{}
	for _, suffix := range wildcards {
		entry := wildcardMap[suffix]
		key := entry.ipv4 + "|" + entry.ipv6
		if at, ok := index[key]; ok {
			groups[at].suffix = append(groups[at].suffix, suffix)
		} else {
			index[key] = len(groups)
			groups = append(groups, wildcardGroup{key: key, ipv4: entry.ipv4, ipv6: entry.ipv6, suffix: []string{suffix}})
		}
	}
	for _, group := range groups {
		answers := []string{}
		queryTypes := []string{}
		if group.ipv4 != "" {
			queryTypes = append(queryTypes, "A")
		}
		if group.ipv6 != "" {
			queryTypes = append(queryTypes, "AAAA")
		}
		for _, suffix := range group.suffix {
			wildcardDomain := "*" + suffix
			if group.ipv4 != "" {
				answers = append(answers, wildcardDomain+". IN A "+group.ipv4)
			}
			if group.ipv6 != "" {
				answers = append(answers, wildcardDomain+". IN AAAA "+group.ipv6)
			}
		}
		if len(answers) > 0 {
			rules = append(rules, map[string]any{
				"query_type":    queryTypes,
				"domain_suffix": group.suffix,
				"action":        "predefined",
				"rcode":         "NOERROR",
				"answer":        answers,
			})
		}
	}
	return server, rules
}

// settingsLines keeps the old helper for callers that store newline lists.
func settingsLines(raw string) []string {
	out := []string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

func uniqueStringsInPlace(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}
