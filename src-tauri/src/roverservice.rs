//! RoverService 客户端
//! 通过 Windows Named Pipe / Unix Socket 与特权服务通信(最小 HTTP/1.1 实现)

#[cfg(windows)]
use std::fs;
use std::io::{Read, Write};
use std::path::PathBuf;
use std::time::Duration;
use serde_json::{json, Value};
use crate::paths;

const EXPECTED_API_VERSION: &str = "1.1.0";
const SERVICE_NAME: &str = "RoverService";

pub fn socket_path() -> String {
    if cfg!(windows) {
        "\\\\.\\pipe\\roverservice".to_string()
    } else {
        "/var/run/roverservice.sock".to_string()
    }
}

pub fn target_dir() -> PathBuf {
    if cfg!(windows) {
        PathBuf::from(std::env::var("ProgramFiles").unwrap_or_else(|_| "C:\\Program Files".into()))
            .join("Rover")
            .join("Helper")
    } else {
        PathBuf::from("/Library/PrivilegedHelperTools")
    }
}

pub fn target_path() -> PathBuf {
    let name = if cfg!(windows) { "roverservice.exe" } else { "roverservice" };
    target_dir().join(name)
}

pub fn is_supported() -> bool {
    cfg!(windows) || cfg!(target_os = "macos")
}

pub fn is_installed() -> bool {
    is_supported() && target_path().exists()
}

#[cfg(windows)]
pub fn is_service_loaded() -> bool {
    use std::ffi::c_void;

    #[repr(C)]
    struct ServiceStatus {
        dw_service_type: u32,
        dw_current_state: u32,
        dw_controls_accepted: u32,
        dw_win32_exit_code: u32,
        dw_service_specific_exit_code: u32,
        dw_check_point: u32,
        dw_wait_hint: u32,
    }

    const SC_MANAGER_CONNECT: u32 = 0x0001;
    const SERVICE_QUERY_STATUS: u32 = 0x0004;
    const SERVICE_RUNNING: u32 = 0x0004;

    #[link(name = "advapi32")]
    extern "system" {
        fn OpenSCManagerW(
            machine_name: *const u16,
            database_name: *const u16,
            desired_access: u32,
        ) -> *mut c_void;
        fn OpenServiceW(
            sc_manager: *mut c_void,
            service_name: *const u16,
            desired_access: u32,
        ) -> *mut c_void;
        fn QueryServiceStatus(service: *mut c_void, status: *mut ServiceStatus) -> i32;
        fn CloseServiceHandle(handle: *mut c_void) -> i32;
    }

    fn wide(s: &str) -> Vec<u16> {
        s.encode_utf16().chain(std::iter::once(0)).collect()
    }

    // 直接用 Win32 API 查询服务状态,避免启动 sc.exe 子进程:
    // 发布版为 GUI 子系统,子进程会弹出黑色控制台窗口并拖慢启动数秒。
    unsafe {
        let scm = OpenSCManagerW(std::ptr::null(), std::ptr::null(), SC_MANAGER_CONNECT);
        if scm.is_null() {
            return false;
        }
        let name = wide(SERVICE_NAME);
        let service = OpenServiceW(scm, name.as_ptr(), SERVICE_QUERY_STATUS);
        if service.is_null() {
            CloseServiceHandle(scm);
            return false;
        }
        let mut status: ServiceStatus = std::mem::zeroed();
        let ok = QueryServiceStatus(service, &mut status) != 0;
        CloseServiceHandle(service);
        CloseServiceHandle(scm);
        ok && status.dw_current_state == SERVICE_RUNNING
    }
}

#[cfg(not(windows))]
pub fn is_service_loaded() -> bool {
    if !is_supported() {
        return false;
    }
    std::path::Path::new("/Library/LaunchDaemons/RoverService.plist").exists()
}

/// 连接到 RoverService
fn connect() -> std::io::Result<Box<dyn ReadWrite>> {
    #[cfg(windows)]
    {
        let file = fs::OpenOptions::new().read(true).write(true)
            .open(socket_path())?;
        Ok(Box::new(file))
    }
    #[cfg(unix)]
    {
        let stream = std::os::unix::net::UnixStream::connect(socket_path())?;
        Ok(Box::new(stream))
    }
}

