//! JSON 数据库模块:database.json
//! 与 Electron 版 db.ts 完全兼容的 schema 和行为

use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::Path;
use std::sync::{atomic::{AtomicBool, Ordering}, Mutex};
use serde_json::{json, Map, Value};
use crate::i18n::t;
use crate::paths;

/// 全局数据库写锁:with_db 的 load→modify→save 不是原子操作,
/// 并发写入(设置保存、订阅更新、内核状态持久化等)会发生丢失更新,
/// 导致某个设置被旧快照悄悄覆盖回去。所有写操作必须串行化。
static DB_LOCK: Mutex<()> = Mutex::new(());

/// 数据库损坏告警只记录一次,避免 load_db 高频调用刷爆日志
static CORRUPTION_LOGGED: AtomicBool = AtomicBool::new(false);

const DEFAULT_PROFILES: fn() -> Vec<Value> = Vec::new;

fn new_db() -> Value {
    json!({
        "profiles": [],
        "settings": {},
        "ruleProviders": [],
        "policies": [],
        "dnsServers": [],
        "dnsPolicies": []
    })
}

pub fn load_db() -> Value {
    let _ = paths::data_dir();
    let path = paths::db_path();
    if !path.exists() {
        return new_db();
    }
    let raw = match fs::read_to_string(&path) {
        Ok(r) => r,
        Err(e) => {
            // 读取失败(如文件被占用):先备份原文件再回退空库,
            // 否则下一次 with_db 写回会把数据彻底清空
            backup_corrupt_db(&path);
            crate::logger::error("DB", &format!("Failed to read database, falling back to empty db: {}", e));
            return new_db();
        }
    };
    let data: Value = match serde_json::from_str(&raw) {
        Ok(d) => d,
        Err(e) => {
            // JSON 损坏(手动编辑出错、异常中断等):备份后回退空库
            backup_corrupt_db(&path);
            crate::logger::error("DB", &format!("Database JSON corrupted, falling back to empty db: {}", e));
            return new_db();
        }
    };

    // 迁移逻辑(与 db.ts loadDb 一致)
    let mut profiles = Vec::new();
    for p in data["profiles"].as_array().cloned().unwrap_or_default() {
        if !p.is_object() {
            continue;
        }
        let mut obj = p.as_object().unwrap().clone();
        obj.remove("nodes");
        // 节点选择已改为全局设置 proxy-selections(分组名 -> 节点名的 map)，清理旧的 per-profile 字段
        obj.remove("proxySelections");
        obj.remove("proxySelection");
        // 已废弃字段：不再写入，读取时顺带清理
        obj.remove("selected");
        obj.remove("usedRuleProviderIds");
        obj.insert("id".into(), Value::String(id_to_string(&p["id"])));
        // 新版数据结构:per-profile 关联(preferred_outbound / preferred_server / preferred_detour)
        // 全部移除,出站来源合并进策略 outbound 与 DNS 服务器 detour 字段
        obj.remove("policies");
        obj.remove("dnsPolicies");
        obj.remove("dnsServerDetours");
        profiles.push(Value::Object(obj));
    }

    let rule_providers: Vec<Value> = data["ruleProviders"].as_array().cloned().unwrap_or_default()
        .into_iter()
        .map(|mut p| {
            let id = id_to_string(&p["id"]);
            if let Some(obj) = p.as_object_mut() {
                obj.insert("id".into(), Value::String(id));
            }
            p
        })
        .collect();

    let policies: Vec<Value> = data["policies"].as_array().cloned().unwrap_or_default()
        .into_iter()
        .map(|mut p| {
            if let Some(obj) = p.as_object_mut() {
                obj.remove("preferred_outbound");
                obj.remove("preferredOutbound");
            }
            p
        })
        .collect();

    json!({
        "profiles": profiles,
        "settings": data["settings"].clone(),
        "ruleProviders": rule_providers,
        "policies": policies,
        "dnsServers": data["dnsServers"].clone(),
        "dnsPolicies": data["dnsPolicies"].clone(),
    })
}

/// 数据库损坏/读取失败时的安全网:把原文件备份为 database.corrupt.json.bak
/// (已存在则保留最早的现场,不覆盖),之后 load_db 回退空库时数据仍可手工恢复。
fn backup_corrupt_db(path: &Path) {
    let Some(dir) = path.parent() else { return };
    let backup = dir.join("database.corrupt.json.bak");
    if !backup.exists() {
        if let Err(e) = fs::copy(path, &backup) {
            crate::logger::error("DB", &format!("Failed to back up corrupted database: {}", e));
        }
    }
    if !CORRUPTION_LOGGED.swap(true, Ordering::Relaxed) {
        crate::logger::error("DB", &format!(
            "Corrupted database backed up to {} (original preserved for manual recovery)",
            backup.display()
        ));
    }
}

fn id_to_string(v: &Value) -> String {
    match v {
        Value::String(s) => s.clone(),
        Value::Number(n) => n.to_string(),
        _ => String::new(),
    }
}

