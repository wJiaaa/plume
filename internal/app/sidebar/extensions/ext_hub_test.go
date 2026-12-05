// ext_hub_test.go 无头测试活动栏多页面导航与「扩展 / 插件市场」中心页：
// 三类独立搜索互不串扰与 FocusBind Esc 真失焦、技能合集整组启停/内置常驻隐藏/虚线遮蔽对比与「改用那个」、
// 移至废纸篓二次确认、连接器常驻与每会话独立开关/单工具审批/OAuth/增删弹窗及插件预留页。
package extensions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/tokens/theme"
)

func testPalette() theme.Palette {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	return p
}

func TestRailNavAndThreeIndependentHubSearchesWithFocusBind(t *testing.T) {
	p := testPalette()
	var nav stateext.SidebarNavState
	var hub stateext.HubState
	hub.EnsureInit()

	enabledTrue := true
	host := HubHost{
		Reduced: true,
		SkillResult: skills.SkillLoadResult{
			Skills: []skills.Skill{
				{Name: "alpha-skill", Description: "处理 Alpha 任务", Path: "/u/alpha/SKILL.md", Collection: "personal", Enabled: true},
				{Name: "beta-skill", Description: "处理 Beta 任务", Path: "/u/beta/SKILL.md", Collection: "personal", Enabled: true},
			},
			Collections: []skills.CollectionSummary{
				{ID: "personal", Label: "个人技能", Total: 2, EnabledCnt: 2, AllEnabled: true},
			},
		},
		Connectors: []stateext.ConnectorItem{
			{Config: mcp.ServerConfig{ID: "srv-gh", Name: "GitHub MCP", Transport: mcp.TransportStdio, Enabled: true}, Status: mcp.ServerStatus{State: mcp.StateConnected}},
			{Config: mcp.ServerConfig{ID: "srv-pg", Name: "Postgres MCP", Transport: mcp.TransportStdio, Enabled: true}, Status: mcp.ServerStatus{State: mcp.StateConnected}},
		},
		Plugins: []stateext.PluginReserveEntry{
			{PluginID: "acme.figma", Enabled: &enabledTrue, EnvCount: 1},
			{PluginID: "acme.linear", EnvCount: 2},
		},
	}

	var switchedPages []stateext.SidebarPage
	skillsSearchFocused := false
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Row(c).Fill().Children(func() {
			ui.Column(c).Width(48).FillHeight().Gap(6).AlignItems(ui.Center).Children(func() {
				BuildRailNavItems(c, p, &nav, RailNavHost{
					ExtensionsBadge: 2,
					OnSelectPage:    func(page stateext.SidebarPage) { switchedPages = append(switchedPages, page) },
				})
			})
			ui.Box(c).Grow(1).FillHeight().MinWidth(0).Children(func() {
				if nav.IsExtensions() {
					BuildHubPage(c, p, &hub, host)
					BuildHubOverlays(c, p, &hub, host)
				} else {
					ui.Text(c, "对话工作台视图")
				}
			})
		})
		skillsSearchFocused = hub.SkillsSearchHandle.Focused(c)
	}, 960, 700)

	// 1. 活动栏切到「插件市场」中心页。
	tester.Frame()
	if _, ok := tester.Find("对话工作台视图"); !ok {
		t.Fatal("初始应停留在对话页")
	}
	if err := tester.Click("插件市场"); err != nil {
		t.Fatalf("点击活动栏插件市场按钮失败：%v", err)
	}
	tester.Frame()
	if !nav.IsExtensions() || len(switchedPages) != 1 || switchedPages[0] != stateext.PageExtensions {
		t.Fatalf("点击插件市场按钮应切换到插件市场中心页：page=%q switched=%v", nav.Page(), switchedPages)
	}

	// 2. 技能页搜索框经 FocusBind 聚焦输入 "alpha"，按 Esc 真正失焦清空 FocusField。
	hub.SkillsFocusField = stateext.SearchFocusTag(stateext.TabSkills)
	tester.Frame()
	if !skillsSearchFocused {
		t.Fatal("技能搜索框应通过 FocusBind 获焦")
	}
	hub.SetQuery(stateext.TabSkills, "alpha")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if hub.SkillsFocusField != "" || skillsSearchFocused {
		t.Fatalf("按 Esc 后技能搜索框必须真正失焦：focusField=%q focused=%v", hub.SkillsFocusField, skillsSearchFocused)
	}
	if _, ok := tester.Find("alpha-skill"); !ok {
		t.Fatal("技能搜索后应保留匹配项 alpha-skill")
	}
	if _, ok := tester.Find("beta-skill"); ok {
		t.Fatal("技能搜索后不应再显示不匹配项 beta-skill")
	}

	// 3. 切到连接器页输入 "postgres"，再切到插件页输入 "linear"，切回技能页验证三类搜索完全互不串扰。
	if err := tester.Click("连接器"); err != nil {
		t.Fatalf("切换到连接器标签失败：%v", err)
	}
	tester.Frame()
	hub.SetQuery(stateext.TabConnectors, "postgres")
	tester.Frame()
	if _, ok := tester.Find("Postgres MCP"); !ok {
		t.Fatal("连接器搜索应匹配 Postgres MCP")
	}
	if _, ok := tester.Find("GitHub MCP"); ok {
		t.Fatal("连接器搜索不应匹配 GitHub MCP")
	}

	if err := tester.Click("插件"); err != nil {
		t.Fatalf("切换到插件标签失败：%v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("插件市场（Phase 10 即将开放）"); !ok {
		t.Fatal("插件预留页应明确提示 Phase 10 即将开放")
	}
	hub.SetQuery(stateext.TabPlugins, "linear")
	tester.Frame()
	if _, ok := tester.Find("acme.linear"); !ok {
		t.Fatal("插件预留页应展示匹配条目 acme.linear")
	}
	if _, ok := tester.Find("acme.figma"); ok {
		t.Fatal("插件预留搜索不应匹配 acme.figma")
	}

	// 切回技能页，确认原有搜索词 "alpha" 完好无损。
	if err := tester.Click("技能"); err != nil {
		t.Fatalf("切回技能标签失败：%v", err)
	}
	tester.Frame()
	if hub.SkillsQuery != "alpha" || hub.ConnectorsQuery != "postgres" || hub.PluginsQuery != "linear" {
		t.Fatalf("三类独立搜索词串扰：skills=%q conn=%q plugins=%q", hub.SkillsQuery, hub.ConnectorsQuery, hub.PluginsQuery)
	}
	if _, ok := tester.Find("alpha-skill"); !ok {
		t.Fatal("切回技能页后应仍保持原有搜索过滤结果")
	}
}