trait ReadWrite: Read + Write {}
impl<T: Read + Write> ReadWrite for T {}

/// 解析 HTTP 响应,返回 (status_code, body)
fn parse_http_response(raw: &[u8]) -> Result<(u16, Vec<u8>), String> {
    let text = String::from_utf8_lossy(raw);
    let header_end = text.find("\r\n\r\n")
        .ok_or_else(|| "Invalid HTTP response: no header terminator".to_string())?;
    let header_part = &text[..header_end];
    let mut lines = header_part.lines();
    let status_line = lines.next().ok_or("Empty HTTP response")?;
    let status: u16 = status_line.split_whitespace().nth(1)
        .and_then(|s| s.parse().ok())
        .ok_or_else(|| format!("Invalid status line: {}", status_line))?;
    let mut content_length: Option<usize> = None;
    for line in lines {
        let lower = line.to_lowercase();
        if let Some(v) = lower.strip_prefix("content-length:") {
            content_length = v.trim().parse().ok();
        }
    }
    let body_start = header_end + 4;
    let body = raw[body_start.min(raw.len())..].to_vec();
    match content_length {
        Some(_len) => {
            // 继续读取直到取满 content-length
            Ok((status, body))
        }
        None => Ok((status, body)),
    }
}

/// 发送 HTTP 请求到 RoverService(阻塞 + tokio 超时控制)
pub async fn request(method: &str, endpoint: &str, body: Option<&Value>, timeout_ms: u64) -> Result<Value, String> {
    let method = method.to_string();
    let endpoint = endpoint.to_string();
    let body = body.cloned();

    let fut = tokio::task::spawn_blocking(move || -> Result<Value, String> {
        let mut conn = connect().map_err(|e| format!("Failed to connect to RoverService: {}", e))?;
        let body_bytes = body
            .map(|b| serde_json::to_vec(&b).unwrap_or_default())
            .unwrap_or_default();
        let req = format!(
            "{} {} HTTP/1.1\r\nHost: roverservice\r\nContent-Type: application/json\r\nConnection: close\r\nContent-Length: {}\r\n\r\n",
            method, endpoint, body_bytes.len()
        );
        conn.write_all(req.as_bytes()).map_err(|e| e.to_string())?;
        conn.write_all(&body_bytes).map_err(|e| e.to_string())?;
        conn.flush().ok();

        let mut raw = Vec::new();
        conn.read_to_end(&mut raw).map_err(|e| format!("Read error: {}", e))?;
        let (status, body) = parse_http_response(&raw)?;
        if status != 200 {
            // 保留服务端返回的具体错误信息(如 409 的 "sing-box is already running"),
            // core_controller 需要据此识别可重试场景。
            let parsed_body: Option<Value> = serde_json::from_slice(&body).ok();
            let detail = parsed_body.as_ref()
                .and_then(|v| {
                    v.get("message").and_then(|m| m.as_str())
                        .filter(|s| !s.is_empty())
                        .or_else(|| v.get("error").and_then(|e| e.as_str()).filter(|s| !s.is_empty()))
                })
                .map(|s| s.to_string())
                .unwrap_or_else(|| String::from_utf8_lossy(&body).trim().to_string());
            return Err(if detail.is_empty() {
                format!("HTTP status {}", status)
            } else {
                format!("HTTP status {}: {}", status, detail)
            });
        }
        serde_json::from_slice(&body).map_err(|e| format!("Failed to parse response: {} | raw: {}", e, String::from_utf8_lossy(&body)))
    });

    match tokio::time::timeout(Duration::from_millis(timeout_ms), fut).await {
        Ok(Ok(result)) => result,
        Ok(Err(e)) => Err(format!("Task error: {}", e)),
        Err(_) => Err("Request timeout".to_string()),
    }
}

/// 标准响应包装:{ success, data?, error? }
pub async fn api_request(method: &str, endpoint: &str, body: Option<&Value>, timeout_ms: u64) -> Value {
    match request(method, endpoint, body, timeout_ms).await {
        Ok(mut resp) => {
            if resp.get("success").is_none() {
                if let Some(obj) = resp.as_object_mut() {
                    obj.insert("success".into(), json!(true));
                }
            }
            resp
        }
        Err(e) => json!({ "success": false, "error": e }),
    }
}

