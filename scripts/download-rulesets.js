import fs from 'fs';
import path from 'path';
import os from 'os';
import { fileURLToPath } from 'url';
import { spawnSync } from 'child_process';

/**
 * 动态生成内置规则集：
 *   1. 浅克隆 KaringX/karing-ruleset 的 sing 分支（只取需要的目录）
 *   2. 从 ACL4SSR / geo/geoip / geo/geosite 复制 .srs 到 resources/rulesets/
 *   3. 依据实际复制到的文件生成 resources/presets/rulesets/singbox.json
 *
 * 每条记录：{ id, name(=id), url, type, path, last_update }，无 enabled 字段
 * （消费端缺省按 enabled=true 处理）。
 */

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);

const ROOT = path.join(__dirname, '..');
const REPO_URL = 'https://github.com/KaringX/karing-ruleset.git';
const BRANCH = 'sing';
const RAW_BASE = `https://raw.githubusercontent.com/KaringX/karing-ruleset/${BRANCH}`;

// 源目录 -> 目标前缀（决定 id 与 path 前缀）
const RULE_DIRS = [
  { src: 'ACL4SSR', prefix: 'acl' },
  { src: 'geo/geoip', prefix: 'geoip' },
  { src: 'geo/geosite', prefix: 'geosite' },
];

const targetBase = path.join(ROOT, 'resources', 'rulesets');
const presetPath = path.join(ROOT, 'resources', 'presets', 'rulesets', 'singbox.json');
const cloneDir = fs.mkdtempSync(path.join(os.tmpdir(), 'rover-rulesets-'));

function runGit(args) {
  const r = spawnSync('git', args, { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 });
  if (r.status !== 0) {
    throw new Error(`git ${args.join(' ')} failed: ${(r.stderr || r.error || '').toString().trim()}`);
  }
  return r.stdout || '';
}

function cloneRepo() {
  console.log('=== Ruleset Generator ===');
  console.log(`Clone: ${REPO_URL} (${BRANCH})`);
  console.log(`Tmp:   ${cloneDir}`);

  // 浅克隆 + blob 过滤 + sparse：只检出三个目标目录，避免拉取整库（约 500MB）
  runGit([
    'clone', '--depth', '1', '--filter=blob:none', '--sparse',
    '--single-branch', '--branch', BRANCH, REPO_URL, cloneDir,
  ]);
  runGit(['-C', cloneDir, 'sparse-checkout', 'set', ...RULE_DIRS.map((d) => d.src)]);
  console.log('Clone done.');
}

function getLastUpdate() {
  try {
    const raw = runGit(['-C', cloneDir, 'log', '-1', '--format=%cI']).trim();
    const d = new Date(raw);
    if (!Number.isNaN(d.getTime())) {
      const p = (n) => String(n).padStart(2, '0');
      return `${d.getFullYear()}/${p(d.getMonth() + 1)}/${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
    }
  } catch {}
  const d = new Date();
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}/${p(d.getMonth() + 1)}/${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function generate() {
  const lastUpdate = getLastUpdate();
  fs.mkdirSync(targetBase, { recursive: true });
  fs.mkdirSync(path.dirname(presetPath), { recursive: true });

  const rulesets = [];
  let copied = 0;

  for (const { src, prefix } of RULE_DIRS) {
    const srcDir = path.join(cloneDir, src);
    const destDir = path.join(targetBase, prefix);
    if (!fs.existsSync(srcDir)) {
      console.warn(`  ! Source dir missing: ${src}`);
      continue;
    }

    // 清空目标子目录，保证「实际文件」与「预设清单」严格一致，不留旧 404 残留
    fs.rmSync(destDir, { recursive: true, force: true });
    fs.mkdirSync(destDir, { recursive: true });

    const files = fs.readdirSync(srcDir).filter((f) => f.endsWith('.srs')).sort();
    for (const file of files) {
      const name = file.slice(0, -4);
      const id = `${prefix}:${name}`;
      const relPath = `${prefix}/${name}.srs`;

      fs.copyFileSync(path.join(srcDir, file), path.join(destDir, file));
      copied++;

      rulesets.push({
        id,
        name: id,
        url: `${RAW_BASE}/${src}/${file}`,
        type: 'singbox',
        path: relPath,
        last_update: lastUpdate,
      });
    }
    console.log(`  ${src}: ${files.length} .srs -> ${prefix}/`);
  }

  rulesets.sort((a, b) => a.path.localeCompare(b.path) || a.id.localeCompare(b.id));
  fs.writeFileSync(presetPath, JSON.stringify(rulesets, null, 2) + '\n', 'utf8');

  console.log('\n=== Summary ===');
  console.log(`Copied .srs:    ${copied}`);
  console.log(`Preset entries: ${rulesets.length}`);
  console.log(`Preset file:    ${presetPath}`);
}

function cleanup() {
  try {
    fs.rmSync(cloneDir, { recursive: true, force: true });
  } catch {}
}

try {
  cloneRepo();
  generate();
  console.log('\nDone!');
} catch (err) {
  console.error('Fatal error:', err);
  process.exitCode = 1;
} finally {
  cleanup();
}
