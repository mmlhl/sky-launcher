// @summary 版本检查、Sigstore 离线构建溯源校验与原地原子自更新包说明
// Package release 负责官方版本检查、云端公告拉取、纯标准库离线 Sigstore Bundle 密码学校验与原子自更新。
// 约束：仅允许依赖 internal/netdns，严禁依赖 core、auth、runtime 或 ui。
package release
