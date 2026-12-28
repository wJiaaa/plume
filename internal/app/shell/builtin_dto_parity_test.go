// builtin_dto_parity_test.go 通过纯标准库 AST 对比与真实 JSON 往返测试，
// 守门 internal/plugin/builtin/* 与 internal/app/pluginviews/* 间因分层隔离复制的镜像线协议 DTO，防止静默字段漂移。
package shell

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type dtoMirrorPair struct {
	name         string
	builtinDir   string
	builtinType  string
	viewDir      string
	viewType     string
	viewIsSubset bool
}

type dtoParsedPkg struct {
	structs map[string]map[string]string
	aliases map[string]string
}

func repoRootForDTOParity(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("expected go.mod at repo root %s: %v", root, err)
	}
	return root
}

func parsePackageDTOs(t *testing.T, dir string, structCanon map[string]string) dtoParsedPkg {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	fset := token.NewFileSet()
	files := make([]*ast.File, 0, len(entries))
	aliases := make(map[string]string)
	rawStructs := make(map[string]*ast.StructType)

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		files = append(files, f)
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				switch typ := ts.Type.(type) {
				case *ast.StructType:
					rawStructs[ts.Name.Name] = typ
				case *ast.Ident:
					aliases[ts.Name.Name] = typ.Name
				}
			}
		}
	}
	if len(files) == 0 {
		t.Fatalf("no production .go files found in %s", dir)
	}

	out := dtoParsedPkg{
		structs: make(map[string]map[string]string, len(rawStructs)),
		aliases: aliases,
	}
	for name, st := range rawStructs {
		fields := make(map[string]string)
		for _, field := range st.Fields.List {
			if len(field.Names) == 0 || field.Tag == nil {
				continue
			}
			rawTag := strings.Trim(field.Tag.Value, "`")
			jsonTag := reflect.StructTag(rawTag).Get("json")
			if jsonTag == "" || jsonTag == "-" {
				continue
			}
			jsonKey := strings.Split(jsonTag, ",")[0]
			if jsonKey == "" || jsonKey == "-" {
				continue
			}
			normType := normalizeDTOExpr(field.Type, aliases, structCanon)
			fields[jsonKey] = normType
		}
		out.structs[name] = fields
	}
	return out
}

func normalizeDTOExpr(expr ast.Expr, aliases map[string]string, structCanon map[string]string) string {
	switch e := expr.(type) {
	case *ast.Ident:
		name := e.Name
		for seen := 0; seen < 8; seen++ {
			next, ok := aliases[name]
			if !ok {
				break
			}
			name = next
		}
		if canon, ok := structCanon[name]; ok {
			return "struct:" + canon
		}
		return name
	case *ast.SelectorExpr:
		if pkgIdent, ok := e.X.(*ast.Ident); ok {
			return pkgIdent.Name + "." + e.Sel.Name
		}
		return e.Sel.Name
	case *ast.StarExpr:
		inner := normalizeDTOExpr(e.X, aliases, structCanon)
		// 线协议层 JSON 对象解包至 struct 或 *struct 具有相同键语义；标量/容器指针仍严格区分。
		if strings.HasPrefix(inner, "struct:") {
			return inner
		}
		return "*" + inner
	case *ast.ArrayType:
		return "[]" + normalizeDTOExpr(e.Elt, aliases, structCanon)
	case *ast.MapType:
		return "map[" + normalizeDTOExpr(e.Key, aliases, structCanon) + "]" + normalizeDTOExpr(e.Value, aliases, structCanon)
	default:
		return "unknown"
	}
}

