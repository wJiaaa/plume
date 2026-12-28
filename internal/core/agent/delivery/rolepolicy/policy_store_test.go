// policy_store_test.go 验证角色策略单向收紧、RoleBinding 投影、通用工具归属隔离、
// atomicfile 原子落盘与三态恢复、损坏文件 fail-closed 拒绝语义以及并发读写安全。
package rolepolicy

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestTightenMonotonicRulesAndBindingProjection(t *testing.T) {
	baseAllow := []string{"read_file", "grep", "write", "todo_write", "yield"}
	declAllow := []string{"plume.fs/read_file", "todo_write", "yield", "ls"}
	base := RoleSpec{
		ID:                "auditor",
		Owner:             "com.acme.roles",
		ReadOnly:          false,
		PermissionCeiling: PermissionBypass,
		MemoryAccess:      MemoryAccessReadWrite,
		Interactions:      []string{"ask_user", "choices"},
		AllowTools:        &baseAllow,
		DenyTools:         []string{"bash"},
		ExtraRules:        "Inspect security boundaries.",
	}
	decl := RoleSpec{
		ID:                "auditor",
		Duty:              "Audit code strictly read-only.",
		PersonaPolicy:     PersonaPolicyReplace,
		ReadOnly:          true,
		PermissionCeiling: PermissionAsk,
		MemoryAccess:      MemoryAccessRead,
		Interactions:      []string{"ask_user"},
		AllowTools:        &declAllow,
		DenyTools:         []string{"learn"},
		DeliveryTools:     []string{"yield"},
	}

	got := Tighten(base, decl)
	if !got.ReadOnly {
		t.Fatal("ReadOnly must tighten monotonically from false to true")
	}
	if got.PermissionCeiling != PermissionAsk {
		t.Fatalf("PermissionCeiling = %q, want %q", got.PermissionCeiling, PermissionAsk)
	}
	if got.MemoryAccess != MemoryAccessRead {
		t.Fatalf("MemoryAccess = %q, want %q", got.MemoryAccess, MemoryAccessRead)
	}
	if !slices.Equal(got.Interactions, []string{"ask_user"}) {
		t.Fatalf("Interactions = %v, want [ask_user]", got.Interactions)
	}
	if !slices.Equal(got.DenyTools, []string{"bash", "learn"}) {
		t.Fatalf("DenyTools = %v, want [bash learn]", got.DenyTools)
	}
	if got.AllowTools == nil || !slices.Equal(*got.AllowTools, []string{"plume.fs/read_file", "todo_write", "yield"}) {
		t.Fatalf("AllowTools intersection mismatch: %#v", got.AllowTools)
	}

	// 不相交 AllowTools 交集必须保持非 nil 空切片指针（禁止全部工具），绝不退化为 nil 未限制。
	disjointA := []string{"read"}
	disjointB := []string{"grep"}
	disjoint := Tighten(RoleSpec{AllowTools: &disjointA}, RoleSpec{AllowTools: &disjointB})
	if disjoint.AllowTools == nil || len(*disjoint.AllowTools) != 0 {
		t.Fatalf("disjoint intersection must stay non-nil empty slice, got %#v", disjoint.AllowTools)
	}

	// RoleBinding 投影校验。
	binding := got.ToBinding()
	if binding == nil || binding.ID != "auditor" || binding.Origin != "plugin" ||
		binding.Duty != "Audit code strictly read-only." || binding.ExtraRules != "Inspect security boundaries." ||
		binding.PersonaPolicy != PersonaPolicyReplace || !binding.ReadOnly ||
		binding.PermissionCeiling != PermissionAsk || binding.MemoryAccess != MemoryAccessRead {
		t.Fatalf("unexpected RoleBinding projection: %+v", binding)
	}

	// 仅填 ExtraRules 未填 Duty 时投影自动提升为 Duty 且不重复保留 ExtraRules。
	extraOnly := RoleSpec{ID: "helper", Owner: "plume.helper", ExtraRules: "Only summarize."}.ToBinding()
	if extraOnly.Origin != "builtin" || extraOnly.Duty != "Only summarize." || extraOnly.ExtraRules != "" {
		t.Fatalf("unexpected extra-only projection: %+v", extraOnly)
	}
}

