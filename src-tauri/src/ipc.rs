//! IPC 分发器:将前端 shim 发来的 (channel, args) 路由到各模块
//! 与 Electron preload.ts / main.ts 的通道一一对应

use serde_json::{json, Value};
use tauri::AppHandle;

use crate::{config_file, core_controller, db, dns, i18n, logger, network_check, paths,
            proxy_sys, roverservice, scheduler, singbox_log, subscription};

fn arg(args: &[Value], i: usize) -> Value {
    args.get(i).cloned().unwrap_or(Value::Null)
}

fn arg_str(args: &[Value], i: usize) -> String {
    args.get(i).and_then(|v| v.as_str()).unwrap_or("").to_string()
}

fn arg_opt_str(args: &[Value], i: usize) -> Option<String> {
    args.get(i).and_then(|v| v.as_str()).map(|s| s.to_string())
}

fn arg_bool(args: &[Value], i: usize) -> bool {
    args.get(i).and_then(|v| v.as_bool()).unwrap_or(false)
}

// ============ 预设规则集 / 模板 ============

fn load_preset_rulesets() -> Vec<Value> {
    let dir = paths::builtin_resources_path().join("presets").join("rulesets");
    let mut result = Vec::new();
    let mut seen = std::collections::HashSet::new();
    if let Ok(entries) = std::fs::read_dir(&dir) {
        for entry in entries.filter_map(|e| e.ok()) {
            let p = entry.path();
            if p.extension().map(|e| e != "json").unwrap_or(true) { continue; }
            if let Ok(content) = std::fs::read_to_string(&p) {
                if let Ok(data) = serde_json::from_str::<Value>(&content) {
                    if let Some(list) = data.as_array() {
                        for item in list {
                            let id = item["id"].as_str().unwrap_or("").to_string();
                            if id.is_empty() || seen.contains(&id) { continue; }
                            seen.insert(id.clone());
                            result.push(json!({
                                "id": id,
                                "name": item["name"],
                                "url": item["url"].as_str().unwrap_or(""),
                                "type": item["type"].as_str().unwrap_or("clash"),
                                "enabled": item["enabled"].as_bool().unwrap_or(true),
                                "path": item.get("path"),
                                "last_update": item.get("last_update"),
                            }));
                        }
                    }
                }
            }
        }
    }
    result
}

fn get_all_rule_sets_grouped() -> Vec<Value> {
    let custom = db::get_rule_providers();
    let builtin = load_preset_rulesets();

    let mut groups: Vec<(String, Vec<Value>)> = Vec::new();
    if !custom.is_empty() {
        groups.push(("custom".to_string(), custom));
    }
    for item in builtin {
        let key = match item["id"].as_str().unwrap_or("").find(':') {
            Some(idx) => item["id"].as_str().unwrap_or("")[..idx].to_lowercase(),
            None => "other".to_string(),
        };
        if let Some(g) = groups.iter_mut().find(|(k, _)| *k == key) {
            g.1.push(item.clone());
        } else {
            groups.push((key, vec![item]));
        }
    }

    let order = ["custom", "acl", "geosite", "geoip", "clash", "singbox", "other"];
    let mut result = Vec::new();
    for key in order {
        if let Some((_, items)) = groups.iter().find(|(k, _)| k == key) {
            result.push(json!({
                "groupKey": key,
                "displayName": group_display_name(key),
                "items": items,
            }));
        }
    }
    for (key, items) in &groups {
        if !order.contains(&key.as_str()) {
            result.push(json!({
                "groupKey": key,
                "displayName": group_display_name(key),
                "items": items,
            }));
        }
    }
    result
}

fn group_display_name(key: &str) -> String {
    match key {
        "custom" => i18n::t("main.routePolicy.groups.custom"),
        "acl" => i18n::t("main.routePolicy.groups.acl"),
        "geoip" => i18n::t("main.routePolicy.groups.geoip"),
        "geosite" => i18n::t("main.routePolicy.groups.geosite"),
        "clash" => i18n::t("main.routePolicy.groups.clash"),
        "singbox" => i18n::t("main.routePolicy.groups.singbox"),
        "other" => i18n::t("main.routePolicy.groups.other"),
        _ => key.to_string(),
    }
}

