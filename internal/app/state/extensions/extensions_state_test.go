// extensions_state_test.go 单元测试扩展共享状态包：活动栏切换、三类独立搜索互不串扰、
// 内置技能常驻隐藏、MCP 机密变量保护、Elicitation 校验、工作树独立待审核钩子与 500 条运行记录裁剪。
package extensions

import (
	"fmt"
	"testing"

	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
)

func TestSidebarNavAndIndependentHubSearchQueries(t *testing.T) {
	var nav SidebarNavState
	if !nav.IsChats() || nav.IsExtensions() {
		t.Fatalf("默认应处于对话页，got=%q", nav.Page())
	}

	var hub HubState
	hub.EnsureInit()
	if hub.ActiveTab != TabPlugins || NormalizeHubTab("") != TabPlugins {
		t.Fatalf("扩展中心默认分类页签应为 TabPlugins，active=%q norm=%q", hub.ActiveTab, NormalizeHubTab(""))
	}
	var nilHub *HubState
	if nilCrumbs := nilHub.Breadcrumbs("插件市场", "插件", ""); len(nilCrumbs) != 2 || nilCrumbs[1].TargetTab != TabPlugins {
		t.Fatalf("空状态默认面包屑目标页签应为 TabPlugins，got=%+v", nilCrumbs)
	}
	nav.OpenExtensions(&hub, TabConnectors)
	if !nav.IsExtensions() || hub.ActiveTab != TabConnectors {
		t.Fatalf("应切换到扩展连接器页，page=%q tab=%q", nav.Page(), hub.ActiveTab)
	}

	// 三类独立搜索词互不串扰
	hub.SetQuery(TabSkills, "code-review")
	hub.SetQuery(TabConnectors, "github")
	hub.SetQuery(TabPlugins, "figma")

	hub.SetTab(TabSkills)
	hub.SkillsFocusField = SearchFocusTag(TabSkills)
	hub.SetTab(TabConnectors)
	if hub.SkillsFocusField != "" {
		t.Fatal("切页时应清空旧页签搜索框 FocusBind 焦点")
	}
	if hub.QueryFor(TabSkills) != "code-review" || hub.QueryFor(TabConnectors) != "github" || hub.QueryFor(TabPlugins) != "figma" {
		t.Fatalf("三类搜索词应完全独立保留：skills=%q connectors=%q plugins=%q",
			hub.QueryFor(TabSkills), hub.QueryFor(TabConnectors), hub.QueryFor(TabPlugins))
	}

	// 合集下钻面包屑生成与离开技能页自动退出下钻
	hub.EnterCollection("plugin-alpha")
	crumbs := hub.Breadcrumbs("扩展", "技能", "Alpha 技能集")
	if len(crumbs) != 3 || crumbs[2].DrillCollectionID != "plugin-alpha" || crumbs[2].Label != "Alpha 技能集" {
		t.Fatalf("合集下钻面包屑不符合预期：%+v", crumbs)
	}
	hub.SetTab(TabPlugins)
	if hub.DrillCollectionID != "" {
		t.Fatalf("切离技能页应退出合集下钻，got=%q", hub.DrillCollectionID)
	}
}