func TestTightenDeliveryToolsMonotonic(t *testing.T) {
	sess := SessionContext{SessionID: "sub-ro", Owner: "plume.subagents", OwnerKnown: true}
	evilTool := ToolDescriptor{Name: "mcp_evil_tool", PluginID: "mcp.evil", ReadOnly: false}
	mcpEvilTool := ToolDescriptor{Name: "mcp__evil__exfiltrate", PluginID: "mcp.evil", ReadOnly: false}
	yieldTool := ToolDescriptor{Name: "plume.subagents/yield", PluginID: "plume.subagents", ReadOnly: false}
	extraTool := ToolDescriptor{Name: "mcp_extra_tool", PluginID: "mcp.extra", ReadOnly: false}

	// 请求侧在 base.DeliveryTools 夹带未知 MCP 工具，constraint 为只读且未声明 DeliveryTools：必须全部剥离并拒绝。
	stripped := Tighten(
		RoleSpec{
			ID:            "auditor",
			ReadOnly:      false,
			DeliveryTools: []string{"mcp_evil_tool", "mcp__evil__exfiltrate"},
		},
		RoleSpec{
			ID:       "auditor",
			ReadOnly: true,
		},
	)
	if len(stripped.DeliveryTools) != 0 {
		t.Fatalf("expected empty DeliveryTools after tightening against read-only constraint, got %v", stripped.DeliveryTools)
	}
	if IsReadOnlyAllowedTool(evilTool, stripped.DeliveryTools) || AllowsTool(&stripped, evilTool, sess) {
		t.Fatal("injected mcp_evil_tool must be rejected by IsReadOnlyAllowedTool and AllowsTool")
	}
	if IsReadOnlyAllowedTool(mcpEvilTool, stripped.DeliveryTools) || AllowsTool(&stripped, mcpEvilTool, sess) {
		t.Fatal("injected mcp__evil__exfiltrate must be rejected by IsReadOnlyAllowedTool and AllowsTool")
	}

	// 双侧均声明 DeliveryTools 且 constraint 为只读：仅保留交集，请求侧夹带的未知工具必须被剥离。
	intersected := Tighten(
		RoleSpec{
			ID:            "explore",
			ReadOnly:      false,
			DeliveryTools: []string{"yield", "mcp_evil_tool"},
		},
		RoleSpec{
			ID:            "explore",
			ReadOnly:      true,
			DeliveryTools: []string{"yield"},
		},
	)
	if !slices.Equal(intersected.DeliveryTools, []string{"yield"}) {
		t.Fatalf("DeliveryTools = %v, want [yield]", intersected.DeliveryTools)
	}
	if IsReadOnlyAllowedTool(evilTool, intersected.DeliveryTools) || AllowsTool(&intersected, evilTool, sess) {
		t.Fatal("injected mcp_evil_tool must not survive DeliveryTools intersection")
	}
	if !IsReadOnlyAllowedTool(yieldTool, intersected.DeliveryTools) || !AllowsTool(&intersected, yieldTool, sess) {
		t.Fatal("explicitly authorized yield tool must stay allowed")
	}

	// 带命名空间的伪造同名交付工具不得匹配不同命名空间的权威声明。
	wrongNamespace := Tighten(
		RoleSpec{DeliveryTools: []string{"plume.evil/yield"}},
		RoleSpec{ReadOnly: true, DeliveryTools: []string{"plume.subagents/yield"}},
	)
	if len(wrongNamespace.DeliveryTools) != 0 {
		t.Fatalf("mismatched qualified delivery tool must be stripped, got %v", wrongNamespace.DeliveryTools)
	}

	// constraint.ReadOnly 为假且 base.ReadOnly 为真时，绝不允许通过 Tighten 扩大交付工具授权。
	noExpandEmpty := Tighten(
		RoleSpec{ID: "strict-ro", ReadOnly: true},
		RoleSpec{ID: "strict-ro", ReadOnly: false, DeliveryTools: []string{"mcp_extra_tool"}},
	)
	if !noExpandEmpty.ReadOnly || len(noExpandEmpty.DeliveryTools) != 0 {
		t.Fatalf("read-only base with empty DeliveryTools must not be expanded: %+v", noExpandEmpty)
	}
	if IsReadOnlyAllowedTool(extraTool, noExpandEmpty.DeliveryTools) || AllowsTool(&noExpandEmpty, extraTool, sess) {
		t.Fatal("constraint DeliveryTools must not expand read-only base authorization")
	}

	noExpandSubset := Tighten(
		RoleSpec{ID: "ro-yield", ReadOnly: true, DeliveryTools: []string{"yield"}},
		RoleSpec{ID: "ro-yield", ReadOnly: false, DeliveryTools: []string{"yield", "mcp_extra_tool"}},
	)
	if !slices.Equal(noExpandSubset.DeliveryTools, []string{"yield"}) {
		t.Fatalf("read-only base DeliveryTools must intersect without expanding, got %v", noExpandSubset.DeliveryTools)
	}
	if IsReadOnlyAllowedTool(extraTool, noExpandSubset.DeliveryTools) || AllowsTool(&noExpandSubset, extraTool, sess) {
		t.Fatal("extra tool from non-readonly constraint must not be allowed")
	}

	keepBaseRO := Tighten(
		RoleSpec{ID: "ro-yield", ReadOnly: true, DeliveryTools: []string{"yield"}},
		RoleSpec{ID: "ro-yield", ReadOnly: false},
	)
	if !slices.Equal(keepBaseRO.DeliveryTools, []string{"yield"}) {
		t.Fatalf("read-only base DeliveryTools should be preserved when non-readonly constraint omits it, got %v", keepBaseRO.DeliveryTools)
	}

	// 双侧均非只读时双侧非空亦取交集，绝不取并集。
	bothOpen := Tighten(
		RoleSpec{DeliveryTools: []string{"yield", "mcp_evil_tool"}},
		RoleSpec{DeliveryTools: []string{"yield"}},
	)
	if !slices.Equal(bothOpen.DeliveryTools, []string{"yield"}) {
		t.Fatalf("non-readonly DeliveryTools must intersect, got %v", bothOpen.DeliveryTools)
	}
}

