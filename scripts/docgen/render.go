// render.go 负责将 AST 与扫描结果渲染为多级 Markdown 索引文件。
package main

import (
	"fmt"
	"go/ast"
	"os"
	"regexp"
	"strings"
)

func parseDocFile(docText string) (summary, removeGuide string) {
	if idx := strings.Index(docText, "REMOVE-GUIDE"); idx >= 0 {
		removeGuide = strings.TrimSpace(docText[idx:])
		docText = docText[:idx]
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(docText), "\n") {
		l = strings.TrimSpace(l)
		l = strings.TrimPrefix(l, "Package ")
		if l != "" {
			lines = append(lines, l)
		}
	}
	summary = strings.Join(lines, " ")
	return summary, removeGuide
}

func extractGoSummary(raw []byte, f *ast.File) string {
	re := regexp.MustCompile(`(?m)^//\s*@summary\s+(.+)$`)
	if m := re.FindSubmatch(raw); len(m) == 2 {
		return strings.TrimSpace(string(m[1]))
	}
	if f.Doc != nil {
		first := strings.Split(strings.TrimSpace(f.Doc.Text()), "\n")[0]
		return strings.TrimSpace(first)
	}
	return "-"
}

func renderRepoMap(pkgs []goPkgInfo, webFiles []webFileInfo) string {
	var b strings.Builder
	b.WriteString("---\ntier: L1\ndomain: index\nload_when: 分块开发前快速定位目标模块与依赖关系（自动生成，勿手改）\n---\n\n")
	b.WriteString("# 代码分块总索引（自动生成）\n\n")
	b.WriteString("> AI 协作规则：先看本表定位目标模块，再只读对应的 `.ai/index/modules/<模块>.md`，无需通读全仓。\n\n")
	b.WriteString("## 1. Go 模块地图\n\n| 模块路径 | 一句话职责 | 内部依赖 | 文件/行数 | 详情卡 |\n|---|---|---|---|---|\n")
	for _, p := range pkgs {
		deps := "无"
		if len(p.InternalDep) > 0 {
			deps = "`" + strings.Join(p.InternalDep, "`, `") + "`"
		}
		sum := strings.ReplaceAll(p.Summary, "|", "\\|")
		if sum == "" {
			sum = "-"
		}
		b.WriteString(fmt.Sprintf("| `%s` | %s | %s | %d 文件 / %d 行 | [查看](modules/%s.md) |\n",
			p.RelDir, sum, deps, len(p.Files), p.TotalLines, p.SafeName))
	}
	totalWebLines := 0
	for _, w := range webFiles {
		totalWebLines += w.Lines
	}
	b.WriteString("\n## 2. 前端模块地图\n\n| 路径 | 职责 | 文件/行数 | 详情卡 |\n|---|---|---|---|\n")
	b.WriteString(fmt.Sprintf("| `web/src` | Vue 3 + TS + Naive UI 控制台前端 | %d 文件 / %d 行 | [查看](modules/web-src.md) |\n",
		len(webFiles), totalWebLines))
	return b.String()
}

func renderRoutes(routes []routeInfo) string {
	var b strings.Builder
	b.WriteString("---\ntier: L2\ndomain: index\nload_when: 新增、修改或联调 HTTP API 路由时\n---\n\n")
	b.WriteString("# HTTP API 路由索引（自动生成）\n\n| Method | Path | Handler | 源码位置 |\n|---|---|---|---|\n")
	for _, r := range routes {
		b.WriteString(fmt.Sprintf("| `%s` | `%s` | `%s` | `%s` |\n", r.Method, r.Path, r.Handler, r.Loc))
	}
	return b.String()
}

func renderI18nOverview(infos []i18nDomainInfo) string {
	var b strings.Builder
	b.WriteString("---\ntier: L2\ndomain: index\nload_when: 新增多语言文案或核对前后端翻译键覆盖范围时\n---\n\n")
	b.WriteString("# 多语言（i18n）覆盖总览（自动生成）\n\n| 作用域 | 已支持语言 | 键数量 | 命名空间 |\n|---|---|---|---|\n")
	for _, info := range infos {
		b.WriteString(fmt.Sprintf("| %s | `%s` | %d | `%s` |\n",
			info.Scope, strings.Join(info.Locales, "`, `"), info.KeyCount, strings.Join(info.Namespaces, "`, `")))
	}
	return b.String()
}

