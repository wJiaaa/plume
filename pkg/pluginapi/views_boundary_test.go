// views_boundary_test.go 冻结 pkg/pluginapi 存量单插件设备契约文件集合与导出类型上限（只降不升）。
package pluginapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestViewsDeviceSinglePluginContractFrozen(t *testing.T) {
	allGo, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	var prodFiles []string
	var deviceFiles []string
	for _, f := range allGo {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		prodFiles = append(prodFiles, f)
		if strings.HasPrefix(f, "views_device") {
			deviceFiles = append(deviceFiles, f)
		}
	}
	// 迁出 SSH 与画廊单插件视图契约后，pkg/pluginapi 生产文件数保持冻结至最多 17，单插件 views_device*.go 缩减至 2 个（只降不升）。
	if len(prodFiles) > 17 {
		t.Fatalf("pkg/pluginapi prod file count grew to %d (frozen <= 17): %v", len(prodFiles), prodFiles)
	}

	allowedDeviceFiles := []string{
		"views_device_browser.go",
		"views_device_web.go",
	}
	for _, f := range deviceFiles {
		if !slices.Contains(allowedDeviceFiles, f) {
			t.Fatalf("unexpected new single-plugin device contract file %q in pkg/pluginapi; single-plugin RPC DTOs must stay private", f)
		}
	}

	// 冻结存量单插件设备文件导出类型数上限（只降不升）：Browser / Web 各文件只允许精简，不允许继续塞入单插件私有类型。
	maxExportedTypes := map[string]int{
		"views_device_browser.go": 25,
		"views_device_web.go":     27,
	}
	fset := token.NewFileSet()
	for file, ceiling := range maxExportedTypes {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		exported := 0
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name.IsExported() {
					exported++
				}
			}
		}
		if exported > ceiling {
			t.Fatalf("%s exported type count %d exceeded frozen ceiling %d (do not add single-plugin DTOs to pkg/pluginapi)", file, exported, ceiling)
		}
	}
}