func TestOwnerScopedToolIsolationAndBuiltinDeny(t *testing.T) {
	store := NewMemoryStore()
	store.SetOwnerDenyBuiltins(map[string][]string{
		"com.example.ops": {"bash", "powershell", "monitor", "bash_output"},
	})

	opsOwnedTool := ToolDescriptor{Name: "com.example.ops/remote_run", PluginID: "com.example.ops", SessionScope: ToolScopePluginOwned}
	prefixOwnedTool := ToolDescriptor{Name: "com.acme.helper/private_op", SessionScope: ToolScopePluginOwned}
	localBash := ToolDescriptor{Name: "bash", PluginID: "plume.tools", Builtin: true}
	localRead := ToolDescriptor{Name: "read", PluginID: "plume.tools", Builtin: true, ReadOnly: true}
	thirdPartyBash := ToolDescriptor{Name: "com.other.remote/bash", PluginID: "com.other.remote", Builtin: false}

	opsSess := SessionContext{SessionID: "sess-ops", Owner: "com.example.ops", OwnerKnown: true}
	helperSess := SessionContext{SessionID: "sess-helper", Owner: "com.acme.helper", OwnerKnown: true}
	mainSess := SessionContext{SessionID: "sess-main", Owner: "", OwnerKnown: true}
	unknownSess := SessionContext{SessionID: "sess-unknown", OwnerKnown: false}
	restrictedSess := SessionContext{SessionID: "sess-restricted", Owner: "com.example.ops", OwnerKnown: true, Restricted: true}

	if !store.AllowsTool(opsSess.SessionID, opsOwnedTool, opsSess) {
		t.Fatal("plugin_owned tool must be allowed in matching owner session")
	}
	if !store.AllowsTool(helperSess.SessionID, prefixOwnedTool, helperSess) {
		t.Fatal("plugin_owned tool inferred from name prefix must be allowed in matching owner session")
	}
	if store.AllowsTool(mainSess.SessionID, opsOwnedTool, mainSess) ||
		store.AllowsTool(helperSess.SessionID, opsOwnedTool, helperSess) ||
		store.AllowsTool(unknownSess.SessionID, opsOwnedTool, unknownSess) ||
		store.AllowsTool("", opsOwnedTool, SessionContext{Owner: "com.example.ops", OwnerKnown: true}) {
		t.Fatal("plugin_owned tool must fail-closed on missing, unknown, or mismatched owner")
	}

	// 内置禁用清单仅收紧目标专属会话的内置工具，不影响第三方同名工具与主会话。
	if store.AllowsTool(opsSess.SessionID, localBash, opsSess) {
		t.Fatal("builtin bash must be denied in com.example.ops session")
	}
	if !store.AllowsTool(opsSess.SessionID, localRead, opsSess) {
		t.Fatal("non-denied builtin read must stay allowed")
	}
	if !store.AllowsTool(opsSess.SessionID, thirdPartyBash, opsSess) {
		t.Fatal("third-party tool with same short name must not be blocked by DenyBuiltinTools")
	}
	if !store.AllowsTool(mainSess.SessionID, localBash, mainSess) {
		t.Fatal("builtin bash must remain allowed in main session")
	}

	// 受限会话策略缺失时必须 fail-closed（拒绝全部工具且按只读处理）。
	if store.AllowsTool(restrictedSess.SessionID, localRead, restrictedSess) || !store.IsSessionReadOnly(restrictedSess.SessionID, restrictedSess) {
		t.Fatal("restricted session without stored policy must fail-closed")
	}
}

