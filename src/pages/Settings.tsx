import React, { useState, useEffect } from 'react';
import { Switch } from '../components/ui/Switch';
import { Button } from '../components/ui/Button';
import { Select } from '../components/ui/Field';
import { Input } from '../components/ui/Field';
import { Card, ListRow, SectionHeader } from '../components/ui/Surface';
import { Modal } from '../components/ui/Modal';
import { useTranslation } from 'react-i18next';
import { useApi } from '../contexts/ApiContext';
import { Settings as SettingsIcon, Sliders, Check, Download, Upload, Info, ExternalLink, FileJson } from 'lucide-react';
import { ViewConfigModal } from '../components/ui/ViewConfigModal';
import { useTheme } from '../contexts/ThemeContext';
import { changeLanguage, getCurrentLanguage, getAvailableLanguages } from '../i18n';
import { ChainProxySection } from './Settings/ChainProxySection';
import { DEFAULT_GROUP_RULES, GROUP_RULES, parseGroupRules, upgradeGroupRules } from '../services/global-groups';

interface SettingsProps {
  isActive?: boolean;
}


export function Settings({ isActive = true }: SettingsProps = {}) {
  const { t, i18n } = useTranslation();
  const { apiUrl, apiSecret, setApiUrl, setApiSecret } = useApi();
  const { theme, setTheme } = useTheme();

  // App Settings
  const [lang, setLang] = useState(getCurrentLanguage());
  const availableLanguages = getAvailableLanguages();

  // Core & System Settings
  const [allowLan, setAllowLan] = useState(false);
  const [port, setPort] = useState(7890);
  const [logLevel, setLogLevel] = useState('warn');
  const [isRunning, setIsRunning] = useState(false);

  // Advanced - Custom Proxy Groups

  // 订阅下载 User-Agent
  const [subscriptionUserAgent, setSubscriptionUserAgent] = useState('');

  // 启动时自动打开内核（默认 true）
  const [autoStartProxy, setAutoStartProxy] = useState(true);

  // 轻量模式：退出应用后内核继续在后台运行（默认 true）
  const [lightweightMode, setLightweightMode] = useState(true);

  // IPv6 开关（默认 false）
  const [ipv6, setIpv6] = useState(false);


  // Build info
  const [appVersion, setAppVersion] = useState('v1.0.0');
  const [singboxVersion, setSingboxVersion] = useState('sing-box 1.8.0');
  const [buildTime, setBuildTime] = useState('');

  // 所有订阅共用的 Surge 风格策略组
  const [groupRulesText, setGroupRulesText] = useState(DEFAULT_GROUP_RULES);
  const [groupRulesError, setGroupRulesError] = useState('');
  const [groupRulesSaved, setGroupRulesSaved] = useState(false);
  const [groupRulesSaving, setGroupRulesSaving] = useState(false);
  const editGroupRules = (text: string) => {
    setGroupRulesText(text);
    setGroupRulesSaved(false);
    setGroupRulesError('');
  };

  // Hosts 配置（数组存储，每行一个元素）
  const [hostsText, setHostsText] = useState('');
  const [hostsSaved, setHostsSaved] = useState(false);

  // TUN 排除地址配置（数组存储，每行一个元素）
  const [tunExcludeAddressText, setTunExcludeAddressText] = useState('');
  const [tunExcludeAddressSaved, setTunExcludeAddressSaved] = useState(false);

  // 链式代理原始 JSON（交给子组件解析）
  const [chainProxyRaw, setChainProxyRaw] = useState('');

  // 配置导出/导入
  const [configExporting, setConfigExporting] = useState(false);
  const [configImporting, setConfigImporting] = useState(false);
  const [configImportError, setConfigImportError] = useState<string | null>(null);
  const [configExportError, setConfigExportError] = useState<string | null>(null);
  const [configImportSuccessModal, setConfigImportSuccessModal] = useState(false);
  const [configImportStep, setConfigImportStep] = useState<string | null>(null);

  // 查看当前配置弹窗
  const [viewConfigOpen, setViewConfigOpen] = useState(false);
  const [viewConfigContent, setViewConfigContent] = useState('');
  const [viewConfigLoading, setViewConfigLoading] = useState(false);
  const [viewConfigCopied, setViewConfigCopied] = useState(false);

  // RoverService 状态 (支持的系统)
  const [roverserviceStatus, setRoverServiceStatus] = useState<{
    platform: string;
    supported: boolean;
    socketAvailable: boolean;
    binaryInstalled: boolean;
    serviceLoaded: boolean;
    running: boolean;
    pid?: number;
    version?: string;
    needsUpgrade?: boolean;
    singboxRunning?: boolean;
    singboxPid?: number;
    singboxStartTime?: number;
  } | null>(null);
  const [roverserviceInstalling, setRoverServiceInstalling] = useState(false);
  const [roverserviceUninstalling, setRoverServiceUninstalling] = useState(false);
  const [roverserviceError, setRoverServiceError] = useState<string | null>(null);
  const [dnsServerStatus, setDnsServerStatus] = useState<{
    running: boolean;
    address?: string;
    cert_path?: string;
  } | null>(null);

  // sing-box 内核状态 (通过 RoverService 查询)
  const [singboxKernelStatus, setSingboxKernelStatus] = useState<{
    running: boolean;
    pid?: number;
    startTime?: number;
  } | null>(null);

  // 数据加载状态
  const [isDataLoaded, setIsDataLoaded] = useState(false);

  const loadSettings = async () => {
    try {
      const allSettings = await window.ipcRenderer.db.getAllSettings();

      const portVal = allSettings['mixed-port'] || '7890';
      const lanVal = allSettings['allow-lan'] || 'false';
      const logVal = allSettings['log-level'] || 'warn';
      const urlVal = allSettings['api-url'] || 'http://127.0.0.1:9090';
      const secretVal = allSettings['api-secret'] || '';
      const subscriptionUserAgentVal = allSettings['subscription-user-agent'] || '';
      const autoStartProxyVal = allSettings['auto-start-proxy'] ?? 'true';
      const lightweightModeVal = allSettings['lightweight-mode'] ?? 'true';
      const ipv6Val = allSettings['ipv6'] ?? 'false';

      setPort(parseInt(portVal, 10) || 7890);
      setAllowLan(lanVal === 'true');
      setLogLevel(logVal === 'warning' ? 'warn' : logVal);
      setApiUrl(urlVal);
      setApiSecret(secretVal);
      setSubscriptionUserAgent(subscriptionUserAgentVal);
      setAutoStartProxy(autoStartProxyVal === 'true');
      setLightweightMode(lightweightModeVal !== 'false');
      setIpv6(ipv6Val === 'true');

      // 全局分组规则
      setGroupRulesText(upgradeGroupRules(allSettings[GROUP_RULES] || DEFAULT_GROUP_RULES));

      // Hosts 配置（数组存储）
      const hostsVal = allSettings['hosts-override'] || '[]';
      try {
        const arr = JSON.parse(hostsVal);
        setHostsText(Array.isArray(arr) ? arr.filter((s: unknown) => typeof s === 'string').join('\n') : '');
      } catch {
        setHostsText('');
      }

      // TUN 排除地址配置（数组存储）
      const tunExcludeVal = allSettings['tun-exclude-address'] || '[]';
      try {
        const arr = JSON.parse(tunExcludeVal);
        setTunExcludeAddressText(Array.isArray(arr) ? arr.filter((s: unknown) => typeof s === 'string').join('\n') : '');
      } catch {
        setTunExcludeAddressText('');
      }

      setChainProxyRaw(allSettings['chain-proxy'] || '');
    } catch (e) {
      console.error(e);
    } finally {
      setIsDataLoaded(true);
    }
  };

  const checkStatus = async () => {
    try {
      const running = await window.ipcRenderer.core.isRunning();
      setIsRunning(running);
    } catch (err: any) {
      console.error('Failed to connect to core API.');
    }
  };

  const loadBuildInfo = async () => {
    try {
      const buildInfo = await window.ipcRenderer.core.getBuildInfo();
      // Display version as: v1.0.2-abc123d format
      const versionDisplay = buildInfo.commitSha && buildInfo.commitSha !== 'local'
        ? `v${buildInfo.appVersion}-${buildInfo.commitSha}`
        : `v${buildInfo.appVersion}`;
      setAppVersion(versionDisplay);
      setSingboxVersion(`sing-box ${buildInfo.singboxVersion}`);
      
      // Format build time to local readable format
      if (buildInfo.buildTime) {
        const date = new Date(buildInfo.buildTime);
        const locale = i18n.language?.startsWith('zh') ? 'zh-CN' : 'en-US';
        const formattedTime = date.toLocaleString(locale, {
          year: 'numeric',
          month: '2-digit',
          day: '2-digit',
          hour: '2-digit',
          minute: '2-digit',
          second: '2-digit',
          hour12: false
        });
        setBuildTime(formattedTime);
      }
    } catch (err: any) {
      console.error('Failed to load build info:', err);
      // Keep default versions on error
    }
  };

  // 加载 RoverService 状态
  const loadRoverServiceStatus = async () => {
    try {
      const status = await window.ipcRenderer.roverservice.getInstallationStatus();
      setRoverServiceStatus(status);

      // 同时加载 DNS server 状态和 sing-box 内核状态
      if (status.running) {
        const [dnsResp, singboxResp] = await Promise.allSettled([
          window.ipcRenderer.roverservice.getDnsStatus(),
          window.ipcRenderer.roverservice.getSingboxStatus(),
        ]);

        // DNS server 状态
        if (dnsResp.status === 'fulfilled' && dnsResp.value.success && dnsResp.value.data) {
          setDnsServerStatus(dnsResp.value.data);
        } else {
          setDnsServerStatus({ running: false });
        }

        // sing-box 内核状态
        if (singboxResp.status === 'fulfilled' && singboxResp.value.success && singboxResp.value.data) {
          setSingboxKernelStatus(singboxResp.value.data);
        } else {
          setSingboxKernelStatus({ running: false });
        }
      } else {
        setDnsServerStatus({ running: false });
        setSingboxKernelStatus({ running: false });
      }
    } catch (err: any) {
      console.error('Failed to load RoverService status:', err);
    }
  };

  // 每次进入设置页时刷新数据
  useEffect(() => {
    if (!isActive) return;
    loadSettings();
    checkStatus();
    loadBuildInfo();
    loadRoverServiceStatus();
    const timer = setInterval(checkStatus, 3000);
    return () => clearInterval(timer);
  }, [isActive]);

  // 导入进度提示
  useEffect(() => {
    const unsub = window.ipcRenderer.onConfigImportStep((step) => setConfigImportStep(step));
    return unsub;
  }, []);

  const handleExportConfig = async () => {
    setConfigExporting(true);
    setConfigExportError(null);
    try {
      const result = await window.ipcRenderer.config.export();
      if (!result.ok) {
        // 用户取消，不显示错误
      }
    } catch (e: any) {
      setConfigExportError(e?.message || t('settings.exportFailed'));
    } finally {
      setConfigExporting(false);
    }
  };

  const handleImportConfig = async () => {
    setConfigImporting(true);
    setConfigImportError(null);
    setConfigImportStep(null);
    try {
      const result = await window.ipcRenderer.config.import();
      if (result.ok) {
        setConfigImportSuccessModal(true);
      }
    } catch (e: any) {
      setConfigImportError(e?.message || t('settings.importFailed'));
    } finally {
      setConfigImporting(false);
      setConfigImportStep(null);
    }
  };

  const configImportStepLabel = (step: string) => {
    const map: Record<string, string> = {
      restoring: t('settings.restoring'),
      downloading: t('settings.downloading'),
      generating: t('settings.generating'),
      done: t('settings.done'),
    };
    return map[step] || step;
  };

  const handleImportSuccessConfirm = () => {
    setConfigImportSuccessModal(false);
    window.location.reload();
  };

  const handleUpdateConfig = async (key: string, value: any) => {
    try {
      // Save to database
      await window.ipcRenderer.db.setSetting(key, value.toString());

      // Update state locally
      if (key === 'allow-lan') setAllowLan(value);
      if (key === 'log-level') setLogLevel(value);
      if (key === 'mixed-port') setPort(value);
      if (key === 'api-url') setApiUrl(value);
      if (key === 'api-secret') setApiSecret(value);
      if (key === 'subscription-user-agent') setSubscriptionUserAgent(value);
      if (key === 'auto-start-proxy') setAutoStartProxy(value);
      if (key === 'lightweight-mode') setLightweightMode(value);
      if (key === 'ipv6') setIpv6(value);

      // 订阅 User-Agent、启动自动打开内核、轻量模式都不影响 config.json，无需重新生成
      if (key === 'subscription-user-agent' || key === 'auto-start-proxy' || key === 'lightweight-mode') return;

      // Regenerate config.json（写入时若内核运行中会自动重启）
      window.ipcRenderer.core.generateConfig();
    } catch (err) {
      console.error('Failed to update config', err);
    }
  };

  const regenerateConfigIfNeeded = async () => {
    window.ipcRenderer.core.generateConfig();
  };

  // 保存全局分组规则（先本地校验正则/格式，再落库并重新生成配置）
  const handleSaveGroupRules = async () => {
    setGroupRulesError('');
    setGroupRulesSaved(false);
    setGroupRulesSaving(true);
    try {
      const text = upgradeGroupRules(groupRulesText);
      parseGroupRules(text);
      const { db, core } = window.ipcRenderer;
      const previous = await db.getSetting(GROUP_RULES, DEFAULT_GROUP_RULES);
      const profiles = await db.getProfiles();
      await db.setSetting(GROUP_RULES, text);
      try {
        if (profiles.length) await core.generateConfig();
      } catch (error) {
        await db.setSetting(GROUP_RULES, previous ?? DEFAULT_GROUP_RULES);
        throw error;
      }
      setGroupRulesText(text);
      setGroupRulesSaved(true);
      setTimeout(() => setGroupRulesSaved(false), 3000);
    } catch (e: any) {
      setGroupRulesError(e?.message || String(e));
    } finally {
      setGroupRulesSaving(false);
    }
  };

  // 保存 Hosts 配置（数组存储，原样保存不修改内容，解析时再处理）
  const handleSaveHosts = async () => {
    const lines = hostsText.split(/\r?\n/);
    await window.ipcRenderer.db.setSetting('hosts-override', JSON.stringify(lines));
    setHostsSaved(true);
    setTimeout(() => setHostsSaved(false), 3000);
    await regenerateConfigIfNeeded();
  };

  // 保存 TUN 排除地址配置（数组存储，原样保存不修改内容，解析时再处理）
  const handleSaveTunExcludeAddress = async () => {
    const lines = tunExcludeAddressText.split(/\r?\n/);
    await window.ipcRenderer.db.setSetting('tun-exclude-address', JSON.stringify(lines));
    setTunExcludeAddressSaved(true);
    setTimeout(() => setTunExcludeAddressSaved(false), 3000);
    await regenerateConfigIfNeeded();
  };

  // RoverService 安装处理
  const handleInstallRoverService = async () => {
    setRoverServiceInstalling(true);
    setRoverServiceError(null);
    try {
      // 不需要传路径，会自动从应用资源目录查找
      const result = await window.ipcRenderer.roverservice.install();
      if (result.success) {
        await loadRoverServiceStatus();

        window.ipcRenderer.core.generateConfig('roverservice-install');
      } else {
        // 用户拒绝安装服务（取消 UAC 提示），不显示错误提示
        if (!result.isUserCanceled) {
          setRoverServiceError(result.error || t('settings.installFailed'));
        }
      }
    } catch (err: any) {
      setRoverServiceError(err.message || t('settings.installFailed'));
    } finally {
      setRoverServiceInstalling(false);
    }
  };

  // RoverService 卸载处理
  const handleUninstallRoverService = async () => {
    setRoverServiceUninstalling(true);
    setRoverServiceError(null);
    try {
      const result = await window.ipcRenderer.roverservice.uninstall();
      if (result.success) {
        // 卸载服务后自动关闭 TUN 模式
        await window.ipcRenderer.db.setSetting('dashboard-tun-mode', 'false');
        // 重新生成配置
        await loadRoverServiceStatus();

        window.ipcRenderer.core.generateConfig('roverservice-install');

      } else {
        // 用户拒绝卸载服务（取消 UAC 提示），不显示错误提示
        if (!result.isUserCanceled) {
          setRoverServiceError(result.error || t('settings.uninstallFailed'));
        }
      }
    } catch (err: any) {
      setRoverServiceError(err.message || t('settings.uninstallFailed'));
    } finally {
      setRoverServiceUninstalling(false);
    }
  };

  // 重新安装 RoverService
  const handleReinstallRoverService = async () => {
    setRoverServiceInstalling(true);
    setRoverServiceError(null);
    try {
      // 先卸载
      const uninstallResult = await window.ipcRenderer.roverservice.uninstall();
      if (!uninstallResult.success) {
        // 卸载失败也继续尝试安装
            console.warn('[RoverService] Uninstall failed, trying reinstall:', uninstallResult.error);
      } 
      // 重新加载状态
      await loadRoverServiceStatus();
      // 再安装
      const installResult = await window.ipcRenderer.roverservice.install();
      if (installResult.success) {
        await loadRoverServiceStatus();

        // 重新生成配置以应用最新的服务状态
        window.ipcRenderer.core.generateConfig('roverservice-install');
      } else {
        // 用户拒绝安装服务（取消 UAC 提示），不显示错误提示
        if (!installResult.isUserCanceled) {
          setRoverServiceError(installResult.error || t('settings.reinstallFailed'));
        }
      }
    } catch (err: any) {
      setRoverServiceError(err.message || t('settings.reinstallFailed'));
    } finally {
      setRoverServiceInstalling(false);
    }
  };

  // Tab 切换
  type SettingsTab = 'basic' | 'advanced' | 'about';
  const [activeTab, setActiveTab] = useState<SettingsTab>('basic');

  // 切换 tab 时刷新系统服务状态
  useEffect(() => {
    if (!isActive) return;
    loadRoverServiceStatus();
  }, [isActive, activeTab]);

  return (
    <div className="page-shell">
        <div className="page-header shrink-0" style={{ WebkitAppRegion: 'drag' } as React.CSSProperties}>
          <div>
            <h1 className="page-title">{t('settings.title')}</h1>
          </div>
          <div className="toolbar" style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}>
          </div>
        </div>

        {!isDataLoaded ? (
          <div className="page-content">
            <div className="flex items-center justify-center h-40">
              <div className="w-6 h-6 border-2 border-[var(--app-text-quaternary)] border-t-transparent rounded-full animate-spin" />
            </div>
          </div>
        ) : null}
        {isDataLoaded && (
        <>
        {/* Tab 导航 - 固定在 page-header 下方 */}
        <div className="shrink-0 px-10 pb-0">
          <div className="settings-tabbar">
            {[
              { id: 'basic' as SettingsTab, label: t('settings.basic'), icon: SettingsIcon },
              { id: 'advanced' as SettingsTab, label: t('settings.advanced'), icon: Sliders },
              { id: 'about' as SettingsTab, label: t('settings.about'), icon: Info },
            ].map(({ id, label, icon: Icon }) => (
              <button
                key={id}
                onClick={() => setActiveTab(id)}
                className={`settings-tabbar-item ${
                  activeTab === id
                    ? 'settings-tabbar-item-active'
                    : ''
                }`}
              >
                <Icon className="w-4 h-4" />
                {label}
              </button>
            ))}
          </div>
        </div>

        <div className="page-content">

        {/* 基础设置 Tab */}
        {activeTab === 'basic' && (
        <div className="max-w-5xl grid grid-cols-1 lg:grid-cols-2 gap-5 items-start">

          {/* 服务端配置 */}
          <div className="space-y-5">
            <Card>
              <SectionHeader>
                <div>
                  <h2 className="settings-card-title">{t('settings.serverConfig')}</h2>
                  <p className="settings-card-subtitle">{t('settings.serverConfigDesc')}</p>
                </div>
              </SectionHeader>
              <div className="panel-section">
                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.port')}</div>
                    <div className="list-row-description">{t('settings.portDesc')}</div>
                  </div>
                  <Input
                    type="number"
                    value={port}
                    onChange={(e) => setPort(Number(e.target.value))}
                    onBlur={() => handleUpdateConfig('mixed-port', port)}
                    className="w-[100px]"
                  />
                </ListRow>

                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.allowLan')}</div>
                    <div className="list-row-description">{t('settings.allowLanDesc')}</div>
                  </div>
                  <Switch
                    checked={allowLan}
                    onCheckedChange={(v) => handleUpdateConfig('allow-lan', v)}
                  />
                </ListRow>

                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.logLevel')}</div>
                    <div className="list-row-description">{t('settings.logLevelDesc')}</div>
                  </div>
                  <Select
                    value={logLevel}
                    onChange={(e) => handleUpdateConfig('log-level', e.target.value)}
                    className="w-[132px]"
                  >
                    <option value="debug">debug</option>
                    <option value="info">info</option>
                    <option value="warn">warn</option>
                    <option value="error">error</option>
                    <option value="fatal">fatal</option>
                  </Select>
                </ListRow>

                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.apiUrl')}</div>
                    <div className="list-row-description">{t('settings.apiUrlDesc')}</div>
                  </div>
                  <Input
                    type="text"
                    value={apiUrl}
                    onChange={(e) => setApiUrl(e.target.value)}
                    onBlur={() => handleUpdateConfig('api-url', apiUrl)}
                    placeholder={t('settings.apiUrlPlaceholder')}
                    className="w-[180px]"
                  />
                </ListRow>

                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.apiSecret')}</div>
                    <div className="list-row-description">{t('settings.apiSecretDesc')}</div>
                  </div>
                  <Input
                    type="password"
                    value={apiSecret}
                    onChange={(e) => setApiSecret(e.target.value)}
                    onBlur={() => handleUpdateConfig('api-secret', apiSecret)}
                    placeholder={t('settings.apiSecretPlaceholder')}
                    className="w-[180px]"
                  />
                </ListRow>

                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.ipv6')}</div>
                    <div className="list-row-description">{t('settings.ipv6Desc')}</div>
                  </div>
                  <Switch
                    checked={ipv6}
                    onCheckedChange={(v) => handleUpdateConfig('ipv6', v)}
                  />
                </ListRow>
              </div>
            </Card>
          </div>

          {/* 应用配置 */}
          <div className="space-y-5">
            <Card>
              <SectionHeader>
                <div>
                  <h2 className="settings-card-title">{t('settings.appConfig')}</h2>
                  <p className="settings-card-subtitle">{t('settings.appConfigDesc')}</p>
                </div>
              </SectionHeader>
              <div className="panel-section">
                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.subscriptionUserAgent')}</div>
                    <div className="list-row-description">{t('settings.subscriptionUserAgentDesc')}</div>
                  </div>
                  <Input
                    type="text"
                    value={subscriptionUserAgent}
                    onChange={(e) => setSubscriptionUserAgent(e.target.value)}
                    onBlur={() => handleUpdateConfig('subscription-user-agent', subscriptionUserAgent)}
                    placeholder={t('settings.subscriptionUaPlaceholder')}
                    className="min-w-[200px] flex-1 max-w-[320px]"
                  />
                </ListRow>

                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.autoStartProxy')}</div>
                    <div className="list-row-description">{t('settings.autoStartProxyDesc')}</div>
                  </div>
                  <Switch
                    checked={autoStartProxy}
                    onCheckedChange={(v) => handleUpdateConfig('auto-start-proxy', v)}
                  />
                </ListRow>

                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.lightweightMode')}</div>
                    <div className="list-row-description">{t('settings.lightweightModeDesc')}</div>
                  </div>
                  <Switch
                    checked={lightweightMode}
                    onCheckedChange={(v) => handleUpdateConfig('lightweight-mode', v)}
                  />
                </ListRow>

                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.themeLabel')}</div>
                    <div className="list-row-description">{t('settings.themeDesc')}</div>
                  </div>
                  <Select
                    value={theme}
                    onChange={(e) => setTheme(e.target.value as 'light' | 'dark')}
                    className="w-[132px]"
                  >
                    <option value="light">{t('settings.themeLight')}</option>
                    <option value="dark">{t('settings.themeDark')}</option>
                  </Select>
                </ListRow>

                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.languageLabel')}</div>
                    <div className="list-row-description">{t('settings.languageDesc')}</div>
                  </div>
                  <Select
                    value={lang}
                    onChange={async (e) => {
                      const newLang = e.target.value;
                      await changeLanguage(newLang);
                      setLang(newLang);
                    }}
                    className="w-[132px]"
                  >
                    {availableLanguages.map((language) => (
                      <option key={language.code} value={language.code}>
                        {language.name}
                      </option>
                    ))}
                  </Select>
                </ListRow>

              </div>
            </Card>
          </div>
        </div>
        )}

        {/* 高级设置 Tab */}
        {activeTab === 'advanced' && (
        <div className="max-w-5xl space-y-5">
            <Card>
              <SectionHeader>
                <div>
                  <h2 className="settings-card-title">{t('settings.advancedSettings')}</h2>
                  <p className="settings-card-subtitle">{t('settings.advancedSettingsDesc')}</p>
                </div>
              </SectionHeader>
              <div className="panel-section">
                <ListRow className="flex-col items-stretch gap-2 py-3">
                  <div>
                    <div className="list-row-title">全局分组</div>
                    <div className="list-row-description">
                      所有订阅共用。按 Surge 风格每行写一个分组，# 开头的行为注释。用 policy-regex-filter 匹配节点名，或在参数前列出引用的组名，以英文逗号分隔。
                      <br />url-test 自动测速，可设 url、interval（秒）和 tolerance（毫秒）；select 手动选择。没有匹配节点的组会自动跳过。
                      <br />默认使用第一个可用分组，支持引用后面定义的分组。模板中的分组均可修改或删除。
                    </div>
                  </div>
                  <div className="w-full">
                    <textarea
                      aria-label="全局分组规则"
                      value={groupRulesText}
                      readOnly={groupRulesSaving}
                      onChange={(e) => editGroupRules(e.target.value)}
                      spellCheck={false}
                      wrap="off"
                      rows={12}
                      className="w-full px-3 py-2 text-[12px] font-mono leading-6 rounded-[10px] resize-y bg-[var(--app-panel)] text-[var(--app-text)] placeholder:text-[var(--app-text-quaternary)] input-field focus:border-[var(--app-stroke-strong)] focus:outline-none"
                    />
                    {groupRulesError && (
                      <div role="alert" className="mt-2 text-[12px] text-[var(--app-danger)] break-all">{groupRulesError}</div>
                    )}
                    <div className="flex items-center gap-2 mt-2 justify-end">
                      {groupRulesSaved && (
                        <span className="inline-flex items-center gap-1 text-[11px] text-[var(--app-success)]">
                          <Check className="w-3 h-3" />
                          {t('settings.saved')}
                        </span>
                      )}
                      <Button
                        variant="secondary"
                        size="sm"
                        disabled={groupRulesSaving}
                        onClick={() => editGroupRules(DEFAULT_GROUP_RULES)}
                      >
                        恢复默认
                      </Button>
                      <Button variant="secondary" size="sm" disabled={groupRulesSaving} onClick={handleSaveGroupRules}>
                        {groupRulesSaving ? '应用中…' : '保存并应用'}
                      </Button>
                    </div>
                  </div>
                </ListRow>


                <ListRow className="flex-col items-stretch gap-2 py-3">
                  <div>
                    <div className="list-row-title">{t('settings.hostsConfig')}</div>
                    <div className="list-row-description">{t('settings.hostsConfigDesc')}</div>
                  </div>
                  <div className="w-full">
                    <textarea
                      value={hostsText}
                      onChange={(e) => setHostsText(e.target.value)}
                      placeholder={t('settings.hostsPlaceholder')}
                      rows={6}
                      className="w-full px-3 py-2 text-[13px] font-mono rounded-[10px] resize-y bg-[var(--app-panel)] text-[var(--app-text)] placeholder:text-[var(--app-text-quaternary)] input-field focus:border-[var(--app-stroke-strong)] focus:outline-none"
                    />
                    <div className="flex items-center gap-2 mt-2 justify-end">
                      {hostsSaved && (
                        <span className="inline-flex items-center gap-1 text-[11px] text-[var(--app-success)]">
                          <Check className="w-3 h-3" />
                          {t('settings.saved')}
                        </span>
                      )}
                      <Button variant="secondary" size="sm" onClick={handleSaveHosts}>
                        {t('actions.save')}
                      </Button>
                    </div>
                  </div>
                </ListRow>

                <ListRow className="flex-col items-stretch gap-2 py-3">
                  <div>
                    <div className="list-row-title">{t('settings.tunExcludeAddress')}</div>
                    <div className="list-row-description">{t('settings.tunExcludeAddressDesc')}</div>
                  </div>
                  <div className="w-full">
                    <textarea
                      value={tunExcludeAddressText}
                      onChange={(e) => setTunExcludeAddressText(e.target.value)}
                      placeholder={t('settings.tunExcludePlaceholder')}
                      rows={6}
                      className="w-full px-3 py-2 text-[13px] font-mono rounded-[10px] resize-y bg-[var(--app-panel)] text-[var(--app-text)] placeholder:text-[var(--app-text-quaternary)] input-field focus:border-[var(--app-stroke-strong)] focus:outline-none"
                    />
                    <div className="flex items-center gap-2 mt-2 justify-end">
                      {tunExcludeAddressSaved && (
                        <span className="inline-flex items-center gap-1 text-[11px] text-[var(--app-success)]">
                          <Check className="w-3 h-3" />
                          {t('settings.saved')}
                        </span>
                      )}
                      <Button variant="secondary" size="sm" onClick={handleSaveTunExcludeAddress}>
                        {t('actions.save')}
                      </Button>
                    </div>
                  </div>
                </ListRow>

                <ChainProxySection initialRaw={chainProxyRaw} />

              </div>
            </Card>
        </div>
        )}

        {/* 关于 Tab */}
        {activeTab === 'about' && (
          <div className="max-w-5xl space-y-5">
            <Card>
              <SectionHeader>
                <div>
                  <h2 className="settings-card-title">{t('settings.aboutSection')}</h2>
                  <p className="settings-card-subtitle">{t('settings.aboutSectionDesc')}</p>
                </div>
              </SectionHeader>
              <div className="panel-section">
                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.appName')}</div>
                    <div className="list-row-description font-medium">Rover</div>
                  </div>
                </ListRow>
                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.appVersion')}</div>
                    <div className="list-row-description">
                      <div className="flex flex-col gap-0.5">
                        <div className="font-medium">{appVersion}</div>
                        {buildTime && <div className="text-xs text-[var(--app-text-quaternary)]">{buildTime}</div>}
                      </div>
                    </div>
                  </div>
                </ListRow>
                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.coreVersion')}</div>
                    <div className="list-row-description">{singboxVersion}</div>
                  </div>
                </ListRow>
                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.currentConfig')}</div>
                    <div className="list-row-description">{t('settings.viewCurrentConfig')}</div>
                  </div>
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={async () => {
                      setViewConfigOpen(true);
                      setViewConfigLoading(true);
                      try {
                        const config = await window.ipcRenderer.core.getActiveConfig();
                        setViewConfigContent(JSON.stringify(config, null, 2));
                      } catch {
                        setViewConfigContent('');
                      } finally {
                        setViewConfigLoading(false);
                      }
                    }}
                  >
                    <FileJson className="w-3.5 h-3.5 mr-1" />
                    {t('settings.viewCurrentConfig')}
                  </Button>
                </ListRow>
                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.projectLink')}</div>
                    <div className="list-row-description">{t('settings.projectLinkDesc')}</div>
                  </div>
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => window.ipcRenderer.core.openExternalUrl('https://github.com/roverlab/rover')}
                  >
                    <ExternalLink className="w-3.5 h-3.5 mr-1" />
                    {t('settings.open')}
                  </Button>
                </ListRow>
                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.userDataPath')}</div>
                    <div className="list-row-description">{t('settings.userDataPathDesc')}</div>
                  </div>
                  <Button variant="secondary" size="sm" onClick={() => window.ipcRenderer.core.openUserDataPath()}>{t('settings.open')}</Button>
                </ListRow>
                <ListRow>
                  <div>
                    <div className="list-row-title">{t('settings.exportImportConfig')}</div>
                    <div className="list-row-description">{t('settings.exportImportConfigDesc')}</div>
                  </div>
                  <div className="flex items-center gap-2">
                    <Button
                      variant="secondary"
                      size="sm"
                      onClick={handleExportConfig}
                      disabled={configExporting}
                    >
                      <Download className="w-3.5 h-3.5 mr-1" />
                      {t('settings.export')}
                    </Button>
                    <Button
                      variant="secondary"
                      size="sm"
                      onClick={handleImportConfig}
                      disabled={configImporting}
                    >
                      <Upload className="w-3.5 h-3.5 mr-1" />
                      {t('settings.import')}
                    </Button>
                    {configImporting && configImportStep && configImportStep !== 'done' && (
                      <span className="text-[12px] text-[var(--app-text-secondary)]">
                        {configImportStepLabel(configImportStep)}
                      </span>
                    )}
                    {(configImportError || configExportError) && (
                      <span className="text-[11px] text-[var(--app-danger)]">{configImportError || configExportError}</span>
                    )}
                  </div>
                </ListRow>
              </div>
            </Card>

            {/* RoverService 管理卡片 */}
            {roverserviceStatus?.supported && (
              <Card>
                <SectionHeader>
                  <div>
                    <h2 className="settings-card-title">{t('settings.serviceSectionTitle')}</h2>
                    <p className="settings-card-subtitle">{t('settings.serviceSectionDesc')}</p>
                  </div>
                </SectionHeader>
                <div className="panel-section">
                  {/* 状态显示 */}
                  <ListRow>
                    <div>
                      <div className="list-row-title">{t('settings.serviceStatus')}</div>
                      <div className="list-row-description">
{roverserviceStatus.running ? (
roverserviceStatus.needsUpgrade ? (
<span className="text-[var(--app-warning)]">
{t('settings.serviceNeedsUpgrade', { version: roverserviceStatus.version ?? 'unknown' })}
</span>
) : (
<span className="text-[var(--app-success)]">
{t('settings.serviceRunningDetail', { pid: roverserviceStatus.pid ?? 0, version: roverserviceStatus.version ?? '' })}
</span>
)
) : roverserviceStatus.binaryInstalled ? (
                          <span className="text-[var(--app-warning)]">{t('settings.serviceInstalledNotRunning')}</span>
                        ) : (
                          <span className="text-[var(--app-text-tertiary)]">{t('settings.serviceNotInstalled')}</span>
                        )}
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      {roverserviceStatus.running ? (
                        <>
                          <Button
                            variant="secondary"
                            size="sm"
                            onClick={handleReinstallRoverService}
                            disabled={roverserviceInstalling}
                          >
                            {roverserviceInstalling ? t('settings.installing') : t('settings.reinstall')}
                          </Button>
                          <Button
                            variant="secondary"
                            size="sm"
                            onClick={handleUninstallRoverService}
                            disabled={roverserviceUninstalling}
                          >
                            {roverserviceUninstalling ? t('settings.uninstalling') : t('settings.uninstall')}
                          </Button>
                        </>
                      ) : roverserviceStatus.binaryInstalled ? (
                        <>
                          <Button
                            variant="secondary"
                            size="sm"
                            onClick={handleReinstallRoverService}
                            disabled={roverserviceInstalling}
                          >
                            {roverserviceInstalling ? t('settings.installing') : t('settings.reinstall')}
                          </Button>
                          <Button
                            variant="secondary"
                            size="sm"
                            onClick={handleUninstallRoverService}
                            disabled={roverserviceUninstalling}
                          >
                            {roverserviceUninstalling ? t('settings.uninstalling') : t('settings.uninstall')}
                          </Button>
                        </>
                      ) : (
                        <Button
                          variant="secondary"
                          size="sm"
                          onClick={handleInstallRoverService}
                          disabled={roverserviceInstalling}
                        >
                          {roverserviceInstalling ? t('settings.installing') : t('settings.install')}
                        </Button>
                      )}
                    </div>
                  </ListRow>

                  {/* sing-box 内核状态 (通过 RoverService) */}
                  {roverserviceStatus.running && singboxKernelStatus && (
                    <ListRow>
                      <div>
                        <div className="list-row-title">{t('settings.kernelStatus')}</div>
                        <div className="list-row-description">
                          {singboxKernelStatus.running ? (
                            <span className="text-[var(--app-success)]">
                              {t('settings.kernelRunningDetail', { pid: singboxKernelStatus.pid ?? 0 })}
                            </span>
                          ) : (
                            <span className="text-[var(--app-text-tertiary)]">{t('settings.kernelStopped')}</span>
                          )}
                        </div>
                      </div>
                    </ListRow>
                  )}

                  {/* DNS Server 状态 */}
                  {roverserviceStatus.running && dnsServerStatus && (
                    <ListRow>
                      <div>
                        <div className="list-row-title">{t('settings.dnsServerStatus')}</div>
                        <div className="list-row-description">
                          {dnsServerStatus.running ? (
                            <span className="text-[var(--app-success)]">
                              {t('settings.dnsServerRunning', { address: dnsServerStatus.address ?? '' })}
                            </span>
                          ) : (
                            <span className="text-[var(--app-text-tertiary)]">{t('settings.dnsServerStopped')}</span>
                          )}
                        </div>
                      </div>
                    </ListRow>
                  )}

                  {/* 错误信息 */}
                  {roverserviceError && (
                    <div className="px-4 py-2 text-[12px] text-[var(--app-danger)] bg-[var(--app-danger-soft)] rounded-lg">
                      {roverserviceError}
                    </div>
                  )}

                  {/* 安装提示 */}
                  {!roverserviceStatus.binaryInstalled && (
                    <div className="px-4 py-2 text-[12px] text-[var(--app-text-secondary)] bg-[var(--app-bg-secondary)] rounded-lg">
                      安装需要管理员权限，请在弹出的对话框中输入密码确认。
                    </div>
                  )}
                </div>
              </Card>
            )}
          </div>
        )}
        </div>
        </>
        )}

      {/* 导入成功引导弹窗 */}
      <Modal
        open={configImportSuccessModal}
        onClose={handleImportSuccessConfirm}
        title={t('settings.configImported')}
        maxWidth="max-w-md"
        contentClassName="p-5"
        footer={<Button onClick={handleImportSuccessConfirm}>{t('common.confirm')}</Button>}
      >
        <p className="text-[13px] text-[var(--app-text-secondary)]">
          {t('settings.configImportedDesc')}
        </p>
      </Modal>

      {/* 查看当前配置弹窗 */}
      <ViewConfigModal
        open={viewConfigOpen}
        onClose={() => setViewConfigOpen(false)}
        title={t('settings.currentConfig')}
        content={viewConfigContent}
        loading={viewConfigLoading}
      />
    </div>
  );
}
