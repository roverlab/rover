//! 统一路径管理模块
//! 所有应用产生的数据都存放在 userData/data 目录下
//! 与 Electron 版保持一致的数据目录:%APPDATA%/roverlab.rover/data

use std::fs;
use std::path::{Path, PathBuf};

/// 获取应用数据根目录 (userData/data)
pub fn data_dir() -> PathBuf {
    let base = dirs::data_dir().unwrap_or_else(|| PathBuf::from("."));
    let data_dir = base.join("roverlab.rover").join("data");
    if !data_dir.exists() {
        let _ = fs::create_dir_all(&data_dir);
    }
    data_dir
}

pub fn db_path() -> PathBuf {
    data_dir().join("database.json")
}

pub fn logs_dir() -> PathBuf {
    let d = data_dir().join("logs");
    if !d.exists() {
        let _ = fs::create_dir_all(&d);
    }
    d
}

pub fn profiles_dir() -> PathBuf {
    let d = data_dir().join("profiles");
    if !d.exists() {
        let _ = fs::create_dir_all(&d);
    }
    d
}

pub fn rulesets_dir() -> PathBuf {
    let d = data_dir().join("rulesets");
    if !d.exists() {
        let _ = fs::create_dir_all(&d);
    }
    d
}

pub fn config_path() -> PathBuf {
    data_dir().join("config.json")
}

pub fn singbox_log_path() -> PathBuf {
    data_dir().join("sing-box.log")
}

/// 内置资源目录 (resources/)
/// 开发环境: 项目根目录/resources(编译期固定,不依赖运行时工作目录)
/// 生产环境: 资源目录/resources (bundle.resources 配置)
pub fn builtin_resources_path() -> PathBuf {
    if cfg!(debug_assertions) {
        // 开发环境: CARGO_MANIFEST_DIR 是编译期确定的 src-tauri 绝对路径,
        // 其上级即项目根,资源目录固定为 <项目根>/resources。
        // 注意不能用 cfg!(dev) —— Rust 没有这个 cfg,它恒为 false。
        let manifest = PathBuf::from(env!("CARGO_MANIFEST_DIR"));
        if let Some(root) = manifest.parent() {
            return root.join("resources");
        }
        return manifest.join("resources");
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(parent) = exe.parent() {
            // NSIS 安装目录下 resources/
            let candidate = parent.join("resources");
            if candidate.exists() {
                return candidate;
            }
        }
    }
    PathBuf::from("resources")
}

/// sing-box 内核路径
pub fn singbox_binary_path() -> PathBuf {
    let binary_name = if cfg!(windows) {
        "sing-box.exe"
    } else {
        "sing-box"
    };
    builtin_resources_path().join(binary_name)
}

/// 将路径转为相对 data 目录的格式(用于数据库存储)
pub fn to_data_relative_path(absolute_path: &str) -> String {
    if absolute_path.is_empty() {
        return absolute_path.to_string();
    }
    let p = Path::new(absolute_path);
    if !p.is_absolute() {
        return absolute_path.to_string();
    }
    let data_dir = data_dir();
    if let Ok(rel) = p.strip_prefix(&data_dir) {
        return rel.to_string_lossy().replace('\\', "/");
    }
    absolute_path.to_string()
}

/// 将数据库中的相对路径解析为完整路径
pub fn resolve_data_path(stored_path: &str) -> PathBuf {
    if stored_path.is_empty() {
        return PathBuf::from(stored_path);
    }
    let p = Path::new(stored_path);
    if p.is_absolute() {
        return p.to_path_buf();
    }
    data_dir().join(stored_path)
}

/// 同步内置规则集到用户数据目录
pub fn sync_builtin_rulesets_to_user_data() -> Result<(bool, u32, Vec<String>), String> {
    let builtin_dir = builtin_resources_path().join("rulesets");
    let user_dir = rulesets_dir();
    let mut copied: u32 = 0;
    let mut errors: Vec<String> = Vec::new();

    if !builtin_dir.exists() {
        errors.push(format!("内置规则集目录不存在: {}", builtin_dir.display()));
        return Ok((false, copied, errors));
    }

    fn copy_srs_files(
        src: &Path,
        dest: &Path,
        copied: &mut u32,
        errors: &mut Vec<String>,
    ) -> std::io::Result<()> {
        for entry in fs::read_dir(src)? {
            let entry = entry?;
            let src_path = entry.path();
            let dest_path = dest.join(entry.file_name());
            if src_path.is_dir() {
                if !dest_path.exists() {
                    fs::create_dir_all(&dest_path)?;
                }
                copy_srs_files(&src_path, &dest_path, copied, errors)?;
            } else if src_path.extension().map(|e| e == "srs").unwrap_or(false) {
                let need_copy = match (fs::metadata(&src_path), fs::metadata(&dest_path)) {
                    (Ok(s), Ok(d)) => {
                        s.modified().ok().zip(d.modified().ok())
                            .map(|(sm, dm)| sm > dm || s.len() != d.len())
                            .unwrap_or(true)
                    }
                    _ => true,
                };
                if need_copy {
                    match fs::copy(&src_path, &dest_path) {
                        Ok(_) => *copied += 1,
                        Err(e) => errors.push(format!("复制失败 {}: {}", entry.file_name().to_string_lossy(), e)),
                    }
                }
            }
        }
        Ok(())
    }

    let _ = fs::create_dir_all(&user_dir);
    match copy_srs_files(&builtin_dir, &user_dir, &mut copied, &mut errors) {
        Ok(_) => Ok((true, copied, errors)),
        Err(e) => {
            errors.push(format!("同步规则集失败: {}", e));
            Ok((false, copied, errors))
        }
    }
}