pub fn save_db(data: &Value) {
    let _ = paths::data_dir();
    let pretty = serde_json::to_string_pretty(data).unwrap_or_default();
    let path = paths::db_path();
    if let Err(e) = write_atomic(&path, pretty.as_bytes()) {
        crate::logger::error("DB", &format!("Failed to save database: {}", e));
    }
}

fn write_atomic(path: &Path, bytes: &[u8]) -> std::io::Result<()> {
    let tmp = path.with_extension("json.tmp");
    fs::write(&tmp, bytes)?;
    fs::rename(&tmp, path)
}

fn with_db<T>(f: impl FnOnce(&mut Value) -> T) -> T {
    // 串行化 load→modify→save,防止并发写丢失更新
    let _guard = DB_LOCK.lock().unwrap_or_else(|e| e.into_inner());
    let mut data = load_db();
    let result = f(&mut data);
    save_db(&data);
    result
}

/// 持锁原子替换整个数据库(备份导入用)。
/// 与 with_db 共享 DB_LOCK,避免导入瞬间被并发写回旧快照覆盖;
/// 写入走 save_db 的原子替换,不会留下半截 JSON。
pub fn replace_whole_db(content: &str) -> Result<(), String> {
    let data: Value = serde_json::from_str(content).map_err(|e| e.to_string())?;
    let _guard = DB_LOCK.lock().unwrap_or_else(|e| e.into_inner());
    save_db(&data);
    Ok(())
}

// ============ helpers ============

fn generate_short_id(existing: &HashSet<String>) -> String {
    use rand::Rng;
    loop {
        let mut rng = rand::thread_rng();
        let time_part = format!("{:x}", std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .unwrap_or_default().as_millis() % 1679616); // 36^4 ≈ base36 尾部4位
        let alphabet: &[u8] = b"0123456789abcdefghijklmnopqrstuvwxyz";
        let mut random_part = String::new();
        for _ in 0..4 {
            random_part.push(alphabet[rng.gen_range(0..36)] as char);
        }
        let id = format!("{}{}", &time_part[time_part.len().saturating_sub(4)..], random_part);
        if !existing.contains(&id) {
            return id;
        }
    }
}

fn collect_all_ids(data: &Value) -> HashSet<String> {
    let mut ids: HashSet<String> = data["profiles"].as_array().map(|a| {
        a.iter().map(|p| id_to_string(&p["id"])).collect()
    }).unwrap_or_default();
    if let Some(a) = data["ruleProviders"].as_array() {
        for p in a { ids.insert(id_to_string(&p["id"])); }
    }
    if let Some(a) = data["policies"].as_array() {
        for p in a { ids.insert(id_to_string(&p["id"])); }
    }
    if let Some(a) = data["dnsPolicies"].as_array() {
        for p in a { ids.insert(id_to_string(&p["id"])); }
    }
    if let Some(a) = data["dnsServers"].as_array() {
        for p in a { ids.insert(id_to_string(&p["id"])); }
    }
    ids
}

fn now_iso() -> String {
    chrono::Utc::now().to_rfc3339_opts(chrono::SecondsFormat::Millis, true)
}

// ============ Profiles ============

pub fn get_profiles() -> Vec<Value> {
    load_db()["profiles"].as_array().cloned().unwrap_or_default()
}

fn profile_name_taken(data: &Value, name: &str, exclude_id: Option<&str>) -> bool {
    data["profiles"].as_array().map(|profiles| {
        profiles.iter().any(|p| {
            p["name"].as_str().map(str::trim) == Some(name)
                && exclude_id.map_or(true, |ex| id_to_string(&p["id"]) != ex)
        })
    }).unwrap_or(false)
}

/// 生成不与现有订阅重复的名称，用于自动命名（远程订阅域名、本地文件名）。
pub fn unique_profile_name(base: &str) -> String {
    let data = load_db();
    let base = base.trim();
    let base = if base.is_empty() { "订阅" } else { base };
    if !profile_name_taken(&data, base, None) {
        return base.to_string();
    }
    (2..).map(|n| format!("{} ({})", base, n))
        .find(|candidate| !profile_name_taken(&data, candidate, None))
        .unwrap()
}

pub fn add_profile(profile: &Value, reserved_id: Option<&str>) -> Result<String, String> {
    let name = profile["name"].as_str().map(str::trim).unwrap_or("").to_string();
    if name.is_empty() {
        return Err(t("profiles.nameRequired"));
    }
    with_db(|data| {
        if profile_name_taken(data, &name, None) {
            return Err(t("profiles.nameDuplicate"));
        }
        let existing = collect_all_ids(data);
        let id = match reserved_id {
            Some(rid) if !existing.contains(rid) => rid.to_string(),
            _ => generate_short_id(&existing),
        };
        let mut entry = Map::new();
        entry.insert("id".into(), Value::String(id.clone()));
        entry.insert("name".into(), Value::String(name.clone()));
        entry.insert("type".into(), profile["type"].clone());
        if let Some(url) = profile.get("url").filter(|v| !v.as_str().unwrap_or("").is_empty()) {
            entry.insert("url".into(), url.clone());
        }
        if let Some(path) = profile.get("path").filter(|v| !v.as_str().unwrap_or("").is_empty()) {
            entry.insert("path".into(), Value::String(paths::to_data_relative_path(path.as_str().unwrap())));
        }
        entry.insert("last_update".into(), Value::String(now_iso()));
        data["profiles"].as_array_mut().unwrap().push(Value::Object(entry));
        Ok(id)
    })
}

