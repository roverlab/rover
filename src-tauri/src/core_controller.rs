//! sing-box 内核控制
//! LocalSingboxController(本地进程)+ ServiceSingboxController(通过 RoverService)

use std::fs;
use std::io::{Read, Write};
use std::process::{Command, Stdio};
use std::sync::Mutex;
use crate::{db, logger, paths, roverservice};

const LOG_TAG: &str = "SingboxController";
const PORT_RELEASE_DELAY_MS: u64 = 600;
const STARTUP_GRACE_MS: u64 = 1500;

#[derive(Clone, Copy, PartialEq)]
pub enum ControllerType {
    Local,
    Service,
}

#[derive(Default, Clone)]
pub struct LocalState {
    pub pid: Option<u32>,
    pub start_time: Option<u64>,
}

static CONTROLLER: Mutex<Option<ControllerState>> = Mutex::new(None);

#[derive(Clone)]
struct ControllerState {
    ctype: ControllerType,
    local: LocalState,
    service_start_time: Option<u64>,
}

// ============ 进程工具 ============

pub fn is_process_alive(pid: u32) -> bool {
    #[cfg(windows)]
    {
        let output = Command::new("tasklist")
            .args(["/FI", &format!("PID eq {}", pid), "/NH", "/FO", "CSV"])
            .creation_flags_win()
            .output();
        match output {
            Ok(out) => {
                let s = String::from_utf8_lossy(&out.stdout);
                s.contains(&pid.to_string())
            }
            Err(_) => false,
        }
    }
    #[cfg(not(windows))]
    {
        // signal 0 探测:kill -0
        Command::new("kill")
            .args(["-0", &pid.to_string()])
            .output()
            .map(|o| o.status.success())
            .unwrap_or(false)
    }
}

#[cfg(windows)]
trait WinFlags {
    fn creation_flags_win(&mut self) -> &mut Self;
}
#[cfg(windows)]
impl WinFlags for Command {
    fn creation_flags_win(&mut self) -> &mut Self {
        std::os::windows::process::CommandExt::creation_flags(self, 0x08000000);
        self
    }
}
#[cfg(not(windows))]
trait WinFlags {
    fn creation_flags_win(&mut self) -> &mut Self { self }
}
#[cfg(not(windows))]
impl WinFlags for Command {}

pub fn is_tun_mode_enabled() -> bool {
    db::get_all_settings().get("dashboard-tun-mode").map(|s| s == "true").unwrap_or(false)
}

/// 轻量模式：退出应用时保留内核在后台继续运行（默认开启）。
/// 与 Electron 版语义一致：只有显式存为 "false" 才视为关闭，
/// 避免空串/异常值导致误停内核。
pub fn is_lightweight_mode_enabled() -> bool {
    db::get_setting("lightweight-mode", Some("true")).map(|s| s != "false").unwrap_or(true)
}

/// 列出系统中与本地 sing-box 二进制路径匹配的进程
pub fn list_system_singbox_processes() -> Vec<u32> {
    let expected = paths::singbox_binary_path()
        .to_string_lossy()
        .to_lowercase();

    #[cfg(windows)]
    {
        let output = Command::new("powershell")
            .args(["-Command", "Get-Process sing-box -ErrorAction SilentlyContinue | Select-Object Id, Path | ConvertTo-Csv -NoTypeInformation | Select-Object -Skip 1"])
            .creation_flags_win()
            .output();
        let Ok(out) = output else { return vec![] };
        let text = String::from_utf8_lossy(&out.stdout);
        text.lines()
            .filter_map(|line| {
                let parts: Vec<&str> = line.split(',').map(|s| s.trim_matches('"')).collect();
                if parts.len() >= 2 {
                    let pid: Option<u32> = parts[0].parse().ok();
                    let path = parts[1].to_lowercase();
                    pid.filter(|_| path == expected)
                } else {
                    None
                }
            })
            .collect()
    }
    #[cfg(not(windows))]
    {
        let output = Command::new("pgrep").args(["-x", "sing-box"]).output();
        let Ok(out) = output else { return vec![] };
        let text = String::from_utf8_lossy(&out.stdout);
        let mut pids = Vec::new();
        for line in text.lines() {
            if let Ok(pid) = line.trim().parse::<u32>() {
                if let Ok(link) = fs::read_link(format!("/proc/{}/exe", pid)) {
                    if link.to_string_lossy().to_lowercase() == expected {
                        pids.push(pid);
                    }
                }
            }
        }
        pids
    }
}

