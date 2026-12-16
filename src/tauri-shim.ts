/**
 * Tauri 兼容层 (IPC Shim)
 *
 * 让 Electron 版前端代码(依赖 window.ipcRenderer)无需修改直接运行在 Tauri 上:
 *  - invoke/on/off/send → Tauri 统一命令 ipc_command(channel, args)
 *  - db/core/config/singbox/logger/roverservice 命名空间 API 与 preload.ts 完全一致
 *  - core:generateConfig 在渲染进程本地处理(配置生成逻辑已迁移到 src/services/config-generation.ts)
 *  - WebkitAppRegion: 'drag' 内联样式 → data-tauri-drag-region 属性(MutationObserver)
 *  - 自绘窗口控制按钮(替代 titleBarOverlay)
 *  - profile-updated / ruleProvider-updated → 自动重生成配置(可选重启内核)
 */
import { invoke as tauriInvoke } from '@tauri-apps/api/core';
import { listen as tauriListen, emit as tauriEmit, type UnlistenFn } from '@tauri-apps/api/event';
import { getCurrentWindow } from '@tauri-apps/api/window';

type Listener = (...args: any[]) => void;

// ============ invoke ============

/** Rust ipc_command 的 Err(String) 会以 string reject,统一转成 Error 对象 */
function wrapError(e: unknown): Error {
  if (e instanceof Error) return e;
  return new Error(typeof e === 'string' ? e : JSON.stringify(e));
}

async function ipcInvoke(channel: string, ...args: any[]): Promise<any> {
  // 渲染进程本地处理的通道:配置生成编排逻辑已迁移到渲染进程
  if (channel === 'core:generateConfig') {
    const { generateConfig } = await import('./services/config-generation');
    return generateConfig(args[0]);
  }
  try {
    return await tauriInvoke('ipc_command', { channel, args });
  } catch (e) {
    throw wrapError(e);
  }
}

// ============ 事件监听(on / off) ============

const listenerUnlistenMap = new Map<Listener, UnlistenFn>();
const pendingListeners = new Set<Listener>();

/** 兼容 Electron listener(event, ...data) 签名 */
function makeElectronEvent(): unknown {
  return { sender: null, frameId: -1, id: 0, replyChannel: null };
}

function on(channel: string, listener: Listener): void {
  pendingListeners.add(listener);
  tauriListen(channel, (event) => {
    const payload = event.payload as unknown;
    if (Array.isArray(payload)) {
      listener(makeElectronEvent(), ...payload);
    } else {
      listener(makeElectronEvent(), payload);
    }
  })
    .then((unlisten) => {
      if (pendingListeners.has(listener)) {
        listenerUnlistenMap.set(listener, unlisten);
        pendingListeners.delete(listener);
      } else {
        // listener 已在注册前被 off 移除
        unlisten();
      }
    })
    .catch((e) => {
      pendingListeners.delete(listener);
      console.error(`[tauri-shim] listen "${channel}" failed:`, e);
    });
}

function off(_channel: string, listener: Listener): void {
  const unlisten = listenerUnlistenMap.get(listener);
  if (unlisten) {
    unlisten();
    listenerUnlistenMap.delete(listener);
  } else {
    // listen 尚未完成,on 记录在 pendingListeners 中,tauriListen 完成后自动取消
    pendingListeners.delete(listener);
  }
}

/** 渲染进程向自身广播事件(供 config-generation.ts 等使用) */
async function emitEvent(channel: string, ...args: any[]): Promise<void> {
  try {
    await tauriEmit(channel, args);
  } catch (e) {
    console.error(`[tauri-shim] emit "${channel}" failed:`, e);
  }
}

// ============ 命名空间 API(与 preload.ts 一致) ============