func TestBuiltinSkillsHiddenAndFilters(t *testing.T) {
	res := skills.SkillLoadResult{
		Skills: []skills.Skill{
			{Name: "builtin-browser", Description: "内置浏览器技能", Builtin: true, Collection: "builtin:browser", Enabled: true},
			{Name: "git-commit", Description: "生成规范提交信息", Collection: "user-plume", Enabled: true},
			{Name: "sql-audit", Description: "检查 SQL 慢查询", Collection: "plugin-db", Enabled: false},
		},
		Collections: []skills.CollectionSummary{
			{ID: "builtin:browser", Label: "内置浏览器", Builtin: true, Total: 1},
			{ID: "user-plume", Label: "个人技能", Total: 1, EnabledCnt: 1, AllEnabled: true},
			{ID: "plugin-db", Label: "数据库插件", Total: 1, EnabledCnt: 0, AllEnabled: false},
		},
	}

	visible := VisibleSkills(res, "")
	if len(visible) != 2 {
		t.Fatalf("内置技能应常驻隐藏，仅剩 2 条可见技能，got=%d", len(visible))
	}
	for _, s := range visible {
		if s.Builtin || s.Name == "builtin-browser" {
			t.Fatalf("内置技能绝不应出现在可见列表：%q", s.Name)
		}
	}

	cols := VisibleCollections(res, "")
	if len(cols) != 2 {
		t.Fatalf("内置合集应隐藏，仅剩 2 个合集，got=%d", len(cols))
	}

	filtered := VisibleSkills(res, "sql")
	if len(filtered) != 1 || filtered[0].Name != "sql-audit" {
		t.Fatalf("按查询词筛选技能失败：%+v", filtered)
	}

	// 验证插件配置段预留提取与独立搜索
	enabledTrue := true
	entries := PluginEntriesFromConfig(mcp.ConfigFile{
		Plugins: map[string]mcp.PluginServerState{
			"acme.figma":  {Enabled: &enabledTrue, Env: map[string]string{"FIGMA_TOKEN": "xxx"}},
			"acme.linear": {Env: map[string]string{"LINEAR_KEY": "yyy"}},
		},
	})
	if len(entries) != 2 || entries[0].PluginID != "acme.figma" || entries[0].EnvCount != 1 {
		t.Fatalf("插件配置段提取不符合预期：%+v", entries)
	}
	if matched := FilterPlugins(entries, "linear"); len(matched) != 1 || matched[0].PluginID != "acme.linear" {
		t.Fatalf("插件预留搜索过滤失败：%+v", matched)
	}
}

func TestServerEditorPreservesUnchangedSecrets(t *testing.T) {
	var ed ServerEditorState
	cfg := mcp.ServerConfig{
		ID:            "srv-1",
		Name:          "GitHub",
		Transport:     mcp.TransportStdio,
		Command:       "npx",
		Args:          []string{"-y", "@modelcontextprotocol/server-github"},
		Pinned:        true,
		PerSession:    true,
		TrustReadOnly: true,
	}
	views := []mcp.VarView{
		{Name: "GITHUB_TOKEN", Secret: true, Filled: true},
		{Name: "LOG_LEVEL", Value: "info", Secret: false, Filled: true},
	}
	ed.OpenEdit(cfg, views)
	if code := ed.ValidateCode(); code != "" {
		t.Fatalf("有效配置校验不应失败，code=%q", code)
	}
	draft := ed.BuildDraft()
	if !draft.Pinned || !draft.PerSession || !draft.TrustReadOnly {
		t.Fatalf("常驻/每会话独立/只读信任标记未保留：%+v", draft)
	}
	if len(draft.Vars) != 2 || draft.Vars[0].Value != nil {
		t.Fatalf("未修改的已保存机密项应传 nil 以沿用旧密文，got=%+v", draft.Vars)
	}
	if draft.Vars[1].Value == nil || *draft.Vars[1].Value != "info" {
		t.Fatalf("非机密项值应保留明文，got=%+v", draft.Vars[1])
	}

	// 用户手动修改机密值后应传递新值
	ed.MarkVarValueChanged(0, "ghp_new_secret")
	draft2 := ed.BuildDraft()
	if draft2.Vars[0].Value == nil || *draft2.Vars[0].Value != "ghp_new_secret" {
		t.Fatalf("修改后的机密项应传递新值，got=%+v", draft2.Vars[0])
	}

	// 非法 URL 校验
	ed.OpenNew(store.ScopeUser)
	ed.Name = "Remote"
	ed.Transport = mcp.TransportHTTP
	ed.URL = "ftp://invalid"
	if code := ed.ValidateCode(); code != "badUrl" {
		t.Fatalf("非法 HTTP URL 应返回 badUrl，got=%q", code)
	}
}

