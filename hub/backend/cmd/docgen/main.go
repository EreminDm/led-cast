// Команда docgen — генерирует Markdown-документацию для всех пакетов hub
// из Go-комментариев (go/doc). Запускать из hub/backend:
//
//	go run ./cmd/docgen
//
// Вывод: hub/docs/README.md + hub/docs/backend/<pkg>.md
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/doc"
	"go/format"
	"go/parser"
	"go/token"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const module = "ledcasthub"

func main() {
	log.SetFlags(0)
	log.SetPrefix("docgen: ")

	cwd, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}

	docsDir := filepath.Join(cwd, "..", "docs")
	backendDir := filepath.Join(docsDir, "backend")
	if err := os.MkdirAll(backendDir, 0o755); err != nil {
		log.Fatal(err)
	}

	pkgs := findPackages(cwd)

	var index strings.Builder
	fmt.Fprintf(&index, "# Документация ledcast-hub\n\n")
	fmt.Fprintf(&index, "_Сгенерировано: %s_\n\n", time.Now().Format("2006-01-02 15:04"))
	fmt.Fprintf(&index, "## Go-пакеты (backend)\n\n")

	for _, p := range pkgs {
		outFile, err := genPackageDoc(p, backendDir)
		if err != nil {
			log.Printf("skip %s: %v", p.importPath, err)
			continue
		}
		relOut, _ := filepath.Rel(docsDir, outFile)
		fmt.Fprintf(&index, "- [`%s`](./%s)\n", p.importPath, filepath.ToSlash(relOut))
		log.Printf("✓  %s", outFile)
	}

	indexPath := filepath.Join(docsDir, "README.md")
	if err := os.WriteFile(indexPath, []byte(index.String()), 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("✓  %s", indexPath)
}

// pkgInfo — один Go-пакет: директория и import-путь.
type pkgInfo struct {
	dir        string
	importPath string
}

// findPackages обходит cmd/ и internal/ и возвращает все пакеты с .go-файлами.
func findPackages(root string) []pkgInfo {
	var pkgs []pkgInfo
	for _, sub := range []string{"cmd", "internal"} {
		subDir := filepath.Join(root, sub)
		if _, err := os.Stat(subDir); err != nil {
			continue
		}
		filepath.Walk(subDir, func(path string, info os.FileInfo, err error) error { //nolint:errcheck
			if err != nil || !info.IsDir() {
				return err
			}
			entries, err := os.ReadDir(path)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") &&
					!strings.HasSuffix(e.Name(), "_test.go") {
					rel, _ := filepath.Rel(root, path)
					pkgs = append(pkgs, pkgInfo{
						dir:        path,
						importPath: module + "/" + filepath.ToSlash(rel),
					})
					return nil
				}
			}
			return nil
		})
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].importPath < pkgs[j].importPath })
	return pkgs
}

// genPackageDoc парсит пакет, строит go/doc и пишет markdown-файл.
func genPackageDoc(p pkgInfo, outDir string) (string, error) {
	fset := token.NewFileSet()
	astPkgs, err := parser.ParseDir(fset, p.dir, func(fi os.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, parser.ParseComments)
	if err != nil {
		return "", err
	}

	var astPkg *ast.Package
	for name, pkg := range astPkgs {
		if !strings.HasSuffix(name, "_test") {
			astPkg = pkg
			break
		}
	}
	if astPkg == nil {
		return "", fmt.Errorf("no package found in %s", p.dir)
	}

	dp := doc.New(astPkg, p.importPath, doc.AllDecls)

	var buf bytes.Buffer
	renderPackage(&buf, fset, dp, p.importPath)

	slug := strings.ReplaceAll(strings.TrimPrefix(p.importPath, module+"/"), "/", "_")
	outPath := filepath.Join(outDir, slug+".md")
	return outPath, os.WriteFile(outPath, buf.Bytes(), 0o644)
}

// renderPackage пишет markdown для одного пакета.
func renderPackage(buf *bytes.Buffer, fset *token.FileSet, dp *doc.Package, importPath string) {
	fmt.Fprintf(buf, "# `%s`\n\n", importPath)

	if dp.Doc != "" {
		fmt.Fprintf(buf, "%s\n\n", strings.TrimSpace(dp.Doc))
	}

	if len(dp.Consts) > 0 {
		fmt.Fprintf(buf, "## Константы\n\n")
		for _, v := range dp.Consts {
			renderValue(buf, fset, v)
		}
	}

	if len(dp.Vars) > 0 {
		fmt.Fprintf(buf, "## Переменные\n\n")
		for _, v := range dp.Vars {
			renderValue(buf, fset, v)
		}
	}

	if len(dp.Types) > 0 {
		fmt.Fprintf(buf, "## Типы\n\n")
		for _, t := range dp.Types {
			renderType(buf, fset, t)
		}
	}

	if len(dp.Funcs) > 0 {
		fmt.Fprintf(buf, "## Функции пакета\n\n")
		for _, f := range dp.Funcs {
			renderFunc(buf, fset, f, 3)
		}
	}
}

// renderType пишет markdown для типа (декларация + конструкторы + методы).
func renderType(buf *bytes.Buffer, fset *token.FileSet, t *doc.Type) {
	fmt.Fprintf(buf, "### `%s`\n\n", t.Name)
	if t.Doc != "" {
		fmt.Fprintf(buf, "%s\n\n", strings.TrimSpace(t.Doc))
	}
	var decl bytes.Buffer
	_ = format.Node(&decl, fset, t.Decl)
	fmt.Fprintf(buf, "```go\n%s\n```\n\n", decl.String())

	for _, f := range t.Funcs {
		renderFunc(buf, fset, f, 4)
	}
	for _, m := range t.Methods {
		renderFunc(buf, fset, m, 4)
	}
}

// renderFunc пишет markdown для одной функции или метода.
func renderFunc(buf *bytes.Buffer, fset *token.FileSet, f *doc.Func, level int) {
	prefix := strings.Repeat("#", level)
	fmt.Fprintf(buf, "%s `%s`\n\n", prefix, f.Name)
	if f.Doc != "" {
		fmt.Fprintf(buf, "%s\n\n", strings.TrimSpace(f.Doc))
	}
	var decl bytes.Buffer
	_ = format.Node(&decl, fset, f.Decl)
	fmt.Fprintf(buf, "```go\n%s\n```\n\n", decl.String())
}

// renderValue пишет markdown для группы констант или переменных.
func renderValue(buf *bytes.Buffer, fset *token.FileSet, v *doc.Value) {
	if v.Doc != "" {
		fmt.Fprintf(buf, "%s\n\n", strings.TrimSpace(v.Doc))
	}
	var decl bytes.Buffer
	_ = format.Node(&decl, fset, v.Decl)
	fmt.Fprintf(buf, "```go\n%s\n```\n\n", decl.String())
}