const dbApi = {
  getProfiles: () => ipcInvoke('db:getProfiles'),
  addProfile: (profile: any) => ipcInvoke('db:addProfile', profile),
  deleteProfile: (id: string) => ipcInvoke('db:deleteProfile', id),
  getSetting: (key: string, defaultValue?: string) => ipcInvoke('db:getSetting', key, defaultValue),
  setSetting: (key: string, value: string) => ipcInvoke('db:setSetting', key, value),
  setPolicyFinalOutbound: (value: string) =>
    ipcInvoke('db:setPolicyFinalOutbound', value),
  updateProfileDetails: (id: string, name: string, url: string, updateInterval?: number) =>
    ipcInvoke('db:updateProfileDetails', id, name, url, updateInterval),
  updateProfileInterval: (id: string, updateInterval: number) =>
    ipcInvoke('db:updateProfileInterval', id, updateInterval),
  updateProfilesOrder: (orderedIds: string[]) => ipcInvoke('db:updateProfilesOrder', orderedIds),
  updateProfileContent: (id: string, content: string) => ipcInvoke('db:updateProfileContent', id, content),
  getProfileContent: (id: string) => ipcInvoke('db:getProfileContent', id),
  getAllSettings: () => ipcInvoke('db:getAllSettings'),
  // Rule Providers
  getRuleProviders: () => ipcInvoke('db:getRuleProviders'),
  updateRuleProvider: (id: string, updates: any) => ipcInvoke('db:updateRuleProvider', id, updates),
  deleteRuleProvider: (id: string) => ipcInvoke('db:deleteRuleProvider', id),
  updateRuleProvidersOrder: (orderedIds: string[]) => ipcInvoke('db:updateRuleProvidersOrder', orderedIds),
  // Policies
  getPolicies: () => ipcInvoke('db:getPolicies'),
  addPolicy: (policy: any) => ipcInvoke('db:addPolicy', policy),
  updatePolicy: (id: string, updates: any) => ipcInvoke('db:updatePolicy', id, updates),
  deletePolicy: (id: string) => ipcInvoke('db:deletePolicy', id),
  addPoliciesBatch: (policies: any[], clearFirst?: boolean) =>
    ipcInvoke('db:addPoliciesBatch', policies, clearFirst),
  updatePoliciesOrder: (orders: Array<{ id: string; order: number }>) =>
    ipcInvoke('db:updatePoliciesOrder', orders),
  // 新版数据结构:per-profile 关联(preferred_outbound / preferred_server / preferred_detour)已移除
  // DNS Policies
  getDnsPolicies: () => ipcInvoke('db:getDnsPolicies'),
  addDnsPolicy: (policy: any) => ipcInvoke('db:addDnsPolicy', policy),
  updateDnsPolicy: (id: string, updates: any) => ipcInvoke('db:updateDnsPolicy', id, updates),
  deleteDnsPolicy: (id: string) => ipcInvoke('db:deleteDnsPolicy', id),
  updateDnsPoliciesOrder: (orders: Array<{ id: string; order: number }>) =>
    ipcInvoke('db:updateDnsPoliciesOrder', orders),
  getDnsServers: () => ipcInvoke('db:getDnsServers'),
  getDnsServerRefs: (tag: string) => ipcInvoke('db:getDnsServerRefs', tag),
  addDnsServer: (server: any) => ipcInvoke('db:addDnsServer', server),
  updateDnsServer: (id: string, updates: any) => ipcInvoke('db:updateDnsServer', id, updates),
  deleteDnsServer: (id: string) => ipcInvoke('db:deleteDnsServer', id),
  toggleDnsServerEnabled: (id: string, enabled: boolean) =>
    ipcInvoke('db:toggleDnsServerEnabled', id, enabled),
  updateDnsServersOrder: (orderedIds: string[]) => ipcInvoke('db:updateDnsServersOrder', orderedIds),
  getProfileNodes: (profileId: string) => ipcInvoke('db:getProfileNodes', profileId),
};

