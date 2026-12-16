//! Tauri 应用入口:窗口、托盘、单实例、开机自启、启动流程

mod backup;
mod clash_rule_set;
mod config_file;
mod core_controller;
mod db;
mod dns;
mod i18n;
mod ipc;
mod logger;
mod network_check;
mod paths;
mod proxy_sys;
mod roverservice;
mod scheduler;
mod service_cache;
mod singbox_log;
mod subscription;

use std::fs;
use serde_json::json;
use tauri::{AppHandle, Emitter, Manager, RunEvent, WindowEvent};
use tauri_plugin_autostart::MacosLauncher;
use tauri_plugin_dialog::DialogExt;
use tauri_plugin_clipboard_manager::ClipboardExt;

use crate::i18n::t;

// ============ 子进程辅助 ============

/// 创建隐藏控制台窗口的子进程命令(Windows GUI 程序直接 spawn 控制台程序会弹出黑框)
pub fn hidden_command(program: impl AsRef<std::ffi::OsStr>) -> std::process::Command {
    let mut cmd = std::process::Command::new(program);
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        cmd.creation_flags(0x08000000); // CREATE_NO_WINDOW
    }
    cmd
}

// ============ shell 打开辅助 ============

pub fn shell_open_path(app: &AppHandle, path: &str) {
    let _ = app;
    #[cfg(windows)]
    {
        let _ = std::process::Command::new("explorer").arg(path).spawn();
    }
    #[cfg(target_os = "macos")]
    {
        let _ = std::process::Command::new("open").arg(path).spawn();
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        let _ = std::process::Command::new("xdg-open").arg(path).spawn();
    }
}

pub fn shell_open_url(app: &AppHandle, url: &str) {
    use tauri_plugin_shell::ShellExt;
    // 保留 shell 插件的 open:capabilities 已授权 shell:allow-open,待整体迁移 opener 后再替换
    #[allow(deprecated)]
    let _ = app.shell().open(url.to_string(), None);
}

// ============ 配置导出/导入(对话框) ============

pub async fn export_config(app: AppHandle) -> Result<serde_json::Value, String> {
    let default_name = format!("rover-config-{}.zip", chrono::Utc::now().format("%Y-%m-%d"));
    let file_path = tokio::task::spawn_blocking(move || {
        app.dialog().file()
            .set_file_name(&default_name)
            .add_filter("zip", &["zip"])
            // 导出必须用保存对话框:pick_file 是"打开"对话框,
            // 要求文件已存在,输入新文件名会报"找不到文件"
            .blocking_save_file()
    })
    .await
    .map_err(|e| e.to_string())?;

    let Some(file_path) = file_path else {
        return Ok(json!({ "ok": false, "path": null }));
    };
    let path_str = file_path.to_string();
    let buffer = backup::create_backup_zip_buffer().await?;
    fs::write(&path_str, buffer).map_err(|e| e.to_string())?;
    logger::info("Config", &format!("[Config] export success: {}", path_str));
    Ok(json!({ "ok": true, "path": path_str }))
}

pub async fn import_config(app: AppHandle) -> Result<serde_json::Value, String> {
    // 事件发送器需在 app 被 move 进 spawn_blocking 之前构建
    let emit_app = app.clone();
    let emit = move |channel: &str, payload: Vec<serde_json::Value>| {
        let _ = emit_app.emit(channel, payload);
    };
    let file_path = tokio::task::spawn_blocking(move || {
        app.dialog().file()
            .add_filter("zip", &["zip"])
            .blocking_pick_file()
    })
    .await
    .map_err(|e| e.to_string())?;
    let Some(file_path) = file_path else {
        return Ok(json!({ "ok": false }));
    };
    let path_str = file_path.to_string();

    backup::restore_from_zip(&path_str).await?;
    scheduler::reset_timers();
    logger::info("Config", &format!("[Config] import success: {}", path_str));

    emit("config-generate-start", vec![]);
    emit("config-import-step", vec![json!("restoring")]);

    // 下载远程订阅
    let profiles = db::get_profiles();
    let remote_ids: Vec<String> = profiles.iter()
        .filter(|p| p["type"].as_str() == Some("remote") && p["url"].as_str().map(|s| !s.is_empty()).unwrap_or(false))
        .map(|p| p["id"].as_str().unwrap_or("").to_string())
        .collect();
    if !remote_ids.is_empty() {
        emit("config-import-step", vec![json!("downloading")]);
        logger::info("Config", &format!("[Config] importing: downloading {} remote profile(s)", remote_ids.len()));
        let mut handles = Vec::new();
        for id in &remote_ids {
            handles.push(tokio::spawn(subscription::download_profile_owned(id.clone())));
        }
        for handle in handles {
            if let Ok(Err(e)) = handle.await {
                logger::warn("Config", &format!("[Config] import: profile download failed: {}", e));
            }
        }
    }

    if !profiles.is_empty() {
        emit("config-import-step", vec![json!("generating")]);
        logger::info("Config", "[Config] import: notify renderer to regenerate global config");
    }
    emit("config-import-step", vec![json!("done")]);
    emit("config-generate-end", vec![]);

    // 通知前端刷新(前端监听 profile-updated / ruleProvider-updated)
    emit("profile-updated", vec![json!("__import__")]);
    Ok(json!({ "ok": true }))
}

