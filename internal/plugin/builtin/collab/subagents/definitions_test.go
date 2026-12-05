// definitions_test.go 覆盖 8 种内置角色与 Electron 对齐（avatar/tools/schema/prompt）、
// YAML Frontmatter 无损解析与渲染、YAML output Schema 互转以及 DefinitionsManager 完整 CRUD 与安全防护。
package subagents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
)

func sampleToolOptions() []ToolOption {
	return []ToolOption{
		{Name: "read", Kind: prompt.ToolKindView},
		{Name: "write", Kind: prompt.ToolKindCreate},
		{Name: "edit", Kind: prompt.ToolKindModify},
		{Name: "ls", Kind: prompt.ToolKindList},
		{Name: "glob", Kind: prompt.ToolKindFind},
		{Name: "grep", Kind: prompt.ToolKindSearch},
		{Name: "bash", Kind: prompt.ToolKindCommand},
		{Name: "bash_output", Kind: prompt.ToolKindJob},
		{Name: "monitor", Kind: prompt.ToolKindWatch},
	}
}

func assertJSONEqual(t *testing.T, gotRaw, wantRaw json.RawMessage) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(gotRaw, &got); err != nil {
		t.Fatalf("unmarshal got json failed: %v\nraw=%s", err, string(gotRaw))
	}
	if err := json.Unmarshal(wantRaw, &want); err != nil {
		t.Fatalf("unmarshal want json failed: %v\nraw=%s", err, string(wantRaw))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("json mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
}

func TestBuiltinRolesAlignmentAndDynamicToolKinds(t *testing.T) {
	defaults := BuiltinRoles()
	wantAvatars := map[string]string{
		"general":     "circle-blue",
		"explore":     "drop-green",
		"review":      "squircle-pink",
		"verify":      "blob-teal",
		"plan":        "cloud-violet",
		"plan-review": "hexagon-indigo",
		"simple":      "pill-brown",
		"reason":      "triangle-orange",
	}
	wantDescZH := map[string]string{
		"general":     "通用研究与代码修改",
		"explore":     "只读搜索与代码定位",
		"review":      "检查代码缺陷与风险",
		"verify":      "执行检查并报告结果",
		"plan":        "只读分析与实施规划",
		"plan-review": "只读核实一份实施计划能否照做",
		"simple":      "量大但机械、边界清楚的改动，批量做完",
		"reason":      "先想清楚再动手的难题",
	}
	wantFallbackTools := map[string][]string{
		"explore":     {"read", "glob", "grep", "ls", "bash", "bash_output"},
		"review":      {"read", "glob", "grep", "ls", "bash", "bash_output"},
		"verify":      {"read", "bash", "bash_output"},
		"plan":        {"read", "glob", "grep", "ls"},
		"plan-review": {"read", "glob", "grep", "ls", "bash"},
	}
	wantSchemaRoles := map[string]bool{
		"explore": true, "review": true, "verify": true, "plan": true, "plan-review": true,
	}

	if len(defaults) != 8 {
		t.Fatalf("expected 8 builtin roles, got %d", len(defaults))
	}
	for _, r := range defaults {
		if r.Avatar != wantAvatars[r.Name] {
			t.Fatalf("role %q avatar = %q, want %q", r.Name, r.Avatar, wantAvatars[r.Name])
		}
		if r.DescriptionZH != wantDescZH[r.Name] {
			t.Fatalf("role %q descZH = %q, want %q", r.Name, r.DescriptionZH, wantDescZH[r.Name])
		}
		if r.Thinking != "" {
			t.Fatalf("role %q should not hardcode thinking, got %q", r.Name, r.Thinking)
		}
		if wantTools, restricted := wantFallbackTools[r.Name]; restricted {
			if r.AllTools || !slices.Equal(r.Tools, wantTools) {
				t.Fatalf("role %q fallback tools = (all=%v, %v), want %v", r.Name, r.AllTools, r.Tools, wantTools)
			}
		} else if !r.AllTools || len(r.Tools) != 0 {
			t.Fatalf("role %q expected AllTools=true, got all=%v tools=%v", r.Name, r.AllTools, r.Tools)
		}
		if r.HasOutputSchema() != wantSchemaRoles[r.Name] {
			t.Fatalf("role %q HasOutputSchema = %v, want %v", r.Name, r.HasOutputSchema(), wantSchemaRoles[r.Name])
		}
		if r.HasOutputSchema() && !json.Valid(r.OutputSchema) {
			t.Fatalf("role %q has invalid output schema JSON: %s", r.Name, string(r.OutputSchema))
		}
	}

	// 按宿主工具表 Kind 顺序动态解析（对齐 Electron builtinAgents 单测）。
	resolved := BuiltinRolesForTools(sampleToolOptions())
	byName := map[string]RoleSpec{}
	for _, r := range resolved {
		byName[r.Name] = r
	}
	for name, want := range wantFallbackTools {
		if !slices.Equal(byName[name].Tools, want) {
			t.Fatalf("dynamic tools for %q = %v, want %v", name, byName[name].Tools, want)
		}
	}
	// 自定义插件工具名跟随工具表，缺失的 Kind 不出现；全不匹配时返回非 nil 空切片。
	alt := BuiltinRolesForTools([]ToolOption{
		{Name: "open_file", Kind: prompt.ToolKindView},
		{Name: "rg", Kind: prompt.ToolKindSearch},
		{Name: "sh", Kind: prompt.ToolKindCommand},
	})
	altMap := map[string]RoleSpec{}
	for _, r := range alt {
		altMap[r.Name] = r
	}
	if !slices.Equal(altMap["explore"].Tools, []string{"open_file", "rg", "sh"}) {
		t.Fatalf("alt explore tools = %v", altMap["explore"].Tools)
	}
	if !slices.Equal(altMap["plan"].Tools, []string{"open_file", "rg"}) {
		t.Fatalf("alt plan tools = %v", altMap["plan"].Tools)
	}
	noneMatch := BuiltinRolesForTools([]ToolOption{{Name: "watch_only", Kind: prompt.ToolKindWatch}})
	for _, r := range noneMatch {
		if !r.AllTools && (r.Tools == nil || len(r.Tools) != 0) {
			t.Fatalf("role %q expected non-nil empty slice when 0 tools match, got %#v", r.Name, r.Tools)
		}
	}

	// 校验 5 个内置输出 Schema 对有效/无效载荷的约束生效。
	if errs := ValidateJSONSchema(byName["explore"].OutputSchema, json.RawMessage(`{"summary":"ok","files":[{"path":"a.go:1-10","why":"core"}]}`)); len(errs) != 0 {
		t.Fatalf("explore schema rejected valid payload: %v", errs)
	}
	if errs := ValidateJSONSchema(byName["review"].OutputSchema, json.RawMessage(`{"summary":"clean","findings":[{"file":"a.go:1","severity":"high","problem":"bug","failure":"nil input"}]}`)); len(errs) != 0 {
		t.Fatalf("review schema rejected valid payload: %v", errs)
	}
	if errs := ValidateJSONSchema(byName["verify"].OutputSchema, json.RawMessage(`{"passed":true,"summary":"go test: 5 passed","failures":[]}`)); len(errs) != 0 {
		t.Fatalf("verify schema rejected valid payload: %v", errs)
	}
	if errs := ValidateJSONSchema(byName["plan"].OutputSchema, json.RawMessage(`{"plan":"# Title"}`)); len(errs) != 0 {
		t.Fatalf("plan schema rejected valid payload: %v", errs)
	}
	if errs := ValidateJSONSchema(byName["plan-review"].OutputSchema, json.RawMessage(`{"approved":true,"summary":"looks good","blockers":[]}`)); len(errs) != 0 {
		t.Fatalf("plan-review schema rejected valid payload: %v", errs)
	}
}

func TestAllowToolForSessionAllToolsEmptySliceAndProvider(t *testing.T) {
	wsDir := t.TempDir()
	agentsDir := filepath.Join(wsDir, ".plume", "agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(agentsDir, "no-tools.md"), []byte("---\nname: no-tools\ndescription: None\ntools: []\n---\nThink only.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(agentsDir, "wildcard.md"), []byte("---\nname: wildcard\ndescription: All\ntools: \"*\"\n---\nAll tools.\n"), 0o644)

	reg := NewRegistry(RegistryOptions{Store: NewMemoryStore(), Runner: newFakeRunner()})
	reg.SetToolsProvider(func() []ToolOption {
		return []ToolOption{
			{Name: "open_file", Kind: prompt.ToolKindView},
			{Name: "sh", Kind: prompt.ToolKindCommand},
		}
	})

	// explore 动态拿到 open_file + sh，拒绝 write/edit/task/stop_subagent，放行 todo_write/yield。
	tExp, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, CWD: wsDir, Agent: "explore", Description: "scan", Prompt: "scan",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reg.AllowToolForSession(tExp.SessionID, "open_file") || !reg.AllowToolForSession(tExp.SessionID, "sh") || !reg.AllowToolForSession(tExp.SessionID, "yield") || !reg.AllowToolForSession(tExp.SessionID, "todo_write") {
		t.Fatal("explore should allow dynamic tools, todo_write, and yield")
	}
	if reg.AllowToolForSession(tExp.SessionID, "write") || reg.AllowToolForSession(tExp.SessionID, "edit") || reg.AllowToolForSession(tExp.SessionID, "read") || reg.AllowToolForSession(tExp.SessionID, "task") {
		t.Fatal("explore must block write, edit, non-matched read, and task")
	}

	// tools: [] 必须禁用所有常规工具，仅留 todo_write。
	tNone, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, CWD: wsDir, Agent: "no-tools", Description: "none", Prompt: "think",
	})
	if err != nil {
		t.Fatal(err)
	}
	if reg.AllowToolForSession(tNone.SessionID, "read") || reg.AllowToolForSession(tNone.SessionID, "open_file") {
		t.Fatal("tools: [] must block all regular tools")
	}
	if !reg.AllowToolForSession(tNone.SessionID, "todo_write") {
		t.Fatal("tools: [] must still allow todo_write")
	}

	// tools: "*" 放行任意常规工具，仍禁 task/stop_subagent。
	tAll, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID: "p1", IsTopLevel: true, CWD: wsDir, Agent: "wildcard", Description: "all", Prompt: "do all",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reg.AllowToolForSession(tAll.SessionID, "write") || !reg.AllowToolForSession(tAll.SessionID, "bash") || reg.AllowToolForSession(tAll.SessionID, "task") {
		t.Fatal("tools: '*' mismatch")
	}
}

