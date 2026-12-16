//! 订阅处理:下载、校验、节点解析、规则集下载与编译

use std::fs;
use serde_json::{json, Value};
use crate::{clash_rule_set, db, logger, paths};
use crate::i18n::t;

const DEFAULT_SUBSCRIPTION_USER_AGENT: &str = "clash-verge/v2.4.2";

fn subscription_user_agent() -> String {
    db::get_setting("subscription-user-agent", None)
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| DEFAULT_SUBSCRIPTION_USER_AGENT.to_string())
}

fn client() -> reqwest::Client {
    reqwest::Client::builder()
        .timeout(std::time::Duration::from_secs(30))
        .build()
        .unwrap_or_default()
}

fn strip_bom(s: String) -> String {
    match s.chars().next() {
        Some('\u{feff}') => s[3..].to_string(),
        _ => s,
    }
}

/// 校验 profile 内容是否为有效配置(YAML/JSON,含 proxies 或 outbounds)
pub fn validate_profile_content(content: &str) -> Result<String, String> {
    let to_parse = content.trim();
    if to_parse.is_empty() {
        return Err(t("main.errors.validation.contentEmpty"));
    }
    let lower = to_parse.to_lowercase();
    if to_parse.starts_with('<') || to_parse.starts_with("<!") || lower.starts_with("<?xml") {
        return Err(t("main.errors.validation.suspectedHtmlXml"));
    }

    let parsed: Value = match serde_json::from_str(to_parse) {
        Ok(v) => v,
        Err(json_err) => match serde_yaml::from_str(to_parse) {
            Ok(v) => v,
            Err(yaml_err) => {
                return Err(format!("{} (json: {} / yaml: {})",
                    t("main.errors.validation.parseFailed"), json_err, yaml_err));
            }
        },
    };

    if !parsed.is_object() {
        return Err(t("main.errors.validation.parseResultInvalid"));
    }
    let has_proxies = parsed["proxies"].as_array().map(|a| !a.is_empty()).unwrap_or(false);
    let has_outbounds = parsed["outbounds"].as_array().map(|a| !a.is_empty()).unwrap_or(false);
    if !has_proxies && !has_outbounds {
        return Err(t("main.errors.validation.missingProxiesOrOutbounds"));
    }
    Ok(to_parse.to_string())
}

/// 从响应头解析 Subscription-Userinfo
pub fn parse_subscription_userinfo(header: Option<&str>) -> Option<Value> {
    let header = header?.trim();
    if header.is_empty() {
        return None;
    }
    let mut result = std::collections::HashMap::new();
    for part in header.split(';') {
        let part = part.trim();
        if let Some(eq) = part.find('=') {
            let key = part[..eq].trim().to_lowercase();
            let val = part[eq + 1..].trim();
            if key.is_empty() { continue; }
            if !val.is_empty() {
                if let Ok(num) = val.parse::<i64>() {
                    result.insert(key, num);
                }
            } else if key == "expire" {
                result.insert(key, 0);
            }
        }
    }
    if result.contains_key("upload") && result.contains_key("download") && result.contains_key("total") {
        Some(json!({
            "upload": result.get("upload").copied().unwrap_or(0),
            "download": result.get("download").copied().unwrap_or(0),
            "total": result.get("total").copied().unwrap_or(0),
            "expire": result.get("expire").copied().unwrap_or(0),
        }))
    } else {
        None
    }
}

/// Clash 协议类型 → sing-box 类型(用于节点解析)
fn clash_type_to_singbox(clash_type: &str) -> Option<&'static str> {
    Some(match clash_type.to_lowercase().as_str() {
        "ss" => "shadowsocks",
        "ssr" => return None, // sing-box 不支持
        "vmess" => "vmess",
        "vless" => "vless",
        "trojan" => "trojan",
        "hysteria" => "hysteria",
        "hysteria2" => "hysteria2",
        "tuic" => "tuic",
        "anytls" => "anytls",
        "http" => "http",
        "socks5" => "socks",
        "ssh" => "ssh",
        "wireguard" => "wireguard",
        "mieru" => "mieru",
        "snell" => return None,
        _ => return None,
    })
}

/// 从订阅配置中解析真实代理节点(不含分组)
pub fn parse_proxy_nodes(content: &str) -> Vec<Value> {
    let mut nodes = Vec::new();
    let parsed: Value = if content.trim_start().starts_with('{') {
        match serde_json::from_str(content) {
            Ok(v) => v,
            Err(_) => return nodes,
        }
    } else {
        match serde_yaml::from_str(content) {
            Ok(v) => v,
            Err(_) => return nodes,
        }
    };
    if !parsed.is_object() { return nodes; }

    if let Some(proxies) = parsed["proxies"].as_array() {
        for proxy in proxies {
            let name = proxy["name"].as_str().unwrap_or("");
            let ctype = proxy["type"].as_str().unwrap_or("");
            if name.is_empty() { continue; }
            if let Some(stype) = clash_type_to_singbox(ctype) {
                nodes.push(json!({"name": name, "type": stype}));
            }
        }
    } else if let Some(outbounds) = parsed["outbounds"].as_array() {
        for ob in outbounds {
            let name = ob["tag"].as_str().unwrap_or("");
            let otype = ob["type"].as_str().unwrap_or("").to_lowercase();
            if name.is_empty() { continue; }
            if !["direct", "block", "selector", "urltest"].contains(&otype.as_str()) {
                nodes.push(json!({"name": name, "type": ob["type"].clone()}));
            }
        }
    }
    logger::info("Nodes", &format!("Parsed {} proxy nodes from content", nodes.len()));
    nodes
}