const coreApi = {
  start: () => ipcInvoke('core:start'),
  stop: () => ipcInvoke('core:stop'),
  restart: () => ipcInvoke('core:restart'),
  isRunning: () => ipcInvoke('core:isRunning'),
  getStartTime: () => ipcInvoke('core:getStartTime'),
  setSystemProxy: (enable: boolean) => ipcInvoke('core:setSystemProxy', enable),
  getSystemProxyStatus: () => ipcInvoke('core:getSystemProxyStatus'),
  setAutoLaunch: (enable: boolean) => ipcInvoke('core:setAutoLaunch', enable),
  getAutoLaunch: () => ipcInvoke('core:getAutoLaunch'),
  updateProfile: (profileId: string) => ipcInvoke('core:updateProfile', profileId),
  addSubscriptionProfile: (url: string) => ipcInvoke('core:addSubscriptionProfile', url),
  importLocalProfile: () => ipcInvoke('core:importLocalProfile'),
  openUserDataPath: () => ipcInvoke('core:openUserDataPath'),
  openExternalUrl: (url: string) => ipcInvoke('core:openExternalUrl', url),
  getActiveConfig: () => ipcInvoke('core:getActiveConfig'),
  generateConfig: (scene?: string) => ipcInvoke('core:generateConfig', scene),
  isServiceInstalled: () => ipcInvoke('core:isServiceInstalled'),
  updateTrayMenu: () => ipcInvoke('core:updateTrayMenu'),
  getCurrentConfigRules: () => ipcInvoke('core:getCurrentConfigRules'),
  getBuildInfo: () => ipcInvoke('core:getBuildInfo'),
  downloadRuleProvider: (providerId: string) => ipcInvoke('core:downloadRuleProvider', providerId),
  downloadAllRuleProviders: () => ipcInvoke('core:downloadAllRuleProviders'),
  getRuleProviderViewContent: (providerId: string) =>
    ipcInvoke('core:getRuleProviderViewContent', providerId),
  saveRuleProvider: (provider: {
    id?: string;
    name: string;
    url?: string;
    type: string;
    enabled?: boolean;
    rules?: any[];
  }) => ipcInvoke('core:saveRuleProvider', provider),
  getTemplates: () => ipcInvoke('core:getTemplates'),
  getTemplatePolicies: (templatePath: string) => ipcInvoke('core:getTemplatePolicies', templatePath),
  importTemplateComplete: (templatePath: string) =>
    ipcInvoke('core:importTemplateComplete', templatePath),
  getPresetRulesets: () => ipcInvoke('core:getPresetRulesets'),
  getAllRuleSetsGrouped: () => ipcInvoke('core:getAllRuleSetsGrouped'),
  addRuleProvidersFromPreset: (aclIds: string[]) => ipcInvoke('core:addRuleProvidersFromPreset', aclIds),
  getAvailableOutbounds: () => ipcInvoke('core:getAvailableOutbounds'),
  fetchIpThroughProxy: () => ipcInvoke('core:fetchIpThroughProxy'),
  fetchIpDirect: () => ipcInvoke('core:fetchIpDirect'),
  getNetworkInterfaces: () => ipcInvoke('core:getNetworkInterfaces'),
};

const configApi = {
  export: () => ipcInvoke('config:export'),
  import: () => ipcInvoke('config:import'),
};

const singboxApi = {
  getInitialLogLineCount: () => ipcInvoke('singbox:getInitialLogLineCount'),
  readLog: (options?: { fromLine?: number; search?: string; maxResults?: number }) =>
    ipcInvoke('singbox:readLog', options),
  clearLog: () => ipcInvoke('singbox:clearLog'),
};

const loggerApi = {
  getLogDir: () => ipcInvoke('logger:getLogDir'),
  getLogFiles: () => ipcInvoke('logger:getLogFiles'),
  clearAllLogs: () => ipcInvoke('logger:clearAllLogs'),
  log: (level: string, module: string, message: string) =>
    ipcInvoke('logger:log', level, module, message),
  logBatch: (entries: Array<{ level: string; module: string; message: string }>) =>
    ipcInvoke('logger:logBatch', entries),
};

