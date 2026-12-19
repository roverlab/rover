# Rover Tauri → NSGo + TSX 迁移审计

> 证据范围：代码对照 + NSGo 无头交互测试 + Windows 原生窗口截图。所有自动化测试使用临时数据库，端口模式 בלבד；不会启用 TUN、系统代理或安装 RoverService。

## 页面与 UI 证据

| 原 Tauri 页面 | 原生页面 | 迁移状态 | Windows 截图 |
| --- | --- | --- | --- |
| Dashboard | `ui/App.tsx` DashboardPage | 已接入端口模式状态、启停、统计卡、设置入口 | `visual/dashboard.png` |
| Proxies | `ui/pages/LivePages.tsx` ProxiesPage | 已接入 API 刷新、代理选择、本地回退 | `visual/proxies.png` |
| Profiles | `ui/pages/WorkspacePages.tsx` ProfilesPage | 已接入新增、远程下载/刷新、搜索、编辑名称、删除 | `visual/profiles.png` |
| Logs | `ui/pages/LivePages.tsx` LogsPage | 已接入日志搜索、暂停、清空、实时文件读取 | `visual/logs.png` |
| Connections | `ui/pages/LivePages.tsx` ConnectionsPage | 已接入搜索、关闭单条/全部、WebSocket/HTTP 数据 | `visual/connections.png` |
| Policies | `ui/pages/Policies.tsx` | 已接入列表、编辑、详情、删除、排序、模板导入、最终出站 | `visual/policies.png`, `policy-editor.png`, `policy-detail.png`, `policy-delete.png` |
| DNS Policies | `ui/pages/WorkspacePages.tsx` DnsPage | 已接入 DNS 服务器列表新增/删除/持久化、策略搜索/新增/启停/删除 | `visual/dns-policies.png` |
| Rule Providers | `ui/pages/WorkspacePages.tsx` ProvidersPage | 已接入远程/本地字段、新增、搜索、刷新、查看内容、删除 | `visual/rule-providers.png` |
| Settings | `ui/App.tsx` SettingsPage | 已接入基础/高级/关于 Tab、端口/API、局域网、日志、自动启动、轻量模式、IPv6、Hosts、TUN 排除地址、配置查看、服务/代理/TUN入口 | `visual/settings.png` |

截图目录：`.nsgo/test/screenshots/windows/visual/`

## 原 Tauri IPC 对照

### 已接入

- 数据库：profiles、policies、dnsPolicies、ruleProviders、settings 的私有 JSON 持久化。
- 内核：端口配置生成、route.rules、sing-box 启停、PID、stderr 日志、停止。
- 订阅：HTTP 下载、JSON/YAML 解析、文件保存、刷新、最后更新时间。
- 运行数据：Clash API `/proxies`、`/connections`、WebSocket `/connections`。
- 操作：代理选择、关闭单连接、关闭全部连接、日志清空。
- 配置：ZIP 导出/导入，含 database.json/config.json。
- RoverService：Named Pipe/Unix Socket 状态、安装、卸载、特权 sing-box 启停入口。
- 系统代理：Windows 注册表、macOS networksetup 控制入口。
- TUN：服务可用性检查、端口内核切换、服务启动入口。

### 本轮补齐内容

- Profiles：接入真实系统文件选择器调用入口；解析并持久化 `subscription-userinfo` 的上传、下载、总量与到期时间；卡片显示用量进度与到期日期。
- Proxies：接入并发受限的批量测速队列入口；卡片内边距固定为 16（不提供密度切换按钮）。
- Settings：增加语言、浅色/深色/跟随系统主题、链式代理配置字段；增加首启语言弹窗。
- Application：接入 NSGo 原生托盘菜单，端口模式测试仍不启用 TUN、系统代理或特权服务。

## 本轮收口结果

