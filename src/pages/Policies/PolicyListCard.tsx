import React, { useEffect, useState, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Badge } from '../../components/ui/Surface';
import { Button } from '../../components/ui/Button';
import { Download, Lightbulb, ChevronRight, Code2, SlidersHorizontal } from 'lucide-react';
import { cn } from '../../lib/utils';
import type { Policy } from '../../types/policy';
import type { PolicyFinalOutboundValue } from './usePolicyFinalOutbound';
import { PolicyListTable, type ColumnDef } from '../../components/PolicyListTable';
import { getOutboundLabel, getOutboundTone, getPolicyOutbound, getPolicyRuleSets, getPolicyMatchCount, isOutboundDisplayable } from './utils';
import { getGroupNamesFromSettings, normalizeOutboundSource } from '../../services/outbound-sources';
import { PolicyRowDropdown } from './PolicyRowDropdown';

interface PolicyListCardProps {
    policies: Policy[];
    onAdd: () => void;
    onImportTemplate: () => void;
    onEdit: (policy: Policy) => void;
    onViewDetail: (policy: Policy) => void;
    onDelete: (id: string, name: string) => void;
    onToggleEnabled: (policy: Policy) => void;
    onReorder?: (itemId: string, oldIndex: number, newIndex: number, visibleOrderedIds: string[]) => void;
    /** 未匹配时的出站设置值 */
    policyFinalOutbound?: PolicyFinalOutboundValue;
    /** 点击未匹配出站行时的回调（打开设置弹窗） */
    onFinalOutboundClick?: () => void;
}

export function PolicyListCard({
    policies,
    onAdd,
    onImportTemplate,
    onEdit,
    onViewDetail,
    onDelete,
    onToggleEnabled,
    onReorder,
    policyFinalOutbound,
    onFinalOutboundClick,
}: PolicyListCardProps) {
    const { t } = useTranslation();

    // 列定义(新版数据结构:per-profile preferred_outbound 已移除,出站只在 outbound 列)
    const columns: ColumnDef<Policy>[] = useMemo(() => [
        {
            id: 'name',
            header: t('policies.tableColName'),
            width: 'minmax(140px, 1.6fr)',
        },
        {
            id: 'outbound',
            header: t('policies.tableColOutbound'),
            width: 'minmax(90px, 0.8fr)',
            align: 'center',
            nowrap: true,
        },
    ], [t]);

    // 搜索字段
    const searchFields = useMemo(() => (policy: Policy) => {
        const fields = [
            policy.name,
            getPolicyOutbound(policy),
            getOutboundLabel(getPolicyOutbound(policy), t),
            ...getPolicyRuleSets(policy),
        ];
        return fields;
    }, [t]);

    // 单元格渲染
    const renderCell = (policy: Policy, columnId: string, _index: number) => {
        switch (columnId) {
            case 'name': {
                const isRaw = policy.type === 'raw';
                const ruleCount = getPolicyMatchCount(policy);
                return (
                    <div className="policy-name-cell">
                        <span className={cn('policy-row-icon', isRaw && 'policy-row-icon-muted')}>
                            {isRaw ? <Code2 /> : <SlidersHorizontal />}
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
            case 'outbound': {
                const outbound = getPolicyOutbound(policy);
                if (!isOutboundDisplayable(outbound)) return null;
                const tone = getOutboundTone(outbound as string);
                const label = getOutboundLabel(outbound, t);
                return (
                    <span
                        className={cn('policy-chip', tone !== 'neutral' && `policy-chip-${tone}`)}
                        title={label}
                    >
                        {label}
                    </span>
                );
            }
            case 'preferredOutbound':
                // 新版数据结构:per-profile preferred_outbound 已移除
                return null;
            default:
                return null;
        }
    };

    // 下拉菜单渲染
    const renderDropdown = (policy: Policy, position: { top: number; left: number }, close: () => void) => {
        return (
            <PolicyRowDropdown
                policy={policy}
                position={position}
                onViewDetail={(p) => { close(); onViewDetail(p); }}
                onEdit={(p) => { close(); onEdit(p); }}
                onDelete={(id, name) => { close(); onDelete(id, name); }}
            />
        );
    };

    // 工具栏右侧额外内容（导入按钮）
    const toolbarRightExtra = (
        <Button variant="secondary" size="sm" className="h-8 rounded-md border-[var(--app-stroke)] bg-[var(--app-panel)]/75 px-3 text-[12px] shadow-none" onClick={onImportTemplate}>
            <Download className="w-3.5 h-3.5 mr-1" />{t('common.import')}
        </Button>
    );

    // 未匹配出站设置条
    const finalOutboundBar = useMemo(() => {
        if (policyFinalOutbound === undefined) return null;
        const outboundLabel = getOutboundLabel(policyFinalOutbound, t);
        return (
            <div
                className="group mb-2 flex items-center gap-3 rounded-xl border border-[var(--app-accent-border)]/60 bg-gradient-to-r from-[var(--app-accent-soft)]/40 to-[var(--app-panel-soft)]/30 px-4 py-2.5 text-[13px] cursor-pointer transition-all hover:shadow-[0_4px_16px_rgba(31,119,255,0.08)] hover:border-[var(--app-accent)]/40 hover:from-[var(--app-accent-soft)]/60 hover:to-[var(--app-accent-soft)]/20"
                onClick={onFinalOutboundClick}
            >
                <span className="inline-flex items-center justify-center w-8 h-8 rounded-xl bg-gradient-to-br from-[var(--app-accent)]/20 to-[var(--app-accent)]/5 shadow-inner shrink-0 ring-1 ring-[var(--app-accent)]/15">
                    <Lightbulb className="w-4 h-4 text-[var(--app-accent-strong)]" />
                </span>
                <div className="flex flex-col gap-0.5 min-w-0">
                    <span className="font-semibold text-[#1a1a1a] dark:text-white leading-tight">{t('policies.finalOutbound.label')}</span>
                    <span className="text-[11px] text-[var(--app-text-tertiary)] leading-tight hidden md:block">
                        {t('policies.finalOutbound.description')}
                    </span>
                </div>
                <span className="flex-1" />
                <span className="inline-flex items-center gap-1.5">
                    <span className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--app-accent-border)]/70 bg-gradient-to-b from-white/80 to-[var(--app-accent-soft)]/40 dark:from-white/[0.03] dark:to-[var(--app-accent)]/[0.08] px-3 py-1 text-[11px] font-semibold text-[var(--app-accent-strong)] shadow-sm">
                        {outboundLabel}
                    </span>
                </span>
                <ChevronRight className="w-4 h-4 text-[var(--app-text-tertiary)] group-hover:text-[var(--app-accent)] transition-colors shrink-0" />
            </div>
        );
    }, [policyFinalOutbound, t, onFinalOutboundClick]);

    return (
        <div className="flex flex-col flex-1 min-h-0">
            <PolicyListTable<Policy>
                items={policies}
                columns={columns}
                renderCell={renderCell}
                searchFields={searchFields}
                searchPlaceholder={t('policies.listSearchPlaceholder')}
                toolbarRightExtra={toolbarRightExtra}
                toolbarAboveExtra={finalOutboundBar}
                showIndexColumn={true}
                onAdd={onAdd}
                onToggleEnabled={onToggleEnabled}
                onEdit={onEdit}
                renderDropdown={renderDropdown}
                onReorder={onReorder}
                noMatchText={t('policies.noMatchingPolicies')}
            />
        </div>
    );
}
