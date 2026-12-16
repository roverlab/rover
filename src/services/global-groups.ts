import { CHAIN_FRONT_TAG, CHAIN_BACK_TAG } from '../types/chain-proxy';

export const GROUP_RULES = 'global-group-rules';
/** 全局设置中保存各 selector 分组所选节点的映射(JSON: 分组名 -> 节点名)。 */
export const PROXY_SELECTIONS_SETTING = 'proxy-selections';

export function parseProxySelections(raw: string | undefined | null): Record<string, string> {
  if (!raw) return {};
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const result: Record<string, string> = {};
    for (const [group, node] of Object.entries(parsed)) {
      if (group && typeof node === 'string' && node) result[group] = node;
    }
    return result;
  } catch {
    return {};
  }
}
const reserved = new Set(['selector_out', 'block_out', 'direct_out', CHAIN_BACK_TAG, CHAIN_FRONT_TAG, 'GLOBAL', 'DIRECT', 'REJECT']);
const defaultUrl = 'https://www.gstatic.com/generate_204';
const testOptions = `url=${defaultUrl}, interval=1200, tolerance=50`;
const regionalRules = `🇭🇰 香港节点 = url-test, policy-regex-filter=(港|HK|Hong.?Kong), ${testOptions}
🇺🇸 美国节点 = url-test, policy-regex-filter=(美|US|USA|United.?States|America), ${testOptions}
🇯🇵 日本节点 = url-test, policy-regex-filter=(日|JP|Japan), ${testOptions}
🇹🇼 台湾节点 = url-test, policy-regex-filter=(台|臺|TW|Taiwan), ${testOptions}
🇸🇬 新加坡节点 = url-test, policy-regex-filter=(坡|SG|Singapore), ${testOptions}
🇰🇷 韩国节点 = url-test, policy-regex-filter=(韩|韓|KR|Korea), ${testOptions}`;

export const DEFAULT_GROUP_RULES = `🚀 节点选择 = select, ♻️ 自动选择, 🇭🇰 香港节点, 🇺🇸 美国节点, 🇯🇵 日本节点, 🇹🇼 台湾节点, 🇸🇬 新加坡节点, 🇰🇷 韩国节点
♻️ 自动选择 = url-test, 🇭🇰 香港节点, 🇺🇸 美国节点, 🇯🇵 日本节点, 🇹🇼 台湾节点, 🇸🇬 新加坡节点, 🇰🇷 韩国节点, ${testOptions}
${regionalRules}`;

export interface GroupRule {
  name: string;
  type: 'urltest' | 'selector';
  line: number;
  match?: RegExp;
  references: string[];
  url: string;
  interval: number;
  tolerance: number;
  alive: boolean;
  icon: string;
}

// 引用列表在参数之前。只在下一个键值对前切分，保留正则量词和 URL 查询串。
const optionSeparator = /,\s*(?=[a-z][\w-]*\s*=)/i;

/** 旧规则仅在读取时转换，用户保存前不改动数据库。 */
export function upgradeGroupRules(text: string): string {
  return text.split(/\r?\n/).map(raw => {
    const legacy = /^(url-latency-benchmark|static)\s*=\s*(.+)$/i.exec(raw.trim());
    if (!legacy) return raw;
    const [name, ...options] = legacy[2].split(optionSeparator);
    if (!options.some(option => /^server-tag-regex\s*=/i.test(option))) return raw;
    const isTest = legacy[1].toLowerCase() !== 'static';
    const parts = options.map(option => option.replace(/^server-tag-regex\s*=\s*/i, 'policy-regex-filter=')
      .replace(/^check-interval\s*=\s*/i, 'interval='));
    if (isTest) parts.push('url=http://www.gstatic.com/generate_204');
    return [`${name.trim()} = ${isTest ? 'url-test' : 'select'}`, ...parts].join(', ');
  }).join('\n');
}