func TestParseAndRenderFrontmatterLosslessAndYAMLSchemaRoundtrip(t *testing.T) {
	// 1. 常见 Frontmatter 写法与 Electron parseAgent 单测对齐。
	blockSpec, err := ParseRoleMarkdown("reviewer.md",
		"---\nname: reviewer\ndescription: >\n  Reviews\n  diffs\ntools:\n  - read\n  - \"grep\"\nmodel: 'p/m'\navatar: cloud-violet\n---\nBe strict.\n",
		RoleSourceUser, "/x/reviewer.md")
	if err != nil {
		t.Fatal(err)
	}
	if blockSpec.Name != "reviewer" || blockSpec.Description != "Reviews diffs" || blockSpec.Prompt != "Be strict." ||
		blockSpec.AllTools || !slices.Equal(blockSpec.Tools, []string{"read", "grep"}) ||
		blockSpec.Model != "p/m" || blockSpec.Avatar != "cloud-violet" {
		t.Fatalf("unexpected blockSpec: %+v", blockSpec)
	}

	flowSpec, err := ParseRoleMarkdown("finder.md",
		"---\ndescription: \"Finds: things\"\ntools: [read, bash]\n---\nGo",
		RoleSourceWorkspace, "/x/finder.md")
	if err != nil {
		t.Fatal(err)
	}
	if flowSpec.Name != "finder" || flowSpec.Description != "Finds: things" || flowSpec.AllTools || !slices.Equal(flowSpec.Tools, []string{"read", "bash"}) {
		t.Fatalf("unexpected flowSpec: %+v", flowSpec)
	}

	plainSpec, err := ParseRoleMarkdown("plain.md", "Just a prompt", RoleSourceUser, "/x/plain.md")
	if err != nil {
		t.Fatal(err)
	}
	if !plainSpec.AllTools || plainSpec.Prompt != "Just a prompt" {
		t.Fatalf("plain markdown without tools should default to AllTools=true: %+v", plainSpec)
	}

	// 2. 嵌套 YAML output + schema-mode/max-turns 优先级（schema-mode 压过 schemaMode）。
	yamlOut := "---\nname: checker\noutput:\n  type: object\n  required: [passed]\n  properties:\n    passed: { type: boolean }\n    failures:\n      type: array\n      items:\n        type: object\nschema-mode: strict\nschemaMode: permissive\nmax-turns: 42\nmaxTurns: 99\ntools: [read]\n---\nCheck"
	checker, err := ParseRoleMarkdown("checker.md", yamlOut, RoleSourceUser, "/x/checker.md")
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, checker.OutputSchema, json.RawMessage(`{"type":"object","required":["passed"],"properties":{"passed":{"type":"boolean"},"failures":{"type":"array","items":{"type":"object"}}}}`))
	if checker.YieldMode != guard.YieldStrict || checker.CheckpointTurns != 42 || !slices.Equal(checker.Tools, []string{"read"}) {
		t.Fatalf("unexpected checker spec: %+v", checker)
	}

	broken, err := ParseRoleMarkdown("x.md", "---\nname: x\noutput: just text\nschemaMode: loose\nmax-turns: 0\n---\nGo", RoleSourceUser, "/x/x.md")
	if err != nil {
		t.Fatal(err)
	}
	if broken.HasOutputSchema() || broken.YieldMode != guard.YieldPermissive || broken.CheckpointTurns != 0 {
		t.Fatalf("broken output/schemaMode/max-turns should be ignored: %+v", broken)
	}

	// 3. 无损渲染：保留自定义键与注释；改内置带上模型、脸和输出结构；无 Frontmatter 报错。
	raw := "---\nname: reviewer\n# comment line\ncolor: red # keep\ntools: \"*\"\nmodel: claude-opus\nmaxTurns: 80\n---\nOld prompt\n"
	rendered, err := RenderAgentMarkdown(AgentDraft{
		Name: "reviewer", Description: "Reviews: diffs", Prompt: "New prompt", AllTools: false, Tools: []string{"read"},
	}, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantRendered := "---\nname: reviewer\n# comment line\ncolor: red # keep\ntools: [read]\nmodel: claude-opus\nmaxTurns: 80\ndescription: \"Reviews: diffs\"\n---\nNew prompt\n"
	if rendered != wantRendered {
		t.Fatalf("lossless render mismatch:\ngot:\n%s\nwant:\n%s", rendered, wantRendered)
	}
	if _, err := RenderAgentMarkdown(AgentDraft{Name: "x", Description: "d", Prompt: "p", AllTools: true}, "no front matter", nil); !errors.Is(err, ErrDefBadFrontmatter) {
		t.Fatalf("expected ErrDefBadFrontmatter, got %v", err)
	}

	// 4. 所有 5 个内置 Schema 经 RenderAgentMarkdown(YAML) -> ParseRoleMarkdown 往返一致！
	for _, b := range BuiltinRoles() {
		if !b.HasOutputSchema() {
			continue
		}
		bCopy := b
		md, err := RenderAgentMarkdown(AgentDraft{
			Name: b.Name, Description: b.Description, Prompt: b.Prompt, AllTools: b.AllTools, Tools: b.Tools, Avatar: b.Avatar,
		}, "", &bCopy)
		if err != nil {
			t.Fatalf("render builtin %q failed: %v", b.Name, err)
		}
		reparsed, err := ParseRoleMarkdown(b.Name+".md", md, RoleSourceUser, "/x/"+b.Name+".md")
		if err != nil {
			t.Fatalf("reparse builtin %q failed: %v\nmd:\n%s", b.Name, err, md)
		}
		assertJSONEqual(t, reparsed.OutputSchema, b.OutputSchema)
	}
}

