/**
 * 配置生成编排(渲染进程版)
 * 移植自 electron/config-file.ts 的编排逻辑:
 * 配置的转换/合并/写入文件 + 通知 Rust 重启内核。
 * 纯转换服务(convertClashToSingbox / policiesToSingboxConfig / dnsPoliciesToSingboxConfig)
 * 直接复用 src/services 下的现有实现。
 */

import yaml from 'js-yaml';
import { PROXY_SELECTIONS_SETTING, parseProxySelections, aggregateProfiles, groupSelector, normalizeGroupRoutes } from './global-groups';
import i18next from 'i18next';
import { convertClashToSingbox } from './singbox';
import { policiesToSingboxConfig, getPolicyRuleSet } from './policy';
import { dnsPoliciesToSingboxConfig } from './dns-policy';
import { getGroupNamesFromSettings, isValidOutboundSource } from './outbound-sources';
import {
  CHAIN_BACK_TAG,
  CHAIN_FRONT_TAG,
  CHAIN_PROXY_SETTING_KEY,
  isChainHopActive,
  parseChainProxySettings,
  type ChainSocksHop,
} from '../types/chain-proxy';

const ipc = () => (window as any).ipcRenderer;

// ============ 基础工具 ============

function isYaml(content: string): boolean {
  try {
    JSON.parse(content);
    return false;
  } catch {
    return true;
  }
}

async function hashContent(content: string): Promise<string> {
  try {
    const data = new TextEncoder().encode(content);
    const digest = await crypto.subtle.digest('SHA-256', data);
    return Array.from(new Uint8Array(digest)).map(b => b.toString(16).padStart(2, '0')).join('');
  } catch {
    // fallback: 简易哈希
    let h = 0;
    for (let i = 0; i < content.length; i++) {
      h = ((h << 5) - h + content.charCodeAt(i)) | 0;
    }
    return String(h);
  }
}

const profileConvertCache = new Map<string, { hash: string; converted: string }>();

export function invalidateProfileConvertCache(profileId: string): void {
  profileConvertCache.delete(profileId);
}

function convertYamlToSingbox(content: string, options?: { skipRules?: boolean }): string {
  const parsed = yaml.load(content) as any;
  if (!parsed) throw new Error(i18next.t('main.errors.configFile.parseYamlEmpty'));
  if (parsed.proxies && Array.isArray(parsed.proxies)) {
    const singboxConfig = convertClashToSingbox(parsed, options);
    return JSON.stringify(singboxConfig, null, 2);
  }
  throw new Error(i18next.t('main.errors.configFile.noProxiesInYaml'));
}

/** 获取 profile 配置(读取文件并解析为 JSON) */
async function getProfileConfig(profile: any, skipRules = false): Promise<{ config: any; profile: any }> {
  const profileId = profile.id;

  let content: string | null = await ipc().invoke('db:getProfileContent', profileId);

  if (!content) {
    if (profile.type === 'local') {
      throw new Error(i18next.t('main.errors.configFile.localProfileMissing'));
    } else if (profile.type === 'remote') {
      console.log(`Profile file missing, attempting to re-download for profile ${profileId}...`);
      if (!profile.url) {
        throw new Error(i18next.t('main.errors.configFile.remoteProfileNoUrl'));
      }
      content = await ipc().invoke('core:updateProfile', profileId);
    }
  }

  if (content && isYaml(content)) {
    const contentHash = await hashContent(content);
    if (skipRules) {
      console.log(`[Convert] profile=${profileId} skipRules=true, skipping rules conversion`);
      content = convertYamlToSingbox(content, { skipRules: true });
    } else {
      const cached = profileConvertCache.get(profileId);
      if (cached && cached.hash === contentHash) {
        console.log(`[ConvertCache] Hit profile=${profileId}`);
        content = cached.converted;
      } else {
        console.log('YAML content detected in profile, converting to sing-box JSON...');
        content = convertYamlToSingbox(content);
        profileConvertCache.set(profileId, { hash: contentHash, converted: content });
      }
    }
  }

  let config;
  try {
    config = JSON.parse(content!);
    if (Object.keys(config).length === 0) throw new Error(i18next.t('main.errors.configFile.configEmpty'));
  } catch (e: any) {
    throw new Error(i18next.t('main.errors.configFile.invalidSingboxJson').replace('{message}', e.message));
  }
  // 订阅只贡献节点/出站，忽略订阅里的 DNS、路由、监听端口、实验性配置等其它顶层字段
  if (Array.isArray(config.outbounds)) {
    config = { outbounds: config.outbounds };
  }
  return { config, profile };
}