pub const POLICY_FINAL_OUTBOUND_VALUES: [&str; 3] = ["direct_out", "block_out", "selector_out"];

// ============ 模板导入 ============

async fn import_template_complete(template_path: &str) -> Result<Value, String> {
    let full_path = paths::builtin_resources_path().join("presets").join(template_path);
    if !full_path.exists() {
        return Err(i18n::t("main.errors.routePolicy.templateNotFound"));
    }
    let content = std::fs::read_to_string(&full_path).map_err(|e| e.to_string())?;
    let data: Value = serde_json::from_str(&content).map_err(|e| e.to_string())?;

    let policies = data["policies"].as_array().cloned().unwrap_or_default();
    let dns_servers = data["dnsServers"].as_array().cloned().unwrap_or_default();
    let dns_policies = data["dnsPolicies"].as_array().cloned().unwrap_or_default();
    let settings = data["settings"].as_object().cloned().unwrap_or_default();

    let has_data = !policies.is_empty() || !dns_servers.is_empty() || !dns_policies.is_empty() || !settings.is_empty();
    if !has_data {
        return Ok(json!({
            "success": false,
            "message": i18n::t("main.errors.routePolicy.templateNoImportable"),
            "addedCount": 0,
        }));
    }

    db::clear_all_policy_data();

    let mut added_count = 0u32;
    if !policies.is_empty() {
        let reordered: Vec<Value> = policies.into_iter().enumerate()
            .map(|(idx, mut p)| {
                if let Some(obj) = p.as_object_mut() { obj.remove("id"); }
                p["order"] = json!(idx);
                p
            })
            .collect();
        added_count = db::add_policies_batch(&reordered, true);
    }

    let existing_dns = db::get_dns_servers();
    let template_id_list: Vec<String> = dns_servers.iter()
        .filter_map(|s| s["id"].as_str().map(|_| s["id"].as_str().unwrap_or("").to_string()))
        .collect();

    let mut new_dns_servers: Vec<Value> = Vec::new();
    for (i, server) in dns_servers.iter().enumerate() {
        let id = server["id"].as_str().unwrap_or("");
        if id.is_empty() { continue; }
        let existing = existing_dns.iter().find(|s| s["id"].as_str() == Some(id));
        let mut merged = existing.cloned().unwrap_or(json!({}));
        if let (Some(obj), Some(src)) = (merged.as_object_mut(), server.as_object()) {
            for (k, v) in src { obj.insert(k.clone(), v.clone()); }
            obj.insert("order".into(), json!(i));
        }
        new_dns_servers.push(merged);
    }
    for existing in &existing_dns {
        let id = existing["id"].as_str().unwrap_or("");
        if !template_id_list.contains(&id.to_string()) {
            let mut s = existing.clone();
            s["enabled"] = json!(false);
            new_dns_servers.push(s);
        }
    }
    db::set_dns_servers(new_dns_servers);

    for (i, policy) in dns_policies.iter().enumerate() {
        let mut p = policy.clone();
        if let Some(obj) = p.as_object_mut() { obj.remove("id"); }
        p["order"] = json!(i);
        db::add_dns_policy(&p);
    }
    let dns_set = !dns_servers.is_empty() || !dns_policies.is_empty();

    let mut final_outbound_set = false;
    let mut final_outbound: Option<String> = None;
    for (key, value) in &settings {
        if !value.is_null() {
            let s = match value {
                Value::String(s) => s.clone(),
                other => other.to_string(),
            };
            db::set_setting(key, &s);
            if key == "policy-final-outbound" {
                final_outbound = Some(s);
                final_outbound_set = true;
            }
        }
    }

    let mut tun_set = false;
    let mut tun_needs_admin = false;
    let mut tun_value: Option<bool> = None;
    match settings.get("dashboard-tun-mode").and_then(|v| v.as_str()) {
        Some("true") => {
            tun_value = Some(true);
            tun_set = true;
            tun_needs_admin = !crate::service_cache::is_service_installed_cached();
        }
        Some("false") => {
            tun_value = Some(false);
            tun_set = true;
        }
        _ => {}
    }

    Ok(json!({
        "success": true,
        "addedCount": added_count,
        "dnsSet": dns_set,
        "finalOutboundSet": final_outbound_set,
        "finalOutbound": final_outbound,
        "tunSet": tun_set,
        "tunNeedsAdmin": tun_needs_admin,
        "tunValue": tun_value,
        "message": i18n::t("main.errors.routePolicy.templateImportSuccess"),
    }))
}