pub fn delete_profile(id: &str) {
    let profile = get_profile_by_id(id);
    with_db(|data| {
        if let Some(arr) = data["profiles"].as_array_mut() {
            arr.retain(|p| id_to_string(&p["id"]) != id);
        }
    });
    // 删除本地配置文件
    let dir = paths::profiles_dir();
    {
        let file = dir.join(format!("profile_{}", id));
        if file.exists() {
            let _ = fs::remove_file(&file);
        }
    }
    if let Some(p) = profile {
        if let Some(path) = p["path"].as_str() {
            let custom = paths::resolve_data_path(path);
            let std_file = paths::profiles_dir().join(format!("profile_{}", id));
            if custom.exists() && custom != std_file {
                let _ = fs::remove_file(&custom);
            }
        }
    }
}

pub fn get_profile_by_id(id: &str) -> Option<Value> {
    load_db()["profiles"].as_array()?.iter()
        .find(|p| id_to_string(&p["id"]) == id)
        .cloned()
}

pub fn get_auto_update_profiles() -> Vec<Value> {
    load_db()["profiles"].as_array().cloned().unwrap_or_default()
        .into_iter()
        .filter(|p| {
            p["type"].as_str() == Some("remote")
                && p["url"].as_str().map(|s| !s.is_empty()).unwrap_or(false)
                && p["updateInterval"].as_f64().unwrap_or(0.0) > 0.0
        })
        .collect()
}

pub fn update_profile_details(id: &str, name: &str, url: &str, update_interval: Option<f64>) -> Result<(), String> {
    let name = name.trim();
    if name.is_empty() {
        return Err(t("profiles.nameRequired"));
    }
    with_db(|data| {
        if profile_name_taken(data, name, Some(id)) {
            return Err(t("profiles.nameDuplicate"));
        }
        if let Some(p) = data["profiles"].as_array_mut().unwrap().iter_mut()
            .find(|p| id_to_string(&p["id"]) == id) {
            p["name"] = json!(name);
            p["url"] = json!(url);
            if let Some(iv) = update_interval {
                p["updateInterval"] = json!(iv);
            }
        }
        Ok(())
    })
}

pub fn update_profile_interval(id: &str, update_interval: f64) {
    with_db(|data| {
        if let Some(p) = data["profiles"].as_array_mut().unwrap().iter_mut()
            .find(|p| id_to_string(&p["id"]) == id) {
            p["updateInterval"] = json!(update_interval);
        }
    });
}

pub fn update_profile_content(id: &str, file_path: &str, last_update: Option<&str>) {
    with_db(|data| {
        if let Some(p) = data["profiles"].as_array_mut().unwrap().iter_mut()
            .find(|p| id_to_string(&p["id"]) == id) {
            p["path"] = Value::String(paths::to_data_relative_path(file_path));
            p["last_update"] = Value::String(last_update.map(|s| s.to_string()).unwrap_or_else(now_iso));
        }
    });
}

pub fn update_profile_subscription_info(id: &str, userinfo: &Value) {
    with_db(|data| {
        if let Some(p) = data["profiles"].as_array_mut().unwrap().iter_mut()
            .find(|p| id_to_string(&p["id"]) == id) {
            p["subscriptionUserinfo"] = userinfo.clone();
        }
    });
}

pub fn update_profiles_order(ordered_ids: &[String]) {
    with_db(|data| {
        let profiles = data["profiles"].as_array().cloned().unwrap_or_default();
        let mut map: HashMap<String, Value> = HashMap::new();
        for p in profiles {
            map.insert(id_to_string(&p["id"]), p);
        }
        let mut reordered = Vec::new();
        for id in ordered_ids {
            if let Some(p) = map.remove(id) {
                reordered.push(p);
            }
        }
        for (_, p) in map {
            reordered.push(p);
        }
        data["profiles"] = Value::Array(reordered);
    });
}

pub fn allocate_id() -> String {
    let data = load_db();
    generate_short_id(&collect_all_ids(&data))
}

// ============ Settings ============

pub fn get_setting(key: &str, default_value: Option<&str>) -> Option<String> {
    let data = load_db();
    match data["settings"].get(key).and_then(|v| v.as_str()) {
        Some(s) => Some(s.to_string()),
        None => default_value.map(|s| s.to_string()),
    }
}