function readGroupRules(text: string) {
  const byName = new Map<string, GroupRule>();
  for (const [index, raw] of upgradeGroupRules(text).split('\n').entries()) {
    const line = raw.trim();
    if (!line || line.startsWith('#') || /^\[Proxy Group\]$/i.test(line)) continue;
    const fail = (reason: string): never => { throw new Error(`第 ${index + 1} 行：${reason}`); };
    const [head, ...parts] = line.split(optionSeparator);
    const [definition, ...references] = head.split(',').map(item => item.trim());
    const header = /^([^=]+?)\s*=\s*(url-test|select)$/i.exec(definition);
    if (!header) throw new Error(`第 ${index + 1} 行：请用「组名 = url-test, …」或「组名 = select, …」`);
    const name = header[1].trim();
    if (!name || reserved.has(name) || byName.has(name)) fail('分组名称重复或已被占用');
    const type = header[2].toLowerCase() === 'select' ? 'selector' : 'urltest';
    if (references.some(ref => !ref || ref.includes('='))) fail('请在参数前列出引用的分组名称');
    const fields = new Map<string, string>();
    for (const part of parts) {
      const at = part.indexOf('=');
      const key = part.slice(0, at).trim().toLowerCase();
      if (!['policy-regex-filter', 'url', 'interval', 'tolerance', 'alive-checking', 'img-url'].includes(key) || fields.has(key)) fail(`未知或重复参数 ${key}`);
      const value = part.slice(at + 1).trim();
      if (!value && key !== 'img-url') fail(`${key} 不能为空`);
      fields.set(key, value);
    }
    const pattern = fields.get('policy-regex-filter');
    if (!pattern && !references.length) fail('请提供 policy-regex-filter 或引用其他分组');
    let match: RegExp | undefined;
    if (pattern) {
      try { match = new RegExp(pattern.replace(/\(\?i\)/g, ''), 'i'); }
      catch { fail('正则表达式无效'); }
    }
    const url = fields.get('url') ?? defaultUrl;
    if (!/^https?:\/\/[^\s]+$/i.test(url) || !URL.canParse(url)) fail('测速地址应为有效的 HTTP 或 HTTPS 链接');
    const interval = Number(fields.get('interval') ?? 1200);
    const tolerance = Number(fields.get('tolerance') ?? 50);
    const alive = fields.get('alive-checking')?.toLowerCase() ?? 'true';
    const icon = fields.get('img-url') ?? '';
    if (!Number.isSafeInteger(interval) || interval < 1 || interval > 86400) fail('检测间隔应为 1–86400 秒');
    if (!Number.isInteger(tolerance) || tolerance < 0 || tolerance > 65535) fail('容差应为 0–65535 毫秒');
    if (!['true', 'false'].includes(alive)) fail('alive-checking 仅支持 true / false');
    if (icon && !/^https:\/\/[^\s]+$/i.test(icon)) fail('图标请使用 HTTPS 链接');
    byName.set(name, { name, type, line: index + 1, references: [...new Set(references)], match, url, interval, tolerance, icon, alive: alive === 'true' });
  }
  if (!byName.size) throw new Error('至少保留一个有效分组');

  // 支持向后引用。按依赖顺序检查空组，但输出仍按用户的声明顺序。
  const ordered = new Set<GroupRule>();
  const visiting = new Set<string>();
  function visit(rule: GroupRule) {
    if (ordered.has(rule)) return;
    visiting.add(rule.name);
    for (const ref of rule.references) {
      const target = byName.get(ref);
      if (!target) throw new Error(`第 ${rule.line} 行：找不到分组「${ref}」`);
      if (visiting.has(ref)) throw new Error(`第 ${rule.line} 行：分组「${rule.name}」循环引用「${ref}」`);
      visit(target);
    }
    visiting.delete(rule.name);
    ordered.add(rule);
  }
  const rules = [...byName.values()];
  rules.forEach(visit);
  return { rules, ordered };
}

export function parseGroupRules(text: string): GroupRule[] {
  return readGroupRules(text).rules;
}

export function groupSelector(tags: string[]) {
  return { type: 'selector' as const, tag: 'selector_out', outbounds: tags, default: tags[0] };
}