// ============ 导入本地配置文件 ============

pub async fn import_local_profile(app: AppHandle) -> Result<serde_json::Value, String> {
    let file_path = tokio::task::spawn_blocking(move || {
        app.dialog().file()
            .add_filter("Config Files", &["yaml", "yml", "json"])
            .add_filter("All Files", &["*"])
            .blocking_pick_file()
    })
    .await
    .map_err(|e| e.to_string())?;
    let Some(file_path) = file_path else {
        return Ok(serde_json::Value::Null);
    };
    let path_str = file_path.to_string();
    let file_name = std::path::Path::new(&path_str)
        .file_name()
        .map(|n| n.to_string_lossy().to_string())
        .unwrap_or_else(|| "profile".to_string());

    let content = fs::read_to_string(&path_str).map_err(|e| e.to_string())?;
    let validated = subscription::validate_profile_content(&content)?;

    let temp_id = format!("{}", chrono::Utc::now().timestamp_millis());
    let saved_path = subscription::save_profile_file(&temp_id, &validated);
    // 订阅名称必须唯一：文件名重复时自动追加序号。
    let name = db::unique_profile_name(&file_name);
    let profile_id = db::add_profile(&json!({
        "name": name,
        "type": "local",
        "path": saved_path.to_string_lossy(),
    }), None)?;

    let final_path = paths::profiles_dir().join(format!("profile_{}", profile_id));
    if saved_path != final_path {
        let _ = fs::rename(&saved_path, &final_path);
        db::update_profile_content(&profile_id, &final_path.to_string_lossy(), None);
    }

    Ok(json!(profile_id))
}

// ============ 托盘 ============

pub fn update_tray_menu(app: &AppHandle) {
    if let Some(tray) = app.tray_by_id("main-tray") {
        let mode = db::get_setting("dashboard-mode", Some("rule")).unwrap_or_else(|| "rule".to_string());
        let mode = if ["rule", "global", "direct"].contains(&mode.as_str()) { mode } else { "rule".to_string() };

        let menu = tauri::menu::MenuBuilder::new(app)
            .item(&tauri::menu::MenuItemBuilder::with_id("tray-show", t("tray.show")).build(app).unwrap())
            .separator()
            .item(&tauri::menu::CheckMenuItemBuilder::with_id("tray-mode-rule", t("tray.modeRule")).checked(mode == "rule").build(app).unwrap())
            .item(&tauri::menu::CheckMenuItemBuilder::with_id("tray-mode-global", t("tray.modeGlobal")).checked(mode == "global").build(app).unwrap())
            .item(&tauri::menu::CheckMenuItemBuilder::with_id("tray-mode-direct", t("tray.modeDirect")).checked(mode == "direct").build(app).unwrap())
            .separator()
            .item(&tauri::menu::MenuItemBuilder::with_id("tray-copy-env", t("tray.copyEnv")).build(app).unwrap())
            .separator()
            .item(&tauri::menu::MenuItemBuilder::with_id("tray-quit", t("tray.quit")).build(app).unwrap())
            .build()
            .expect("build tray menu");
        let _ = tray.set_menu(Some(menu));
        let _ = tray.set_tooltip(Some(t("tray.tooltip")));
    }
}