pub fn set_setting(key: &str, value: &str) {
    with_db(|data| {
        data["settings"][key] = Value::String(value.to_string());
    });
}

pub fn get_all_settings() -> HashMap<String, String> {
    let data = load_db();
    data["settings"].as_object()
        .map(|obj| obj.iter()
            .filter_map(|(k, v)| v.as_str().map(|s| (k.clone(), s.to_string())))
            .collect())
        .unwrap_or_default()
}

// ============ Rule Providers ============

pub fn get_rule_providers() -> Vec<Value> {
    load_db()["ruleProviders"].as_array().cloned().unwrap_or_default()
}

pub fn get_rule_provider_by_id(id: &str) -> Option<Value> {
    load_db()["ruleProviders"].as_array()?.iter()
        .find(|p| id_to_string(&p["id"]) == id)
        .cloned()
}

fn push_rule_provider(data: &mut Value, mut provider: Value, reserved_id: Option<&str>) -> String {
    let existing = collect_all_ids(data);
    let id = match reserved_id {
        Some(rid) if !existing.contains(rid) => rid.to_string(),
        _ => generate_short_id(&existing),
    };
    if let Some(obj) = provider.as_object_mut() {
        obj.insert("id".into(), Value::String(id.clone()));
        if let Some(path) = obj.get("path").and_then(|v| v.as_str()).map(|s| s.to_string()) {
            if !path.is_empty() {
                obj.insert("path".into(), Value::String(paths::to_data_relative_path(&path)));
            }
        }
    }
    data["ruleProviders"].as_array_mut().unwrap().push(provider);
    id
}

pub fn add_rule_provider(provider: &Value, reserved_id: Option<&str>) -> String {
    with_db(|data| push_rule_provider(data, provider.clone(), reserved_id))
}

pub fn add_local_rule_provider(provider: &Value, reserved_id: Option<&str>) -> String {
    with_db(|data| push_rule_provider(data, provider.clone(), reserved_id))
}

pub fn update_rule_provider(id: &str, updates: &Value) {
    with_db(|data| {
        if let Some(p) = data["ruleProviders"].as_array_mut().unwrap().iter_mut()
            .find(|p| id_to_string(&p["id"]) == id) {
            if let (Some(obj), Some(upd)) = (p.as_object_mut(), updates.as_object()) {
                for (k, v) in upd {
                    obj.insert(k.clone(), v.clone());
                }
            }
        }
    });
}

pub fn update_rule_providers_order(ordered_ids: &[String]) {
    with_db(|data| {
        let providers = data["ruleProviders"].as_array().cloned().unwrap_or_default();
        let mut map: HashMap<String, Value> = HashMap::new();
        for p in providers { map.insert(id_to_string(&p["id"]), p); }
        let mut reordered = Vec::new();
        for id in ordered_ids {
            if let Some(p) = map.remove(id) { reordered.push(p); }
        }
        for (_, p) in map { reordered.push(p); }
        data["ruleProviders"] = Value::Array(reordered);
    });
}

pub fn delete_rule_provider(id: &str) -> Result<(), String> {
    let references = get_rule_provider_references(id);
    if !references["policies"].as_array().unwrap_or(&vec![]).is_empty()
        || !references["dnsPolicies"].as_array().unwrap_or(&vec![]).is_empty()
        || !references["profiles"].as_array().unwrap_or(&vec![]).is_empty()
    {
        let mut parts = Vec::new();
        let fmt_names = |arr: &Vec<Value>| -> String {
            arr.iter().map(|p| p["name"].as_str().unwrap_or("")).collect::<Vec<_>>().join(", ")
        };
        let pol = references["policies"].as_array().cloned().unwrap_or_default();
        if !pol.is_empty() {
            parts.push(t_with_params("main.errors.db.refRoutePolicies", &[("names", &fmt_names(&pol))]));
        }
        let dns = references["dnsPolicies"].as_array().cloned().unwrap_or_default();
        if !dns.is_empty() {
            parts.push(t_with_params("main.errors.db.refDnsPolicies", &[("names", &fmt_names(&dns))]));
        }
        let prof = references["profiles"].as_array().cloned().unwrap_or_default();
        if !prof.is_empty() {
            parts.push(t_with_params("main.errors.db.refProfiles", &[("names", &fmt_names(&prof))]));
        }
        return Err(t_with_params("main.errors.db.ruleProviderInUse", &[("detail", &parts.join("; "))]));
    }

    let provider = get_rule_provider_by_id(id);
    with_db(|data| {
        if let Some(arr) = data["ruleProviders"].as_array_mut() {
            arr.retain(|p| id_to_string(&p["id"]) != id);
        }
    });
    // 删除本地规则集文件
    let dir = paths::rulesets_dir();
    {
        let base = get_rule_provider_file_base_name(id);
        for ext in ["srs", "json"] {
            let f = dir.join(format!("{}.{}", base, ext));
            if f.exists() {
                let _ = fs::remove_file(&f);
            }
        }
    }
    if let Some(p) = provider {
        if let Some(path) = p["path"].as_str() {
            let custom = paths::resolve_data_path(path);
            if custom.exists() {
                let _ = fs::remove_file(&custom);
            }
        }
    }
    Ok(())
}