func TestSkillsTabBuiltinHiddenCollectionToggleConflictOverrideAndTrash(t *testing.T) {
	p := testPalette()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "ws")
	appDir := filepath.Join(tmp, "appdata")
	builtinRoot := filepath.Join(tmp, "builtin-browser")

	// 构造真实磁盘技能目录：工作区技能 + 个人同名冲突技能 + 个人普通技能 + 内置插件技能。
	writeSkillMD(t, filepath.Join(wsDir, ".plume", "skills", "deploy", "SKILL.md"), "deploy", "Workspace deploy skill description with enough length for validation.", "workspace deploy body")
	writeSkillMD(t, filepath.Join(appDir, "skills", "deploy", "SKILL.md"), "deploy", "Personal deploy skill description with enough length for validation.", "personal deploy body")
	writeSkillMD(t, filepath.Join(appDir, "skills", "clean-code", "SKILL.md"), "clean-code", "Personal clean code review skill description with enough length.", "clean code body")
	writeSkillMD(t, filepath.Join(builtinRoot, "skills", "secret-builtin", "SKILL.md"), "secret-builtin", "Builtin hidden skill description with enough length for validation.", "builtin body")

	var trashedDir string
	mgr := skills.NewSkillManager(appDir)
	mgr.HomeDir = filepath.Join(tmp, "empty-home")
	mgr.ClaudeHome = filepath.Join(tmp, "empty-claude")
	mgr.PluginsFn = func() []skills.PluginBundle {
		return []skills.PluginBundle{{ID: "builtin-browser", Label: "内置浏览器", Root: builtinRoot, Builtin: true}}
	}
	mgr.Trash = func(path string) error {
		trashedDir = path
		return os.RemoveAll(path)
	}

	reload := func() skills.SkillLoadResult {
		res, err := mgr.List(wsDir)
		if err != nil {
			t.Fatalf("加载技能失败：%v", err)
		}
		return res
	}

	hub := &stateext.HubState{ActiveTab: stateext.TabSkills}
	hub.EnsureInit()
	res := reload()

	var toggledColID string
	var toggledColVal bool
	var savedSkillPath, savedSkillBody string
	host := HubHost{
		WorkspaceDir: wsDir,
		Reduced:      true,
		OnReadSkillFile: func(skillPath string) (string, error) {
			raw, err := os.ReadFile(skillPath)
			return string(raw), err
		},
		OnSaveSkillFile: func(skillPath, content string) error {
			savedSkillPath = skillPath
			savedSkillBody = content
			return os.WriteFile(skillPath, []byte(content), 0o600)
		},
		OnToggleCollection: func(collectionID string, enabled bool) error {
			toggledColID = collectionID
			toggledColVal = enabled
			if err := mgr.SetCollectionEnabled(wsDir, collectionID, enabled); err != nil {
				return err
			}
			res = reload()
			return nil
		},
		OnToggleSkill: func(skillPath string, enabled bool) error {
			if err := mgr.SetEnabled(wsDir, []string{skillPath}, enabled); err != nil {
				return err
			}
			res = reload()
			return nil
		},
		OnSetPreferred: func(skillName, chosenPath string) error {
			if err := mgr.SetPreferred(wsDir, skillName, chosenPath); err != nil {
				return err
			}
			res = reload()
			return nil
		},
		OnTrashSkill: func(skillPath string) error {
			if err := mgr.DeleteSkill(wsDir, skillPath); err != nil {
				return err
			}
			res = reload()
			return nil
		},
	}

	skillEditFocused := false
	tester := ui.NewTester(func(c *ui.Context) {
		host.SkillResult = res
		c.Root().Background(p.Shell)
		BuildHubPage(c, p, hub, host)
		BuildHubOverlays(c, p, hub, host)
		skillEditFocused = hub.SkillEditor.ContentHandle.Focused(c)
	}, 980, 900)

	tester.Frame()

	// 1. 内置技能常驻隐藏，不可见于界面文本树。
	if _, ok := tester.Find("secret-builtin"); ok {
		t.Fatal("内置技能 secret-builtin 必须常驻隐藏，不应渲染到界面")
	}
	if _, ok := tester.Find("clean-code"); !ok {
		t.Fatalf("可见技能 clean-code 应渲染，texts=%v", tester.Texts())
	}

	// 2. 分组整组启停按钮：点击首个有可见技能的目录分组「全部关闭」。
	if len(res.Collections) == 0 {
		t.Fatal("应存在技能合集")
	}
	if err := tester.Click("全部关闭"); err != nil {
		t.Fatalf("点击分组「全部关闭」按钮失败：%v", err)
	}
	tester.Frame()
	if toggledColID == "" || toggledColVal {
		t.Fatalf("点击「全部关闭」应关闭对应分组：got id=%q enabled=%v", toggledColID, toggledColVal)
	}

	// 3. 同名遮蔽冲突：先展开底部虚线框遮蔽区，再点「对比内容」加载 diff，最后点「改用那个」覆写优胜者。
	if len(res.Conflicts) != 1 {
		t.Fatalf("应检测到 1 组 deploy 同名冲突，got=%d", len(res.Conflicts))
	}
	origShadowedPath := res.Conflicts[0].Shadowed[0].Path
	if err := tester.Click("同名技能遮蔽对比"); err != nil {
		t.Fatalf("展开同名技能遮蔽区失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("对比内容"); err != nil {
		t.Fatalf("点击对比内容失败：%v", err)
	}
	tester.Frame()
	if hub.DiffConflict == nil || len(hub.DiffConflict.Lines) == 0 {
		t.Fatalf("点击对比内容应加载逐行 diff，got=%+v", hub.DiffConflict)
	}
	if err := tester.Click("改用那个"); err != nil {
		t.Fatalf("点击「改用那个」失败：%v", err)
	}
	tester.Frame()
	if filepath.Clean(res.Conflicts[0].Winner.Path) != filepath.Clean(origShadowedPath) {
		t.Fatalf("「改用那个」应经 SetPreferred 覆写优胜来源为 %q，got=%q", origShadowedPath, res.Conflicts[0].Winner.Path)
	}

	// 4. 编辑技能弹窗（FocusBind 按 Esc 先退回模态壳体而不关窗）与保存。
	if err := tester.Click("编辑 clean-code"); err != nil {
		t.Fatalf("点击编辑技能按钮失败：%v", err)
	}
	tester.Frame()
	if !hub.SkillEditor.Open || !skillEditFocused {
		t.Fatalf("打开编辑技能弹窗后文本域应经 FocusBind 获焦：open=%v focused=%v", hub.SkillEditor.Open, skillEditFocused)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !hub.SkillEditor.Open || hub.SkillEditor.FocusField != "dialog" || skillEditFocused {
		t.Fatalf("编辑弹窗按 Esc 应先退焦而不关窗：open=%v focus=%q focused=%v", hub.SkillEditor.Open, hub.SkillEditor.FocusField, skillEditFocused)
	}
	hub.SkillEditor.Content += "\nextra line\n"
	tester.Frame()
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("点击保存技能失败：%v", err)
	}
	tester.Frame()
	if hub.SkillEditor.Open || !strings.HasSuffix(savedSkillPath, "SKILL.md") || !strings.Contains(savedSkillBody, "extra line") {
		t.Fatalf("保存技能编辑失败：open=%v path=%q", hub.SkillEditor.Open, savedSkillPath)
	}

	// 5. 单条技能移至废纸篓二次确认，真实调用 TrashFunc。
	if err := tester.Click("移至废纸篓 clean-code"); err != nil {
		t.Fatalf("点击移至废纸篓按钮失败：%v", err)
	}
	tester.Frame()
	if hub.TrashTarget == nil || hub.TrashTarget.Name != "clean-code" {
		t.Fatalf("应弹出移至废纸篓二次确认弹窗，got=%+v", hub.TrashTarget)
	}
	if err := tester.Click("移至废纸篓"); err != nil {
		t.Fatalf("点击确认移至废纸篓失败：%v", err)
	}
	tester.Frame()
	if !strings.HasSuffix(trashedDir, "clean-code") {
		t.Fatalf("二次确认后应经 TrashFunc 删除技能目录，got=%q", trashedDir)
	}
}

