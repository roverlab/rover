# Rover 完整应用 · NSGo

Rover 的原生应用实现，基于 [NSGo](https://github.com/nsgo-dev/nsgo)：**Go 负责数据与规则逻辑，界面由 NSGo 原生视图直接绘制**（不是 WebView 页面）。

不替换现有客户端窗口，只读写自己的数据库。

## 运行

需要 Go 1.27.5 或更高版本。

```bash
cd src
go run .
```

开发时可用模块里固定的工具，带热重载：

```bash
go tool nsgo dev
```

构建 Windows 版本（从仓库根目录 `resources/` 复制 presets、build.json 与大体积资源到本地 `resources/` 后执行 `nsgo build`，大体积资源构建后停在 `resources/.staged/`）：

```bash
node scripts/pack.mjs windows_x64
```

默认数据库在用户配置目录的 `roverlab.rover/nsgo-tsx-rover/database.json`。文件不存在时创建空库，不读取、不复制 Rover 正式库。

```bash
go run . --db path/to/database.json
```

`--db` 指向的文件会被直接修改。文件不存在时同样创建空库。

模板从仓库根目录的 `resources/presets` 读取。导入会替换当前策略；模板里如果带有 DNS 服务器和 DNS 策略，也会写入当前演示库。

## 已迁移

这是完整 Rover 原生应用迁移：应用外壳包含侧边栏、仪表盘、代理、订阅、日志、连接、策略、DNS 策略、规则集与设置入口。界面采用原生桌面风格：浅色 `#f3f4f6` / 深色 `#0d1015` 中性底、细描边扁平卡片（12px 圆角）、22px 半粗标题、克制的蓝色强调 `#3f5ff0` 与原生 Lucide 图标，去掉了渐变与发光阴影等网页化装饰。网络检测、服务启停、配置导入导出、文件选择、规则集读取、内核轮询与策略写入等耗时绑定均通过带 `context.Context` 的异步导出在后台 goroutine 执行，界面只显示加载状态而不会被阻塞；每秒快照轮询也走异步快照。Go 后端负责真实端口模式运行链路：生成安全的 sing-box 配置、启动/停止真实进程、采集日志、轮询 Clash API、连接 WebSocket、代理选择、关闭连接、远程订阅下载/刷新、YAML/JSON 订阅解析和配置 ZIP 导入导出。

- 策略列表：拖拽手柄列、序号、启用开关、名称与副标题、出站芯片、操作列
- 工具栏：240px 搜索框（含清空按钮）、带计数的状态分段筛选（全部 / 已启用 / 已禁用）、导入与添加按钮
- 未匹配时的出站：渐变提示条 + 策略设置弹窗（出站下拉、说明与提示）
- 新建与编辑：策略类型（标准 / 原始）、策略名称、出站选择器、规则集与高级规则；原始 JSON 模式
- 详情浮层：基本信息 2×2 卡片、规则集彩色标签、规则嵌套视图、时间信息；原始规则可复制
- 行操作下拉菜单：查看详情 / 编辑 / 删除（危险项分隔）
- 删除确认弹窗：居中图标、标题、说明与双按钮
- 从预设导入：点击模板卡片直接导入并替换
- 排序：拖拽手柄列打开菜单，上移 / 下移 / 置顶 / 置底（当前筛选结果内）
- 空状态、无匹配结果与轻提示

策略页规则集和高级规则保留原生编辑路径，规则会进入生成的 `route.rules`；远程订阅按 URL 下载并写入私有库，若当前内核暴露 Clash API 则代理和连接页面读取实时数据，否则保留可用的本地状态。原生应用提供端口模式、TUN、系统代理和 RoverService 控制入口；默认种子库关闭 TUN 与系统代理，测试也只走端口模式，不执行特权动作。TUN 启用前会检查 RoverService 可用，系统代理按平台调用 Windows 注册表或 macOS `networksetup`，RoverService 通过 Windows Named Pipe/Unix Socket 调用真实安装、卸载、状态和 sing-box 控制接口。

## 结构

```
src/
├── main.go                                  # 根包薄入口：embed src/resources、compiler.App 入口、Root 与启动
├── app_test.go / kernel_config_test.go / visual_test.go   # 根包 Go 测试（nsgo test -target 只运行根包测试）
├── ui/                                      # 原生界面
│   ├── App.tsx                              # 应用入口：外壳、导航、仪表盘、设置页
│   ├── ui.tsx                               # 通用组件与样式令牌
│   └── pages/                               # Policies.tsx / WorkspacePages.tsx / LivePages.tsx
├── tests/                                   # 界面交互测试（app.test.tsx / policies.test.tsx）
├── internal/
│   ├── rover/                               # Go 后端全部实现：native/runtime/配置生成/平台服务/测试钩子
│   └── store/                               # 与 database.json 同构的读写层
├── scripts/
│   ├── pack.mjs                             # 复制资源并执行 nsgo build
│   ├── test.mjs                             # 先清理再执行 nsgo test（透传参数）
│   └── clean.mjs                            # 清理 .nsgo 临时产物，保留类型缓存与截图基线
├── docs/                                    # 迁移审计文档
└── assets/                                  # 嵌入资源（应用图标与国旗字体，随源码跟踪）
```

根目录只保留配置、薄入口 `main.go` 和 3 个根包测试文件。Go 后端与 `store` 都在 `internal/` 下；根包测试留在根目录是因为 `nsgo test -target windows_x64` 只构建并运行根包测试，后端通过 `internal/rover/testhooks.go` 暴露少量测试句柄供其配置隔离状态。

| 文件 | 职责 |
| --- | --- |
| `main.go` | 嵌入 `ui`、`assets`、`nsgo.yaml`，声明 `compiler.App(app, "ui/App.tsx")` 入口，把 `Root` 与窗口参数交给 `internal/rover` 启动 |
| `internal/rover/` | Go 后端：`app.go` 入口与资源查找、`native.go` 注册 `app/rover`/`app/policies` 模块、`runtime.go`/`kernel_config.go`/`clash.go`/`groups.go`/`scheduler.go`/`service.go` 运行链路与平台服务、`testhooks.go` 测试句柄 |
| `internal/store/` | 与 `database.json` 同构的读写层，与 `mygo-policies/store` 一致，只写私有副本 |
| `ui/App.tsx` | 完整 Rover 原生应用外壳、导航、仪表盘、端口设置与策略页挂载 |
| `tests/policies.test.tsx` | 以用户操作方式驱动策略页的界面交互测试（1180×760 桌面窗口） |
| `app_test.go` | 用 `nsgotest` 验证创建、空状态、启停、排序、删除、未匹配出站与模板导入 |

## 验证

**默认只跑定向用例，不要一上来就跑全量测试**（Windows 全量 `TestTSX` 约 1 分 40 秒）。先运行类型/静态检查，再用 `-run` 只执行与本次改动相关的用例：

```bash
go tool nsgo check

# 单个用例：TestTSX/tests/<测试文件>/<用例名，空格替换为下划线>
go tool nsgo test -target windows_x64 -v -run 'TestTSX/tests/app.test.tsx/pauses_logs_with_a_snapshot' .

# 多个用例（正则）
go tool nsgo test -target windows_x64 -v -run 'TestTSX/tests/app.test.tsx/(pauses_logs_with_a_snapshot|pauses_connections_with_a_frozen)' .

# 按关键字筛选某个测试文件里的用例
go tool nsgo test -target windows_x64 -v -run 'TestTSX/tests/app.test.tsx/.*logs.*' .

# 仅刷新视觉基线截图
go tool nsgo test -target windows_x64 -run TestVisualBaseline .
```

`-run` 仍会先构建一次测试（约 8 秒），但只执行命中的用例，通常十几秒内完成；`-v` 可打印实际执行的用例名。只有跨模块大改、发布前或明确要求时才运行全量测试：

```bash
node scripts/test.mjs -target windows_x64   # 全量（先清理再执行 nsgo test）
node scripts/test.mjs                       # 当前平台全量
node scripts/pack.mjs windows_x64           # 复制资源并执行 nsgo build -target windows_x64
```

`go tool nsgo check` 通过（含 Go vet 与界面类型检查）；`node scripts/test.mjs` 共 21 项通过（1 项 macOS 测试跳过），包含全页面导航、关键 UI surface 与新增弹窗交互验收；`node scripts/test.mjs -target windows_x64` 共 14 项通过（2 个依赖源码目录的元测试跳过），覆盖 Windows 原生端口模式交互与视觉基线，并且不启动 TUN 或系统代理；`node scripts/pack.mjs windows_x64` 构建产物在 `dist/`。

### 测试流程说明

- 共享运行时资源位于仓库根目录 `resources/`（presets、build.json、sing-box、RoverService 与 rulesets）。运行时按可执行文件/工作目录向上查找 `resources/`，因此测试与本地运行直接读取根目录资源。`scripts/pack.mjs` 在构建时把这些资源复制到本地 `resources/`（大体积资源暂存于 `resources/.staged/`）并执行 `nsgo build`。由于 `go:embed` 与界面打包器都不能引用模块目录之外的文件，应用图标与国旗字体直接放在 `assets/` 中并随源码跟踪。
- `go tool nsgo check/test/build` 每次会在 `.nsgo/` 写入新的临时产物（`overlay-*` 等）。`scripts/test.mjs` 会在测试前后调用 `scripts/clean.mjs` 清理这些产物与遗留的 `run-*` 目录，同时保留 `.nsgo/types` 类型缓存与 `.nsgo/test/screenshots/` 截图基线；单独清理可执行 `node scripts/clean.mjs`。
