import React, { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Lightbulb, ChevronRight, Code2, Globe } from 'lucide-react';
import { cn } from '../../lib/utils';
import type { DnsPolicy } from '../../types/dns-policy';
import { PolicyListTable, type ColumnDef } from '../../components/PolicyListTable';
import { getPolicyServer, getPolicyMatchCount, getServerLabel, getServerTone } from './utils';
import { DnsPolicyRowDropdown } from './DnsPolicyRowDropdown';
import { DnsPolicyEmptyState } from './DnsPolicyEmptyState';

interface DnsPolicyListCardProps {
    policies: DnsPolicy[];
    dnsServers: Array<{ id: string; name?: string }>;
    onAdd: () => void;
    onEdit: (policy: DnsPolicy) => void;
    onViewDetail: (policy: DnsPolicy) => void;
    onDelete: (id: string, name: string) => void;
    onToggleEnabled: (policy: DnsPolicy) => void;
    onReorder?: (itemId: string, oldIndex: number, newIndex: number, visibleOrderedIds: string[]) => void;
    /** 未匹配DNS服务器设置值 */
    unmatchedServer?: string;
    /** 点击未匹配DNS服务器行时的回调（打开设置弹窗） */
    onUnmatchedServerClick?: () => void;
}

export function DnsPolicyListCard({
    policies,
    dnsServers,
    onAdd,
    onEdit,
    onViewDetail,
    onDelete,
    onToggleEnabled,
    onReorder,
    unmatchedServer,
    onUnmatchedServerClick,
}: DnsPolicyListCardProps) {
    const { t } = useTranslation();

    // 列定义(新版数据结构:per-profile preferred_server 已移除)
    const columns: ColumnDef<DnsPolicy>[] = useMemo(() => [
        {
            id: 'name',
            header: t('policies.tableColName'),
            width: 'minmax(140px, 1.6fr)',
        },
        {
            id: 'dnsServer',
            header: t('policies.tableColDnsServer'),
            width: 'minmax(90px, 0.8fr)',
            align: 'center',
            nowrap: true,
        },
    ], [t]);

    // 搜索字段
    const searchFields = useMemo(() => (policy: DnsPolicy) => {
        const serverId = getPolicyServer(policy);
        const dnsServer = serverId ? dnsServers.find(s => s.id === serverId) : null;
        return [
            policy.name,
            serverId,
            dnsServer?.id,
            dnsServer?.name,
            getServerLabel(serverId, t),
        ];
    }, [dnsServers, t]);

    // 单元格渲染
    const renderCell = (policy: DnsPolicy, columnId: string, _index: number) => {
        switch (columnId) {
            case 'name': {
                const isRaw = policy.type === 'raw';
                const ruleCount = getPolicyMatchCount(policy);
                return (
                    <div className="policy-name-cell">
                        <span className={cn('policy-row-icon', isRaw && 'policy-row-icon-muted')}>
                            {isRaw ? <Code2 /> : <Globe />}
                        </span>
                        <div className="policy-name-text">
                            <span className="policy-row-title" title={policy.name}>{policy.name}</span>
                            <span className="policy-row-subtitle">
                                {isRaw ? t('common.rawJson') : t('common.totalRules', { count: ruleCount })}
                            </span>
                        </div>
                    </div>
                );
            }
            case 'dnsServer': {
                const serverId = getPolicyServer(policy);
                if (!serverId) return null;
                const dnsServer = dnsServers.find(s => s.id === serverId);
                const displayLabel = dnsServer ? (dnsServer.name || dnsServer.id) : getServerLabel(serverId, t);
                const tone = getServerTone(serverId);
                return (
                    <span
                        className={cn('policy-chip', tone !== 'neutral' && `policy-chip-${tone}`)}
                        title={displayLabel}
                    >
                        {displayLabel}
                    </span>
                );
            }
            case 'preferredDns':
                // 新版数据结构:per-profile preferred_server 已移除
                return null;
            default:
                return null;
        }
    };

    // 下拉菜单渲染
    const renderDropdown = (policy: DnsPolicy, position: { top: number; left: number }, close: () => void) => {
        return (
            <DnsPolicyRowDropdown
                policy={policy}
                position={position}
                onViewDetail={(p) => { close(); onViewDetail(p); }}
                onEdit={(p) => { close(); onEdit(p); }}
                onDelete={(id, name) => { close(); onDelete(id, name); }}
            />
        );
    };

    // 未匹配 DNS 服务器设置条
    const unmatchedServerLabel = useMemo(() => {
        if (unmatchedServer === undefined) return null;
        const dnsServer = dnsServers.find(s => s.id === unmatchedServer);
        const displayLabel = dnsServer ? (dnsServer.name || dnsServer.id) : getServerLabel(unmatchedServer, t);
        return (
            <div
                className="group mb-2 flex items-center gap-3 rounded-xl border border-[var(--app-accent-border)]/60 bg-gradient-to-r from-[var(--app-accent-soft)]/40 to-[var(--app-panel-soft)]/30 px-4 py-2.5 text-[13px] cursor-pointer transition-all hover:shadow-[0_4px_16px_rgba(31,119,255,0.08)] hover:border-[var(--app-accent)]/40 hover:from-[var(--app-accent-soft)]/60 hover:to-[var(--app-accent-soft)]/20"
                onClick={onUnmatchedServerClick}
            >
                <span className="inline-flex items-center justify-center w-8 h-8 rounded-xl bg-gradient-to-br from-[var(--app-accent)]/20 to-[var(--app-accent)]/5 shadow-inner shrink-0 ring-1 ring-[var(--app-accent)]/15">
                    <Lightbulb className="w-4 h-4 text-[var(--app-accent-strong)]" />
                </span>
                <div className="flex flex-col gap-0.5 min-w-0">
                    <span className="font-semibold text-[#1a1a1a] dark:text-white leading-tight">{t('dnsPolicies.unmatchedServer.label')}</span>
                    <span className="text-[11px] text-[var(--app-text-tertiary)] leading-tight hidden md:block">
                        {t('dnsPolicies.unmatchedServer.description')}
                    </span>
                </div>
                <span className="flex-1" />
                <span className="inline-flex items-center gap-1.5">
                    <span className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--app-accent-border)]/70 bg-gradient-to-b from-white/80 to-[var(--app-accent-soft)]/40 dark:from-white/[0.03] dark:to-[var(--app-accent)]/[0.08] px-3 py-1 text-[11px] font-semibold text-[var(--app-accent-strong)] shadow-sm">
                        {displayLabel}
                    </span>
                </span>
                <ChevronRight className="w-4 h-4 text-[var(--app-text-tertiary)] group-hover:text-[var(--app-accent)] transition-colors shrink-0" />
            </div>
        );
    }, [unmatchedServer, dnsServers, t, onUnmatchedServerClick]);

    return (
        <div className="flex flex-col flex-1 min-h-0">
            <PolicyListTable<DnsPolicy>
                items={policies}
                columns={columns}
                renderCell={renderCell}
                searchFields={searchFields}
                searchPlaceholder={t('policies.listSearchPlaceholder')}
                showIndexColumn={true}
                onAdd={onAdd}
                onToggleEnabled={onToggleEnabled}
                onEdit={onEdit}
                renderDropdown={renderDropdown}
                onReorder={policies.length > 0 ? onReorder : undefined}
                noMatchText={t('policies.noMatchingPolicies')}
                emptyState={<DnsPolicyEmptyState onAdd={onAdd} />}
                toolbarAboveExtra={unmatchedServerLabel}
            />
        </div>
    );
}
