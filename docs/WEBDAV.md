# Shine WebDAV Backup & Restore

This document defines the exact file scope, sensitive-field policy, and atomic restore safety guarantees of Shine's WebDAV backup archive (`shine-backup-YYYYMMDD-HHMMSS.zip`).

## 1. Archive Format & Included Files

Every backup ZIP contains a self-verifying `manifest.json` (schema v1, `app: "dev.shine.mihomo"`) listing the exact byte size and lowercase SHA-256 digest of every payload file:

- `manifest.json` — schema version, Shine version, UTC timestamp, `include_secrets` flag, and file integrity list.
- `config.json` — application preferences, sidebar card order/visibility, shortcuts, DNS/Sniffer/SysProxy/Core/TUN settings, and profile/override metadata.
- `profiles/<id>.yaml` — every subscription/local profile YAML referenced by `config.json`.
- `overrides/<id>.yaml` — every YAML override file referenced by `config.json`.

## 2. Excluded Files (Machine-Local & Regenerable)

The following files and directories are **never** included in WebDAV backups:

- `cores/` — Mihomo binaries (platform/arch specific, large).
- `work/` — generated runtime `config.yaml`, GeoIP/GeoSite/GeoLite/ASN databases, and Mihomo cache.
- `updates/` — downloaded Shine application update archives.
- `sysproxy_journal.json` and lock files — OS-local system proxy recovery state.

## 3. Sensitive Fields Policy

- **Never exported**:
  - `webdav.password` (WebDAV password stays local only)
  - `core.binary_path` (machine-local executable path)
  - `auto_start` (OS startup entry)
  - `sys_proxy.enabled` and `tun.enable` (always reset to `false` so restoring on a new machine never unexpectedly hijacks system networking)
- **Opt-in sensitive fields** (scrubbed by default unless **Include controller secret & proxy auth** is enabled):
  - `core.secret` (Mihomo external controller Bearer token)
  - `core.authentication` / `core.explicit.authentication` (Mihomo inbound `user:pass` credentials)
- **Subscription & override files**: `profiles/*.yaml` and `overrides/*.yaml` necessarily contain remote subscription URLs and proxy node credentials so subscriptions work after restore. Remote WebDAV endpoints must therefore use **HTTPS** (plaintext HTTP is rejected except for `localhost` / `127.0.0.1` testing).

## 4. Safe Atomic Restore Guarantees

Before modifying any local file, `RestoreBackup` verifies the entire archive in memory:

1. Rejects non-ZIP data, oversized archives (> 32 MiB), symlinks, path traversal (`..`), and any unexpected file outside `{manifest.json, config.json, profiles/*.yaml, overrides/*.yaml}`.
2. Verifies `manifest.json` schema (`1`), app ID (`dev.shine.mihomo`), exact 1:1 file list, exact byte sizes, and SHA-256 checksums.
3. Parses `config.json` and verifies every referenced `profiles/<id>.yaml` and `overrides/<id>.yaml` exists and parses as valid YAML.
4. Snapshots existing local `config.json`, `profiles/`, and `overrides/` under `Store`'s write lock; if any file write fails, rolls back to the previous state automatically.
5. Preserves local `core.binary_path`, `auto_start`, and `webdav` settings so restoring on a fresh or existing installation keeps the app immediately usable.