func renderGoModuleCard(p goPkgInfo) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("---\ntier: L2\ndomain: module-card\nload_when: 改动 %s 目录时\n---\n\n", p.RelDir))
	b.WriteString(fmt.Sprintf("# 模块卡：`%s`\n\n", p.RelDir))
	if p.Summary != "" {
		b.WriteString(fmt.Sprintf("- **职责**：%s\n", p.Summary))
	}
	if len(p.InternalDep) > 0 {
		b.WriteString(fmt.Sprintf("- **内部依赖**：`%s`\n", strings.Join(p.InternalDep, "`, `")))
	} else {
		b.WriteString("- **内部依赖**：无\n")
	}
	if p.RemoveGuide != "" {
		b.WriteString("\n## 摘除指南（REMOVE-GUIDE）\n\n```text\n" + p.RemoveGuide + "\n```\n")
	}
	b.WriteString("\n## 文件清单\n\n| 文件 | 行数 | 摘要 |\n|---|---|---|\n")
	for _, f := range p.Files {
		b.WriteString(fmt.Sprintf("| `%s` | %d | %s |\n", f.Name, f.Lines, strings.ReplaceAll(f.Summary, "|", "\\|")))
	}
	if len(p.Symbols) > 0 {
		b.WriteString("\n## 导出符号与行号\n\n| 类型 | 名称 | 签名/成员 | 位置 |\n|---|---|---|---|\n")
		for _, s := range p.Symbols {
			sig := strings.ReplaceAll(s.Sig, "|", "\\|")
			b.WriteString(fmt.Sprintf("| `%s` | `%s` | `%s` | `%s` |\n", s.Kind, s.Name, sig, s.Loc))
		}
	}
	return b.String()
}

func renderWebModuleCard(files []webFileInfo) string {
	var b strings.Builder
	b.WriteString("---\ntier: L2\ndomain: module-card\nload_when: 改动 web/src 前端代码时\n---\n\n")
	b.WriteString("# 模块卡：`web/src`\n\n| 文件 | 行数 | 摘要 | 导出符号 |\n|---|---|---|---|\n")
	for _, f := range files {
		sum := f.Summary
		if sum == "" {
			sum = "-"
		}
		exp := "-"
		if len(f.Exports) > 0 {
			exp = "`" + strings.Join(f.Exports, "`, `") + "`"
		}
		b.WriteString(fmt.Sprintf("| `%s` | %d | %s | %s |\n", f.RelPath, f.Lines, strings.ReplaceAll(sum, "|", "\\|"), exp))
	}
	return b.String()
}

func renderPublicModulesDoc(pkgs []goPkgInfo, webFiles []webFileInfo) string {
	var b strings.Builder
	b.WriteString("# 模块清单（自动生成）\n\n")
	b.WriteString("> 由 `scripts/gen-docs.ps1` 自动生成，仅供快速查阅各模块公开职责边界。\n\n")
	b.WriteString("| 模块 | 职责 | 内部依赖 |\n|---|---|---|\n")
	for _, p := range pkgs {
		deps := "无"
		if len(p.InternalDep) > 0 {
			deps = "`" + strings.Join(p.InternalDep, "`, `") + "`"
		}
		sum := strings.ReplaceAll(p.Summary, "|", "\\|")
		if sum == "" {
			sum = "-"
		}
		b.WriteString(fmt.Sprintf("| `%s` | %s | %s |\n", p.RelDir, sum, deps))
	}
	b.WriteString(fmt.Sprintf("| `web/src` | Vue 3 + TypeScript + Naive UI 前端工程（共 %d 个源码文件） | `/api/*` |\n", len(webFiles)))
	return b.String()
}

func writeText(path, content string) {
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		fatalf("写入 %s 失败: %v", path, err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