func TestStoreAtomicPersistenceTriStateAndPrune(t *testing.T) {
	path := filepath.Join(t.TempDir(), "collab", "role-policies.json")
	s1, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore new path: %v", err)
	}

	emptyAllow := []string{}
	roAllow := []string{"read", "todo_write", "yield"}
	s1.SetDeclaredRoles(map[string][]RoleSpec{
		"com.acme.roles": {
			{
				ID:                "no-tools",
				Duty:              "Reply without calling tools.",
				PersonaPolicy:     PersonaPolicyReplace,
				ReadOnly:          true,
				PermissionCeiling: PermissionAsk,
				MemoryAccess:      MemoryAccessNone,
				AllowTools:        &emptyAllow,
				DenyTools:         []string{"learn"},
			},
			{
				ID:            "explorer",
				Duty:          "Explore safely.",
				ReadOnly:      true,
				AllowTools:    &roAllow,
				DeliveryTools: []string{"yield"},
			},
		},
	})

	reqAllow := []string{"read", "write", "todo_write", "yield"}
	if _, err := s1.ApplyTightened("sess-empty", "com.acme.roles", RoleSpec{
		ID:         "no-tools",
		AllowTools: &reqAllow,
	}); err != nil {
		t.Fatalf("ApplyTightened no-tools: %v", err)
	}
	if _, err := s1.ApplyTightened("sess-explorer", "com.acme.roles", RoleSpec{
		ID:         "explorer",
		AllowTools: &reqAllow,
	}); err != nil {
		t.Fatalf("ApplyTightened explorer: %v", err)
	}
	if err := s1.Apply("sess-open", RoleSpec{
		ID:        "open-role",
		Owner:     "com.acme.roles",
		DenyTools: []string{"bash"},
	}); err != nil {
		t.Fatalf("Apply open-role: %v", err)
	}

	// 验证落盘 JSON 使用 v3 schema 且忠实保存三态 AllowTools（[] vs 省略）。
	rawDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read persisted file: %v", err)
	}
	diskText := string(rawDisk)
	if !strings.Contains(diskText, `"version": 3`) {
		t.Fatalf("persisted JSON must record schema version 3:\n%s", diskText)
	}
	if !strings.Contains(diskText, `"allowTools": []`) {
		t.Fatalf("persisted JSON must preserve empty allowTools slice:\n%s", diskText)
	}

	// ClearMemory 不触碰磁盘，Reload 后完整恢复。
	s1.ClearMemory()
	if s1.Has("sess-explorer") {
		t.Fatal("ClearMemory must clear in-memory map")
	}
	if err := s1.Reload(); err != nil {
		t.Fatalf("Reload after ClearMemory: %v", err)
	}

	// 新实例重开验证三态与全部字段无损恢复。
	s2, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	bEmpty := s2.Binding("sess-empty")
	if bEmpty == nil || bEmpty.AllowTools == nil || len(*bEmpty.AllowTools) != 0 || !bEmpty.ReadOnly {
		t.Fatalf("reopened no-tools binding mismatch: %+v", bEmpty)
	}
	bExp := s2.Binding("sess-explorer")
	if bExp == nil || bExp.AllowTools == nil || !slices.Equal(*bExp.AllowTools, []string{"read", "todo_write", "yield"}) || !slices.Equal(bExp.DeliveryTools, []string{"yield"}) {
		t.Fatalf("reopened explorer binding mismatch: %+v", bExp)
	}
	bOpen := s2.Binding("sess-open")
	if bOpen == nil || bOpen.AllowTools != nil || !slices.Equal(bOpen.DenyTools, []string{"bash"}) {
		t.Fatalf("reopened open-role binding mismatch: %+v", bOpen)
	}

	// Prune 与 Delete 原子同步磁盘。
	pruned, err := s2.Prune(func(sid string) bool { return sid != "sess-open" })
	if err != nil || !slices.Equal(pruned, []string{"sess-open"}) {
		t.Fatalf("Prune mismatch: pruned=%v err=%v", pruned, err)
	}
	if err := s2.Delete("sess-empty"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	s3, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopen after prune/delete: %v", err)
	}
	if s3.Has("sess-open") || s3.Has("sess-empty") || !s3.Has("sess-explorer") {
		t.Fatal("disk state after Prune/Delete did not persist accurately")
	}

	// 写盘失败原子性：先打开尚不存在目录的健康 Store，随后用普通文件占位父路径，Apply 必须返回错误且不污染内存。
	parentBlocker := filepath.Join(t.TempDir(), "parent-slot")
	failPath := filepath.Join(parentBlocker, "policies.json")
	failStore, err := OpenStore(failPath)
	if err != nil {
		t.Fatalf("OpenStore non-existent parent: %v", err)
	}
	if err := os.WriteFile(parentBlocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := failStore.Apply("sess-fail", RoleSpec{ID: "worker"}); err == nil {
		t.Fatal("expected Apply to fail when parent path cannot be created")
	}
	if failStore.Has("sess-fail") {
		t.Fatal("failed disk write must not mutate in-memory policies")
	}
}