pub fn update_rule_provider_content(id: &str, file_path: &str, last_update: Option<&str>) {
    with_db(|data| {
        if let Some(p) = data["ruleProviders"].as_array_mut().unwrap().iter_mut()
            .find(|p| id_to_string(&p["id"]) == id) {
            p["path"] = Value::String(paths::to_data_relative_path(file_path));
            p["last_update"] = Value::String(last_update.map(|s| s.to_string()).unwrap_or_else(now_iso));
        }
    });
}

pub fn update_local_rule_provider_data(id: &str, logical_rule: &Value, srs_path: Option<&str>) {
    with_db(|data| {
        if let Some(p) = data["ruleProviders"].as_array_mut().unwrap().iter_mut()
            .find(|p| id_to_string(&p["id"]) == id) {
            p["logical_rule"] = logical_rule.clone();
            if let Some(sp) = srs_path {
                p["path"] = Value::String(paths::to_data_relative_path(sp));
            }
            p["last_update"] = Value::String(now_iso());
        }
    });
}

pub fn upsert_rule_provider_from_preset(provider: &Value) -> &'static str {
    with_db(|data| {
        let id = id_to_string(&provider["id"]);
        let arr = data["ruleProviders"].as_array_mut().unwrap();
        if let Some(existing) = arr.iter_mut().find(|p| id_to_string(&p["id"]) == id) {
            if let (Some(obj), Some(src)) = (existing.as_object_mut(), provider.as_object()) {
                obj.insert("name".into(), src.get("name").cloned().unwrap_or(Value::Null));
                obj.insert("url".into(), src.get("url").cloned().unwrap_or(Value::Null));
                obj.insert("type".into(), src.get("type").cloned().unwrap_or(json!("clash")));
                let enabled = src.get("enabled").map(|v| v.as_bool().unwrap_or(true)).unwrap_or(true);
                obj.insert("enabled".into(), json!(enabled));
            }
            "updated"
        } else {
            let mut p = provider.clone();
            if let Some(obj) = p.as_object_mut() {
                if let Some(path) = obj.get("path").and_then(|v| v.as_str()).map(|s| s.to_string()) {
                    if !path.is_empty() {
                        obj.insert("path".into(), Value::String(paths::to_data_relative_path(&path)));
                    }
                }
            }
            arr.push(p);
            "added"
        }
    })
}

// ============ Policies ============

fn sanitize_raw_policy(obj: &Value) -> Value {
    if obj["type"].as_str() != Some("raw") {
        return obj.clone();
    }
    let mut o = obj.clone();
    if let Some(m) = o.as_object_mut() {
        m.remove("ruleSet");
        m.remove("ruleSetBuildIn");
        m.remove("ruleSetAcl");
        m.remove("outbound");
    }
    o
}

fn sanitize_raw_dns_policy(obj: &Value) -> Value {
    if obj["type"].as_str() != Some("raw") {
        return obj.clone();
    }
    let mut o = obj.clone();
    if let Some(m) = o.as_object_mut() {
        m.remove("ruleSet");
        m.remove("ruleSetBuildIn");
        m.remove("ruleSetAcl");
    }
    o
}

pub fn get_policies() -> Vec<Value> {
    let mut policies = load_db()["policies"].as_array().cloned().unwrap_or_default();
    policies.sort_by_key(|p| p["order"].as_f64().unwrap_or(0.0) as i64);
    policies
}

pub fn add_policy(policy: &Value) -> String {
    with_db(|data| {
        let existing = collect_all_ids(data);
        let id = generate_short_id(&existing);
        let now = now_iso();
        let mut new_policy = sanitize_raw_policy(policy);
        if let Some(obj) = new_policy.as_object_mut() {
            obj.insert("id".into(), Value::String(id.clone()));
            obj.insert("createdAt".into(), Value::String(now.clone()));
            obj.insert("updatedAt".into(), Value::String(now));
        }
        data["policies"].as_array_mut().unwrap().push(new_policy);
        id
    })
}

pub fn update_policy(id: &str, updates: &Value) {
    with_db(|data| {
        if let Some(p) = data["policies"].as_array_mut().unwrap().iter_mut()
            .find(|p| id_to_string(&p["id"]) == id) {
            let is_raw = p["type"].as_str() == Some("raw") || updates["type"].as_str() == Some("raw");
            let mut to_apply = updates.clone();
            if is_raw {
                if let Some(obj) = to_apply.as_object_mut() {
                    obj.remove("ruleSet");
                    obj.remove("outbound");
                }
            }
            if let (Some(obj), Some(upd)) = (p.as_object_mut(), to_apply.as_object()) {
                for (k, v) in upd {
                    obj.insert(k.clone(), v.clone());
                }
                obj.insert("updatedAt".into(), Value::String(now_iso()));
            }
        }
    });
}

