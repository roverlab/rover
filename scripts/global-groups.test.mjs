import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { aggregateProfiles, DEFAULT_GROUP_RULES, GROUP_RULES, groupSelector, normalizeGroupRoutes, parseGroupRules } from '../src/services/global-groups.ts';
import { writeConfigFileOnly } from '../src/services/config-generation.ts';

const profiles = [{ id: 'a', selected: 0 }, { id: 'b', selected: 0 }];
const names = { a: ['HK-01', 'jp-01', '客服', 'TW-1', 'SG01'], b: ['HK-01', 'United States', 'Korea', 'Paris', '续费'] };
const load = async id => ({ config: { outbounds: names[id].map(tag => ({ tag, type: 'socks' })) } });

test('default template lists manual and automatic selection before regional groups', async () => {
  const { config } = await aggregateProfiles(profiles, {}, load);
  const [selector, ...groups] = config.outbounds.filter(o => ['selector', 'urltest'].includes(o.type));
  const regions = ['🇭🇰 香港节点', '🇺🇸 美国节点', '🇯🇵 日本节点', '🇹🇼 台湾节点', '🇸🇬 新加坡节点', '🇰🇷 韩国节点'];
  assert.equal(selector.tag, '🚀 节点选择');
  assert.equal(selector.type, 'selector');
  assert.deepEqual(selector.outbounds, ['♻️ 自动选择', ...regions]);
  assert.deepEqual(groups.map(g => g.tag), ['♻️ 自动选择', ...regions]);
  assert.deepEqual(groups.map(g => g.outbounds), [
    regions,
    ['a | HK-01', 'b | HK-01'], ['b | United States'], ['a | jp-01'], ['a | TW-1'], ['a | SG01'], ['b | Korea'],
  ]);
  assert.equal(new Set(config.outbounds.map(o => o.tag)).size, config.outbounds.length);
  assert.ok(groups.every(g => g.type === 'urltest' && g.url === 'https://www.gstatic.com/generate_204' && g.interval === '1200s' && g.tolerance === 50));
});

test('group names do not override declared types, references or order', async () => {
  const text = [
    '入口 = select, 🚀 节点选择',
    '🚀 节点选择 = url-test, ♻️ 自动选择, interval=60',
    '♻️ 自动选择 = select, policy-regex-filter=^jp',
  ].join('\n');
  const { config } = await aggregateProfiles(profiles, { [GROUP_RULES]: text }, load);
  const groups = config.outbounds.filter(o => ['selector', 'urltest'].includes(o.type));
  const tags = groups.map(g => g.tag);
  assert.deepEqual(tags, ['入口', '🚀 节点选择', '♻️ 自动选择']);
  assert.deepEqual(groups.map(g => g.type), ['selector', 'urltest', 'selector']);
  assert.deepEqual(groups.map(g => g.outbounds), [['🚀 节点选择'], ['♻️ 自动选择'], ['a | jp-01']]);
  assert.equal(groups[1].interval, '60s');
  assert.equal(groupSelector(tags).default, '入口');
  assert.throws(() => parseGroupRules('🚀 节点选择 = select, ♻️ 自动选择'), /找不到分组/);
});

test('prune empty branches transitively and keep forward references and per-group options', async () => {
  const text = [
    '[Proxy Group]', '# comment', '手动 = select, 空分支, 优选, 日本, 优选',
    '优选 = url-test, 日本, 空组, url=https://example.org/check?a=b, interval=60, tolerance=0',
    '空分支 = select, 空组', '空组 = url-test, policy-regex-filter=^never$',
    '日本 = url-test, policy-regex-filter=^(?=JP)jp-\\d{1,3}$',
  ].join('\r\n');
  const { config } = await aggregateProfiles(profiles, { [GROUP_RULES]: text }, load);
  const groups = config.outbounds.filter(o => ['selector', 'urltest'].includes(o.type));
  assert.deepEqual(groups.map(o => o.tag), ['手动', '优选', '日本']);
  assert.deepEqual(groups[0].outbounds, ['优选', '日本']);
  assert.deepEqual(groups[1].outbounds, ['日本']);
  assert.equal(groups[1].url, 'https://example.org/check?a=b');
  assert.equal(groups[1].interval, '60s');
  assert.equal(groups[1].tolerance, 0);
  assert.deepEqual(groups[2].outbounds, ['a | jp-01']);
});

test('removing the first two rules keeps the regional template usable without adding groups back', async () => {
  const settings = { [GROUP_RULES]: DEFAULT_GROUP_RULES.split('\n').slice(2).join('\n') };
  const { config } = await aggregateProfiles(profiles, settings, load);
  const groups = config.outbounds.filter(o => ['selector', 'urltest'].includes(o.type));
  assert.deepEqual(groups.map(g => g.tag), parseGroupRules(settings[GROUP_RULES]).map(r => r.name));
  const unmatched = await aggregateProfiles([profiles[0]], settings, async () => ({ config: { outbounds: [{ type: 'socks', tag: 'Paris' }] } }));
  assert.deepEqual(unmatched.config.outbounds, [{ tag: 'a | Paris', type: 'socks' }]);
});