// ============ 规则集查看 / 保存 ============

async fn get_rule_provider_view_content(provider_id: &str) -> Result<Value, String> {
    let provider = db::get_rule_provider_by_id(provider_id)
        .ok_or_else(|| i18n::t("main.errors.ruleProviderNotFound"))?;
    if provider["type"].as_str() == Some("local") {
        if let Some(lr) = provider.get("logical_rule").filter(|v| !v.is_null()) {
            return Ok(json!({
                "content": serde_json::to_string_pretty(lr).unwrap_or_default(),
                "error": "",
            }));
        }
    }
    let path = provider["path"].as_str().map(paths::resolve_data_path);
    let Some(path) = path.filter(|p| p.exists()) else {
        return Err(i18n::t("main.errors.ruleProviderFileNotFound"));
    };
    // sing-box rule-set decompile
    let singbox_path = paths::singbox_binary_path();
    if !singbox_path.exists() {
        return Ok(json!({"content": Value::Null, "error": "sing-box binary not found"}));
    }
    let tmp_json = path.with_extension("json");
    let output = std::process::Command::new(&singbox_path)
        .args(["rule-set", "decompile"])
        .arg(&path)
        .arg("-o")
        .arg(&tmp_json)
        .output()
        .map_err(|e| e.to_string())?;
    let result = if output.status.success() {
        match std::fs::read_to_string(&tmp_json) {
            Ok(c) => json!({"content": c, "error": ""}),
            Err(e) => json!({"content": Value::Null, "error": e.to_string()}),
        }
    } else {
        json!({"content": Value::Null, "error": String::from_utf8_lossy(&output.stderr).to_string()})
    };
    let _ = std::fs::remove_file(&tmp_json);
    Ok(result)
}

async fn save_rule_provider(provider: &Value) -> Result<(), String> {
    let id = provider["id"].as_str().filter(|s| !s.is_empty());
    let name = provider["name"].as_str().unwrap_or("").trim().to_string();
    let url = provider["url"].as_str().unwrap_or("").trim().to_string();
    let rtype = provider["type"].as_str().unwrap_or("clash");
    let enabled = provider["enabled"].as_bool().unwrap_or(true);
    let logical_rule = provider.get("logical_rule").filter(|v| !v.is_null());

    if name.is_empty() {
        return Err(i18n::t("main.errors.routePolicy.ruleNameRequired"));
    }

    if rtype == "local" {
        let has_logic = logical_rule
            .and_then(|lr| lr["rules"].as_array())
            .map(|a| !a.is_empty())
            .unwrap_or(false);
        if id.is_none() && !has_logic {
            return Err(i18n::t("main.errors.routePolicy.localRuleRequiresRule"));
        }
        match id {
            Some(id) => {
                db::update_rule_provider(id, &json!({"name": name}));
                if has_logic {
                    let result = subscription::compile_local_rule_set_from_logic_rule(id, logical_rule.unwrap())?;
                    db::update_local_rule_provider_data(id, logical_rule.unwrap(), result.as_deref());
                }
            }
            None => {
                let provider_id = db::add_local_rule_provider(&json!({
                    "name": name, "url": "", "type": "local", "enabled": enabled,
                }), None);
                if has_logic {
                    let result = subscription::compile_local_rule_set_from_logic_rule(&provider_id, logical_rule.unwrap())?;
                    db::update_local_rule_provider_data(&provider_id, logical_rule.unwrap(), result.as_deref());
                }
            }
        }
    } else {
        if url.is_empty() {
            return Err(i18n::t("main.errors.routePolicy.remoteUrlRequired"));
        }
        match id {
            Some(id) => {
                db::update_rule_provider(id, &json!({"name": name, "url": url, "type": rtype}));
            }
            None => {
                let reserved = db::allocate_id();
                let result = subscription::download_and_convert_rule_set(&reserved, &url, rtype).await?;
                db::add_rule_provider(&json!({
                    "name": name, "url": url, "type": rtype, "enabled": enabled,
                    "path": result, "last_update": chrono::Utc::now().to_rfc3339_opts(chrono::SecondsFormat::Millis, true),
                }), Some(&reserved));
                scheduler::reset_timers();
            }
        }
    }
    Ok(())
}