func TestElicitationValidationAndThreeExits(t *testing.T) {
	minVal := float64(1)
	maxVal := float64(10)
	var st ElicitationState
	st.Open(mcp.ElicitContext{
		ServerID:   "srv-db",
		ServerName: "Postgres",
		SessionID:  "s1",
		Request: content.FormRequest{
			Message: "请填写查询参数",
			Fields: []content.FormField{
				{Name: "env", Label: "环境", Type: "string", Required: true, Options: []content.FormOption{{Value: "prod", Label: "生产"}, {Value: "staging", Label: "预发"}}},
				{Name: "limit", Label: "条数", Type: "integer", Required: true, Minimum: &minVal, Maximum: &maxVal},
				{Name: "dryRun", Label: "仅预览", Type: "boolean", Default: true},
			},
		},
	}, 2, nil)

	// 必填缺失 -> 拦截
	if _, ok := st.TryAccept(); ok {
		t.Fatal("缺少必填字段时不应允许提交")
	}
	if st.Errors["env"] != "required" || st.Errors["limit"] != "required" {
		t.Fatalf("缺少必填字段校验错误不正确：%+v", st.Errors)
	}

	// 数字非整数 -> 拦截
	st.SetOption("env", "prod")
	st.SetTextDraft("limit", "3.5")
	if _, ok := st.TryAccept(); ok {
		t.Fatal("integer 字段填入小数不应通过")
	}
	if st.Errors["limit"] != "type" {
		t.Fatalf("非整数应报 type 错误，got=%+v", st.Errors)
	}

	// 合法值 -> accept
	st.SetTextDraft("limit", "5")
	ans, ok := st.TryAccept()
	if !ok || ans.Action != mcp.ElicitAccept {
		t.Fatalf("合法输入应通过并返回 accept，ok=%v ans=%+v errs=%+v", ok, ans, st.Errors)
	}
	if ans.Content["env"] != "prod" || ans.Content["limit"] != int64(5) || ans.Content["dryRun"] != true {
		t.Fatalf("规范化表单结果不符合预期：%+v", ans.Content)
	}
	if st.DeclineAnswer().Action != mcp.ElicitDecline || st.CancelAnswer().Action != mcp.ElicitCancel {
		t.Fatal("拒绝与取消出口动作码必须分别对应 decline 与 cancel")
	}
}

func TestPendingHooksWorktreeIsolationAnd500RunsCap(t *testing.T) {
	var ph PendingHooksState
	hookA := hooks.ResolvedHook{Event: hooks.EventPreToolUse, Fingerprint: "fp-a", Trust: hooks.TrustPending}
	hookB := hooks.ResolvedHook{Event: hooks.EventStop, Fingerprint: "fp-b", Trust: hooks.TrustPending}

	ph.SyncWorkspace("/repo/main", "/repo/main/.plume/config.json", []hooks.ResolvedHook{hookA, hookB})
	ph.OpenDialog()
	if !ph.DialogOpen || len(ph.SelectedFingerprints()) != 2 {
		t.Fatalf("打开弹窗默认应全选 2 条待审核钩子，got=%v", ph.SelectedFingerprints())
	}

	// 切换到独立 worktree：必须重置弹窗与勾选态，绝不串联主仓勾选
	ph.SyncWorkspace("/repo/wt-feature", "/repo/wt-feature/.plume/config.json", []hooks.ResolvedHook{hookA})
	if ph.DialogOpen || len(ph.SelectedFingerprints()) != 0 {
		t.Fatalf("切换工作树必须独立重置弹窗与勾选态：open=%v sel=%v", ph.DialogOpen, ph.SelectedFingerprints())
	}

	// 500 条运行记录按会话精确过滤、裁剪与倒序筛选
	var runs HookRunsModalState
	runs.Show("s1")
	all := make([]hooks.RunRecord, 0, 560)
	for i := range 550 {
		st := hooks.RunStatusOK
		if i == 549 {
			st = hooks.RunStatusBlocked
		}
		all = append(all, hooks.RunRecord{
			ID:        fmt.Sprintf("hk-%03d", i),
			SessionID: "s1",
			Event:     hooks.EventPreToolUse,
			Command:   fmt.Sprintf("cmd-%03d", i),
			Status:    st,
		})
	}
	// 混入其他会话与空会话记录，绝不可串显到 s1 列表或计数。
	all = append(all,
		hooks.RunRecord{ID: "hk-other", SessionID: "s2", Event: hooks.EventPreToolUse, Command: "other-cmd", Status: hooks.RunStatusBlocked},
		hooks.RunRecord{ID: "hk-empty", SessionID: "", Event: hooks.EventPreToolUse, Command: "empty-cmd", Status: hooks.RunStatusBlocked},
	)
	if gotScoped := runs.ScopedCount(all); gotScoped != MaxHookRunRecords {
		t.Fatalf("按会话过滤并裁剪后的总数应为 500，got=%d", gotScoped)
	}
	filtered := runs.FilteredRecords(all)
	if len(filtered) != MaxHookRunRecords {
		t.Fatalf("运行记录最多保留 500 条，got=%d", len(filtered))
	}
	if filtered[0].ID != "hk-549" || filtered[len(filtered)-1].ID != "hk-050" {
		t.Fatalf("应保留 s1 最新 500 条并倒序展示，first=%q last=%q", filtered[0].ID, filtered[len(filtered)-1].ID)
	}
	runs.FilterStatus = hooks.RunStatusBlocked
	blocked := runs.FilteredRecords(all)
	if len(blocked) != 1 || blocked[0].ID != "hk-549" {
		t.Fatalf("按状态筛选应仅命中 s1 记录，got=%+v", blocked)
	}

	// 记忆文件时间戳兼容秒与毫秒
	var mem MemoryPreviewState
	mem.Show(memory.MemoryFileRef{Kind: "learned", Path: "/tmp/learned.md", LastPromptedAt: 1700000000000}, "", "hello")
	if mem.LastPromptedTime().Unix() != 1700000000 {
		t.Fatalf("毫秒时间戳解析错误：%v", mem.LastPromptedTime())
	}
}

