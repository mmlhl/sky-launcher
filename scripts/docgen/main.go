// docgen 基于 Go AST 与前端正则扫描，一键生成多级 AI 索引（.ai/index/）与公开模块总览（docs/modules.md）。
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const modPrefix = "sky-launcher/"

type goFileInfo struct {
	Name    string
	Lines   int
	Summary string
}

type symbolInfo struct {
	Kind string
	Name string
	Sig  string
	Loc  string
}

type goPkgInfo struct {
	ImportPath  string
	RelDir      string
	SafeName    string
	Summary     string
	RemoveGuide string
	InternalDep []string
	Files       []goFileInfo
	Symbols     []symbolInfo
	TotalLines  int
}

type routeInfo struct {
	Method  string
	Path    string
	Handler string
	Loc     string
}

type webFileInfo struct {
	RelPath string
	Lines   int
	Summary string
	Exports []string
}

type i18nDomainInfo struct {
	Scope      string
	Locales    []string
	KeyCount   int
	Namespaces []string
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		fatalf("获取工作目录失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		fatalf("请在仓库根目录运行 docgen: %v", err)
	}

	pkgs, routes := scanGoTree(root)
	webFiles := scanWebTree(root)
	i18nInfos := []i18nDomainInfo{
		scanI18nDir("后端 (internal/i18n)", filepath.Join(root, "internal", "i18n", "locales")),
		scanI18nDir("前端 (web/src/i18n)", filepath.Join(root, "web", "src", "i18n", "locales")),
	}

	indexDir := filepath.Join(root, ".ai", "index")
	modDir := filepath.Join(indexDir, "modules")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		fatalf("创建索引目录失败: %v", err)
	}
	if oldCards, err := filepath.Glob(filepath.Join(modDir, "*.md")); err == nil {
		for _, old := range oldCards {
			_ = os.Remove(old)
		}
	}

	writeText(filepath.Join(indexDir, "00-repo-map.md"), renderRepoMap(pkgs, webFiles))
	writeText(filepath.Join(indexDir, "01-api-routes.md"), renderRoutes(routes))
	writeText(filepath.Join(indexDir, "02-i18n-overview.md"), renderI18nOverview(i18nInfos))
	for _, p := range pkgs {
		writeText(filepath.Join(modDir, p.SafeName+".md"), renderGoModuleCard(p))
	}
	writeText(filepath.Join(modDir, "web-src.md"), renderWebModuleCard(webFiles))
	writeText(filepath.Join(root, "docs", "modules.md"), renderPublicModulesDoc(pkgs, webFiles))

	fmt.Printf("docgen 完成: %d 个 Go 包, %d 条路由, %d 个前端文件 -> .ai/index/ & docs/modules.md\n",
		len(pkgs), len(routes), len(webFiles))
}

func scanGoTree(root string) ([]goPkgInfo, []routeInfo) {
	pkgDirs := make(map[string]bool)
	for _, top := range []string{"cmd", "internal"} {
		base := filepath.Join(root, top)
		_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.HasSuffix(d.Name(), ".go") && !strings.HasSuffix(d.Name(), "_test.go") {
				pkgDirs[filepath.Dir(p)] = true
			}
			return nil
		})
	}

	var dirs []string
	for d := range pkgDirs {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)

	reRoute := regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+)\s+([^"]+)",\s*([^)]+)\)`)
	var pkgs []goPkgInfo
	var routes []routeInfo

	for _, dir := range dirs {
		rel, _ := filepath.Rel(root, dir)
		rel = filepath.ToSlash(rel)
		fset := token.NewFileSet()
		parsed, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool {
			return !strings.HasSuffix(fi.Name(), "_test.go")
		}, parser.ParseComments)
		if err != nil {
			fatalf("解析 %s 失败: %v", rel, err)
		}
		for _, pkg := range parsed {
			info := goPkgInfo{
				ImportPath: modPrefix + rel,
				RelDir:     rel,
				SafeName:   strings.ReplaceAll(rel, "/", "-"),
			}
			depSet := map[string]bool{}
			var fileNames []string
			for fn := range pkg.Files {
				fileNames = append(fileNames, fn)
			}
			sort.Strings(fileNames)

			for _, fullPath := range fileNames {
				f := pkg.Files[fullPath]
				baseName := filepath.Base(fullPath)
				raw, _ := os.ReadFile(fullPath)
				lines := bytes.Count(raw, []byte{'\n'}) + 1
				info.TotalLines += lines

				if baseName == "doc.go" && f.Doc != nil {
					info.Summary, info.RemoveGuide = parseDocFile(f.Doc.Text())
				}
				info.Files = append(info.Files, goFileInfo{
					Name:    baseName,
					Lines:   lines,
					Summary: extractGoSummary(raw, f),
				})
				for _, imp := range f.Imports {
					ip := strings.Trim(imp.Path.Value, `"`)
					if strings.HasPrefix(ip, modPrefix+"internal/") {
						depSet[strings.TrimPrefix(ip, modPrefix)] = true
					}
				}
				if rel == "internal/ui" {
					for i, line := range strings.Split(string(raw), "\n") {
						if m := reRoute.FindStringSubmatch(line); len(m) == 4 {
							routes = append(routes, routeInfo{
								Method: m[1], Path: m[2], Handler: strings.TrimSpace(m[3]),
								Loc: fmt.Sprintf("%s/%s:%d", rel, baseName, i+1),
							})
						}
					}
				}
				info.Symbols = append(info.Symbols, extractExportedSymbols(fset, f, baseName)...)
			}
			for d := range depSet {
				info.InternalDep = append(info.InternalDep, d)
			}
			sort.Strings(info.InternalDep)
			pkgs = append(pkgs, info)
		}
	}
	return pkgs, routes
}

