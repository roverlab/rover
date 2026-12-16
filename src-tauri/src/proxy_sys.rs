//! 系统代理设置(Windows 注册表 / macOS networksetup)

use crate::db;

#[cfg(windows)]
fn run_cmd(args: &[&str]) -> Result<String, String> {
    let output = std::process::Command::new("reg")
        .args(args)
        .creation_flags_win()
        .output()
        .map_err(|e| e.to_string())?;
    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
        let stdout = String::from_utf8_lossy(&output.stdout).trim().to_string();
        return Err(if stderr.is_empty() { stdout } else { stderr });
    }
    Ok(String::from_utf8_lossy(&output.stdout).to_string())
}

#[cfg(windows)]
fn notify_proxy_changed() {
    use std::ffi::c_void;
    #[link(name = "wininet")]
    extern "system" {
        fn InternetSetOptionW(
            h_internet: *mut c_void,
            dw_option: u32,
            lp_buffer: *mut c_void,
            dw_buffer_length: u32,
        ) -> i32;
    }
    const INTERNET_OPTION_SETTINGS_CHANGED: u32 = 39;
    const INTERNET_OPTION_REFRESH: u32 = 37;
    unsafe {
        InternetSetOptionW(std::ptr::null_mut(), INTERNET_OPTION_SETTINGS_CHANGED, std::ptr::null_mut(), 0);
        InternetSetOptionW(std::ptr::null_mut(), INTERNET_OPTION_REFRESH, std::ptr::null_mut(), 0);
    }
}

#[cfg(target_os = "macos")]
fn run(cmd: &str) -> Result<String, String> {
    let output = std::process::Command::new("sh")
        .args(["-c", cmd])
        .output()
        .map_err(|e| e.to_string())?;
    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
        let stdout = String::from_utf8_lossy(&output.stdout).trim().to_string();
        return Err(if stderr.is_empty() { stdout } else { stderr });
    }
    Ok(String::from_utf8_lossy(&output.stdout).to_string())
}

#[cfg(windows)]
trait WinFlags {
    fn creation_flags_win(&mut self) -> &mut Self;
}
#[cfg(windows)]
impl WinFlags for std::process::Command {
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
impl WinFlags for std::process::Command {}

pub async fn set_system_proxy(enable: bool, host: &str) -> Result<(), String> {
    let settings = db::get_all_settings();
    let port: u32 = settings.get("mixed-port")
        .and_then(|s| s.parse().ok())
        .unwrap_or(7890);

    #[cfg(windows)]
    {
        let key = r"HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings";
        if enable {
            run_cmd(&["add", key, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "1", "/f"])?;
            let server = format!("{}:{}", host, port);
            run_cmd(&["add", key, "/v", "ProxyServer", "/t", "REG_SZ", "/d", &server, "/f"])?;
        } else {
            run_cmd(&["add", key, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "0", "/f"])?;
        }
        notify_proxy_changed();
    }
    #[cfg(target_os = "macos")]
    {
        let service = "Wi-Fi";
        let state = if enable { "on" } else { "off" };
        run(&format!("networksetup -setwebproxy \"{}\" {} {}", service, host, port))?;
        run(&format!("networksetup -setsecurewebproxy \"{}\" {} {}", service, host, port))?;
        run(&format!("networksetup -setsocksfirewallproxy \"{}\" {} {}", service, host, port))?;
        run(&format!("networksetup -setwebproxystate \"{}\" {}", service, state))?;
        run(&format!("networksetup -setsecurewebproxystate \"{}\" {}", service, state))?;
        run(&format!("networksetup -setsocksfirewallproxystate \"{}\" {}", service, state))?;
    }
    Ok(())
}

pub async fn get_system_proxy_status() -> bool {
    #[cfg(windows)]
    {
        let key = r"HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings";
        match run_cmd(&["query", key, "/v", "ProxyEnable"]) {
            Ok(stdout) => stdout.to_lowercase().contains("0x1"),
            Err(_) => false,
        }
    }
    #[cfg(not(windows))]
    {
        false
    }
}

/// 获取本机网卡列表(非内部地址,按名称去重,IPv4 优先)
pub fn get_network_interfaces() -> Vec<serde_json::Value> {
    use std::collections::HashMap;
    let mut by_name: HashMap<String, (String, &'static str)> = HashMap::new();
    for iface in if_addrs::get_if_addrs().unwrap_or_default() {
        let ip = iface.ip();
        if ip.is_loopback() {
            continue;
        }
        let family = if ip.is_ipv4() { "IPv4" } else { "IPv6" };
        let entry = by_name.entry(iface.name).or_insert((ip.to_string(), family));
        // 同名网卡优先展示 IPv4
        if entry.1 == "IPv6" && family == "IPv4" {
            *entry = (ip.to_string(), family);
        }
    }
    let mut result: Vec<serde_json::Value> = by_name.into_iter()
        .map(|(name, (address, family))| {
            serde_json::json!({"name": name, "address": address, "family": family})
        })
        .collect();
    result.sort_by(|a, b| {
        a["name"].as_str().unwrap_or("").cmp(b["name"].as_str().unwrap_or(""))
    });
    result
}
