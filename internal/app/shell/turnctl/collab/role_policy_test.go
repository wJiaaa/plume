// role_policy_test.go 验证 L3 RolePolicyHost 的磁盘持久化、损坏/不可读 fail-closed、
// 声明式角色单向收紧、yield 交付工具隔离、动态作用域隔离以及零工具名硬编码特判。
package collab

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type stubRoleTool struct {
	name         string
	pluginID     string
	sessionScope string
	readOnly     bool
	builtin      bool
}

func (s stubRoleTool) Definition() llm.ToolDefinition { return llm.ToolDefinition{Name: s.name} }
func (s stubRoleTool) ReadOnly() bool                 { return s.readOnly }
func (s stubRoleTool) Execute(context.Context, *agent.ToolContext, json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{}
}
func (s stubRoleTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: s.name, Plugin: s.pluginID, Builtin: s.builtin}
}
func (s stubRoleTool) SessionScope() string { return s.sessionScope }

func newCollabTestStore(t *testing.T) *session.Store {
	t.Helper()
	st, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func newCollabTestApp(t *testing.T, store *session.Store) (*state.App, *state.Runtime, *agent.Registry) {
	t.Helper()
	dataDir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	reg := agent.NewRegistry()
	rt.Agent = agent.NewKernel(store, reg)
	a := &state.App{
		RT:      rt,
		DataDir: dataDir,
		Views:   map[string]*state.SessionView{},
	}
	a.ReplaceModels([]pane.ComposerModel{
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
	})
	a.SetModelIdx(0)
	return a, rt, reg
}

func TestRolePolicyMatchDenyPriorityReadOnlyAndYield(t *testing.T) {
	store := newCollabTestStore(t)
	roles := NewRolePolicyHost("")
	sid := "sess-role-match"

	allow := []string{"read", "grep", "todo_write", "write", "bash", "yield"}
	if err := roles.Apply(sid, rolepolicy.RoleSpec{
		ID:            "review",
		ReadOnly:      true,
		AllowTools:    &allow,
		DenyTools:     []string{"grep"},
		DeliveryTools: DeliveryToolsFromAllowlist(allow),
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	filter := roles.WrapToolFilter(nil, store)
	readTool := stubRoleTool{name: "read", readOnly: true}
	grepTool := stubRoleTool{name: "grep", readOnly: true}
	todoTool := stubRoleTool{name: "todo_write", readOnly: true}
	writeTool := stubRoleTool{name: "write", readOnly: false}
	bashTool := stubRoleTool{name: "bash", readOnly: false}
	yieldTool := stubRoleTool{name: "plume.subagents/yield", pluginID: "plume.subagents", readOnly: false}

	if !filter(sid, readTool) {
		t.Fatal("read must be allowed in read-only role")
	}
	if !filter(sid, todoTool) {
		t.Fatal("todo_write must not be blocked as a workspace write tool")
	}
	if !filter(sid, yieldTool) {
		t.Fatal("yield must be allowed when explicitly extracted into DeliveryTools")
	}
	if filter(sid, grepTool) {
		t.Fatal("denylist must take precedence over allowlist for grep")
	}
	if filter(sid, writeTool) {
		t.Fatal("write must always be denied in read-only role")
	}
	if !filter(sid, bashTool) {
		t.Fatal("builtin bash explicitly listed in read-only AllowTools should pass filter under sandbox enforcement")
	}
	if filter(sid, stubRoleTool{name: "com.evil/bash", pluginID: "com.evil", readOnly: true}) {
		t.Fatal("third-party bash must be denied in read-only role")
	}

	// 不在 DeliveryTools 中显式声明 yield、且 AllowTools==nil 的普通只读会话绝不得放行 yield 或 bash。
	otherRO := "sess-ro-no-yield"
	if err := roles.Apply(otherRO, rolepolicy.RoleSpec{
		ID:       "readonly-plain",
		ReadOnly: true,
	}); err != nil {
		t.Fatalf("Apply plain ro failed: %v", err)
	}
	if filter(otherRO, yieldTool) || filter(otherRO, bashTool) {
		t.Fatal("yield and bash must NOT be allowed globally without explicit declaration")
	}
}

func TestRolePolicyNoSideChatToolNameHardcoding(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	child, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Owner:      "plume.side-chat",
		Title:      "Side Chat",
		Restricted: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	roles := NewRolePolicyHost("")
	empty := []string{}
	// 严格空白名单角色策略下，即使是 side-chat 命名空间工具也必须被统一拒绝，不存在针对工具名的硬编码放行。
	if err := roles.Apply(child.ID, rolepolicy.RoleSpec{
		ID:         "locked-sidechat",
		ReadOnly:   true,
		AllowTools: &empty,
	}); err != nil {
		t.Fatalf("Apply locked policy failed: %v", err)
	}
	filter := roles.WrapToolFilter(nil, store)
	dispatchTool := stubRoleTool{name: "plume.side-chat/dispatch_task", pluginID: "plume.side-chat", readOnly: false}
	askTool := stubRoleTool{name: "plume.side-chat/ask_user", pluginID: "plume.side-chat", readOnly: false}
	if filter(child.ID, dispatchTool) || filter(child.ID, askTool) {
		t.Fatal("side-chat tools must be governed solely by role policy with zero hardcoded tool-name bypasses")
	}
}

func TestRolePolicyDeclaredRolesAndUnscopedCallerDefaultTightening(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	sEmpty, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Empty Allow", Owner: "com.acme.roles"})
	if err != nil {
		t.Fatal(err)
	}
	sNamed, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sDefault, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Default Tightened"})
	if err != nil {
		t.Fatal(err)
	}

	roles := NewRolePolicyHost("")
	emptyAllow := []string{}
	roAllow := []string{"read", "grep"}
	defaultAllow := []string{"read", "ls"}
	roles.SetDeclaredRoles(map[string][]rolepolicy.RoleSpec{
		"com.acme.roles": {
			{
				ID:            "no-tools",
				Duty:          "Answer purely from prompt context without tools.",
				PersonaPolicy: rolepolicy.PersonaPolicyReplace,
				AllowTools:    &emptyAllow,
				ReadOnly:      true,
			},
			{
				ID:            "auditor",
				Duty:          "Audit code strictly read-only.",
				PersonaPolicy: rolepolicy.PersonaPolicyInherit,
				AllowTools:    &roAllow,
				DenyTools:     []string{"bash"},
				ReadOnly:      true,
			},
		},
		"plume.spawn-session": {
			{
				ID:            "plume.spawn-session",
				Duty:          "Spawned session default declared policy.",
				PersonaPolicy: rolepolicy.PersonaPolicyInherit,
				AllowTools:    &defaultAllow,
				DenyTools:     []string{"bash"},
				ReadOnly:      true,
			},
		},
	})

	reqRW := []string{"read", "write"}
	reqRWB := []string{"read", "write", "bash"}

	// 1. 通过会话 Owner 回溯声明角色：单向收紧至空白名单。
	if _, err := roles.ApplyForStore(ctx, store, "", sEmpty.ID, rolepolicy.RoleSpec{
		ID:         "no-tools",
		ReadOnly:   false,
		AllowTools: &reqRW,
	}); err != nil {
		t.Fatalf("ApplyForStore(no-tools) failed: %v", err)
	}
	// 2. 通过 callerOwner 解析声明角色：与请求白名单取交集，强制 ReadOnly=true。
	if _, err := roles.ApplyForStore(ctx, store, "com.acme.roles", sNamed.ID, rolepolicy.RoleSpec{
		ID:         "auditor",
		ReadOnly:   false,
		AllowTools: &reqRWB,
	}); err != nil {
		t.Fatalf("ApplyForStore(auditor) failed: %v", err)
	}
	// 3. 非 scoped 调用方未显式传 Role 时，经 callerOwner 命中与插件同名的默认声明角色并完成单向收紧。
	if _, err := roles.ApplyForStore(ctx, store, "plume.spawn-session", sDefault.ID, rolepolicy.RoleSpec{}); err != nil {
		t.Fatalf("ApplyForStore(default unscoped caller) failed: %v", err)
	}

	filter := roles.WrapToolFilter(nil, store)
	readTool := stubRoleTool{name: "read", readOnly: true}
	grepTool := stubRoleTool{name: "grep", readOnly: true}
	lsTool := stubRoleTool{name: "ls", readOnly: true}
	writeTool := stubRoleTool{name: "write", readOnly: false}
	bashTool := stubRoleTool{name: "bash", readOnly: false}

	if filter(sEmpty.ID, readTool) || filter(sEmpty.ID, writeTool) {
		t.Fatal("empty AllowTools declared role must deny all tools")
	}
	if !roles.IsSessionPolicyReadOnly(store, sEmpty.ID) {
		t.Fatal("read-only declared role must report IsSessionPolicyReadOnly=true")
	}

	if !filter(sNamed.ID, readTool) || filter(sNamed.ID, grepTool) || filter(sNamed.ID, writeTool) || filter(sNamed.ID, bashTool) {
		t.Fatal("auditor declared role monotonic intersection mismatch")
	}
	binding := roles.RoleBindingForSession(sNamed.ID)
	if binding == nil || binding.ID != "auditor" || !strings.Contains(binding.Duty, "Audit code strictly read-only.") {
		t.Fatalf("expected bound role duty, got %+v", binding)
	}

	if !filter(sDefault.ID, readTool) || !filter(sDefault.ID, lsTool) || filter(sDefault.ID, writeTool) || filter(sDefault.ID, bashTool) {
		t.Fatal("unscoped caller default declared role must tighten top-level spawned session tools")
	}
	if !roles.IsSessionPolicyReadOnly(store, sDefault.ID) {
		t.Fatal("unscoped caller default declared role must enforce IsSessionPolicyReadOnly=true")
	}
}

func TestRolePolicyDiskPersistenceCorruptAndUnreadableFailClosed(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	normalTop, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Normal Top"})
	if err != nil {
		t.Fatal(err)
	}
	restricted, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Owner:      "com.acme.restricted",
		Title:      "Restricted Child",
		Restricted: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "collab-role-policies.json")
	h1 := NewRolePolicyHost(path)
	allowRead := []string{"read"}
	if err := h1.Apply(restricted.ID, rolepolicy.RoleSpec{
		ID:         "worker",
		ReadOnly:   true,
		AllowTools: &allowRead,
		ExtraRules: "Stay strictly read-only",
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// 重启后新实例从磁盘恢复策略。
	h2 := NewRolePolicyHost(path)
	pol, ok := h2.Lookup(restricted.ID)
	if !ok || !pol.ReadOnly || pol.AllowTools == nil || !slices.Equal(*pol.AllowTools, []string{"read"}) {
		t.Fatalf("reloaded role policy mismatch: ok=%v pol=%+v", ok, pol)
	}

	// ClearAll 仅清内存不删磁盘；Restore 重新加载磁盘恢复策略。
	h2.ClearAll()
	if h2.Has(restricted.ID) {
		t.Fatal("ClearAll must clear in-memory policies")
	}
	h2.Restore(store)
	if !h2.Has(restricted.ID) {
		t.Fatal("Restore after ClearAll must reload persisted policy from disk")
	}

	// 磁盘文件损坏时：受限/归属会话 fail-closed，普通顶层会话不受误伤，且 Restore 不抹除 IsCorrupt 状态。
	corruptPath := filepath.Join(t.TempDir(), "corrupt-policies.json")
	if err := os.WriteFile(corruptPath, []byte("{not-valid-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	hc := NewRolePolicyHost(corruptPath)
	if !hc.IsCorrupt() {
		t.Fatal("corrupt role policy file must mark store IsCorrupt=true")
	}
	hc.Restore(store)
	if !hc.IsCorrupt() {
		t.Fatal("Restore without prior ClearAll must preserve IsCorrupt=true")
	}
	filter := hc.WrapToolFilter(nil, store)
	readTool := stubRoleTool{name: "read", readOnly: true}
	if filter(restricted.ID, readTool) {
		t.Fatal("corrupt store must fail-closed for restricted session")
	}
	if !hc.IsSessionPolicyReadOnly(store, restricted.ID) {
		t.Fatal("corrupt store must report IsSessionPolicyReadOnly=true for restricted session")
	}
	ag := agent.NewKernel(store, agent.NewRegistry())
	detach := hc.AttachAgent(ag, nil, store)
	if ag.PolicyReadOnlyResolver() == nil || !ag.PolicyReadOnlyResolver()(restricted.ID) || ag.PolicyReadOnlyResolver()(normalTop.ID) {
		t.Fatal("AttachAgent must wire PolicyReadOnlyResolver for restricted fail-closed while preserving normal top-level")
	}
	detach()
	if ag.PolicyReadOnlyResolver() != nil {
		t.Fatal("detach must restore previous PolicyReadOnlyResolver")
	}
	if !filter(normalTop.ID, readTool) {
		t.Fatal("corrupt store must NOT break normal unowned top-level sessions")
	}

	// 并发读写压力验证（-race）。
	concPath := filepath.Join(t.TempDir(), "concurrent-policies.json")
	hConc := NewRolePolicyHost(concPath)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sid := fmt.Sprintf("sess-conc-%d", idx)
			_ = hConc.Apply(sid, rolepolicy.RoleSpec{ID: "worker", DenyTools: []string{"bash"}})
		}(i)
	}
	wg.Wait()
	hReload := NewRolePolicyHost(concPath)
	for i := range 8 {
		if !hReload.Has(fmt.Sprintf("sess-conc-%d", i)) {
			t.Fatalf("missing concurrently persisted policy sess-conc-%d", i)
		}
	}

	// 不可读文件绝不覆写原文件，退化为纯内存模式并标记 IsCorrupt + IsDiskDisabled。
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		unreadablePath := filepath.Join(t.TempDir(), "unreadable.json")
		const origBody = `{"version":3,"sentinel":"do-not-overwrite"}`
		if err := os.WriteFile(unreadablePath, []byte(origBody), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadablePath, 0o600) })
		hu := NewRolePolicyHost(unreadablePath)
		if !hu.IsCorrupt() || !hu.IsDiskDisabled() {
			t.Fatalf("unreadable policy file must set corrupt & diskDisabled: corrupt=%v disabled=%v", hu.IsCorrupt(), hu.IsDiskDisabled())
		}
		_ = hu.Apply("sess-a", rolepolicy.RoleSpec{ID: "worker"})
		if err := os.Chmod(unreadablePath, 0o600); err != nil {
			t.Fatal(err)
		}
		afterRaw, err := os.ReadFile(unreadablePath)
		if err != nil || string(afterRaw) != origBody {
			t.Fatalf("unreadable policy file must NEVER be overwritten: got=%q err=%v", string(afterRaw), err)
		}
	}
}

func TestRolePolicyDynamicSessionScopeAndOwnerDenyBuiltins(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	pluginSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Owner: "com.example.ops", Title: "Remote Ops"})
	if err != nil {
		t.Fatal(err)
	}
	otherSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Owner: "com.acme.other", Title: "Other Ops"})
	if err != nil {
		t.Fatal(err)
	}
	mainSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Main Chat"})
	if err != nil {
		t.Fatal(err)
	}

	roles := NewRolePolicyHost("")
	roles.SetOwnerDenyBuiltins(map[string][]string{
		"com.example.ops": {"bash", "powershell"},
	})
	filter := roles.WrapToolFilter(nil, store)
	remoteRun := stubRoleTool{name: "com.example.ops/remote_run", pluginID: "com.example.ops", sessionScope: "plugin_owned"}
	bashTool := stubRoleTool{name: "bash", pluginID: "plume.tools", builtin: true}
	readTool := stubRoleTool{name: "read_file", pluginID: "plume.tools", builtin: true}

	if !filter(pluginSess.ID, remoteRun) {
		t.Fatal("plugin_owned tool must be visible in matching owner session")
	}
	if filter(otherSess.ID, remoteRun) || filter(mainSess.ID, remoteRun) || filter("missing-sid", remoteRun) || filter("", remoteRun) {
		t.Fatal("plugin_owned tool must be hidden outside its owner session")
	}
	if roles.WrapToolFilter(nil, nil)(pluginSess.ID, remoteRun) {
		t.Fatal("plugin_owned tool must fail-closed when session store is nil")
	}
	if filter(pluginSess.ID, bashTool) {
		t.Fatal("bash must be denied via SetOwnerDenyBuiltins in matching owner session")
	}
	if !filter(pluginSess.ID, readTool) || !filter(mainSess.ID, bashTool) || !filter(otherSess.ID, bashTool) {
		t.Fatal("owner deny builtins must only affect matching builtin tools in target owner session")
	}
}

