# 公开文档索引

本目录仅存放面向最终用户与公开仓库贡献者的说明文档。

- [仓库总览](../README.md)：项目定位、目录职责与构建命令
- [模块清单](modules.md)：由 `scripts/gen-docs.ps1` 自动生成的公开模块职责与依赖表
- 架构原则：
  - `internal/platform/win` 不反向依赖任何 `internal/*` 业务包；
  - `internal/tunnel`、`internal/auth`、`internal/runtime` 彼此解耦，由 `internal/core` 统一编排；
  - `internal/feature/*` 下每个特性自包含，可按模块说明独立移除。