// 只合并节点，不拼接不同来源的路由、DNS、监听端口或订阅内置分组。
// 节点统一重命名为「订阅名称 | 节点名称」，方便区分不同订阅的同名节点。
export async function aggregateProfiles(
  profiles: { id: string; name?: string }[], settings: Record<string, string>,
  load: (id: string, skipRules: boolean) => Promise<{ config: any; profile?: any }>,
) {
  const text = settings[GROUP_RULES] ?? DEFAULT_GROUP_RULES;
  const { rules, ordered } = readGroupRules(text);
  const used = new Set([...reserved, ...rules.map(r => r.name)]);
  const nodes: any[] = [];
  const matches = new Map(rules.map(rule => [rule.name, [] as string[]]));
  let base: any;
  let baseId = '';
  let firstFailure: unknown;
  for (const { id, name } of profiles) {
    let config: any;
    let profile: any;
    try { ({ config, profile } = await load(id, true)); }
    catch (error) {
      firstFailure ??= error;
      console.warn('[Groups] Skipping unreadable profile', id);
      continue;
    }
    if (!Array.isArray(config?.outbounds)) continue;
    // 订阅名称唯一，前缀保证跨订阅的节点 tag 互不冲突；仅同订阅内重名或撞上系统 tag 时追加序号。
    const profileName = String(profile?.name ?? name ?? '').trim() || id;
    const local = new Map<string, string>();
    const start = nodes.length;
    for (const node of config.outbounds) {
      if (!node?.type || typeof node.tag !== 'string' || !node.tag.trim() || ['selector', 'urltest', 'direct', 'block', 'dns', 'reject'].includes(node.type)) continue;
      const original = node.tag;
      const prefixed = `${profileName} | ${original}`;
      let tag = prefixed;
      let suffix = 2;
      while (used.has(tag)) tag = `${prefixed} [${suffix++}]`;
      used.add(tag);
      if (!local.has(original)) local.set(original, tag);
      nodes.push({ ...node, tag });
      // 分组匹配仍按节点原始名称，避免订阅名称参与地区正则匹配。
      for (const rule of rules) {
        if (rule.match?.test(original)) matches.get(rule.name)!.push(tag);
      }
    }
    if (nodes.length === start) continue;
    for (let i = start; i < nodes.length; i++) {
      const node = nodes[i];
      if (node.detour && local.has(node.detour)) node.detour = local.get(node.detour);
    }
    if (!base) { base = { outbounds: config.outbounds }; baseId = id; }
    // 来源自带的分组已被移除，避免其名称继续作为节点的 detour。
    const removed = new Set(config.outbounds.filter((o: any) => ['selector', 'urltest'].includes(o?.type)).map((o: any) => o.tag));
    for (let i = start; i < nodes.length; i++) {
      if (removed.has(nodes[i].detour)) throw new Error('订阅节点依赖已移除的源分组，请先调整订阅中的 detour');
    }
  }
  if (!base) throw firstFailure ?? new Error('没有可用的订阅节点');
  // 只保留有成员的子组，不能将引用展开成节点，否则上层组会绕过子组的选择。
  for (const rule of ordered) {
    const refs = rule.references.filter(ref => matches.get(ref)!.length > 0);
    matches.get(rule.name)!.unshift(...refs);
  }
  const groups = rules.flatMap(r => {
    const outbounds = matches.get(r.name)!;
    if (!outbounds.length) return [];
    const group = { type: r.type, tag: r.name, outbounds };
    if (r.type === 'selector') return [group];
    // sing-box 通过 idle_timeout 控制空闲时是否继续测速，不接受 alive-checking 字段。
    return [{ ...group, url: r.url, interval: `${r.interval}s`, tolerance: r.tolerance,
      idle_timeout: `${r.alive ? Math.max(86400, 2 * r.interval) : r.interval}s` }];
  });
  // 兼容已保存的旧版纯地区模板。
  if (!groups.length && ![DEFAULT_GROUP_RULES, regionalRules].includes(text.trim())) {
    throw new Error('没有分组匹配可用节点，请检查分组规则');
  }
  base.outbounds = [...nodes, ...groups];
  base.route ??= {};
  base.dns ??= {};
  return { config: base, profileId: baseId };
}

// 原订阅的组和节点可能已失效。普通代理路由统一跟随全局选择，保留直连、拦截和明确的全局分组。
export function normalizeGroupRoutes(config: any) {
  const valid = new Set(['selector_out', 'direct_out', 'block_out']);
  for (const o of config.outbounds) valid.add(o.tag);
  function visit(rules: any[]) {
    for (const rule of rules ?? []) {
      if (typeof rule.outbound === 'string' && !valid.has(rule.outbound)) rule.outbound = 'selector_out';
      if (Array.isArray(rule.rules)) visit(rule.rules);
    }
  }
  visit(config.route?.rules);
  for (const server of config.dns?.servers ?? []) {
    if (server.detour && !valid.has(server.detour)) server.detour = 'selector_out';
  }
}
