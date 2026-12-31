// extensions_state_test.go 单元测试扩展共享状态包：活动栏切换、三类独立搜索互不串扰、
// 内置技能常驻隐藏、MCP 机密变量保护、Elicitation 校验与记忆预览状态初始化。
package extensions

import (
	"testing"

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

func TestInlineConnectorDraftSharesServerFormFieldsBehavior(t *testing.T) {
	var hub HubState
	item := ConnectorItem{
		Config: mcp.ServerConfig{
			ID:            "srv-inline",
			Scope:         store.ScopeProject,
			Name:          "Linear",
			Transport:     mcp.TransportHTTP,
			URL:           "https://mcp.example.com",
			TrustReadOnly: true,
			Pinned:        true,
			PerSession:    true,
		},
		Vars: []mcp.VarView{
			{Name: "API_TOKEN", Secret: true, Filled: true},
			{Name: "REGION", Value: "us", Secret: false, Filled: true},
		},
	}
	d := hub.OpenInlineEdit(item)
	if d == nil || d.Dirty || d.Scope != store.ScopeProject || d.Name != "Linear" || d.ValidateCode() != "" {
		t.Fatalf("OpenInlineEdit 初始化异常：d=%+v code=%q", d, d.ValidateCode())
	}

	draft := d.BuildDraft()
	if !draft.TrustReadOnly || !draft.Pinned || !draft.PerSession || len(draft.Vars) != 2 || draft.Vars[0].Value != nil {
		t.Fatalf("BuildDraft 应保留开关与未修改机密项（Value=nil）：%+v", draft)
	}

	d.AddVarRow()
	d.MarkVarNameChanged(2, "CLIENT_SECRET")
	d.MarkVarValueChanged(2, "sec-123")
	if !d.Dirty || !d.Vars[2].Secret || !d.Vars[2].Changed || !d.Vars[2].Filled {
		t.Fatalf("变量编辑后 Dirty 与机密标记异常：dirty=%v row=%+v", d.Dirty, d.Vars[2])
	}
	d.RemoveVarRow(1)
	if len(d.Vars) != 2 || d.Vars[1].Name != "CLIENT_SECRET" {
		t.Fatalf("RemoveVarRow 后变量列表异常：%+v", d.Vars)
	}

	var nilFields *ServerFormFields
	if got := nilFields.BuildDraft(); got.Name != "" || len(got.Vars) != 0 {
		t.Fatalf("nil ServerFormFields.BuildDraft 应返回零值：%+v", got)
	}
}

func TestElicitationValidationAndThreeExits(t *testing.T) {
	minVal := float64(1)
	maxVal := float64(10)
	st := NewElicitationForm(mcp.ElicitContext{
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
	}, nil)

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

func TestMemoryPreviewMillisecondTimestamp(t *testing.T) {
	// 记忆文件时间戳兼容秒与毫秒。
	var mem MemoryPreviewState
	mem.Show(memory.MemoryFileRef{Kind: "learned", Path: "/tmp/learned.md", LastPromptedAt: 1700000000000}, "", "hello")
	if mem.LastPromptedTime().Unix() != 1700000000 {
		t.Fatalf("毫秒时间戳解析错误：%v", mem.LastPromptedTime())
	}
}

func TestElicitationFormIdempotentResolveAndCancel(t *testing.T) {
	var actions []mcp.ElicitAction
	form := NewElicitationForm(mcp.ElicitContext{
		ServerID:   "srv-1",
		ServerName: "SrvOne",
		SessionID:  "s1",
		Request: content.FormRequest{
			Message: "请输入备注",
			Fields:  []content.FormField{{Name: "note", Label: "备注", Type: "string"}},
		},
	}, func(ans mcp.ElicitAnswer) error {
		actions = append(actions, ans.Action)
		return nil
	})
	if form.Settled() || form.FocusField != FocusTagForField("note") {
		t.Fatalf("新建表单应未结算且聚焦首个文本字段：settled=%v focus=%q", form.Settled(), form.FocusField)
	}

	// 首次 Cancel 应以 ElicitCancel 唤醒一次；再次 Cancel 或 Resolve 均幂等跳过。
	form.Cancel()
	form.Cancel()
	if err := form.Resolve(form.DeclineAnswer()); err != nil {
		t.Fatalf("已结算表单再次 Resolve 不应报错：%v", err)
	}
	if !form.Settled() || len(actions) != 1 || actions[0] != mcp.ElicitCancel {
		t.Fatalf("Cancel 应仅触发一次 ElicitCancel 并标记 Settled：settled=%v actions=%v", form.Settled(), actions)
	}
}

func TestScrollStateAndElementHandlesSafeInit(t *testing.T) {
	var elicit ElicitationForm
	h1 := elicit.HandleFor("env")
	if h1 == nil || elicit.HandleFor("env") != h1 {
		t.Fatal("ElicitationForm.HandleFor 应惰性创建并复用同一 *ui.Element 槽位")
	}
	if sc := elicit.ScrollState(); sc == nil || elicit.Scroll != sc || sc.Y() != 0 {
		t.Fatal("ElicitationForm.ScrollState 应安全返回非 nil 实例")
	}
	elicit.Cancel()
	if elicit.Scroll == nil || elicit.Scroll.Y() != 0 || !elicit.Settled() {
		t.Fatal("ElicitationForm.Cancel 应安全复位 Scroll 并标记 Settled")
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