- 策略：修复 NSGo 原生菜单在 Windows 目标测试中的可访问性问题，改为原生 TSX 操作菜单；详情、复制、删除、编辑、上下移/置顶/置底均有稳定交互测试；策略行已接入 PanResponder 拖拽排序路径。
- Dashboard：新增实时流量卡和 Canvas 折线图；Go 运行时接入 sing-box `/traffic` WebSocket，保留当前速率、累计流量和最近 40 个采样点。
- 自动启动：新增 Windows 当前用户 Run 注册表启用/禁用/读取闭环；Linux 使用用户 autostart desktop 文件；测试模式只持久化开关，不触碰系统自启动。
- 测试隔离：新增仅测试模式可用的私有示例库重置入口，每个 TSX 策略测试显式初始化，避免共享数据库状态污染。

## Tauri 弹窗 UI 补齐

- DNS 服务器弹窗：补齐服务状态栏与「DNS 服务设置」嵌套弹窗（启用开关、服务端口、代理端口）；列表补齐搜索、状态筛选、序号/启用/名称/类型/地址/出站列、行内启用开关与引用保护（引用来源覆盖 DNS 策略、路由策略、DNS 服务器域名解析与 DNS 策略设置）；新增/编辑改为独立嵌套弹窗，按类型展示 UDP/TCP/TLS/HTTPS（端口、路径、域名解析、出站）、Local（prefer_go）、Rover（上游、Fallback、Bootstrap、使用代理）与 Raw JSON 字段，补齐校验与配置错误弹窗。
- DNS 策略弹窗：补齐标准/原始 JSON 切换、DNS 服务器下拉、规则集选择弹窗（搜索、分组 Tab、选中计数、禁用标记）与规则编辑器弹窗（可视化规则树、JSON 预览与复制）；补齐规则集与高级规则互斥校验；详情弹窗补齐状态、原始规则复制、规则集、规则嵌套视图、时间信息与编辑入口；DNS 策略设置改为下拉选择并补充说明，未匹配 DNS 弹窗补齐提示。
- 策略弹窗：补齐规则集选择弹窗、高级规则编辑器弹窗与从预设导入时的覆盖确认弹窗；修复可视化规则编辑器输入值时焦点丢失问题。
- 订阅弹窗：添加/编辑订阅补齐名称必填与重名校验、更新间隔编辑；节点列表弹窗补齐搜索、隐藏超时、批量测速与延迟显示。
- 规则集弹窗：本地规则集的添加/编辑补齐可视化规则编辑器弹窗与 JSON 兼容编辑。
- 连接弹窗：补齐「添加到规则集」弹窗的规则提取选择、已有本地规则集搜索选择/新建规则集切换，并按 Tauri 逻辑合并规则树写入本地规则集。
- 设置：高级设置补齐链式代理可视化表单（前置/后置开关、服务器、端口、认证、出口网卡与独立保存）；当前配置弹窗补齐复制按钮；导入配置补齐成功提示弹窗。
- 后端补充：`appSnapshot` 返回分组列表供出站选择使用；新增 `ruleSetGroups` 原生函数合并自定义规则集与内置规则集分组；`dnsServerRefs` 对齐 Tauri 的引用来源与序号/名称结构。
- 新增/更新 TSX 测试覆盖 DNS 服务器新增校验与编辑、DNS 服务设置保存、DNS 策略规则集与规则编辑器弹窗、策略导入确认、策略规则编辑器弹窗、订阅编辑重名校验、链式代理可视化保存；Windows 原生视觉基线新增 `dns-servers-dialog.png`、`dns-server-form.png`、`dns-policy-form.png`、`policy-rule-editor.png` 截图。
- 最终验证：`go tool nsgo check` 通过；`go tool nsgo test` 21 passed / 1 skipped；`go tool nsgo test -target windows_x64` 14 passed / 2 skipped（2 个读源码的元测试在独立目录下跳过）；`go tool nsgo build -target windows_x64` 成功，产物位于 `dist/Rover-0.4.0-windows_x64` 与 `dist/releases/rover-0.4.0-windows-x64-setup.exe`。
- 调度器对照：已对齐 Tauri 的 `app-` 日志归档清理逻辑（`PruneLogArchives`，由 `TestPruneLogArchivesMatchesTauri` 覆盖）；其余三处差异有意保留：#1 运行中内核检查、#3 订阅更新间隔回退、#4 事件机制。