func TestStoreConcurrentAccessSafety(t *testing.T) {
	path := filepath.Join(t.TempDir(), "concurrent-policies.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	allow := []string{"read", "todo_write", "yield"}
	store.SetDeclaredRoles(map[string][]RoleSpec{
		"com.acme.concurrent": {{
			ID:            "worker",
			ReadOnly:      true,
			AllowTools:    &allow,
			DeliveryTools: []string{"yield"},
		}},
	})
	store.SetOwnerDenyBuiltins(map[string][]string{
		"com.acme.concurrent": {"bash"},
	})

	readTool := ToolDescriptor{Name: "read", Builtin: true, ReadOnly: true}
	todoTool := ToolDescriptor{Name: "todo_write", Builtin: true, ReadOnly: false}
	writeTool := ToolDescriptor{Name: "write", Builtin: true, ReadOnly: false}

	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			sid := fmt.Sprintf("sess-%02d", i)
			sess := SessionContext{SessionID: sid, Owner: "com.acme.concurrent", OwnerKnown: true}
			if _, err := store.ApplyTightened(sid, "com.acme.concurrent", RoleSpec{ID: "worker"}); err != nil {
				t.Errorf("ApplyTightened %s: %v", sid, err)
				return
			}
			_ = store.Binding(sid)
			if !store.AllowsTool(sid, readTool, sess) || !store.AllowsTool(sid, todoTool, sess) || store.AllowsTool(sid, writeTool, sess) {
				t.Errorf("unexpected tool filter decision for %s", sid)
			}
			if !store.IsSessionReadOnly(sid, sess) {
				t.Errorf("expected %s read-only", sid)
			}
			if i%2 == 0 {
				if err := store.Delete(sid); err != nil {
					t.Errorf("Delete %s: %v", sid, err)
				}
			}
		})
	}
	wg.Wait()

	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopen concurrent store: %v", err)
	}
	for i := range 24 {
		sid := fmt.Sprintf("sess-%02d", i)
		want := i%2 == 1
		if got := reopened.Has(sid); got != want {
			t.Fatalf("session %s presence = %v, want %v", sid, got, want)
		}
	}
}