func TestElicitationFIFOQueueCancelByTokenAndSessionCleanup(t *testing.T) {
	var st ElicitationState
	resolved := map[string]mcp.ElicitAction{}

	mkReq := func(srv, sid, msg string) mcp.ElicitContext {
		return mcp.ElicitContext{
			ServerID:   srv,
			ServerName: srv,
			SessionID:  sid,
			Request: content.FormRequest{
				Message: msg,
				Fields:  []content.FormField{{Name: "note", Label: "备注", Type: "string"}},
			},
		}
	}

	tok1 := st.Enqueue(mkReq("srv-1", "s1", "req-1"), func(ans mcp.ElicitAnswer) error {
		resolved["req-1"] = ans.Action
		return nil
	})
	tok2 := st.Enqueue(mkReq("srv-2", "s1", "req-2"), func(ans mcp.ElicitAnswer) error {
		resolved["req-2"] = ans.Action
		return nil
	})
	tok3 := st.Enqueue(mkReq("srv-3", "s2", "req-3"), func(ans mcp.ElicitAnswer) error {
		resolved["req-3"] = ans.Action
		return nil
	})
	tok4 := st.Enqueue(mkReq("srv-4", "s1", "req-4"), func(ans mcp.ElicitAnswer) error {
		resolved["req-4"] = ans.Action
		return nil
	})

	if st.Active == nil || st.Active.ServerID != "srv-1" || st.ActiveToken() != tok1 {
		t.Fatalf("首个 Enqueue 应立即激活且绝不被后续请求覆写：active=%+v tok=%d want=%d", st.Active, st.ActiveToken(), tok1)
	}
	if st.QueuedCount != 3 || st.QueueLen() != 3 {
		t.Fatalf("后续 3 条应压入 FIFO 队列并准确反映 QueuedCount：queued=%d len=%d", st.QueuedCount, st.QueueLen())
	}

	// 1. 取消队列中项 tok2：不影响正在填写的 srv-1，仅队列长度减 1。
	if !st.CancelByToken(tok2) {
		t.Fatal("CancelByToken(tok2) 应成功移除排队项")
	}
	if st.Active == nil || st.Active.ServerID != "srv-1" || st.QueuedCount != 2 {
		t.Fatalf("取消排队项不应干扰当前活跃项：active=%+v queued=%d", st.Active, st.QueuedCount)
	}

	// 2. 取消当前活跃项 srv-1（按 serverID+sessionID）：自动出队激活下一条 srv-3。
	if !st.CancelRequest("srv-1", "s1") {
		t.Fatal("CancelRequest(srv-1, s1) 应取消当前活跃项")
	}
	if st.Active == nil || st.Active.ServerID != "srv-3" || st.ActiveToken() != tok3 || st.QueuedCount != 1 {
		t.Fatalf("取消活跃项后应按 FIFO 自动激活 srv-3：active=%+v tok=%d queued=%d", st.Active, st.ActiveToken(), st.QueuedCount)
	}

	// 3. CancelSession("s1") 取消队中属于 s1 的 srv-4 并回调 cancel 唤醒，同时不影响活跃的 s2。
	if n := st.CancelSession("s1"); n != 1 {
		t.Fatalf("CancelSession(s1) 应取消 1 条排队项，got=%d", n)
	}
	if resolved["req-4"] != mcp.ElicitCancel {
		t.Fatalf("CancelSession 应以 ElicitCancel 回调防协程挂死，got=%+v", resolved)
	}
	if st.Active == nil || st.Active.ServerID != "srv-3" || st.QueuedCount != 0 {
		t.Fatalf("CancelSession(s1) 不应影响 s2 的活跃请求：active=%+v queued=%d", st.Active, st.QueuedCount)
	}
	_ = tok4

	// 4. 关闭最后一条 srv-3 后应清空状态。
	st.Close()
	if st.Active != nil || st.ActiveToken() != 0 || st.QueuedCount != 0 {
		t.Fatalf("队列清空后应完全重置状态：active=%+v tok=%d queued=%d", st.Active, st.ActiveToken(), st.QueuedCount)
	}
}