## 本轮继续对齐（Tauri 逻辑）

- 启动迁移：应用启动时调用 `migrateConfigMode`，把旧版根级 `mode` 移入 `experimental.clash_api.default_mode`，与 `config_file::migrate_config_mode` 一致。
- 构建信息：非测试模式 `getBuildInfo` 读取 `build.json` 的 `appVersion`、`singboxVersion`、`buildTime`、`buildNumber`、`commitSha`，缺失时回退为 `unknown` / 当前时间 / `dev`。
- 配置导入：`config:import` 恢复数据库后重置调度器、记录配置生成开始/结束与导入步骤事件，并按 Tauri `import_config` 并发重新下载全部远程订阅；失败写入运行日志不阻塞导入。
- DNS 同步：模板导入成功与 RoverService 安装成功后改用 `dns:syncState` 语义（启用则启动、禁用则停止），覆盖停止路径。
- DNS 服务器开关：`toggleDnsServerEnabled` 对齐 Tauri 返回值，命中返回 `true`、未命中返回 `false`。
- 内核重启：`writeConfigFile` 与 `restart` 使用已有 `config.json` 重启，不再被 `startPortKernel` 重新生成配置覆盖；重启前用 `isRunning` 兜底探测遗留内核；服务模式启动读取 RoverService 返回的 `startTime`，并保留 `already running` 重试与归属校验；端口内核停止失败会返回错误并清理运行状态。
- 数据库加载：对齐 `rover-core::db::normalize`，把旧数字 ID 统一转为字符串，清理策略 `preferred_outbound` / `preferredOutbound` 与订阅旧字段；仅含设置的模板导入后 `policies` 保持 `[]`，`dashboard-tun-mode` 仅识别字符串值。
- 新增测试：`TestLoadNormalizesLegacyIDsAndFields`、`TestTemplateWithoutPoliciesKeepsEmptyArray`、`TestImportConfigRefreshesRemoteProfiles`、`TestImportConfigFailureLeavesNoEvents`、`TestStartupMigratesLegacyConfigMode`、`TestWriteConfigPreservesProvidedFileWhileRestarting`。

## 生命周期与平台验证边界

- DNS、TUN、系统代理、RoverService 已补齐状态、安装/卸载、启停和 UI 闭环；测试模式使用完全隔离的内存状态模拟这些系统副作用，Windows 自动化验证了操作链路，但不会修改真实注册表、服务或网络配置。
- 真实生命周期待在独立 Windows 测试环境验收，包括 RoverService 安装与卸载、DNS/TUN 启停和系统代理切换恢复。当前机器的共享服务正运行旧版 Rover 的内核和 DNS。RoverService 的 sing-box 启停还会按进程名终止内核，因此该环境无法隔离生产实例与迁移测试。
- NSGo 的特权内核/DNS 启停在发出变更请求前校验配置或证书目录的归属。卸载前也检查活跃实例归属。Windows 系统代理写入后通知 WinINet 刷新。读取真实状态和归属判定已有验证，真实变更仍待验收。
- 页面复核补齐了 DNS 服务器和规则提供者排序、关于页的数据目录和项目主页入口、多关键词日志搜索以及 TUN 日志读取与清空。Tauri 轻量模式的退出保留内核（`lightweightModeEnabled` + `detachPortKernel`，含退出测试）与策略模板导入时的预设规则提供者导入（`applyTemplate` / `appImportPresetProviders`）已对齐。
- 流量图在无运行内核时显示安全的 0 值占位；真实曲线依赖 sing-box `/traffic` WebSocket。
- 连接页面已补齐主机/IP/端口/网络/类型/进程/链路/规则/上下行流量/持续时间字段展示；连接规则提取支持进程名、域名、IP 三类条件并写入原始规则。
- 策略高级规则：新增原生 TSX 可视化规则树编辑器，支持 all/any/not 嵌套逻辑组、字段搜索式选择、布尔/数组值、条件增删、节点上下移、组删除、JSON 预览和 sing-box logical JSON 持久化；保留高级 JSON 兼容编辑入口。

