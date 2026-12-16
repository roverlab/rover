import React, { useState, useEffect, useCallback, useRef, useMemo } from 'react';
import { createPortal } from 'react-dom';
import { motion, AnimatePresence } from 'framer-motion';
import { useTranslation } from 'react-i18next';
import { X, Search, RefreshCw, Clock, Zap } from 'lucide-react';
import { Button } from './ui/Button';
import { cn } from '../lib/utils';
import { useApi } from '../contexts/ApiContext';
import { fetchProxies, getProxyDelay } from '../services/api';

interface ProfileNode {
    /** 订阅中的原始节点名称 */
    name: string;
    type: string;
    /** 聚合后配置中的实际出站 tag（`订阅名称 | 节点名称`，同订阅内重名追加 ` [n]`） */
    tag: string;
}

interface ProfileNodesModalProps {
    open: boolean;
    profileId: string;
    profileName: string;
    onClose: () => void;
}

/** 获取延迟对应的颜色类名 */
function getDelayClass(delay?: number): string {
    if (delay === undefined) return 'text-[var(--app-text-quaternary)]';
    if (delay === 0) return 'text-[var(--app-danger)]';
    if (delay < 200) return 'text-green-500';
    if (delay < 500) return 'text-[var(--app-warning)]';
    return 'text-[var(--app-danger)]';
}

const TEST_CONCURRENCY = 10;
const TEST_URL = 'http://www.gstatic.com/generate_204';

/**
 * 解析每个节点在运行时 API 里对应的代理名。
 * 优先使用聚合后的 tag（`订阅名称 | 节点名称`）；如果内核仍在用旧配置（只有原始节点名），
 * 则回退到原始节点名或旧版去重后缀，保证延迟读取和测速能命中真实代理。
 */
function resolveRuntimeKeys(list: ProfileNode[], proxies: Record<string, any>): Record<string, string> {
    const keys = Object.keys(proxies || {});
    const used = new Set<string>();
    const map: Record<string, string> = {};
    for (const node of list) {
        const candidates = [
            node.tag,
            node.name,
            ...keys.filter(k => k.startsWith(`${node.name} [`) && k.endsWith(']')),
        ];
        const picked = candidates.find(k => proxies[k] && !used.has(k));
        const key = picked ?? node.tag;
        used.add(key);
        map[node.tag] = key;
    }
    return map;
}

/**
 * 订阅节点列表弹窗 - 只读展示某个订阅下的全部实际节点（不含分组）及其延迟
 */
