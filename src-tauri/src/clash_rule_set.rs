//! Clash 规则集 → sing-box 规则集 JSON 转换
//! 移植自 electron/clash-rule-set.ts + src/services/singbox.ts convertClashRuleToRouteRule

use serde_yaml::Value as YamlValue;
use serde_json::{json, Map, Value};
use regex::Regex;

#[derive(Clone, Copy, PartialEq)]
enum RuleFormat {
    Classical,
    Domain,
    Ipcidr,
}

fn is_classical_rule(line: &str) -> bool {
    let upper = line.to_uppercase();
    ["DOMAIN-SUFFIX,", "DOMAIN-KEYWORD,", "DOMAIN,", "DOMAIN-REGEX,", "IP-CIDR,", "IP-CIDR6,",
     "SRC-IP-CIDR,", "SRC-PORT,", "DST-PORT,", "PORT-RANGE,", "GEOIP,", "MATCH,", "PROCESS-NAME,"]
        .iter().any(|p| upper.starts_with(p))
}

fn detect_rule_format(lines: &[String]) -> RuleFormat {
    let ipv4_re = Regex::new(r"^(\d+\.){3}\d+(/\d+)?$").unwrap();
    let ipv6_re = Regex::new(r"^[0-9a-fA-F:]+(/\d+)?$").unwrap();
    let (mut classical, mut domain, mut ipcidr) = (0usize, 0usize, 0usize);
    for line in lines {
        let t = line.trim();
        if is_classical_rule(t) {
            classical += 1;
        } else if ipv4_re.is_match(t) || ipv6_re.is_match(t) {
            ipcidr += 1;
        } else {
            domain += 1;
        }
    }
    if classical > 0 || domain > 0 || ipcidr > 0 {
        if classical >= domain && classical >= ipcidr {
            return RuleFormat::Classical;
        } else if domain >= ipcidr {
            return RuleFormat::Domain;
        } else {
            return RuleFormat::Ipcidr;
        }
    }
    RuleFormat::Classical
}

fn parse_payload(clash_content: &str) -> Option<Vec<String>> {
    let data: YamlValue = serde_yaml::from_str(clash_content).ok()?;
    let payload = data.get("payload")?.as_sequence()?;
    Some(payload.iter()
        .filter_map(|v| v.as_str().map(|s| s.to_string()))
        .collect())
}

/// 将多个单字段规则合并为多字段规则(compactRules 移植)
fn compact_rules(rules: Vec<Value>) -> Vec<Value> {
    let keys = ["domain_suffix", "domain_keyword", "domain", "domain_regex",
                "ip_cidr", "source_ip_cidr", "port", "port_range",
                "source_port", "source_port_range", "process_name"];
    let mut result = Vec::new();
    for key in keys {
        let mut items: Vec<Value> = Vec::new();
        let mut seen: Vec<String> = Vec::new();
        for r in &rules {
            if r.get("type").and_then(|t| t.as_str()) == Some("logical") {
                continue;
            }
            if let Some(arr) = r[key].as_array() {
                for item in arr {
                    let key_str = match item {
                        Value::String(s) => s.clone(),
                        other => other.to_string(),
                    };
                    if !seen.contains(&key_str) {
                        seen.push(key_str.clone());
                        items.push(item.clone());
                    }
                }
            }
        }
        if !items.is_empty() {
            let mut obj = Map::new();
            obj.insert(key.to_string(), Value::Array(items));
            result.push(Value::Object(obj));
        }
    }
    result
}

fn normalize_domain_suffix(value: &str) -> Option<String> {
    let v = value.trim();
    if v.is_empty() { return None; }
    let stripped = v.strip_prefix("+.").unwrap_or(v);
    let stripped = stripped.strip_prefix('.').unwrap_or(stripped);
    if stripped.is_empty() { None } else { Some(stripped.to_string()) }
}

fn split_list_value(value: &str) -> Vec<String> {
    value.split('|').map(|s| s.trim().to_string()).filter(|s| !s.is_empty()).collect()
}