## 验证命令

```bash
go -C src tool nsgo check
go -C src tool nsgo test
go -C src tool nsgo test -target windows_x64
go -C src tool nsgo build -target windows_x64
go -C src tool nsgo test -target windows_x64 -run TestVisualBaseline .
```

当前集中验证结果：

- `go -C src test ./...`：通过；含 sing-box 真实配置校验、端口模式生命周期、调度与 Tauri 备份往返测试。
- `GOPROXY=file:///C:/Users/john/go/pkg/mod/cache/download go -C src tool nsgo check`：通过，Go vet 与 TSX 类型检查均通过。
- `GOPROXY=file:///C:/Users/john/go/pkg/mod/cache/download go -C src tool nsgo test`：21 passed, 0 failed, 1 skipped（macOS LaunchAgent 测试在 Windows 环境跳过）。
- Windows 原生测试：14 passed, 0 failed, 2 skipped（TestIPCChannelParity、TestIPCHandlerDiff 需要源码目录，仅在默认目标执行），包含全页面交互和 17 张截图基线。
- Windows 带资源构建成功。应用目录 `dist/Rover-0.4.0-windows_x64` 包含 RoverService，安装包位于 `dist/releases/rover-0.4.0-windows-x64-setup.exe`。
- `go -C roverservice test ./...` 通过，覆盖 DNS 解析器。
- 成品 `Rover.exe -probe-privileged` 实测连接到了 RoverService v1.1.1。共享 DNS 在 `127.0.0.1:5353` 运行，证书和配置均来自正式数据目录，运行中的 sing-box 属于 Rover 0.3.5，当前系统代理关闭。

## 规则集页面对齐（Tauri RuleProviders）

- 新增默认类型改为 Clash；新建远程规则集不再由前端预生成 id，由后端原子下载/转换，下载失败不落库；新建本地规则集强制至少一条规则；保存后不再重复刷新编辑的远程规则集。
- 行操作为「刷新 + 查看/编辑/删除」菜单，删除确认文案与 Tauri 一致并展示被策略/DNS/订阅引用时的删除失败提示；启用开关、排序分别改走 `updateRuleProvider` / `ruleProviderOrder`。
- 排序手柄支持 上移/下移/置顶/置底 与拖拽；页内 Toast 对齐 Tauri 通知文案（刷新成功/部分成功、删除失败、操作失败、更新间隔已保存等）。
- 查看规则集弹窗解析后端 `{content, error}` 结果，只读展示内容/错误并支持复制提示；设置弹窗每次打开读取 `rule-provider-update-interval`。
- 后端补齐：远程规则集编辑也校验 URL 必填；测试模式 resetTestState 的占位 binaryPath 不再参与规则集编译/反编译。
- 测试补充：`aligns rule providers with Tauri behaviors` 覆盖查看内容解析与复制、更新间隔保存、默认 Clash 下载失败不落库、引用保护删除、未引用删除与开关单条更新。

## 轻量模式重启状态对齐（Tauri is_singbox_running）