const roverserviceApi = {
  getInstallationStatus: () => ipcInvoke('roverservice:getInstallationStatus'),
  getDnsStatus: () => ipcInvoke('roverservice:getDnsStatus'),
  getSingboxStatus: () => ipcInvoke('roverservice:getSingboxStatus'),
  install: (helperPath?: string) => ipcInvoke('roverservice:install', helperPath),
  uninstall: () => ipcInvoke('roverservice:uninstall'),
};

// ============ window.ipcRenderer ============

const ipcRendererShim = {
  invoke: (channel: string, ...args: any[]) => ipcInvoke(channel, ...args),
  send: (channel: string, ...args: any[]) => {
    void ipcInvoke(channel, ...args).catch((e) =>
      console.error(`[tauri-shim] send "${channel}" failed:`, e)
    );
  },
  on,
  off,
  db: dbApi,
  core: coreApi,
  config: configApi,
  singbox: singboxApi,
  logger: loggerApi,
  roverservice: roverserviceApi,

  onConfigGenerateStart: (callback: () => void): (() => void) => {
    const handler: Listener = () => callback();
    on('config-generate-start', handler);
    return () => off('config-generate-start', handler);
  },
  onConfigGenerateEnd: (callback: () => void): (() => void) => {
    const handler: Listener = () => callback();
    on('config-generate-end', handler);
    return () => off('config-generate-end', handler);
  },
  onConfigImportStep: (callback: (step: string) => void): (() => void) => {
    const handler: Listener = (_event: any, step: string) => callback(step);
    on('config-import-step', handler);
    return () => off('config-import-step', handler);
  },
};

// ============ profile-updated / ruleProvider-updated 联动 ============

// Rust 调度器更新订阅/规则文件后 emit 事件,渲染进程负责重新生成配置
let regenerating = false;
let pendingRegenerate = false;

async function handleSchedulerEvent(): Promise<void> {
  if (regenerating) {
    pendingRegenerate = true;
    return;
  }
  regenerating = true;
  try {
    // 任意来源刷新都重建全局配置；writeConfigFile 已负责按需重启。
    if ((await dbApi.getProfiles()).length) await coreApi.generateConfig();
  } catch (e) {
    console.error('[tauri-shim] Failed to regenerate config after scheduler event:', e);
  } finally {
    regenerating = false;
    if (pendingRegenerate) {
      pendingRegenerate = false;
      void handleSchedulerEvent();
    }
  }
}

// ============ WebkitAppRegion → data-tauri-drag-region 兼容 ============

const DRAG_ATTR = 'data-tauri-drag-region';

function syncDragRegion(el: HTMLElement): void {
  const region = (el.style as any)?.webkitAppRegion ?? (el.style as any)?.appRegion;
  if (region === 'drag') {
    if (!el.hasAttribute(DRAG_ATTR)) el.setAttribute(DRAG_ATTR, '');
  } else if (region === 'no-drag') {
    // no-drag 元素自身不应触发拖拽(Tauri 只检查 target 是否带属性)
    el.removeAttribute(DRAG_ATTR);
  }
}

function scanAllDragRegions(root: ParentNode): void {
  if (root instanceof HTMLElement) syncDragRegion(root);
  if (!(root as Element)?.querySelectorAll) return;
  (root as Element).querySelectorAll<HTMLElement>('*').forEach(syncDragRegion);
}

function setupDragRegionCompat(): void {
  scanAllDragRegions(document.body);
  const observer = new MutationObserver((mutations) => {
    for (const m of mutations) {
      if (m.type === 'attributes' && m.target instanceof HTMLElement) {
        // style 变化
        syncDragRegion(m.target);
      } else if (m.type === 'childList') {
        m.addedNodes.forEach((n) => {
          if (n instanceof HTMLElement) scanAllDragRegions(n);
        });
      }
    }
  });
  observer.observe(document.body, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ['style'],
  });
}

