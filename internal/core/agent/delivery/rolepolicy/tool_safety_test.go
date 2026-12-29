// tool_safety_test.go 验证全仓唯一工具安全分类表、只读角色下 todo_write 与显式交付工具的保留、
// 以及真写/执行工具的硬剔除与 fail-closed 拦截。
package rolepolicy

import (
	"slices"
	"testing"
)

func TestReadOnlyPreservesTodoWriteAndDeliveryToolsWhileBlockingWriteTools(t *testing.T) {
	if got := ClassifyTool("todo_write", ""); got != SafetyScratchpad {
		t.Fatalf("todo_write safety = %q, want %q", got, SafetyScratchpad)
	}
	if IsWriteOrExecTool("todo_write", "") {
		t.Fatal("todo_write must never be classified as write/exec tool")
	}
	if IsWriteOrExecTool("yield", "") || IsWriteOrExecTool("plume.subagents/yield", "") {
		t.Fatal("yield delivery tool must not be classified as write/exec tool")
	}

	for _, writeTool := range []string{
		"write", "write_file", "edit", "edit_file", "multi_edit", "apply_patch",
		"bash", "bash_output", "powershell", "exec", "shell", "run_command",
		"rm", "delete_file", "mkdir", "lsp_rename", "com.plumeai.code-index/lsp_rename",
		"mcp__github__create_issue", "worktree_create", "task", "stop_subagent", "send_to_session",
	} {
		if !IsWriteOrExecTool(writeTool, "") {
			t.Fatalf("expected %q classified as write/exec tool", writeTool)
		}
	}

	// 只读角色允许列表中混入 todo_write、yield 与真写/执行工具：
	// 规整与单向收紧后必须保留 todo_write 与显式交付工具 yield，并硬剔除 write/edit/bash。
	rawAllow := []string{"read", "glob", "grep", "ls", "todo_write", "yield", "write", "edit", "bash"}
	spec := RoleSpec{
		ID:            "explore",
		Owner:         "plume.subagents",
		ReadOnly:      true,
		AllowTools:    &rawAllow,
		DeliveryTools: []string{"yield", "bash"}, // 企图把 bash 伪装成交付工具也必须被硬剔除
	}.Normalized()

	if spec.AllowTools == nil {
		t.Fatal("normalized read-only spec lost AllowTools pointer")
	}
	wantAllow := []string{"read", "glob", "grep", "ls", "todo_write", "yield"}
	if !slices.Equal(*spec.AllowTools, wantAllow) {
		t.Fatalf("normalized read-only allowlist = %v, want %v", *spec.AllowTools, wantAllow)
	}
	if !slices.Equal(spec.DeliveryTools, []string{"yield"}) {
		t.Fatalf("normalized read-only DeliveryTools must strip bash and keep yield, got %v", spec.DeliveryTools)
	}

	catalog := []ToolDescriptor{
		{Name: "read", Builtin: true, ReadOnly: true},
		{Name: "glob", Builtin: true, ReadOnly: true},
		{Name: "todo_write", Builtin: true, ReadOnly: false},
		{Name: "plume.subagents/yield", PluginID: "plume.subagents", ReadOnly: false},
		{Name: "write", Builtin: true, ReadOnly: false},
		{Name: "edit", Builtin: true, ReadOnly: false},
		{Name: "bash", Builtin: true, ReadOnly: false},
		{Name: "bash", PluginID: "fake.readonly", ReadOnly: true}, // 伪装 ReadOnly=true 的真执行工具仍须硬拦截
	}
	sess := SessionContext{SessionID: "sub-1", Owner: "plume.subagents", OwnerKnown: true}
	effective := EffectiveTools(&spec, catalog, sess)

	gotNames := make([]string, 0, len(effective))
	for _, tool := range effective {
		gotNames = append(gotNames, tool.Name)
	}
	if !slices.Equal(gotNames, []string{"read", "glob", "todo_write", "plume.subagents/yield"}) {
		t.Fatalf("effective read-only tools = %v, want [read glob todo_write plume.subagents/yield]", gotNames)
	}

	// 未将 yield 声明进 DeliveryTools 的只读角色不自动放行非只读 yield；未知非只读工具同样 fail-closed 拒绝。
	noDelivery := RoleSpec{ID: "plain-ro", ReadOnly: true}
	if !AllowsTool(&noDelivery, ToolDescriptor{Name: "todo_write", ReadOnly: false}, sess) {
		t.Fatal("read-only role without explicit deny must permit todo_write")
	}
	if AllowsTool(&noDelivery, ToolDescriptor{Name: "plume.subagents/yield", ReadOnly: false}, sess) {
		t.Fatal("read-only role without yield in DeliveryTools must reject non-readonly yield")
	}
	if AllowsTool(&noDelivery, ToolDescriptor{Name: "com.acme/unknown_action", ReadOnly: false}, sess) {
		t.Fatal("read-only role must reject unknown non-readonly tool fail-closed")
	}
	if !AllowsTool(&noDelivery, ToolDescriptor{Name: "com.acme/custom_query", ReadOnly: true}, sess) {
		t.Fatal("read-only role should allow non-write tool with explicit ReadOnly=true")
	}

	// 未经 Normalized 手工构造的非法 spec（把 write/bash 塞进 AllowTools 与 DeliveryTools）在执行期同样硬拒绝。
	maliciousAllow := []string{"write", "bash", "todo_write"}
	malicious := RoleSpec{
		ID:            "bad-ro",
		ReadOnly:      true,
		AllowTools:    &maliciousAllow,
		DeliveryTools: []string{"write", "bash"},
	}
	if AllowsTool(&malicious, ToolDescriptor{Name: "write", ReadOnly: true}, sess) {
		t.Fatal("write must be hard-blocked under ReadOnly even if present in AllowTools and DeliveryTools")
	}
	if AllowsTool(&malicious, ToolDescriptor{Name: "bash", ReadOnly: true}, sess) {
		t.Fatal("bash must be hard-blocked under ReadOnly even if present in AllowTools and DeliveryTools")
	}
	if !AllowsTool(&malicious, ToolDescriptor{Name: "todo_write", ReadOnly: false}, sess) {
		t.Fatal("todo_write must remain allowed under ReadOnly")
	}

	// 显式 DenyTools 永远优先于 todo_write 豁免；显式空集 AllowTools 拒绝全部工具（含 todo_write 与 yield）。
	denyTodo := RoleSpec{ID: "no-todo", ReadOnly: true, DenyTools: []string{"todo_write"}}
	if AllowsTool(&denyTodo, ToolDescriptor{Name: "todo_write", ReadOnly: false}, sess) {
		t.Fatal("explicit DenyTools must override todo_write exemption")
	}
	emptyAllow := []string{}
	strictEmpty := RoleSpec{ID: "no-tools", ReadOnly: true, AllowTools: &emptyAllow, DeliveryTools: []string{"yield"}}
	for _, tool := range []ToolDescriptor{
		{Name: "read", ReadOnly: true},
		{Name: "todo_write", ReadOnly: false},
		{Name: "plume.subagents/yield", ReadOnly: false},
	} {
		if AllowsTool(&strictEmpty, tool, sess) {
			t.Fatalf("strict empty AllowTools must reject %q", tool.Name)
		}
	}
}

