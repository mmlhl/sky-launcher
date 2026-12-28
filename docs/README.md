# 公开文档索引

本目录仅存放面向最终用户与公开仓库贡献者的说明文档。

- [仓库总览（English）](../README.md) / [仓库总览（简体中文）](../README.zh-CN.md)：项目定位、目录职责、构建命令与 CI 发布流程
- [模块清单](modules.md)：由 `scripts/gen-docs.ps1` 自动生成的公开模块职责与依赖表
- 架构原则：
  - `internal/platform/win`、`internal/i18n`、`internal/netdns` 零内部包依赖，不反向依赖任何 `internal/*` 业务包；
  - `internal/release` 仅依赖 `internal/netdns`，独立承担版本检查、离线 Sigstore 溯源校验与原地原子自更新；
  - `internal/tunnel`、`internal/auth`、`internal/runtime` 彼此解耦，由 `internal/core` 统一编排；
  - `internal/ui` 通过 `Hooks` 回调与 `internal/core` 解耦，严禁直接导入 `core`；
  - `cloudflare/skylauncher-api` 与 `.github/workflows/build.yml` 构成云端发布与校验基础设施。