// ============ 窗口控制按钮(替代 titleBarOverlay) ============

const WINDOW_CONTROLS_ID = '__rover-window-controls';
const WINDOW_CONTROLS_STYLE_ID = '__rover-window-controls-style';

// 随 DOM 一起注入,不依赖打包 CSS 的加载/缓存状态;
// 显式 no-drag,避免顶部标题栏拖拽区吞掉鼠标悬停事件。
const WINDOW_CONTROLS_CSS = `
#${WINDOW_CONTROLS_ID} {
  position: fixed;
  top: 0;
  right: 0;
  height: 40px;
  display: flex;
  z-index: 2147483647;
  user-select: none;
  -webkit-user-select: none;
  -webkit-app-region: no-drag;
  app-region: no-drag;
  pointer-events: auto;
}
#${WINDOW_CONTROLS_ID} button {
  width: 45px;
  height: 40px;
  border: none;
  padding: 0;
  margin: 0;
  background-color: transparent;
  color: var(--app-text-secondary, #555);
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  outline: none;
  -webkit-app-region: no-drag;
  app-region: no-drag;
  transition: background-color 150ms ease, color 150ms ease;
}
#${WINDOW_CONTROLS_ID} button svg {
  display: block;
  transition: transform 150ms ease, opacity 150ms ease;
}
#${WINDOW_CONTROLS_ID} button:hover {
  background-color: rgba(128, 128, 128, 0.22);
  color: var(--app-text);
}
#${WINDOW_CONTROLS_ID} button:hover svg {
  transform: scale(1.08);
}
#${WINDOW_CONTROLS_ID} button:active {
  background-color: rgba(128, 128, 128, 0.38);
}
#${WINDOW_CONTROLS_ID} button:active svg {
  transform: scale(0.92);
}
#${WINDOW_CONTROLS_ID} button.win-close:hover {
  background-color: #e81123;
  color: #fff;
}
#${WINDOW_CONTROLS_ID} button.win-close:active {
  background-color: #c50f1f;
  color: #fff;
}
/* 关闭点击反馈:保持按下后的红色状态,给隐藏窗口留出动画时间 */
#${WINDOW_CONTROLS_ID}.is-closing button.win-close,
#${WINDOW_CONTROLS_ID}.is-closing button.win-close:hover {
  background-color: #e81123;
  color: #fff;
}
/* 窗口重新显示/聚焦时的重置态:清除隐藏前残留的悬停/按下样式,禁用过渡,不补播动画 */
#${WINDOW_CONTROLS_ID}.is-resetting button,
#${WINDOW_CONTROLS_ID}.is-resetting button:hover,
#${WINDOW_CONTROLS_ID}.is-resetting button:active,
#${WINDOW_CONTROLS_ID}.is-resetting button.win-close:hover,
#${WINDOW_CONTROLS_ID}.is-resetting button.win-close:active {
  transition: none !important;
  background-color: transparent !important;
  color: var(--app-text-secondary, #555) !important;
}
#${WINDOW_CONTROLS_ID}.is-resetting button svg {
  transition: none !important;
  transform: none !important;
}
`;

function injectWindowControlsStyle(): void {
  if (document.getElementById(WINDOW_CONTROLS_STYLE_ID)) return;
  const style = document.createElement('style');
  style.id = WINDOW_CONTROLS_STYLE_ID;
  style.textContent = WINDOW_CONTROLS_CSS;
  document.head.appendChild(style);
}

