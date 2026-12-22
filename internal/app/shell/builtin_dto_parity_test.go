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
	"sort"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	builtinusage "plume/internal/plugin/builtin/ops/usage"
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
		"Filter":               "UsageFilter",
		"filterPayload":        "UsageFilter",
		"KPIStats":             "UsageKPIStats",
		"kpiStats":             "UsageKPIStats",
		"StackedBucket":        "UsageStackedBucket",
		"stackedBucket":        "UsageStackedBucket",
		"StackedChart":         "UsageStackedChart",
		"stackedChart":         "UsageStackedChart",
		"PartSlice":            "UsagePartSlice",
		"partSlice":            "UsagePartSlice",
		"TokenBreakdown":       "UsageTokenBreakdown",
		"tokenBreakdown":       "UsageTokenBreakdown",
		"TimingBreakdown":      "UsageTimingBreakdown",
		"timingBreakdown":      "UsageTimingBreakdown",
		"CacheMissCauseStat":   "UsageCacheMissCauseStat",
		"cacheMissCauseStat":   "UsageCacheMissCauseStat",
		"CacheMissSummary":     "UsageCacheMissSummary",
		"cacheMissSummary":     "UsageCacheMissSummary",
		"HeatmapCell":          "UsageHeatmapCell",
		"heatmapCell":          "UsageHeatmapCell",
		"HeatmapMonthLabel":    "UsageHeatmapMonthLabel",
		"heatmapMonthLabel":    "UsageHeatmapMonthLabel",
		"Heatmap":              "UsageHeatmap",
		"heatmapData":          "UsageHeatmap",
		"Report":               "UsageReport",
		"usageReport":          "UsageReport",
		"browserBookmark":      "BrowserBookmark",
		"sshUIPrefsRequest":    "SSHUIPrefsRequest",
		"sshUIPrefsResponse":   "SSHUIPrefsResponse",
		"queryRPCRequest":      "UsageQueryRPCRequest",
		"queryRPCResponse":     "UsageQueryRPCResponse",
		"exportCSVRPCRequest":  "UsageExportCSVRPCRequest",
		"exportCSVRPCResponse": "UsageExportCSVRPCResponse",
	}

	const (
		usageBuiltin   = "internal/plugin/builtin/ops/usage"
		usageView      = "internal/app/pluginviews/ops/usage"
		browserBuiltin = "internal/plugin/builtin/web/browser"
		browserView    = "internal/app/pluginviews/web/browser"
		sshBuiltin     = "internal/plugin/builtin/ops/ssh"
		sshView        = "internal/app/pluginviews/ops/ssh"
	)
	exactPair := func(name, bDir, bType, vDir, vType string) dtoMirrorPair {
		return dtoMirrorPair{name: name, builtinDir: bDir, builtinType: bType, viewDir: vDir, viewType: vType}
	}
	subsetPair := func(name, bDir, bType, vDir, vType string) dtoMirrorPair {
		return dtoMirrorPair{name: name, builtinDir: bDir, builtinType: bType, viewDir: vDir, viewType: vType, viewIsSubset: true}
	}

	pairs := []dtoMirrorPair{
		// plume.usage 全量查询与导出镜像 DTO
		exactPair("usage/Filter", usageBuiltin, "Filter", usageView, "filterPayload"),
		exactPair("usage/KPIStats", usageBuiltin, "KPIStats", usageView, "kpiStats"),
		exactPair("usage/StackedBucket", usageBuiltin, "StackedBucket", usageView, "stackedBucket"),
		exactPair("usage/StackedChart", usageBuiltin, "StackedChart", usageView, "stackedChart"),
		exactPair("usage/PartSlice", usageBuiltin, "PartSlice", usageView, "partSlice"),
		exactPair("usage/TokenBreakdown", usageBuiltin, "TokenBreakdown", usageView, "tokenBreakdown"),
		exactPair("usage/TimingBreakdown", usageBuiltin, "TimingBreakdown", usageView, "timingBreakdown"),
		exactPair("usage/CacheMissCauseStat", usageBuiltin, "CacheMissCauseStat", usageView, "cacheMissCauseStat"),
		exactPair("usage/CacheMissSummary", usageBuiltin, "CacheMissSummary", usageView, "cacheMissSummary"),
		exactPair("usage/HeatmapCell", usageBuiltin, "HeatmapCell", usageView, "heatmapCell"),
		exactPair("usage/HeatmapMonthLabel", usageBuiltin, "HeatmapMonthLabel", usageView, "heatmapMonthLabel"),
		exactPair("usage/Heatmap", usageBuiltin, "Heatmap", usageView, "heatmapData"),
		exactPair("usage/Report", usageBuiltin, "Report", usageView, "usageReport"),
		subsetPair("usage/queryRPCRequest", usageBuiltin, "queryRPCRequest", usageView, "queryRPCRequest"),
		exactPair("usage/queryRPCResponse", usageBuiltin, "queryRPCResponse", usageView, "queryRPCResponse"),
		subsetPair("usage/exportCSVRPCRequest", usageBuiltin, "exportCSVRPCRequest", usageView, "exportCSVRPCRequest"),
		exactPair("usage/exportCSVRPCResponse", usageBuiltin, "exportCSVRPCResponse", usageView, "exportCSVRPCResponse"),

		// plume.browser 私有书签与链接打开响应镜像 DTO
		exactPair("browser/bookmark", browserBuiltin, "browserBookmark", browserView, "browserBookmark"),
		subsetPair("browser/linkOpenResult", browserBuiltin, "linkOpenRPCResult", browserView, "settingsLinkOpenResult"),

		// plume.ssh 私有 UI 偏好同步镜像 DTO
		exactPair("ssh/uiPrefsRequest", sshBuiltin, "sshUIPrefsRequest", sshView, "sshUIPrefsRequest"),
		exactPair("ssh/uiPrefsResponse", sshBuiltin, "sshUIPrefsResponse", sshView, "sshUIPrefsResponse"),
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
	root := repoRootForDTOParity(t)

	// 1. 验证 builtin/ops/usage.Report 真实 JSON 序列化键集合与 pluginviews/ops/usage.usageReport AST 定义完全对齐。
	sampleReport := builtinusage.Report{
		Filter: builtinusage.Filter{
			Range:       builtinusage.Range7D,
			CustomStart: "2026-12-01",
			CustomEnd:   "2026-12-07",
			Provider:    "openai",
			Query:       "gpt",
			Metric:      builtinusage.MetricTokens,
			GroupBy:     builtinusage.GroupModel,
		},
		RangeStartMs:  1700000000000,
		RangeEndMs:    1700604800000,
		RangeValid:    true,
		Providers:     []string{"openai"},
		FilteredCount: 3,
		KPI: builtinusage.KPIStats{
			TotalTokens: 1200, InputTokens: 800, OutputTokens: 300, CacheWriteTokens: 100, CacheReadTokens: 400,
			RequestCount: 3, AvgTokensPerReq: 400, AvgCostPerReq: 0.02, TotalCost: 0.06,
			HasUnpriced: false, UnpricedCount: 0, CacheHitRate: 0.3, CacheHitValid: true,
			OutputSpeedTPS: 45.5, AvgFirstTokenMS: 320, SpeedSamples: 3, FirstTokenCount: 3,
		},
		Stacked: builtinusage.StackedChart{
			Hourly: false, Metric: builtinusage.MetricTokens, GroupBy: builtinusage.GroupModel,
			Series: []string{"gpt-5"}, Totals: map[string]float64{"gpt-5": 1200}, Shares: map[string]float64{"gpt-5": 1},
			Buckets: []builtinusage.StackedBucket{{
				Key: "2026-12-01", Label: "12-01", StartMs: 1700000000000, EndMs: 1700086400000,
				Values: map[string]float64{"gpt-5": 1200}, Total: 1200, Requests: 3, Tokens: 1200, Cost: 0.06, SpeedTPS: 45.5,
			}},
		},
		TokenParts: builtinusage.TokenBreakdown{
			Slices: []builtinusage.PartSlice{{Key: "user", Value: 800, Share: 0.8}},
		},
		Timing: builtinusage.TimingBreakdown{
			Slices: []builtinusage.PartSlice{{Key: "reply", Value: 1000, Share: 1}},
		},
		CacheMiss: builtinusage.CacheMissSummary{
			Threshold: 1024,
			ByCause:   []builtinusage.CacheMissCauseStat{{Cause: builtinusage.MissCausePrompt, Count: 1, MissTokens: 2048}},
		},
		Heatmap: builtinusage.Heatmap{
			Weeks:       53,
			Cells:       []builtinusage.HeatmapCell{{Date: "2026-12-01", Week: 0, Weekday: 1, Tokens: 1200, Level: 2}},
			MonthLabels: []builtinusage.HeatmapMonthLabel{{Week: 0, Month: 12}},
			MaxTokens:   1200,
			ActiveDays:  1,
		},
	}

	raw, err := json.Marshal(sampleReport)
	if err != nil {
		t.Fatalf("marshal builtin usage.Report: %v", err)
	}
	var topObj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &topObj); err != nil {
		t.Fatalf("unmarshal usage.Report top keys: %v", err)
	}
	viewPkg := parsePackageDTOs(t, filepath.Join(root, "internal/app/pluginviews/ops/usage"), nil)
	wantReportKeys := sortedKeys(viewPkg.structs["usageReport"])
	gotReportKeys := sortedRawKeys(topObj)
	if !reflect.DeepEqual(wantReportKeys, gotReportKeys) {
		t.Fatalf("usage.Report marshaled JSON keys drift:\nwant(view): %v\ngot(builtin): %v", wantReportKeys, gotReportKeys)
	}

	// 2. 验证共享 pkg/pluginapi Browser / SSH 核心视图快照的严格 JSON 往返与 Validate 护栏。
	browserResp := pluginapi.WebSurfaceStateResponse{
		Mode: "browser",
		Tabs: []pluginapi.BrowserTabView{{
			ID: "tab-1", URL: "https://example.com", Title: "Example", Loading: false,
		}},
		ActiveID: "tab-1",
	}
	assertStrictPluginAPIRoundTrip(t, "WebSurfaceStateResponse", browserResp)

	sshResp := pluginapi.TerminalSessionStateResponse{
		Hosts: []pluginapi.SSHHostView{{
			ID: "h-1", Name: "prod-1", Address: "10.0.0.1", Port: 22, User: "ops", AuthType: "key",
		}},
		Sessions: []pluginapi.SSHConnectionRef{{
			ConnectionID: "conn-1", HostID: "h-1", HostName: "prod-1", User: "ops", Addr: "10.0.0.1:22", Connected: true,
		}},
		TotalHosts:         1,
		ActiveConnectionID: "conn-1",
	}
	assertStrictPluginAPIRoundTrip(t, "TerminalSessionStateResponse", sshResp)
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

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedRawKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
