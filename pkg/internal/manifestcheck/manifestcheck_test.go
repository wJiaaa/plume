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
		{"colliding_underscore_vs_dash", "turn_only", "", "", "", nil},
		{"colliding_double_sep", "turn__only", "", "", "", nil},
		{"colliding_trailing_sep", "codex_", "", "", "", nil},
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

func TestIsValidServiceNameAndCustomSchemeContract(t *testing.T) {
	validServices := []string{
		"a",
		"idx.search",
		"svc-1_v2.alpha",
		"trailing_underscore_",
		"a" + strings.Repeat("b", 63), // 长度恰好 64
	}
	for _, s := range validServices {
		if !IsValidServiceName(s) {
			t.Fatalf("IsValidServiceName(%q) = false, want true", s)
		}
	}

	invalidServices := []struct {
		name string
		val  string
	}{
		{"empty", ""},
		{"len_65", "a" + strings.Repeat("b", 64)},
		{"lead_digit", "1svc"},
		{"lead_dot", ".svc"},
		{"lead_hyphen", "-svc"},
		{"lead_upper", "Svc"},
		{"trail_dot", "svc."},
		{"trail_hyphen", "svc-"},
		{"double_dot", "svc..v1"},
		{"space", "svc name"},
		{"slash", "svc/v1"},
	}
	for _, tc := range invalidServices {
		t.Run("service_"+tc.name, func(t *testing.T) {
			if IsValidServiceName(tc.val) {
				t.Fatalf("IsValidServiceName(%q) = true, want false", tc.val)
			}
		})
	}

	validSchemes := []string{
		"ab", // 长度恰好 2
		"note",
		"my+app-1.v2",
		"httpx",
		"plume-custom",
		"a" + strings.Repeat("b", 31), // 长度恰好 32
	}
	for _, s := range validSchemes {
		if !IsValidCustomScheme(s) {
			t.Fatalf("IsValidCustomScheme(%q) = false, want true", s)
		}
	}

	reservedSchemes := []string{
		"http", "https", "file", "data", "blob", "javascript", "ws", "wss",
		"plume", "plume-plugin-ui", "media", "artifact", "scratch",
	}
	for _, s := range reservedSchemes {
		if IsValidCustomScheme(s) {
			t.Fatalf("reserved scheme %q must be rejected", s)
		}
	}

	invalidSchemes := []struct {
		name string
		val  string
	}{
		{"empty", ""},
		{"len_1", "a"},
		{"len_33", "a" + strings.Repeat("b", 32)},
		{"lead_digit", "1abc"},
		{"uppercase_head", "Http"},
		{"uppercase_body", "myScheme"},
		{"underscore", "my_scheme"},
		{"colon", "my:scheme"},
	}
	for _, tc := range invalidSchemes {
		t.Run("scheme_"+tc.name, func(t *testing.T) {
			if IsValidCustomScheme(tc.val) {
				t.Fatalf("IsValidCustomScheme(%q) = true, want false", tc.val)
			}
		})
	}
}