pub fn delete_policy(id: &str) {
    with_db(|data| {
        if let Some(arr) = data["policies"].as_array_mut() {
            arr.retain(|p| id_to_string(&p["id"]) != id);
        }
    });
}

pub fn add_policies_batch(policies: &[Value], clear_first: bool) -> u32 {
    with_db(|data| {
        if clear_first {
            data["policies"] = Value::Array(vec![]);
        }
        let mut added: u32 = 0;
        for policy in policies {
            if !clear_first {
                let name = policy["name"].as_str().unwrap_or("");
                let exists = data["policies"].as_array().unwrap().iter()
                    .any(|p| p["name"].as_str() == Some(name) && !name.is_empty());
                if exists { continue; }
            }
            let existing = collect_all_ids(data);
            let id = generate_short_id(&existing);
            let now = now_iso();
            let mut new_policy = sanitize_raw_policy(policy);
            if let Some(obj) = new_policy.as_object_mut() {
                obj.insert("id".into(), Value::String(id.clone()));
                obj.insert("createdAt".into(), Value::String(now.clone()));
                obj.insert("updatedAt".into(), Value::String(now));
            }
            data["policies"].as_array_mut().unwrap().push(new_policy);
            added += 1;
        }
        added
    })
}

pub fn update_policies_order(orders: &[Value]) {
    with_db(|data| {
        for order in orders {
            let id = id_to_string(&order["id"]);
            let ord = order["order"].as_f64().unwrap_or(0.0);
            if let Some(p) = data["policies"].as_array_mut().unwrap().iter_mut()
                .find(|p| id_to_string(&p["id"]) == id) {
                p["order"] = json!(ord);
                p["updatedAt"] = Value::String(now_iso());
            }
        }
    });
}

// ============ DNS Policies ============

pub fn get_dns_policies() -> Vec<Value> {
    let mut policies = load_db()["dnsPolicies"].as_array().cloned().unwrap_or_default();
    policies.sort_by_key(|p| p["order"].as_f64().unwrap_or(0.0) as i64);
    policies
}

pub fn add_dns_policy(policy: &Value) -> String {
    with_db(|data| {
        let existing = collect_all_ids(data);
        let id = generate_short_id(&existing);
        let now = now_iso();
        let mut new_policy = sanitize_raw_dns_policy(policy);
        if let Some(obj) = new_policy.as_object_mut() {
            obj.insert("id".into(), Value::String(id.clone()));
            obj.insert("createdAt".into(), Value::String(now.clone()));
            obj.insert("updatedAt".into(), Value::String(now));
        }
        data["dnsPolicies"].as_array_mut().unwrap().push(new_policy);
        id
    })
}

pub fn update_dns_policy(id: &str, updates: &Value) {
    with_db(|data| {
        if let Some(p) = data["dnsPolicies"].as_array_mut().unwrap().iter_mut()
            .find(|p| id_to_string(&p["id"]) == id) {
            let is_raw = p["type"].as_str() == Some("raw") || updates["type"].as_str() == Some("raw");
            let mut to_apply = updates.clone();
            if is_raw {
                if let Some(obj) = to_apply.as_object_mut() {
                    obj.remove("ruleSet");
                    obj.remove("server");
                }
            }
            if let (Some(obj), Some(upd)) = (p.as_object_mut(), to_apply.as_object()) {
                for (k, v) in upd {
                    obj.insert(k.clone(), v.clone());
                }
                obj.insert("updatedAt".into(), Value::String(now_iso()));
            }
        }
    });
}

pub fn delete_dns_policy(id: &str) {
    with_db(|data| {
        if let Some(arr) = data["dnsPolicies"].as_array_mut() {
            arr.retain(|p| id_to_string(&p["id"]) != id);
        }
    });
}

pub fn update_dns_policies_order(orders: &[Value]) {
    with_db(|data| {
        if let Some(arr) = data["dnsPolicies"].as_array_mut() {
            for o in orders {
                let oid = id_to_string(&o["id"]);
                let order = o["order"].as_f64().unwrap_or(0.0);
                if let Some(p) = arr.iter_mut().find(|p| id_to_string(&p["id"]) == oid) {
                    p["order"] = json!(order);
                    p["updatedAt"] = Value::String(now_iso());
                }
            }
        }
    });
}

// ============ DNS Servers ============

pub fn get_dns_servers() -> Vec<Value> {
    load_db()["dnsServers"].as_array().cloned().unwrap_or_default()
}

/// 直接设置 DNS 服务器列表（用于模板导入时一次性替换）
pub fn set_dns_servers(servers: Vec<Value>) {
    with_db(|data| {
        data["dnsServers"] = Value::Array(servers);
    });
}