export function ProfileNodesModal({ open, profileId, profileName, onClose }: ProfileNodesModalProps) {
    const { t } = useTranslation();
    const { apiUrl, apiSecret } = useApi();

    const [nodes, setNodes] = useState<ProfileNode[]>([]);
    const [loadingNodes, setLoadingNodes] = useState(false);
    /** 节点聚合 tag -> 最新延迟（0 表示超时/失败） */
    const [delayMap, setDelayMap] = useState<Record<string, number>>({});
    const [loadingDelays, setLoadingDelays] = useState(false);
    const [hasAnyDelay, setHasAnyDelay] = useState(false);
    const [testingNodes, setTestingNodes] = useState<Record<string, boolean>>({});
    const [isTestingAll, setIsTestingAll] = useState(false);
    const [testError, setTestError] = useState('');

    const [searchQuery, setSearchQuery] = useState('');
    const [hideTimeout, setHideTimeout] = useState(false);

    /** 会话标识：弹窗关闭或切换订阅后，丢弃旧的异步结果 */
    const runIdRef = useRef(0);
    const mountedRef = useRef(true);

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
        };
    }, []);

    /** 供 loadDelays 读取本次加载到的节点列表，避免闭包拿到旧值 */
    const nodesRef = useRef<ProfileNode[]>([]);
    /** 节点展示 tag -> 运行时代理名（内核未加载新配置时可能仍是原始节点名） */
    const proxyKeysRef = useRef<Record<string, string>>({});

    const loadDelays = useCallback(async (runId: number) => {
        setLoadingDelays(true);
        try {
            const apiData = await fetchProxies(apiUrl, apiSecret);
            if (!mountedRef.current || runIdRef.current !== runId) return;
            const proxies = apiData?.proxies || {};
            const runtimeKeys = resolveRuntimeKeys(nodesRef.current, proxies);
            proxyKeysRef.current = runtimeKeys;
            const newDelays: Record<string, number> = {};
            for (const node of nodesRef.current) {
                const proxyKey = runtimeKeys[node.tag] ?? node.tag;
                const pData = proxies[proxyKey] as { history?: Array<{ time: string; delay: number }> } | undefined;
                if (Array.isArray(pData?.history) && pData.history.length > 0) {
                    const latest = pData.history[pData.history.length - 1];
                    if (latest && typeof latest.delay === 'number') {
                        newDelays[node.tag] = latest.delay;
                    }
                }
            }
            setDelayMap(newDelays);
            setHasAnyDelay(Object.keys(newDelays).length > 0);
        } catch {
            if (!mountedRef.current || runIdRef.current !== runId) return;
            setDelayMap({});
            setHasAnyDelay(false);
        } finally {
            if (mountedRef.current && runIdRef.current === runId) {
                setLoadingDelays(false);
            }
        }
    }, [apiUrl, apiSecret]);

    const loadData = useCallback(async () => {
        const runId = ++runIdRef.current;
        if (!profileId) return;

        setLoadingNodes(true);
        setLoadingDelays(true);
        setNodes([]);
        nodesRef.current = [];
        proxyKeysRef.current = {};
        setDelayMap({});
        setHasAnyDelay(false);
        setTestingNodes({});
        setIsTestingAll(false);
        setTestError('');

        try {
            const [profileNodes, outbounds] = await Promise.all([
                window.ipcRenderer.db.getProfileNodes(profileId),
                window.ipcRenderer.core.getAvailableOutbounds().catch(() => [] as Array<{ tag: string; type: string }>),
            ]);
            if (!mountedRef.current || runIdRef.current !== runId) return;

            const rawList = (profileNodes || []).map(n => ({ name: n.name, type: n.type }));
            const allTags = (outbounds || []).map(o => o.tag).filter(Boolean);
            const tagSet = new Set(allTags);

            // 聚合配置时节点会重命名为 `${订阅名称} | ${节点名称}`，同订阅内重名再追加 ` [n]`，
            // 按出现顺序把每个原始节点对应到实际出站 tag，列表直接展示格式化后的 tag。
            const profilePrefix = profileName.trim() || profileId;
            const usedTags = new Set<string>();
            const list: ProfileNode[] = rawList.map(node => {
                const base = `${profilePrefix} | ${node.name}`;
                let tag = '';
                if (tagSet.has(base) && !usedTags.has(base)) {
                    tag = base;
                } else {
                    tag = allTags.find(t => !usedTags.has(t) && t.startsWith(`${base} [`) && t.endsWith(']')) ?? '';
                }
                if (!tag) tag = base;
                usedTags.add(tag);
                return { ...node, tag };
            });

            nodesRef.current = list;
            setNodes(list);
            setLoadingNodes(false);
            void loadDelays(runId);
        } catch {
            if (!mountedRef.current || runIdRef.current !== runId) return;
            nodesRef.current = [];
            setNodes([]);
            setLoadingNodes(false);
            setLoadingDelays(false);
        }
    }, [profileId, profileName, loadDelays]);

    useEffect(() => {
        if (!open) {
            runIdRef.current += 1;
            return;
        }
        setSearchQuery('');
        setHideTimeout(false);
        void loadData();
    }, [open, loadData]);

    const isNodeTimeout = useCallback((tag: string): boolean => {
        const delay = delayMap[tag];
        if (delay === 0) return true;
        if (delay === undefined && hasAnyDelay) return true;
        return false;
    }, [delayMap, hasAnyDelay]);

    const filteredNodes = useMemo(() => {
        const query = searchQuery.trim().toLowerCase();
        return nodes.filter(node => {
            const matchSearch = !query ||
                node.tag.toLowerCase().includes(query) ||
                node.name.toLowerCase().includes(query) ||
                node.type.toLowerCase().includes(query);
            const matchTimeout = !hideTimeout || !isNodeTimeout(node.tag);
            return matchSearch && matchTimeout;
        });
    }, [nodes, searchQuery, hideTimeout, isNodeTimeout]);

    const handleTestAll = useCallback(async () => {
        if (!apiUrl || nodesRef.current.length === 0) return;
        const runId = runIdRef.current;
        setTestError('');

        let apiData: any;
        try {
            // 不依赖 core.isRunning()（仅反映本进程拉起的内核状态，外部/遗留运行的内核会误判），直接探测 API
            apiData = await fetchProxies(apiUrl, apiSecret);
        } catch {
            if (mountedRef.current && runIdRef.current === runId) {
                setTestError(t('profiles.nodesModal.coreNotRunning'));
            }
            return;
        }

        const list = [...nodesRef.current];
        // 以运行时代理名为准（兼容内核尚未加载「订阅 | 节点」新配置的情况）
        proxyKeysRef.current = resolveRuntimeKeys(list, apiData?.proxies || {});
        setIsTestingAll(true);

        let cursor = 0;
        const runOne = async () => {
            while (cursor < list.length) {
                if (!mountedRef.current || runIdRef.current !== runId) return;
                const node = list[cursor++];
                const proxyKey = proxyKeysRef.current[node.tag] ?? node.tag;
                setTestingNodes(prev => ({ ...prev, [node.tag]: true }));
                let delay = 0;
                try {
                    const data = await getProxyDelay(apiUrl, apiSecret, proxyKey, TEST_URL);
                    delay = typeof data?.delay === 'number' ? data.delay : 0;
                } catch {
                    delay = 0;
                }
                if (!mountedRef.current || runIdRef.current !== runId) return;
                setDelayMap(prev => ({ ...prev, [node.tag]: delay }));
                setHasAnyDelay(true);
                setTestingNodes(prev => {
                    const next = { ...prev };
                    delete next[node.tag];
                    return next;
                });
            }
        };

        const workers = Array.from({ length: Math.min(TEST_CONCURRENCY, list.length) }, () => runOne());
        await Promise.all(workers);
        if (mountedRef.current && runIdRef.current === runId) {
            setIsTestingAll(false);
        }
    }, [apiUrl, apiSecret, t]);

    if (!open) return null;

    return createPortal(
        <AnimatePresence>
            <div className="fixed inset-0 z-[300] flex items-center justify-center p-4">
                {/* 背景遮罩 */}
                <motion.div
                    initial={{ opacity: 0 }}
                    animate={{ opacity: 1 }}
                    exit={{ opacity: 0 }}
                    className="absolute inset-0 z-0 bg-black/40 backdrop-blur-sm"
                    onClick={onClose}
                />

                {/* 弹窗主体 */}
                <motion.div
                    initial={{ opacity: 0, scale: 0.95, y: 10 }}
                    animate={{ opacity: 1, scale: 1, y: 0 }}
                    exit={{ opacity: 0, scale: 0.95, y: 10 }}
                    className="relative z-10 w-full max-w-2xl flex flex-col bg-[var(--app-panel)] border border-[var(--app-stroke)] rounded-[20px] shadow-[var(--shadow-window)] overflow-hidden"
                    style={{
                        minHeight: '320px',
                        maxHeight: '85vh',
                        WebkitAppRegion: 'no-drag'
                    } as React.CSSProperties}
                    onClick={e => e.stopPropagation()}
                >
                    {/* Header */}
                    <div className="flex shrink-0 items-center justify-between gap-3 px-6 py-4 border-b border-[var(--app-divider)] bg-[var(--app-sidebar)]/50">
                        <h2 className="text-[15px] font-semibold text-[var(--app-text)] truncate">
                            {t('profiles.nodesModal.title')}
                            <span className="text-[var(--app-text-tertiary)] font-normal"> - {profileName}</span>
                        </h2>
                        <button
                            type="button"
                            onClick={onClose}
                            className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[var(--app-text-tertiary)] hover:bg-[var(--app-hover)] hover:text-[var(--app-text)] transition-colors -mr-2"
                        >
                            <X className="w-4 h-4" />
                        </button>
                    </div>

                    {/* Content */}
                    <div className="flex-1 p-6 overflow-y-auto min-h-0 bg-[var(--app-panel)]">
                        {/* 搜索框、隐藏超时与测速 */}
                        <div className="mb-4 flex gap-2">
                            <div className="relative flex-1">
                                <Search className="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-[var(--app-text-quaternary)]" />
                                <input
                                    type="text"
                                    value={searchQuery}
                                    onChange={(e) => setSearchQuery(e.target.value)}
                                    placeholder={t('profiles.nodesModal.searchPlaceholder')}
                                    className="w-full pl-9 pr-3 py-2 text-[13px] rounded-[10px] border border-[var(--app-stroke)] bg-[var(--app-panel)] text-[var(--app-text)] placeholder:text-[var(--app-text-quaternary)] focus:outline-none focus:border-[var(--app-accent-border)] hover:border-[var(--app-stroke-strong)] transition-colors"
                                />
                            </div>
                            <button
                                type="button"
                                onClick={() => setHideTimeout(prev => !prev)}
                                className={cn(
                                    "shrink-0 inline-flex items-center gap-1.5 px-3 py-2 rounded-[10px] text-[12px] border transition-all",
                                    hideTimeout
                                        ? "border-[var(--app-accent)] bg-[var(--app-accent-soft)] text-[var(--app-accent)]"
                                        : "border-[var(--app-stroke)] bg-[var(--app-panel)] text-[var(--app-text-secondary)] hover:bg-[var(--app-hover)]"
                                )}
                                title={t('profiles.nodesModal.filterTimeoutTitle')}
                            >
                                <Clock className="w-3.5 h-3.5" />
                                {t('profiles.nodesModal.filterTimeout')}
                            </button>
                            <button
                                type="button"
                                onClick={() => void handleTestAll()}
                                disabled={isTestingAll || loadingNodes || nodes.length === 0}
                                className={cn(
                                    "shrink-0 inline-flex items-center gap-1.5 px-3 py-2 rounded-[10px] text-[12px] border transition-all",
                                    "border-[var(--app-accent-border)] bg-[var(--app-accent-soft)] text-[var(--app-accent-strong)] hover:bg-[var(--app-accent-soft-hover,var(--app-hover))]",
                                    "disabled:opacity-50 disabled:pointer-events-none"
                                )}
                                title={t('profiles.nodesModal.testAllTitle')}
                            >
                                {isTestingAll ? (
                                    <RefreshCw className="w-3.5 h-3.5 animate-spin" />
                                ) : (
                                    <Zap className="w-3.5 h-3.5" />
                                )}
                                {isTestingAll ? t('profiles.nodesModal.testing') : t('profiles.nodesModal.testAll')}
                            </button>
                        </div>

                        {testError && (
                            <div className="mb-3 text-[12px] text-[var(--app-danger)]">{testError}</div>
                        )}

                        {loadingNodes ? (
                            <div className="flex items-center justify-center gap-2 py-10 text-[13px] text-[var(--app-text-tertiary)]">
                                <RefreshCw className="w-4 h-4 animate-spin text-[var(--app-accent)]" />
                                {t('profiles.nodesModal.loading')}
                            </div>
                        ) : nodes.length === 0 ? (
                            <div className="text-center py-10 text-[13px] text-[var(--app-text-tertiary)]">
                                {t('profiles.nodesModal.noNodes')}
                            </div>
                        ) : (
                            <>
                                <div className="flex flex-wrap gap-2">
                                    {filteredNodes.map(node => {
                                        const delay = delayMap[node.tag];
                                        const hasDelay = delay !== undefined;
                                        const isTesting = !!testingNodes[node.tag];
                                        const showAsTimeout = !loadingDelays && !isTesting && !isTestingAll && hasAnyDelay && !hasDelay;

                                        return (
                                            <div
                                                key={node.tag}
                                                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-[10px] border border-[var(--app-stroke)] bg-[var(--app-panel)] shrink-0"
                                            >
                                                <span className="text-[13px] text-[var(--app-text)]">{node.tag}</span>
                                                {node.type && (
                                                    <span className="text-[10px] text-[var(--app-text-quaternary)]">({node.type})</span>
                                                )}
                                                {loadingDelays || isTesting ? (
                                                    <RefreshCw className="w-3 h-3 animate-spin text-[var(--app-accent)]" />
                                                ) : hasDelay ? (
                                                    <span className={cn("text-[10px] font-mono ml-1", getDelayClass(delay))}>
                                                        {delay === 0 ? t('profiles.nodesModal.timeout') : `${delay}ms`}
                                                    </span>
                                                ) : isTestingAll ? (
                                                    <span className="text-[10px] font-mono ml-1 text-[var(--app-text-quaternary)]">...</span>
                                                ) : showAsTimeout ? (
                                                    <span className="text-[10px] font-mono ml-1 text-[var(--app-danger)]">
                                                        {t('profiles.nodesModal.timeout')}
                                                    </span>
                                                ) : null}
                                            </div>
                                        );
                                    })}
                                </div>
                                {filteredNodes.length === 0 && (
                                    <div className="text-center py-8 text-[var(--app-text-tertiary)] text-[13px]">
                                        {searchQuery ? t('profiles.nodesModal.noMatchingNodes') : t('profiles.nodesModal.noNodes')}
                                    </div>
                                )}
                            </>
                        )}
                    </div>

                    {/* Footer */}
                    <div className="flex shrink-0 items-center justify-between px-6 py-4 border-t border-[var(--app-divider)] bg-[var(--app-sidebar)]/30">
                        <span className="text-[12px] text-[var(--app-text-quaternary)]">
                            {t('profiles.nodesModal.count', { count: nodes.length })}
                            {filteredNodes.length !== nodes.length && nodes.length > 0 && (
                                <span className="ml-2">{filteredNodes.length} / {nodes.length}</span>
                            )}
                        </span>
                        <Button variant="secondary" onClick={onClose}>{t('common.close')}</Button>
                    </div>
                </motion.div>
            </div>
        </AnimatePresence>,
        document.body
    );
}
