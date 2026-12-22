// views_boundary_test.go 以纯标准库 AST 守门确保 web/browser 视图契约零引用 SSH 文件符号，
// 并冻结 pkg/pluginapi 存量单插件设备契约文件集合与导出类型上限（只降不升）。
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

func TestViewsDeviceWebAndBrowserZeroSSHDependency(t *testing.T) {
	fset := token.NewFileSet()
	sshFiles := []string{"views_device_ssh.go", "views_device_ssh_validate.go"}
	sshDecls := make(map[string]string)
	for _, name := range sshFiles {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name != nil && d.Name.Name != "_" {
					sshDecls[d.Name.Name] = name
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						sshDecls[s.Name.Name] = name
					case *ast.ValueSpec:
						for _, id := range s.Names {
							if id.Name != "_" {
								sshDecls[id.Name] = name
							}
						}
					}
				}
			}
		}
	}
	if len(sshDecls) == 0 {
		t.Fatal("expected SSH declarations collected from views_device_ssh*.go")
	}

	nonSSHFiles := []string{"views_device.go", "views_device_browser.go", "views_device_web.go"}
	for _, name := range nonSSHFiles {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			// 跳过结构体字段名与选择器右侧属性名，仅核查包级标识符引用。
			switch node := n.(type) {
			case *ast.SelectorExpr:
				ast.Inspect(node.X, func(inner ast.Node) bool {
					if id, ok := inner.(*ast.Ident); ok {
						if src, bad := sshDecls[id.Name]; bad {
							pos := fset.Position(id.Pos())
							t.Errorf("%s:%d must not reference SSH symbol %q declared in %s", name, pos.Line, id.Name, src)
						}
					}
					return true
				})
				return false
			case *ast.Field:
				if node.Type != nil {
					ast.Inspect(node.Type, func(inner ast.Node) bool {
						if id, ok := inner.(*ast.Ident); ok {
							if src, bad := sshDecls[id.Name]; bad {
								pos := fset.Position(id.Pos())
								t.Errorf("%s:%d field type must not reference SSH symbol %q declared in %s", name, pos.Line, id.Name, src)
							}
						}
						return true
					})
				}
				return false
			case *ast.KeyValueExpr:
				if node.Value != nil {
					ast.Inspect(node.Value, func(inner ast.Node) bool {
						if id, ok := inner.(*ast.Ident); ok {
							if src, bad := sshDecls[id.Name]; bad {
								pos := fset.Position(id.Pos())
								t.Errorf("%s:%d value must not reference SSH symbol %q declared in %s", name, pos.Line, id.Name, src)
							}
						}
						return true
					})
				}
				return false
			case *ast.Ident:
				if src, bad := sshDecls[node.Name]; bad {
					pos := fset.Position(node.Pos())
					t.Errorf("%s:%d must not reference SSH symbol %q declared in %s", name, pos.Line, node.Name, src)
				}
			}
			return true
		})
	}
}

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
	// 压松后的 pkg/pluginapi 生产文件不得再回潮至 20/20 贴顶（最多 19，除非未来清理进一步降低）。
	if len(prodFiles) > 19 {
		t.Fatalf("pkg/pluginapi prod file count grew to %d (frozen <= 19): %v", len(prodFiles), prodFiles)
	}

	allowedDeviceFiles := []string{
		"views_device.go",
		"views_device_browser.go",
		"views_device_ssh.go",
		"views_device_ssh_validate.go",
		"views_device_web.go",
	}
	for _, f := range deviceFiles {
		if !slices.Contains(allowedDeviceFiles, f) {
			t.Fatalf("unexpected new single-plugin device contract file %q in pkg/pluginapi; single-plugin RPC DTOs must stay private", f)
		}
	}

	// 冻结存量单插件设备文件导出类型数上限（只降不升）：SSH / Browser / Web 各文件只允许精简，不允许继续塞入单插件私有类型。
	maxExportedTypes := map[string]int{
		"views_device_ssh.go":     43,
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
