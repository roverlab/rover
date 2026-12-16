//! Rover DNS 服务启停管理(通过 RoverService)

use crate::{db, logger, roverservice};

const LOG_TAG: &str = "RoverDNS";

async fn do_start_dns_server() -> Result<(), String> {
    let settings = db::get_all_settings();
    let dns_port = settings.get("dns-server-port").cloned().unwrap_or_else(|| "5353".to_string());
    let cert_dir = crate::paths::data_dir().join("dns");
    let result = roverservice::start_dns_server(
        &format!("127.0.0.1:{}", dns_port),
        &cert_dir.to_string_lossy(),
        cfg!(dev),
    ).await;
    if result["success"].as_bool().unwrap_or(false) {
        logger::info(LOG_TAG, &format!("Started on 127.0.0.1:{}", dns_port));
        Ok(())
    } else {
        let err = result["error"].as_str().unwrap_or("unknown").to_string();
        logger::warn(LOG_TAG, &format!("Failed to start: {}", err));
        Err(err)
    }
}

pub async fn ensure_rover_dns() {
    logger::info(LOG_TAG, "ensureRoverDns() called");
    let settings = db::get_all_settings();
    let dns_server_enabled = settings.get("dns-server-enabled").map(|s| s != "false").unwrap_or(true);
    if !dns_server_enabled {
        logger::info(LOG_TAG, "DNS server is disabled, skipping");
        return;
    }
    let status = roverservice::get_dns_status().await;
    if status["success"].as_bool().unwrap_or(false)
        && status.pointer("/data/running").and_then(|v| v.as_bool()).unwrap_or(false)
    {
        logger::info(LOG_TAG, "DNS server is already running");
        return;
    }
    logger::info(LOG_TAG, "DNS server is enabled but not running, starting...");
    if let Err(e) = do_start_dns_server().await {
        logger::warn(LOG_TAG, &format!("ensureRoverDns error: {}", e));
    }
}

pub async fn start_rover_dns() {
    ensure_rover_dns().await;
}

pub async fn stop_rover_dns() {
    logger::info(LOG_TAG, "stopRoverDns() called");
    let result = roverservice::stop_dns_server().await;
    if result["success"].as_bool().unwrap_or(false) {
        logger::info(LOG_TAG, "Stopped successfully");
    } else {
        logger::warn(LOG_TAG, &format!(
            "Stop returned non-success: {}",
            result["error"].as_str().unwrap_or("unknown error")
        ));
    }
}

/// 根据 dns-server-enabled 设置同步 DNS 服务状态(模板导入/服务安装后)
pub async fn sync_dns_server_state() {
    let enabled = db::get_setting("dns-server-enabled", None).map(|s| s != "false").unwrap_or(true);
    if enabled {
        let _ = start_rover_dns().await;
    } else {
        stop_rover_dns().await;
    }
}