fn setup_tray(app: &AppHandle) -> tauri::Result<()> {
    use tauri::menu::{CheckMenuItemBuilder, MenuItemBuilder, MenuBuilder};
    use tauri::tray::TrayIconBuilder;

    let mode = db::get_setting("dashboard-mode", Some("rule")).unwrap_or_else(|| "rule".to_string());
    let is = |m: &str| mode == m;

    let menu = MenuBuilder::new(app)
        .item(&MenuItemBuilder::with_id("tray-show", t("tray.show")).build(app)?)
        .separator()
        .item(&CheckMenuItemBuilder::with_id("tray-mode-rule", t("tray.modeRule")).checked(is("rule")).build(app)?)
        .item(&CheckMenuItemBuilder::with_id("tray-mode-global", t("tray.modeGlobal")).checked(is("global")).build(app)?)
        .item(&CheckMenuItemBuilder::with_id("tray-mode-direct", t("tray.modeDirect")).checked(is("direct")).build(app)?)
        .separator()
        .item(&MenuItemBuilder::with_id("tray-copy-env", t("tray.copyEnv")).build(app)?)
        .separator()
        .item(&MenuItemBuilder::with_id("tray-quit", t("tray.quit")).build(app)?)
        .build()?;

    let tray_icon_path = if cfg!(dev) {
        // 开发环境使用项目根 public 目录的图标
        paths::builtin_resources_path().parent().map(|p| p.join("public").join("icon.ico"))
            .filter(|p| p.exists())
    } else {
        None
    };

    let mut builder = TrayIconBuilder::with_id("main-tray")
        .menu(&menu)
        .show_menu_on_left_click(true)
        .tooltip(t("tray.tooltip"))
        .on_menu_event(|app, event| {
            let id = event.id().as_ref();
            logger::info("Tray", &format!("menu event: {}", id));
            match id {
                "tray-show" => {
                    if let Some(win) = app.get_webview_window("main") {
                        let _ = win.show();
                        let _ = win.set_focus();
                    }
                }
                "tray-mode-rule" | "tray-mode-global" | "tray-mode-direct" => {
                    let mode = id.trim_start_matches("tray-mode-");
                    // 与 Electron 行为一致:通知前端处理模式切换
                    let _ = app.emit("tray-mode-changed", vec![json!(mode)]);
                }
                "tray-copy-env" => {
                    let settings = db::get_all_settings();
                    let port = settings.get("mixed-port").cloned().unwrap_or_else(|| "7890".to_string());
                    #[cfg(windows)]
                    let env_text = format!(
                        "set http_proxy=http://127.0.0.1:{port}\nset https_proxy=http://127.0.0.1:{port}",
                        port = port
                    );
                    #[cfg(not(windows))]
                    let env_text = format!("export all_proxy=\"http://127.0.0.1:{}\"", port);
                    let _ = app.clipboard().write_text(env_text);
                }
                "tray-quit" => {
                    logger::info("Tray", "Quit from tray...");
                    let app = app.clone();
                    tauri::async_runtime::spawn(async move {
                        handle_app_quit(app).await;
                        std::process::exit(0);
                    });
                }
                _ => {}
            }
        });

    if let Some(icon_path) = tray_icon_path {
        if let Ok(bytes) = std::fs::read(&icon_path) {
            if let Ok(img) = tauri::image::Image::from_bytes(&bytes) {
                builder = builder.icon(img);
            }
        }
    } else if let Some(icon) = app.default_window_icon().cloned() {
        builder = builder.icon(icon);
    }

    builder = builder.on_tray_icon_event(|tray, event| {
        if let tauri::tray::TrayIconEvent::DoubleClick { .. } = event {
            let app = tray.app_handle();
            if let Some(win) = app.get_webview_window("main") {
                let _ = win.show();
                let _ = win.set_focus();
            }
        }
    });

    builder.build(app)?;
    Ok(())
}

// ============ 退出清理 ============

pub async fn handle_app_quit(app: AppHandle) {
    logger::info("AppUtils", "handleAppQuit called");
    scheduler::stop_all();
    if core_controller::is_lightweight_mode_enabled() {
        logger::info("AppUtils", "[AppQuit] 轻量模式已开启，内核继续在后台运行");
    } else {
        let stored = db::get_setting("lightweight-mode", None).unwrap_or_else(|| "<unset>".to_string());
        logger::info("AppUtils", &format!("[AppQuit] 轻量模式已关闭 (lightweight-mode=\"{}\")，停止 sing-box...", stored));
        let _ = core_controller::stop_singbox().await;
        logger::info("AppUtils", "[AppQuit] sing-box stopped");
    }
    let _ = app.exit(0);
}

