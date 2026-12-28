// @summary 抗污染 DNS 解析器与防劫持 HTTP 客户端包说明
// Package netdns 提供系统 DNS、公共 UDP DNS 与 DoH IP 直连三级回退解析能力。
// 约束：零内部包依赖（严禁导入任何 sky-launcher/internal/*）。
package netdns
