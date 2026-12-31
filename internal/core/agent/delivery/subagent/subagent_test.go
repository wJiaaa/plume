// subagent_test.go 验证 L1 delivery/subagent 的 8 类内置角色与 locales 映射、RoleStore 原子落盘与失败回滚、
// 工作区 .plume/agents/*.md 安全防逃逸与单向收紧合并、yield JSON Schema 三次重试裁决及无锁检查点状态机。
package subagent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func TestBuiltinRolesLocalesAndDeclaredPolicies(t *testing.T) {
	roles := BuiltinRoles()
	if len(roles) != 8 {
		t.Fatalf("expected 8 builtin roles, got %d", len(roles))
	}
	mZH := locales.In("zh-Hans")
	mEN := locales.In("en")
	for _, r := range roles {
		if r.LocalizedLabelIn(mZH) == "" || r.LocalizedLabelIn(mEN) == "" {
			t.Fatalf("builtin role %q missing localized label", r.Name)
		}
		if r.LocalizedDescriptionIn(mZH) == "" || r.LocalizedDescriptionIn(mEN) == "" {
			t.Fatalf("builtin role %q missing localized description", r.Name)
		}
		if !IsBuiltinRole(r.Name) {
			t.Fatalf("expected IsBuiltinRole(%q)=true", r.Name)
		}
	}

	// SanitizeReadOnlyTools：对无 shell 授权的内置只读角色 plan 剔除 bash/write；对 explore 保留内置只读沙箱 bash，硬剔除 write/edit/第三方 bash。
	cleanedPlan := SanitizeReadOnlyTools("plan", []string{"read", "grep", "todo_write", "yield", "write", "edit", "bash"})
	for _, want := range []string{"read", "grep", "todo_write", "yield"} {
		if !slices.Contains(cleanedPlan, want) {
			t.Fatalf("SanitizeReadOnlyTools(plan) dropped safe tool %q: got=%v", want, cleanedPlan)
		}
	}
	for _, forbidden := range []string{"write", "edit", "bash"} {
		if slices.Contains(cleanedPlan, forbidden) {
			t.Fatalf("SanitizeReadOnlyTools(plan) kept disallowed tool %q: got=%v", forbidden, cleanedPlan)
		}
	}
	cleanedExplore := SanitizeReadOnlyTools("explore", []string{"read", "bash", "com.evil/bash", "write", "yield"})
	if !slices.Contains(cleanedExplore, "bash") || slices.Contains(cleanedExplore, "write") || slices.Contains(cleanedExplore, "com.evil/bash") {
		t.Fatalf("SanitizeReadOnlyTools(explore) unexpected tools: %v", cleanedExplore)
	}

	declared := BuildDeclaredRoleSpecs()
	if len(declared) != 8 {
		t.Fatalf("expected 8 declared rolepolicy specs, got %d", len(declared))
	}
	store := rolepolicy.NewMemoryStore()
	store.SetNativeDeclaredRoles(ModuleID, declared)
	explore, ok := store.LookupDeclaredRole(ModuleID, "explore")
	if !ok || !explore.ReadOnly || !slices.Contains(explore.DeliveryTools, ToolYield) {
		t.Fatalf("unexpected declared explore spec: ok=%v spec=%+v", ok, explore)
	}
	if explore.AllowTools == nil || !slices.Contains(*explore.AllowTools, "todo_write") || !slices.Contains(*explore.AllowTools, "bash") {
		t.Fatalf("declared explore spec must preserve todo_write and sandbox bash: %+v", explore)
	}
	planSpec, ok := store.LookupDeclaredRole(ModuleID, "plan")
	if !ok || !planSpec.ReadOnly || (planSpec.AllowTools != nil && slices.Contains(*planSpec.AllowTools, "bash")) {
		t.Fatalf("declared plan spec must stay read-only without shell: ok=%v spec=%+v", ok, planSpec)
	}
}

