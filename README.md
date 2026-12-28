# Sky Launcher

> **Sky: Children of the Light (Global) PC Multi-Instance & Non-Steam Channel Login Launcher** · 光遇国际服 PC 多开以及登录非 Steam 渠道

**English** | [简体中文](README.zh-CN.md)

<!-- More languages can be added here as README.<locale>.md (e.g. README.ja-JP.md, README.ko-KR.md) -->

A lightweight multi-account & multi-instance launcher for **Sky: Children of the Light** (Global / TGC Live on Windows).

It supports both **native Steam launch** and **direct login across 7 non-Steam mobile channels** (with smart auto dual-mode / Steam-free mode and mixed concurrent cold-starts), packaged as a single executable built with **Go (`CGO_ENABLED=0`) + Vue 3 + TypeScript + Vite + Naive UI**.

## Key Features

- **Multi-Channel Global Auth**: Sign in via official TGC Web OAuth across Google, Apple, Facebook, Nintendo, PlayStation, Twitch, Huawei, plus native current Steam account. Supports binding multiple channels to the same Sky account with automatic failover.
- **Multi-Instance & Multi-Container Docking**: Launch groups with free-window rect capture/restore, lightweight WebView2 multi-container docking (split, merge, custom layouts, focus auto-swap, remembered window rect), fullscreen mode, visual Play-button auto-click, and a live DWM monitoring wall.
- **Zero-Touch Isolation**: Runs each instance from an NTFS hard-link mirror without ever modifying the original Steam game directory.
- **Portable Backup & Shortcuts**: Portable `.zip` export/import with DPAPI credential re-encryption, desktop `.lnk` shortcuts for accounts/groups/launcher with single-instance forwarding, storage inspection, and factory reset.
- **Provenance Verification & Atomic Self-Update**: Built-in anti-pollution DNS fallback, pure-Go offline Sigstore Bundle cryptographic provenance verification, GitHub Actions CI signing, Cloudflare Worker/D1/R2 release distribution, and in-app atomic self-update.
- **Extensible Internationalization (i18n)**: Built-in English and Simplified Chinese UI, with a registry-driven locale architecture ready for additional languages.

## Repository Structure

| Path | Responsibility |
|---|---|
| `cmd/sky-launcher/` | Single application entry point and subprocess role routing (`--oauth-window`, `--dock-window`, `--version-json`) |
| `internal/core/` | Application lifecycle, launch groups, backup/shortcuts, update orchestration |
| `internal/auth/` | Global TGC Web OAuth multi-channel auth contracts |
| `internal/runtime/` | Hard-link mirror isolation, Steam-free runtime, instance launch, and visual Play-button auto-click |
| `internal/tunnel/` | Pluggable acceleration tunnel abstraction (defaults to `Noop`) |
| `internal/netdns/` | Three-tier anti-pollution DNS fallback (system DNS → public UDP → IP-direct DoH, zero internal deps) |
| `internal/release/` | Release checks, pure-Go offline Sigstore provenance verification, and atomic self-update |
| `internal/platform/win/` | Pure Win32 & WebView2 system wrappers (zero internal reverse dependencies) |
| `internal/i18n/` | Embedded backend locale catalogs and BCP 47 fallback translator (zero internal deps) |
| `internal/ui/` | Local HTTP control-plane API and `go:embed` frontend assets |
| `web/` | Vue 3 + TypeScript + Naive UI frontend console & dock container UI |
| `cloudflare/skylauncher-api/` | Cloudflare Worker + D1 schema for release metadata, announcements, and provenance lookup |
| `.github/workflows/` | Automated CI build, Sigstore attestation, GitHub Release, R2 upload, and D1 registration |
| `scripts/` | Unified build (`build.ps1`), repo gate (`check-repo.ps1`), docgen (`gen-docs.ps1`), and hooks (`install-hooks.ps1`) |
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

## Release & Provenance Workflow

Pushing a semver tag (`v*.*.*`) triggers `.github/workflows/build.yml`, which:

1. Builds the frontend (`web/`) and single-file Windows executable (`CGO_ENABLED=0`) with injected `Version`, `Build`, and `BuildTime`;
2. Generates a Sigstore provenance attestation bundle (`.sigstore.json`) via `actions/attest-build-provenance`;
3. Publishes the executable and `.sigstore.json` to GitHub Releases and Cloudflare R2, and registers the release record in Cloudflare D1.

## Adding More Languages

Sky Launcher is structured to scale cleanly to additional languages:

1. **Documentation**: Add `README.<locale>.md` (for example `README.ja-JP.md`) and link it in the language bar at the top of `README.md`.
2. **Backend (`internal/i18n/locales/`)**: Add `<locale>.json` with the exact same keys as `en-US.json` / `zh-CN.json` (embedded and matched automatically).
3. **Frontend (`web/src/i18n/`)**: Add `locales/<locale>.json` and register one entry (native label + Naive UI locale pack) in `web/src/i18n/index.ts`. The in-app language picker adapts automatically (segmented buttons for ≤ 3 languages, dropdown selector for 4+).
4. **Verify**: Run `scripts/check-repo.ps1 -Mode full` to ensure 100% key parity across all locales.
