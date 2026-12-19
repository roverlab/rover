<div align="center">
<img src="src/assets/rover-icon.png" alt="Rover Logo" width="100">
<h1>Rover</h1>
<p><strong>跨平台 sing-box 图形客户端 · 原生桌面配置体验</strong></p>
<p>
<a href="https://github.com/roverlab/rover/releases"><img src="https://img.shields.io/github/v/release/roverlab/rover?style=for-the-badge&logo=github" alt="Release"></a>
<a href="https://github.com/roverlab/rover/releases"><img src="https://img.shields.io/github/downloads/roverlab/rover/total?style=for-the-badge&color=orange" alt="Downloads"></a>
<a href="https://github.com/roverlab/rover"><img src="https://img.shields.io/github/stars/roverlab/rover?style=for-the-badge" alt="Stars"></a>
<img src="https://img.shields.io/badge/Platform-Win%20%7C%20Mac%20%7C%20Linux-blue?style=for-the-badge&logo=electron" alt="Platform">
</p>
</div>

**Rover** 是一款基于 sing-box 的现代化跨平台桌面客户端，采用 Go 后端 + 原生桌面界面实现，界面由系统原生视图直接绘制（不使用 WebView）。告别手写 JSON 与命令行，为你提供**开箱即用、可视化**的代理体验。

## ✨ 核心特性

- ⚡ **轻量省资源**：原生控件渲染，无需 WebView；启动快、内存占用低，支持浅色 / 深色主题。
- 🎨 **完全可视化**：图形化编辑策略规则、DNS 策略与规则集，支持预设模板一键导入。
- 🛡️ **TUN 与系统代理**：一键接管全局流量，内置 RoverService 特权助手。
- 🔄 **兼容 Clash**：兼容 Clash / Mihomo 订阅与规则集，支持远程订阅下载刷新。
- 📊 **状态监控**：实时速率与流量、出口 IP 与地区定位、节点延迟测速、活动连接管理。
- 📦 **开箱即用**：内置多套经典分流模板，导入即用；数据独立，仅读写自己的 `database.json`。

## 🌐 协议支持

`Shadowsocks` / `VMess` / `VLESS (Reality)` / `Trojan` / `Hysteria2` / `TUIC` / `AnyTLS` / `HTTP/SOCKS5`

## 📸 截图预览

<div align="center">
<img src="screenshots/ScreenShot_2026-12-19_213015_660.png" alt="Rover 主界面" width="800" style="border-radius: 8px; box-shadow: 0 4px 6px rgba(0,0,0,0.1);">
</div>

## ⚡ 快速开始

1. **下载**：前往 [Releases](https://github.com/roverlab/rover/releases) 获取 Windows / macOS 版本（Windows 提供安装包与免安装压缩包，macOS 提供 Apple Silicon 磁盘镜像）。
2. **导入**：在「订阅」页粘贴订阅链接或导入本地配置，在「代理」页选择分组与节点。
3. **连接**：在「策略」页应用内置模板，开启代理（或 TUN 模式）即可畅游网络。

## 🛠️ 开发与构建

本地环境准备、运行调试、测试与打包的完整说明见 **[开发文档](./DEVELOPMENT.md)**。

```bash
cd src
go run .                    # 启动开发
node scripts/pack.mjs windows_x64   # 构建 Windows 版本
```

## 🤝 参与贡献

我们非常欢迎你的参与！

- 🐛 发现 Bug？提交 [Issue](https://github.com/roverlab/rover/issues)
- 💡 有好点子？发起 [Discussion](https://github.com/roverlab/rover/discussions)
- 🛠️ 提交 PR 前，请确保代码风格与现有架构保持一致。

**特别鸣谢**：[Sing-Box](https://github.com/SagerNet/sing-box) | [NSGo](https://github.com/nsgo-dev/nsgo) | [Go](https://go.dev/)

---

<div align="center">
<p>由 <strong><a href="https://github.com/roverlab">RoverLab</a></strong> 用 ❤️ 构建</p>
</div>
