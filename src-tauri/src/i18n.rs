//! 主进程 i18n(与渲染进程共用 locales JSON)
//! 简化实现:编译期内嵌 zh-CN / en 翻译,支持 {placeholder} 插值

use std::collections::HashMap;
use std::sync::Mutex;
use serde_json::Value;

const ZH_CN_JSON: &str = include_str!("../../src/i18n/locales/zh-CN.json");
const EN_JSON: &str = include_str!("../../src/i18n/locales/en.json");

fn load_tree(raw: &str) -> HashMap<String, String> {
    let mut map = HashMap::new();
    if let Ok(v) = serde_json::from_str::<Value>(raw) {
        flatten("", &v, &mut map);
    }
    map
}

fn flatten(prefix: &str, value: &Value, map: &mut HashMap<String, String>) {
    match value {
        Value::Object(obj) => {
            for (k, v) in obj {
                let key = if prefix.is_empty() { k.clone() } else { format!("{}.{}", prefix, k) };
                flatten(&key, v, map);
            }
        }
        Value::String(s) => {
            map.insert(prefix.to_string(), s.clone());
        }
        _ => {}
    }
}

fn interpolate(template: &str, params: Option<&serde_json::Map<String, Value>>) -> String {
    let Some(params) = params else { return template.to_string() };
    let mut result = template.to_string();
    for (k, v) in params {
        let val = match v {
            Value::String(s) => s.clone(),
            other => other.to_string(),
        };
        result = result.replace(&format!("{{{}}}", k), &val);
    }
    result
}

static CURRENT_LANG: Mutex<&'static str> = Mutex::new("zh-CN");
static ZH_MAP: std::sync::OnceLock<HashMap<String, String>> = std::sync::OnceLock::new();
static EN_MAP: std::sync::OnceLock<HashMap<String, String>> = std::sync::OnceLock::new();

fn maps() -> (&'static HashMap<String, String>, &'static HashMap<String, String>) {
    (
        ZH_MAP.get_or_init(|| load_tree(ZH_CN_JSON)),
        EN_MAP.get_or_init(|| load_tree(EN_JSON)),
    )
}

const SUPPORTED: [&str; 7] = ["en", "zh-CN", "zh-TW", "ru", "ko", "fa", "es"];

pub fn set_language(lang: &str) {
    let lng = if SUPPORTED.contains(&lang) { lang } else { "en" };
    *CURRENT_LANG.lock().unwrap() = Box::leak(lng.to_string().into_boxed_str());
}

/// 翻译:zh-TW 等回退到 zh-CN,未命中回退 en,最后返回 key 本身
pub fn t(key: &str) -> String {
    t_with(key, None)
}

pub fn t_with(key: &str, params: Option<&serde_json::Map<String, Value>>) -> String {
    let lang = *CURRENT_LANG.lock().unwrap();
    let (zh, en) = maps();
    let map = match lang {
        "zh-CN" | "zh-TW" | "ru" | "ko" | "fa" | "es" => zh,
        _ => en,
    };
    if let Some(s) = map.get(key) {
        return interpolate(s, params);
    }
    // 回退到另一张表
    let fallback = if std::ptr::eq(map, zh) { en } else { zh };
    if let Some(s) = fallback.get(key) {
        return interpolate(s, params);
    }
    key.to_string()
}
