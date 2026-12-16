// IPC 兼容层(必须最先加载,为 window.ipcRenderer 提供统一 API)
import './tauri-shim';
import {createRoot} from 'react-dom/client';
import {flushSync} from 'react-dom';
import App from './App.tsx';
import './index.css';
import { redirectConsole, setupGlobalErrorHandler } from './services/logger';
import { initI18n } from './i18n';
import { getCurrentWindow } from '@tauri-apps/api/window';

// 重定向 console.log/error 到 logger
redirectConsole();

// 设置全局错误处理器，捕获未处理的异常
setupGlobalErrorHandler();

void initI18n().then(() => {
  const root = createRoot(document.getElementById('root')!);
  // 同步提交首帧后再显示窗口,避免冷启动时露出 WebView2 的空白白屏
  flushSync(() => root.render(<App />));
  if ('__TAURI_INTERNALS__' in window) {
    void getCurrentWindow().show().catch(() => {});
  }
});
