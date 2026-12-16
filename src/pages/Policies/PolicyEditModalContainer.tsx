import React, { useMemo } from 'react';
import type { Policy } from '../../types/policy';
import { getPolicyRuleSet } from '../../services/policy';
import { useTranslation } from 'react-i18next';
import {
    PolicyEditModalBase,
    type PolicyEditFormStateBase,
    type PolicyFieldConfig,
} from './PolicyEditModalBase';
import {
    PolicyEditModalBaseContainer,
    createGetInitialFormState,
    createBuildPolicyData,
    type BasePolicy,
    type PolicyFieldDataConfig,
} from './PolicyEditModalBaseContainer';

// 新版数据结构:策略只有 outbound 一个出站字段(代理/直连/拒绝+区域节点组),
// per-profile 的 preferred_outbound 概念已移除
export interface PolicyEditFormState extends PolicyEditFormStateBase {
    outbound: string;
}

export interface PolicyEditModalContainerProps {
    open: boolean;
    editingPolicy: Policy | null;
    policiesCount: number;
    onClose: () => void;
    onSaved: () => void;
    addNotification: (message: string, type?: 'success' | 'error' | 'info') => void;
}

// Policy字段数据配置（用于工厂函数）- 出站来源为动态列表(区域节点组),不校验固定值
const POLICY_FIELD_DATA_CONFIG: PolicyFieldDataConfig<PolicyEditFormState> = {
    fieldName: 'outbound',
    defaultValue: 'selector_out',
    validValues: [],
};

const getInitialFormState = createGetInitialFormState(POLICY_FIELD_DATA_CONFIG);

const buildPolicyData = createBuildPolicyData(POLICY_FIELD_DATA_CONFIG);

export function PolicyEditModalContainer({
    open,
    editingPolicy,
    policiesCount,
    onClose,
    onSaved,
    addNotification,
}: PolicyEditModalContainerProps) {
    const { t } = useTranslation();

    const outboundFieldConfig: PolicyFieldConfig<PolicyEditFormState> = useMemo(
        () => ({
            fieldName: 'outbound',
            fieldLabel: t('policies.fieldOutbound'),
            options: [],
            outboundSelector: true,
        }),
        [t]
    );

    return (
        <PolicyEditModalBaseContainer<PolicyEditFormState, BasePolicy>
            open={open}
            editingPolicy={editingPolicy as unknown as BasePolicy | null}
            policiesCount={policiesCount}
            onClose={onClose}
            onSaved={onSaved}
            addNotification={addNotification}
            getPolicyRuleSet={(policy) => getPolicyRuleSet(policy as unknown as Policy)}
            getInitialFormState={getInitialFormState}
            buildPolicyData={(params) => buildPolicyData({ ...params, addNotification, t })}
            savePolicy={async ({ editingPolicy, policyData }) => {
                const policy = editingPolicy as unknown as Policy | null;
                if (policy) {
                    await window.ipcRenderer.db.updatePolicy(policy.id, policyData);
                } else {
                    await window.ipcRenderer.db.addPolicy(policyData);
                }

                // 异步生成配置，不阻塞UI
                window.ipcRenderer.core.generateConfig().catch((err) => {
                    console.error('Failed to generate config:', err);
                });
            }}
            renderModal={({
                open,
                editingPolicy,
                form,
                ruleSetGroups,
                showRuleSetModal,
                onClose,
                onFormChange,
                setShowRuleSetModal,
                onSave,
                addNotification,
            }) => {
                const policy = editingPolicy as unknown as Policy | null;

                return (
                    <PolicyEditModalBase
                        open={open}
                        title={t('policies.policyEntity')}
                        editingPolicy={policy}
                        form={form}
                        ruleSetGroups={ruleSetGroups}
                        showRuleSetModal={showRuleSetModal}
                        onClose={onClose}
                        onFormChange={onFormChange}
                        setShowRuleSetModal={setShowRuleSetModal}
                        onSave={onSave}
                        addNotification={addNotification}
                        fieldConfig={outboundFieldConfig}
                    />
                );
            }}
        />
    );
}
