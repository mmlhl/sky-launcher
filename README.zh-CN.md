# Sky Launcher（光遇国际服多渠道启动器）

> **光遇国际服 PC 多开以及登录非 Steam 渠道** · Sky: Children of the Light (Global) PC Multi-Instance & Non-Steam Channel Login Launcher

[English](README.md) | **简体中文**

<!-- 后续新增语言文档时，可按 README.<locale>.md（如 README.ja-JP.md）命名并在此处追加链接 -->

面向 **Sky: Children of the Light（光·遇 国际服 / TGC Live）** 的轻量多渠道多开启动器。支持**当前 Steam 账号原生启动**与 **7 个非 Steam 手机渠道直登**（支持智能自动双模 / 脱 Steam 模式与混搭同时冷启动），采用 **Go (`CGO_ENABLED=0`) + Vue 3 + TypeScript + Vite + Naive UI** 单可执行文件架构。

## 核心特性

- **多渠道国际服直登**：支持通过 TGC 官方 Web OAuth 登录 Google、Apple、Facebook、Nintendo、PlayStation、Twitch、Huawei 以及当前 Steam 原生账号；支持同一账号绑定多渠道与自动故障转移。
- **多开启动组与多容器停靠**：支持自由窗坐标/Z 序一键抓取还原、轻量 WebView2 多容器停靠（拆出、合并、自定义布局、焦点自动互换、窗口位置与大小记忆）、全屏模式、视觉自动点击进服以及 DWM 实时监控墙。
- **原版目录零污染**：基于 NTFS 硬链接镜像隔离每个实例，绝不修改原版 Steam 游戏目录。
- **便携备份与快捷方式**：支持便携 `.zip` 备份导出/导入（DPAPI 凭证重加密）、账号/启动组/启动器桌面 `.lnk` 快捷方式与单实例参数转发、存储统计及一键重置。
- **正版溯源校验与原地自更新**：内置抗污染 DNS 三级回退、纯标准库离线 Sigstore Bundle 密码学溯源校验、GitHub Actions CI 自动签名、Cloudflare Worker/D1/R2 分发与应用内原地原子自更新。
- **可扩展多语言体系**：内置 English 与简体中文，前后端均采用注册表与自动扫描架构，后续可平滑扩展更多语言。

## 目录结构

| 路径 | 职责 |
|---|---|
| `cmd/sky-launcher/` | 唯一程序入口与子进程角色路由（`--oauth-window`、`--dock-window`、`--version-json`） |
| `internal/core/` | 应用生命周期、启动组、备份/快捷方式与更新编排 |
| `internal/auth/` | 国际服 Web OAuth 多渠道认证契约 |
| `internal/runtime/` | 硬链接隔离镜像、无 Steam 运行时、并发启动与视觉自动点击进服 |
| `internal/tunnel/` | 加速隧道抽象契约（默认 `Noop`，可插拔扩展） |
| `internal/netdns/` | 抗污染 DNS 三级回退解析器（系统 DNS → 公共 UDP → DoH IP 直连，零反向依赖） |
| `internal/release/` | 版本检查、纯标准库离线 Sigstore 溯源校验与原子自更新 |
| `internal/platform/win/` | 纯 Win32 与 WebView2 系统能力封装（零反向依赖） |
| `internal/i18n/` | 后端嵌入式多语言字典与 BCP 47 回退翻译（零反向依赖） |
| `internal/ui/` | 本地 HTTP 控制面 API 与 `go:embed` 前端挂载点 |
| `web/` | Vue 3 + TypeScript + Naive UI 控制台与容器前端工程 |
| `cloudflare/skylauncher-api/` | Cloudflare Worker 与 D1 表结构（版本查询、公告分发、构建溯源记录） |
| `.github/workflows/` | GitHub Actions 自动构建、Sigstore 签名证明、Release 发布、R2 上传与 D1 注册 |
| `scripts/` | 统一构建（`build.ps1`）、仓库门禁（`check-repo.ps1`）、索引生成（`gen-docs.ps1`）与钩子安装（`install-hooks.ps1`） |
| `docs/` | 公开开发者与模块文档 |

## 构建与校验

```powershell
# 一键生成公开模块清单与本地索引
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/gen-docs.ps1

# 安装本地 Git 钩子与排除规则
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/install-hooks.ps1

# 执行全部门禁（架构依赖、多语言键对齐、隐私扫描与 CGO_ENABLED=0 单测）
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/check-repo.ps1 -Mode full

# 构建单文件 exe（产物输出至 build/sky-launcher.exe）
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/build.ps1
```

> 仅调试后端且暂不重编前端时，可加 `-SkipWeb`。

## 发布与溯源校验流程

推送语义化版本标签（`v*.*.*`）后，`.github/workflows/build.yml` 会自动执行：

1. 编译前端（`web/`）并以 `CGO_ENABLED=0` 构建单文件 Windows 可执行程序，注入 `Version`、`Build`、`BuildTime`；
2. 通过 `actions/attest-build-provenance` 生成 Sigstore 构建溯源证明（`.sigstore.json`）；
3. 将可执行文件与 `.sigstore.json` 同步发布至 GitHub Releases 与 Cloudflare R2，并向 Cloudflare D1 注册版本与校验记录。

## 扩展更多语言指南

项目已为后续支持更多语言预留完整扩展点：

1. **文档**：新增 `README.<locale>.md`（例如 `README.ja-JP.md`），并在 `README.md` 及各语言 README 顶部语言栏追加链接。
2. **后端（`internal/i18n/locales/`）**：新增 `<locale>.json`，键集与 `zh-CN.json` / `en-US.json` 保持完全一致，后端会自动嵌入并匹配。
3. **前端（`web/src/i18n/`）**：新增 `locales/<locale>.json`，并在 `web/src/i18n/index.ts` 的 `localeRegistry` 中追加一条元数据（原生语言名 + Naive UI 语言包）。应用内语言选择界面会自动适配（≤ 3 种语言显示分段按钮，4 种及以上自动切换为下拉选择框）。
4. **校验**：运行 `scripts/check-repo.ps1 -Mode full` 确认所有语言文件键集 100% 对齐。
