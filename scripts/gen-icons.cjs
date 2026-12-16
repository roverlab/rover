/**
 * 从单一图标源 public/icon.png 生成 Tauri 打包图标 (src-tauri/icons/)。
 *
 * - 打包(tauri build)前必须生成:exe 资源嵌入 / NSIS / macOS icns 都依赖它
 * - dev 启动时仅在缺失或源图更新时重新生成(mtime 判断)
 * - `tauri icon` 会顺带生成移动端 android/ios 图标,桌面版用不到,统一清理
 *
 * 用法:node scripts/gen-icons.cjs [--force]
 */
const fs = require("node:fs");
const path = require("node:path");
const { spawnSync } = require("node:child_process");

const root = path.resolve(__dirname, "..");
const source = path.join(root, "public", "icon.png");
const iconsDir = path.join(root, "src-tauri", "icons");
const target = path.join(iconsDir, "icon.ico");
const force = process.argv.includes("--force");

if (!fs.existsSync(source)) {
  console.error(`[gen-icons] source icon missing: ${source}`);
  process.exit(1);
}

function upToDate() {
  if (!fs.existsSync(target)) return false;
  try {
    return fs.statSync(target).mtimeMs >= fs.statSync(source).mtimeMs;
  } catch {
    return false;
  }
}

if (!force && upToDate()) {
  console.log("[gen-icons] icons up to date, skip");
  process.exit(0);
}

console.log(`[gen-icons] generating tauri icons from ${path.relative(root, source)}...`);
const run = spawnSync("npx", ["tauri", "icon", source], {
  cwd: root,
  stdio: "inherit",
  shell: true,
});
if (run.status !== 0) {
  console.error("[gen-icons] tauri icon failed");
  process.exit(run.status ?? 1);
}

// 清理移动端生成物(桌面版不需要)
for (const dir of ["android", "ios"]) {
  fs.rmSync(path.join(iconsDir, dir), { recursive: true, force: true });
}
console.log("[gen-icons] done");
