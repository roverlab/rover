import { cp, mkdir, rename, stat, rm } from 'node:fs/promises';
import { spawnSync } from 'node:child_process';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const project = dirname(dirname(fileURLToPath(import.meta.url)));
const target = process.argv[2] ?? 'windows_x64';
const platform = target.split('_')[0];
if (!['windows', 'macos', 'linux'].includes(platform) || !/^(windows|macos|linux)_(x64|arm64)$/.test(target)) {
  throw new Error(`Unsupported desktop target: ${target}`);
}
const source = process.env.ROVER_RESOURCES_DIR || join(project, '..', 'resources');
const dest = join(project, 'resources');
const staged = join(dest, '.staged');
const suffix = platform === 'windows' ? '.exe' : '';
const light = ['presets'];
const heavy = [`sing-box${suffix}`, `roverservice${suffix}`, 'rulesets'];
const exists = (path) => stat(path).then(() => true, () => false);

for (const name of [...light, ...heavy]) await stat(join(source, name));
await mkdir(dest, { recursive: true });
await mkdir(staged, { recursive: true });

// Small, human-maintained resources stay visible so `nsgo test -target` can
// copy them into its run directory cheaply.
for (const name of light) await cp(join(source, name), join(dest, name), { recursive: true, force: true });
if (await exists(join(source, 'build.json'))) await cp(join(source, 'build.json'), join(dest, 'build.json'), { force: true });

// Heavy resources (sing-box, RoverService, the ruleset cache) are kept in
// resources/.staged between builds. Moving them into resources/ only while
// building keeps every `nsgo test -target` run dir tiny instead of copying
// ~2500 files per run; rename is metadata-only, so no files are copied or
// deleted (and nothing lands in the Recycle Bin).
for (const name of heavy) {
  const visible = join(dest, name);
  const hidden = join(staged, name);
  if (await exists(visible)) {
    if (!(await exists(hidden))) await rename(visible, hidden);
  } else if (!(await exists(hidden))) {
    await cp(join(source, name), hidden, { recursive: true });
  }
  if (!(await exists(visible)) && await exists(hidden)) await rename(hidden, visible);
  else if (await exists(visible) && await exists(hidden)) await rm(hidden, { recursive: true, force: true });
}

let status = 1;
try {
  const result = spawnSync('go', ['tool', 'nsgo', 'build', '-target', target], { cwd: project, stdio: 'inherit' });
  if (result.error) throw result.error;
  status = result.status ?? 1;
} finally {
  for (const name of heavy) {
    const visible = join(dest, name);
    const hidden = join(staged, name);
    if (await exists(visible) && !(await exists(hidden))) await rename(visible, hidden);
  }
}
process.exitCode = status;