/// 通过 PID 终止进程(本地),失败则尝试 RoverService
pub async fn kill_by_pid(pid: u32) -> bool {
    if kill_by_pid_local(pid) {
        return true;
    }
    logger::info(LOG_TAG, &format!("Failed to kill process {} locally, trying via RoverService", pid));
    let resp = roverservice::kill_process(pid, true).await;
    resp["success"].as_bool().unwrap_or(false)
}

fn kill_by_pid_local(pid: u32) -> bool {
    #[cfg(windows)]
    {
        logger::info(LOG_TAG, &format!("Using taskkill to terminate process tree, PID: {}", pid));
        match Command::new("taskkill")
            .args(["/pid", &pid.to_string(), "/f", "/t"])
            .creation_flags_win()
            .output()
        {
            Ok(out) => out.status.code() == Some(0),
            Err(_) => false,
        }
    }
    #[cfg(not(windows))]
    {
        unsafe {
            libc::kill(pid as i32, libc::SIGTERM);
        }
        std::thread::sleep(std::time::Duration::from_millis(800));
        if is_process_alive(pid) {
            unsafe {
                libc::kill(pid as i32, libc::SIGKILL);
            }
        }
        !is_process_alive(pid)
    }
}

// ============ Local Controller ============

async fn local_start(config_path: &str, binary_path: &str) -> Result<(), String> {
    let log_path = paths::singbox_log_path();

    // 清理已存在的进程
    let existing_pids = list_system_singbox_processes();
    let has_running = existing_pids.iter().any(|p| is_process_alive(*p));

    if has_running {
        logger::warn(LOG_TAG, "Detected existing sing-box process, stopping first");
        local_stop().await?;
        tokio::time::sleep(std::time::Duration::from_millis(PORT_RELEASE_DELAY_MS)).await;
    }

    // 确保日志文件存在且可写
    if log_path.exists() {
        match fs::OpenOptions::new().append(true).open(&log_path) {
            Ok(_) => {}
            Err(_) => {
                logger::warn(LOG_TAG, "Log file not accessible, attempting to recreate...");
                let _ = fs::remove_file(&log_path);
                let _ = fs::File::create(&log_path);
            }
        }
    } else {
        let _ = fs::File::create(&log_path);
    }

    logger::info(LOG_TAG, "Starting sing-box kernel");
    logger::info(LOG_TAG, &format!("Config file: {}", config_path));

    let mut child = Command::new(binary_path)
        .args(["run", "-c", config_path])
        .current_dir(std::path::Path::new(config_path).parent().unwrap_or(std::path::Path::new(".")))
        .stdout(Stdio::null())
        .stderr(Stdio::piped())
        .creation_flags_win()
        .spawn()
        .map_err(|e| {
            let msg = format!("Failed to start sing-box: {}", e);
            logger::error(LOG_TAG, &msg);
            let _ = append_log(&log_path, &format!("ERROR: {}\n", msg));
            msg
        })?;

    let pid = child.id();
    let start_time = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .unwrap_or_default()
        .as_millis() as u64;
    logger::info(LOG_TAG, &format!("sing-box process started, PID: {}", pid));

    // stderr → 日志文件
    if let Some(mut stderr) = child.stderr.take() {
        let log_path_clone = log_path.clone();
        tokio::task::spawn_blocking(move || {
            let mut buf = [0u8; 4096];
            if let Ok(mut f) = fs::OpenOptions::new().create(true).append(true).open(&log_path_clone) {
                while let Ok(n) = stderr.read(&mut buf) {
                    if n == 0 { break; }
                    let _ = f.write_all(&buf[..n]);
                }
            }
        });
    }

    // 启动后短时间内退出通常表示配置错误/端口占用
    let mut exited_with = None;
    for _ in 0..(STARTUP_GRACE_MS / 100) {
        tokio::time::sleep(std::time::Duration::from_millis(100)).await;
        match child.try_wait() {
            Ok(Some(status)) => {
                exited_with = Some(status.code());
                break;
            }
            Ok(None) => {}
            Err(e) => {
                logger::error(LOG_TAG, &format!("Failed to poll sing-box process: {}", e));
                break;
            }
        }
    }

    if let Some(code) = exited_with {
        let _ = child.kill();
        let _ = append_log(&log_path, &format!("EXIT: status {}\n", code.unwrap_or(0)));
        let detail = read_last_fatal_from_log().unwrap_or_else(|| {
            crate::i18n::t("main.errors.core.exitedImmediatelyShort")
        });
        return Err(detail);
    }

    // 保存状态(分离进程,不持有 Child)
    std::mem::forget(child);
    let mut guard = CONTROLLER.lock().unwrap();
    guard.replace(ControllerState {
        ctype: ControllerType::Local,
        local: LocalState { pid: Some(pid), start_time: Some(start_time) },
        service_start_time: None,
    });

    Ok(())
}

