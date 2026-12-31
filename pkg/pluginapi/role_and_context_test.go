// role_and_context_test.go 验证声明式 RoleDecl 清单编解码与 model.context 最小视图/命名空间补丁的严格边界校验。
package pluginapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestManifestRolesStrictDecodeAndValidation(t *testing.T) {
	emptyTools := []string{}
	readOnlyTools := []string{"read", "plume.subagents/yield"}
	m := Manifest{
		ManifestVersion: ManifestVersion,
		ID:              "com.example.roles",
		Version:         "1.0.0",
		DisplayName:     "Role Host",
		API:             V2_15Range,
		Runtime:         RuntimeNativeBin,
		Artifacts: map[string]Artifact{
			"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: validSHA, Size: 64},
		},
		Roles: []RoleDecl{
			{
				ID:                "plume.side-chat",
				Duty:              "You are a focused side-chat assistant.\nAnswer concisely.",
				PersonaPolicy:     RolePersonaPolicyInherit,
				AllowTools:        &emptyTools,
				ReadOnly:          true,
				PermissionCeiling: RolePermissionCeilingAsk,
				MemoryAccess:      RoleMemoryAccessRead,
				Interactions:      []string{"followup"},
			},
			{
				ID:                "researcher",
				Duty:              "Investigate codebases safely.",
				PersonaPolicy:     RolePersonaPolicyNone,
				AllowTools:        &readOnlyTools,
				DenyTools:         []string{"bash"},
				ReadOnly:          true,
				PermissionCeiling: RolePermissionCeilingAuto,
				MemoryAccess:      RoleMemoryAccessNone,
				Interactions:      []string{"choices", "ui_block"},
			},
			{
				ID:                "builder",
				Duty:              "Execute delegated builds.",
				PersonaPolicy:     RolePersonaPolicyInherit,
				PermissionCeiling: RolePermissionCeilingBypass,
			},
		},
	}

	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest with roles: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest valid roles failed: %v", err)
	}
	if len(parsed.Roles) != 3 {
		t.Fatalf("parsed roles len = %d, want 3", len(parsed.Roles))
	}
	if !ValidRolePermissionCeiling(RolePermissionCeilingBypass) || ValidRolePermissionCeiling("full") {
		t.Fatal("ValidRolePermissionCeiling must accept bypass and reject legacy full")
	}
	// 空工具白名单指针必须完整保留为非 nil 空切片，严禁退化为 nil（不限）。
	if parsed.Roles[0].AllowTools == nil || len(*parsed.Roles[0].AllowTools) != 0 {
		t.Fatalf("empty role AllowTools degenerated: %#v", parsed.Roles[0].AllowTools)
	}
	if parsed.Roles[1].AllowTools == nil || len(*parsed.Roles[1].AllowTools) != 2 {
		t.Fatalf("researcher AllowTools mismatch: %#v", parsed.Roles[1].AllowTools)
	}

	// 非法 RoleDecl 校验：超长 duty、重复 id、非法枚举与工具名均须被拒绝。
	badCases := []struct {
		name string
		role RoleDecl
	}{
		{"oversize_duty", RoleDecl{ID: "bad", Duty: strings.Repeat("x", MaxRoleDutyBytes+1)}},
		{"empty_duty", RoleDecl{ID: "bad", Duty: "   \n\t  "}},
		{"invalid_persona", RoleDecl{ID: "bad", Duty: "ok", PersonaPolicy: "merge"}},
		{"invalid_perm_root", RoleDecl{ID: "bad", Duty: "ok", PermissionCeiling: "root"}},
		{"legacy_perm_full", RoleDecl{ID: "bad", Duty: "ok", PermissionCeiling: "full"}},
		{"invalid_memory", RoleDecl{ID: "bad", Duty: "ok", MemoryAccess: "all"}},
		{"invalid_tool_ref", RoleDecl{ID: "bad", Duty: "ok", DenyTools: []string{"../escape"}}},
		{"invalid_interaction", RoleDecl{ID: "bad", Duty: "ok", Interactions: []string{"BAD"}}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.role.Validate(); err == nil {
				t.Fatalf("expected role %s to fail validation", tc.name)
			}
		})
	}
	dup := m
	dup.Roles = []RoleDecl{
		{ID: "dup-role", Duty: "first"},
		{ID: "dup-role", Duty: "second"},
	}
	if err := dup.Validate(); err == nil {
		t.Fatal("expected duplicate role IDs to fail Manifest.Validate")
	}
}