// ============ 主分发器 ============

pub async fn dispatch(app: AppHandle, channel: String, args: Vec<Value>) -> Result<Value, String> {
    match channel.as_str() {
        // ===== DB: Profiles =====
        "db:getProfiles" => Ok(json!(db::get_profiles())),
        "db:addProfile" => db::add_profile(&arg(&args, 0), None).map(|id| json!(id)),
        "db:deleteProfile" => {
            let id = arg_str(&args, 0);
            db::delete_profile(&id);
            scheduler::reset_timers();
            Ok(Value::Null)
        }
        "db:getSetting" => Ok(json!(db::get_setting(&arg_str(&args, 0), arg_opt_str(&args, 1).as_deref()))),
        "db:setSetting" => {
            let key = arg_str(&args, 0);
            let value = arg_str(&args, 1);
            db::set_setting(&key, &value);
            if key == "rule-provider-update-interval" {
                scheduler::reset_timers();
            }
            if key == "dns-server-enabled" {
                logger::info("DB", &format!("dns-server-enabled changed to: {}", value));
                if value == "true" {
                    dns::start_rover_dns().await;
                } else {
                    dns::stop_rover_dns().await;
                }
            }
            Ok(Value::Null)
        }
        "db:setPolicyFinalOutbound" => {
            let value = arg_str(&args, 0);
            if !POLICY_FINAL_OUTBOUND_VALUES.contains(&value.as_str()) {
                return Err(i18n::t("main.errors.invalidPolicyFinalOutbound"));
            }
            db::set_setting("policy-final-outbound", &value);
            Ok(Value::Null)
        }
        "db:updateProfileDetails" => {
            db::update_profile_details(&arg_str(&args, 0), &arg_str(&args, 1), &arg_str(&args, 2),
                args.get(3).and_then(|v| v.as_f64()))?;
            scheduler::reset_timers();
            Ok(Value::Null)
        }
        "db:updateProfileInterval" => {
            db::update_profile_interval(&arg_str(&args, 0), args.get(1).and_then(|v| v.as_f64()).unwrap_or(0.0));
            scheduler::reset_timers();
            Ok(Value::Null)
        }
        "db:updateProfilesOrder" => {
            let ids: Vec<String> = arg(&args, 0).as_array().cloned().unwrap_or_default()
                .into_iter().filter_map(|v| v.as_str().map(|s| s.to_string())).collect();
            db::update_profiles_order(&ids);
            Ok(Value::Null)
        }
        "db:updateProfileContent" => {
            db::update_profile_content(&arg_str(&args, 0), &arg_str(&args, 1), None);
            Ok(Value::Null)
        }
        "db:getProfileContent" => {
            let id = arg_str(&args, 0);
            let profile = db::get_profile_by_id(&id);
            let path = profile.as_ref()
                .and_then(|p| p["path"].as_str())
                .map(paths::resolve_data_path);
            Ok(json!(subscription::read_profile_content(&id, path.as_deref())))
        }
        "db:getAllSettings" => {
            let settings: serde_json::Map<String, Value> = db::get_all_settings().into_iter()
                .map(|(k, v)| (k, Value::String(v)))
                .collect();
            Ok(Value::Object(settings))
        }
        "db:getProfileNodes" => {
            let id = arg_str(&args, 0);
            let profile = db::get_profile_by_id(&id);
            let Some(profile) = profile else { return Ok(json!([])) };
            let path = profile["path"].as_str().map(paths::resolve_data_path);
            let content = subscription::read_profile_content(&id, path.as_deref());
            Ok(json!(content.map(|c| subscription::parse_proxy_nodes(&c)).unwrap_or_default()))
        }

        // ===== DB: Rule Providers =====
        "db:getRuleProviders" => Ok(json!(db::get_rule_providers())),
        "db:updateRuleProvider" => {
            db::update_rule_provider(&arg_str(&args, 0), &arg(&args, 1));
            scheduler::reset_timers();
            Ok(Value::Null)
        }
        "db:deleteRuleProvider" => {
            db::delete_rule_provider(&arg_str(&args, 0))?;
            scheduler::reset_timers();
            Ok(Value::Null)
        }
        "db:updateRuleProvidersOrder" => {
            let ids: Vec<String> = arg(&args, 0).as_array().cloned().unwrap_or_default()
                .into_iter().filter_map(|v| v.as_str().map(|s| s.to_string())).collect();
            db::update_rule_providers_order(&ids);
            Ok(Value::Null)
        }

        // ===== DB: Policies =====
        "db:getPolicies" => Ok(json!(db::get_policies())),
        "db:addPolicy" => Ok(json!(db::add_policy(&arg(&args, 0)))),
        "db:updatePolicy" => {
            db::update_policy(&arg_str(&args, 0), &arg(&args, 1));
            Ok(Value::Null)
        }
        "db:deletePolicy" => {
            db::delete_policy(&arg_str(&args, 0));
            Ok(Value::Null)
        }
        "db:addPoliciesBatch" => {
            let policies: Vec<Value> = arg(&args, 0).as_array().cloned().unwrap_or_default();
            let clear_first = args.get(1).and_then(|v| v.as_bool()).unwrap_or(false);
            Ok(json!(db::add_policies_batch(&policies, clear_first)))
        }
        "db:updatePoliciesOrder" => {
            let orders: Vec<Value> = arg(&args, 0).as_array().cloned().unwrap_or_default();
            db::update_policies_order(&orders);
            Ok(Value::Null)
        }

        // ===== DB: DNS Policies =====
        "db:getDnsPolicies" => Ok(json!(db::get_dns_policies())),
        "db:addDnsPolicy" => Ok(json!(db::add_dns_policy(&arg(&args, 0)))),
        "db:updateDnsPolicy" => {
            db::update_dns_policy(&arg_str(&args, 0), &arg(&args, 1));
            Ok(Value::Null)
        }
        "db:deleteDnsPolicy" => {
            db::delete_dns_policy(&arg_str(&args, 0));
            Ok(Value::Null)
        }
        "db:updateDnsPoliciesOrder" => {
            let orders: Vec<Value> = arg(&args, 0).as_array().cloned().unwrap_or_default();
            db::update_dns_policies_order(&orders);
            Ok(Value::Null)
        }

        // ===== DB: DNS Servers =====
        "db:getDnsServers" => Ok(json!(db::get_dns_servers())),
        "db:getDnsServerRefs" => Ok(json!(db::get_dns_server_refs(&arg_str(&args, 0)))),
        "db:addDnsServer" => db::add_dns_server(&arg(&args, 0)).map(|id| json!(id)),
        "db:updateDnsServer" => {
            db::update_dns_server(&arg_str(&args, 0), &arg(&args, 1));
            Ok(Value::Null)
        }
        "db:deleteDnsServer" => {
            db::delete_dns_server(&arg_str(&args, 0));
            Ok(Value::Null)
        }
        "db:toggleDnsServerEnabled" => {
            db::toggle_dns_server_enabled(&arg_str(&args, 0), arg_bool(&args, 1));
            Ok(Value::Null)
        }
        "db:updateDnsServersOrder" => {
            let ids: Vec<String> = arg(&args, 0).as_array().cloned().unwrap_or_default()
                .into_iter().filter_map(|v| v.as_str().map(|s| s.to_string())).collect();
            db::update_dns_servers_order(&ids);
            Ok(Value::Null)
        }

        // ===== Core =====
        "core:takeAutoStart" => {
            // 页面刷新或热更新不能再次启动已被用户停止的内核。
            use std::sync::atomic::{AtomicBool, Ordering};
            static CLAIMED: AtomicBool = AtomicBool::new(false);
            Ok(json!(!CLAIMED.swap(true, Ordering::SeqCst)
                && db::get_setting("auto-start-proxy", None).as_deref() != Some("false")
                && !db::get_profiles().is_empty()))
        }
        "core:isRunning" => Ok(json!(core_controller::is_singbox_running().await)),
        "core:getStartTime" => Ok(json!(core_controller::get_singbox_start_time())),
        "core:start" => {
            // 与 app-utils.startSingbox 一致:校验配置与二进制后启动
            let config_path = paths::config_path();
            if !config_path.exists() {
                return Err(i18n::t("main.errors.appUtils.configNotFound"));
            }
            config_file::migrate_config_mode();
            let binary_path = paths::singbox_binary_path();
            if !binary_path.exists() {
                return Err(format!("{}: {}", i18n::t("main.errors.appUtils.binaryNotFound"), binary_path.display()));
            }
            core_controller::start_singbox(&config_path.to_string_lossy(), &binary_path.to_string_lossy()).await?;
            Ok(json!(true))
        }
        "core:stop" => {
            logger::info("Main", "IPC core:stop");
            core_controller::stop_singbox().await?;
            Ok(Value::Null)
        }
        "core:restart" => {
            logger::info("Main", "IPC core:restart starting kernel restart");
            core_controller::stop_singbox().await?;
            tokio::time::sleep(std::time::Duration::from_millis(2000)).await;
            let config_path = paths::config_path();
            if !config_path.exists() {
                return Err(i18n::t("main.errors.appUtils.configNotFound"));
            }
            let binary_path = paths::singbox_binary_path();
            if !binary_path.exists() {
                return Err(format!("{}: {}", i18n::t("main.errors.appUtils.binaryNotFound"), binary_path.display()));
            }
            core_controller::start_singbox(&config_path.to_string_lossy(), &binary_path.to_string_lossy()).await?;
            Ok(json!(true))
        }
        "core:writeConfigFile" => {
            // 渲染进程完成配置转换后写回 + 重启内核
            let config = arg(&args, 0);
            Ok(json!(config_file::write_config_and_restart(&config).await?))
        }
        "core:setSystemProxy" => {
            proxy_sys::set_system_proxy(arg_bool(&args, 0), "127.0.0.1").await?;
            Ok(Value::Null)
        }
        "core:getSystemProxyStatus" => Ok(json!(proxy_sys::get_system_proxy_status().await)),
        "core:setAutoLaunch" => {
            use tauri_plugin_autostart::ManagerExt;
            let enable = arg_bool(&args, 0);
            if enable {
                app.autolaunch().enable().map_err(|e| e.to_string())?;
            } else {
                app.autolaunch().disable().map_err(|e| e.to_string())?;
            }
            Ok(Value::Null)
        }
        "core:getAutoLaunch" => {
            use tauri_plugin_autostart::ManagerExt;
            Ok(json!(app.autolaunch().is_enabled().unwrap_or(false)))
        }
        "core:openUserDataPath" => {
            let dir = paths::data_dir();
            crate::shell_open_path(&app, &dir.to_string_lossy());
            Ok(Value::Null)
        }
        "core:openExternalUrl" => {
            let url = arg_str(&args, 0);
            if url.starts_with("https://") || url.starts_with("http://") {
                crate::shell_open_url(&app, &url);
            }
            Ok(Value::Null)
        }
        "core:updateProfile" => Ok(json!(subscription::download_profile(&arg_str(&args, 0)).await?)),
        "core:addSubscriptionProfile" => Ok(json!(subscription::add_subscription_profile(&arg_str(&args, 0)).await?)),
        "core:importLocalProfile" => crate::import_local_profile(app).await,
        "core:getDataDir" => Ok(json!(paths::data_dir().to_string_lossy().to_string())),
        "core:getActiveConfig" => {
            match config_file::read_config()? {
                Some(config) => Ok(config),
                None => Ok(Value::Null),
            }
        }
        "core:isServiceInstalled" => Ok(json!(crate::service_cache::is_service_installed_cached())),
        "core:updateTrayMenu" => {
            crate::update_tray_menu(&app);
            Ok(Value::Null)
        }
        "core:getCurrentConfigRules" => Ok(json!(config_file::get_current_config_rules())),
        "core:getBuildInfo" => Ok(config_file::get_build_info()),
        "core:getAvailableOutbounds" => Ok(json!(config_file::get_available_outbounds())),
        "core:fetchIpThroughProxy" => Ok(network_check::fetch_ip_through_proxy().await),
        "core:fetchIpDirect" => Ok(network_check::fetch_ip_direct().await),
        "core:getNetworkInterfaces" => Ok(json!(proxy_sys::get_network_interfaces())),

        // ===== 规则集 / 模板 =====
        "core:getPresetRulesets" => Ok(json!(load_preset_rulesets())),
        "core:getAllRuleSetsGrouped" => Ok(json!(get_all_rule_sets_grouped())),
        "core:addRuleProvidersFromPreset" => {
            let acl_ids: Vec<String> = arg(&args, 0).as_array().cloned().unwrap_or_default()
                .into_iter().filter_map(|v| v.as_str().map(|s| s.to_string())).collect();
            let preset = load_preset_rulesets();
            let mut added = 0u32;
            let mut updated = 0u32;
            for id in &acl_ids {
                if let Some(entry) = preset.iter().find(|p| p["id"].as_str() == Some(id.as_str())) {
                    let result = db::upsert_rule_provider_from_preset(&json!({
                        "id": id,
                        "name": entry["name"].clone(),
                        "url": entry["url"].clone(),
                        "type": entry["type"].as_str().unwrap_or("clash"),
                        "enabled": entry["enabled"].as_bool().unwrap_or(true),
                        "path": entry.get("path"),
                    }));
                    match result {
                        "added" => added += 1,
                        "updated" => updated += 1,
                        _ => {}
                    }
                }
            }
            if added > 0 || updated > 0 {
                scheduler::reset_timers();
            }
            Ok(json!({"added": added, "updated": updated}))
        }
        "core:getTemplates" => {
            let path = paths::builtin_resources_path().join("presets").join("templates.json");
            if !path.exists() {
                return Ok(json!([]));
            }
            match std::fs::read_to_string(&path) {
                Ok(content) => Ok(serde_json::from_str::<Value>(&content).unwrap_or(json!([]))),
                Err(_) => Ok(json!([])),
            }
        }
        "core:getTemplatePolicies" => {
            let template_path = arg_str(&args, 0);
            let full = paths::builtin_resources_path().join("presets").join(&template_path);
            if !full.exists() {
                return Ok(json!({"policies": [], "dnsServers": [], "dnsPolicies": [], "settings": {}}));
            }
            match std::fs::read_to_string(&full) {
                Ok(content) => {
                    let data: Value = serde_json::from_str(&content).unwrap_or(json!({}));
                    Ok(json!({
                        "policies": data["policies"].as_array().cloned().unwrap_or_default(),
                        "dnsServers": data["dnsServers"].as_array().cloned().unwrap_or_default(),
                        "dnsPolicies": data["dnsPolicies"].as_array().cloned().unwrap_or_default(),
                        "settings": data["settings"].as_object().cloned().unwrap_or_default(),
                    }))
                }
                Err(_) => Ok(json!({"policies": [], "dnsServers": [], "dnsPolicies": [], "settings": {}})),
            }
        }
        "core:importTemplateComplete" => import_template_complete(&arg_str(&args, 0)).await,
        "core:getRuleProviderViewContent" => get_rule_provider_view_content(&arg_str(&args, 0)).await,
        "core:saveRuleProvider" => {
            save_rule_provider(&arg(&args, 0)).await?;
            Ok(Value::Null)
        }
        "core:downloadRuleProvider" => {
            let provider_id = arg_str(&args, 0);
            let provider = db::get_rule_provider_by_id(&provider_id)
                .ok_or_else(|| i18n::t("main.errors.ruleProviderNotFound"))?;
            let url = provider["url"].as_str().filter(|s| !s.is_empty())
                .ok_or_else(|| i18n::t("main.errors.ruleProviderNoUrl"))?;
            let provider_type = provider["type"].as_str().unwrap_or("clash");
            let result = subscription::download_and_convert_rule_set(&provider_id, url, provider_type).await?;
            if let Some(ref srs) = result {
                db::update_rule_provider_content(&provider_id, srs, None);
            }
            Ok(json!({"success": true, "path": result}))
        }
        "core:downloadAllRuleProviders" => {
            let providers = db::get_rule_providers().into_iter()
                .filter(|p| p["enabled"].as_bool().unwrap_or(false));
            let mut results = Vec::new();
            for provider in providers {
                let id = provider["id"].as_str().unwrap_or("").to_string();
                let name = provider["name"].as_str().unwrap_or("").to_string();
                match provider["url"].as_str().filter(|s| !s.is_empty()) {
                    None => results.push(json!({"id": id, "name": name, "success": false, "error": "No URL"})),
                    Some(url) => {
                        let provider_type = provider["type"].as_str().unwrap_or("clash");
                        match subscription::download_and_convert_rule_set(&id, url, provider_type).await {
                            Ok(Some(srs)) => {
                                db::update_rule_provider_content(&id, &srs, None);
                                results.push(json!({"id": id, "name": name, "success": true}));
                            }
                            Ok(None) => results.push(json!({"id": id, "name": name, "success": false, "error": "no output"})),
                            Err(e) => results.push(json!({"id": id, "name": name, "success": false, "error": e})),
                        }
                    }
                }
            }
            Ok(json!(results))
        }

        // ===== 配置导出/导入 =====
        "config:export" => crate::export_config(app).await,
        "config:import" => crate::import_config(app).await,

        // ===== Sing-box 日志 =====
        "singbox:getInitialLogLineCount" => Ok(singbox_log::get_initial_log_line_count().await),
        "singbox:readLog" => Ok(singbox_log::read_log(&arg(&args, 0)).await),
        "singbox:clearLog" => Ok(singbox_log::clear_log().await),

        // ===== Logger =====
        "logger:getLogDir" => Ok(json!(logger::get_log_dir())),
        "logger:getLogFiles" => Ok(json!(logger::get_log_files())),
        "logger:clearAllLogs" => {
            logger::clear_all_logs();
            Ok(Value::Null)
        }
        "logger:log" => {
            let level = arg_str(&args, 0);
            let module = arg_str(&args, 1);
            let message = arg_str(&args, 2);
            logger::log(logger::LogLevel::parse(&level), &module, &message);
            Ok(Value::Null)
        }
        "logger:logBatch" => {
            let entries: Vec<Value> = arg(&args, 0).as_array().cloned().unwrap_or_default();
            for entry in entries {
                let level = entry["level"].as_str().unwrap_or("info");
                let module = entry["module"].as_str().unwrap_or("");
                let message = entry["message"].as_str().unwrap_or("");
                logger::log(logger::LogLevel::parse(level), module, message);
            }
            Ok(Value::Null)
        }

        // ===== RoverService =====
        "roverservice:getInstallationStatus" => Ok(roverservice::get_installation_status().await),
        "roverservice:getDnsStatus" => Ok(roverservice::get_dns_status().await),
        "roverservice:getSingboxStatus" => Ok(roverservice::get_singbox_status().await),
        "roverservice:install" => {
            let result = roverservice::install_helper().await;
            if result["success"].as_bool().unwrap_or(false) {
                let loaded = roverservice::is_service_loaded();
                crate::service_cache::set_cached_is_service_installed(loaded);
                logger::info("RoverService", &format!("Installation complete, service status cached: {}", loaded));
            }
            Ok(result)
        }
        "roverservice:uninstall" => {
            let result = roverservice::uninstall_helper().await;
            if result["success"].as_bool().unwrap_or(false) {
                crate::service_cache::set_cached_is_service_installed(false);
            }
            Ok(result)
        }

        // DNS 服务状态同步(模板导入/服务安装场景)
        "dns:syncState" => {
            dns::sync_dns_server_state().await;
            Ok(Value::Null)
        }

        // ===== 应用生命周期 =====
        "app:quit" => {
            crate::handle_app_quit(app).await;
            Ok(Value::Null)
        }

        // 未识别的通道(Electron 中未注册的 launcher 等)
        _ => {
            logger::warn("IPC", &format!("Unknown channel: {}", channel));
            Ok(Value::Null)
        }
    }
}