fn append_log(path: &std::path::Path, text: &str) -> std::io::Result<()> {
    use std::io::Write as _;
    let mut f = fs::OpenOptions::new().create(true).append(true).open(path)?;
    f.write_all(text.as_bytes())
}

/// 从 sing-box 日志文件中读取最后一条 FATAL/ERROR 错误描述
pub fn read_last_fatal_from_log() -> Option<String> {
    let log_path = paths::singbox_log_path();
    if !log_path.exists() {
        return None;
    }
    let content = fs::read_to_string(&log_path).ok()?;
    let lines: Vec<&str> = content.lines().rev().take(2).collect();
    for line in lines {
        if let Some(detail) = extract_fatal_detail(line) {
            return Some(detail);
        }
    }
    None
}

fn extract_fatal_detail(line: &str) -> Option<String> {
    // 去除 ANSI 转义序列
    let ansi = regex::Regex::new(r"\x1B\[[0-9;]*m").ok()?;
    let no_ansi = ansi.replace_all(line, "");
    let cleaned: String = no_ansi.chars()
        .filter(|c| !c.is_control() || *c == ' ' || *c == '\t')
        .collect::<String>()
        .trim()
        .to_string();
    if cleaned.is_empty() {
        return None;
    }
    let fatal_re = regex::Regex::new(r"(?i)\b(FATAL|ERROR)\b").ok()?;
    if !fatal_re.is_match(&cleaned) {
        return None;
    }
    let prefix_re = regex::Regex::new(r"(?i)\b(?:FATAL|ERROR)\b\s*\[\d+\]\s*(.*)").ok()?;
    if let Some(caps) = prefix_re.captures(&cleaned) {
        let after = caps.get(1)?.as_str().trim().to_string();
        if !after.is_empty() {
            let path_re = regex::Regex::new(r"^(?:at\s+)?[^\s:]+(?:[\\/][^\s:]+)*:\s(.+)").ok()?;
            if let Some(pc) = path_re.captures(&after) {
                let detail = pc.get(1)?.as_str().trim().to_string();
                if !detail.is_empty() {
                    return Some(detail);
                }
            }
            return Some(after);
        }
    }
    Some(cleaned)
}

