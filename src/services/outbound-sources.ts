/**
 * 出站来源(新版数据结构)
 *
 * 策略出站、DNS 服务器 detour 的可选来源统一为:
 *   代理(selector_out)/ 直连(direct_out)/ 拒绝(block_out)+ 区域节点组
 * 不再提供订阅出站节点。
 *
 * 区域节点组来自全局分组规则(global-group-rules)解析出的用户分组,
 * 分组名即配置中的出站 tag(与 aggregateProfiles 的 tag: r.name 一致)。
 */
import { DEFAULT_GROUP_RULES, GROUP_RULES, parseGroupRules } from './global-groups';

export interface OutboundSource {
    /** 出站 tag(写入 preferred_outbound / preferred_detour / rule.outbound 的值) */
    tag: string;
    /** 类型展示:selector/direct/block/urltest */
    type: string;
    /** 是否固定内置项 */
    builtin: boolean;
}

/** 固定内置来源 */
export const FIXED_OUTBOUND_SOURCES: OutboundSource[] = [
    { tag: 'selector_out', type: 'selector', builtin: true },
    { tag: 'direct_out', type: 'direct', builtin: true },
    { tag: 'block_out', type: 'block', builtin: true },
];

const FIXED_TAGS = new Set(FIXED_OUTBOUND_SOURCES.map(s => s.tag));

/** 内置来源的本地化名称(i18n key);区域节点组的 tag 本身就是可读名称,无需映射 */
export const OUTBOUND_SOURCE_LABEL_KEYS: Record<string, string> = {
    selector_out: 'outbound.proxy',
    direct_out: 'outbound.directOut',
    block_out: 'outbound.blockOut',
};

/**
 * 解析全局分组规则中的用户分组名(即区域节点组 tag 列表)。
 * 解析失败(用户配置非法)时返回空数组,出站来源退化为固定三项。
 */
export function getGroupNamesFromSettings(settings: Record<string, string>): string[] {
    const text = settings[GROUP_RULES] ?? DEFAULT_GROUP_RULES;
    try {
        return parseGroupRules(text).map(r => r.name);
    } catch (e) {
        console.warn('[OutboundSources] failed to parse group rules:', e);
        return [];
    }
}

/** 全部可选出站来源(固定三项 + 区域节点组) */
export function getOutboundSourcesFromSettings(settings: Record<string, string>): OutboundSource[] {
    const groupTypes = new Map<string, string>();
    const text = settings[GROUP_RULES] ?? DEFAULT_GROUP_RULES;
    try {
        for (const r of parseGroupRules(text)) groupTypes.set(r.name, r.type);
    } catch (e) {
        console.warn('[OutboundSources] failed to parse group rules:', e);
    }
    return [
        ...FIXED_OUTBOUND_SOURCES,
        ...[...groupTypes.entries()].map(([tag, type]) => ({ tag, type, builtin: false })),
    ];
}

/** 异步版本:读取全局分组规则设置 */
export async function getOutboundSources(): Promise<OutboundSource[]> {
    const settings = await window.ipcRenderer.db.getAllSettings();
    return getOutboundSourcesFromSettings(settings);
}

/** tag 是否为合法出站来源(固定三项或用户分组) */
export function isValidOutboundSource(tag: string | null | undefined, groupNames: string[]): boolean {
    if (!tag) return false;
    return FIXED_TAGS.has(tag) || groupNames.includes(tag);
}

/** 归一化:非法(如旧的订阅节点值)重置为代理 selector_out;空值原样返回 */
export function normalizeOutboundSource(tag: string | null | undefined, groupNames: string[]): string | null {
    if (!tag) return null;
    return isValidOutboundSource(tag, groupNames) ? tag : 'selector_out';
}