pub fn add_dns_server(server: &Value) -> Result<String, String> {
    with_db(|data| {
        let existing = collect_all_ids(data);
        // 手动添加时，如果未提供 id 或 id 为空，则自动生成
        let provided = server["id"].as_str().map(|s| s.trim().to_string()).unwrap_or_default();
        let id = if provided.is_empty() {
            generate_short_id(&existing)
        } else if existing.contains(&provided) {
            return Err(t_with_params("main.errors.db.dnsServerIdExists", &[("id", &provided)]));
        } else {
            provided
        };
        let mut new_server = server.clone();
        if let Some(obj) = new_server.as_object_mut() {
            obj.insert("id".into(), Value::String(id.clone()));
            if obj.get("enabled").is_none() {
                obj.insert("enabled".into(), json!(true));
            }
        }
        data["dnsServers"].as_array_mut().unwrap().push(new_server);
        Ok(id)
    })
}

pub fn update_dns_server(id: &str, updates: &Value) {
    with_db(|data| {
        if let Some(arr) = data["dnsServers"].as_array_mut() {
            if let Some(old) = arr.iter().find(|s| id_to_string(&s["id"]) == id).cloned() {
                if let Some(idx) = arr.iter().position(|s| id_to_string(&s["id"]) == id) {
                    // 直接替换为完整的新数据，仅保留原 id、order 和 enabled，避免类型切换后残留旧字段
                    let mut merged = updates.clone();
                    if let Some(obj) = merged.as_object_mut() {
                        obj.insert("id".into(), Value::String(id.to_string()));
                        obj.insert("order".into(), old["order"].clone());
                        obj.insert("enabled".into(), old["enabled"].clone());
                    }
                    arr[idx] = merged;
                }
            }
        }
    });
}

pub fn delete_dns_server(id: &str) {
    with_db(|data| {
        if let Some(arr) = data["dnsServers"].as_array_mut() {
            arr.retain(|s| id_to_string(&s["id"]) != id);
        }
    });
}

pub fn toggle_dns_server_enabled(id: &str, enabled: bool) -> bool {
    with_db(|data| {
        if let Some(arr) = data["dnsServers"].as_array_mut() {
            if let Some(s) = arr.iter_mut().find(|s| id_to_string(&s["id"]) == id) {
                s["enabled"] = json!(enabled);
                return true;
            }
        }
        false
    })
}

pub fn update_dns_servers_order(ordered_ids: &[String]) {
    with_db(|data| {
        if let Some(arr) = data["dnsServers"].as_array_mut() {
            let mut reordered: Vec<Value> = Vec::new();
            for oid in ordered_ids {
                if let Some(pos) = arr.iter().position(|s| id_to_string(&s["id"]) == *oid) {
                    reordered.push(arr.remove(pos));
                }
            }
            reordered.extend(arr.drain(..));
            data["dnsServers"] = Value::Array(reordered);
        }
    });
}

/// 清空所有策略相关数据（用于导入模板前清理）
/// 保留：profiles（订阅）、ruleProviders（规则集）、settings（仅覆盖重名）、dnsServers（由导入逻辑自行处理禁用）
pub fn clear_all_policy_data() {
    with_db(|data| {
        data["policies"] = Value::Array(vec![]);
        data["dnsPolicies"] = Value::Array(vec![]);
    });
}

// ============ Rule Provider 引用分析 ============

/// 策略引用的规则集 ID(getPolicyRuleSet 移植)
pub fn policy_rule_set_refs(policy: &Value) -> Vec<String> {
    let mut refs = Vec::new();
    if let Some(arr) = policy["ruleSet"].as_array() {
        if !arr.is_empty() {
            for v in arr {
                if let Some(s) = v.as_str() { refs.push(s.to_string()); }
            }
            return refs;
        }
    }
    if let Some(lr) = policy.get("logical_rule").filter(|v| !v.is_null()) {
        collect_rule_set_from_rule(lr, &mut refs);
        if !refs.is_empty() {
            return refs;
        }
    }
    for key in ["ruleSetBuildIn", "rule_set_build_in", "ruleSetAcl"] {
        if let Some(arr) = policy[key].as_array() {
            for v in arr {
                if let Some(s) = v.as_str() { refs.push(s.to_string()); }
            }
        }
    }
    refs
}

fn collect_rule_set_from_rule(rule: &Value, refs: &mut Vec<String>) {
    if let Some(arr) = rule["rule_set"].as_array() {
        for v in arr {
            if let Some(s) = v.as_str() { refs.push(s.to_string()); }
        }
    }
    if rule["type"].as_str() == Some("logical") {
        if let Some(rules) = rule["rules"].as_array() {
            for sub in rules {
                collect_rule_set_from_rule(sub, refs);
            }
        }
    }
}