pub fn save_profile_file(profile_id: &str, content: &str) -> std::path::PathBuf {
    let dir = paths::profiles_dir();
    let file_path = dir.join(format!("profile_{}", profile_id));
    let _ = fs::write(&file_path, content);
    file_path
}

pub fn read_profile_content(profile_id: &str, profile_path: Option<&std::path::Path>) -> Option<String> {
    let file_path = profile_path
        .map(|p| p.to_path_buf())
        .unwrap_or_else(|| paths::profiles_dir().join(format!("profile_{}", profile_id)));
    if !file_path.exists() {
        return None;
    }
    let content = fs::read_to_string(&file_path).ok()?;
    Some(strip_bom(content))
}

/// 下载规则集并转换为 SRS 格式
pub async fn download_and_convert_rule_set(
    provider_id: &str,
    url: &str,
    provider_type: &str,
) -> Result<Option<String>, String> {
    let rulesets_dir = paths::rulesets_dir();
    let file_base = db::get_rule_provider_file_base_name(provider_id);
    let srs_path = rulesets_dir.join(format!("{}.srs", file_base));
    let json_path = rulesets_dir.join(format!("{}.json", file_base));
    let url_lower = url.to_lowercase();
    let is_binary = provider_type == "singbox"
        && (url_lower.ends_with(".srs") || url_lower.contains(".srs?"));

    logger::info("Ruleset", &format!("Downloading rule set from {}...", url));
    let resp = client().get(url).send().await
        .map_err(|e| format!("Download failed: {}", e))?;
    if resp.status().as_u16() != 200 {
        return Err(format!("Download failed: HTTP {}", resp.status()));
    }
    let bytes = resp.bytes().await.map_err(|e| format!("Download failed: {}", e))?;

    if is_binary {
        fs::write(&srs_path, &bytes).map_err(|e| e.to_string())?;
        // 用 sing-box 校验 .srs 格式
        let singbox_path = paths::singbox_binary_path();
        if singbox_path.exists() {
            let output = std::process::Command::new(&singbox_path)
                .args(["rule-set", "decompile"])
                .arg(&srs_path)
                .output()
                .map_err(|e| e.to_string())?;
            if !output.status.success() {
                let _ = fs::remove_file(&srs_path);
                return Err(t("main.errors.ruleset.invalidSrs"));
            }
        }
        return Ok(Some(srs_path.to_string_lossy().to_string()));
    }

    // Clash 规则集处理
    let content = strip_bom(String::from_utf8_lossy(&bytes).to_string());
    let singbox_rule_set = clash_rule_set::clash_rule_set_to_singbox(&content)
        .ok_or_else(|| t("main.errors.ruleset.invalidClashRuleset"))?;
    let rules = singbox_rule_set["rules"].as_array().cloned().unwrap_or_default();
    if rules.is_empty() {
        return Err(t("main.errors.ruleset.invalidClashRuleset"));
    }

    fs::write(&json_path, serde_json::to_string_pretty(&singbox_rule_set).unwrap_or_default())
        .map_err(|e| e.to_string())?;

    let singbox_path = paths::singbox_binary_path();
    if !singbox_path.exists() {
        let _ = fs::remove_file(&json_path);
        return Err("sing-box executable not found, cannot convert".to_string());
    }
    let output = std::process::Command::new(&singbox_path)
        .args(["rule-set", "compile", "--output"])
        .arg(&srs_path)
        .arg(&json_path)
        .output()
        .map_err(|e| e.to_string())?;
    let _ = fs::remove_file(&json_path);
    if !output.status.success() {
        let msg = String::from_utf8_lossy(&output.stderr).trim().to_string();
        let msg = if msg.is_empty() { String::from_utf8_lossy(&output.stdout).trim().to_string() } else { msg };
        return Err(format!("SRS compilation failed: {}", msg));
    }
    logger::info("Ruleset", &format!("Ruleset compiled to .srs: {}", srs_path.display()));
    Ok(Some(srs_path.to_string_lossy().to_string()))
}