async fn local_stop() -> Result<(), String> {
    let current_pid = {
        let guard = CONTROLLER.lock().unwrap();
        guard.as_ref().filter(|s| s.ctype == ControllerType::Local).and_then(|s| s.local.pid)
    };
    let actually_alive = current_pid.map(|p| is_process_alive(p)).unwrap_or(false);
    logger::info(LOG_TAG, &format!(
        "[Local] Request to stop sing-box kernel, current status: {}",
        if actually_alive { "running" } else { "not running" }
    ));

    if let Some(pid) = current_pid {
        if !actually_alive {
            clear_local_state();
            return Ok(());
        }
        let stopped = kill_by_pid(pid).await;
        if !stopped || is_process_alive(pid) {
            logger::warn(LOG_TAG, &format!("[Local] Process still running after stop, PID: {}", pid));
            return Err(crate::i18n::t("main.errors.core.stopFailedPidRunning")
                .replace("{pid}", &pid.to_string()));
        }
        logger::info(LOG_TAG, &format!("[Local] sing-box kernel stopped, PID: {}", pid));
        clear_local_state();
        return Ok(());
    }

    // 本地没有 PID,查找系统进程
    let processes = list_system_singbox_processes();
    if let Some(&pid) = processes.first() {
        logger::warn(LOG_TAG, &format!("[Local] Found matching sing-box process to stop, PID: {}", pid));
        let stopped = kill_by_pid(pid).await;
        if !stopped || is_process_alive(pid) {
            return Err(crate::i18n::t("main.errors.core.stopFailedPidRunning")
                .replace("{pid}", &pid.to_string()));
        }
        logger::info(LOG_TAG, &format!("[Local] Stopped system sing-box process, PID: {}", pid));
    }
    clear_local_state();
    Ok(())
}

fn clear_local_state() {
    let mut guard = CONTROLLER.lock().unwrap();
    if let Some(state) = guard.as_ref() {
        if state.ctype == ControllerType::Local {
            *guard = None;
        }
    }
}

// ============ Service Controller ============

async fn service_start(config_path: &str, binary_path: &str) -> Result<(), String> {
    logger::info(LOG_TAG, "[Service] Using RoverService mode to start sing-box");
    let mut response = roverservice::start_singbox(config_path, binary_path).await;
    if !response["success"].as_bool().unwrap_or(false) {
        let error = response["error"].as_str().unwrap_or("");
        if error.contains("already running") {
            logger::warn(LOG_TAG, "[Service] sing-box already running, stopping first then starting");
            roverservice::stop_singbox().await;
            tokio::time::sleep(std::time::Duration::from_millis(PORT_RELEASE_DELAY_MS)).await;
            response = roverservice::start_singbox(config_path, binary_path).await;
            if !response["success"].as_bool().unwrap_or(false) {
                let detail = read_last_fatal_from_log().unwrap_or_else(|| {
                    response["error"].as_str().unwrap_or("unknown error").to_string()
                });
                return Err(detail);
            }
        } else {
            let detail = read_last_fatal_from_log().unwrap_or_else(|| {
                response["error"].as_str().unwrap_or("unknown error").to_string()
            });
            return Err(detail);
        }
    }
    let pid = response["data"]["pid"].as_u64().map(|v| v as u32);
    let start_time = response["data"]["startTime"].as_u64().map(|v| v * 1000)
        .or_else(|| Some(now_millis()));
    let mut guard = CONTROLLER.lock().unwrap();
    guard.replace(ControllerState {
        ctype: ControllerType::Service,
        local: LocalState::default(),
        service_start_time: start_time,
    });
    logger::info(LOG_TAG, &format!("[Service] Started via RoverService, PID: {:?}", pid));
    Ok(())
}

