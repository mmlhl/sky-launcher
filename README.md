# Sky Launcher

**English** | [简体中文](README.zh-CN.md)

<!-- More languages can be added here as README.<locale>.md (e.g. README.ja-JP.md, README.ko-KR.md) -->

A lightweight multi-account & multi-instance launcher for **Sky: Children of the Light** (Global / TGC Live on Windows).

It supports both **native Steam launch** and **direct login across 7 non-Steam mobile channels** (with smart auto dual-mode / Steam-free mode and mixed concurrent cold-starts), packaged as a single executable built with **Go (`CGO_ENABLED=0`) + Vue 3 + TypeScript + Vite + Naive UI**.

## Key Features

- **Multi-Channel Global Auth**: Sign in via official TGC Web OAuth across Google, Apple, Facebook, Nintendo, PlayStation, Twitch, Huawei, plus native current Steam account. Supports binding multiple channels to the same Sky account with automatic failover.
- **Multi-Instance & Multi-Container Docking**: Launch groups with free-window rect capture/restore, lightweight WebView2 multi-container docking (split, merge, custom layouts, focus auto-swap), fullscreen mode, and a live DWM monitoring wall.
- **Zero-Touch Isolation**: Runs each instance from an NTFS hard-link mirror without ever modifying the original Steam game directory.
- **Portable Backup & Self-Update**: Portable `.zip` export/import (DPAPI re-encryption), desktop `.lnk` shortcuts with single-instance forwarding, offline Sigstore provenance verification, and in-app atomic self-update.
- **Extensible Internationalization (i18n)**: Built-in English and Simplified Chinese UI, with a registry-driven locale architecture ready for additional languages.

## Repository Structure

| Path | Responsibility |
|---|---|
| `cmd/sky-launcher/` | Single application entry point and subprocess role routing |
| `internal/core/` | Application lifecycle and thin business orchestration |
| `internal/auth/` | Global TGC Web OAuth multi-channel auth contracts |
| `internal/runtime/` | Hard-link mirror isolation, Steam-free runtime, and instance launch |
| `internal/tunnel/` | Pluggable acceleration tunnel abstraction (defaults to `Noop`) |
| `internal/platform/win/` | Pure Win32 & WebView2 system wrappers (zero internal reverse dependencies) |
| `internal/i18n/` | Embedded backend locale catalogs and BCP 47 fallback translator |
| `internal/release/` | Release update checks, Sigstore bundle verification, and self-update |
| `internal/ui/` | Local HTTP control-plane API and `go:embed` frontend assets |
| `web/` | Vue 3 + TypeScript + Naive UI frontend console & dock container UI |
| `scripts/` | Unified build (`build.ps1`), repo gate (`check-repo.ps1`), and docgen (`gen-docs.ps1`) |
| `docs/` | Public developer and module documentation |

## Build & Verification

```powershell
# Regenerate public module list and local code index
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/gen-docs.ps1

# Install local Git hooks and exclude rules
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/install-hooks.ps1

# Run full repository checks (architecture DAG, i18n key parity, privacy scan, CGO_ENABLED=0 tests)
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/check-repo.ps1 -Mode full

# Build single-file executable (output: build/sky-launcher.exe)
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/build.ps1
```

> Pass `-SkipWeb` when debugging Go backend changes without rebuilding the frontend.

## Adding More Languages

Sky Launcher is structured to scale cleanly to additional languages:

1. **Documentation**: Add `README.<locale>.md` (for example `README.ja-JP.md`) and link it in the language bar at the top of `README.md`.
2. **Backend (`internal/i18n/locales/`)**: Add `<locale>.json` with the exact same keys as `en-US.json` / `zh-CN.json` (embedded and matched automatically).
3. **Frontend (`web/src/i18n/`)**: Add `locales/<locale>.json` and register one entry (native label + Naive UI locale pack) in `web/src/i18n/index.ts`. The in-app language picker adapts automatically (segmented buttons for ≤ 3 languages, dropdown selector for 4+).
4. **Verify**: Run `scripts/check-repo.ps1 -Mode full` to ensure 100% key parity across all locales.
