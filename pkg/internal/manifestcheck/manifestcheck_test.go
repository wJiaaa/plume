// manifestcheck_test.go 验证纯函数清单校验器对 v2.2 引擎能力、原生工具白名单、SearchHints 越界拦截与 Schema 约束。
package manifestcheck

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCheckEngineV22Rules(t *testing.T) {
	seen := map[string]struct{}{}
	allTools := []string{"fs", "shell", "search", "monitor", "subagents", "web", "interaction", "schedule"}
	if err := CheckEngine("codex", "Codex", "External CLI", "terminal", "own_models", "step", allTools, seen); err != nil {
		t.Fatalf("expected valid full v2.2 engine decl, got %v", err)
	}
	if err := CheckEngine("agy", "AGY", "", "", "host_models", "readonly_only", []string{"fs", "web"}, seen); err != nil {
		t.Fatalf("expected valid host_models engine decl, got %v", err)
	}
	if err := CheckEngine("turn-only", "Turn Only", "", "", "", "turn_only", nil, seen); err != nil {
		t.Fatalf("expected valid default modelMode with turn_only, got %v", err)
	}

	cases := []struct {
		name        string
		id          string
		icon        string
		modelMode   string
		granularity string
		nativeTools []string
	}{
		{"duplicate_id", "codex", "", "", "", nil},
		{"bad_model_mode", "e1", "", "hybrid_models", "", nil},
		{"bad_granularity", "e2", "", "own_models", "auto", nil},
		{"bad_icon_ctrl", "e3", "bad\nicon", "", "", nil},
		{"bad_icon_len", "e4", strings.Repeat("a", 65), "", "", nil},
		{"unknown_native_tool", "e5", "", "", "", []string{"fs", "database"}},
		{"duplicate_native_tool", "e6", "", "", "", []string{"fs", "fs"}},
		{"too_many_native_tools", "e7", "", "", "", append(append([]string(nil), allTools...), "fs")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckEngine(tc.id, "Name", "", tc.icon, tc.modelMode, tc.granularity, tc.nativeTools, seen); err == nil {
				t.Fatalf("expected CheckEngine error for %s", tc.name)
			}
		})
	}
}

func TestValidateSearchHintAndGlobGuards(t *testing.T) {
	valid := []struct {
		root, subpath, glob, osName string
	}{
		{"HOME", ".local/bin", "", ""},
		{"HOME", ".nvm/versions/node", "v*/bin", "darwin"},
		{"PATH", "", "", ""},
		{"APPLICATIONS", "MyApp.app/Contents/Resources/app/bin", "", "darwin"},
		{"LOCALAPPDATA", "Programs/Vendor/Tool/bin", "", "windows"},
		{"LOCALAPPDATA", "Packages", "Vendor.Tool_*/LocalCache/Local/Vendor/Tool/bin", "windows"},
		{"PROGRAMFILES", "Vendor/Tool/bin", "", "windows"},
		{"OPT", "homebrew/bin", "", "darwin"},
		{"USR_LOCAL", "bin", "", "linux"},
	}
	for i, tc := range valid {
		if err := ValidateSearchHint(tc.root, tc.subpath, tc.glob, tc.osName); err != nil {
			t.Fatalf("valid case #%d (%+v) rejected: %v", i, tc, err)
		}
	}

	invalid := []struct {
		name                        string
		root, subpath, glob, osName string
	}{
		{"unknown_root", "ROOT", "bin", "", ""},
		{"lowercase_root", "home", ".local/bin", "", ""},
		{"non_path_missing_rel", "HOME", "", "", ""},
		{"bad_os", "HOME", ".local/bin", "", "freebsd"},
		{"subpath_dotdot", "HOME", "../etc", "", ""},
		{"subpath_inner_dotdot", "HOME", "a/../b", "", ""},
		{"subpath_abs", "HOME", "/usr/bin", "", ""},
		{"subpath_backslash", "LOCALAPPDATA", `Programs\Tool`, "", "windows"},
		{"subpath_colon", "LOCALAPPDATA", "C:/Tools", "", "windows"},
		{"subpath_nul", "HOME", "bin\x00evil", "", ""},
		{"subpath_ctrl", "HOME", "bin\nline", "", ""},
		{"subpath_wildcard", "HOME", "v*/bin", "", ""},
		{"glob_dotdot", "HOME", "", "../v*/bin", ""},
		{"glob_double_dot_inside", "HOME", "", "v..*/bin", ""},
		{"glob_abs", "HOME", "", "/opt/*/bin", ""},
		{"glob_doublestar", "HOME", "", "**/bin", ""},
		{"glob_too_many_wild_segs", "HOME", "", "a*/b*/c*", ""},
		{"glob_nul", "HOME", "", "v*\x00/bin", ""},
		{"glob_ctrl", "HOME", "", "v*\r/bin", ""},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateSearchHint(tc.root, tc.subpath, tc.glob, tc.osName); err == nil {
				t.Fatalf("expected invalid searchHint %s to be rejected", tc.name)
			}
		})
	}
}

func TestValidateHeaderAndJSONSchema(t *testing.T) {
	if err := ValidateHeader(2, "com.example.demo", "1.0.0", "Demo", "Desc", 2, 0, 2); err != nil {
		t.Fatalf("valid header failed: %v", err)
	}
	if err := ValidateHeader(2, "plume.reserved", "1.0.0", "Demo", "", 2, 0, 2); err == nil {
		t.Fatal("reserved plume.* namespace must fail")
	}
	if err := ValidateJSONSchema(json.RawMessage(`{"type":"object","properties":{"x":{"type":"string"}}}`)); err != nil {
		t.Fatalf("valid json schema failed: %v", err)
	}
	if err := ValidateJSONSchema(json.RawMessage(`{"type":"bogus"}`)); err == nil {
		t.Fatal("invalid json schema type must fail")
	}
}