- 启动时在首帧快照前探测遗留内核（RoverService `/singbox/status`、本机 sing-box 进程、Clash API `/configs` 兜底），接管 `running` / `startedAt` / `lastPID`，重开应用立即显示运行中，不再先显示已停止。
- 后台 runtimeLoop 每 2 秒对非本进程持有的内核做同样探测，内核退出或服务停止后自动回落为未运行；`core.isRunning` 同步走该探测并回写状态。
- 自动启动流程对齐 Tauri：`applyKernelConfig` 写配置并按需重启（含轻量模式遗留内核），之后仅在 `isRunning` 仍为 false 时启动内核。
- 端口内核启动时仅在本进程持有子进程句柄时提前返回，遗留内核会按 Tauri local_start 清理后重新拉起。
- Windows 系统进程枚举改用 Toolhelp32 + QueryFullProcessImageName 原生 API，不再每次轮询外部命令，避免状态刷新卡顿。
- 测试：`TestPortKernelLifecycle` 增加轻量模式 detach 后新实例立即探测与停止验证；新增 `TestKernelProbeMatchesTauriFallbacks` 覆盖 Clash API `/configs` 鉴权探测与内核消失回落。

## macOS TUN 系统 DNS 网关（对齐 Electron dns-macos）

- Tauri/NSGo 当前 Rust 侧都没有网卡 DNS 设置；本轮按 Electron 旧实现 `electron/dns-macos.ts` 为 NSGo 补齐：TUN 内核在 macOS 上成功启动后，备份并把物理网卡白名单（Wi-Fi、Ethernet、USB/Thunderbolt 网卡等）的 DNS 设为 TUN 网关 `172.19.0.2`；停止内核时把物理网卡 DNS 清为 DHCP（`empty`）并清掉备份；退出时轻量模式保留内核和 DNS，非轻量停止内核则走同样清理。
- 新增 `internal/rover/dns_macos.go`：`networksetup -listallnetworkservices` 过滤 `*` 禁用项与物理网卡白名单、`-getdnsservers` 解析（含无 DNS 提示与 IP 校验）、`-setdnsservers` 设置/备份/恢复/清空，状态机与 Electron 的 `setTunDns` / `restoreDns` / `clearAllDns` / `isDnsModified` 一致。
- 接入点：`startPortKernel` 与 `setPrivilegedKernelRunning(true)` 成功后调用 `applyMacOSTunDNS`；`setPrivilegedKernelRunning(false)` 与 `stopPortKernel` 停止前调用 `clearMacOSTunDNS`（仅当 TUN 设置开启、存在 DNS 备份或系统 DNS 已指向 172.19.0.2 时清理，避免误改用户自定义 DNS）；测试模式与其他平台不执行外部命令。
- 测试：新增 `internal/rover/dns_macos_test.go`（7 个用例）覆盖 IP 校验与输出解析、物理网卡过滤、设置网关与恢复、清空备份、部分失败、遗留网关检测与其他平台跳过；`go tool nsgo test` 39 passed / 0 failed / 1 skipped。

## 规则集/连接页小修

- 弹窗内容层改为可接收按压（`onPress` 空处理 + `focusable={false}`），避免点击弹窗内非交互区域（如规则内容预览）穿透到遮罩导致弹窗关闭；规则集编辑弹窗的「规则内容」区域改为可点击直接打开规则编辑器，且不影响编辑弹窗。
- 连接页「添加到规则集」新建规则集时默认 `enabled: true`（不再先禁用），并通过 `setTestConnections` 测试钩子补充 UI 测试。

## 添加订阅/规则集下载 loading

- 后端将 `addNamedSubscription`、`saveRuleProvider` 改为带 `context.Context` 的异步包装（`appAddNamedSubscriptionAsync` / `appSaveRuleProviderAsync`），TSX 绑定返回 Promise，下载订阅或远程规则集时不再阻塞 UI 事件循环。
- 订阅添加弹窗保存按钮增加 loading 动画与“下载中...”文案，下载期间禁用取消/关闭并防止重复提交；规则集添加/编辑弹窗复用 `saving` 状态显示“保存中...” spinner，下载期间同样禁止关闭。

