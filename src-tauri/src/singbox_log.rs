//! sing-box 内核日志读写

use std::collections::VecDeque;
use std::fs::{self, File};
use std::io::{BufRead, BufReader};
use serde_json::Value;
use crate::paths;

/// 启动时记录的日志行数快照（只显示启动后的日志）
static INITIAL_LINE_COUNT: std::sync::Mutex<usize> = std::sync::Mutex::new(0);

/// 流式统计日志文件总行数（不把整个文件读入内存）
fn count_file_lines(path: &std::path::Path) -> Option<usize> {
    let file = File::open(path).ok()?;
    let mut reader = BufReader::new(file);
    let mut buf: Vec<u8> = Vec::new();
    let mut count = 0usize;
    loop {
        buf.clear();
        match reader.read_until(b'\n', &mut buf) {
            Ok(0) => break,
            Ok(_) => count += 1,
            Err(_) => break,
        }
    }
    Some(count)
}

/// 移除不可打印字符，保留制表符
fn clean_line(line: &str) -> String {
    line.chars().filter(|c| (*c as u32) >= 0x20 || *c == '\t').collect()
}

/// 获取启动时日志行数(应用启动时初始化的行数快照)
pub async fn get_initial_log_line_count() -> Value {
    let path = paths::singbox_log_path();
    let count = count_file_lines(&path).unwrap_or(0);
    serde_json::json!({ "lineCount": count })
}

/// 从后往前读取日志,支持多关键词 AND 搜索
pub async fn read_log(options: &Value) -> Value {
    let path = paths::singbox_log_path();
    if !path.exists() {
        return serde_json::json!({ "lines": [], "totalLines": 0 });
    }

    let from_line = options["fromLine"].as_f64().map(|v| v as usize);
    let search_input = options["search"].as_str().unwrap_or("").trim().to_string();
    let search_words: Vec<String> = if search_input.is_empty() {
        vec![]
    } else {
        search_input.split_whitespace().map(|w| w.to_lowercase()).collect()
    };
    let is_search = !search_words.is_empty();
    let max_results = options["maxResults"]
        .as_f64()
        .map(|v| v as usize)
        .unwrap_or(200)
        .max(1);

    // 第一遍：统计总行数，并检测日志文件是否被清空/重建
    let total_lines = match count_file_lines(&path) {
        Some(n) => n,
        None => return serde_json::json!({ "lines": [], "totalLines": 0, "isSearch": is_search }),
    };

    let initial_line_count = {
        let mut guard = INITIAL_LINE_COUNT.lock().unwrap();
        if total_lines < *guard {
            // 日志文件被清空或重建，启动时的行数快照已失效
            crate::logger::info(
                "SingboxLog",
                &format!(
                    "log file truncated ({} < {}), resetting line snapshot",
                    total_lines, *guard
                ),
            );
            *guard = 0;
        }
        *guard
    };

    let start_line = if is_search {
        initial_line_count
    } else {
        from_line.unwrap_or(initial_line_count).max(initial_line_count)
    };
    if start_line >= total_lines {
        return serde_json::json!({ "lines": [], "totalLines": total_lines, "isSearch": is_search });
    }

    // 第二遍：流式收集启动后的匹配行，只保留最新的 max_results 条
    let mut matched: VecDeque<String> = VecDeque::with_capacity(max_results + 1);
    if let Ok(file) = File::open(&path) {
        let mut reader = BufReader::new(file);
        let mut buf: Vec<u8> = Vec::new();
        let mut index = 0usize;
        loop {
            buf.clear();
            match reader.read_until(b'\n', &mut buf) {
                Ok(0) => break,
                Ok(_) => {}
                Err(_) => break,
            }
            if index >= start_line {
                let raw = String::from_utf8_lossy(&buf);
                let cleaned = clean_line(raw.trim_end_matches(|c| c == '\n' || c == '\r'));
                if !cleaned.trim().is_empty() {
                    let hit = search_words.is_empty() || {
                        let lower = cleaned.to_lowercase();
                        search_words.iter().all(|w| lower.contains(w))
                    };
                    if hit {
                        if matched.len() == max_results {
                            matched.pop_front();
                        }
                        matched.push_back(cleaned);
                    }
                }
            }
            index += 1;
        }
    }

    // 后端返回的日志顺序为从新到旧
    let lines: Vec<String> = matched.into_iter().rev().collect();
    serde_json::json!({ "lines": lines, "totalLines": total_lines, "isSearch": is_search })
}

/// 启动时记录日志行数
pub fn init_initial_line_count() {
    let path = paths::singbox_log_path();
    let count = count_file_lines(&path).unwrap_or(0);
    *INITIAL_LINE_COUNT.lock().unwrap() = count;
    crate::logger::info("Startup", &format!("sing-box log file current line count: {}", count));
}

/// 清空日志
pub async fn clear_log() -> Value {
    let path = paths::singbox_log_path();
    match fs::write(&path, "") {
        Ok(_) => {
            *INITIAL_LINE_COUNT.lock().unwrap() = 0;
            serde_json::json!({ "success": true })
        }
        Err(e) => serde_json::json!({ "success": false, "error": e.to_string() }),
    }
}
