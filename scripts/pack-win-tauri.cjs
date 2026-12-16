/**
 * Windows 本地 Tauri 完整打包
 *
 * 用法:
 *   node scripts/pack-win-tauri.cjs                # 完整流程（准备资源 + 打包）
 *   node scripts/pack-win-tauri.cjs --skip-assets  # 资源已就绪，只跑 tauri build
 *
 * 环境变量:
 *   SINGBOX_VERSION  sing-box 版本，默认 1.13.13
 *
 * 流程:
 *   1. 生成 resources/build.json
 *   2. 下载 sing-box.exe 到 resources/
 *   3. 编译 roverservice.exe 到 resources/
 *   4. 下载并编译规则集到 resources/rulesets/
 *   5. tauri build 产出 NSIS 安装包
 */

const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');

const projectRoot = path.join(__dirname, '..');
const resourcesDir = path.join(projectRoot, 'resources');
const SINGBOX_VERSION = process.env.SINGBOX_VERSION || '1.13.13';

const skipAssets = process.argv.includes('--skip-assets');
const skipRulesets = process.argv.includes('--skip-rulesets');

function log(message) {
  console.log(`\n[pack-win-tauri] ${message}`);
}

function fail(message) {
  console.error(`\n[pack-win-tauri] 失败: ${message}`);
  process.exit(1);
}

/** 在项目根目录执行命令，失败即退出 */
function run(command, args, options = {}) {
  const label = options.label || [command, ...args].join(' ');
  log(`执行: ${label}`);
  const result = spawnSync(command, args, {
    stdio: 'inherit',
    cwd: options.cwd || projectRoot,
    shell: process.platform === 'win32',
    env: { ...process.env, ...(options.env || {}) },
  });
  if (result.error) fail(`${label} 无法启动: ${result.error.message}`);
  if (result.status !== 0) fail(`${label} 退出码 ${result.status}`);
}

function assertWindows() {
  if (process.platform !== 'win32') {
    fail('该脚本仅用于 Windows 本地打包，macOS/Linux 请使用 tauri build');
  }
}

function ensureResourcesDir() {
  if (!fs.existsSync(resourcesDir)) {
    fs.mkdirSync(resourcesDir, { recursive: true });
  }
}

/** 1. 生成 build.json */
function stepBuildInfo() {
  run('node', ['scripts/generate-build-info.cjs', SINGBOX_VERSION, 'local'], {
    label: '生成 resources/build.json',
  });
}

/** 2. 下载 sing-box.exe */
function stepDownloadSingbox() {
  run('node', ['scripts/download-singbox.cjs', SINGBOX_VERSION, 'win32', 'amd64'], {
    label: `下载 sing-box ${SINGBOX_VERSION} (windows-amd64)`,
  });
  const binary = path.join(resourcesDir, 'sing-box.exe');
  if (!fs.existsSync(binary)) fail(`sing-box.exe 未生成: ${binary}`);
}

/** 3. 编译 roverservice.exe */
function stepBuildRoverservice() {
  const serviceDir = path.join(projectRoot, 'roverservice');
  if (!fs.existsSync(serviceDir)) fail(`未找到 roverservice 目录: ${serviceDir}`);
  const output = path.join(resourcesDir, 'roverservice.exe');
  run('go', ['build', '-ldflags=-s -w', '-o', output, '.'], {
    label: '编译 roverservice.exe',
    cwd: serviceDir,
    env: { GOOS: 'windows', GOARCH: 'amd64', CGO_ENABLED: '0' },
  });
  if (!fs.existsSync(output)) fail(`roverservice.exe 未生成: ${output}`);
}

/** 4. 下载规则集（依赖 resources/sing-box.exe 做 .srs 编译） */
function stepDownloadRulesets() {
  run('npx', ['tsx', 'scripts/download-rulesets.js'], { label: '下载并编译规则集' });
}

/** 5. Tauri 打包 */
function stepTauriBuild() {
  run('npx', ['tauri', 'build'], { label: 'tauri build' });
}

function showArtifacts() {
  const bundleDir = path.join(projectRoot, 'src-tauri', 'target', 'release', 'bundle');
  if (!fs.existsSync(bundleDir)) {
    log('未找到 bundle 目录，请检查 tauri build 输出');
    return;
  }
  log('打包产物:');
  const walk = (dir) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(full);
      } else if (/\.(exe|msi|dmg|app\.tar\.gz)$/i.test(entry.name)) {
        const size = (fs.statSync(full).size / 1024 / 1024).toFixed(1);
        console.log(`  ${full} (${size} MB)`);
      }
    }
  };
  walk(bundleDir);
}

function main() {
  assertWindows();
  ensureResourcesDir();

  if (skipAssets) {
    log('已指定 --skip-assets，跳过资源准备');
  } else {
    stepBuildInfo();
    stepDownloadSingbox();
    stepBuildRoverservice();
    if (skipRulesets) {
      log('已指定 --skip-rulesets，跳过规则集下载');
    } else {
      stepDownloadRulesets();
    }
  }

  stepTauriBuild();
  showArtifacts();
  log('完成');
}

main();
