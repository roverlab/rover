//! 应用配置导出/导入(zip 备份 database.json)

use std::fs;
use std::io::Write;
use serde_json::{json, Value};
use crate::{logger, paths};

const CONFIG_BACKUP_FORMAT_VERSION: u32 = 1;
const SUPPORTED_FORMAT_VERSIONS: [u32; 1] = [1];
const MANIFEST_APP: &str = "roverlab.rover";

pub async fn create_backup_zip_buffer() -> Result<Vec<u8>, String> {
    let _ = paths::data_dir();
    let db_path = paths::db_path();
    if !db_path.exists() {
        return Err(crate::i18n::t("main.errors.configBackup.dbMissing"));
    }
    let db_content = fs::read_to_string(&db_path).map_err(|e| e.to_string())?;

    let mut app_version = "unknown".to_string();
    let mut singbox_version = "unknown".to_string();
    let build_info_path = paths::builtin_resources_path().join("build.json");
    if let Ok(content) = fs::read_to_string(&build_info_path) {
        if let Ok(info) = serde_json::from_str::<Value>(&content) {
            app_version = info["appVersion"].as_str().unwrap_or("unknown").to_string();
            singbox_version = info["singboxVersion"].as_str().unwrap_or("unknown").to_string();
        }
    }

    let manifest = json!({
        "formatVersion": CONFIG_BACKUP_FORMAT_VERSION,
        "createdAt": chrono::Utc::now().to_rfc3339(),
        "app": MANIFEST_APP,
        "appVersion": app_version,
        "singboxVersion": singbox_version,
    });

    let buf = std::io::Cursor::new(Vec::new());
    let mut zip = zip::ZipWriter::new(buf);
    let options = zip::write::FileOptions::default()
        .compression_method(zip::CompressionMethod::Deflated);
    zip.start_file("manifest.json", options).map_err(|e| e.to_string())?;
    zip.write_all(serde_json::to_string_pretty(&manifest).unwrap_or_default().as_bytes()).map_err(|e| e.to_string())?;
    zip.start_file("database.json", options).map_err(|e| e.to_string())?;
    zip.write_all(db_content.as_bytes()).map_err(|e| e.to_string())?;
    let result = zip.finish().map_err(|e| e.to_string())?;
    logger::info("ConfigBackup", &format!(
        "[Export] created backup zip, formatVersion={}, appVersion={}, singboxVersion={}",
        CONFIG_BACKUP_FORMAT_VERSION, app_version, singbox_version
    ));
    Ok(result.into_inner())
}

pub async fn restore_from_zip(zip_path: &str) -> Result<(), String> {
    let file = fs::File::open(zip_path).map_err(|_| crate::i18n::t("main.errors.configBackup.zipMissing"))?;
    let mut archive = zip::ZipArchive::new(file).map_err(|e| e.to_string())?;

    let mut manifest_raw = String::new();
    {
        let mut manifest_entry = archive.by_name("manifest.json")
            .map_err(|_| crate::i18n::t("main.errors.configBackup.invalidMissingFiles"))?;
        use std::io::Read as _;
        manifest_entry.read_to_string(&mut manifest_raw).map_err(|e| e.to_string())?;
    }
    let mut db_content = String::new();
    {
        let mut db_entry = archive.by_name("database.json")
            .map_err(|_| crate::i18n::t("main.errors.configBackup.invalidMissingFiles"))?;
        use std::io::Read as _;
        db_entry.read_to_string(&mut db_content).map_err(|e| e.to_string())?;
    }

    let manifest: Value = serde_json::from_str(&manifest_raw)
        .map_err(|_| crate::i18n::t("main.errors.configBackup.invalidManifestJson"))?;
    let format_version = manifest["formatVersion"].as_u64()
        .ok_or_else(|| crate::i18n::t("main.errors.configBackup.invalidNoFormatVersion"))? as u32;
    if !SUPPORTED_FORMAT_VERSIONS.contains(&format_version) {
        return Err(format!("Unsupported format version: {}", format_version));
    }
    serde_json::from_str::<Value>(&db_content)
        .map_err(|_| crate::i18n::t("main.errors.configBackup.invalidDatabaseJson"))?;

    let _ = paths::data_dir();
    // 持 DB_LOCK 原子替换,防止导入被并发写回覆盖,也避免半截 JSON 落盘
    crate::db::replace_whole_db(&db_content)?;
    logger::info("ConfigBackup", &format!("[Import] restored database from zip, formatVersion={}", format_version));
    Ok(())
}