fn version_compare(a: &str, b: &str) -> std::cmp::Ordering {
    let pa: Vec<u32> = a.split('.').filter_map(|s| s.parse().ok()).collect();
    let pb: Vec<u32> = b.split('.').filter_map(|s| s.parse().ok()).collect();
    let len = pa.len().max(pb.len());
    for i in 0..len {
        let na = pa.get(i).copied().unwrap_or(0);
        let nb = pb.get(i).copied().unwrap_or(0);
        if na > nb { return std::cmp::Ordering::Greater; }
        if na < nb { return std::cmp::Ordering::Less; }
    }
    std::cmp::Ordering::Equal
}

pub fn is_version_sufficient_sync(version: &str) -> bool {
    version_compare(version, EXPECTED_API_VERSION) != std::cmp::Ordering::Less
}

// ============ API 封装 ============

pub async fn get_status() -> Value {
    api_request("GET", "/status", None, 10000).await
}

pub async fn get_singbox_status() -> Value {
    api_request("GET", "/singbox/status", None, 10000).await
}

pub async fn start_singbox(config_path: &str, binary_path: &str) -> Value {
    api_request("POST", "/singbox/start", Some(&json!({
        "configPath": config_path,
        "binaryPath": binary_path,
    })), 60000).await
}

pub async fn stop_singbox() -> Value {
    api_request("POST", "/singbox/stop", None, 5000).await
}

pub async fn kill_process(pid: u32, force: bool) -> Value {
    api_request("POST", "/processes/kill", Some(&json!({"pid": pid, "force": force})), 10000).await
}

pub async fn start_dns_server(address: &str, cert_dir: &str, enable_log: bool) -> Value {
    api_request("POST", "/dns/start", Some(&json!({
        "address": address,
        "cert_dir": cert_dir,
        "enable_log": enable_log,
    })), 15000).await
}

pub async fn stop_dns_server() -> Value {
    api_request("POST", "/dns/stop", Some(&json!({})), 15000).await
}

pub async fn get_dns_status() -> Value {
    api_request("GET", "/dns/status", None, 5000).await
}

pub async fn get_installation_status() -> Value {
    let mut status = json!({
        "platform": std::env::consts::OS,
        "supported": is_supported(),
        "socketAvailable": false,
        "binaryInstalled": false,
        "serviceLoaded": false,
        "running": false,
    });
    if !is_supported() {
        return status;
    }
    status["binaryInstalled"] = json!(is_installed());
    status["serviceLoaded"] = json!(is_service_loaded());

    let resp = get_status().await;
    if resp["success"].as_bool().unwrap_or(false) && !resp["data"].is_null() {
        status["socketAvailable"] = json!(true);
        status["running"] = json!(true);
        status["pid"] = resp["data"]["pid"].clone();
        status["version"] = resp["data"]["version"].clone();
        let version = resp["data"]["version"].as_str().unwrap_or("");
        status["needsUpgrade"] = json!(!is_version_sufficient_sync(version));

        let singbox_resp = get_singbox_status().await;
        if singbox_resp["success"].as_bool().unwrap_or(false) && !singbox_resp["data"].is_null() {
            status["singboxRunning"] = singbox_resp["data"]["running"].clone();
            status["singboxPid"] = singbox_resp["data"]["pid"].clone();
            status["singboxStartTime"] = singbox_resp["data"]["startTime"].clone();
        } else {
            status["singboxRunning"] = json!(false);
        }
    }
    status
}

// ============ 安装/卸载(Windows 提权) ============