func extractExportedSymbols(fset *token.FileSet, f *ast.File, baseName string) []symbolInfo {
	var out []symbolInfo
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil && d.Name.IsExported() {
				pos := fset.Position(d.Pos())
				out = append(out, symbolInfo{
					Kind: "func", Name: d.Name.Name,
					Sig: formatFuncSig(fset, d),
					Loc: fmt.Sprintf("%s:%d", baseName, pos.Line),
				})
			}
		case *ast.GenDecl:
			if d.Tok != token.TYPE && d.Tok != token.CONST {
				continue
			}
			for _, sp := range d.Specs {
				if ts, ok := sp.(*ast.TypeSpec); ok && ts.Name.IsExported() {
					pos := fset.Position(ts.Pos())
					out = append(out, symbolInfo{
						Kind: "type", Name: ts.Name.Name,
						Sig: describeType(ts.Type),
						Loc: fmt.Sprintf("%s:%d", baseName, pos.Line),
					})
				}
				if vs, ok := sp.(*ast.ValueSpec); ok {
					for _, id := range vs.Names {
						if id.IsExported() {
							pos := fset.Position(id.Pos())
							out = append(out, symbolInfo{
								Kind: "const", Name: id.Name,
								Sig: "const " + id.Name,
								Loc: fmt.Sprintf("%s:%d", baseName, pos.Line),
							})
						}
					}
				}
			}
		}
	}
	return out
}

func formatFuncSig(fset *token.FileSet, d *ast.FuncDecl) string {
	clone := &ast.FuncDecl{Name: d.Name, Type: d.Type}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, clone); err != nil {
		return "func " + d.Name.Name + "(...)"
	}
	return strings.TrimSpace(buf.String())
}

func describeType(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.InterfaceType:
		var m []string
		for _, f := range t.Methods.List {
			for _, n := range f.Names {
				m = append(m, n.Name)
			}
		}
		return "interface { " + strings.Join(m, ", ") + " }"
	case *ast.StructType:
		var fs []string
		for _, f := range t.Fields.List {
			for _, n := range f.Names {
				if n.IsExported() {
					fs = append(fs, n.Name)
				}
			}
		}
		return "struct { " + strings.Join(fs, ", ") + " }"
	default:
		return "type"
	}
}

func scanWebTree(root string) []webFileInfo {
	webSrc := filepath.Join(root, "web", "src")
	var out []webFileInfo
	reSummary := regexp.MustCompile(`@summary\s+([^\r\n*-]+)`)
	reExport := regexp.MustCompile(`(?m)^export\s+(?:async\s+)?(?:function|interface|type|const)\s+([A-Za-z0-9_]+)`)
	_ = filepath.WalkDir(webSrc, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".ts") && !strings.HasSuffix(d.Name(), ".vue") {
			return nil
		}
		if d.Name() == "env.d.ts" {
			return nil
		}
		raw, _ := os.ReadFile(p)
		text := string(raw)
		rel, _ := filepath.Rel(root, p)
		sum := ""
		if m := reSummary.FindStringSubmatch(text); len(m) == 2 {
			sum = strings.TrimSpace(strings.TrimSuffix(m[1], "-->"))
		}
		var exps []string
		for _, m := range reExport.FindAllStringSubmatch(text, -1) {
			exps = append(exps, m[1])
		}
		out = append(out, webFileInfo{
			RelPath: filepath.ToSlash(rel),
			Lines:   bytes.Count(raw, []byte{'\n'}) + 1,
			Summary: sum,
			Exports: exps,
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].RelPath < out[j].RelPath })
	return out
}

func scanI18nDir(scope, dir string) i18nDomainInfo {
	info := i18nDomainInfo{Scope: scope}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return info
	}
	nsSet := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		lang := strings.TrimSuffix(e.Name(), ".json")
		info.Locales = append(info.Locales, lang)
		if lang == "zh-CN" || info.KeyCount == 0 {
			raw, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			var obj map[string]any
			if json.Unmarshal(raw, &obj) == nil {
				keys := flattenKeys("", obj)
				info.KeyCount = len(keys)
				for _, k := range keys {
					nsSet[strings.Split(k, ".")[0]] = true
				}
			}
		}
	}
	sort.Strings(info.Locales)
	for ns := range nsSet {
		info.Namespaces = append(info.Namespaces, ns)
	}
	sort.Strings(info.Namespaces)
	return info
}

func flattenKeys(prefix string, obj map[string]any) []string {
	var out []string
	for k, v := range obj {
		full := k
		if prefix != "" {
			full = prefix + "." + k
		}
		if sub, ok := v.(map[string]any); ok {
			out = append(out, flattenKeys(full, sub)...)
		} else {
			out = append(out, full)
		}
	}
	return out
}
