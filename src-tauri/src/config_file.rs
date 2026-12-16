//! config.json 读写(Rust 侧只负责文件 IO 与内核重启;
//! 配置生成/转换逻辑由渲染进程复用 TS 服务完成,通过 core:writeConfigFile 命令写回)

use std::fs;
use serde_json::Value;
use crate::{core_controller, paths};

/// 读取并解析 config.json(不存在返回 Ok(None))
pub fn read_config() -> Result<Option<Value>, String> {
    let path = paths::config_path();
    if !path.exists() {
        return Ok(None);
    }
    let raw = fs::read_to_string(&path).map_err(|e| e.to_string())?;
    serde_json::from_str(&raw).map(Some).map_err(|_| {
        crate::i18n::t("main.errors.configFile.corrupt")
    })
}

pub fn write_config(config: &Value) -> Result<(), String> {
    let pretty = serde_json::to_string_pretty(config).map_err(|e| e.to_string())?;
    fs::write(paths::config_path(), pretty).map_err(|e| e.to_string())
}

/// 若内核运行中则重启,使新配置生效;否则重置 Controller 缓存
pub async fn restart_kernel_if_running() -> Result<(), String> {
    let running = core_controller::is_singbox_running().await;
    core_controller::reset_controller().await;
    if !running { return Ok(()); }
    let config_path = paths::config_path();
    let binary_path = paths::singbox_binary_path();
    if !binary_path.exists() {
        return Err(crate::i18n::t("main.errors.appUtils.binaryNotFound"));
    }
    core_controller::start_singbox(
        &config_path.to_string_lossy(),
        &binary_path.to_string_lossy(),
    ).await
}

/// 写入渲染进程生成的配置并按需重启内核
pub async fn write_config_and_restart(config: &Value) -> Result<String, String> {
    let path = paths::config_path();
    let previous = if path.exists() { Some(fs::read(&path).map_err(|e| e.to_string())?) } else { None };
    write_config(config)?;
    crate::logger::info("Config", &format!("[Config] Config file written: {}", path.display()));
    if let Err(error) = restart_kernel_if_running().await {
        crate::logger::error("Config", &format!("Failed to restart kernel: {}", error));
        if let Some(bytes) = previous {
            fs::write(&path, bytes).map_err(|e| format!("{}; restore config failed: {}", error, e))?;
        }
        return Err(error);
    }
    Ok(path.to_string_lossy().to_string())
}

/// 获取当前 config 中的 route.rules
pub fn get_current_config_rules() -> Vec<Value> {
    match read_config() {
        Ok(Some(config)) => config["route"]["rules"].as_array().cloned().unwrap_or_default(),
        _ => vec![],
    }
}

/// 获取可用出站列表
pub fn get_available_outbounds() -> Vec<Value> {
    let Ok(Some(config)) = read_config() else { return vec![] };
    config["outbounds"].as_array().cloned().unwrap_or_default()
        .into_iter()
        .filter(|o| {
            let tag = o["tag"].as_str().unwrap_or("");
            if tag.is_empty() { return false; }
            let ty = o["type"].as_str().unwrap_or("").to_lowercase();
            !["dns", "block"].contains(&ty.as_str())
        })
        .map(|o| {
            let ty = o["type"].as_str().unwrap_or("");
            if ty.eq_ignore_ascii_case("selector") {
                serde_json::json!({
                    "tag": o["tag"],
                    "type": o["type"],
                    "all": o["outbounds"].as_array().cloned().unwrap_or_default(),
                })
            } else {
                serde_json::json!({"tag": o["tag"], "type": o["type"]})
            }
        })
        .collect()
}

/// 启动时迁移旧版根级 config.mode
pub fn migrate_config_mode() {
    let path = paths::config_path();
    if !path.exists() { return; }
    let Ok(raw) = fs::read_to_string(&path) else { return };
    let Ok(mut config) = serde_json::from_str::<Value>(&raw) else { return };
    if let Some(mode) = config.get("mode").cloned() {
        config.as_object_mut().map(|o| o.remove("mode"));
        if config.get("experimental").is_none() {
            config["experimental"] = serde_json::json!({});
        }
        if config["experimental"].get("clash_api").is_none() {
            config["experimental"]["clash_api"] = serde_json::json!({});
        }
        config["experimental"]["clash_api"]["default_mode"] = mode;
        let _ = write_config(&config);
        crate::logger::info("Config", "Migrated config.mode to experimental.clash_api.default_mode");
    }
}

/// 读取构建信息
pub fn get_build_info() -> Value {
    let path = paths::builtin_resources_path().join("build.json");
    if !path.exists() {
        return serde_json::json!({
            "appVersion": "unknown",
            "singboxVersion": "unknown",
            "buildTime": chrono::Utc::now().to_rfc3339(),
            "buildNumber": "dev",
        });
    }
    match fs::read_to_string(&path) {
        Ok(raw) => serde_json::from_str(&raw).unwrap_or_else(|_| serde_json::json!({
            "appVersion": "unknown",
            "singboxVersion": "unknown",
            "buildTime": chrono::Utc::now().to_rfc3339(),
            "buildNumber": "dev",
        })),
        Err(_) => serde_json::json!({
            "appVersion": "unknown",
            "singboxVersion": "unknown",
            "buildTime": chrono::Utc::now().to_rfc3339(),
            "buildNumber": "dev",
        }),
    }
}