test('unmatched default regions leave only nodes', async () => {
  const { config } = await aggregateProfiles([profiles[0]], {}, async () => ({ config: { outbounds: [{ type: 'socks', tag: 'Paris' }] } }));
  assert.deepEqual(config.outbounds, [{ tag: 'a | Paris', type: 'socks' }]);
});

test('report invalid definitions and references with source lines', () => {
  for (const [text, reason] of [
    ['# note\nA = select, missing', /第 2 行.*找不到分组/],
    ['A = url-test, A', /第 1 行.*循环引用/],
    ['A = select, B\nB = url-test, C\nC = select, A', /第 3 行.*循环引用/],
    ['A = select', /第 1 行.*policy-regex-filter/],
    ['A = url-test, policy-regex-filter=[', /第 1 行.*正则/],
    ['A = url-test, policy-regex-filter=HK, interval=0', /第 1 行.*间隔/],
    ['A = url-test, policy-regex-filter=HK, tolerance=-1', /第 1 行.*容差/],
    ['A = url-test, policy-regex-filter=HK, url=file:///tmp', /第 1 行.*测速地址/],
    ['A = url-test, policy-regex-filter=HK, url=https://a, url=https://b', /第 1 行.*重复参数/],
  ]) assert.throws(() => parseGroupRules(text), reason);
});

test('support inline flags, comments, static and validation', async () => {
  const rules = parseGroupRules('#ignore\nurl-latency-benchmark = A, server-tag-regex = (?=.*(HK|(?i)Hong))^((?!(TW)).)*$, check-interval=1200, tolerance=50');
  assert.ok(rules[0].match.test('hong'));
  assert.ok(!rules[0].match.test('HK TW'));
  assert.throws(() => parseGroupRules('static = x, server-tag-regex = ['));
  assert.throws(() => parseGroupRules(`${DEFAULT_GROUP_RULES}\n${DEFAULT_GROUP_RULES}`));
  const { config } = await aggregateProfiles(profiles, { [GROUP_RULES]: 'static = A, server-tag-regex = ^JP-\\d{1,3}$' }, load);
  assert.equal(config.outbounds.at(-1).type, 'selector');
  assert.deepEqual(config.outbounds.at(-1).outbounds, ['a | jp-01']);
  await assert.rejects(aggregateProfiles(profiles, { [GROUP_RULES]: 'static = A, server-tag-regex = ^never$' }, load));
  const legacy = { outbounds: [], route: { rules: [{ outbound: 'old' }, { outbound: 'direct_out' }] } };
  normalizeGroupRoutes(legacy);
  assert.deepEqual(legacy.route.rules.map(r => r.outbound), ['selector_out', 'direct_out']);
});

test('render YAML and JSON with custom routes always applied; check locally if sing-box is present', async () => {
  const empty = async () => [];
  const db = { getProfiles: async () => profiles, getDnsServers: empty, getRuleProviders: empty, getPolicies: empty, getSetting: async (_, fallback) => fallback };
  const binary = './src-tauri/resources/sing-box.exe';
  let expectedGroups = ['🚀 节点选择', '♻️ 自动选择', '🇭🇰 香港节点', '🇯🇵 日本节点'];
  let nodeTag = 'JP-1';
  const invoke = async (ch, arg) => {
    if (ch === 'db:getProfileContent') return arg === 'a' ? 'proxies: [{name: HK-01, type: socks5, server: 127.0.0.1, port: 1010}]' : JSON.stringify({ outbounds: [{ tag: nodeTag, type: 'socks', server: '127.0.0.1', server_port: 1001 }] });
    if (ch === 'db:getAllProfileDnsServerDetours') return [];
    if (ch === 'core:getDataDir') return '.';
    assert.equal(ch, 'core:writeConfigFile');
    const selector = arg.outbounds.find(o => o.tag === 'selector_out');
    const groups = arg.outbounds.filter(o => ['selector', 'urltest'].includes(o.type) && o.tag !== 'selector_out');
    assert.deepEqual(groups.map(o => o.tag), expectedGroups);
    assert.deepEqual(selector.outbounds, expectedGroups.length ? expectedGroups : ['b | Paris']);
    assert.equal(selector.default, selector.outbounds[0]);
    if (process.platform === 'win32' && existsSync(binary)) {
      const run = spawnSync(binary, ['check', '-c', 'stdin'], { input: JSON.stringify(arg), encoding: 'utf8', timeout: 10000 });
      assert.equal(run.status, 0, run.stderr);
    }
    return 'ok';
  };
  globalThis.window = { ipcRenderer: { db, invoke } };
  try {
    db.getAllSettings = async () => ({});
    assert.equal(await writeConfigFileOnly(), 'ok');

    expectedGroups = ['🚀 节点选择', '♻️ 自动选择'];
    db.getAllSettings = async () => ({ [GROUP_RULES]: '🚀 节点选择 = select, ♻️ 自动选择\n♻️ 自动选择 = url-test, policy-regex-filter=.*' });
    assert.equal(await writeConfigFileOnly(), 'ok');

    expectedGroups = [];
    nodeTag = 'Paris';
    db.getProfiles = async () => [profiles[1]];
    db.getAllSettings = async () => ({});
    assert.equal(await writeConfigFileOnly(), 'ok');
  } finally { delete globalThis.window; }
});
