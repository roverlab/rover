import React from 'react';
import { useTranslation } from 'react-i18next';
import type { DnsPolicy } from '../../types/dns-policy';
import { getDnsPolicyRuleSet } from '../../services/dns-policy';
import {
    PolicyEditModalBase,
    type PolicyEditFormStateBase,
    type PolicyFieldConfig,
} from '../Policies/PolicyEditModalBase';
import {
    PolicyEditModalBaseContainer,
    createGetInitialFormState,
    createBuildPolicyData,
    type BasePolicy,
    type PolicyFieldDataConfig,
} from '../Policies/PolicyEditModalBaseContainer';

// 新版数据结构:DNS 策略只绑定全局 DNS 服务器(server 字段),
// per-profile 的 preferred_server(订阅 DNS 服务器)概念已移除
export interface DnsPolicyEditFormState extends PolicyEditFormStateBase {
    server: string;
}

export interface DnsPolicyEditModalContainerProps {
    open: boolean;
    editingPolicy: DnsPolicy | null;
    policiesCount: number;
    onClose: () => void;
    onSaved: () => void;
    addNotification: (message: string, type?: 'success' | 'error' | 'info') => void;
}

// DNS策略字段数据配置（用于工厂函数）- 动态DNS服务器，无固定有效值
const DNS_FIELD_DATA_CONFIG: PolicyFieldDataConfig<DnsPolicyEditFormState> = {
    fieldName: 'server',
    defaultValue: '',
    validValues: [], // 动态验证，接受任何值
};

// DNS策略字段UI配置（用于Modal渲染）- 使用空选项，实际选项从数据库动态加载
const DNS_FIELD_CONFIG_BASE: Omit<PolicyFieldConfig<DnsPolicyEditFormState>, 'fieldLabel'> = {
    fieldName: 'server',
    options: [], // 动态加载
};

const getInitialFormState = createGetInitialFormState(DNS_FIELD_DATA_CONFIG);

const buildPolicyData = createBuildPolicyData(
    DNS_FIELD_DATA_CONFIG,
    () => ({})
);

export function DnsPolicyEditModalContainer({
    open,
    editingPolicy,
    policiesCount,
    onClose,
    onSaved,
    addNotification,
}: DnsPolicyEditModalContainerProps) {
    const { t } = useTranslation();

    return (
        <PolicyEditModalBaseContainer<DnsPolicyEditFormState, BasePolicy>
            open={open}
            editingPolicy={editingPolicy as unknown as BasePolicy | null}
            policiesCount={policiesCount}
            onClose={onClose}
            onSaved={onSaved}
            addNotification={addNotification}
            getPolicyRuleSet={(policy) => getDnsPolicyRuleSet(policy as unknown as DnsPolicy)}
            getInitialFormState={getInitialFormState}
            buildPolicyData={(params) => buildPolicyData({ ...params, addNotification })}
            savePolicy={async ({ editingPolicy, policyData }) => {
                const dnsPolicy = editingPolicy as unknown as DnsPolicy | null;
                if (dnsPolicy) {
                    await window.ipcRenderer.db.updateDnsPolicy(dnsPolicy.id, policyData);
                } else {
                    await window.ipcRenderer.db.addDnsPolicy(policyData);
                }

                // 异步生成配置，不阻塞UI
                window.ipcRenderer.core.generateConfig().catch(console.error);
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
                // DNS服务器列表
                const [dnsServers, setDnsServers] = React.useState<Array<{ id: string; name?: string; type: string }>>([]);

                const policy = editingPolicy as unknown as DnsPolicy | null;

                React.useEffect(() => {
                    if (open) {
                        window.ipcRenderer.db.getDnsServers().then((servers) => {
                            setDnsServers(
                                ((servers as Array<{ id: string; name?: string; type: string; enabled?: boolean }>) || [])
                                    .filter(s => s.enabled !== false)
                            );
                        });
                    }
                }, [open]);

                // 构建动态的DNS服务器选项（显示 name，值使用 id）
                const dynamicDnsServerOptions = React.useMemo(() => {
                    return dnsServers.map(s => ({
                        value: s.id,
                        label: s.name ? `${s.name} (${s.type})` : `${s.id} (${s.type})`,
                    }));
                }, [dnsServers]);

                // 构建动态的fieldConfig
                const dynamicFieldConfig: PolicyFieldConfig<DnsPolicyEditFormState> = {
                    ...DNS_FIELD_CONFIG_BASE,
                    fieldLabel: t('policies.fieldDnsServer'),
                    options: dynamicDnsServerOptions,
                };

                return (
                    <PolicyEditModalBase
                        open={open}
                        title={t('dnsPolicies.editModalTitle')}
                        editingPolicy={policy}
                        form={form}
                        ruleSetGroups={ruleSetGroups}
                        showRuleSetModal={showRuleSetModal}
                        onClose={onClose}
                        onFormChange={onFormChange}
                        setShowRuleSetModal={setShowRuleSetModal}
                        onSave={onSave}
                        addNotification={addNotification}
                        fieldConfig={dynamicFieldConfig}
                        ruleFieldsEditorTitle={t('common.ruleEditor')}
                    />
                );
            }}
        />
    );
}