func TestToolClassificationNamespacesMatchingAndStrictFilter(t *testing.T) {
	if got := LocalToolName("com.plumeai.code-index/LSP_Rename"); got != "lsp_rename" {
		t.Fatalf("LocalToolName plugin prefix mismatch: %q", got)
	}
	if got := LocalToolName("mcp__github__Create_Issue"); got != "create_issue" {
		t.Fatalf("LocalToolName mcp prefix mismatch: %q", got)
	}
	if !IsKnownReadOnlyTool("com.plumeai.code-index/lsp") || !IsKnownReadOnlyTool("com.plumeai.code-index/symbol") {
		t.Fatal("namespaced lsp and symbol should match known read-only table")
	}
	if !IsLocalFSReadOnlyTool("view_file") || IsLocalFSReadOnlyTool("web_search") {
		t.Fatal("IsLocalFSReadOnlyTool classification mismatch")
	}
	if !IsNestedDelegationTool("plume.subagents/task") || !IsNestedDelegationTool("stop_subagent") || IsNestedDelegationTool("read") {
		t.Fatal("IsNestedDelegationTool classification mismatch")
	}
	if !IsRiskyTool("bash_output", "job", false, false) || IsRiskyTool("read", "view", true, false) || IsRiskyTool("todo_write", "", false, false) {
		t.Fatal("IsRiskyTool classification mismatch")
	}

	// 带命名空间规则严禁误匹配无前缀或异命名空间同名工具；短名规则可匹配带前缀候选。
	if MatchesToolList([]string{"plume.custom/read_file"}, "read_file") {
		t.Fatal("qualified rule must not match unqualified candidate")
	}
	if MatchesToolList([]string{"plume.custom/read_file"}, "plume.other/read_file") {
		t.Fatal("qualified rule must not match different plugin namespace")
	}
	if !MatchesToolList([]string{"read_file"}, "plume.fs/read_file") {
		t.Fatal("short rule should match namespaced candidate")
	}
	if !MatchesToolList([]string{"delete_item"}, "mcp__srv__delete_item") {
		t.Fatal("short rule should match mcp tool local name")
	}
	if MatchesToolList([]string{"mcp__srv__delete_item"}, "mcp__other__delete_item") {
		t.Fatal("qualified mcp rule must not match other mcp server")
	}

	filtered := FilterStrictReadOnlyTools(
		[]string{"read", "todo_write", "yield", "write", "com.acme/unknown_tool", "grep"},
		[]string{"yield", "write"},
	)
	if !slices.Equal(filtered, []string{"read", "todo_write", "yield", "grep"}) {
		t.Fatalf("FilterStrictReadOnlyTools = %v, want [read todo_write yield grep]", filtered)
	}
}
