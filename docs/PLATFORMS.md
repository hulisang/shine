# Cross-Platform Support Matrix (macOS & Linux)

This document details Shine's macOS and Linux platform integrations, environment coverage, known limitations, packaging/signing requirements, and real-machine verification checklists. Compiling cleanly is **not** treated as complete verification; real OS validation is tracked separately in `ROADMAP.md`.

## 1. macOS

| Capability | Implementation | Notes |
| --- | --- | --- |
| System Proxy | `networksetup` (`internal/sys/darwin_sysproxy.go`) | Manages Web, Secure Web, SOCKS, PAC (`-setautoproxyurl`), and Bypass across all active non-`*` network services. Persists `darwin_sysproxy_journal.json` with `flock` before modifying; restores cleanly on exit or crash and refuses to clobber externally modified services (`ErrSysProxyChanged`). |
| Launch on Login | `LaunchAgent` (`internal/sys/darwin_autostart.go`) | Writes `~/Library/LaunchAgents/dev.shine.mihomo.plist` (`RunAtLoad=true`, `ProcessType=Interactive`). |
| Core IPC | Unix Domain Socket (`internal/sys/platform_darwin.go`) | Private `0700` directory under `~/Library/Caches/shine/mihomo.sock` (fallback `/tmp/shine-<uid>/mihomo.sock`). |
| Global Shortcuts | Viva `app.RegisterGlobalShortcut` | Supported natively on macOS via Carbon/Cocoa hotkey registration. |
| Packaging | `scripts/package-macos.sh` (`viva package --target darwin`) | Produces `Shine.app`, `shine-<ver>-darwin-<arch>.zip` (for `viva/update`), and `.dmg`. |
| Signing & Notarization | Required before public distribution | Configure `APPLE_SIGNING_IDENTITY` (or `APPLE_CERTIFICATE` + `APPLE_CERTIFICATE_PASSWORD`) plus App Store Connect API credentials (`APPLE_API_KEY`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER`) in GitHub Actions secrets. Unsigned bundles are blocked by Gatekeeper. |

### Real macOS Verification Checklist (Pending macOS Hardware/CI)
- [ ] First install from `.dmg` to `/Applications/Shine.app`, launch, verify system tray & UI rendering.
- [ ] Toggle Manual and PAC system proxy via `networksetup`, verify crash recovery (`kill -9` + relaunch) and external modification conflict protection.
- [ ] Toggle Launch on Login (`~/Library/LaunchAgents/dev.shine.mihomo.plist`) and verify startup.
- [ ] Verify Unix Socket IPC with real macOS `mihomo` binary and Developer ID signing + notarization staple check (`spctl -a -vv`).

---

## 2. Linux Environment Matrix

| Desktop / Session | System Proxy Backend | Actual Proxy Scope | Global Shortcuts (Viva) | XDG Autostart | Unix Socket IPC |
| --- | --- | --- | --- | --- | --- |
| **GNOME on X11** (`ubuntu:GNOME`, `GNOME`, `Cinnamon`, `MATE`, `Budgie`) | `gsettings` (`org.gnome.system.proxy*`) + journaled restore | Chromium/Chrome, Firefox (when set to "Use system proxy"), GTK/WebKitGTK, Electron apps. Terminal/CLI tools (`curl`, `git`, Go) require `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`/`NO_PROXY` env vars. | **Supported** (X11 grab) | `$XDG_CONFIG_HOME/autostart/dev.shine.mihomo.desktop` | `$XDG_RUNTIME_DIR/shine/mihomo.sock` (`0700`) |
| **GNOME on Wayland** | `gsettings` (`org.gnome.system.proxy*`) + journaled restore | Same as GNOME X11 (GUI apps obeying GSettings; CLI requires env vars). | Requires the XDG GlobalShortcuts portal and user approval | Same | Same |
| **KDE Plasma 5/6 on X11** | `kwriteconfig6` / `kwriteconfig5` (`kioslaverc`) + D-Bus KIO signal + journaled restore | KDE/Qt/KIO apps, Chromium/Chrome, Firefox ("Use system proxy"). CLI tools still require shell env vars. | **Supported** (X11 grab) | Same | Same |
| **KDE Plasma 5/6 on Wayland** | `kwriteconfig6` / `kwriteconfig5` (`kioslaverc`) + D-Bus KIO signal + journaled restore | Same as KDE X11. | Requires the XDG GlobalShortcuts portal and user approval | Same | Same |
| **wlroots / Sway / Hyprland / i3 / XFCE** | Not auto-managed (returns explicit guidance error) | User must configure `HTTP_PROXY` / `HTTPS_PROXY` / `ALL_PROXY` / `NO_PROXY` in shell/session or use TUN mode. | X11 WMs: **Supported**; Wayland compositors: Requires the XDG GlobalShortcuts portal and user approval | Same (for DEs honoring XDG autostart) | Same |

### Linux Display Server Note
- Shine's default Viva `v0.7.0` build still requires X11 / XWayland (`DISPLAY`) for the window. On Wayland, global shortcut registration uses the XDG Desktop Portal separately. The desktop may ask for approval asynchronously; registration returning successfully does not confirm the final binding. This path has not yet been verified on a full Wayland desktop.

### Linux Packaging (`scripts/package-linux.sh`)
- `tar.gz`: portable archive + Viva `viva/update` self-update target (`shine-<ver>-linux-<arch>.tar.gz`).
- `.deb`: Debian/Ubuntu package with freedesktop `.desktop` menu entry and icon.
- `.rpm`: opt-in via `FORMAT=tar.gz,deb,rpm` when `rpmbuild` is available.

### Real Linux Verification Checklist
- [x] **Ubuntu 24.04.4 LTS (WSL2 + WSLg)**: verified native Linux `internal/sys` & `internal/mihomo` tests (`flock`, `SIGTERM`, Unix socket IPC), real GNOME `gsettings` (`dbus-run-session`) and KDE `kreadconfig5`/`kwriteconfig5` Manual/PAC apply + crash recovery + `ErrSysProxyChanged` conflict, unsupported DE (`sway`) `HTTP_PROXY` guidance, XDG Autostart `.desktop` create/read/delete, real Linux `mihomo` `v1.19.34` download + SHA-256 + Unix Domain Socket IPC (`0700` `$XDG_RUNTIME_DIR/shine/mihomo-*.sock`), Wayland (`XDG_SESSION_TYPE=wayland` -> `ErrUnsupported` with Viva `v0.6.12`) vs X11 (`XGrabKey` success) global shortcuts, `.deb` install/uninstall & `.tar.gz` archive, and live WSLg GUI window launch + `SIGTERM` clean shutdown.
- [ ] **Full GNOME (X11 & Wayland) Desktop**: verify system tray icon/menu in GNOME Shell (AppIndicator), Chromium/Firefox system proxy routing vs CLI env var boundary, and real X11 global hotkey trigger.
- [ ] **Full KDE Plasma 6 (X11 & Wayland) Desktop**: verify `kwriteconfig6` + `dbus-send` KIO live reload, StatusNotifier tray, and desktop browser routing.
- [x] **Linux `viva/update` Self-Update (Ubuntu 24.04.4 LTS WSL2 + WSLg)**: verified against local trusted HTTPS feed (`latest.json` + Ed25519 `latest.json.sig`): rejected wrong Ed25519 signature (`ErrSignature`) and tampered `.tar.gz` last byte (`ErrChecksum`); confirmed `.deb`-installed `/usr/bin/shine` refuses in-place overwrite via `dpkg-query` (`ErrManagedExternally`); verified portable `.tar.gz` live `0.1.0 -> 0.2.0` atomic swap + auto-restart into live `0.2.0` GUI window with `shine.old` auto-cleaned and user `SHINE_DATA_DIR` preserved.
