//! 定时任务调度器:订阅自动更新 + 规则集全局更新 + 日志每日归档/7 天清理
//! 所有定时任务由同一个 60 秒轮询循环驱动,集中在此文件维护。
//! 更新完成后向前端发送 'profile-updated' / 'ruleProvider-updated' 事件,
//! 由渲染进程触发配置重新生成(渲染进程常驻,窗口关闭仅隐藏)

use std::collections::HashMap;
use std::fs;
use std::sync::Mutex;
use serde_json::{json, Value};
use chrono::{Local, NaiveDate};
use crate::{db, logger, paths, subscription};
use tauri::{AppHandle, Emitter};

const LOG_TAG: &str = "Scheduler";
const CHECK_INTERVAL_SECS: u64 = 60;
const LOG_RETENTION_DAYS: i64 = 7;

#[derive(Default)]
struct SchedulerState {
    last_profile_update: HashMap<String, i64>,
    last_rule_provider_update: HashMap<String, i64>,
    /// 上次执行日志归档的本地日期;跨天时触发归档 + 清理
    last_log_maint_date: Option<NaiveDate>,
    running: bool,
}

static STATE: Mutex<Option<SchedulerState>> = Mutex::new(None);
static APP_HANDLE: Mutex<Option<AppHandle>> = Mutex::new(None);

fn now_secs() -> i64 {
    chrono::Utc::now().timestamp()
}

fn emit(app: &Option<AppHandle>, channel: &str, payload: Vec<Value>) {
    if let Some(app) = app {
        let _ = app.emit(channel, payload);
    }
}

// ============ 日志维护:每日归档 + 7 天清理 ============

/// 提取按日归档文件名中的日期,仅匹配 singbox-YYYY-MM-DD.log 与 app-YYYY-MM-DD.log。
/// 大小轮转产生的 app-YYYY-MM-DD-<timestamp>.log 不匹配,由 logger.rs 的备份数量上限管理。
fn extract_daily_archive_date(file_name: &str) -> Option<NaiveDate> {
    let stem = file_name.strip_suffix(".log")?;
    let date_str = stem
        .strip_prefix("singbox-")
        .or_else(|| stem.strip_prefix("app-"))?;
    NaiveDate::parse_from_str(date_str, "%Y-%m-%d").ok()
}

/// 将 sing-box.log 复制到 logs/singbox-YYYY-MM-DD.log 并清空原文件
fn archive_and_truncate_singbox_log() {
    let src = paths::singbox_log_path();
    let st = match fs::metadata(&src) {
        Ok(st) => st,
        Err(_) => return,
    };
    if st.len() == 0 {
        return;
    }

    let logs_dir = paths::logs_dir();
    let day = Local::now().format("%Y-%m-%d");
    let dest = logs_dir.join(format!("singbox-{}.log", day));

    if let Err(e) = fs::copy(&src, &dest) {
        logger::warn(LOG_TAG, &format!("sing-box log archive failed: {}", e));
        return;
    }
    if let Err(e) = fs::write(&src, "") {
        logger::warn(LOG_TAG, &format!("Failed to clear original sing-box log: {}", e));
        return;
    }
    logger::info(
        LOG_TAG,
        &format!("sing-box log archived: {}, original file cleared", dest.display()),
    );
}

/// 删除 logs 目录下早于保留期限的 singbox-、app- 按日归档日志
fn prune_old_archives() {
    let logs_dir = paths::logs_dir();
    let cutoff = Local::now().date_naive() - chrono::Duration::days(LOG_RETENTION_DAYS);

    let entries = match fs::read_dir(&logs_dir) {
        Ok(entries) => entries,
        Err(_) => return,
    };

    for ent in entries.flatten() {
        if !ent.path().is_file() {
            continue;
        }
        let name = ent.file_name().to_string_lossy().to_string();
        let Some(date) = extract_daily_archive_date(&name) else { continue };
        if date >= cutoff {
            continue;
        }

        match fs::remove_file(ent.path()) {
            Ok(_) => logger::info(LOG_TAG, &format!("Deleted expired archive: {}", name)),
            Err(e) => logger::warn(
                LOG_TAG,
                &format!("Failed to delete expired log {}: {}", name, e),
            ),
        }
    }
}

/// 由 60 秒轮询调用的日志维护任务:本地日期跨天时归档 sing-box 日志并清理过期归档。
/// 启动时立即执行一次清理(last_log_maint_date 初始化为当天),归档则等到跨天触发。
fn check_log_maintenance() {
    let today = Local::now().date_naive();
    let should_run = STATE.lock().unwrap().as_ref()
        .and_then(|s| s.last_log_maint_date)
        .map(|d| d != today)
        .unwrap_or(false);
    if !should_run {
        return;
    }

    archive_and_truncate_singbox_log();
    prune_old_archives();

    if let Some(state) = STATE.lock().unwrap().as_mut() {
        state.last_log_maint_date = Some(today);
    }
    logger::info(LOG_TAG, "Daily log maintenance complete");
}

