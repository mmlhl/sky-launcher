// Package ui 提供本地 HTTP 控制面 API 与 go:embed 前端静态资源服务。
// 约束：只通过 Hooks 回调获取能力，严禁导入 core 或任何 feature/*。
package ui
