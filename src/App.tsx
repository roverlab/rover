import React, { Suspense, useState, useEffect } from 'react';
import { Sidebar } from './components/Sidebar';
import { Dashboard } from './pages/Dashboard';
import { ApiProvider } from './contexts/ApiContext';
import { CoreStatusProvider } from './contexts/CoreStatusContext';
import { ThemeProvider } from './contexts/ThemeContext';
import { LanguageSelectModal } from './components/LanguageSelectModal';
import { hasLanguageSelected } from './i18n';

export type Page = 'Dashboard' | 'Proxies' | 'Profiles' | 'Policies' | 'DnsPolicies' | 'RuleProviders' | 'Logs' | 'Connections' | 'Settings';

function LanguageSelectWrapper({ children, onLanguageSelected }: { children: React.ReactNode; onLanguageSelected: () => void }) {
  const [showModal, setShowModal] = useState(false);
  const [checking, setChecking] = useState(true);

  useEffect(() => {
    // 检查数据库中是否有语言设置
    const checkLanguage = async () => {
      try {
        const hasSelected = await hasLanguageSelected();
        console.log('[App] hasLanguageSelected result:', hasSelected);
        if (!hasSelected) {
          console.log('[App] No language setting found, showing modal');
          setShowModal(true);
        } else {
          console.log('[App] Language setting found, skipping modal');
        }
      } catch (e) {
        // 出错时不显示弹窗，使用默认语言
        console.warn('[App] Failed to check language setting:', e);
      } finally {
        setChecking(false);
      }
    };
    checkLanguage();
  }, []);

  const handleClose = () => {
    setShowModal(false);
    onLanguageSelected();
  };

  // 检查中或显示弹窗时，不显示主页面
  if (checking || showModal) {
    return (
      <LanguageSelectModal open={showModal} onClose={handleClose} />
    );
  }

  return <>{children}</>;
}

function ConfigLoaderOverlay() {
  const [loading, setLoading] = useState(false);

  React.useEffect(() => {
    let timeoutId: NodeJS.Timeout;

    const handleStart = () => {
      setLoading(true);
      if (timeoutId) clearTimeout(timeoutId);
    };

    const handleEnd = () => {
      // Ensure the animation is visible for at least 1.0s
      timeoutId = setTimeout(() => setLoading(false), 1000);
    };

    // Use IPC event listeners from main process
    const unsubscribeStart = window.ipcRenderer.onConfigGenerateStart(handleStart);
    const unsubscribeEnd = window.ipcRenderer.onConfigGenerateEnd(handleEnd);

    return () => {
      unsubscribeStart();
      unsubscribeEnd();
      if (timeoutId) clearTimeout(timeoutId);
    };
  }, []);

  return (
    <div className={`absolute left-[227px] top-0 bottom-0 w-[3px] z-[1] transition-opacity duration-300 pointer-events-none overflow-hidden ${loading ? "opacity-100" : "opacity-0"}`}>
      <div className="w-full absolute inset-x-0 animate-scan-down h-[50%] bg-[var(--app-accent-strong)] shadow-[0_0_14px_var(--app-accent-strong)]" />
    </div>
  );
}

// 首屏只加载仪表盘，其余页面按需加载以降低启动内存占用
const MemoizedDashboard = React.memo(Dashboard);
const LazyProxies = React.lazy(() => import('./pages/Proxies').then((m) => ({ default: m.Proxies })));
const LazyProfiles = React.lazy(() => import('./pages/Profiles').then((m) => ({ default: m.Profiles })));
const LazyPolicies = React.lazy(() => import('./pages/Policies').then((m) => ({ default: m.Policies })));
const LazyDnsPolicies = React.lazy(() => import('./pages/DnsPolicies').then((m) => ({ default: m.DnsPolicies })));
const LazyRuleProviders = React.lazy(() => import('./pages/RuleProviders').then((m) => ({ default: m.RuleProviders })));
const LazyLogs = React.lazy(() => import('./pages/Logs').then((m) => ({ default: m.Logs })));
const LazyConnections = React.lazy(() => import('./pages/Connections').then((m) => ({ default: m.Connections })));
const LazySettings = React.lazy(() => import('./pages/Settings').then((m) => ({ default: m.Settings })));

export default function App() {
  const [currentPage, setCurrentPage] = useState<Page>('Dashboard');
  const [proxiesMounted, setProxiesMounted] = useState(false);

  // Proxies 页面首次访问后才挂载，之后用 hidden 保留状态
  useEffect(() => {
    if (currentPage === 'Proxies') setProxiesMounted(true);
  }, [currentPage]);

  // 判断页面是否活跃
  const isPageActive = (pageName: Page) => currentPage === pageName;

  // 主应用内容
  const appContent = (
    <CoreStatusProvider>
    <div className="app-shell relative">
      <div className="window-frame text-[var(--app-text)] font-sans relative">
        <Sidebar currentPage={currentPage} onPageChange={setCurrentPage} />

        <ConfigLoaderOverlay />

        <main className="app-main">
          <div className="flex-1 relative z-10 overflow-hidden flex flex-col min-h-0">
            <Suspense fallback={null}>
            {/* 仪表盘页面：使用 hidden 保留状态，离开后不用销毁 */}
            <div className={isPageActive('Dashboard') ? 'contents' : 'hidden'}>
              <MemoizedDashboard isActive={isPageActive('Dashboard')} />
            </div>
            {/* 代理页面：首次访问后使用 hidden 保留状态 */}
            {proxiesMounted && (
              <div className={isPageActive('Proxies') ? 'contents' : 'hidden'}>
                <LazyProxies isActive={isPageActive('Proxies')} />
              </div>
            )}
            {/* 其他页面条件渲染，切换时卸载以节省内存 */}
            {isPageActive('Profiles') && <LazyProfiles isActive={true} />}
            {isPageActive('Policies') && <LazyPolicies isActive={true} />}
            {isPageActive('DnsPolicies') && <LazyDnsPolicies isActive={true} />}
            {isPageActive('RuleProviders') && <LazyRuleProviders isActive={true} />}
            {isPageActive('Logs') && <LazyLogs isActive={true} />}
            {isPageActive('Connections') && <LazyConnections isActive={true} />}
            {isPageActive('Settings') && <LazySettings isActive={true} />}
            </Suspense>
          </div>
        </main>
      </div>
    </div>
    </CoreStatusProvider>
  );

  return (
    <ThemeProvider>
      <ApiProvider>
        <LanguageSelectWrapper onLanguageSelected={() => {}}>
          {appContent}
        </LanguageSelectWrapper>
      </ApiProvider>
    </ThemeProvider>
  );
}