func TestDefinitionsManagerCRUDPrecedenceConflictAndTrash(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	project := filepath.Join(root, "project")
	trashDir := filepath.Join(root, "trash")
	for _, d := range []string{home, project, trashDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mgr := NewDefinitionsManager(home)
	tools := sampleToolOptions()
	trashFn := func(p string) error {
		return os.Rename(p, filepath.Join(trashDir, filepath.Base(p)))
	}

	// 1. 列表按名称字母序排列，校验初始 8 个内置角色。
	initial, sum := mgr.List(project, tools)
	if len(initial) != 8 || sum.UserCount != 0 || sum.WorkspaceCount != 0 {
		t.Fatalf("unexpected initial list=%d sum=%+v", len(initial), sum)
	}
	for i := 1; i < len(initial); i++ {
		if initial[i-1].Definition.Name >= initial[i].Definition.Name {
			t.Fatalf("list not sorted alphabetically: %q >= %q", initial[i-1].Definition.Name, initial[i].Definition.Name)
		}
	}

	// 2. 创建项目级自定义角色 + 各种校验失败场景。
	draft := AgentDraft{Name: "helper", Description: "Helps", Prompt: "Help out", AllTools: false, Tools: []string{"read"}, Avatar: "cloud-violet"}
	created, err := mgr.Save(project, AgentSave{Scope: AgentScopeProject, Draft: draft}, tools)
	if err != nil {
		t.Fatalf("save project helper failed: %v", err)
	}
	if created.Scope != AgentScopeProject || created.Customized || created.Definition.Source != RoleSourceWorkspace {
		t.Fatalf("unexpected created record: %+v", created)
	}
	helperFile := filepath.Join(project, ".plume", "agents", "helper.md")
	diskBytes, err := os.ReadFile(helperFile)
	if err != nil {
		t.Fatal(err)
	}
	wantMD := "---\nname: helper\ndescription: Helps\ntools: [read]\navatar: cloud-violet\n---\nHelp out\n"
	if string(diskBytes) != wantMD {
		t.Fatalf("saved markdown mismatch:\ngot:\n%s\nwant:\n%s", string(diskBytes), wantMD)
	}
	// 同名拒绝、非法名拒绝、未知工具拒绝、非法 avatar 拒绝、缺项目路径拒绝。
	if _, err := mgr.Save(project, AgentSave{Scope: AgentScopeUser, Draft: draft}, tools); !errors.Is(err, ErrDefNameTaken) {
		t.Fatalf("expected ErrDefNameTaken, got %v", err)
	}
	if _, err := mgr.Save("", AgentSave{Scope: AgentScopeUser, Draft: AgentDraft{Name: "Bad Name", Description: "d", Prompt: "p", AllTools: true}}, tools); !errors.Is(err, ErrDefBadName) {
		t.Fatalf("expected ErrDefBadName, got %v", err)
	}
	if _, err := mgr.Save("", AgentSave{Scope: AgentScopeUser, Draft: AgentDraft{Name: "other", Description: "d", Prompt: "p", Tools: []string{"nope"}}}, tools); !errors.Is(err, ErrDefUnknownTool) {
		t.Fatalf("expected ErrDefUnknownTool, got %v", err)
	}
	if _, err := mgr.Save("", AgentSave{Scope: AgentScopeUser, Draft: AgentDraft{Name: "other", Description: "d", Prompt: "p", AllTools: true, Avatar: "not_valid!"}}, tools); !errors.Is(err, ErrDefBadAvatar) {
		t.Fatalf("expected ErrDefBadAvatar, got %v", err)
	}
	if _, err := mgr.Save("", AgentSave{Scope: AgentScopeProject, Draft: AgentDraft{Name: "other", Description: "d", Prompt: "p", AllTools: true}}, tools); !errors.Is(err, ErrDefNeedProject) {
		t.Fatalf("expected ErrDefNeedProject, got %v", err)
	}

	// 3. Read 与编辑自定义角色、拒绝跨作用域直接改、拒绝过期修订号。
	readRec, err := mgr.Read(project, created.ID, tools)
	if err != nil || readRec.Revision != created.Revision {
		t.Fatalf("read mismatch: rec=%+v err=%v", readRec, err)
	}
	if _, err := mgr.Save(project, AgentSave{ID: created.ID, Revision: created.Revision, Scope: AgentScopeUser, Draft: draft}, tools); !errors.Is(err, ErrDefCopyToMove) {
		t.Fatalf("expected ErrDefCopyToMove, got %v", err)
	}
	editedDraft := draft
	editedDraft.Prompt = "Edited prompt"
	edited, err := mgr.Save(project, AgentSave{ID: created.ID, Revision: created.Revision, Scope: AgentScopeProject, Draft: editedDraft}, tools)
	if err != nil || edited.Definition.Prompt != "Edited prompt" {
		t.Fatalf("edit failed: rec=%+v err=%v", edited, err)
	}
	if _, err := mgr.Save(project, AgentSave{ID: created.ID, Revision: created.Revision, Scope: AgentScopeProject, Draft: draft}, tools); !errors.Is(err, ErrDefModified) {
		t.Fatalf("expected ErrDefModified on stale revision, got %v", err)
	}

	// 4. 编辑内置角色：总是写到 ~/.plume/agents/<name>.md，带上内置 output schema；删除后恢复内置。
	var exploreRec AgentRecord
	for _, r := range initial {
		if r.Definition.Name == "explore" {
			exploreRec = r
		}
	}
	customExplore, err := mgr.Save(project, AgentSave{
		ID: exploreRec.ID, Revision: exploreRec.Revision, Scope: AgentScopeProject,
		Draft: AgentDraft{Name: "explore", Description: "My custom explore", Prompt: "Custom prompt", AllTools: true, Avatar: "cloud-violet"},
	}, tools)
	if err != nil {
		t.Fatalf("edit builtin explore failed: %v", err)
	}
	if customExplore.Scope != AgentScopeUser || !customExplore.Customized || customExplore.Definition.Avatar != "cloud-violet" {
		t.Fatalf("unexpected custom explore: %+v", customExplore)
	}
	if customExplore.Definition.Description != "My custom explore" || customExplore.Definition.DescriptionZH != "" {
		t.Fatalf("overridden description must not keep stale builtin DescriptionZH: %+v", customExplore.Definition)
	}
	assertJSONEqual(t, customExplore.Definition.OutputSchema, exploreRec.Definition.OutputSchema)

	// 5. 复制内置角色：保留 output schema，目标写到项目作用域。
	copied, err := mgr.Save(project, AgentSave{
		CopyFrom: customExplore.ID, Scope: AgentScopeProject,
		Draft: AgentDraft{Name: "explore-v2", Description: "Second explorer", Prompt: "Explore deeply", AllTools: false, Tools: []string{"read", "grep"}},
	}, tools)
	if err != nil {
		t.Fatalf("copy explore failed: %v", err)
	}
	if copied.Scope != AgentScopeProject || copied.Customized || !copied.Definition.HasOutputSchema() {
		t.Fatalf("copied agent should keep template output schema: %+v", copied)
	}
	assertJSONEqual(t, copied.Definition.OutputSchema, exploreRec.Definition.OutputSchema)
	if _, err := mgr.Save(project, AgentSave{CopyFrom: "missing-id", Scope: AgentScopeUser, Draft: AgentDraft{Name: "ghost", Description: "d", Prompt: "p", AllTools: true}}, tools); !errors.Is(err, ErrDefTemplateChanged) {
		t.Fatalf("expected ErrDefTemplateChanged, got %v", err)
	}

	// 6. 删除覆盖文件 -> 进废纸篓 -> 名单恢复内置；内置不可删除；过期 revision 不可删除。
	if err := mgr.Remove("", customExplore.ID, "wrong-rev", trashFn); !errors.Is(err, ErrDefCannotRemove) {
		t.Fatalf("expected ErrDefCannotRemove on wrong revision, got %v", err)
	}
	if err := mgr.Remove("", customExplore.ID, customExplore.Revision, trashFn); err != nil {
		t.Fatalf("remove custom explore failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(trashDir, "explore.md")); err != nil {
		t.Fatalf("expected explore.md in trash: %v", err)
	}
	afterRemove, _ := mgr.List("", tools)
	var restored AgentRecord
	for _, r := range afterRemove {
		if r.Definition.Name == "explore" {
			restored = r
		}
	}
	if restored.Scope != AgentScopeBuiltin || restored.Customized {
		t.Fatalf("expected explore restored to builtin: %+v", restored)
	}
	if err := mgr.Remove("", restored.ID, restored.Revision, trashFn); !errors.Is(err, ErrDefCannotRemove) {
		t.Fatalf("builtin must not be removable: %v", err)
	}
}

func TestDefinitionsManagerSymlinkGuardPrecedenceAndRegistryWiring(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	project := filepath.Join(root, "project")
	outside := filepath.Join(root, "outside")
	for _, d := range []string{home, project, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 符号链接防护：.plume/agents 指向外部目录时必须拒绝写入。
	if err := os.MkdirAll(filepath.Join(project, ".plume"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(project, ".plume", "agents")); err != nil {
		t.Fatal(err)
	}
	mgr := NewDefinitionsManager(home)
	_, err := mgr.Save(project, AgentSave{
		Scope: AgentScopeProject,
		Draft: AgentDraft{Name: "escape", Description: "Try escape", Prompt: "Nope", AllTools: true},
	}, nil)
	if !errors.Is(err, ErrDefSymlink) {
		t.Fatalf("expected ErrDefSymlink for symlinked agents dir, got %v", err)
	}

	// 2. 同层同名按文件名顺序第一个赢；项目级覆盖用户级；手写文件名与 name 不同时编辑仍写回原文件。
	cleanProj := filepath.Join(root, "clean-proj")
	userDir := filepath.Join(home, ".plume", "agents")
	projDir := filepath.Join(cleanProj, ".plume", "agents")
	_ = os.MkdirAll(userDir, 0o755)
	_ = os.MkdirAll(projDir, 0o755)
	_ = os.WriteFile(filepath.Join(userDir, "a-first.md"), []byte("---\nname: dup\ndescription: First wins\n---\nfirst\n"), 0o644)
	_ = os.WriteFile(filepath.Join(userDir, "b-second.md"), []byte("---\nname: dup\ndescription: Second loses\n---\nsecond\n"), 0o644)

	list, sum := mgr.List(cleanProj, nil)
	if sum.UserCount != 1 {
		t.Fatalf("duplicate name in same layer should count once, got %+v", sum)
	}
	var dupRec AgentRecord
	for _, r := range list {
		if r.Definition.Name == "dup" {
			dupRec = r
		}
	}
	if dupRec.Definition.Description != "First wins" || !strings.HasSuffix(dupRec.Path, "a-first.md") {
		t.Fatalf("first file should win within layer: %+v", dupRec)
	}
	// 编辑 dup 必须写回 a-first.md 而不是新建 dup.md。
	updated, err := mgr.Save(cleanProj, AgentSave{
		ID: dupRec.ID, Revision: dupRec.Revision, Scope: AgentScopeUser,
		Draft: AgentDraft{Name: "dup", Description: "Updated first", Prompt: "first v2", AllTools: true},
	}, nil)
	if err != nil || updated.Path != dupRec.Path {
		t.Fatalf("edit should update original filename in-place: updated=%+v err=%v", updated, err)
	}
	if _, err := os.Stat(filepath.Join(userDir, "dup.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("must not create dup.md when original file was a-first.md")
	}

	// 3. Registry.Definitions() 装配 + 并发竞态压测。
	reg := NewRegistry(RegistryOptions{Store: NewMemoryStore(), UserHomeDir: home})
	if reg.Definitions() == nil {
		t.Fatal("Registry.Definitions() must be initialized")
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = reg.Definitions().List(cleanProj, sampleToolOptions())
		}()
	}
	wg.Wait()
}
