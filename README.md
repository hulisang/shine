<div align="center">

<img src="assets/icon.png" alt="Shine Logo" width="96" height="96" />

# Shine

**原生 GPU 渲染的 Mihomo 桌面代理客户端 — 基于 Go 与 Viva，零 WebView、零 Electron**

[![Release](https://img.shields.io/github/v/release/hulisang/shine?label=Release&color=2563EB)](https://github.com/hulisang/shine/releases/latest)
[![CI](https://github.com/hulisang/shine/actions/workflows/ci.yml/badge.svg)](https://github.com/hulisang/shine/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
![UI](https://img.shields.io/badge/UI-Viva%20GPU-2563EB)
![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20macOS-475569)
[![License: MIT](https://img.shields.io/badge/License-MIT-22C55E.svg)](LICENSE)

**简体中文** · [English](README_EN.md)

[下载安装](#下载安装) · [功能特性](#功能特性) · [界面预览](#界面预览) · [平台支持](#平台支持与验证状态) · [架构概览](#架构概览) · [开发与构建](#开发与构建)

</div>

---

## 下载安装

前往 [**GitHub Releases（最新版）**](https://github.com/hulisang/shine/releases/latest) 下载对应平台安装包（所有产物均附带 `SHA256SUMS.txt` 与 Ed25519 签名更新清单 `latest.json`）：

- **Windows (`amd64`)**：推荐安装版 `*-windows-amd64-setup.exe`（NSIS，无管理员需求、内置 GeoData），或解压即用的便携版 `*-windows-amd64.zip`。
- **Linux (`amd64`)**：Debian / Ubuntu 使用 `*_amd64.deb`，其他发行版或需要原地自动更新使用 `*-linux-amd64.tar.gz`。
- **macOS (`arm64` / `amd64`)**：下载对应架构的 `*-darwin-*.dmg`（当前构建尚未经过 Apple Developer ID 签名与公证，首次打开需在系统设置中放行）。

安装后可在「应用设置 → 应用更新」中通过 Ed25519 签名验证在线检查并升级新版本。

---

## 界面预览

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/preview-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/preview-light.png" />
    <img src="docs/screenshots/preview-light.png" alt="Shine 界面预览" width="920" />
  </picture>
</div>

<details>
<summary>展开同时查看浅色 / 深色主题对比</summary>

| 浅色主题 (Light) | 深色主题 (Dark) |
| :---: | :---: |
| ![Light](docs/screenshots/preview-light.png) | ![Dark](docs/screenshots/preview-dark.png) |

</details>

---

## 功能特性

### 原生轻量桌面体验
- **纯 Go + GPU 渲染**：基于 [Viva](https://github.com/vivaui/viva) 绘制，无 Chromium / WebView2 依赖，发行单二进制约 15 MiB，冷启动快、内存占用低。
- **现代桌面集成**：跟随系统浅色/深色模式与自定义主题色、Windows 11 原生 `Mica` / `Acrylic` 材质、系统托盘与静默启动、全局快捷键（带内部重复与系统占用冲突提示）、简体中文 / English 实时切换。

### 完整 Mihomo 控制台
- **代理与分流**：代理组展开/折叠、节点搜索、隐藏不可用、延迟测速与排序、规则 / 全局 / 直连模式切换。
- **订阅与覆写**：远程订阅导入、定时自动更新与流量/到期信息展示；支持本地与远程 YAML 覆写、全局/单订阅绑定、敏感字段脱敏及合并前后 Diff 对比。
- **实时观测与配置**：活动连接检索与一键断开、实时上传/下载速率折线图、分流规则、实时日志流、GeoData 外部资源管理、DNS / 域名嗅探可视化配置。
- **内核管理与 TUN**：内置官方 [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo) 稳定版/测试版 SHA-256 校验下载与多版本切换，支持托管 Sidecar 与外部 Controller 双模式，支持 TUN 虚拟网卡及 Windows UAC 提权守护。

### 安全边界与可靠性
- **私有本地 IPC**：托管 Sidecar 优先走用户私有通信通道（Windows Named Pipe / macOS & Linux `0700` Unix Domain Socket），并强制校验配置与控制端归属。
- **可恢复系统代理**：支持手动代理与本地 PAC 脚本，修改前先落盘带锁日志；异常崩溃重启自动恢复，若检测到外部程序修改过代理则拒绝静默覆盖（`ErrSysProxyChanged`）。
- **签名自更新与 WebDAV 备份**：基于 `viva/update` 的 Ed25519 签名校验应用更新（自动区分安装版与便携版）；零外部依赖 RFC 4918 WebDAV 备份，默认脱敏密钥并支持全量 SHA-256 校验与原子回滚恢复。

---

## 平台支持与验证状态

> Shine 坚持**不以可编译视为完整适配**，所有平台的真机验证范围和未覆盖项均在 [docs/PLATFORMS.md](docs/PLATFORMS.md) 与 [ROADMAP.md](ROADMAP.md) 如实记录。

| 平台 | 系统代理 | 开机自启 | Core IPC | 发行格式 | 验证状态 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Windows** (`amd64` / `arm64`) | WinINet（手动 / PAC） | 注册表 `Run` | Named Pipe | `.zip` / NSIS `.exe` | CI 全绿；已在 Windows 11 Sandbox (`26100`) 完成安装/升级/卸载、Mica/Acrylic、全局热键、签名自更新、WebDAV 恢复实机验收 |
| **Linux** (`amd64` / `arm64`) | GNOME `gsettings` / KDE `kwriteconfig5\|6` + D-Bus KIO；其他桌面提示 `HTTP_PROXY` | XDG Autostart `.desktop` | `$XDG_RUNTIME_DIR/shine/mihomo-*.sock` (`0700`) | `.tar.gz` / `.deb` / 可选 `.rpm` | CI 全绿；已在 Ubuntu 24.04.4 LTS (WSL2 + WSLg) 实测 GUI 窗口、GNOME/KDE 代理、Unix Socket IPC 与 `.deb` 安装（完整 GNOME/KDE 托盘与桌面浏览器代理待独立桌面复验） |
| **macOS** (`arm64` / `amd64`) | `networksetup`（手动 / PAC） | `LaunchAgent` `.plist` | `~/Library/Caches/shine/mihomo-*.sock` (`0700`) | `.app` / `.zip` / `.dmg` | `macos-latest` CI 全量测试与打包绿灯（真机 GUI、签名与 Apple 公证待 macOS 硬件验收） |

---

## 架构概览

```mermaid
flowchart LR
    UI["Viva GPU UI (internal/ui)"] --> State["AppState & 事件协调 (internal/state)"]
    State --> Store["Config & 4层 YAML 合并 (internal/config)"]
    State --> Core["Mihomo Sidecar / API 客户端 (internal/mihomo)"]
    State --> Sys["OS 平台层 (internal/sys)"]
    State --> Extras["应用更新 & WebDAV (internal/appupdate, internal/webdav)"]
    Core <-->|"Named Pipe / 0700 Unix Socket"| Mihomo["Mihomo 内核进程"]
    Sys --> OS["系统代理 / 托盘 / 自启 / 提权"]
```

---

## 开发与构建

### 环境要求
- Go `1.26+`
- Windows 打包 NSIS 安装包时需安装 `makensis`（NSIS）

### 常用命令

```sh
# 运行完整桌面应用（含系统托盘与 Mihomo 托管）
go run .

# 启动 Viva UI 热重载预览（隔离临时数据目录，不修改系统代理）
go tool viva dev .

# 静态检查、Viva 页面检查与全量自动化测试
go vet ./...
go vet -tags vivadev ./...
go tool viva vet
go test -count=1 ./...
```

### 各平台打包

```pwsh
# Windows: 生成便携 ZIP、NSIS 安装包与 SHA256SUMS.txt
.\scripts\package-windows.ps1 -Format zip,nsis -Out build
```

```sh
# Linux: 生成 .tar.gz 与 .deb（可选 FORMAT=tar.gz,deb,rpm）
bash ./scripts/package-linux.sh

# macOS: 生成 .app、.zip 与 .dmg（本地无证书时加 --no-sign）
bash ./scripts/package-macos.sh --no-sign
```

---

## 相关文档

- [跨平台支持矩阵与实机验收清单](docs/PLATFORMS.md)
- [正式发版、签名密钥与 GitHub Actions 指南](docs/RELEASE.md)
- [WebDAV 备份结构、脱敏策略与恢复机制](docs/WEBDAV.md)
- [完整开发路线图与验收记录](ROADMAP.md)

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
