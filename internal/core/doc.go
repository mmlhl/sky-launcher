// Package core 提供极薄的应用生命周期与模块编排能力。
// 约束：core 只通过接口协调 auth、runtime、tunnel 与可选 feature，不得包含具体协议或 Win32 细节。
package core

// AppName 定义应用统一标识，用于数据目录与窗口标题前缀。
const AppName = "SkyLauncher"
