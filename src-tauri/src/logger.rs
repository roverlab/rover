//! 统一日志模块:app-YYYY-MM-DD.log,大小轮转 + 备份清理

use std::fs;
use std::io::Write;
use std::path::PathBuf;
use std::sync::Mutex;
use chrono::Local;

#[derive(Clone, Copy, PartialEq, PartialOrd)]
pub enum LogLevel {
    Debug = 0,
    Info = 1,
    Warn = 2,
    Error = 3,
}

impl LogLevel {
    pub fn parse(s: &str) -> LogLevel {
        match s {
            "debug" => LogLevel::Debug,
            "warn" => LogLevel::Warn,
            "error" => LogLevel::Error,
            _ => LogLevel::Info,
        }
    }
    pub fn name(&self) -> &'static str {
        match self {
            LogLevel::Debug => "DEBUG",
            LogLevel::Info => "INFO ",
            LogLevel::Warn => "WARN ",
            LogLevel::Error => "ERROR",
        }
    }
}

const MAX_FILE_SIZE: u64 = 10 * 1024 * 1024;
const MAX_BACKUP_FILES: usize = 5;
const MIN_LEVEL: LogLevel = LogLevel::Info;

struct LoggerState {
    current_file: PathBuf,
    current_size: u64,
}

static STATE: Mutex<Option<LoggerState>> = Mutex::new(None);

pub fn init() {
    let dir = crate::paths::logs_dir();
    let file = log_file_path(&dir);
    let size = fs::metadata(&file).map(|m| m.len()).unwrap_or(0);
    *STATE.lock().unwrap() = Some(LoggerState { current_file: file, current_size: size });
}

fn log_file_path(dir: &PathBuf) -> PathBuf {
    dir.join(format!("app-{}.log", Local::now().format("%Y-%m-%d")))
}

fn check_rotation(state: &mut LoggerState) {
    let dir = crate::paths::logs_dir();
    let today = log_file_path(&dir);
    if today != state.current_file {
        state.current_file = today;
        state.current_size = fs::metadata(&state.current_file).map(|m| m.len()).unwrap_or(0);
    }
    if state.current_size > MAX_FILE_SIZE {
        let timestamp = chrono::Utc::now().to_rfc3339().replace(':', "-").replace('.', "-");
        let rotated = state.current_file.with_file_name(format!(
            "app-{}-{}.log",
            Local::now().format("%Y-%m-%d"),
            timestamp
        ));
        let _ = fs::rename(&state.current_file, rotated);
        state.current_size = 0;
        clean_old_logs(&dir);
    }
}

fn clean_old_logs(dir: &PathBuf) {
    let Ok(entries) = fs::read_dir(dir) else { return };
    let mut files: Vec<_> = entries
        .filter_map(|e| e.ok())
        .map(|e| e.path())
        .filter(|p| {
            p.file_name()
                .map(|n| n.to_string_lossy().starts_with("app-") && n.to_string_lossy().ends_with(".log"))
                .unwrap_or(false)
        })
        .collect();
    files.sort();
    files.reverse();
    for file in files.into_iter().skip(MAX_BACKUP_FILES) {
        let _ = fs::remove_file(file);
    }
}

pub fn log(level: LogLevel, module: &str, message: &str) {
    if level < MIN_LEVEL {
        return;
    }
    let formatted = format!(
        "[{}] [{}] [{}] {}\n",
        Local::now().format("%Y-%m-%d %H:%M:%S%.3f"),
        level.name(),
        module,
        message
    );

    if level == LogLevel::Error {
        eprintln!("{}", formatted.trim());
    } else {
        println!("{}", formatted.trim());
    }

    let mut guard = STATE.lock().unwrap();
    if guard.is_none() {
        init();
    }
    if let Some(state) = guard.as_mut() {
        check_rotation(state);
        if let Ok(mut f) = fs::OpenOptions::new().create(true).append(true).open(&state.current_file) {
            if f.write_all(formatted.as_bytes()).is_ok() {
                state.current_size += formatted.len() as u64;
            }
        }
    }
}

pub fn info(module: &str, msg: &str) {
    log(LogLevel::Info, module, msg);
}
pub fn warn(module: &str, msg: &str) {
    log(LogLevel::Warn, module, msg);
}
pub fn error(module: &str, msg: &str) {
    log(LogLevel::Error, module, msg);
}
pub fn debug(module: &str, msg: &str) {
    log(LogLevel::Debug, module, msg);
}

pub fn get_log_dir() -> String {
    crate::paths::logs_dir().to_string_lossy().to_string()
}

pub fn get_log_files() -> Vec<String> {
    let dir = crate::paths::logs_dir();
    let Ok(entries) = fs::read_dir(&dir) else { return vec![] };
    let mut files: Vec<String> = entries
        .filter_map(|e| e.ok())
        .map(|e| e.path())
        .filter(|p| {
            p.file_name()
                .map(|n| n.to_string_lossy().starts_with("app-") && n.to_string_lossy().ends_with(".log"))
                .unwrap_or(false)
        })
        .map(|p| p.to_string_lossy().to_string())
        .collect();
    files.sort();
    files.reverse();
    files
}

pub fn clear_all_logs() {
    for file in get_log_files() {
        let _ = fs::remove_file(file);
    }
    if let Some(state) = STATE.lock().unwrap().as_mut() {
        state.current_size = 0;
    }
}