fn referenced_rule_provider_ids(policy: &Value) -> Vec<String> {
    policy_rule_set_refs(policy).into_iter()
        .filter(|item| {
            if let Some(rest) = item.strip_prefix("acl:") {
                let _ = rest;
                true
            } else {
                !item.starts_with("geosite:") && !item.starts_with("geoip:")
            }
        })
        .map(|item| {
            if let Some(rest) = item.strip_prefix("acl:") { rest.to_string() } else { item }
        })
        .collect()
}

pub fn get_rule_provider_references(provider_id: &str) -> Value {
    let data = load_db();
    let mut policies = Vec::new();
    for policy in data["policies"].as_array().cloned().unwrap_or_default() {
        if referenced_rule_provider_ids(&policy).contains(&provider_id.to_string()) {
            policies.push(json!({"id": id_to_string(&policy["id"]), "name": policy["name"].clone()}));
        }
    }
    let mut dns_policies = Vec::new();
    for policy in data["dnsPolicies"].as_array().cloned().unwrap_or_default() {
        let refs: Vec<String> = policy["ruleSet"].as_array().cloned().unwrap_or_default()
            .iter()
            .filter_map(|v| v.as_str().map(|s| s.to_string()))
            .collect();
        if refs.contains(&provider_id.to_string()) {
            dns_policies.push(json!({"id": id_to_string(&policy["id"]), "name": policy["name"].clone()}));
        }
    }
    let mut profiles = Vec::new();
    for rp in data["ruleProviders"].as_array().cloned().unwrap_or_default() {
        if id_to_string(&rp["id"]) == provider_id {
            if let Some(pid) = rp["profile_id"].as_str() {
                if let Some(profile) = data["profiles"].as_array().cloned().unwrap_or_default().iter()
                    .find(|p| id_to_string(&p["id"]) == pid) {
                    profiles.push(json!({"id": pid, "name": profile["name"].clone()}));
                }
            }
        }
    }
    json!({"policies": policies, "dnsPolicies": dns_policies, "profiles": profiles})
}

// ============ DNS Server Refs ============

pub fn get_dns_server_refs(id: &str) -> Vec<Value> {
    let id_trim = id.trim();
    if id_trim.is_empty() { return vec![]; }
    let mut refs = Vec::new();

    for p in get_dns_policies() {
        let s = p["server"].as_str().unwrap_or("").trim();
        if s == id_trim {
            refs.push(json!({
                "source": "dns",
                "index": p["order"].as_f64().unwrap_or(0.0) as i64 + 1,
                "name": p["name"].as_str().unwrap_or("").to_string(),
            }));
            continue;
        }
        let rs = p["raw_data"]["server"].as_str().unwrap_or("").trim();
        if rs == id_trim {
            refs.push(json!({
                "source": "dns",
                "index": p["order"].as_f64().unwrap_or(0.0) as i64 + 1,
                "name": p["name"].as_str().unwrap_or("").to_string(),
            }));
        }
    }
    for p in get_policies() {
        let s = p["raw_data"]["server"].as_str().unwrap_or("").trim();
        if s == id_trim {
            refs.push(json!({
                "source": "route",
                "index": p["order"].as_f64().unwrap_or(0.0) as i64 + 1,
                "name": p["name"].as_str().unwrap_or("").to_string(),
            }));
        }
    }
    for (i, server) in get_dns_servers().iter().enumerate() {
        if id_to_string(&server["id"]) == id_trim { continue; }
        let dr = server["domain_resolver"].as_str().unwrap_or("").trim();
        if dr == id_trim {
            let display = server["name"].as_str()
                .map(|s| s.to_string())
                .filter(|s| !s.is_empty())
                .unwrap_or_else(|| id_to_string(&server["id"]));
            refs.push(json!({"source": "dns_server", "index": i + 1, "name": display}));
        }
    }
    let dns_setting_keys = [
        ("dns-unmatched-server", "main.errors.db.dnsSettingUnmatched"),
        ("dns-resolve-server", "main.errors.db.dnsSettingResolve"),
        ("dns-proxy-server", "main.errors.db.dnsSettingProxy"),
    ];
    for (i, (key, name_key)) in dns_setting_keys.iter().enumerate() {
        let val = get_setting(key, None).unwrap_or_default().trim().to_string();
        if val == id_trim {
            refs.push(json!({"source": "setting", "index": i + 1, "name": t(name_key)}));
        }
    }
    refs
}

// ============ helpers ============

pub fn get_rule_provider_file_base_name(provider_id: &str) -> String {
    let safe: String = provider_id.chars()
        .map(|c| if "<>:\"/\\|?*".contains(c) { '_' } else { c })
        .collect();
    format!("ruleset_{}", safe)
}

fn t_with_params(key: &str, params: &[(&str, &str)]) -> String {
    let mut map = serde_json::Map::new();
    for (k, v) in params {
        map.insert(k.to_string(), Value::String(v.to_string()));
    }
    crate::i18n::t_with(key, Some(&map))
}

// 保留 DEFAULT_PROFILES 引用避免未使用告警
#[allow(dead_code)]
fn _unused() {
    let _ = DEFAULT_PROFILES;
}