/// convertClashRuleToRouteRule(requireOutbound=false) 移植
pub fn convert_clash_rule_to_headless(rule: &str) -> Option<Value> {
    let segments: Vec<&str> = rule.split(',').map(|s| s.trim()).filter(|s| !s.is_empty()).collect();
    if segments.is_empty() { return None; }
    let rule_type = segments[0].to_uppercase();
    if rule_type == "MATCH" { return None; }
    if segments.len() < 2 { return None; }
    let value = segments[1].to_string();

    let mut obj = Map::new();
    match rule_type.as_str() {
        "DOMAIN" => { obj.insert("domain".into(), json_arr(&[value])); }
        "DOMAIN-SUFFIX" => {
            let suffix = normalize_domain_suffix(&value)?;
            obj.insert("domain_suffix".into(), json_arr(&[suffix]));
        }
        "DOMAIN-KEYWORD" => { obj.insert("domain_keyword".into(), json_arr(&[value])); }
        "DOMAIN-REGEX" => { obj.insert("domain_regex".into(), json_arr(&[value])); }
        "GEOSITE" => { obj.insert("rule_set".into(), json!([format!("geosite:{}", value.to_lowercase())])); }
        "GEOIP" => {
            let val = value.to_lowercase();
            if val == "lan" || val == "private" {
                obj.insert("ip_is_private".into(), Value::Bool(true));
            } else {
                obj.insert("rule_set".into(), json!([format!("geoip:{}", val)]));
            }
        }
        "IP-CIDR" | "IP-CIDR6" => { obj.insert("ip_cidr".into(), json_arr(&[value])); }
        "SRC-IP-CIDR" => { obj.insert("source_ip_cidr".into(), json_arr(&[value])); }
        "SRC-PORT" => {
            match value.parse::<u32>() {
                Ok(p) if p <= 65535 => { obj.insert("source_port".into(), json!([p])); }
                _ => return None,
            }
        }
        "DST-PORT" => {
            match value.parse::<u32>() {
                Ok(p) if p <= 65535 => { obj.insert("port".into(), json!([p])); }
                _ => return None,
            }
        }
        "PORT-RANGE" => {
            if value.contains(':') {
                obj.insert("port_range".into(), json_arr(&[value]));
            } else {
                return None;
            }
        }
        "PROCESS-NAME" => { obj.insert("process_name".into(), json_arr(&[value])); }
        "PROCESS-PATH" => { obj.insert("process_path".into(), json_arr(&[value])); }
        "NETWORK" => { obj.insert("network".into(), Value::Array(split_list_value(&value).into_iter().map(Value::String).collect())); }
        "RULE-SET" => { obj.insert("rule_set".into(), json_arr(&[value])); }
        _ => {
            // 未知规则类型:规则集模式下跳过
            return None;
        }
    }
    Some(Value::Object(obj))
}

fn json_arr(items: &[String]) -> Value {
    Value::Array(items.iter().map(|s| Value::String(s.clone())).collect())
}

fn domain_format_to_singbox(lines: &[String]) -> Value {
    let mut suffixes: Vec<String> = Vec::new();
    let mut domains: Vec<String> = Vec::new();
    let ipv4_re = Regex::new(r"^(\d+\.){3}\d+(/\d+)?$").unwrap();
    let ipv6_re = Regex::new(r"^[0-9a-fA-F:]+(/\d+)?$").unwrap();
    for line in lines {
        let t = line.trim();
        if let Some(d) = t.strip_prefix("+.") {
            if !d.is_empty() { suffixes.push(d.to_string()); }
        } else if let Some(d) = t.strip_prefix('.') {
            if !d.is_empty() { suffixes.push(d.to_string()); }
        } else if t.contains('.') && !ipv4_re.is_match(t) && !ipv6_re.is_match(t) {
            domains.push(t.to_string());
        }
    }
    let mut rules = Vec::new();
    if !suffixes.is_empty() {
        suffixes.sort();
        suffixes.dedup();
        rules.push(json!({"domain_suffix": suffixes}));
    }
    if !domains.is_empty() {
        domains.sort();
        domains.dedup();
        rules.push(json!({"domain": domains}));
    }
    json!({"version": 3, "rules": compact_rules(rules)})
}

fn ipcidr_format_to_singbox(lines: &[String]) -> Value {
    let mut cidrs: Vec<String> = lines.iter().map(|l| l.trim().to_string()).collect();
    cidrs.sort();
    cidrs.dedup();
    let rules = if cidrs.is_empty() { vec![] } else { vec![json!({"ip_cidr": cidrs})] };
    json!({"version": 3, "rules": compact_rules(rules)})
}

fn classical_format_to_singbox(lines: &[String]) -> Value {
    let rules: Vec<Value> = lines.iter()
        .filter_map(|item| convert_clash_rule_to_headless(item))
        .collect();
    json!({"version": 3, "rules": compact_rules(rules)})
}

/// 智能识别 Clash 规则集格式并转换为 sing-box 规则集 JSON
pub fn clash_rule_set_to_singbox(clash_content: &str) -> Option<Value> {
    let lines = parse_payload(clash_content)?;
    let format = detect_rule_format(&lines);
    Some(match format {
        RuleFormat::Domain => domain_format_to_singbox(&lines),
        RuleFormat::Ipcidr => ipcidr_format_to_singbox(&lines),
        RuleFormat::Classical => classical_format_to_singbox(&lines),
    })
}
