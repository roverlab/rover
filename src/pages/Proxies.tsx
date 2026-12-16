import React, { useState, useEffect, useRef, useMemo, useCallback, memo } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { cn } from '../lib/utils';
import { Zap, Search, MoreVertical, RefreshCw, X, ListOrdered, Gauge, ArrowDownAZ, Check, ChevronRight, SearchX, Inbox, Layers } from 'lucide-react';
import { Input } from '../components/ui/input';
import { useApi } from '../contexts/ApiContext';
import { selectProxy, getProxyDelay, fetchProxies } from '../services/api';
import { PROXY_SELECTIONS_SETTING, parseProxySelections } from '../services/global-groups';
import { useNotificationState, NotificationList } from '../components/ui/Notification';
import './Proxies.css';


interface Node {
  name: string;
  type: string;
  delay?: number;
  /** 从 API history 获取的延迟时间（初始化时显示） */
  historyDelay?: number;
  /** 节点所属的组类型（用于判断是否可选） */
  groupType?: string;
}

interface ProxyGroup {
  name: string;
  type: string;
  now: string;
  nodes: Node[];
}

type ViewStyle = 'tabs' | 'list';
type SortBy = 'default' | 'delay' | 'name';
type LayoutDensity = 'loose' | 'normal' | 'compact';
type SizeOption = 'normal' | 'compact' | 'minimal';

interface ProxySettings {
  viewStyle: ViewStyle;
  sortBy: SortBy;
  layoutDensity: LayoutDensity;
  sizeOption: SizeOption;
}

const DEFAULT_SETTINGS: ProxySettings = {
  viewStyle: 'tabs',
  sortBy: 'default',
  layoutDensity: 'normal',
  sizeOption: 'normal'
};

// 独立的节点卡片组件，使用 memo 避免不必要的重渲染
interface NodeCardProps {
  name: string;
  type: string;
  isSelected: boolean;
  isSelectable: boolean;
  delay?: number;
  testState?: 'queued' | 'testing';
  size: SizeOption;
  isList: boolean;
  onSelect: () => void;
  /** URLTest 类型组的当前选择节点名称 */
  currentNode?: string;
  /** 超时文本 */
  timeoutLabel: string;
  /** 搜索模式下所属分组名称 */
  groupLabel?: string;
}

const NodeCard = memo(function NodeCard({
  name,
  type,
  isSelected,
  isSelectable,
  delay,
  testState,
  size,
  isList,
  onSelect,
  currentNode,
  timeoutLabel,
  groupLabel
}: NodeCardProps) {
  // Selector 和 URLTest 类型显示当前选择的节点
  const showCurrentNode = type === 'selector' || type === 'Selector' || type === 'urltest' || type === 'URLTest';
  const hasDelay = delay !== undefined && delay > 0;
  const delayTone = delay === undefined || !delay
    ? 'bad'
    : delay < 200
      ? 'good'
      : delay < 500
        ? 'mid'
        : 'bad';
  const latencyTone = testState === 'testing'
    ? 'testing'
    : testState === 'queued'
      ? 'queued'
      : delayTone;

  return (
    <div
      onClick={onSelect}
      className={cn(
        "proxy-node",
        isList ? "proxy-node--list" : "proxy-node--card",
        !isList && `proxy-node--${size}`,
        isSelectable ? "cursor-pointer proxy-node--selectable" : "cursor-default",
        isSelected ? "proxy-node-selected" : ""
      )}
    >
      <div className="proxy-node-main">
        <div className="proxy-node-head">
          <div className="proxy-node-title">
            {isSelected && (
              <span className="proxy-node-check">
                <Check className="w-2.5 h-2.5" strokeWidth={3} />
              </span>
            )}
            <span className="proxy-node-name" title={name}>{name}</span>
          </div>
        </div>

        <div className="proxy-node-foot">
          <span className="proxy-node-type" title={type}>{type}</span>
          {showCurrentNode && currentNode && (
            <span className="proxy-node-current" title={currentNode}>
              <ChevronRight className="w-3 h-3" />
              {currentNode}
            </span>
          )}
          {groupLabel && (
            <span className="proxy-node-group" title={groupLabel}>
              <Layers className="w-2.5 h-2.5" />
              {groupLabel}
            </span>
          )}
        </div>
      </div>

      {/* 延迟显示 */}
      {(testState || delay !== undefined) ? (
        <div className={cn("proxy-node-latency", `proxy-latency--${latencyTone}`)}>
          {testState === 'testing' ? (
            <RefreshCw className="w-3 h-3 animate-spin" />
          ) : testState === 'queued' ? (
            '···'
          ) : (
            <>
              <span className="proxy-latency-dot" />
              {hasDelay ? `${delay} ms` : timeoutLabel}
            </>
          )}
        </div>
      ) : null}
    </div>
  );
});