func TestBuiltinDTOParityAST(t *testing.T) {
	root := repoRootForDTOParity(t)

	// 将镜像对的同义结构体名归并至统一规范名，使嵌套字段（如 Report <-> usageReport）按语义等价比对。
	structCanon := map[string]string{
		"browserBookmark": "BrowserBookmark",
	}

	const (
		browserBuiltin = "internal/plugin/builtin/web/browser"
		browserView    = "internal/app/pluginviews/web/browser"
	)
	exactPair := func(name, bDir, bType, vDir, vType string) dtoMirrorPair {
		return dtoMirrorPair{name: name, builtinDir: bDir, builtinType: bType, viewDir: vDir, viewType: vType}
	}
	subsetPair := func(name, bDir, bType, vDir, vType string) dtoMirrorPair {
		return dtoMirrorPair{name: name, builtinDir: bDir, builtinType: bType, viewDir: vDir, viewType: vType, viewIsSubset: true}
	}

	pairs := []dtoMirrorPair{
		// plume.browser 私有书签与链接打开响应镜像 DTO
		exactPair("browser/bookmark", browserBuiltin, "browserBookmark", browserView, "browserBookmark"),
		subsetPair("browser/linkOpenResult", browserBuiltin, "linkOpenRPCResult", browserView, "settingsLinkOpenResult"),
	}

	pkgCache := make(map[string]dtoParsedPkg)
	loadPkg := func(relDir string) dtoParsedPkg {
		if parsed, ok := pkgCache[relDir]; ok {
			return parsed
		}
		parsed := parsePackageDTOs(t, filepath.Join(root, relDir), structCanon)
		pkgCache[relDir] = parsed
		return parsed
	}

	for _, pair := range pairs {
		t.Run(pair.name, func(t *testing.T) {
			bPkg := loadPkg(pair.builtinDir)
			vPkg := loadPkg(pair.viewDir)

			bFields, ok := bPkg.structs[pair.builtinType]
			if !ok {
				t.Fatalf("builtin struct %s.%s not found", pair.builtinDir, pair.builtinType)
			}
			vFields, ok := vPkg.structs[pair.viewType]
			if !ok {
				t.Fatalf("view struct %s.%s not found", pair.viewDir, pair.viewType)
			}
			if len(bFields) == 0 || len(vFields) == 0 {
				t.Fatalf("empty json field map for %s (builtin=%d view=%d)", pair.name, len(bFields), len(vFields))
			}

			for key, vTyp := range vFields {
				bTyp, exists := bFields[key]
				if !exists {
					t.Errorf("view %s.%s declares json field %q (%s) missing from builtin %s.%s",
						pair.viewDir, pair.viewType, key, vTyp, pair.builtinDir, pair.builtinType)
					continue
				}
				if bTyp != vTyp {
					t.Errorf("json field %q type drift: builtin %s.%s=%q vs view %s.%s=%q",
						key, pair.builtinType, key, bTyp, pair.viewType, key, vTyp)
				}
			}
			if !pair.viewIsSubset {
				for key, bTyp := range bFields {
					if _, exists := vFields[key]; !exists {
						t.Errorf("builtin %s.%s declares json field %q (%s) missing from view %s.%s",
							pair.builtinDir, pair.builtinType, key, bTyp, pair.viewDir, pair.viewType)
					}
				}
			}
		})
	}
}

func TestBuiltinDTOParityJSONRoundTrip(t *testing.T) {
	// 验证共享 pkg/pluginapi Browser 核心视图快照的严格 JSON 往返与 Validate 护栏。
	browserResp := pluginapi.WebSurfaceStateResponse{
		Mode: "browser",
		Tabs: []pluginapi.BrowserTabView{{
			ID: "tab-1", URL: "https://example.com", Title: "Example", Loading: false,
		}},
		ActiveID: "tab-1",
	}
	assertStrictPluginAPIRoundTrip(t, "WebSurfaceStateResponse", browserResp)
}

func assertStrictPluginAPIRoundTrip[T interface{ Validate() error }](t *testing.T, label string, in T) {
	t.Helper()
	if err := in.Validate(); err != nil {
		t.Fatalf("%s input invalid: %v", label, err)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("%s marshal: %v", label, err)
	}
	var out T
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("%s strict decode failed: %v", label, err)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("%s round-trip Validate failed: %v", label, err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("%s round-trip mismatch:\nin=%+v\nout=%+v", label, in, out)
	}
}