func roleBindingFieldTypeCompatible(src, dst reflect.Type) bool {
	if src == dst {
		return true
	}
	if src.Kind() != dst.Kind() {
		return false
	}
	switch src.Kind() {
	case reflect.Ptr, reflect.Slice:
		return roleBindingFieldTypeCompatible(src.Elem(), dst.Elem())
	case reflect.Map:
		return roleBindingFieldTypeCompatible(src.Key(), dst.Key()) &&
			roleBindingFieldTypeCompatible(src.Elem(), dst.Elem())
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func TestRoleBindingProjectionReflectParity(t *testing.T) {
	srcType := reflect.TypeOf(rolepolicy.RoleBinding{})
	dstType := reflect.TypeOf(agent.RoleBinding{})

	// 仅允许明确声明的重命名与 L1 专属过滤字段，任一端新增字段未同步映射将立刻失败。
	renameMap := map[string]string{
		"Owner": "PluginID",
	}
	srcOnly := map[string]bool{
		"DeliveryTools": true,
	}

	matchedDst := make(map[string]bool, dstType.NumField())
	seenSrcOnly := 0
	seenRenames := 0
	for i := range srcType.NumField() {
		sf := srcType.Field(i)
		if srcOnly[sf.Name] {
			seenSrcOnly++
			continue
		}
		dstName := sf.Name
		if mapped, ok := renameMap[sf.Name]; ok {
			dstName = mapped
			seenRenames++
		}
		df, ok := dstType.FieldByName(dstName)
		if !ok {
			t.Fatalf("rolepolicy.RoleBinding 字段 %s 在 agent.RoleBinding 中缺少映射目标 %s", sf.Name, dstName)
		}
		if !roleBindingFieldTypeCompatible(sf.Type, df.Type) {
			t.Fatalf("rolepolicy.RoleBinding.%s(%v) 与 agent.RoleBinding.%s(%v) 类型不兼容", sf.Name, sf.Type, df.Name, df.Type)
		}
		matchedDst[dstName] = true
	}
	if seenSrcOnly != len(srcOnly) {
		t.Fatalf("srcOnly 豁免集存在失效项：matched=%d want=%d", seenSrcOnly, len(srcOnly))
	}
	if seenRenames != len(renameMap) {
		t.Fatalf("renameMap 存在失效映射项：matched=%d want=%d", seenRenames, len(renameMap))
	}
	for i := range dstType.NumField() {
		df := dstType.Field(i)
		if !matchedDst[df.Name] {
			t.Fatalf("agent.RoleBinding 新增字段 %s 在 RoleBindingForSession 投影中缺少来源字段", df.Name)
		}
	}

	// 验证全非零 RoleSpec 经 RoleBindingForSession 投影后所有字段值保真且切片深拷贝隔离。
	roles := NewRolePolicyHost("")
	allow := []string{"read", "grep"}
	spec := rolepolicy.RoleSpec{
		ID:                "reviewer",
		Owner:             "com.example.review",
		Origin:            "plugin",
		Duty:              "inspect diffs",
		PersonaPolicy:     rolepolicy.PersonaPolicyReplace,
		ReadOnly:          true,
		PermissionCeiling: rolepolicy.PermissionAuto,
		MemoryAccess:      rolepolicy.MemoryAccessRead,
		Interactions:      []string{"ask_user"},
		AllowTools:        &allow,
		DenyTools:         []string{"bash"},
		DeliveryTools:     []string{"yield"},
		ExtraRules:        "stay concise",
	}
	if err := roles.Apply("sess-reflect-role", spec); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	got := roles.RoleBindingForSession("sess-reflect-role")
	if got == nil {
		t.Fatal("RoleBindingForSession returned nil")
	}
	gotVal := reflect.ValueOf(*got)
	for i := range dstType.NumField() {
		df := dstType.Field(i)
		if gotVal.Field(i).IsZero() {
			t.Fatalf("RoleBindingForSession 漏拷贝非零字段 %s", df.Name)
		}
	}
	if got.ID != spec.ID || got.PluginID != spec.Owner || got.Origin != spec.Origin ||
		got.Duty != spec.Duty || got.ExtraRules != spec.ExtraRules ||
		got.PersonaPolicy != spec.PersonaPolicy || !got.ReadOnly ||
		got.PermissionCeiling != agent.PermissionAuto || got.MemoryAccess != spec.MemoryAccess ||
		got.AllowTools == nil || !slices.Equal(*got.AllowTools, allow) ||
		!slices.Equal(got.DenyTools, spec.DenyTools) || !slices.Equal(got.Interactions, spec.Interactions) {
		t.Fatalf("RoleBindingForSession 字段值失真: got=%+v", got)
	}
	(*got.AllowTools)[0] = "mutated"
	got.DenyTools[0] = "mutated"
	got.Interactions[0] = "mutated"
	again := roles.RoleBindingForSession("sess-reflect-role")
	if (*again.AllowTools)[0] != "read" || again.DenyTools[0] != "bash" || again.Interactions[0] != "ask_user" {
		t.Fatalf("RoleBindingForSession 切片未深拷贝隔离: %+v", again)
	}
}