func TestModelContextViewAndPatchStrictBoundaries(t *testing.T) {
	viewRaw, err := json.Marshal(ModelContextView{
		SessionID: "sess-1",
		TurnID:    "turn-1",
		Scope:     "top_level",
		ReadOnly:  true,
		ToolNames: []string{"read", "plume.subagents/yield"},
		OwnSections: []ContextSectionView{
			{Key: "roster", Lifetime: ContextLifetimeEpoch, Bytes: 128},
		},
		Messages: []ModelContextMessageView{
			{Role: "user", Text: "hello"},
		},
	})
	if err != nil {
		t.Fatalf("marshal ModelContextView: %v", err)
	}
	gotView, err := DecodeModelContextView(viewRaw)
	if err != nil {
		t.Fatalf("DecodeModelContextView valid failed: %v", err)
	}
	if gotView.SessionID != "sess-1" || len(gotView.OwnSections) != 1 || len(gotView.Messages) != 1 {
		t.Fatalf("unexpected decoded view: %+v", gotView)
	}

	// 合法 ModelContextView 支持携带非 S0 的 Sections（由宿主按 prompt.rewrite 能力门控下发）。
	viewWithSecsRaw, err := json.Marshal(ModelContextView{
		SessionID: "sess-1",
		Sections: []PromptSection{
			{ID: "identity", Category: "identity", Text: "You are Plume."},
			{ID: "markdown", Category: "style", Text: "Markdown rules."},
		},
	})
	if err != nil {
		t.Fatalf("marshal ModelContextView with sections: %v", err)
	}
	gotViewWithSecs, err := DecodeModelContextView(viewWithSecsRaw)
	if err != nil || len(gotViewWithSecs.Sections) != 2 || gotViewWithSecs.Sections[0].ID != "identity" {
		t.Fatalf("DecodeModelContextView with sections failed: %+v err=%v", gotViewWithSecs, err)
	}

	// 旧版 systemPrompt 字段与受保护保留段 ID（如 charter/planMode/role:*）必须在协议层直接被拒绝。
	for _, legacy := range []string{
		`{"sessionId":"s1","systemPrompt":"secret"}`,
		`{"sessionId":"s1","sections":[{"id":"charter","text":"hijack s0"}]}`,
		`{"sessionId":"s1","sections":[{"id":"CHARTER","text":"hijack s0"}]}`,
		`{"sessionId":"s1","sections":[{"id":"planMode","text":"hijack plan"}]}`,
		`{"sessionId":"s1","sections":[{"id":"role:reviewer","text":"hijack role"}]}`,
		`{"sessionId":"s1","sections":[{"id":"projectInstructions:0","text":"hijack agents"}]}`,
	} {
		if _, err := DecodeModelContextView(json.RawMessage(legacy)); err == nil {
			t.Fatalf("invalid view payload must be rejected: %s", legacy)
		}
		if _, err := DecodeHookInterceptRequest(json.RawMessage(`{"hook":"model.context","phase":"before","sessionId":"s1","payload":` + legacy + `}`)); err == nil {
			t.Fatalf("DecodeHookInterceptRequest must reject invalid model.context payload: %s", legacy)
		}
	}

	// 合法 ModelContextPatch 必须保留空集 sections=[] 与 allowTools=[] 三态语义。
	emptyAllow := []string{}
	emptySections := []PromptSection{}
	patchRaw, err := json.Marshal(ModelContextPatch{
		Upsert: []ContextContribution{
			{Key: "origin", Lifetime: ContextLifetimeEpoch, Text: "Derived from parent."},
			{Key: "main-chat-delta", Lifetime: ContextLifetimeTurn, Text: "Parent updated README."},
		},
		Remove:     []string{"stale_key"},
		Sections:   &emptySections,
		AllowTools: &emptyAllow,
	})
	if err != nil {
		t.Fatalf("marshal ModelContextPatch: %v", err)
	}
	gotPatch, err := DecodeModelContextPatch(patchRaw)
	if err != nil {
		t.Fatalf("DecodeModelContextPatch valid failed: %v", err)
	}
	if gotPatch.AllowTools == nil || len(*gotPatch.AllowTools) != 0 {
		t.Fatalf("empty patch AllowTools degenerated: %#v", gotPatch.AllowTools)
	}
	if gotPatch.Sections == nil || len(*gotPatch.Sections) != 0 {
		t.Fatalf("empty patch Sections degenerated: %#v", gotPatch.Sections)
	}
	if FormatPluginContextKey("com.example.demo", "origin") != "plugin/com.example.demo/origin" {
		t.Fatalf("unexpected formatted context key: %q", FormatPluginContextKey("com.example.demo", "origin"))
	}

	// 废弃的覆写/跨插件删除字段、冒充受保护保留段、超上限段或越界路径键均须拒绝。
	badPatches := []string{
		`{"sections":[{"id":"charter","text":"hijack"}]}`,
		`{"sections":[{"id":"planMode","text":"hijack"}]}`,
		`{"sections":[{"id":"choices","text":"hijack"}]}`,
		`{"sections":[{"id":"userInstructions","text":"hijack"}]}`,
		`{"sections":[{"id":"personalProjectInstructions","text":"hijack"}]}`,
		`{"sections":[{"id":"nativeui:rules","text":"hijack"}]}`,
		`{"sections":[{"id":"native-browser-skill","text":"hijack"}]}`,
		`{"sections":[{"id":"native-preview-guide","text":"hijack"}]}`,
		`{"sections":[{"id":"native-preview-state","text":"hijack"}]}`,
		`{"sections":[{"id":"extra:0","text":"hijack"}]}`,
		`{"sections":[{"id":"identity","text":"a"},{"id":"IDENTITY","text":"b"}]}`,
		`{"sections":[{"id":"role:partner","text":"hijack"}]}`,
		`{"sections":[{"id":"plugin/other/note","text":"hijack"}]}`,
		`{"sections":[{"id":"","text":"empty id"}]}`,
		`{"sections":[{"id":"huge","text":"` + strings.Repeat("a", MaxPromptRewriteSectionBytes+1) + `"}]}`,
		`{"messages":[{"role":"user","content":"hijack"}]}`,
		`{"addSections":[{"id":"s","text":"old"}]}`,
		`{"removeSections":["identity"]}`,
		`{"removeCategories":["guidelines"]}`,
		`{"upsert":[{"key":"a","lifetime":"forever","text":"x"}]}`,
		`{"upsert":[{"key":"../escape","lifetime":"epoch","text":"x"}]}`,
		`{"upsert":[{"key":"big","lifetime":"step","text":"` + strings.Repeat("a", MaxContextContributionBytes+1) + `"}]}`,
	}
	for _, rawPatch := range badPatches {
		if _, err := DecodeModelContextPatch(json.RawMessage(rawPatch)); err == nil {
			t.Fatalf("invalid model.context patch must be rejected: %s", rawPatch[:min(len(rawPatch), 80)])
		}
	}

	// 运行期真实工作树深层路径（> 256 字符且 <= 4096）与大工具集合（> 64 且 <= 512）必须放行，越界则拒绝。
	deepScope := "/" + strings.Repeat("worktree-segment/", 30) + "repo"
	if err := (ModelContextView{SessionID: "sess-deep", Scope: deepScope}).Validate(); err != nil {
		t.Fatalf("deep worktree scope (%d runes) must be accepted: %v", len(deepScope), err)
	}
	if err := (ModelContextView{SessionID: "sess-too-deep", Scope: strings.Repeat("a", MaxModelContextScopeRunes+1)}).Validate(); err == nil {
		t.Fatal("oversize scope (> MaxModelContextScopeRunes) must be rejected")
	}
	largeAllow := make([]string, 100)
	for i := range largeAllow {
		largeAllow[i] = "mcp__srv__tool_" + string(rune('a'+(i/26))) + string(rune('a'+(i%26)))
	}
	if err := (ModelContextPatch{AllowTools: &largeAllow}).Validate(); err != nil {
		t.Fatalf("100-item runtime AllowTools must be accepted: %v", err)
	}
	tooManyAllow := make([]string, MaxModelContextAllowTools+1)
	for i := range tooManyAllow {
		tooManyAllow[i] = "tool_" + string(rune('a'+(i/26)%26)) + string(rune('a'+(i%26))) + "_" + string(rune('0'+(i/676)))
	}
	if err := (ModelContextPatch{AllowTools: &tooManyAllow}).Validate(); err == nil {
		t.Fatal("AllowTools exceeding MaxModelContextAllowTools must be rejected")
	}
}
