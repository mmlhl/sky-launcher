# Sky Launcher（光遇国际服多渠道启动器）

面向 *Sky: Children of the Light*（国际服 / TGC Live）的轻量多渠道启动器。支持**当前 Steam 账号原生启动**与 **7 个非 Steam 手机渠道直登**（支持智能自动双模 / 脱 Steam 模式与混搭同时冷启动），采用 **Go (`CGO_ENABLED=0`) + Vue 3 + TypeScript + Vite + Naive UI** 单可执行文件架构。

## 目录结构

| 路径 | 职责 |
|---|---|
| `cmd/sky-launcher/` | 唯一程序入口与角色路由 |
| `internal/core/` | 应用生命周期与极薄业务编排 |
| `internal/auth/` | 国际服 Web OAuth 多渠道认证契约 |
| `internal/runtime/` | 隔离镜像、无 Steam 运行时与实例启动契约 |
| `internal/tunnel/` | 加速隧道抽象契约（默认 `Noop`，可插拔扩展） |
| `internal/feature/` | 可选特性模块（`dock` / `wall` / `updater`，均支持独立摘除） |
| `internal/platform/win/` | 纯 Win32 系统能力封装（零反向依赖） |
| `internal/i18n/` | 后端嵌入式多语言字典与回退翻译（零反向依赖） |
| `internal/ui/` | 本地 HTTP 服务与 `go:embed` 前端挂载点 |
| `web/` | Vue 3 + TypeScript + Naive UI 前端工程 |
| `scripts/` | 统一构建（`build.ps1`）与仓库门禁（`check-repo.ps1`） |
| `docs/` | 公开开发者与用户文档 |

## 构建与校验

```powershell
# 一键生成公开模块清单与本地索引
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/gen-docs.ps1

# 安装本地 Git 钩子与排除规则
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/install-hooks.ps1

# 执行全部门禁（架构依赖、文件规模、隐私与单测）
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/check-repo.ps1 -Mode full

# 构建单文件 exe（产物输出至 build/sky-launcher.exe）
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/build.ps1
```

> 仅调试后端且暂不重编前端时，可加 `-SkipWeb`。