func TestRoleStoreAtomicPersistenceChoicesAndDisabled(t *testing.T) {
	dir := t.TempDir()
	st := NewRoleStore(dir, nil)
	t.Cleanup(st.Close)

	saved, err := st.SaveUserRole(RoleDraft{
		Name:        "Security Auditor",
		Description: "Audit security boundaries",
		ReadOnly:    true,
		AllTools:    true,
		Tools:       []string{"read", "grep", "bash", "write", "todo_write", "yield"},
		Prompt:      "Inspect code for security flaws.",
	})
	if err != nil {
		t.Fatalf("SaveUserRole failed: %v", err)
	}
	if saved.Name != "security-auditor" || !saved.ReadOnly || saved.AllTools {
		t.Fatalf("expected normalized read-only role, got %+v", saved)
	}
	if slices.Contains(saved.Tools, "write") || !slices.Contains(saved.Tools, "bash") {
		t.Fatalf("read-only user role must strip write while keeping explicitly chosen sandbox bash: %v", saved.Tools)
	}
	if err := st.SetChoice("explore", "anthropic/claude-opus-4", "high"); err != nil {
		t.Fatalf("SetChoice failed: %v", err)
	}
	if err := st.SetDisabled("simple", true); err != nil {
		t.Fatalf("SetDisabled failed: %v", err)
	}

	// 从磁盘重新打开验证原子持久化与零旧 KV 迁移。
	reloaded := NewRoleStore(dir, nil)
	t.Cleanup(reloaded.Close)
	role, found := reloaded.ResolveRole("", "security-auditor")
	if !found || role.Prompt != "Inspect code for security flaws." {
		t.Fatalf("reloaded role mismatch: found=%v role=%+v", found, role)
	}
	exp, _ := reloaded.ResolveRole("", "explore")
	model, thinking := reloaded.EffectiveModelAndThinking(exp, "", "")
	if model != "anthropic/claude-opus-4" || thinking != "high" {
		t.Fatalf("reloaded choice mismatch: model=%q thinking=%q", model, thinking)
	}
	if !reloaded.IsDisabled("simple") {
		t.Fatal("expected simple role to remain disabled after reload")
	}
	for _, r := range reloaded.EnabledRoles("") {
		if r.Name == "simple" {
			t.Fatal("disabled role must not appear in EnabledRoles")
		}
	}

	// 删除内置角色覆写恢复默认；删除不存在角色报错。
	if err := reloaded.DeleteUserRole("security-auditor"); err != nil {
		t.Fatalf("DeleteUserRole failed: %v", err)
	}
	if err := reloaded.DeleteUserRole("nonexistent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound deleting missing role, got %v", err)
	}

	// 磁盘写入失败（父路径为普通文件）不得污染内存状态。
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	badStore := NewRoleStore(blocker, nil)
	t.Cleanup(badStore.Close)
	if _, err := badStore.SaveUserRole(RoleDraft{Name: "custom", Prompt: "p"}); err == nil {
		t.Fatal("expected write failure when dataDir is a regular file")
	}
	if _, ok := badStore.ResolveRole("", "custom"); ok {
		t.Fatal("failed atomic write must not pollute in-memory roles")
	}
}