interface ProxiesProps {
  isActive?: boolean;
}

export function Proxies({ isActive = true }: ProxiesProps) {
const { t } = useTranslation();
const { apiUrl, apiSecret } = useApi();
  const { notifications, addNotification, removeNotification } = useNotificationState();
  const [groups, setGroups] = useState<ProxyGroup[]>([]);
  const [activeTab, setActiveTab] = useState<string>('');
  const [selectedNodes, setSelectedNodes] = useState<Record<string, string>>({});
  const [initialLoading, setInitialLoading] = useState(true); // 仅用于首次加载
  const [nodeTestState, setNodeTestState] = useState<Record<string, 'queued' | 'testing'>>({});
  const [nodeDelays, setNodeDelays] = useState<Record<string, number>>({});
  
  const [settings, setSettings] = useState<ProxySettings>(DEFAULT_SETTINGS);

  const [showTabsPopup, setShowTabsPopup] = useState(false);
  const tabsScrollRef = useRef<HTMLDivElement>(null);
  const tabDragRef = useRef({
    pointerId: -1,
    startX: 0,
    startScrollLeft: 0,
    dragging: false,
  });
  const suppressTabClickRef = useRef(false);
  const [isDraggingTabs, setIsDraggingTabs] = useState(false);
  const [tabScrollEdges, setTabScrollEdges] = useState({ left: false, right: false, scrollable: false });

  // 搜索相关状态（输入框常驻，存在搜索词时进入搜索模式，避免布局跳动）
  const [searchQuery, setSearchQuery] = useState('');
  const isSearchMode = searchQuery.trim().length > 0;

  const testQueueRef = useRef<Node[]>([]);
  const testingCountRef = useRef(0);
  const switchingRef = useRef(false); // 用于防止切换时被轮询覆盖
  const activeGroupNameRef = useRef<string>(''); // 用于存储当前活动组名
  const isTestRunningRef = useRef(false); // 防止测试重复触发
  const activeTabRef = useRef<string>(''); // 用于存储当前 activeTab，避免循环依赖
  const MAX_CONCURRENT_TESTS = 10; // 最大并发测试数量

  // 异步获取 API 数据（延迟和当前选择状态）
  const fetchApiDataAsync = useCallback(async (currentGroups: ProxyGroup[]) => {
    if (!apiUrl || currentGroups.length === 0) return;

    try {
      const apiData = await fetchProxies(apiUrl, apiSecret);
      const proxies = apiData?.proxies || {};

      // 更新当前选择状态
      const newSelected: Record<string, string> = {};
      for (const g of currentGroups) {
        const p = proxies[g.name];
        if (p && typeof p.now === 'string' && p.now) {
          newSelected[g.name] = p.now;
        }
      }

      // 更新延迟数据 - 所有代理节点都获取延迟（没有 history 的设为 0 表示超时）
      const newHistoryDelays: Record<string, number> = {};
      for (const [proxyName, proxyData] of Object.entries(proxies)) {
        const pData = proxyData as { history?: Array<{ time: string; delay: number }> };
        if (Array.isArray(pData.history) && pData.history.length > 0) {
          const latestHistory = pData.history[pData.history.length - 1];
          if (latestHistory && typeof latestHistory.delay === 'number') {
            newHistoryDelays[proxyName] = latestHistory.delay;
          } else {
            // history 存在但没有有效的 delay 数据，设为 0（超时）
            newHistoryDelays[proxyName] = 0;
          }
        } else {
          // 没有 history 数据，设为 0（超时）
          newHistoryDelays[proxyName] = 0;
        }
      }

      // 批量更新状态
      if (!switchingRef.current && Object.keys(newSelected).length > 0) {
        setSelectedNodes(prev => ({ ...prev, ...newSelected }));
      }
      // 即使没有延迟数据也要更新，确保状态一致性
      setNodeDelays(prev => ({ ...prev, ...newHistoryDelays }));
    } catch (err) {
      // API 不可用时静默失败，但记录错误便于调试
            console.log('[Proxies] API data fetch failed:', err);
    }
  }, [apiUrl, apiSecret]);

  const loadProxies = useCallback(async (force = false) => {
    // 如果正在切换节点且不是强制刷新，跳过本次轮询
    if (switchingRef.current && !force) return;

    try {
      // 从全局配置文件读取代理组结构
      const config = await window.ipcRenderer.core.getActiveConfig();
      if (!config) {
        // 配置文件不存在，显示空白
        setGroups([]);
        setSelectedNodes({});
        setInitialLoading(false);
        return;
      }

      const savedSelections = parseProxySelections(
        await window.ipcRenderer.db.getSetting(PROXY_SELECTIONS_SETTING)
      );
      const outbounds = config.outbounds || [];

      const newGroups: ProxyGroup[] = [];
      const newSelected: Record<string, string> = {};

      // 解析 outbounds 构建代理组（配置文件中的 outbounds[0] 仅为初始顺序，非运行时选择）
      // 隐藏 tag 为 selector_out 的系统分组
      const HIDDEN_GROUP_TAGS = ['selector_out'];
      for (const outbound of outbounds) {
        if (HIDDEN_GROUP_TAGS.includes(outbound.tag)) continue;
        // selector 类型的出站作为代理组
        if (outbound.type === 'selector' && outbound.outbounds && outbound.outbounds.length > 0) {
          const nodes = outbound.outbounds
            .filter((name: string) => name !== 'DIRECT' && name !== 'REJECT')
            .map((name: string) => {
              // 查找对应节点的类型
              const nodeOutbound = outbounds.find((o: any) => o.tag === name);
              return {
                name,
                type: nodeOutbound?.type || 'unknown'
              };
            });

          if (nodes.length > 0) {
            newGroups.push({
              name: outbound.tag,
              type: outbound.type,
              now: outbound.default || outbound.outbounds[0] || nodes[0]?.name,
              nodes
            });
            // 所有 selector 分组都恢复全局保存的选择；节点已失效时回退配置默认
            const savedNode = savedSelections[outbound.tag];
            newSelected[outbound.tag] = savedNode && nodes.some((node) => node.name === savedNode)
              ? savedNode
              : outbound.default || outbound.outbounds[0] || nodes[0]?.name;
          }
        }
        // urltest 类型的出站也作为代理组
        if (outbound.type === 'urltest' && outbound.outbounds && outbound.outbounds.length > 0) {
          const nodes = outbound.outbounds
            .filter((name: string) => name !== 'DIRECT' && name !== 'REJECT')
            .map((name: string) => {
              const nodeOutbound = outbounds.find((o: any) => o.tag === name);
              return {
                name,
                type: nodeOutbound?.type || 'unknown'
              };
            });

          if (nodes.length > 0) {
            newGroups.push({
              name: outbound.tag,
              type: outbound.type,
              now: outbound.default || nodes[0]?.name,
              nodes
            });
            newSelected[outbound.tag] = outbound.default || nodes[0]?.name;
          }
        }
      }

      // 立即显示节点（不等待 API）
      setGroups(newGroups);
      if (!switchingRef.current) {
        setSelectedNodes(newSelected);
      }

      if (newGroups.length > 0 && (!activeTabRef.current || !newGroups.find(g => g.name === activeTabRef.current))) {
        const main = newGroups.find(g => g.name === 'PROXIES' || g.name === 'Proxy') || newGroups[0];
        setActiveTab(main.name);
      }

      // 异步获取 API 数据（延迟和当前选择状态）
      fetchApiDataAsync(newGroups);
    } catch (err: any) {
      // 读取失败，显示空白
      setGroups([]);
      setSelectedNodes({});
    } finally {
      setInitialLoading(false);
    }
  }, [fetchApiDataAsync]);

  // 页面激活时加载代理数据（每次进入页面刷新）
  useEffect(() => {
    if (isActive) {
      loadProxies();
    }
  }, [isActive]);

  // 从数据库加载代理页设置
  useEffect(() => {
    const loadSettings = async () => {
      try {
        const saved = await window.ipcRenderer.db.getSetting('proxies-page-settings');
        if (saved) {
          const parsed = JSON.parse(saved) as Partial<ProxySettings>;
          setSettings(prev => ({
            ...prev,
            ...(parsed.viewStyle && ['tabs', 'list'].includes(parsed.viewStyle) && { viewStyle: parsed.viewStyle }),
            ...(parsed.sortBy && ['default', 'delay', 'name'].includes(parsed.sortBy) && { sortBy: parsed.sortBy }),
            ...(parsed.layoutDensity && ['loose', 'normal', 'compact'].includes(parsed.layoutDensity) && { layoutDensity: parsed.layoutDensity }),
            ...(parsed.sizeOption && ['normal', 'compact', 'minimal'].includes(parsed.sizeOption) && { sizeOption: parsed.sizeOption }),
          }));
        }
      } catch (e) {
            console.error('[Proxies] Failed to load settings:', e);
      }
    };
    loadSettings();
  }, []);

  // 设置变更时保存到数据库
  const settingsSavedRef = useRef(false);
  useEffect(() => {
    if (!settingsSavedRef.current) {
      settingsSavedRef.current = true;
      return;
    }
    window.ipcRenderer.db.setSetting('proxies-page-settings', JSON.stringify(settings)).catch(e => {
            console.error('[Proxies] Failed to save settings:', e);
    });
  }, [settings]);

  const handleSelectNode = useCallback(async (groupName: string, nodeName: string, isSelectable: boolean) => {
    if (!isSelectable) return;

    // 乐观更新：立即更新 UI
    setSelectedNodes(prev => ({ ...prev, [groupName]: nodeName }));
    switchingRef.current = true;

    try {
      await selectProxy(apiUrl, apiSecret, groupName, nodeName);
      // 所有 selector 分组的选择都持久化到全局设置(分组名 -> 节点名的 map)
      const saved = parseProxySelections(
        await window.ipcRenderer.db.getSetting(PROXY_SELECTIONS_SETTING)
      );
      saved[groupName] = nodeName;
      await window.ipcRenderer.db.setSetting(PROXY_SELECTIONS_SETTING, JSON.stringify(saved));
    } catch (err) {
      console.error('Failed to select proxy', err);
      // 切换失败，恢复之前的状态
      loadProxies(true);
    } finally {
      switchingRef.current = false;
    }
  }, [apiUrl, apiSecret, loadProxies]);

  // 使用 ref 存储 processQueue 的最新引用，避免闭包问题
  const processQueueRef = useRef<() => void>();

  const processQueue = useCallback(async () => {
    if (testingCountRef.current >= MAX_CONCURRENT_TESTS || testQueueRef.current.length === 0) return;

    while (testingCountRef.current < MAX_CONCURRENT_TESTS && testQueueRef.current.length > 0) {
      const node = testQueueRef.current.shift()!;
      const nodeName = node.name;
      testingCountRef.current++;

      setNodeTestState(prev => ({ ...prev, [nodeName]: 'testing' }));

      const finishTest = (delay: number) => {
        setNodeDelays(prev => ({ ...prev, [nodeName]: delay }));
        setNodeTestState(prev => {
          const next = { ...prev };
          delete next[nodeName];
          return next;
        });
        testingCountRef.current--;
        if (testQueueRef.current.length > 0 || testingCountRef.current > 0) {
          // 使用 setTimeout 确保使用最新的 processQueue 引用
          setTimeout(() => processQueueRef.current?.(), 0);
        } else {
          isTestRunningRef.current = false;
        }
      };

      // 代理节点：调用 sing-box API 测速
      const testUrl = 'http://www.gstatic.com/generate_204';
      getProxyDelay(apiUrl, apiSecret, nodeName, testUrl).then(data => {
        finishTest(data.delay);
      }).catch(e => {
        finishTest(0);
      });
    }
  }, [apiUrl, apiSecret]);

  // 同步 processQueue 到 ref
  useEffect(() => {
    processQueueRef.current = processQueue;
  }, [processQueue]);

  const enqueueTest = useCallback((node: Node) => {
    // 检查是否已经在队列中或正在测试
    if (nodeTestState[node.name]) return;
    // 检查是否已经在 testQueueRef 中
    if (testQueueRef.current.some(n => n.name === node.name)) return;

    testQueueRef.current.push(node);
    setNodeTestState(prev => ({ ...prev, [node.name]: 'queued' }));
    // 使用 ref 调用最新的 processQueue
    processQueueRef.current?.();
  }, [nodeTestState]);

  // 搜索结果 - 在所有组中搜索匹配的节点（需在 testLatency 之前定义）
  const searchResults = useMemo(() => {
    if (!searchQuery.trim()) return [];

    const query = searchQuery.toLowerCase();
    const results: Array<{ group: ProxyGroup; node: Node }> = [];

    groups.forEach(group => {
      group.nodes.forEach(node => {
        if (node.name.toLowerCase().includes(query) ||
            node.type.toLowerCase().includes(query)) {
          results.push({ group, node });
        }
      });
    });

    return results;
  }, [groups, searchQuery]);


  // 当前搜索选中的组
  const [searchActiveGroup, setSearchActiveGroup] = useState<string>('');

  // 当前显示的搜索结果节点（按选中的组过滤）
  const displayedSearchNodes = useMemo(() => {
    if (!searchActiveGroup) return searchResults;
    return searchResults.filter(r => r.group.name === searchActiveGroup);
  }, [searchResults, searchActiveGroup]);

  const testLatency = useCallback(async () => {
    // 防止重复触发
    if (isTestRunningRef.current) return;

    // 搜索模式且搜索不为空时，只测当前页面显示的节点
    let nodesToTest: Node[];
    if (isSearchMode && searchQuery.trim()) {
      const names = [...new Set(displayedSearchNodes.map(r => r.node.name))];
      nodesToTest = names.map(name => {
        const r = displayedSearchNodes.find(x => x.node.name === name)!;
        return r.node;
      });
    } else if (isSearchMode) {
      const groupToTest = groups.find(g => g.name === searchActiveGroup);
      nodesToTest = groupToTest?.nodes ?? [];
    } else {
      const groupToTest = groups.find(g => g.name === activeTab);
      nodesToTest = groupToTest?.nodes ?? [];
    }

    if (nodesToTest.length === 0) return;

    // 检查内核是否可用:直接探测 Clash API(与仪表盘/节点弹窗一致),
    // 避免 core.isRunning() 无法识别外部/遗留运行或系统服务方式启动的内核
    try {
      await fetchProxies(apiUrl, apiSecret);
    } catch {
      addNotification(t('proxies.coreNotRunning'), 'warning');
      return;
    }

    isTestRunningRef.current = true;

    // 清空即将测试的节点的延迟数据（保留其他节点的测速结果）
    setNodeDelays(prev => {
      const next = { ...prev };
      nodesToTest.forEach(n => {
        delete next[n.name];
      });
      return next;
    });

    // 将需要测试的节点加入队列（排除已在测试中或已在队列中的）
    const toEnqueue = nodesToTest.filter(n => {
      if (nodeTestState[n.name]) return false; // 已经在测试中
      if (testQueueRef.current.some(qn => qn.name === n.name)) return false; // 已经在队列中
      return true;
    });
    toEnqueue.forEach(n => {
      testQueueRef.current.push(n);
    });

    // 批量设置状态
    setNodeTestState(prev => {
      const nextState = { ...prev };
      toEnqueue.forEach(n => {
        nextState[n.name] = 'queued';
      });
      return nextState;
    });

    // 开始处理队列
    processQueueRef.current?.();
  }, [groups, activeTab, searchActiveGroup, isSearchMode, searchQuery, displayedSearchNodes, nodeTestState, apiUrl, apiSecret, addNotification]);

  // 进入搜索模式时，默认选中第一个组
  useEffect(() => {
    if (isSearchMode && groups.length > 0 && !searchActiveGroup) {
      setSearchActiveGroup(groups[0].name);
    }
  }, [isSearchMode, groups, searchActiveGroup]);


  // 使用 useMemo 缓存布局样式
  const layoutClasses = useMemo(() => {
    const densityClasses = {
      loose: 'gap-4',
      normal: 'gap-3',
      compact: 'gap-2'
    };
    return densityClasses[settings.layoutDensity];
  }, [settings.layoutDensity]);

  const gridCols = useMemo(() => {
    if (settings.viewStyle === 'list') {
      return 'grid-cols-1';
    }
    switch (settings.sizeOption) {
      case 'minimal':
        return 'grid-cols-3 sm:grid-cols-4 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-7';
      case 'compact':
        return 'grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5';
      default:
        return 'grid-cols-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5';
    }
  }, [settings.viewStyle, settings.sizeOption]);

  const activeGroupData = groups.find(g => g.name === activeTab);
  const isSelectableGroup = activeGroupData?.type === 'selector' || activeGroupData?.type === 'Selector';

  // 节点比较器：按当前 sortBy 决定顺序（default 返回 0 保持原序）
  const compareNodes = useCallback((a: Node, b: Node): number => {
    if (settings.sortBy === 'delay') {
      const delayA = nodeDelays[a.name];
      const delayB = nodeDelays[b.name];
      const effectiveA = (delayA != null && delayA > 0) ? delayA : Infinity;
      const effectiveB = (delayB != null && delayB > 0) ? delayB : Infinity;
      const diff = effectiveA - effectiveB;
      if (diff !== 0) return diff;
      return a.name.localeCompare(b.name);
    }
    if (settings.sortBy === 'name') {
      return a.name.localeCompare(b.name);
    }
    return 0;
  }, [settings.sortBy, nodeDelays]);

  // 统一计算当前显示的节点列表（普通模式和搜索模式共用）
  const displayedNodes = useMemo(() => {
    // 搜索模式
    if (isSearchMode) {
      if (searchQuery.trim()) {
        // 有搜索词：显示搜索结果
        const items = displayedSearchNodes.map(({ group, node }) => ({
          node,
          group,
          key: `${group.name}-${node.name}`,
          isSelected: selectedNodes[group.name] === node.name,
          isSelectable: group.type === 'selector' || group.type === 'Selector',
        }));
        return settings.sortBy === 'default'
          ? items
          : [...items].sort((a, b) => compareNodes(a.node, b.node));
      }
      // 无搜索词：显示当前选中组的所有节点
      const group = groups.find(g => g.name === searchActiveGroup);
      if (!group) return [];
      const nodes = settings.sortBy === 'default'
        ? group.nodes
        : [...group.nodes].sort(compareNodes);
      return nodes.map(node => ({
        node,
        group,
        key: node.name,
        isSelected: selectedNodes[group.name] === node.name,
        isSelectable: group.type === 'selector' || group.type === 'Selector',
      }));
    }
    // 普通模式
    if (!activeGroupData) return [];
    const nodes = settings.sortBy === 'default'
      ? activeGroupData.nodes
      : [...activeGroupData.nodes].sort(compareNodes);
    return nodes.map(node => ({
      node,
      group: activeGroupData,
      key: node.name,
      isSelected: selectedNodes[activeGroupData.name] === node.name,
      isSelectable: isSelectableGroup,
    }));
  }, [isSearchMode, searchQuery, displayedSearchNodes, groups, searchActiveGroup, activeGroupData, settings.sortBy, compareNodes, selectedNodes, isSelectableGroup]);

  // 更新 ref 以便在回调中使用
  useEffect(() => {
    if (activeGroupData?.name) {
      activeGroupNameRef.current = activeGroupData.name;
    }
  }, [activeGroupData?.name]);

  // 同步 activeTab 到 ref
  useEffect(() => {
    activeTabRef.current = activeTab;
  }, [activeTab]);

  // 更新分组标签栏左右边缘状态（用于渐隐提示与滚动光标）
  const updateTabScrollEdges = useCallback(() => {
    const el = tabsScrollRef.current;
    if (!el) return;
    const scrollable = el.scrollWidth > el.clientWidth + 1;
    const left = scrollable && el.scrollLeft > 1;
    const right = scrollable && el.scrollLeft + el.clientWidth < el.scrollWidth - 1;
    setTabScrollEdges(prev => (
      prev.left === left && prev.right === right && prev.scrollable === scrollable
        ? prev
        : { left, right, scrollable }
    ));
  }, []);

  // 鼠标滚轮在分组标签栏上转换为横向滚动
  useEffect(() => {
    const el = tabsScrollRef.current;
    if (!el) return;
    const handleWheel = (e: WheelEvent) => {
      if (el.scrollWidth <= el.clientWidth) return;
      const delta = Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY;
      if (delta === 0) return;
      e.preventDefault();
      const maxLeft = el.scrollWidth - el.clientWidth;
      el.scrollLeft = Math.max(0, Math.min(maxLeft, el.scrollLeft + delta));
    };
    el.addEventListener('wheel', handleWheel, { passive: false });
    return () => el.removeEventListener('wheel', handleWheel);
  }, [groups.length]);

  // 分组数量或宽度变化时刷新标签栏边缘状态
  useEffect(() => {
    const el = tabsScrollRef.current;
    if (!el) return;
    updateTabScrollEdges();
    const observer = new ResizeObserver(updateTabScrollEdges);
    observer.observe(el);
    return () => observer.disconnect();
  }, [groups, updateTabScrollEdges]);

  // 当前选中分组自动滚动到可视区域内
  useEffect(() => {
    const el = tabsScrollRef.current;
    if (!el) return;
    const activeEl = el.querySelector<HTMLElement>('.proxy-tab--active');
    if (!activeEl) return;
    const elRect = el.getBoundingClientRect();
    const tabRect = activeEl.getBoundingClientRect();
    const padding = 12;
    if (tabRect.left < elRect.left + padding) {
      el.scrollTo({ left: el.scrollLeft - (elRect.left + padding - tabRect.left), behavior: 'smooth' });
    } else if (tabRect.right > elRect.right - padding) {
      el.scrollTo({ left: el.scrollLeft + (tabRect.right - (elRect.right - padding)), behavior: 'smooth' });
    }
  }, [groups, isSearchMode, searchActiveGroup, activeTab]);

  // 鼠标按住拖拽标签栏进行横向滑动
  const handleTabsPointerDown = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (e.pointerType !== 'mouse' || e.button !== 0) return;
    const el = tabsScrollRef.current;
    if (!el || el.scrollWidth <= el.clientWidth) return;
    tabDragRef.current = {
      pointerId: e.pointerId,
      startX: e.clientX,
      startScrollLeft: el.scrollLeft,
      dragging: false,
    };
  }, []);

  const handleTabsPointerMove = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    const drag = tabDragRef.current;
    const el = tabsScrollRef.current;
    if (!el || drag.pointerId !== e.pointerId) return;
    const dx = e.clientX - drag.startX;
    if (!drag.dragging) {
      if (Math.abs(dx) < 5) return;
      drag.dragging = true;
      setIsDraggingTabs(true);
      el.setPointerCapture(e.pointerId);
    }
    e.preventDefault();
    const maxLeft = el.scrollWidth - el.clientWidth;
    el.scrollLeft = Math.max(0, Math.min(maxLeft, drag.startScrollLeft - dx));
  }, []);

  const endTabsDrag = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    const drag = tabDragRef.current;
    if (drag.pointerId !== e.pointerId) return;
    if (drag.dragging) {
      // 拖拽结束时拦截随后的 click，避免误切换分组
      suppressTabClickRef.current = true;
      window.setTimeout(() => { suppressTabClickRef.current = false; }, 0);
      const el = tabsScrollRef.current;
      if (el?.hasPointerCapture(e.pointerId)) el.releasePointerCapture(e.pointerId);
      setIsDraggingTabs(false);
    }
    tabDragRef.current = { pointerId: -1, startX: 0, startScrollLeft: 0, dragging: false };
  }, []);

  const handleTabsClickCapture = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    if (!suppressTabClickRef.current) return;
    suppressTabClickRef.current = false;
    e.preventDefault();
    e.stopPropagation();
  }, []);

  // 稳定的节点选择回调
  const handleCardSelect = useCallback((groupName: string, nodeName: string, isSelectable: boolean) => {
    handleSelectNode(groupName, nodeName, isSelectable);
  }, [handleSelectNode]);

  // 排序选项的标签和图标
  const sortOptions: Array<{ value: SortBy; icon: React.ElementType; label: string }> = [
    { value: 'default', icon: ListOrdered, label: t('proxies.sortDefault') },
    { value: 'delay', icon: Gauge, label: t('proxies.sortDelay') },
    { value: 'name', icon: ArrowDownAZ, label: t('proxies.sortName') },
  ];

  return (
    <div className="page-shell proxies-page text-[var(--app-text-secondary)]">

      <div className="page-header shrink-0 z-20" style={{ WebkitAppRegion: 'drag' } as React.CSSProperties}>
        <div className="min-w-0">
          <h1 className="page-title">{t('proxies.title')}</h1>
        </div>
        {/* 操作栏放在标题右侧 */}
        <div className="flex items-center gap-2.5 flex-wrap justify-end" style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}>
          {/* 搜索框常驻，输入即搜索 */}
          <div className="proxy-search-wrap">
            <Search className="w-3.5 h-3.5 absolute left-3 top-1/2 -translate-y-1/2 text-[var(--app-text-quaternary)] pointer-events-none" />
            <Input
              type="text"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              placeholder={t('proxies.searchNodes')}
              className="proxy-search-input"
              onKeyDown={(e) => { if (e.key === 'Escape') { setSearchQuery(''); setSearchActiveGroup(''); } }}
            />
            {searchQuery && (
              <button
                onClick={() => { setSearchQuery(''); setSearchActiveGroup(''); }}
                className="proxy-search-clear"
              >
                <X className="w-3 h-3" />
              </button>
            )}
          </div>

          <div className="proxy-segmented">
            {sortOptions.map(opt => {
              const Icon = opt.icon;
              return (
                <button
                  key={opt.value}
                  onClick={() => setSettings(s => ({ ...s, sortBy: opt.value }))}
                  className={cn(
                    "proxy-segmented-item",
                    settings.sortBy === opt.value && "proxy-segmented-item--active"
                  )}
                >
                  <Icon className="w-3.5 h-3.5" />
                  {opt.label}
                </button>
              );
            })}
          </div>

          <button
            onClick={testLatency}
            className="proxy-test-btn"
          >
            <Zap className="w-4 h-4" />
            {t('proxies.testLatencyGroup')}
          </button>
        </div>
      </div>

      <div className="page-content">
        {groups.length === 0 && !initialLoading ? (
          <div className="proxy-empty">
            <div className="proxy-empty-icon">
              <Inbox className="w-5 h-5" />
            </div>
            <div>{t('proxies.noProxies')}</div>
          </div>
        ) : (
          <>
            {/* 组标签栏 */}
            <div className="proxy-tabs-bar shrink-0">
              <div
                ref={tabsScrollRef}
                className={cn(
                  "proxy-tabs-scroll",
                  tabScrollEdges.scrollable && "proxy-tabs-scroll--scrollable",
                  tabScrollEdges.left && "proxy-tabs-scroll--fade-left",
                  tabScrollEdges.right && "proxy-tabs-scroll--fade-right",
                  isDraggingTabs && "proxy-tabs-scroll--dragging"
                )}
                onScroll={updateTabScrollEdges}
                onPointerDown={handleTabsPointerDown}
                onPointerMove={handleTabsPointerMove}
                onPointerUp={endTabsDrag}
                onPointerCancel={endTabsDrag}
                onClickCapture={handleTabsClickCapture}
              >
                {groups.map(g => {
                  const isActiveGroup = (isSearchMode ? searchActiveGroup : activeTab) === g.name;
                  return (
                    <button
                      key={g.name}
                      onClick={() => isSearchMode ? setSearchActiveGroup(g.name) : setActiveTab(g.name)}
                      className={cn(
                        "proxy-tab",
                        isActiveGroup && "proxy-tab--active"
                      )}
                    >
                      <span className="proxy-tab-name">{g.name}</span>
                      <span className="proxy-tab-count">{g.nodes.length}</span>
                    </button>
                  );
                })}
              </div>
              {/* 更多组按钮 - 仅普通模式显示 */}
              {!isSearchMode && (
                <>
                  <span className="proxy-more-divider" />
                  <button
                    onClick={() => setShowTabsPopup(true)}
                    className="proxy-more-btn"
                    title={t('proxies.viewAllGroups')}
                  >
                    <MoreVertical className="w-4 h-4" />
                  </button>
                </>
              )}
            </div>

            {/* 节点网格 - 搜索模式和普通模式共用 */}
            <div className={cn("grid", gridCols, layoutClasses)}>
              {isSearchMode && searchQuery.trim() && displayedNodes.length === 0 ? (
                /* 无搜索结果 */
                <div className="proxy-empty-noresult">
                  <div className="proxy-empty-noresult-icon">
                    <SearchX className="w-5 h-5" />
                  </div>
                  {t('proxies.noMatchingNodes')}
                </div>
              ) : (
                displayedNodes.map(({ node, group, key, isSelected, isSelectable }) => (
                  <NodeCard
                    key={key}
                    name={node.name}
                    type={node.type}
                    isSelected={isSelected}
                    isSelectable={isSelectable}
                    delay={nodeDelays[node.name]}
                    testState={nodeTestState[node.name]}
                    size={settings.sizeOption}
                    isList={settings.viewStyle === 'list'}
                    onSelect={() => handleCardSelect(group.name, node.name, isSelectable)}
                    currentNode={(node.type === 'urltest' || node.type === 'URLTest') ? selectedNodes[node.name] : undefined}
                    timeoutLabel={t('proxies.timeout')}
                    groupLabel={isSearchMode && searchQuery.trim() ? group.name : undefined}
                  />
                ))
              )}
            </div>
          </>
        )}
      </div>

      {/* Tabs Popup - 使用 createPortal 确保 Electron 下点击外部可关闭 */}
      {showTabsPopup && createPortal(
        <>
          <div
            className="fixed inset-0 z-[200]"
            style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}
            onClick={() => setShowTabsPopup(false)}
          />
          <div
            className="proxy-groups-popup"
            style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}
          >
            <div className="proxy-groups-popup-grid">
              {groups.map(g => (
                <button
                  key={g.name}
                  onClick={() => {
                    setActiveTab(g.name);
                    setShowTabsPopup(false);
                  }}
                  className={cn(
                    "proxy-group-option",
                    activeTab === g.name && "proxy-group-option--active"
                  )}
                  title={g.name}
                >
                  <span className="proxy-group-option-name">{g.name}</span>
                  <span className="proxy-tab-count">{g.nodes.length}</span>
                </button>
              ))}
            </div>
          </div>
        </>,
        document.body
      )}

      <NotificationList notifications={notifications} onRemove={removeNotification} />
    </div>
  );
}