func TestParsePanelShortcutAndEventCapabilityChecks(t *testing.T) {
	valid := []struct {
		raw   string
		canon string
	}{
		{"Mod+L", "Mod+L"},
		{"Mod+Shift+L", "Mod+Shift+L"},
		{"Mod+Alt+P", "Mod+Alt+P"},
		{"Mod+Shift+Alt+9", "Mod+Shift+Alt+9"},
		{"Ctrl+Backquote", "Ctrl+Backquote"},
		{"Alt+0", "Alt+0"},
		{"Alt+Shift+Z", "Alt+Shift+Z"},
		{"Shift+Mod+K", "Mod+Shift+K"},
	}
	for _, tc := range valid {
		parsed, err := ParsePanelShortcut(tc.raw)
		if err != nil {
			t.Fatalf("ParsePanelShortcut(%q) failed: %v", tc.raw, err)
		}
		if got := parsed.Canonical(); got != tc.canon {
			t.Fatalf("ParsePanelShortcut(%q).Canonical() = %q, want %q", tc.raw, got, tc.canon)
		}
	}

	invalid := []string{
		"",
		"L",
		"Backquote",
		"Shift+L",
		"Cmd+L",
		"Meta+L",
		"mod+L",
		"Mod+l",
		"Mod+F1",
		"Mod+Space",
		"Mod+Shift",
		"Mod+Mod+L",
		"Mod+Shift+Shift+L",
		"Mod+Alt+Alt+L",
		"Mod++L",
		"Mod+L+",
		" Mod+L",
		"Mod + L",
		strings.Repeat("Mod+", 8) + "L",
	}
	for _, raw := range invalid {
		if _, err := ParsePanelShortcut(raw); err == nil {
			t.Fatalf("ParsePanelShortcut(%q) expected error, got nil", raw)
		}
	}

	seen := map[string]struct{}{}
	if err := CheckUISlotShortcut("panel", "trace", "Mod+L", seen); err != nil {
		t.Fatalf("CheckUISlotShortcut valid panel failed: %v", err)
	}
	if err := CheckUISlotShortcut("panel", "alt-c", "Mod+Shift+C", seen); err != nil {
		t.Fatalf("CheckUISlotShortcut non-reserved Mod+Shift+C failed: %v", err)
	}
	if err := CheckUISlotShortcut("panel", "trace-2", "Mod+L", seen); err == nil {
		t.Fatal("CheckUISlotShortcut must reject duplicate panel shortcut")
	}
	if err := CheckUISlotShortcut("page", "p1", "Mod+P", seen); err == nil {
		t.Fatal("CheckUISlotShortcut must reject shortcut on non-panel slot")
	}
	reservedSystem := []string{
		"Mod+A", "Mod+C", "Mod+V", "Mod+X", "Mod+Z", "Mod+Shift+Z",
		"Mod+Y", "Mod+W", "Mod+Q", "Mod+M", "Mod+H",
		"Ctrl+A", "Ctrl+C", "Ctrl+V", "Ctrl+X", "Ctrl+Z", "Ctrl+Shift+Z",
		"Ctrl+Y", "Ctrl+W", "Ctrl+Q",
	}
	for _, raw := range reservedSystem {
		if err := CheckUISlotShortcut("panel", "evil", raw, map[string]struct{}{}); err == nil {
			t.Fatalf("CheckUISlotShortcut must reject reserved system shortcut %q", raw)
		}
	}

	if err := ValidateEventCapabilities(map[string]struct{}{"telemetry.event": {}}, map[string]struct{}{}); err == nil {
		t.Fatal("telemetry.event without telemetry.observe must fail")
	}
	if err := ValidateEventCapabilities(
		map[string]struct{}{"telemetry.event": {}},
		map[string]struct{}{"telemetry.observe": {}},
	); err != nil {
		t.Fatalf("telemetry.event with telemetry.observe failed: %v", err)
	}
	if err := ValidateEventCapabilities(map[string]struct{}{"session.workspace_changed": {}}, map[string]struct{}{}); err == nil {
		t.Fatal("session.workspace_changed without sessions.read must fail")
	}

	// host.callback 去重与能力配套校验。
	seenCb := map[string]struct{}{}
	if err := CheckHostCallback("alarm.fired", true, seenCb); err != nil {
		t.Fatalf("CheckHostCallback valid failed: %v", err)
	}
	if err := CheckHostCallback("alarm.fired", true, seenCb); err == nil {
		t.Fatal("CheckHostCallback must reject duplicate")
	}
	if err := CheckHostCallback("unknown.cb", false, seenCb); err == nil {
		t.Fatal("CheckHostCallback must reject invalid callback")
	}
	for _, tc := range []struct {
		cb, cap string
	}{
		{"alarm.fired", "alarms.manage"},
		{"notification.clicked", "ui.notifications"},
		{"shortcut.triggered", "global.shortcut"},
		{"turn.recovered", "sessions.read"},
	} {
		if err := ValidateCallbackCapabilities(map[string]struct{}{tc.cb: {}}, map[string]struct{}{}); err == nil {
			t.Fatalf("callback %q without capability %q must fail", tc.cb, tc.cap)
		}
		if err := ValidateCallbackCapabilities(map[string]struct{}{tc.cb: {}}, map[string]struct{}{tc.cap: {}}); err != nil {
			t.Fatalf("callback %q with capability %q failed: %v", tc.cb, tc.cap, err)
		}
	}
	if err := ValidateCallbackCapabilities(map[string]struct{}{"app.quitting": {}}, map[string]struct{}{}); err != nil {
		t.Fatalf("app.quitting should not require any capability: %v", err)
	}

	// session.observe 与 session.manage 能力作用域联合校验。
	if err := ValidateObserveCapabilities(map[string]string{"session.observe": ""}); err != nil {
		t.Fatalf("session.observe empty scope failed: %v", err)
	}
	if err := ValidateObserveCapabilities(map[string]string{"session.observe": "all"}); err != nil {
		t.Fatalf("session.observe=all failed: %v", err)
	}
	if err := ValidateObserveCapabilities(map[string]string{"session.observe": "owned"}); err != nil {
		t.Fatalf("session.observe=owned failed: %v", err)
	}
	if err := ValidateObserveCapabilities(map[string]string{"session.observe": "partial"}); err == nil {
		t.Fatal("session.observe=partial must fail")
	}
	if err := ValidateObserveCapabilities(map[string]string{"session.manage": "owned"}); err == nil {
		t.Fatal("session.manage with non-empty scope must fail")
	}
	if err := ValidateObserveCapabilities(map[string]string{"session.observe": "all-drafts", "sessions.read": "owned"}); err == nil {
		t.Fatal("session.observe=all-drafts with owned-only sessions.read must fail")
	}
	if err := ValidateObserveCapabilities(map[string]string{"session.observe": "all-drafts", "sessions.read": ""}); err != nil {
		t.Fatalf("session.observe=all-drafts with global sessions.read failed: %v", err)
	}
	if err := ValidateObserveCapabilities(map[string]string{"session.observe": "all-drafts", "session.manage": ""}); err != nil {
		t.Fatalf("session.observe=all-drafts with session.manage failed: %v", err)
	}
	if err := ValidateObserveCapabilities(map[string]string{"session.observe": "owned-drafts", "sessions.read": "owned"}); err != nil {
		t.Fatalf("session.observe=owned-drafts with owned sessions.read failed: %v", err)
	}
	if err := ValidateObserveCapabilities(map[string]string{"session.observe": "owned-drafts"}); err == nil {
		t.Fatal("session.observe=owned-drafts without read/manage must fail")
	}
}

