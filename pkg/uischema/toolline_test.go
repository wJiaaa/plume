package uischema

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToolLineRuleValidateAndResolveVerb(t *testing.T) {
	rule := ToolLineRule{
		Tool:    "com.example.jira:issue_get",
		Aliases: []string{"jira_get", "get_issue"},
		Verb:    "Read issue",
		VerbByLang: map[string]string{
			"zh":      "查看工单",
			"zh-Hans": "读取工单",
			"en":      "Read issue",
		},
		TargetExpr: "args.key",
		PathExpr:   "details.file",
		DetailExpr: "details.summary",
		ExpandFields: []ToolLineField{
			{Label: "状态", Expr: "details.status", Kind: ToolLineFieldBadge},
			{Label: "评论数", Expr: "details.metrics.count", Kind: ToolLineFieldCount},
			{Label: "首个标签", Expr: "details.tags.0"},
		},
	}
	if err := rule.Validate(); err != nil {
		t.Fatalf("expected valid ToolLineRule, got: %v", err)
	}
	if rule.ExpandFields[2].EffectiveKind() != ToolLineFieldText {
		t.Fatalf("expected default expand field kind text, got %q", rule.ExpandFields[2].EffectiveKind())
	}
	if got := rule.ResolveVerb("zh-Hans"); got != "读取工单" {
		t.Fatalf("exact lang mismatch: got %q", got)
	}
	if got := rule.ResolveVerb("zh-TW"); got != "查看工单" {
		t.Fatalf("prefix lang fallback mismatch: got %q", got)
	}
	if got := rule.ResolveVerb("ja"); got != "Read issue" {
		t.Fatalf("default verb fallback mismatch: got %q", got)
	}

	badRules := []struct {
		name string
		rule ToolLineRule
	}{
		{"empty_tool", ToolLineRule{Tool: "", Verb: "Run"}},
		{"bad_tool_name", ToolLineRule{Tool: "bad tool!", Verb: "Run"}},
		{"duplicate_alias_self", ToolLineRule{Tool: "run", Aliases: []string{"run"}, Verb: "Run"}},
		{"duplicate_aliases", ToolLineRule{Tool: "run", Aliases: []string{"a", "a"}, Verb: "Run"}},
		{"empty_verb", ToolLineRule{Tool: "run", Verb: ""}},
		{"bad_lang_tag", ToolLineRule{Tool: "run", Verb: "Run", VerbByLang: map[string]string{"ZH_CN": "跑"}}},
		{"bad_target_expr", ToolLineRule{Tool: "run", Verb: "Run", TargetExpr: "env.SECRET"}},
		{"bad_expand_kind", ToolLineRule{Tool: "run", Verb: "Run", ExpandFields: []ToolLineField{{Label: "X", Expr: "args.x", Kind: "html"}}}},
	}
	for _, tc := range badRules {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.rule.Validate(); err == nil {
				t.Fatalf("expected ToolLineRule %s to fail", tc.name)
			}
		})
	}
}

func TestValidateExprSecurityBoundaries(t *testing.T) {
	validExprs := []string{
		"args.path",
		"args.query",
		"details.file",
		"details.count",
		"details.items.0.name",
		"args.a.b.c.d.e", // 恰好 6 段（含根段）
	}
	for _, expr := range validExprs {
		if err := ValidateExpr(expr); err != nil {
			t.Fatalf("expected expr %q to be valid, got: %v", expr, err)
		}
	}

	invalidExprs := []struct {
		name string
		expr string
	}{
		{"empty", ""},
		{"root_only", "args"},
		{"invalid_root", "env.PATH"},
		{"depth_7", "args.a.b.c.d.e.f"},
		{"double_dot", "args..path"},
		{"trailing_dot", "args.path."},
		{"leading_dot", ".args.path"},
		{"proto_pollution", "args.__proto__.polluted"},
		{"constructor", "details.constructor.name"},
		{"prototype", "details.prototype.x"},
		{"script_call", "args.path()"},
		{"bracket_index", "args['path']"},
		{"template_inject", "${args.path}"},
		{"semicolon_inject", "args.path;alert(1)"},
		{"space_inject", "args.path + details.file"},
		{"leading_zero_index", "details.items.01.name"},
		{"too_long", "args." + strings.Repeat("a", MaxToolLineExprLen)},
	}
	for _, tc := range invalidExprs {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateExpr(tc.expr); err == nil {
				t.Fatalf("expected ValidateExpr(%q) [%s] to fail", tc.expr, tc.name)
			}
		})
	}
}

func TestResolveExprZeroIPC(t *testing.T) {
	args := map[string]any{
		"path":  "pkg/uischema/toolline.go",
		"query": "ResolveExpr",
		"empty": "",
		"nested": map[string]any{
			"deep": map[string]any{
				"flag": true,
			},
		},
		"tags": []string{"v2", "zero-ipc"},
	}
	details := map[string]any{
		"file":    "README.md",
		"count":   float64(42),
		"ratio":   float64(0.75),
		"intVal":  7,
		"numText": json.Number("128"),
		"items": []any{
			map[string]any{"name": "first"},
			map[string]any{"name": "second"},
		},
		"obj": map[string]any{"k": "v"},
	}

	hits := []struct {
		expr string
		want string
	}{
		{"args.path", "pkg/uischema/toolline.go"},
		{"args.query", "ResolveExpr"},
		{"args.nested.deep.flag", "true"},
		{"args.tags.1", "zero-ipc"},
		{"details.file", "README.md"},
		{"details.count", "42"},
		{"details.ratio", "0.75"},
		{"details.intVal", "7"},
		{"details.numText", "128"},
		{"details.items.0.name", "first"},
		{"details.items.1.name", "second"},
	}
	for _, tc := range hits {
		got, ok := ResolveExpr(tc.expr, args, details)
		if !ok || got != tc.want {
			t.Fatalf("ResolveExpr(%q) = (%q, %v), want (%q, true)", tc.expr, got, ok, tc.want)
		}
	}

	misses := []string{
		"args.missing",
		"args.empty",
		"details.items.9.name",
		"details.obj",
		"details.items",
		"env.SECRET",
		"args.a.b.c.d.e.f",
	}
	for _, expr := range misses {
		if got, ok := ResolveExpr(expr, args, details); ok || got != "" {
			t.Fatalf("ResolveExpr(%q) expected miss, got (%q, %v)", expr, got, ok)
		}
	}

	// nil map 场景也应安全未命中。
	if got, ok := ResolveExpr("args.path", nil, nil); ok || got != "" {
		t.Fatalf("ResolveExpr with nil maps expected miss, got (%q, %v)", got, ok)
	}
}