async fn service_stop() -> Result<(), String> {
    logger::info(LOG_TAG, "[Service] Using RoverService mode to stop sing-box");
    let response = roverservice::stop_singbox().await;
    if !response["success"].as_bool().unwrap_or(false) {
        let error = response["error"].as_str().unwrap_or("");
        if !error.contains("not running") {
            return Err(format!("RoverService stop failed: {}", error));
        }
    }
    let mut guard = CONTROLLER.lock().unwrap();
    if guard.as_ref().map(|s| s.ctype) == Some(ControllerType::Service) {
        *guard = None;
    }
    logger::info(LOG_TAG, "[Service] Stopped via RoverService");
    Ok(())
}

fn now_millis() -> u64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .unwrap_or_default()
        .as_millis() as u64
}

// ============ Manager(高级管理) ============

async fn get_controller_type() -> ControllerType {
    if is_tun_mode_enabled() {
        logger::info(LOG_TAG, "TUN mode enabled, using ServiceSingboxController");
        ControllerType::Service
    } else {
        logger::info(LOG_TAG, "TUN mode disabled, using LocalSingboxController");
        ControllerType::Local
    }
}

/// 重置 Controller(用于切换模式时):先停止运行中的内核,等待端口释放
pub async fn reset_controller() {
    let state = CONTROLLER.lock().unwrap().clone();
    if let Some(state) = state {
        let running = match state.ctype {
            ControllerType::Local => state.local.pid.map(|p| is_process_alive(p)).unwrap_or(false),
            ControllerType::Service => {
                roverservice::get_singbox_status().await
                    .pointer("/data/running").and_then(|v| v.as_bool()).unwrap_or(false)
            }
        };
        if running {
            logger::info(LOG_TAG, "Resetting controller, stopping sing-box process...");
            let _ = match state.ctype {
                ControllerType::Local => local_stop().await,
                ControllerType::Service => service_stop().await,
            };
            logger::info(LOG_TAG, "sing-box process stopped");
            logger::info(LOG_TAG, &format!("Waiting {}ms for port release...", PORT_RELEASE_DELAY_MS));
            tokio::time::sleep(std::time::Duration::from_millis(PORT_RELEASE_DELAY_MS)).await;
        }
    }
    *CONTROLLER.lock().unwrap() = None;
    logger::info(LOG_TAG, "Controller reset");
}

pub async fn start_singbox(config_path: &str, binary_path: &str) -> Result<(), String> {
    let ctype = get_controller_type().await;
    match ctype {
        ControllerType::Local => local_start(config_path, binary_path).await,
        ControllerType::Service => service_start(config_path, binary_path).await,
    }
}

pub async fn stop_singbox() -> Result<(), String> {
    let ctype = get_controller_type().await;
    match ctype {
        ControllerType::Local => local_stop().await,
        ControllerType::Service => service_stop().await,
    }
}

pub async fn is_singbox_running() -> bool {
    let state = CONTROLLER.lock().unwrap().clone();
    if let Some(state) = state {
        match state.ctype {
            ControllerType::Local => {
                if let Some(pid) = state.local.pid {
                    if is_process_alive(pid) {
                        return true;
                    }
                }
                // 本地 PID 不存活,检查系统进程
                return !list_system_singbox_processes().is_empty();
            }
            ControllerType::Service => {
                return roverservice::get_singbox_status().await
                    .pointer("/data/running").and_then(|v| v.as_bool()).unwrap_or(false);
            }
        }
    }
    // 应用重启后尚未接管内核（轻量模式保留的内核或服务托管的内核仍在运行）：
    // 通过服务状态与系统进程兜底判断，避免写配置后误判为未运行而跳过重启。
    if roverservice::get_singbox_status().await
        .pointer("/data/running").and_then(|v| v.as_bool()).unwrap_or(false)
    {
        return true;
    }
    !list_system_singbox_processes().is_empty()
}

pub fn get_singbox_start_time() -> Option<u64> {
    let guard = CONTROLLER.lock().unwrap();
    guard.as_ref().and_then(|s| s.local.start_time.or(s.service_start_time))
}