// ============ hosts-override ============

function isIPv6(ip: string): boolean {
  return ip.includes(':');
}

function parseHostsOverrideLines(lines: string[]): Array<{ hostname: string; ip: string }> {
  const result: Array<{ hostname: string; ip: string }> = [];
  for (const line of lines) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const parts = trimmed.split(/\s+/);
    if (parts.length < 2) continue;
    const ip = parts[0];
    const hostnames = parts.slice(1).filter((h) => h && !h.startsWith('#'));
    for (const hostname of hostnames) {
      result.push({ hostname, ip });
    }
  }
  return result;
}

function hostsOverrideToDnsConfig(hostsOverrideLines: string[]): { server?: any; rules: any[] } {
  const entries = parseHostsOverrideLines(hostsOverrideLines);
  if (entries.length === 0) return { rules: [] };

  const singleDomains: Record<string, string> = {};
  const wildcardMap = new Map<string, { ipv4: string | null; ipv6: string | null }>();

  for (const { hostname, ip } of entries) {
    const isWildcard = hostname.startsWith('*.');
    if (isWildcard) {
      const suffix = hostname.slice(1);
      const domainSuffix = suffix.startsWith('.') ? suffix : '.' + suffix;
      if (!wildcardMap.has(domainSuffix)) {
        wildcardMap.set(domainSuffix, { ipv4: null, ipv6: null });
      }
      const entry = wildcardMap.get(domainSuffix)!;
      if (isIPv6(ip)) entry.ipv6 = ip;
      else entry.ipv4 = ip;
    } else {
      singleDomains[hostname] = ip;
    }
  }

  const rules: any[] = [];
  const ipGroupMap = new Map<string, string[]>();
  for (const [domainSuffix, { ipv4, ipv6 }] of wildcardMap) {
    const key = `${ipv4 || ''}|${ipv6 || ''}`;
    if (!ipGroupMap.has(key)) ipGroupMap.set(key, []);
    ipGroupMap.get(key)!.push(domainSuffix);
  }

  let server: any;
  if (Object.keys(singleDomains).length > 0) {
    server = { type: 'hosts', tag: 'dns_hosts', predefined: singleDomains };
    rules.push({ ip_accept_any: true, server: 'dns_hosts' });
  }

  for (const [key, domainSuffixes] of ipGroupMap) {
    const [ipv4, ipv6] = key.split('|');
    const hasIpv4 = ipv4 !== '';
    const hasIpv6 = ipv6 !== '';
    const answers: string[] = [];
    for (const suffix of domainSuffixes) {
      const wildcardDomain = '*' + suffix;
      if (hasIpv4) answers.push(`${wildcardDomain}. IN A ${ipv4}`);
      if (hasIpv6) answers.push(`${wildcardDomain}. IN AAAA ${ipv6}`);
    }
    const queryTypes: string[] = [];
    if (hasIpv4) queryTypes.push('A');
    if (hasIpv6) queryTypes.push('AAAA');
    if (answers.length > 0) {
      rules.push({
        query_type: queryTypes,
        domain_suffix: domainSuffixes,
        action: 'predefined',
        rcode: 'NOERROR',
        answer: answers,
      });
    }
  }
  return { server, rules };
}

// ============ rule_set 构建 ============

function collectRuleSetRefsFromRule(rule: any): string[] {
  const tags = rule?.rule_set;
  if (!tags) return [];
  if (Array.isArray(tags)) {
    return tags.filter((t: any) => typeof t === 'string' && t.trim()).map((t: string) => t.trim());
  }
  if (typeof tags === 'string') {
    const trimmed = tags.trim();
    return trimmed ? [trimmed] : [];
  }
  return [];
}

function collectRuleSetRefsRecursive(rule: any, refs: Set<string>): void {
  if (!rule) return;
  for (const tag of collectRuleSetRefsFromRule(rule)) refs.add(tag);
  if ('type' in rule && rule.type === 'logical' && Array.isArray(rule.rules)) {
    for (const sub of rule.rules) collectRuleSetRefsRecursive(sub, refs);
  }
}