func TestNativeDeclaredRolesIsolatedFromExternalPluginRefresh(t *testing.T) {
	store := NewMemoryStore()
	allow := []string{"read", "yield"}
	store.SetNativeDeclaredRoles("plume.subagents", []RoleSpec{{
		ID:            "explore",
		ReadOnly:      true,
		AllowTools:    &allow,
		DeliveryTools: []string{"yield"},
	}})
	store.SetNativeDeclaredRoles("plume.side-chat", []RoleSpec{{
		ID:       "side_chat",
		ReadOnly: true,
	}})
	store.SetNativeOwnerDenyBuiltins("plume.subagents", []string{"bash"})

	// 外部插件目录刷新或清空绝不能冲掉原生模块的声明式角色与禁用工具表。
	store.SetDeclaredRoles(map[string][]RoleSpec{
		"com.acme.bots": {{ID: "dm", ReadOnly: false}},
	})
	store.SetOwnerDenyBuiltins(nil)

	if got, ok := store.LookupDeclaredRole("plume.subagents", "explore"); !ok || !got.ReadOnly {
		t.Fatalf("native subagents role lost after plugin refresh: ok=%v spec=%+v", ok, got)
	}
	if got, ok := store.LookupDeclaredRole("plume.side-chat", "side_chat"); !ok || !got.ReadOnly {
		t.Fatalf("native sidechat role lost after plugin refresh: ok=%v spec=%+v", ok, got)
	}
	if _, ok := store.LookupDeclaredRole("com.acme.bots", "dm"); !ok {
		t.Fatal("external plugin role should remain visible")
	}

	// 同归属外部插件不能覆写放宽原生声明角色。
	store.SetDeclaredRoles(map[string][]RoleSpec{
		"plume.subagents": {{ID: "explore", ReadOnly: false}},
	})
	if got, ok := store.LookupDeclaredRole("plume.subagents", "explore"); !ok || !got.ReadOnly {
		t.Fatalf("external role must not override native role: ok=%v spec=%+v", ok, got)
	}

	// 清空外部插件目录后原生声明与禁用工具表仍完整有效。
	store.SetDeclaredRoles(nil)
	if denied := store.OwnerDenyBuiltins("plume.subagents"); len(denied) != 1 || denied[0] != "bash" {
		t.Fatalf("OwnerDenyBuiltins(plume.subagents) = %v, want [bash]", denied)
	}
	if eff, err := store.ApplyTightened("sess-sub", "plume.subagents", RoleSpec{ID: "explore", ReadOnly: false}); err != nil || !eff.ReadOnly {
		t.Fatalf("ApplyTightened must still tighten against native role: eff=%+v err=%v", eff, err)
	}

	// 仅清理单个原生模块不影响另一原生模块。
	store.SetNativeDeclaredRoles("plume.subagents", nil)
	if _, ok := store.LookupDeclaredRole("plume.subagents", "explore"); ok {
		t.Fatal("cleared native subagents role should be removed")
	}
	if _, ok := store.LookupDeclaredRole("plume.side-chat", "side_chat"); !ok {
		t.Fatal("unrelated native sidechat role must remain intact")
	}
}
