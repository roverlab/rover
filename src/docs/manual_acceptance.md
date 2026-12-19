# Rover 真机验收清单

自动化测试(`nsgo test` / `-target windows_x64`)不会启动 TUN 或系统代理,以下项目需在真机上手工验证。

## 前置
- [ ] 使用 `dist/releases/rover-0.4.0-windows-x64-setup.exe` 全新安装
- [ ] 构建目录 `dist/Rover-0.4.0-windows_x64` 含 `Rover.exe`、`roverservice.exe`、`sing-box.exe`、`presets/`、`rulesets/`;安装后的安装目录应包含同样的文件

## 启动与导航
- [ ] 应用正常启动,无白屏/崩溃
- [ ] 依次打开:Profiles、Logs、Connections、Policies、DNS Policies、Rule Providers、Settings
- [ ] 深色/浅色主题切换正常

## 内核与配置
- [ ] 导入订阅/配置成功,配置生成过程提示正常
- [ ] 启动 sing-box 内核成功,状态显示正确
- [ ] 停止内核后进程退出干净

## 网络模式(自动化未覆盖)
- [ ] 端口模式:本地端口可用,浏览器经代理可访问外网
- [ ] 系统代理:开启后系统代理设置被写入,关闭后恢复原值
- [ ] TUN 模式:开启后流量走 TUN,关闭后路由/网卡清理干净

## 策略与 DNS
- [ ] 新建/编辑/删除策略与策略规则
- [ ] DNS 服务器与 DNS 策略的新增、编辑、删除
- [ ] 规则提供者添加与更新

## RoverService
- [ ] 服务安装/卸载状态显示正确
- [ ] 卸载应用后服务与残留项被清除

## 退出
- [ ] 托盘/菜单退出后无后台残留进程
