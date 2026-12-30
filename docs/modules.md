# 模块清单（自动生成）

> 由 `scripts/gen-docs.ps1` 自动生成，仅供快速查阅各模块公开职责边界。

| 模块 | 职责 | 内部依赖 |
|---|---|---|
| `cmd/sky-launcher` | - | `internal/auth`, `internal/core`, `internal/i18n`, `internal/netdns`, `internal/platform/win`, `internal/release`, `internal/runtime`, `internal/tunnel`, `internal/ui` |
| `internal/auth` | auth 定义光遇国际服多渠道认证与票据获取抽象契约。 约束：禁止依赖 core、runtime、ui 或 feature/*。 | `internal/netdns`, `internal/platform/win` |
| `internal/core` | core 提供极薄的应用生命周期与模块编排能力。 约束：core 只通过接口协调 auth、runtime、tunnel 与可选 feature，不得包含具体协议或 Win32 细节。 | `internal/auth`, `internal/i18n`, `internal/platform/win`, `internal/release`, `internal/runtime`, `internal/tunnel` |
| `internal/i18n` | i18n 提供后端多语言文案加载、语言规范化与回退翻译能力。 约束：零内部包依赖（严禁导入任何 sky-launcher/internal/*）。 | 无 |
| `internal/netdns` | @summary 抗污染 DNS 解析器与防劫持 HTTP 客户端包说明 netdns 提供系统 DNS、公共 UDP DNS 与 DoH IP 直连三级回退解析能力。 约束：零内部包依赖（严禁导入任何 sky-launcher/internal/*）。 | 无 |
| `internal/platform/win` | win 提供纯 Win32 系统调用封装（窗口、DPAPI、DPI、CPU 亲和性、WebView2 宿主）。 约束：严禁导入任何 sky-launcher/internal/* 包，保持纯底层系统能力边界。 | 无 |
| `internal/release` | @summary 版本检查、Sigstore 离线构建溯源校验与原地原子自更新包说明 release 负责官方版本检查、云端公告拉取、纯标准库离线 Sigstore Bundle 密码学校验与原子自更新。 约束：仅允许依赖 internal/netdns，严禁依赖 core、auth、runtime 或 ui。 | `internal/netdns` |
| `internal/runtime` | runtime 负责游戏镜像隔离、无 Steam PE 桩生成、动态 RVA 定位、抢先 Hook 与并发冷启动调度。 约束：禁止依赖 core、auth、ui 或 feature/*。 | `internal/platform/win` |
| `internal/tunnel` | tunnel 提供可插拔的加速隧道与实例网络出口抽象。 一期默认挂载 NoopProvider，后续接入自建代理/TUN 内核时无需修改 core 与 runtime 主流程。 | 无 |
| `internal/ui` | ui 提供本地 HTTP 控制面 API 与 go:embed 前端静态资源服务。 约束：只通过 Hooks 回调获取能力，严禁导入 core 或任何 feature/*。 | 无 |
| `web/src` | Vue 3 + TypeScript + Naive UI 前端工程（共 41 个源码文件） | `/api/*` |
