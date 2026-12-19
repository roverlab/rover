# Rover 开发与构建

本文档说明如何在本地运行、调试与打包 Rover。架构与源码细节见 [`src/README.md`](./src/README.md)。

## 环境要求

- Go 1.27.5 或更高版本（`src/go.mod` 已声明）
- Node.js 20+（推荐 22）
- Git

## 技术栈

- **界面**：NSGo 原生视图，由系统直接绘制（不使用 WebView）
- **后端**：Go，负责数据库、策略规则、sing-box 配置生成与内核控制
- **内核**：sing-box 1.13.13
- **特权助手**：RoverService（Windows 服务 / macOS LaunchDaemon）

## 1. 准备运行时资源

首次运行前，需要把内核、规则集与特权助手放入仓库根目录的 `resources/`（大体积文件不入库）：

```bash
# 下载 sing-box（Windows x64 示例；macOS Apple Silicon 用 darwin arm64）
node scripts/download-singbox.cjs 1.13.13 win32 amd64

# 生成内置规则集与清单
node scripts/download-rulesets.js

# 构建 RoverService
# Windows x64：
cd roverservice && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-s -w" -o ../resources/roverservice.exe . && cd ..
# macOS Apple Silicon：
cd roverservice && GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -ldflags="-s -w" -o ../resources/roverservice . && cd ..
```

`resources/build.json` 为可选的构建信息（版本、sing-box 版本、提交号等），本地不创建也可运行；GitHub 工作流会自动生成。

## 2. 运行与热重载

```bash
cd src
go run .          # 直接运行原生窗口
go tool nsgo dev  # 开发模式，带热重载
```

默认数据库位于用户配置目录下的 `roverlab.rover/nsgo-tsx-rover/database.json`，不存在时创建空库，不会读取或修改其他客户端的正式配置。也可以指定独立数据库：

```bash
go run . --db path/to/database.json
```

## 3. 检查与测试

```bash
cd src
go tool nsgo check
go tool nsgo test -target windows_x64 -v -run 'TestTSX/tests/app.test.tsx/<用例名>' .
```

默认只跑与改动相关的定向用例，不要一上来就跑全量；完整验证方式见 [`src/README.md`](./src/README.md#验证)。

## 4. 打包安装包

```bash
cd src
node scripts/pack.mjs windows_x64   # Windows x64：安装包与免安装目录输出到 src/dist/
node scripts/pack.mjs macos_arm64   # macOS Apple Silicon：需在 macOS 上执行
```

打包脚本会把根目录 `resources/` 下的资源复制到 `src/resources/`（大体积文件构建时从 `.staged/` 暂存目录移入，构建后移回），构建完成后产物位于 `src/dist/`：

- `Rover-<版本>-<目标>/`：免安装目录（可执行文件与运行时资源）
- `releases/rover-<版本>-windows-x64-setup.exe`（Windows 安装包，附 `.sha256`）
- `releases/rover-<版本>-macos-arm64.dmg`（macOS 安装镜像，附 `.sha256`）

## 5. GitHub Actions 构建与发布

工作流位于 [`.github/workflows/build.yml`](./.github/workflows/build.yml)，在推送 `v*` 标签或手动触发（`workflow_dispatch`）时构建：

- **Windows x64**：安装包 `rover-<版本>-windows-x64-setup.exe`（附 `.sha256`）与免安装压缩包 `rover-<版本>-windows-x64-portable.zip`
- **macOS Apple Silicon（arm64）**：磁盘镜像 `rover-<版本>-macos-arm64.dmg`（附 `.sha256`）

手动触发时产物作为 Actions Artifacts 上传；推送 `v*` 标签时自动创建 GitHub Release，并附上安装文件、校验和与安装脚本（`install.ps1` / `install.sh`）。
