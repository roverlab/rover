//! 网络出口 IP 检测

use crate::db;
use serde_json::Value;

const TIMEOUT_MS: u64 = 8000;

pub struct CheckResult {
    pub ip: String,
    pub country: String,
    pub country_code: String,
}

fn has_address_info(country: &str, code: &str) -> bool {
    let c = country.trim();
    let cd = code.trim();
    !c.is_empty() && c != "—" && !cd.is_empty()
}

fn client(proxy_port: Option<u32>) -> reqwest::Client {
    let mut builder = reqwest::Client::builder().timeout(std::time::Duration::from_millis(TIMEOUT_MS));
    if let Some(port) = proxy_port {
        let proxy = reqwest::Proxy::http(format!("http://127.0.0.1:{}", port))
            .or_else(|_| reqwest::Proxy::all(format!("http://127.0.0.1:{}", port)))
            .ok();
        if let Some(p) = proxy {
            builder = builder.proxy(p);
        }
    }
    builder.build().unwrap_or_default()
}

async fn fetch_with_apis(client: reqwest::Client) -> Option<CheckResult> {
    let apis = [
        ("ipapi.co", "https://ipapi.co/json/"),
        ("ipwho.is", "https://ipwho.is/"),
    ];
    let mut fallback: Option<CheckResult> = None;

    for (name, url) in apis {
        let resp = client.get(url).send().await;
        let Ok(resp) = resp else {
            crate::logger::debug("NetworkCheck", &format!("{} request failed", name));
            continue;
        };
        if resp.status().as_u16() != 200 {
            continue;
        }
        let Ok(data) = resp.json::<Value>().await else { continue };
        let ip = data["ip"].as_str().unwrap_or("").to_string();
        if ip.is_empty() {
            continue;
        }
        let country = data["country_name"].as_str()
            .or_else(|| data["country"].as_str())
            .unwrap_or("—").to_string();
        let code = data["country_code"].as_str().unwrap_or("").to_uppercase();
        if has_address_info(&country, &code) {
            let c = if country.is_empty() || country == "—" {
                crate::i18n::t("main.network.unknownCountry")
            } else {
                country
            };
            let cc = if code.is_empty() { "UN".to_string() } else { code };
            return Some(CheckResult { ip, country: c, country_code: cc });
        }
        fallback = Some(CheckResult {
            ip,
            country: crate::i18n::t("main.network.unknownCountry"),
            country_code: if code.is_empty() { "UN".to_string() } else { code },
        });
    }
    fallback
}

fn to_json(r: CheckResult) -> Value {
    serde_json::json!({ "ip": r.ip, "country": r.country, "countryCode": r.country_code })
}

pub async fn fetch_ip_direct() -> Value {
    match fetch_with_apis(client(None)).await {
        Some(r) => to_json(r),
        None => Value::Null,
    }
}

pub async fn fetch_ip_through_proxy() -> Value {
    let settings = db::get_all_settings();
    let port: u32 = settings.get("mixed-port").and_then(|s| s.parse().ok()).unwrap_or(7890);
    match fetch_with_apis(client(Some(port))).await {
        Some(r) => to_json(r),
        None => Value::Null,
    }
}