/// 编译本地规则集数据为 SRS 文件
pub fn compile_local_rule_set(provider_id: &str, raw_data: &Value) -> Result<Option<String>, String> {
    let rulesets_dir = paths::rulesets_dir();
    let file_base = db::get_rule_provider_file_base_name(provider_id);
    let srs_path = rulesets_dir.join(format!("{}.srs", file_base));
    let json_path = rulesets_dir.join(format!("{}.json", file_base));

    let rules = raw_data["rules"].as_array().cloned().unwrap_or_default();
    if rules.is_empty() {
        return Err("Rules data is empty".to_string());
    }

    fs::write(&json_path, serde_json::to_string_pretty(raw_data).unwrap_or_default())
        .map_err(|e| e.to_string())?;
    let singbox_path = paths::singbox_binary_path();
    if !singbox_path.exists() {
        let _ = fs::remove_file(&json_path);
        return Err("sing-box executable not found, cannot convert".to_string());
    }
    let output = std::process::Command::new(&singbox_path)
        .args(["rule-set", "compile", "--output"])
        .arg(&srs_path)
        .arg(&json_path)
        .output()
        .map_err(|e| e.to_string())?;
    let _ = fs::remove_file(&json_path);
    if !output.status.success() {
        let msg = String::from_utf8_lossy(&output.stderr).trim().to_string();
        return Err(format!("SRS compilation failed: {}", msg));
    }
    Ok(Some(srs_path.to_string_lossy().to_string()))
}

pub fn compile_local_rule_set_from_logic_rule(provider_id: &str, logic_rule: &Value) -> Result<Option<String>, String> {
    let rule_set_data = json!({"version": 3, "rules": [logic_rule]});
    compile_local_rule_set(provider_id, &rule_set_data)
}

/// 下载订阅配置文件
/// 拥有所有权的包装版,供 tokio::spawn 使用('static future)
pub async fn download_profile_owned(profile_id: String) -> Result<String, String> {
    download_profile(&profile_id).await
}

pub async fn download_profile(profile_id: &str) -> Result<String, String> {    let profile = db::get_profile_by_id(profile_id)
        .ok_or_else(|| t("main.errors.profileNotFound"))?;
    let url = profile["url"].as_str()
        .filter(|s| !s.is_empty())
        .ok_or_else(|| t("main.errors.profileHasNoUrl"))?;

    let ua = subscription_user_agent();
    let resp = client().get(url)
        .header("User-Agent", &ua)
        .timeout(std::time::Duration::from_secs(10))
        .send().await
        .map_err(|e| format!("{}: {}", t("main.errors.subscription.updateFailed"), e))?;
    if resp.status().as_u16() != 200 {
        return Err(format!("{}: HTTP {}", t("main.errors.subscription.updateFailed"), resp.status()));
    }
    let userinfo_header = resp.headers()
        .get("subscription-userinfo")
        .and_then(|v| v.to_str().ok())
        .map(|s| s.to_string());
    let content = strip_bom(String::from_utf8_lossy(&resp.bytes().await.unwrap_or_default()).to_string());
    let content = validate_profile_content(&content)?;

    let file_path = save_profile_file(profile_id, &content);
    db::update_profile_content(profile_id, &file_path.to_string_lossy(), None);

    if let Some(ui_raw) = userinfo_header {
        if let Some(userinfo) = parse_subscription_userinfo(Some(&ui_raw)) {
            db::update_profile_subscription_info(profile_id, &userinfo);
        }
    }

    Ok(content)
}

/// 添加新的订阅配置
pub async fn add_subscription_profile(url: &str) -> Result<String, String> {
    if url.trim().is_empty() {
        return Err(t("main.errors.subscription.urlRequired"));
    }
    let ua = subscription_user_agent();
    let resp = client().get(url)
        .header("User-Agent", &ua)
        .timeout(std::time::Duration::from_secs(10))
        .send().await
        .map_err(|e| e.to_string())?;
    if resp.status().as_u16() != 200 {
        return Err(format!("HTTP {}", resp.status()));
    }
    let userinfo_header = resp.headers()
        .get("subscription-userinfo")
        .and_then(|v| v.to_str().ok())
        .map(|s| s.to_string());
    let content = strip_bom(String::from_utf8_lossy(&resp.bytes().await.unwrap_or_default()).to_string());
    let content = validate_profile_content(&content)?;

    let profile_id = db::allocate_id();
    let file_path = save_profile_file(&profile_id, &content);
    let base_name = reqwest::Url::parse(url).ok()
        .and_then(|u| u.host_str().map(|h| h.to_string()))
        .filter(|h| !h.is_empty())
        .unwrap_or_else(|| "New Profile".to_string());
    // 订阅名称必须唯一：同一域名再次添加时自动追加序号。
    let name = db::unique_profile_name(&base_name);

    db::add_profile(&json!({
        "name": name,
        "type": "remote",
        "url": url.trim(),
        "path": file_path.to_string_lossy(),
    }), Some(&profile_id))?;

    if let Some(ui_raw) = userinfo_header {
        if let Some(userinfo) = parse_subscription_userinfo(Some(&ui_raw)) {
            db::update_profile_subscription_info(&profile_id, &userinfo);
        }
    }

    Ok(profile_id)
}
