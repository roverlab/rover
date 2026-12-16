import React from 'react';
import { useTranslation } from 'react-i18next';
import { createPortal } from 'react-dom';
import { motion, AnimatePresence } from 'framer-motion';
import { X, HelpCircle } from 'lucide-react';
import { OutboundSelector } from '../../components/OutboundSelector';

interface PolicySettingsModalProps {
    open: boolean;
    /** 未匹配出站(代理/直连/拒绝 + 区域节点组,与策略出站来源一致) */
    policyFinalOutbound: string;
    saving: boolean;
    onClose: () => void;
    onPolicyFinalOutboundChange: (value: string) => void;
}

export function PolicySettingsModal({
    open,
    policyFinalOutbound,
    saving,
    onClose,
    onPolicyFinalOutboundChange,
}: PolicySettingsModalProps) {
    const { t } = useTranslation();

    if (!open) return null;

    return createPortal(
        <AnimatePresence>
            <div className="fixed inset-0 z-[200] flex items-center justify-center p-4">
                <motion.div
                    initial={{ opacity: 0 }}
                    animate={{ opacity: 1 }}
                    exit={{ opacity: 0 }}
                    className="absolute inset-0 z-0 bg-black/40 backdrop-blur-sm"
                    onClick={onClose}
                />
                <motion.div
                    initial={{ opacity: 0, scale: 0.95, y: 10 }}
                    animate={{ opacity: 1, scale: 1, y: 0 }}
                    exit={{ opacity: 0, scale: 0.95, y: 10 }}
                    className="relative z-10 w-full max-w-md flex flex-col bg-[var(--app-panel)] border border-[var(--app-stroke)] rounded-[20px] shadow-[var(--shadow-elevated)] overflow-hidden"
                    style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}
                    onClick={e => e.stopPropagation()}
                >
                    {/* Header */}
                    <div className="flex shrink-0 items-center justify-between px-6 py-4 border-b border-[var(--app-divider)] bg-[var(--app-bg-secondary)]/50">
                        <h2 className="text-[15px] font-semibold text-[var(--app-text)]">
                            {t('policies.settingsTitle')}
                        </h2>
                        <button
                            type="button"
                            onClick={onClose}
                            className="inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--app-text-tertiary)] hover:bg-[var(--app-hover)] hover:text-[var(--app-text)] transition-colors -mr-2"
                            aria-label={t('common.close')}
                        >
                            <X className="w-4 h-4" />
                        </button>
                    </div>

                    {/* Content */}
                    <div className="p-6 space-y-4">
                        {/* Section Header */}
                        <div>
                            <div className="text-[14px] font-medium text-[var(--app-text)]">
                                {t('policies.finalOutbound.label')}
                            </div>
                            <p className="mt-1 text-[12px] text-[var(--app-text-tertiary)] leading-relaxed">
                                {t('policies.finalOutbound.description')}
                            </p>
                        </div>

                        {/* 出站来源选择器(与编辑策略弹窗一致:代理/直连/拒绝 + 区域节点组) */}
                        <OutboundSelector
                            value={policyFinalOutbound}
                            onChange={(tag) => { if (tag) void onPolicyFinalOutboundChange(tag); }}
                            disabled={saving}
                        />

                        {/* Help hint */}
                        <div className="flex items-start gap-2 pt-2 px-1">
                            <HelpCircle className="w-3.5 h-3.5 text-[var(--app-text-quaternary)] shrink-0 mt-0.5" />
                            <p className="text-[11px] text-[var(--app-text-quaternary)] leading-relaxed">
                                {t('policies.finalOutbound.hint')}
                            </p>
                        </div>
                    </div>
                </motion.div>
            </div>
        </AnimatePresence>,
        document.body
    );
}