function collectAllRuleSetRefs(config: any): Set<string> {
  const refs = new Set<string>();
  for (const rule of config?.route?.rules ?? []) collectRuleSetRefsRecursive(rule, refs);
  for (const rule of config?.dns?.rules ?? []) collectRuleSetRefsRecursive(rule, refs);
  return refs;
}

let dataDirCache: string | null = null;
export async function getDataDir(): Promise<string> {
  if (!dataDirCache) {
    dataDirCache = await ipc().invoke('core:getDataDir');
  }
  return dataDirCache!;
}

async function getRuleSets(config: any): Promise<any[]> {
  const refs = collectAllRuleSetRefs(config);
  if (refs.size === 0) return [];

  const ruleProviders = await ipc().db.getRuleProviders();
  const dataDir = await getDataDir();
  const providerMap = new Map<string, any>(ruleProviders.map((p: any) => [p.id as string, p]));

  const ruleSets: any[] = [];
  for (const tag of refs) {
    const hasColon = tag.includes(':');
    if (hasColon) {
      const [type, name] = tag.split(':');
      const nameLower = (type === 'geoip' || type === 'geosite') ? name.toLowerCase() : name;
      ruleSets.push({ tag, type: 'local', format: 'binary', path: `rulesets/${type}/${nameLower}.srs` });
    } else {
      const provider = providerMap.get(tag);
      if (provider?.path) {
        const relPath = provider.path;
        const format = relPath.endsWith('.srs') ? 'binary' : 'source';
        ruleSets.push({ tag, type: 'local', format, path: relPath });
      }
    }
  }
  void dataDir;
  return ruleSets;
}

// ============ 设置合并 ============