// ============ Tauri 应用 ============

#[tauri::command]
async fn ipc_command(app: AppHandle, channel: String, args: Vec<serde_json::Value>) -> Result<serde_json::Value, String> {
    ipc::dispatch(app, channel, args).await
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        // .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| {
        //     logger::info("App", "Second instance detected, focusing main window...");
        //     if let Some(win) = app.get_webview_window("main") {
        //         let _ = win.unminimize();
        //         let _ = win.show();
        //         let _ = win.set_focus();
        //     }
        // }))
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_shell::init())
        .plugin(tauri_plugin_clipboard_manager::init())
        .plugin(tauri_plugin_autostart::init(
            MacosLauncher::LaunchAgent,
            None,
        ))
        .invoke_handler(tauri::generate_handler![ipc_command])
        .setup(|app| {
            // 初始化 tokio 运行时上下文(在 setup 中运行 async 逻辑)
            let handle = app.handle().clone();

            logger::init();
            logger::info("Main", "Application started");
            logger::info("Main", &format!("OS: {} {}", std::env::consts::OS, std::env::consts::ARCH));
            logger::info("Main", &format!("User data directory: {}", paths::data_dir().display()));

            // 语言设置
            let lang = db::get_setting("app-language", Some("zh")).unwrap_or_else(|| "zh".to_string());
            let lang = if lang == "zh" { "zh-CN".to_string() } else { lang };
            i18n::set_language(&lang);

            // 同步内置规则集
            match paths::sync_builtin_rulesets_to_user_data() {
                Ok((true, copied, _)) => logger::info("Main", &format!("Rulesets sync complete: {} files copied", copied)),
                Ok((false, _, errors)) => logger::error("Main", &format!("Rulesets sync failed: {}", errors.join(", "))),
                Err(e) => logger::error("Main", &format!("Rulesets sync failed: {}", e)),
            }

            // RoverService 检测
            let installed = service_cache::compute_and_cache();

            // 清理无效关联 + 初始化内核日志行数
            singbox_log::init_initial_line_count();

            // TUN 模式检查
            let tun_enabled = db::get_setting("dashboard-tun-mode", None).map(|s| s == "true").unwrap_or(false);
            logger::info("StartupCheck", &format!("TUN mode: {}, RootService installed: {}", tun_enabled, installed));
            if tun_enabled && !installed {
                logger::warn("StartupCheck", "TUN mode enabled but RootService not installed");
            }

            // 迁移旧配置
            config_file::migrate_config_mode();

            // 托盘
            setup_tray(&handle)?;

            // 显示主窗口由前端首帧渲染完成后触发(core:window:allow-show),
            // 这里仅做兜底,避免前端加载异常时窗口永远不显示。
            let fallback_handle = handle.clone();
            tauri::async_runtime::spawn(async move {
                tokio::time::sleep(std::time::Duration::from_secs(5)).await;
                if let Some(win) = fallback_handle.get_webview_window("main") {
                    if !win.is_visible().unwrap_or(true) {
                        let _ = win.show();
                    }
                }
            });

            // 启动调度器(含订阅更新、规则集更新、日志每日归档/7 天清理)
            logger::info("Main", "Initializing scheduler...");
            scheduler::init(handle.clone());

            // 渲染端首次就绪后先生成全局配置再自动启动，避免加载旧单订阅配置。

            // DNS 服务状态同步
            let h = handle.clone();
            tauri::async_runtime::spawn(async move {
                dns::ensure_rover_dns().await;
                let _ = h;
            });

            logger::info("Main", "Application startup complete");
            Ok(())
        })
        .on_window_event(|window, event| {
            if let WindowEvent::CloseRequested { api, .. } = event {
                // 隐藏到托盘而不是退出
                logger::info("Main", "Window close prevented, hiding instead");
                api.prevent_close();
                let _ = window.hide();
            }
        })
        .build(tauri::generate_context!())
        .expect("error while building tauri application");
    app.run(|_app_handle: &AppHandle, event| {
        match event {
            RunEvent::ExitRequested { code, api, .. } => {
                // 由托盘退出时已做清理;避免意外退出跳过清理
                if code.is_none() {
                    api.prevent_exit();
                }
            }
            _ => {}
        }
    });
}
