//! RoverService 安装状态缓存(启动时计算一次)

use std::sync::atomic::{AtomicBool, Ordering};
use crate::roverservice;

static CACHED: AtomicBool = AtomicBool::new(false);

pub fn set_cached_is_service_installed(value: bool) {
    CACHED.store(value, Ordering::SeqCst);
}

pub fn is_service_installed_cached() -> bool {
    if !roverservice::is_supported() {
        return false;
    }
    CACHED.load(Ordering::SeqCst)
}

pub fn compute_and_cache() -> bool {
    let binary_installed = roverservice::is_installed();
    let service_running = roverservice::is_service_loaded();
    let installed = binary_installed && service_running;
    set_cached_is_service_installed(installed);
    crate::logger::info("RoverService", &format!(
        "Detection result: binary={}, service running={}",
        binary_installed, service_running
    ));
    installed
}