async function mergeSettingsIntoConfig(config: any): Promise<any> {
  const settings = await ipc().db.getAllSettings();

  const isAllowLan = settings['allow-lan'] === 'true';
  const mixedPort = parseInt(settings['mixed-port'], 10) || 7890;
  const logLevelSetting = settings['log-level'] || 'warn';
  const tunModeEnabled = settings['dashboard-tun-mode'] === 'true';
  const dnsServerEnabled = settings['dns-server-enabled'] !== 'false';
  const dnsProxyPort = parseInt(settings['dns-proxy-port'], 10) || 17890;

  let apiUrl = settings['api-url'] || '127.0.0.1:9090';
  apiUrl = apiUrl.replace(/^https?:\/\//, '');
  const apiSecret = settings['api-secret'] || '';

  config.log = { ...config.log, level: logLevelSetting, disabled: false, timestamp: true };

  const inbounds: any[] = [{
    type: 'mixed',
    tag: 'proxy_in',
    listen: isAllowLan ? '0.0.0.0' : '127.0.0.1',
    listen_port: mixedPort,
  }];

  if (dnsServerEnabled) {
    inbounds.push({
      type: 'mixed',
      tag: 'dns_proxy_in',
      listen: isAllowLan ? '0.0.0.0' : '127.0.0.1',
      listen_port: dnsProxyPort,
    });
    console.log(`[Config] DNS proxy inbound added on port ${dnsProxyPort}`);
  }

  if (tunModeEnabled) {
    console.log('[Config] TUN mode enabled, adding TUN inbound');
    const tunExcludeAddressVal = settings['tun-exclude-address'] || '[]';
    let userExcludeAddresses: string[] = [];
    try {
      const arr = JSON.parse(tunExcludeAddressVal);
      if (Array.isArray(arr)) {
        userExcludeAddresses = arr.filter((s: unknown) => {
          if (typeof s !== 'string') return false;
          const trimmed = s.trim();
          return trimmed !== '' && !trimmed.startsWith('#');
        });
      }
    } catch { /* ignore */ }

    const defaultExcludeAddresses = ['192.168.0.0/16', 'fc00::/7'];
    const routeExcludeAddress = Array.from(new Set([...defaultExcludeAddresses, ...userExcludeAddresses]));

    inbounds.push({
      type: 'tun',
      tag: 'tun_in',
      mtu: 1600,
      stack: 'mixed',
      address: ['172.19.0.1/30', 'fdfe:dcba:9876::1/126'],
      route_exclude_address: routeExcludeAddress,
      auto_route: true,
      strict_route: true,
    });
  }

  config.inbounds = inbounds;
  if (!config.experimental) config.experimental = {};
  config.experimental.clash_api = { external_controller: apiUrl, secret: apiSecret };

  const dnsServers = await ipc().db.getDnsServers();
  const enabledDnsServers = dnsServers.filter((s: any) => s.enabled !== false);
  if (enabledDnsServers.length > 0) {
    // 新版数据结构:DNS 服务器 detour 只允许 代理/直连/拒绝+区域节点组,旧订阅节点值重置为代理
    const groupNames = getGroupNamesFromSettings(settings);
    const resolveDetour = (raw: any): string | undefined => {
      if (!raw) return undefined;
      return isValidOutboundSource(String(raw), groupNames) ? String(raw) : 'selector_out';
    };
    const servers = enabledDnsServers.map((s: any) => {
      if (s.type === 'raw' && s.raw_data) {
        return { ...s.raw_data, tag: s.id };
      }
      if (s.type === 'rover') {
        const dnsPort = settings['dns-server-port'] || '5353';
        const port = parseInt(dnsPort, 10);
        const headers: Record<string, string> = {};
        if (s.upstreams) headers['X-Upstreams'] = s.upstreams;
        if (s.use_proxy) {
          const dnsProxyPort = parseInt(settings['dns-proxy-port'], 10) || 17890;
          headers['X-Proxy'] = 'socks5';
          headers['X-Proxy-Addr'] = `127.0.0.1:${dnsProxyPort}`;
        }
        if (s.bootstrap_addrs) headers['X-Bootstrap-Addrs'] = s.bootstrap_addrs;
        if (s.fallback_addrs) headers['X-Fallback-Addrs'] = s.fallback_addrs;
        const obj: any = {
          type: 'https',
          tag: s.id,
          server: '127.0.0.1',
          server_port: port,
          path: '/dns-query',
          headers,
          tls: { enabled: true, insecure: true },
        };
        const detour = resolveDetour(s.detour);
        if (detour) obj.detour = detour;
        return obj;
      }
      const obj: any = { type: s.type, tag: s.id };
      if (s.server) obj.server = s.server;
      if (s.server_port != null) obj.server_port = s.server_port;
      if (s.path) obj.path = s.path;
      const detour = resolveDetour(s.detour);
      if (detour) obj.detour = detour;
      if (s.prefer_go != null) obj.prefer_go = s.prefer_go;
      if (s.domain_resolver) obj.domain_resolver = s.domain_resolver;
      return obj;
    });

    config.dns = { servers };

    const dnsPolicies = (await ipc().db.getDnsPolicies()).filter((p: any) => p.enabled);
    if (dnsPolicies.length > 0) {
      const { rules } = dnsPoliciesToSingboxConfig(dnsPolicies);
      config.dns.rules = rules;
    }
    console.log('[Config] Applied DNS config from dnsServers + dnsPolicies');
  }

  const ipv6Enabled = settings['ipv6'] === 'true';
  if (!ipv6Enabled) {
    if (!config.dns) config.dns = {};
    config.dns.strategy = 'ipv4_only';
    if (config.dns.servers) {
      config.dns.servers = config.dns.servers.map((s: any) => {
        if (s.type === 'fakeip' && s.inet6_range) {
          const { inet6_range, ...rest } = s;
          return rest;
        }
        return s;
      });
    }
    if (config.inbounds) {
      config.inbounds = config.inbounds.map((inbound: any) => {
        if (inbound.type === 'tun' && inbound.address) {
          return { ...inbound, address: inbound.address.filter((addr: string) => !addr.includes(':')) };
        }
        return inbound;
      });
    }
  }

  return config;
}

// ============ 附加出站 / 链式代理 ============

async function appendExtraOutbounds(config: any, settings: Record<string, string>): Promise<void> {
  const proxyDomainResolver = settings?.['dns-proxy-server'] || 'dns_direct_out';

  let outbounds = (config.outbounds || [])
    .filter((a: any) => !['selector_out', 'direct_out', 'block_out', CHAIN_FRONT_TAG, CHAIN_BACK_TAG].includes(a.tag));
  outbounds.forEach((o: any) => {
    if (!['selector', 'urltest', 'block', 'direct'].includes(o.type)) {
      if (o.detour === CHAIN_FRONT_TAG || o.detour === CHAIN_BACK_TAG) {
        delete o.detour;
      }
      o.domain_resolver = proxyDomainResolver;
    }
  });

  const selectorUrltestTags = outbounds
    .filter((o: any) =>
      o?.tag &&
      (String(o.type || '').toLowerCase() === 'selector' || String(o.type || '').toLowerCase() === 'urltest') &&
      Array.isArray(o.outbounds) &&
      o.outbounds.length > 0)
    .map((o: any) => o.tag);

  // 默认地区规则未匹配时，系统出站直接使用节点，不额外创建分组。
  const selectorTags = selectorUrltestTags.filter((tag: string) => tag !== '🌍 全球手动');
  const members = selectorTags.length ? selectorTags : outbounds.map((o: any) => o.tag).filter(Boolean);
  config.outbounds = [
    ...outbounds,
    groupSelector(members),
    { type: 'direct', tag: 'direct_out' },
    { type: 'block', tag: 'block_out' },
  ];

  applyChainProxy(config, settings);
}

function buildChainSocksOutbound(tag: string, hop: ChainSocksHop, domainResolver: string, detour?: string): any {
  const outbound: any = {
    type: 'socks',
    tag,
    server: hop.server.trim(),
    server_port: hop.server_port,
    version: '5',
    domain_resolver: domainResolver,
  };
  const username = hop.username?.trim();
  const password = hop.password ?? '';
  if (username) outbound.username = username;
  if (password) outbound.password = password;
  const bindInterface = hop.bind_interface?.trim();
  if (bindInterface) outbound.bind_interface = bindInterface;
  if (detour) outbound.detour = detour;
  return outbound;
}

function rewriteSelectorOutToChainBack(config: any): void {
  const from = 'selector_out';
  const to = CHAIN_BACK_TAG;
  if (config.route?.final === from) config.route.final = to;
  for (const rule of config.route?.rules || []) {
    if (rule.outbound === from) rule.outbound = to;
  }
  for (const server of config.dns?.servers || []) {
    if (server.detour === from) server.detour = to;
  }
}

function applyChainProxy(config: any, settings?: Record<string, string>): void {
  if (!settings) return;
  const chain = parseChainProxySettings(settings[CHAIN_PROXY_SETTING_KEY]);
  const frontActive = isChainHopActive(chain.front);
  const backActive = isChainHopActive(chain.back);
  if (!frontActive && !backActive) return;

  const hopResolver = 'dns_direct_out';
  const chainOutbounds: any[] = [];
  if (frontActive) {
    chainOutbounds.push(buildChainSocksOutbound(CHAIN_FRONT_TAG, chain.front, hopResolver));
  }
  if (backActive) {
    chainOutbounds.push(buildChainSocksOutbound(CHAIN_BACK_TAG, chain.back, hopResolver, 'selector_out'));
  }

  const excludeTypes = new Set(['selector', 'urltest', 'direct', 'block', 'dns']);
  const excludeTags = new Set([CHAIN_FRONT_TAG, CHAIN_BACK_TAG, 'selector_out', 'direct_out', 'block_out']);

  if (frontActive) {
    for (const outbound of config.outbounds || []) {
      const type = (outbound.type || '').toLowerCase();
      if (excludeTypes.has(type)) continue;
      if (!outbound.tag || excludeTags.has(outbound.tag)) continue;
      outbound.detour = CHAIN_FRONT_TAG;
    }
  }

  config.outbounds = [...chainOutbounds, ...(config.outbounds || [])];

  if (backActive) {
    rewriteSelectorOutToChainBack(config);
  }
  console.log('[Config] Chain proxy applied');
}

// ============ 路由策略应用 ============

async function applyRoutePolicies(config: any, policies: any[]): Promise<void> {
  const ruleProviders = await ipc().db.getRuleProviders();
  const dataDir = await getDataDir();
  function is_abs(p: string): boolean {
    return /^[A-Za-z]:[\\/]/.test(p) || p.startsWith('/');
  }
  const providersForConfig = ruleProviders.map((p: any) => ({
    ...p,
    path: p.path && !is_abs(p.path) ? `${dataDir}/${p.path}` : p.path,
  }));

  const { rules } = policiesToSingboxConfig(policies, providersForConfig);
  // 未匹配出站:代理/直连/拒绝 + 区域节点组(与策略出站来源一致),非法旧值回退代理
  const settings = await ipc().db.getAllSettings();
  const groupNames = getGroupNamesFromSettings(settings);
  const saved = await ipc().db.getSetting('policy-final-outbound', 'selector_out');
  const finalOutbound = isValidOutboundSource(saved, groupNames) ? saved : 'selector_out';

  if (!config.route) config.route = {};
  config.route.rules = rules;
  config.route.final = finalOutbound;

  // 新版数据结构:策略出站只允许 代理/直连/拒绝 + 区域节点组,
  // 旧数据里的订阅节点值统一重置为代理
  const visitRuleOutbounds = (ruleList: any[]) => {
    for (const rule of ruleList ?? []) {
      if (typeof rule.outbound === 'string' && !isValidOutboundSource(rule.outbound, groupNames)) {
        rule.outbound = 'selector_out';
      }
      if (Array.isArray(rule.rules)) visitRuleOutbounds(rule.rules);
    }
  };
  visitRuleOutbounds(config.route.rules);
}

async function applyOverrideRulesRoute(config: any, profileId: string): Promise<any[]> {
  const policies = (await ipc().db.getPolicies()).filter((p: any) => p.enabled);
  await applyRoutePolicies(config, policies);
  return policies;
}

// ============ 系统规则 / 模式 ============

function addSystemRouteRules(config: any, settings: Record<string, string>): void {
  const isTunMode = settings['dashboard-tun-mode'] === 'true';
  const mergedConfig = config;

  const hostsOverrideVal = settings['hosts-override'] || '[]';
  let hostsOverrideLines: string[] = [];
  try {
    const arr = JSON.parse(hostsOverrideVal);
    hostsOverrideLines = Array.isArray(arr) ? arr.filter((s: unknown) => typeof s === 'string') : [];
  } catch { /* ignore */ }
  if (hostsOverrideLines.length > 0) {
    const { server: hostsServer, rules: hostsRules } = hostsOverrideToDnsConfig(hostsOverrideLines);
    if (hostsServer || hostsRules.length > 0) {
      if (!mergedConfig.dns) mergedConfig.dns = { servers: [], rules: [] };
      if (!Array.isArray(mergedConfig.dns.servers)) mergedConfig.dns.servers = [];
      if (hostsServer) {
        mergedConfig.dns.servers = mergedConfig.dns.servers.filter((s: any) => s?.tag !== 'dns_hosts');
        mergedConfig.dns.servers.unshift(hostsServer);
      }
      if (hostsRules.length > 0) {
        const existingRules = Array.isArray(mergedConfig.dns.rules) ? mergedConfig.dns.rules : [];
        mergedConfig.dns.rules = [...hostsRules, ...existingRules];
      }
      console.log('[Config] Applied hosts-override to DNS');
    }
  }

  let appendRules: any[] = [
    { protocol: 'dns', action: 'hijack-dns' },
    { inbound: 'proxy_in', action: 'sniff' },
  ];

  if (isTunMode) {
    appendRules = [{ inbound: 'tun_in', action: 'sniff' }, ...appendRules];
  }

  const dnsServerEnabled = settings['dns-server-enabled'] !== 'false';
  if (dnsServerEnabled) {
    appendRules.push({ inbound: 'dns_proxy_in', outbound: 'selector_out' });
    console.log('[Config] Route rule: dns_proxy_in -> selector_out');
  }

  config.route.rules = [...appendRules, ...(config.route.rules || [])];
}


// ============ 对外主流程 ============

/**
 * 恢复全局设置中保存的各 selector 分组所选节点。
 * 返回实际生效的映射；已失效(分组或节点不存在)的条目会被剔除。
 */
function applySavedProxySelections(config: any, selections: Record<string, string>): Record<string, string> {
  const applied: Record<string, string> = {};
  for (const outbound of config.outbounds ?? []) {
    if (outbound?.type !== 'selector' || !Array.isArray(outbound.outbounds)) continue;
    const savedTag = selections[outbound.tag];
    if (!savedTag || !outbound.outbounds.includes(savedTag)) continue;
    outbound.default = savedTag;
    applied[outbound.tag] = savedTag;
  }
  return applied;
}

/** 纯净的配置转换和写入流程(渲染进程) */
export async function writeConfigFileOnly(): Promise<string> {
  const settings = await ipc().db.getAllSettings();

  const profiles = await ipc().db.getProfiles();
  const byId = new Map(profiles.map((profile: any) => [profile.id, profile]));
  const base = await aggregateProfiles(profiles, settings, (id, skip) => getProfileConfig(byId.get(id), skip));
  const mergedConfig = await mergeSettingsIntoConfig(base.config);
  await applyOverrideRulesRoute(mergedConfig, base.profileId);
  normalizeGroupRoutes(mergedConfig);
  await applyDashboardModeAsync(mergedConfig, settings);

  // 重启内核或重新生成配置时恢复所有 selector 分组的最后选择；已失效的条目直接清理
  const savedSelections = parseProxySelections(settings[PROXY_SELECTIONS_SETTING]);
  if (Object.keys(savedSelections).length > 0) {
    const applied = applySavedProxySelections(mergedConfig, savedSelections);
    if (JSON.stringify(applied) !== JSON.stringify(savedSelections)) {
      await ipc().db.setSetting(PROXY_SELECTIONS_SETTING, JSON.stringify(applied));
    }
  }

  // 交由 Rust 写盘 + 重启内核
  return await ipc().invoke('core:writeConfigFile', mergedConfig);
}

async function applyDashboardModeAsync(config: any, settings: Record<string, string>): Promise<void> {
  const dashboardMode = settings['dashboard-mode'] || 'rule';
  // 未匹配出站:代理/直连/拒绝 + 区域节点组;组名须真实存在于聚合后的出站中,否则回退代理
  const groupNames = getGroupNamesFromSettings(settings);
  const existingTags = new Set((config.outbounds || []).map((o: any) => o.tag).filter(Boolean));
  const savedFinal = settings['policy-final-outbound'] || 'selector_out';
  const finalValid = isValidOutboundSource(savedFinal, groupNames)
    && (['direct_out', 'block_out', 'selector_out'].includes(savedFinal) || existingTags.has(savedFinal));
  let final_route_outbound = finalValid ? savedFinal : 'selector_out';
  let final_dns_server = 'dns_direct_out';

  if (dashboardMode === 'rule') {
    const unmatchedServer = settings['dns-unmatched-server'];
    const resolveServer = settings['dns-resolve-server'];
    if (unmatchedServer) final_dns_server = unmatchedServer;
    const domainResolver = resolveServer || final_dns_server;
    config.route.final = final_route_outbound;
    config.route.default_domain_resolver = domainResolver;
    config.dns.final = final_dns_server;
  } else {
    config.route.rules = [];
    config.route.rule_set = [];
    config.dns.rules = [];
    if (dashboardMode === 'direct') {
      final_route_outbound = 'direct_out';
      final_dns_server = 'dns_direct_out';
    } else if (dashboardMode === 'global') {
      final_route_outbound = 'selector_out';
      final_dns_server = 'dns_selector_out';
    }
    config.route.final = final_route_outbound;
    config.route.default_domain_resolver = final_dns_server;
    config.dns.final = final_dns_server;
  }
  config.route.auto_detect_interface = true;

  if (!config.dns.servers) config.dns.servers = [];
  config.dns.servers.push({ tag: 'dns_direct_out', type: 'local' });
  config.dns.servers.push({
    tag: 'dns_selector_out',
    type: 'tls',
    server: '8.8.8.8',
    detour: 'selector_out',
  });

  addSystemRouteRules(config, settings);
  await appendExtraOutbounds(config, settings);
  config.route.rule_set = await getRuleSets(config);
}

/** 生成配置文件(与 Electron generateConfigFile 一致,含事件通知) */
export async function generateConfigFile(): Promise<string> {
  const { emitEvent } = await import('../tauri-shim');
  emitEvent('config-generate-start');
  try {
    const configPath = await writeConfigFileOnly();
    console.log('[Groups] Generated global config');
    return configPath;
  } finally {
    emitEvent('config-generate-end');
  }
}

/** core:generateConfig 入口(与 app-utils.generateConfig 一致) */
let generationQueue: Promise<unknown> = Promise.resolve();
export function generateConfig(scene?: string): Promise<string> {
  // 手动更新与定时更新可能同时到达，串行写盘，避免重复并发重启内核。
  const pending = generationQueue.then(() => generateAndSync(scene));
  generationQueue = pending.catch(() => undefined);
  return pending;
}

async function generateAndSync(scene?: string): Promise<string> {
  const result = await generateConfigFile();
  console.log(`Config generated successfully at ${result}`);

  if (scene === 'template-import' || scene === 'roverservice-install') {
    try {
      await ipc().invoke('dns:syncState');
    } catch (e) {
      console.error(`Failed to sync DNS server state after ${scene}:`, e);
    }
  }
  return result;
}

// 引用 getPolicyRuleSet 避免 tree-shake 误删(供外部调试)
export const __policyRuleSetHelper = getPolicyRuleSet;