func TestScrollStateAndElementHandlesSafeInit(t *testing.T) {
	var elicit ElicitationState
	h1 := elicit.HandleFor("env")
	if h1 == nil || elicit.HandleFor("env") != h1 {
		t.Fatal("ElicitationState.HandleFor 应惰性创建并复用同一 *ui.Element 槽位")
	}
	if sc := elicit.ScrollState(); sc == nil || elicit.Scroll != sc || sc.Y() != 0 {
		t.Fatal("ElicitationState.ScrollState 应安全返回非 nil 实例")
	}
	elicit.Close()
	if elicit.Scroll == nil || elicit.Scroll.Y() != 0 {
		t.Fatal("ElicitationState.Close 应安全复位 Scroll")
	}

	var ph PendingHooksState
	ph.SyncWorkspace("/repo/a", "/repo/a/.plume/config.json", nil)
	if ph.Scroll == nil || ph.ScrollState() != ph.Scroll || ph.Scroll.Y() != 0 {
		t.Fatal("PendingHooksState.SyncWorkspace 与 ScrollState 应安全初始化")
	}

	var runs HookRunsModalState
	runs.Show("s1")
	if runs.Scroll == nil || runs.ScrollState() != runs.Scroll || runs.Scroll.Y() != 0 {
		t.Fatal("HookRunsModalState.Show 与 ScrollState 应安全初始化")
	}

	var hub HubState
	if hub.SearchHandleFor(TabSkills) != &hub.SkillsSearchHandle ||
		hub.SearchHandleFor(TabConnectors) != &hub.ConnectorsSearchHandle ||
		hub.SearchHandleFor(TabPlugins) != &hub.PluginsSearchHandle {
		t.Fatal("SearchHandleFor 应按页签返回对应 *ui.Element 字段地址")
	}
	hub.SetTab(TabConnectors)
	hub.EnterCollection("c1")
	hub.ExitCollection()
	if hub.HubScroll == nil || hub.HubScrollState() != hub.HubScroll || hub.HubScroll.Y() != 0 {
		t.Fatal("HubState 切换页签与下钻应安全初始化并复位 HubScroll")
	}

	var mem MemoryPreviewState
	mem.Show(memory.MemoryFileRef{Kind: "user", Path: "/tmp/u.md"}, "", "hi")
	mem.Close()
	if mem.Scroll == nil || mem.ScrollState() != mem.Scroll || mem.Scroll.Y() != 0 {
		t.Fatal("MemoryPreviewState Show/Close/ScrollState 应安全初始化并复位")
	}
}