## 弹窗全窗口覆盖与订阅错误 Toast

- 共享 `Modal` / `ConfirmDialog`（`ui/ui.tsx`）与策略页弹窗（`ui/pages/Policies.tsx`）改用 `nsgo/base` 的 `Dialog`（核心模态层）：遮罩与弹窗层覆盖整个应用窗口（含侧边栏与标题栏），不再只覆盖内容列；点击弹窗外部区域通过全屏命中层关闭，不再依赖 `position: fixed` 的页面内遮罩。
- 订阅页（`ProfilesPage`）移除页面内容顶部被弹窗遮挡的红色错误行，改为复用全局 Toast（`showToast` + `<Toast>`），覆盖添加/更新/导入/删除/顺序/保存等错误，并补充添加、更新、导入、保存、删除的成功提示；Toast 增加最大宽度与居中换行，长错误信息不被截断。
- 测试补充：`shows subscription download errors as a toast above the add dialog` 覆盖下载失败时弹窗保持打开、Toast 显示“添加失败”且不落库；Windows 原生视觉基线截图已刷新验证全窗口遮罩。

- Toast 层级修正：新增 `DialogLayer` 维护模态层栈，全局 `Toast` 在模态打开时隐藏，改由最顶层 `DialogLayer` 在自身模态层内渲染 `ToastView`（fixed 提升到模态宿主），确保通知始终绘制在模态遮罩与弹窗卡片之上；策略页弹窗同样接入 `DialogLayer`。

## Hosts/TUN 排除地址逐行解析与刷新动画

- 设置页 Hosts 与 TUN 排除地址对齐 Tauri：读取 `hosts-override` / `tun-exclude-address` 时将 JSON 字符串数组逐行拆出显示（非法值回退为空），不再原样显示 `[]` 或数组 JSON；保存时按行拆分为 JSON 字符串数组写回；高级页的 Hosts、TUN 排除地址与链式代理不再各自提供独立保存按钮，统一由底部「保存设置」按钮一次性校验并序列化写入。
- 订阅更新、单个规则集刷新、规则集「全部刷新」改为带 `context.Context` 的异步绑定（`appRefreshSubscriptionAsync` / `appDownloadRuleProviderAsync` / `appDownloadAllRuleProvidersAsync`），TSX 返回 Promise，下载期间页面可继续操作。
- 订阅卡片刷新按钮显示 Spinner 并禁止重复触发；规则集行刷新显示 Spinner，「全部刷新」按钮显示 loading 动画与「刷新中...」文案，全部刷新期间远程规则集行同步显示 Spinner。
- 测试模式新增 `setTestDownloadDelay` 钩子与 TSX 用例：覆盖 Hosts/TUN 排除地址逐行解析与 JSON 数组写入、订阅与规则集刷新期间 Spinner 动画及页面非阻塞。`node scripts/test.mjs` 全量 39 passed / 0 failed / 1 skipped。

## 日志全文件搜索（从后往前、指定条数、搜索时停止自动刷新）

- 后端搜索改为覆盖当前完整 `sing-box.log`（不再限制为启动后的新增行），新增 `scanLinesReverse` 按 64KB 块从文件末尾向前逐行扫描，命中 `maxResults`（默认 200）条即停止，返回顺序仍为新到旧；支持跨块长行与多关键词 AND 匹配；搜索绑定 `readKernelLog` 改为带 `context.Context` 的异步包装，扫描大文件不阻塞界面。
- 日志页搜索改为防抖 300ms 后调用后端完整日志搜索，最多显示 200 条匹配结果；搜索期间显示搜索中状态与 Spinner，暂停按钮禁用，结果保持静态不自动刷新；`App` 在 `logsSearchActive` 为真时停止日志页的 1 秒快照轮询，只有修改关键词或离开页面后才恢复/重新查询。
- 测试补充：Go 用例 `TestKernelLogSearchScansFullFileBackward` 覆盖完整文件、快照前匹配行、跨 64KB 块长行、从新到旧与 maxResults 限制；TSX 用例覆盖搜索完整日志文件、暂停按钮禁用及搜索期间文件变化不自动刷新。`node scripts/test.mjs` 全量 40 passed / 0 failed / 1 skipped。

