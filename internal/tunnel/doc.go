// Package tunnel 提供可插拔的加速隧道与实例网络出口抽象。
// 一期默认挂载 NoopProvider，后续接入自建代理/TUN 内核时无需修改 core 与 runtime 主流程。
//
// REMOVE-GUIDE（完整移除本模块步骤）：
// 1. 删除整个 internal/tunnel/ 目录；
// 2. 移除 cmd/sky-launcher/main.go 中对 tunnel 的初始化与注入；
// 3. 移除 internal/core/app.go 中的 Tunnel 字段及 internal/ui/routes_tunnel.go 路由。
package tunnel
