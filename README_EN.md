<div align="center">

<img src="assets/icon.png" alt="Shine Logo" width="96" height="96" />

# Shine

**A native GPU-rendered Mihomo desktop proxy client built with Go and Viva — zero WebView, zero Electron**

[![Release](https://img.shields.io/github/v/release/hulisang/shine?label=Release&color=2563EB)](https://github.com/hulisang/shine/releases/latest)
[![CI](https://github.com/hulisang/shine/actions/workflows/ci.yml/badge.svg)](https://github.com/hulisang/shine/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
![UI](https://img.shields.io/badge/UI-Viva%20GPU-2563EB)
![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20macOS-475569)
[![License: MIT](https://img.shields.io/badge/License-MIT-22C55E.svg)](LICENSE)

[简体中文](README.md) · **English**

[Download](#download) · [Features](#features) · [Preview](#preview) · [Platform Support](#platform-support--verification-status) · [Architecture](#architecture) · [Development](#development--packaging)

</div>

---

## Download

Grab the latest builds from [**GitHub Releases**](https://github.com/hulisang/shine/releases/latest) (all releases include `SHA256SUMS.txt` and an Ed25519-signed `latest.json` update feed):

- **Windows (`amd64`)**: `*-windows-amd64-setup.exe` (per-user NSIS installer with bundled GeoData) or portable `*-windows-amd64.zip`.
- **Linux (`amd64`)**: `*_amd64.deb` for Debian/Ubuntu, or portable `*-linux-amd64.tar.gz` (supports in-place self-updates).
- **macOS (`arm64` / `amd64`)**: `*-darwin-*.dmg` for Apple Silicon or Intel (current builds are unsigned/unnotarized; Gatekeeper requires manual approval on first launch).

Once installed, open **Settings → App Update** to check and apply Ed25519-verified upgrades in place.

---

## Preview

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/preview-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/preview-light.png" />
    <img src="docs/screenshots/preview-light.png" alt="Shine UI Preview" width="920" />
  </picture>
</div>

<details>
<summary>Compare Light & Dark themes side by side</summary>

| Light Theme | Dark Theme |
| :---: | :---: |
| ![Light](docs/screenshots/preview-light.png) | ![Dark](docs/screenshots/preview-dark.png) |

</details>

---

## Features

### Lightweight Native Desktop Experience
- **Pure Go + GPU Rendering**: Drawn directly on the GPU via [Viva](https://github.com/vivaui/viva) with no Chromium or WebView2 runtime — ~15 MiB single binary, fast cold startup, and low memory footprint.
- **Native OS Integration**: Automatic system light/dark appearance with custom accent colors, Windows 11 `Mica` / `Acrylic` translucent backdrops, system tray & start-minimized support, system-wide global shortcuts with duplicate/conflict reporting, and live Chinese / English language switching.

### Full Mihomo Control Plane
- **Proxies & Routing**: Expand/collapse proxy groups, search nodes, hide unavailable nodes, batch latency tests, sorting, and instant `Rule` / `Global` / `Direct` outbound switching.
- **Profiles & Overrides**: Remote subscription import with scheduled auto-updates and quota/expiry display; local & remote YAML overrides, global/per-profile bindings, secret masking, and side-by-side merged config diff.
- **Live Observability & Configuration**: Searchable active connections with one-click close, live upload/download traffic chart, routing rules, real-time log stream, GeoData resource management, and visual DNS / Sniffer editors.
- **Core Management & TUN**: Built-in SHA-256 verified downloads of official [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo) Stable/Alpha builds with multi-version switching, managed Sidecar & External Controller modes, and TUN support with Windows UAC elevation guard.

### Security & Reliability
- **User-Private Local IPC**: Managed Sidecar prefers private local IPC channels (Windows Named Pipe, macOS & Linux `0700` Unix Domain Socket) with strict controller ownership verification.
- **Recoverable System Proxy**: Supports Manual and local PAC proxy modes with locked, journaled state persistence — automatically restores on crash recovery and refuses to clobber externally modified settings (`ErrSysProxyChanged`).
- **Signed Self-Update & WebDAV Backup**: Ed25519-verified app updates via `viva/update` (handling both installed and portable layouts); zero-dependency RFC 4918 WebDAV backup with default credential scrubbing, full SHA-256 verification, and atomic rollback-safe restore.

---

## Platform Support & Verification Status

> Shine does **not** treat "it compiles" as complete platform verification. Real-machine verification coverage and remaining gaps are tracked transparently in [docs/PLATFORMS.md](docs/PLATFORMS.md) and [ROADMAP.md](ROADMAP.md).

| Platform | System Proxy | Launch on Login | Core IPC | Packages | Verification Status |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Windows** (`amd64` / `arm64`) | WinINet (Manual / PAC) | Registry `Run` | Named Pipe | `.zip` / NSIS `.exe` | CI green; verified end-to-end in Windows 11 Sandbox (`26100`) covering install/upgrade/uninstall, Mica/Acrylic, global shortcuts, signed self-update, and WebDAV restore |
| **Linux** (`amd64` / `arm64`) | GNOME `gsettings` / KDE `kwriteconfig5\|6` + D-Bus KIO; explicit `HTTP_PROXY` guidance elsewhere | XDG Autostart `.desktop` | `$XDG_RUNTIME_DIR/shine/mihomo-*.sock` (`0700`) | `.tar.gz` / `.deb` / optional `.rpm` | CI green; verified on Ubuntu 24.04.4 LTS (WSL2 + WSLg) for live GUI window, GNOME/KDE proxy, Unix Socket IPC, and `.deb` install (full GNOME/KDE tray & desktop browser routing pending standalone desktop) |
| **macOS** (`arm64` / `amd64`) | `networksetup` (Manual / PAC) | `LaunchAgent` `.plist` | `~/Library/Caches/shine/mihomo-*.sock` (`0700`) | `.app` / `.zip` / `.dmg` | `macos-latest` CI tests & `.app`/`.zip`/`.dmg` packaging green (real macOS GUI, signing & Apple notarization pending macOS hardware) |

---

## Architecture

```mermaid
flowchart LR
    UI["Viva GPU UI (internal/ui)"] --> State["AppState & Coordinator (internal/state)"]
    State --> Store["Config & 4-Layer YAML Merge (internal/config)"]
    State --> Core["Mihomo Sidecar & API Client (internal/mihomo)"]
    State --> Sys["OS Platform Layer (internal/sys)"]
    State --> Extras["Updater & WebDAV (internal/appupdate, internal/webdav)"]
    Core <-->|"Named Pipe / 0700 Unix Socket"| Mihomo["Mihomo Core Process"]
    Sys --> OS["System Proxy / Tray / Autostart / Elevation"]
```

---

## Development & Packaging

### Prerequisites
- Go `1.26+`
- NSIS (`makensis`) if building Windows NSIS installers

### Common Commands

```sh
# Run the full desktop application (with system tray & managed Mihomo)
go run .

# Launch Viva UI hot-reload preview (isolated temp data dir, never touches system proxy)
go tool viva dev .

# Static analysis, Viva page vet, and full test suite
go vet ./...
go vet -tags vivadev ./...
go tool viva vet
go test -count=1 ./...
```

### Packaging

```pwsh
# Windows: build portable ZIP, NSIS installer, and SHA256SUMS.txt
.\scripts\package-windows.ps1 -Format zip,nsis -Out build
```

```sh
# Linux: build .tar.gz and .deb (optional FORMAT=tar.gz,deb,rpm)
bash ./scripts/package-linux.sh

# macOS: build .app, .zip, and .dmg (pass --no-sign when building locally without certificates)
bash ./scripts/package-macos.sh --no-sign
```

---

## Documentation

- [Cross-Platform Support Matrix & Verification Checklist](docs/PLATFORMS.md)
- [Release, Signing Keys & GitHub Actions Guide](docs/RELEASE.md)
- [WebDAV Backup Schema, Redaction & Restore Guide](docs/WEBDAV.md)
- [Development Roadmap & Verification Log](ROADMAP.md)

## License

Released under the [MIT License](LICENSE).