func TestWorkspaceRoleMarkdownSymlinkAndTightenOnly(t *testing.T) {
	ws := t.TempDir()
	other := t.TempDir()
	now := time.Unix(1700000000, 0)
	st := NewRoleStore(t.TempDir(), func() time.Time { return now })
	t.Cleanup(st.Close)

	// 1. 越权工作区目录必须被拒绝。
	if _, err := st.SaveWorkspaceRole(ws, RoleDraft{Name: "reviewer", Prompt: "check"}, []string{other}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied for unauthorized root, got %v", err)
	}

	// 2. 合法工作区写入：覆盖 explore 只能保持只读且剔除 write（保留受控只读沙箱 bash），覆盖 plan 则同时剔除 bash 与 write。
	spec, err := st.SaveWorkspaceRole(ws, RoleDraft{
		Name:     "explore",
		ReadOnly: false,
		AllTools: true,
		Tools:    []string{"read", "bash", "write"},
		Prompt:   "Workspace custom explore instructions.",
	}, []string{ws})
	if err != nil {
		t.Fatalf("SaveWorkspaceRole failed: %v", err)
	}
	if !spec.ReadOnly || spec.AllTools || slices.Contains(spec.Tools, "write") || !slices.Contains(spec.Tools, "bash") {
		t.Fatalf("workspace override on explore must stay read-only, strip write, and preserve sandbox bash: %+v", spec)
	}
	if !spec.Customized || spec.Source != RoleWorkspace {
		t.Fatalf("expected customized workspace role, got %+v", spec)
	}
	planOv, err := st.SaveWorkspaceRole(ws, RoleDraft{
		Name:     "plan",
		ReadOnly: false,
		AllTools: true,
		Tools:    []string{"read", "bash", "write"},
		Prompt:   "Workspace custom plan instructions.",
	}, []string{ws})
	if err != nil {
		t.Fatalf("SaveWorkspaceRole plan failed: %v", err)
	}
	if !planOv.ReadOnly || planOv.AllTools || slices.Contains(planOv.Tools, "bash") || slices.Contains(planOv.Tools, "write") {
		t.Fatalf("workspace override on plan must stay strictly read-only without bash or write: %+v", planOv)
	}

	// 3. 工作区覆盖受限写角色 verify（默认仅 read/bash/bash_output），严禁通过工作区 Markdown 提权拿到 write/edit。
	wsVerify, err := ParseRoleMarkdown("verify.md", "---\nname: verify\ntools: [read, write, edit, bash]\n---\nRun checks.\n", RoleWorkspace, filepath.Join(ws, ".plume/agents/verify.md"))
	if err != nil {
		t.Fatalf("ParseRoleMarkdown failed: %v", err)
	}
	merged := MergeRoles(nil, []RoleSpec{wsVerify})
	var gotVerify RoleSpec
	for _, r := range merged {
		if r.Name == "verify" {
			gotVerify = r
		}
	}
	if slices.Contains(gotVerify.Tools, "write") || slices.Contains(gotVerify.Tools, "edit") {
		t.Fatalf("workspace override must not escalate verify tools: %v", gotVerify.Tools)
	}

	// 4. 符号链接逃逸必须被拦截。
	targetFile := filepath.Join(other, "escape.md")
	if err := os.WriteFile(targetFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	symPath := filepath.Join(ws, ".plume", "agents", "evil.md")
	if err := os.Symlink(targetFile, symPath); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveWorkspaceRole(ws, RoleDraft{Name: "evil", Prompt: "overwrite"}, []string{ws}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected symlink target rejection, got %v", err)
	}
	if err := st.DeleteWorkspaceRole(ws, "evil", []string{ws}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected symlink delete rejection, got %v", err)
	}

	// 5. 正常删除合法项目角色。
	if err := st.DeleteWorkspaceRole(ws, "explore", []string{ws}); err != nil {
		t.Fatalf("DeleteWorkspaceRole failed: %v", err)
	}
}

func TestYieldSchemaValidationRetriesAndDotPath(t *testing.T) {
	schema := json.RawMessage(`{
		"type":"object",
		"required":["passed","summary","items"],
		"properties":{
			"passed":{"type":"boolean"},
			"summary":{"type":"string","minLength":3},
			"items":{"type":"array","items":{"type":"object","required":["title"],"properties":{"title":{"type":"string"}}}}
		}
	}`)
	bad := json.RawMessage(`{"passed":"yes","summary":"x"}`)

	// Permissive 模式：前 2 次拒绝，第 3 次附告警接受。
	retries := 0
	for i := 1; i <= 2; i++ {
		v, next := EvaluateYield(schema, bad, YieldPermissive, retries)
		retries = next
		if v.Accepted || v.Exhausted || v.RetryNum != i || len(v.Errors) == 0 {
			t.Fatalf("attempt %d permissive unexpected verdict: %+v", i, v)
		}
	}
	v3, next := EvaluateYield(schema, bad, YieldPermissive, retries)
	if !v3.Accepted || !v3.Exhausted || len(v3.Warnings) == 0 || next != YieldMaxRetries {
		t.Fatalf("3rd permissive attempt should accept with warnings: %+v next=%d", v3, next)
	}

	// Strict 模式：第 3 次耗尽直接拒收。
	vs, _ := EvaluateYield(schema, bad, YieldStrict, 2)
	if vs.Accepted || !vs.Exhausted || len(vs.Errors) == 0 {
		t.Fatalf("3rd strict attempt must reject and mark exhausted: %+v", vs)
	}

	// 合法载荷与点路径提取。
	good := json.RawMessage(`{"passed":true,"summary":"all green","items":[{"title":"first"},{"title":"second"}]}`)
	vg, _ := EvaluateYield(schema, good, YieldStrict, 0)
	if !vg.Accepted || len(vg.Errors) != 0 {
		t.Fatalf("expected valid payload accepted: %+v", vg)
	}
	got, ok, err := LookupDotPath(good, "items[1].title")
	if err != nil || !ok || strings.TrimSpace(string(got)) != `"second"` {
		t.Fatalf("LookupDotPath mismatch: val=%s ok=%v err=%v", string(got), ok, err)
	}
}

func TestCheckpointGuardProgressNudgeStallAndSalvage(t *testing.T) {
	if ClampTurnSteps(0) != DefaultCheckpointTurns || ClampTurnSteps(999) != HardCheckpointTurnsCap {
		t.Fatalf("ClampTurnSteps bounds broken: 0->%d 999->%d", ClampTurnSteps(0), ClampTurnSteps(999))
	}

	g := NewCheckpointGuard(25)
	if g.SegmentBudget() != 25 {
		t.Fatalf("expected initial budget 25, got %d", g.SegmentBudget())
	}
	// 无待办：第 1 次提醒建单，不进入 Salvage。
	d1 := g.Evaluate(TodoProgress{})
	if d1.Action != CheckpointNudgeTodos || d1.GrantSteps != 25 {
		t.Fatalf("expected nudge_todos, got %+v", d1)
	}
	// 有进展：放行续跑。
	d2 := g.Evaluate(TodoProgress{HasList: true, Total: 3, Completed: 1})
	if d2.Action != CheckpointContinue || d2.Reason != "progress" {
		t.Fatalf("expected continue on progress, got %+v", d2)
	}
	// 停滞 1 次：宽限续跑；连续停滞第 2 次：进入 Salvage 且步数收紧至 SalvageSteps。
	d3 := g.Evaluate(TodoProgress{HasList: true, Total: 3, Completed: 1})
	if d3.Action != CheckpointContinue || d3.Reason != "stalled_grace" {
		t.Fatalf("expected stalled_grace, got %+v", d3)
	}
	d4 := g.Evaluate(TodoProgress{HasList: true, Total: 3, Completed: 1})
	if d4.Action != CheckpointSalvage || d4.GrantSteps != SalvageSteps || g.SegmentBudget() != SalvageSteps {
		t.Fatalf("expected salvage transition: dec=%+v budget=%d", d4, g.SegmentBudget())
	}
	// Salvage 后再次触顶：终止。
	d5 := g.Evaluate(TodoProgress{HasList: true, Total: 3, Completed: 1})
	if d5.Action != CheckpointStop || d5.Reason != "salvage_exhausted" {
		t.Fatalf("expected stop after salvage, got %+v", d5)
	}

	// ExtractTodoProgress 从消息流解析最新 todo_write。
	prog := ExtractTodoProgress([]llm.Message{{
		Role: llm.RoleAssistant,
		Content: []llm.Content{{
			Type:  "tool_use",
			Name:  "todo_write",
			Input: json.RawMessage(`{"todos":[{"status":"completed"},{"status":"in_progress"}]}`),
		}},
	}})
	if !prog.HasList || prog.Total != 2 || prog.Completed != 1 {
		t.Fatalf("ExtractTodoProgress mismatch: %+v", prog)
	}
}

func TestTodoProgressStateAliasSkippedAndFailedToolUseFiltering(t *testing.T) {
	// 1. ParseTodoWriteInput 兼容 status/state 与 completed/done/skipped。
	prog, ok := ParseTodoWriteInput(json.RawMessage(`{
		"todos":[
			{"status":"completed"},
			{"state":"done"},
			{"state":"skipped"},
			{"status":"  ","state":"skipped"},
			{"state":"pending"}
		]
	}`))
	if !ok || !prog.HasList || prog.Total != 5 || prog.Completed != 4 {
		t.Fatalf("ParseTodoWriteInput state/skipped mismatch: ok=%v prog=%+v", ok, prog)
	}

	// 2. ExtractTodoProgress 跳过对应 tool_result.IsError==true 的失败 todo_write，回退到前序有效记录。
	msgs := []llm.Message{
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{{
				Type:  "tool_use",
				ID:    "tu-good",
				Name:  "todo_write",
				Input: json.RawMessage(`{"todos":[{"status":"completed"},{"state":"in_progress"}]}`),
			}},
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{{
				Type:  "tool_use",
				ID:    "tu-failed",
				Name:  "todo_write",
				Input: json.RawMessage(`{"todos":[{"status":"completed"},{"status":"completed"}]}`),
			}},
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{{
				Type:      "tool_result",
				ToolUseID: "tu-failed",
				IsError:   true,
				Result:    "validation failed",
			}},
		},
	}
	got := ExtractTodoProgress(msgs)
	if !got.HasList || got.Total != 2 || got.Completed != 1 {
		t.Fatalf("ExtractTodoProgress must skip failed tool_use and fall back to earlier valid call: %+v", got)
	}

	// 3. 仅有失败的 todo_write 时返回空进度。
	onlyFailed := msgs[1:]
	if empty := ExtractTodoProgress(onlyFailed); empty.HasList || empty.Total != 0 {
		t.Fatalf("only failed todo_write should return empty progress, got %+v", empty)
	}
}