func TestConnectorsTabPinnedPerSessionToolsOAuthAndAddDialog(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{ActiveTab: stateext.TabConnectors}
	hub.EnsureInit()

	connectors := []stateext.ConnectorItem{
		{
			Config: mcp.ServerConfig{
				ID:        "srv-remote",
				Name:      "Linear Cloud",
				Transport: mcp.TransportHTTP,
				URL:       "https://mcp.linear.app/mcp",
				Enabled:   true,
				Scope:     store.ScopeUser,
			},
			Status: mcp.ServerStatus{
				State:       mcp.StateNeedsLogin,
				LoginReason: oauth.ReasonExpired,
			},
			Tools: []mcp.ToolEntry{
				{
					Name:        "mcp__linear__list_issues",
					ServerID:    "srv-remote",
					RawName:     "list_issues",
					Description: "列出待办工单",
					ReadOnly:    true,
					Approval: mcp.ToolApprovalMeta{
						Subject:           "mcp__linear__list_issues",
						EffectiveReadOnly: true,
					},
				},
			},
			AlwaysAllowed: map[string]bool{},
			UsesOAuth:     true,
		},
	}

	var pinnedCalled, perSessionCalled, trustCalled, oauthCalled bool
	var allowedToolSubject string
	var savedDraft *mcp.ServerDraft

	host := HubHost{
		Reduced: true,
		Magpie: stateext.MagpieSummary{
			Connected:                true,
			RootDir:                  "/Users/demo/.plume/magpie",
			SkillCount:               4,
			GlobalInstructionPresent: true,
			MCPServerCount:           2,
		},
		OnTogglePinned: func(id string, pinned bool) error {
			pinnedCalled = pinned
			connectors[0].Config.Pinned = pinned
			return nil
		},
		OnTogglePerSession: func(id string, perSession bool) error {
			perSessionCalled = perSession
			connectors[0].Config.PerSession = perSession
			return nil
		},
		OnToggleTrustReadOnly: func(id string, trust bool) error {
			trustCalled = trust
			connectors[0].Config.TrustReadOnly = trust
			return nil
		},
		OnToggleToolAlwaysAllow: func(id, subject string, allow bool) error {
			allowedToolSubject = subject
			connectors[0].AlwaysAllowed[subject] = allow
			return nil
		},
		OnOAuthLogin: func(id string) error {
			oauthCalled = true
			return nil
		},
		OnSaveServer: func(_ store.ConfigScope, _ string, draft mcp.ServerDraft) error {
			cp := draft
			savedDraft = &cp
			return nil
		},
	}

	serverNameFocused := false
	tester := ui.NewTester(func(c *ui.Context) {
		host.Connectors = connectors
		c.Root().Background(p.Shell)
		BuildHubPage(c, p, hub, host)
		BuildHubOverlays(c, p, hub, host)
		serverNameFocused = hub.ServerEditor.NameHandle.Focused(c)
	}, 980, 860)

	tester.Frame()

	// 1. 验证 Magpie 资源库摘要卡片展示。
	if _, ok := tester.Find("Magpie 资源库接管"); !ok {
		t.Fatal("应展示 Magpie 资源库接管卡片")
	}

	// 2. 点击「常驻」与「每会话独立」开关。
	if err := tester.Click("常驻"); err != nil {
		t.Fatalf("点击常驻开关失败：%v", err)
	}
	if err := tester.Click("每会话独立"); err != nil {
		t.Fatalf("点击每会话独立开关失败：%v", err)
	}
	tester.Frame()
	if !pinnedCalled || !perSessionCalled {
		t.Fatalf("常驻与每会话独立开关回调应均触发：pinned=%v perSession=%v", pinnedCalled, perSessionCalled)
	}

	// 3. 点击 OAuth 重新授权按钮进入 OAuthInFlight 状态。
	if err := tester.Click("重新授权"); err != nil {
		t.Fatalf("点击 OAuth 重新授权失败：%v", err)
	}
	tester.Frame()
	if !oauthCalled || !hub.IsOAuthInFlight("srv-remote") {
		t.Fatalf("点击 OAuth 应触发登录回调并置为 OAuthInFlight：called=%v inflight=%v", oauthCalled, hub.IsOAuthInFlight("srv-remote"))
	}

	// 4. 展开单工具审批列表并切换「信任只读注解」与单工具「始终允许」。
	if err := tester.Click("工具与审批 (1)"); err != nil {
		t.Fatalf("展开工具与审批列表失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("信任只读注解 Linear Cloud"); err != nil {
		t.Fatalf("切换信任只读注解失败：%v", err)
	}
	if err := tester.Click("始终允许 list_issues"); err != nil {
		t.Fatalf("切换单工具始终允许失败：%v", err)
	}
	tester.Frame()
	if !trustCalled || allowedToolSubject != "mcp__linear__list_issues" {
		t.Fatalf("信任只读与单工具审批回调失败：trust=%v subject=%q", trustCalled, allowedToolSubject)
	}

	// 5. 打开添加连接器弹窗：按 Esc 先经 FocusBind 退焦到 "dialog" 而不关闭弹窗，再填写保存。
	if err := tester.Click("添加连接器"); err != nil {
		t.Fatalf("点击添加连接器失败：%v", err)
	}
	tester.Frame()
	if !hub.ServerEditor.Open || !serverNameFocused {
		t.Fatal("打开添加连接器弹窗后名称输入框应经 FocusBind 获焦")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !hub.ServerEditor.Open || hub.ServerEditor.FocusField != "dialog" || serverNameFocused {
		t.Fatalf("输入框聚焦时按 Esc 应先退回模态壳体而不关窗：open=%v focus=%q focused=%v", hub.ServerEditor.Open, hub.ServerEditor.FocusField, serverNameFocused)
	}
	hub.ServerEditor.Name = "Local SQLite"
	hub.ServerEditor.Command = "uvx"
	hub.ServerEditor.ArgsText = "mcp-server-sqlite\n--db\n./test.db"
	hub.ServerEditor.Pinned = true
	tester.Frame()
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("点击保存连接器失败：%v", err)
	}
	tester.Frame()
	if savedDraft == nil || savedDraft.Name != "Local SQLite" || !savedDraft.Pinned || len(savedDraft.Args) != 3 {
		t.Fatalf("保存连接器草稿不符合预期：%+v", savedDraft)
	}
}

func TestSkillsGridHidesCardAbsolutePathsAndExpandsDiagnostics(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{ActiveTab: stateext.TabSkills}
	hub.EnsureInit()

	host := HubHost{
		Reduced:           true,
		PersonalSkillsDir: "/tmp/app/skills",
		SkillResult: skills.SkillLoadResult{
			Skills: []skills.Skill{
				{Name: "skill-one", Description: "第一条技能说明", Path: "/u/.agents/skills/skill-one/SKILL.md", Root: "/u/.agents/skills", Scope: skills.SkillScopeUser, Origin: skills.SkillOriginAgents, Collection: "agents", Enabled: true},
				{Name: "skill-two", Description: "第二条技能说明", Path: "/u/.agents/skills/skill-two/SKILL.md", Root: "/u/.agents/skills", Scope: skills.SkillScopeUser, Origin: skills.SkillOriginAgents, Collection: "agents", Enabled: true},
				{Name: "skill-three", Description: "第三条技能说明", Path: "/u/.agents/skills/skill-three/SKILL.md", Root: "/u/.agents/skills", Scope: skills.SkillScopeUser, Origin: skills.SkillOriginAgents, Collection: "agents", Enabled: false},
			},
			Diagnostics: []skills.SkillDiagnostic{
				{Path: "/u/.agents/skills/broken-link/SKILL.md", Problem: skills.SkillProblemSymlink, Warning: false},
			},
		},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildHubPage(c, p, hub, host)
	}, 1180, 760)
	tester.Frame()
	// 第二帧消费首帧记录的容器宽度并渲染 3 列网格。
	tester.Frame()

	// 1. 卡片内绝不再每行重复打印完整 SKILL.md 绝对路径。
	if _, ok := tester.Find("/u/.agents/skills/skill-one/SKILL.md"); ok {
		t.Fatal("技能卡片内不应重复打印每条 SKILL.md 绝对路径")
	}

	// 2. 3 张卡片应处于同一水平行（3 列网格，而非单列垂直堆叠）。
	r1, ok1 := tester.Find("skill-one")
	r2, ok2 := tester.Find("skill-two")
	r3, ok3 := tester.Find("skill-three")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("3 张技能卡应全部渲染：ok=(%v,%v,%v)", ok1, ok2, ok3)
	}
	if r1.Y != r2.Y || r2.Y != r3.Y || !(r1.X < r2.X && r2.X < r3.X) {
		t.Fatalf("宽屏下 3 张技能卡应水平并排 3 列：r1=%+v r2=%+v r3=%+v", r1, r2, r3)
	}

	// 3. 诊断横幅默认折叠，点击「查看」后展开精确报错路径与安全跳过原因。
	if _, ok := tester.Find("1 个技能加载失败，已跳过"); !ok {
		t.Fatalf("应展示加载失败折叠提示条，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("/u/.agents/skills/broken-link/SKILL.md — 检测到符号链接，已出于安全原因跳过"); ok {
		t.Fatal("诊断详情默认应折叠隐藏")
	}
	if err := tester.Click("查看"); err != nil {
		t.Fatalf("点击诊断条「查看」按钮失败：%v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("/u/.agents/skills/broken-link/SKILL.md — 检测到符号链接，已出于安全原因跳过"); !ok {
		t.Fatalf("展开后应展示精确出错路径与中文原因，texts=%v", tester.Texts())
	}
}

func writeSkillMD(t *testing.T, path, name, desc, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建技能目录失败：%v", err)
	}
	content := "---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入 SKILL.md 失败：%v", err)
	}
}