## DNS 服务端口统一到设置页

- DNS 服务器弹窗移除顶部「DNS 服务｜服务端口｜设置」状态栏及嵌套的「DNS 服务设置」弹窗（原 `DnsServiceSettingsDialog` 一并删除），弹窗只保留搜索筛选与服务器列表。
- 设置页「关于 → RoverService 与系统集成」的 DNS 服务下方新增「DNS 服务端口」一行：服务端口（`dns-server-port`，默认 5353，DoH 监听）与代理端口（`dns-proxy-port`，默认 17890，代理模式 DoH 转发），这两个端口随卡片底部统一的「保存设置」按钮（`settings-service-save`）一并校验 1-65535 并写入设置；基础页「服务端配置」与「应用配置」卡片底部也各提供「保存设置」按钮（`settings-server-save` / `settings-save`）。启用 DNS 服务及启动/停止/刷新状态仍在同一卡片内。
- TSX 测试改为在设置页「关于」页签修改 DNS 服务端口与代理端口并断言落库，同时断言 DNS 服务器弹窗不再出现旧设置入口；Windows 视觉基线截图已刷新。

## 首页网络检测地图对齐 Tauri 版

- 替换原手绘粗糙世界地图：新增 `src/ui/worldMap.ts`，由 world-atlas `land-110m.json` 提取陆地轮廓，使用与 Tauri 版 `d3-geo` `geoNaturalEarth1` 相同的 Natural Earth 投影预投影并归一化，在 ±180° 经线处切分后内嵌；绘制时仅填充陆地轮廓与细描边（浅色 `#dfe6ee`/`#c4cdd8`，深色 `#2d3a4f`/`#1e293b`），不绘制国界、经纬网与渐变。
- 检测到的出口国家/地区按 `COUNTRY_MAP_POINTS`（覆盖全部内置中文国家码）定位：在 Natural Earth 投影后的对应位置绘制外圈脉冲环与蓝色核心圆点（浅色 `#3b82f6`、深色 `#5c9aff`，浅/深色描边分别为白/`#0b0f19`），与 Tauri 版 `WorldMap.tsx` 的标记样式一致。
- 视觉基线截图已刷新；TSX 用例 `switches_dashboard_outbound_mode_and_detects_the_exit` 通过，并通过临时切换测试国家码确认标记落在对应国家位置后还原测试夹具。

## 首页实时流量首次进入不刷新修复

- 原因：NSGo 函数组件只执行一次，`TrafficCard` / `TrafficStatsCard` 在组件创建时一次性读取 `props.data.trafficHistory`、`currentTraffic`、`totalTraffic` 等并保存为局部常量，脱离了 `props.data` 的响应式 getter 追踪。首次进入首页时读到的是初始空快照，之后 1 秒轮询写入 `live` 信号不会刷新图表、速率和累计统计（切换到其他页面再回来会重新挂载组件，才读到最新快照）。
- 修复：`src/ui/App.tsx` 中 `TrafficCard` 与 `TrafficStatsCard` 的所有派生值改为 `computed(() => props.data...)`，JSX 文本（速率、累计、上传/下载、订阅/策略数量）和 Canvas `draw` 回调内通过调用 computed 读取；`draw` 内读取响应式值使 Canvas 在信号变化时自动重绘，空态条件 `points().length === 0` 也随信号切换。
- 验证：`go tool nsgo check`、定向用例 `switches_dashboard_outbound_mode_and_detects_the_exit` 与 `TestVisualBaseline` 通过。
