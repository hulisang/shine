# Shine Release & Application Update Guide

This document describes Windows packaging (`zip` + `NSIS`), Ed25519 update feed signing, key management, and how Shine verifies and installs updates for both installed (NSIS) and portable (ZIP) copies.

## 1. Packaging Formats (`viva package` + `makensis`)

Shine builds two Windows artifacts from `viva.toml` using `go tool viva package`:

- **NSIS Installer** (`shine-<version>-windows-<arch>-setup.exe`): per-user install (`%LOCALAPPDATA%\Programs\Shine`, no UAC required), embeds `assets/icon.png` and bundled `geodata/`, writes `Uninstall.exe` and `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\dev.shine.mihomo`. User data lives in `%APPDATA%\Shine`, so overwrite upgrades preserve all profiles, overrides, and settings. Uninstallation requires Shine to exit first (which runs `AppState.Shutdown()` and restores system proxy); `shine.exe --recover-sysproxy` can also recover any journaled proxy state standalone.
- **Portable ZIP** (`shine-<version>-windows-<arch>.zip`): contains `shine.exe` and `geodata/` for extraction anywhere.

Local build command (requires `makensis` in `PATH` or `C:\Program Files (x86)\NSIS` for `nsis`):

```powershell
.\scripts\package-windows.ps1 -Format zip,nsis -Out build
```

For portable-only local packaging without NSIS:

```powershell
.\scripts\package-windows.ps1 -Format zip -Out build
```

## 2. Ed25519 Key Management & Rotation

Shine uses `github.com/vivaui/viva/update` with detached Ed25519 signatures (`latest.json` + `latest.json.sig`).

1. **Generate the release key pair once** (offline / on a maintainer machine):
   ```sh
   go tool viva update-keygen -private update.key -public internal/appupdate/public_keys.txt
   ```
2. **Public key (embedded in the binary)**: commit `internal/appupdate/public_keys.txt` (32-byte base64 public key, one per line). Never commit `update.key`.
3. **Private key (CI only)**: store the contents of `update.key` (64-byte base64 private key) in the GitHub Actions repository secret `VIVA_UPDATE_KEY`, and delete the local file after backing it up safely.
4. **Key rotation**: append the new public key as a second line in `internal/appupdate/public_keys.txt` and ship one release before switching `VIVA_UPDATE_KEY` to the new private key. Older releases will trust both keys during the transition.

Release CI verifies that `VIVA_UPDATE_KEY`'s derived public key matches `internal/appupdate/public_keys.txt` before building (`go run ./cmd/prepare-geodata -verify-update-key`).

## 3. Feed Generation & Verification (`viva feed`)

When publishing a tag `vX.Y.Z`, `.github/workflows/release.yml`:

1. Checks `[app] version` in `viva.toml` matches `X.Y.Z` and verifies `VIVA_UPDATE_KEY`.
2. Stamps `internal/appupdate/feed_url.txt` to `https://github.com/<owner>/<repo>/releases/latest/download/latest.json`.
3. Packages `shine-X.Y.Z-windows-amd64.zip` and `shine-X.Y.Z-windows-amd64-setup.exe` with verified `geodata/`.
4. Generates and signs `latest.json` + `latest.json.sig` via `go tool viva feed` with exact byte `size`, lowercase `sha256`, HTTPS asset URLs, and expiry (`-valid-for 2160h`).
5. Publishes the archives, `latest.json`, `latest.json.sig`, and `SHA256SUMS.txt` to GitHub Releases.

## 4. Client Update Flows (Installed vs. Portable)

Shine checks `latest.json` + `latest.json.sig` against its embedded Ed25519 public keys, `AppID` (`dev.shine.mihomo`), `channel` (`stable`), and `expires`. Any missing/invalid signature, tampered JSON, expired feed, wrong byte size, or SHA-256 mismatch is rejected and discarded before staging.

- **Installed copy (NSIS)** — detected via `Uninstall.exe` beside `shine.exe` or the `Uninstall\dev.shine.mihomo` `InstallLocation` registry entry:
  1. Selects the `windows/<arch>` `nsis` asset from `latest.json`.
  2. Downloads and verifies exact byte size and SHA-256.
  3. Hands the verified `-setup.exe` to `update.Install` (which checks Authenticode if signed, launches Viva's detached helper, calls `quitApp` to stop Mihomo & restore system proxy, runs silent NSIS upgrade preserving `%APPDATA%\Shine`, and relaunches Shine).
- **Portable copy (ZIP)**:
  1. Selects the `windows/<arch>` `zip` asset from `latest.json`.
  2. Downloads and verifies exact byte size and SHA-256.
  3. Unpacks into a temporary directory with strict zip-slip/symlink/size guards and root `shine.exe` presence check.
  4. Hands the unpacked payload directory to `update.Install` (`InstallOptions.Payload`), which copies files into Viva's staging directory, calls `quitApp`, swaps files atomically with same-volume rollback on error (without running NSIS or touching shortcuts/user data), and relaunches Shine.