#[cfg(windows)]
fn run_elevated(script_content: &str, kind: &str) -> Value {
    let temp_dir = std::env::var("TEMP").unwrap_or_else(|_| "C:\\Temp".into());
    let temp_script = std::path::Path::new(&temp_dir).join(format!("rover-{}-{}.ps1", kind, std::process::id()));
    if fs::write(&temp_script, script_content).is_err() {
        return json!({"success": false, "error": "Failed to write temp script"});
    }
    let elevate_cmd = format!(
        "Start-Process powershell -ArgumentList '-ExecutionPolicy Bypass -File \"{}\"' -Verb RunAs -Wait",
        temp_script.display()
    );
    let result = std::process::Command::new("powershell")
        .args(["-Command", &elevate_cmd])
        .creation_flags(0x08000000) // CREATE_NO_WINDOW
        .output();
    let _ = fs::remove_file(&temp_script);
    match result {
        Ok(out) if out.status.code() == Some(0) => json!({"success": true}),
        Ok(out) => {
            let stderr = String::from_utf8_lossy(&out.stderr).to_string();
            let is_user_canceled = stderr.contains("InvalidOperationException")
                || stderr.contains("FullyQualifiedErrorId : InvalidOperationException")
                || (out.status.code() == Some(1) && stderr.contains("CategoryInfo") && stderr.contains("Start-Process"));
            if is_user_canceled {
                json!({"success": false, "isUserCanceled": true})
            } else {
                json!({"success": false, "error": if stderr.is_empty() { "Operation failed".into() } else { stderr }})
            }
        }
        Err(e) => json!({"success": false, "error": e.to_string()}),
    }
}

#[cfg(windows)]
fn run_elevated_win(script_content: &str, kind: &str) -> Value {
    run_elevated(script_content, kind)
}

#[cfg(not(windows))]
fn run_elevated_win(script_content: &str, kind: &str) -> Value {
    let _ = (script_content, kind);
    json!({"success": false, "error": "Unsupported platform"})
}

pub async fn install_helper() -> Value {
    if !is_supported() {
        return json!({"success": false, "error": "RoverService is not supported on this platform"});
    }
    let source = paths::builtin_resources_path().join(if cfg!(windows) { "roverservice.exe" } else { "roverservice" });
    if !source.exists() {
        return json!({"success": false, "error": "RoverService binary not found. Please build it first."});
    }
    if cfg!(windows) {
        let script = format!(
            "$ErrorActionPreference = 'Stop'\nif (-not (Test-Path \"{}\")) {{ New-Item -ItemType Directory -Path \"{}\" -Force | Out-Null }}\nCopy-Item -Path \"{}\" -Destination \"{}\" -Force\nStart-Process -FilePath \"{}\" -ArgumentList \"install\" -Wait -NoNewWindow\nWrite-Host \"Installation completed successfully\"\n",
            target_dir().display(),
            target_dir().display(),
            source.display(),
            target_path().display(),
            target_path().display()
        );
        run_elevated_win(&script, "install")
    } else {
        json!({"success": false, "error": "Use macOS install flow"})
    }
}

pub async fn uninstall_helper() -> Value {
    if !is_supported() {
        return json!({"success": false, "error": "RoverService is not supported on this platform"});
    }
    if cfg!(windows) {
        let script = format!(
            "$ErrorActionPreference = 'SilentlyContinue'\nif (Test-Path \"{}\") {{ $proc = Start-Process -FilePath \"{}\" -ArgumentList \"uninstall\" -Wait -NoNewWindow -PassThru }}\nsc stop {} 2>$null\nStart-Sleep -Seconds 2\ntaskkill /F /IM roverservice.exe /T 2>$null\nStart-Sleep -Seconds 1\nsc delete {} 2>$null\nRemove-Item -Path \"{}\" -Force -ErrorAction SilentlyContinue\nRemove-Item -Path \"{}\" -Force -Recurse -ErrorAction SilentlyContinue\nWrite-Host \"Uninstallation completed successfully\"\n",
            target_path().display(),
            target_path().display(),
            SERVICE_NAME,
            SERVICE_NAME,
            target_path().display(),
            target_dir().display()
        );
        run_elevated_win(&script, "uninstall")
    } else {
        json!({"success": false, "error": "Use macOS uninstall flow"})
    }
}

// Windows 创建标志扩展
#[cfg(windows)]
trait CommandExtHelper {
    fn creation_flags(&mut self, flags: u32) -> &mut Self;
}
#[cfg(windows)]
impl CommandExtHelper for std::process::Command {
    fn creation_flags(&mut self, flags: u32) -> &mut Self {
        std::os::windows::process::CommandExt::creation_flags(self, flags);
        self
    }
}