async fn update_profile(app: &Option<AppHandle>, profile_id: &str) -> bool {
    let profile = match db::get_profile_by_id(profile_id) {
        Some(p) => p,
        None => {
            logger::warn(LOG_TAG, &format!("Profile {} not found, skipping update", profile_id));
            return false;
        }
    };
    let _url = match profile["url"].as_str().filter(|s| !s.is_empty()) {
        Some(u) => u,
        None => {
            logger::warn(LOG_TAG, &format!("Profile {} has no URL, skipping update", profile_id));
            return false;
        }
    };
    logger::info(LOG_TAG, &format!(
        "Starting profile update: {} (ID: {})",
        profile["name"].as_str().unwrap_or(""), profile_id
    ));
    match subscription::download_profile(profile_id).await {
        Ok(_) => {
            if let Some(state) = STATE.lock().unwrap().as_mut() {
                state.last_profile_update.insert(profile_id.to_string(), now_secs());
            }
            emit(app, "profile-updated", vec![json!(profile_id)]);
            logger::info(LOG_TAG, &format!(
                "Profile update success: {} (ID: {})",
                profile["name"].as_str().unwrap_or(""), profile_id
            ));
            true
        }
        Err(e) => {
            logger::error(LOG_TAG, &format!(
                "Profile update failed: {} (ID: {}) - {}",
                profile["name"].as_str().unwrap_or(""), profile_id, e
            ));
            false
        }
    }
}

async fn update_rule_provider(provider_id: &str) -> bool {
    let provider = match db::get_rule_provider_by_id(provider_id) {
        Some(p) => p,
        None => return false,
    };
    let url = match provider["url"].as_str().filter(|s| !s.is_empty()) {
        Some(u) => u,
        None => return false,
    };
    let provider_type = provider["type"].as_str().unwrap_or("clash");
    match subscription::download_and_convert_rule_set(provider_id, url, provider_type).await {
        Ok(Some(srs_path)) => {
            db::update_rule_provider_content(provider_id, &srs_path, None);
            if let Some(state) = STATE.lock().unwrap().as_mut() {
                state.last_rule_provider_update.insert(provider_id.to_string(), now_secs());
            }
            logger::info(LOG_TAG, &format!(
                "Ruleset update success: {} (ID: {})",
                provider["name"].as_str().unwrap_or(""), provider_id
            ));
            true
        }
        Ok(None) | Err(_) => {
            logger::error(LOG_TAG, &format!(
                "Ruleset update failed: {} (ID: {})",
                provider["name"].as_str().unwrap_or(""), provider_id
            ));
            false
        }
    }
}

async fn check_and_update(app: &Option<AppHandle>) {
    let running = {
        let guard = STATE.lock().unwrap();
        guard.as_ref().map(|s| s.running).unwrap_or(false)
    };
    if !running {
        return;
    }

    // 日志维护(跨天归档 sing-box 日志 + 7 天清理),与其它定时任务共用本轮询
    check_log_maintenance();

    // 订阅定时更新
    let profiles = db::get_auto_update_profiles();
    for profile in profiles {
        let id = profile["id"].as_str().unwrap_or("").to_string();
        let interval = profile["updateInterval"].as_f64().unwrap_or(0.0) as i64;
        if interval <= 0 { continue; }
        let last = STATE.lock().unwrap().as_ref()
            .and_then(|s| s.last_profile_update.get(&id).copied())
            .unwrap_or(0);
        let elapsed = now_secs() - last;
        if elapsed >= interval {
            update_profile(app, &id).await;
        }
    }

    // 规则集全局更新
    let global_interval: i64 = db::get_setting("rule-provider-update-interval", Some("86400"))
        .and_then(|s| s.parse().ok())
        .unwrap_or(86400);
    if global_interval <= 0 { return; }

    let providers: Vec<String> = db::get_rule_providers().iter()
        .filter(|p| {
            p["enabled"].as_bool().unwrap_or(false)
                && p["url"].as_str().map(|s| !s.is_empty()).unwrap_or(false)
                && p["profile_id"].as_str().is_none()
        })
        .map(|p| p["id"].as_str().unwrap_or("").to_string())
        .collect();

    let mut to_update = Vec::new();
    for id in providers {
        let last = STATE.lock().unwrap().as_ref()
            .and_then(|s| s.last_rule_provider_update.get(&id).copied())
            .unwrap_or(0);
        if now_secs() - last >= global_interval {
            to_update.push(id);
        }
    }
    if to_update.is_empty() { return; }
    logger::info(LOG_TAG, &format!("Batch updating rulesets: {} need update", to_update.len()));
    for id in to_update {
        update_rule_provider(&id).await;
    }
    emit(app, "ruleProvider-updated", vec![]);
    logger::info(LOG_TAG, "Ruleset batch update complete, frontend notified");
}

/// 启动全局调度循环
pub fn init(app: AppHandle) {
    *APP_HANDLE.lock().unwrap() = Some(app);
    {
        let mut guard = STATE.lock().unwrap();
        let state = guard.get_or_insert_with(Default::default);
        state.running = true;
        state.last_profile_update.clear();
        state.last_rule_provider_update.clear();
        state.last_log_maint_date = Some(Local::now().date_naive());
    }
    // 启动时先清理一次过期归档;归档本身在跨天时由轮询触发
    prune_old_archives();
    tauri::async_runtime::spawn(async move {
        loop {
            tokio::time::sleep(std::time::Duration::from_secs(CHECK_INTERVAL_SECS)).await;
            let app = APP_HANDLE.lock().unwrap().clone();
            check_and_update(&app).await;
        }
    });
    logger::info(
        LOG_TAG,
        &format!(
            "Scheduler initialization complete; daily log archive enabled (singbox-/app- daily logs retained for {} days)",
            LOG_RETENTION_DAYS
        ),
    );
}

/// 停止所有定时任务
pub fn stop_all() {
    if let Some(state) = STATE.lock().unwrap().as_mut() {
        state.running = false;
    }
    logger::info(LOG_TAG, "All scheduled tasks stopped");
}

/// 重置记录的更新时间(数据库变更后调用)
pub fn reset_timers() {
    if let Some(state) = STATE.lock().unwrap().as_mut() {
        state.last_profile_update.clear();
        state.last_rule_provider_update.clear();
    }
}
