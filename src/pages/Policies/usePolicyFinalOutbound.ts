import { useState, useEffect, useCallback } from 'react';
import { getGroupNamesFromSettings, isValidOutboundSource } from '../../services/outbound-sources';

/**
 * 未匹配出站(policy-final-outbound)
 * 新版数据结构:取值为 代理/直连/拒绝 + 区域节点组 之一(与策略出站来源一致)
 */
export type PolicyFinalOutboundValue = string;

/** 读取并校验已保存的值:非法(如旧订阅节点值)时回退代理 */
async function loadValidFinalOutbound(): Promise<string> {
    const saved = await window.ipcRenderer.db.getSetting('policy-final-outbound', 'selector_out');
    const settings = await window.ipcRenderer.db.getAllSettings();
    return isValidOutboundSource(saved, getGroupNamesFromSettings(settings)) ? saved : 'selector_out';
}

export function usePolicyFinalOutbound() {
    const [value, setValue] = useState<PolicyFinalOutboundValue>('selector_out');
    const [saving, setSaving] = useState(false);

    useEffect(() => {
        loadValidFinalOutbound()
            .then(setValue)
            .catch((err) => console.error('Failed to load policy final outbound:', err));
    }, []);

    const refresh = useCallback(async () => {
        try {
            setValue(await loadValidFinalOutbound());
        } catch (err) {
            console.error('Failed to refresh policy final outbound:', err);
        }
    }, []);

    const onChange = useCallback(async (newValue: PolicyFinalOutboundValue): Promise<void> => {
        if (newValue === value || saving) return;
        const previous = value;
        setValue(newValue);
        setSaving(true);
        try {
            await window.ipcRenderer.db.setPolicyFinalOutbound(newValue);
        } catch (err) {
            setValue(previous);
            throw err;
        } finally {
            setSaving(false);
        }
    }, [value, saving]);

    return { value, saving, onChange, refresh };
}