function injectWindowControls(): void {
  if (document.getElementById(WINDOW_CONTROLS_ID)) return;
  injectWindowControlsStyle();

  const container = document.createElement('div');
  container.id = WINDOW_CONTROLS_ID;

  const appWindow = getCurrentWindow();

  // 重新显示/聚焦时进入短暂重置态:不播动画,等用户真正移动/按下鼠标后再恢复交互反馈
  const resetVisualState = () => {
    container.classList.remove('is-closing');
    container.classList.add('is-resetting');
    const clearReset = () => {
      if (!container.classList.contains('is-resetting')) return;
      container.classList.remove('is-resetting');
      window.removeEventListener('pointermove', clearReset, true);
      window.removeEventListener('pointerdown', clearReset, true);
    };
    window.addEventListener('pointermove', clearReset, true);
    window.addEventListener('pointerdown', clearReset, true);
  };

  void appWindow.onFocusChanged(({ payload: focused }) => {
    if (focused) resetVisualState();
  }).catch(() => {});

  const makeButton = (label: string, onClick: (btn: HTMLButtonElement) => void, danger = false) => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.title = label;
    btn.setAttribute('aria-label', label);
    if (danger) btn.className = 'win-close';
    btn.addEventListener('click', () => {
      // 重新聚焦后的首次点击:先退出重置态,保证点击反馈动画正常播放
      container.classList.remove('is-resetting');
      btn.blur();
      onClick(btn);
    });
    return btn;
  };

  // 最小化
  const minBtn = makeButton('Minimize', () => void appWindow.minimize());
  minBtn.innerHTML =
    '<svg width="10" height="10" viewBox="0 0 10 10"><path d="M0 5h10" stroke="currentColor" stroke-width="1" fill="none"/></svg>';

  // 最大化/还原
  const maxBtn = makeButton('Maximize', () => void appWindow.toggleMaximize());
  maxBtn.innerHTML =
    '<svg width="10" height="10" viewBox="0 0 10 10"><rect x="0.5" y="0.5" width="9" height="9" stroke="currentColor" stroke-width="1" fill="none"/></svg>';

  // 关闭(与原版行为一致:隐藏到托盘而非退出;先播完点击反馈再隐藏)
  const closeBtn = makeButton('Close', () => {
    if (container.classList.contains('is-closing')) return;
    container.classList.add('is-closing');
    window.setTimeout(() => {
      if (!container.classList.contains('is-closing')) return;
      container.classList.remove('is-closing');
      void appWindow.hide();
    }, 140);
  }, true);
  closeBtn.innerHTML =
    '<svg width="10" height="10" viewBox="0 0 10 10"><path d="M0 0l10 10M10 0L0 10" stroke="currentColor" stroke-width="1" fill="none"/></svg>';

  container.append(minBtn, maxBtn, closeBtn);
  document.body.appendChild(container);
}

// ============ 初始化 ============

/**
 * 全局禁用 WebView 默认右键菜单。
 * 输入框/可编辑元素上保留(右键粘贴等仍有用),其余位置(含各种弹窗)一律屏蔽。
 */
function suppressWebContextMenu(): void {
  document.addEventListener('contextmenu', (e) => {
    const target = e.target as HTMLElement | null;
    if (target?.closest('input, textarea, [contenteditable="true"]')) return;
    e.preventDefault();
  });
}

function init(): void {
  setupDragRegionCompat();
  injectWindowControls();
  suppressWebContextMenu();

  void ipcInvoke('core:takeAutoStart').then(async (start) => {
    if (!start) return;
    await coreApi.generateConfig();
    if (!await coreApi.isRunning()) await coreApi.start();
  }).catch(error => console.error('[Groups] Auto start failed:', error));

  // 订阅刷新和备份恢复均重新聚合全部来源。
  void tauriListen('profile-updated', () => {
    void handleSchedulerEvent();
  });

  void tauriListen('ruleProvider-updated', () => {
    void handleSchedulerEvent();
  });
}

// Electron 使用已有 preload；仅在 Tauri 窗口上挂载兼容层。
if ('__TAURI_INTERNALS__' in window) {
  (window as any).ipcRenderer = ipcRendererShim;
  (window as any).__roverEmitEvent = emitEvent;
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init, { once: true });
  } else {
    init();
  }
}

export { emitEvent };