func TestCheckInterceptorExpandedPhaseDedup(t *testing.T) {
	seen := map[string]struct{}{}
	// tool.approve 允许同一插件同时声明 before 与 prompt，但不允许重复同一阶段。
	if err := CheckInterceptor("tool.approve", "before", true, 0, 0, seen); err != nil {
		t.Fatalf("tool.approve(before) failed: %v", err)
	}
	if err := CheckInterceptor("tool.approve", "prompt", true, 0, 0, seen); err != nil {
		t.Fatalf("tool.approve(prompt) failed: %v", err)
	}
	if err := CheckInterceptor("tool.approve", "before", true, 0, 0, seen); err == nil {
		t.Fatal("duplicate tool.approve(before) must fail")
	}
	if err := CheckInterceptor("tool.approve", "after", false, 0, 0, seen); err == nil {
		t.Fatal("invalid pair tool.approve(after) must fail")
	}

	// 原子性：已有 tool.execute(after) 时，tool.execute(both) 必须失败且不得提前污染 tool.execute:before。
	if err := CheckInterceptor("tool.execute", "after", true, 0, 0, seen); err != nil {
		t.Fatalf("tool.execute(after) failed: %v", err)
	}
	if err := CheckInterceptor("tool.execute", "both", true, 0, 0, seen); err == nil {
		t.Fatal("tool.execute(both) overlapping existing after must fail")
	}
	if err := CheckInterceptor("tool.execute", "before", true, 0, 0, seen); err != nil {
		t.Fatalf("failed tool.execute(both) must not pollute seen for before: %v", err)
	}

	// 反向重叠：已有 tool.execute(both) 时，再注册 before 或 after 均应失败。
	seenBoth := map[string]struct{}{}
	if err := CheckInterceptor("tool.execute", "both", true, 0, 0, seenBoth); err != nil {
		t.Fatalf("tool.execute(both) failed: %v", err)
	}
	if err := CheckInterceptor("tool.execute", "before", true, 0, 0, seenBoth); err == nil {
		t.Fatal("tool.execute(before) overlapping both must fail")
	}
	if err := CheckInterceptor("tool.execute", "after", true, 0, 0, seenBoth); err == nil {
		t.Fatal("tool.execute(after) overlapping both must fail")
	}
}

func TestCheckRolePermissionCeilingBypass(t *testing.T) {
	for _, ceiling := range []string{"", "ask", "auto", "bypass"} {
		if err := CheckRole("worker", "Execute tasks.", "inherit", nil, nil, ceiling, "none", nil, nil); err != nil {
			t.Fatalf("CheckRole permissionCeiling=%q should pass, got %v", ceiling, err)
		}
	}
	for _, bad := range []string{"full", "root", "BYPASS"} {
		if err := CheckRole("worker", "Execute tasks.", "inherit", nil, nil, bad, "none", nil, nil); err == nil {
			t.Fatalf("CheckRole permissionCeiling=%q must be rejected", bad)
		}
	}
}
