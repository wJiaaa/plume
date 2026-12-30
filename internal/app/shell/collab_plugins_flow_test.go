// collab_plugins_flow_test.go 验证内置协作模块总装注册、设置页呈现、常驻核心不可停用约束、
// /btw 斜杠命令与会话受限命令全链路接线，以及动态右侧面板（AgentsPanel / SideChatPanel）与双会话分屏（split-view）共存。
package shell

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
)

func attachContractPluginsForCollabE2E(t *testing.T, h *harness) *pluginruntime.Runtime {
	t.Helper()
	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(id string) bool {
		return h.app.RT.Config().IsPluginEnabled(id, true)
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	h.app.PluginSurfaces.SetActionCallback(pluginRT.OnAction)
	pluginRT.Attach(h.app.PluginSurfaces.SetSurfaces)
	if err := h.app.bootstrapBuiltinPlugins(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("bootstrapBuiltinPlugins 失败: %v", err)
	}
	unregV2, err := h.app.wirePluginRuntimeV2(pluginRT, h.app.RT.Data.Store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 失败: %v", err)
	}
	t.Cleanup(unregV2)
	h.applyUntil("插件目录初始化完成", func() bool {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.Phase == "starting" {
				return false
			}
		}
		return true
	})
	drainHarnessUpdates(h)
	// 正式启动先接插件再画界面；这里界面已经画好，插件若赶在目录监听接上前就绪便没有通知，补一次。
	h.app.PluginsSignals().BumpCatalog()
	return pluginRT
}

func TestCollabBuiltinPluginsCatalogToolsAndHotToggle(t *testing.T) {
	h := newSplitE2EHarness(t)
	m := locales.In("zh-Hans")

	// 1. 校验全部 9 个原生内置模块统一在唯一目录与设置页呈现（0 内置契约插件）。
	wantAllPlugins := []string{
		"plume.session-status-cards",
		"plume.usage",
		"plume.sessions",
		"plume.worktree",
		"plume.spawn-session",
		"plume.side-chat",
		"plume.subagents",
		"plume.browser",
		"plume.preview",
	}

	_ = attachContractPluginsForCollabE2E(t, h)
	agentReg := h.app.RT.Agent.Registry()

	cat := h.app.actions.PluginCatalog(m)
	if len(cat) != len(wantAllPlugins) {
		t.Fatalf("目录应包含 %d 个内置插件，实际=%d (%+v)", len(wantAllPlugins), len(cat), cat)
	}
	catByID := make(map[string]string, len(cat))
	for _, item := range cat {
		if item.Source != stateplugins.SourceBuiltin || item.Origin != "builtin" {
			t.Fatalf("内置插件来源必须为 SourceBuiltin/builtin，got=%+v", item)
		}
		catByID[item.ID] = item.Name
	}
	for _, id := range wantAllPlugins {
		if catByID[id] == "" {
			t.Fatalf("Catalog 缺少内置插件 %q，实际目录=%+v", id, cat)
		}
	}

	// 2. 打开「设置 › 插件」，确认全部 15 个内置插件（含纯契约插件）均渲染呈现且无崩溃。
	h.app.OpenSettings(statenav.SecPlugins)
	h.notifyAll()
	h.settle()
	for _, id := range wantAllPlugins {
		name := catByID[id]
		if !h.tester.HasText(name) {
			t.Fatalf("设置 › 插件页未渲染 %q (%s)，实际文本=%q", name, id, h.tester.Texts())
		}
	}

	// 2b. 切到「设置 › 智能体」独立页，确认纯契约 plume.subagents 原生设置表单渲染呈现且包含角色与自定义编辑器分组。
	h.app.OpenSettings(statenav.SecAgents)
	h.notifyAll()
	h.applyUntil("plume.subagents 原生设置页渲染就绪", func() bool {
		h.tester.Frame()
		return h.tester.HasText(m.SubagentsSettingsGroupBuiltin()) && h.tester.HasText(m.CommonCreate())
	})
	h.app.CloseSettings()
	h.notifyAll()
	h.settle()

	// 3. 校验全部 14 个纯契约协作工具均注册至 a.RT.Agent.Registry()，且会话级过滤器严格区分顶层与子会话资格。
	top := seedTestSession(t, h, "顶层主会话", nil)
	sideChild, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{
		ParentID: top.ID,
		Owner:    "plume.side-chat",
		Title:    "侧边子会话",
	})
	if err != nil {
		t.Fatalf("创建侧边子会话失败: %v", err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, sideChild))
	filter := h.app.RT.Agent.SessionToolFilter()

	topTools := []string{
		"task", "stop_subagent",
		"spawn_session", "hand_off_to_session", "dismiss_task", "archive_session",
		"list_sessions", "read_session", "send_message",
	}
	sideOnlyTools := []string{
		"read_main_chat", "control_main", "dispatch_task", "send_to_session",
	}
	all14 := append(append([]string{}, topTools...), append(sideOnlyTools, "yield")...)
	if len(all14) != 14 {
		t.Fatalf("协作工具期望 14 个，实际清单=%d", len(all14))
	}
	for _, name := range all14 {
		if _, ok := agentReg.Lookup(name); !ok {
			t.Fatalf("a.RT.Agent.Registry() 缺少已注册协作工具 %q", name)
		}
	}
	for _, name := range topTools {
		if _, ok := agentReg.LookupFor(top.ID, name, filter); !ok {
			t.Fatalf("顶层会话应可见协作工具 %q", name)
		}
	}
	for _, name := range sideOnlyTools {
		if _, ok := agentReg.LookupFor(sideChild.ID, name, filter); !ok {
			t.Fatalf("侧边聊天专属工具 %q 应对侧边子会话可见", name)
		}
	}

	// 4. 4 个协作核心模块均不可停用且工具/钩子保持常驻；可切换内置模块（如 plume.worktree）仍支持热启停。
	hooksBefore := len(agentReg.Hooks())
	alwaysOnChecks := []struct {
		pluginID  string
		sessionID string
		toolName  string
	}{
		{"plume.subagents", top.ID, "task"},
		{"plume.side-chat", sideChild.ID, "read_main_chat"},
		{"plume.spawn-session", top.ID, "spawn_session"},
		{"plume.sessions", top.ID, "send_message"},
	}
	for _, tc := range alwaysOnChecks {
		if err := h.app.actions.SetPluginEnabled(tc.pluginID, false); err == nil {
			t.Fatalf("常驻核心模块 %s 必须拒绝停用", tc.pluginID)
		}
		if !h.app.actions.IsPluginEnabled(tc.pluginID) {
			t.Fatalf("常驻核心模块 %s 应保持启用态", tc.pluginID)
		}
		if _, ok := agentReg.LookupFor(tc.sessionID, tc.toolName, filter); !ok {
			t.Fatalf("常驻核心模块 %s 的工具 %s 应持续可见", tc.pluginID, tc.toolName)
		}
	}
	if err := h.app.actions.SetPluginEnabled("plume.worktree", false); err != nil {
		t.Fatalf("可切换内置模块 plume.worktree 停用失败: %v", err)
	}
	if h.app.actions.IsPluginEnabled("plume.worktree") {
		t.Fatal("停用 plume.worktree 后应返回未启用")
	}
	if err := h.app.actions.SetPluginEnabled("plume.worktree", true); err != nil {
		t.Fatalf("可切换内置模块 plume.worktree 重启用失败: %v", err)
	}
	if hooksAfter := len(agentReg.Hooks()); hooksAfter != hooksBefore {
		t.Fatalf("启停操作后具名钩子不得重复叠加：before=%d after=%d", hooksBefore, hooksAfter)
	}
}

func TestCollabSlashCommandsBtwEndToEnd(t *testing.T) {
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	m := locales.In("zh-Hans")
	s1 := seedTestSession(t, h, "斜杠命令测试会话", nil)
	h.app.sessions.OpenSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)

	hasSlashItem := func(query, wantTitle string) bool {
		items := chatcomposer.BuildAutocompleteItems(&h.app.App, &h.app.chat.composer, m, pane.ComposerTrigger{
			Kind:  pane.TriggerSlash,
			Query: query,
		}, time.Now())
		for _, it := range items {
			if it.Title == wantTitle {
				return true
			}
		}
		return false
	}

	// 1. /btw 在斜杠补全菜单中常驻可见，且拒绝停用 plume.side-chat。
	h.applyUntil("原生核心命令 /btw 进入斜杠补全菜单", func() bool {
		return hasSlashItem("btw", "/btw")
	})
	if err := h.app.actions.SetPluginEnabled("plume.side-chat", false); err == nil {
		t.Fatal("常驻核心模块 plume.side-chat 必须拒绝停用")
	}
	if !hasSlashItem("btw", "/btw") {
		t.Fatal("拒绝停用后 /btw 应持续出现在斜杠补全菜单中")
	}

	// 2. 通过主输入框 submitComposer 执行 /btw：自动打开侧边聊天右侧面板并建立子会话，同时清空草稿。
	draft := "/btw 顺便检查下错误码定义"
	h.app.Composer.Input = draft
	h.app.turns.SubmitComposer(draft, false, func(next string) { draft = next })
	h.applyUntil("执行 /btw 打开原生 side-chat 右侧面板并创建子会话", func() bool {
		tab, ok := h.activePanelTab()
		if !h.app.panelCtrl.IsPanelOpen() || !ok || tab.Kind != string(statewf.PanelSideChat) {
			return false
		}
		children, err := h.store.ListChildren(context.Background(), s1.ID)
		if err != nil {
			return false
		}
		for _, ch := range children {
			if ch.Owner == "plume.side-chat" {
				return true
			}
		}
		return false
	})
	if draft != "" {
		t.Fatalf("执行 /btw 后应清空主输入框草稿，got=%q", draft)
	}
}

func TestCollabSessionGatedSlashCommandsHiddenAndBlockedOnBlankChat(t *testing.T) {
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	m := locales.In("zh-Hans")

	hasSlashItem := func(query, wantTitle string) bool {
		items := chatcomposer.BuildAutocompleteItems(&h.app.App, &h.app.chat.composer, m, pane.ComposerTrigger{
			Kind:  pane.TriggerSlash,
			Query: query,
		}, time.Now())
		for _, it := range items {
			if it.Title == wantTitle {
				return true
			}
		}
		return false
	}

	// 1. 冷启动空白新对话：侧聊与子 Agent 命令在斜杠补全与 Cmd+K 均隐藏。
	for _, pair := range [][2]string{
		{"side", "/side"},
		{"btw", "/btw"},
		{"sidechat", "/sidechat-toggle"},
		{"sidechat", "/sidechat-new-tab"},
		{"sub", "/subagents-panel"},
		{"sub", "/subagents-stop-all"},
	} {
		if hasSlashItem(pair[0], pair[1]) {
			t.Fatalf("空白新对话斜杠补全不应展示 %s", pair[1])
		}
	}
	for _, pe := range h.app.actions.MergedCmdKEntries("") {
		if strings.HasPrefix(pe.ID, "ext-cmd:plume.side-chat:") || strings.HasPrefix(pe.ID, "ext-cmd:plume.subagents:") {
			t.Fatalf("空白新对话 Cmd+K 不应展示会话受限命令: %+v", pe)
		}
	}

	// 2. 空白新对话手敲 /side 回车：给温和 info 提示、保留输入框草稿、不建新会话也不弹 error。
	h.app.PendingToasts = nil
	draft := "/side 帮我排查下这个问题"
	h.app.Composer.Input = draft
	h.app.turns.SubmitComposer(draft, false, func(next string) { draft = next })
	if draft != "/side 帮我排查下这个问题" || h.app.Composer.Input != "/side 帮我排查下这个问题" {
		t.Fatalf("空白新对话手敲 /side 应保留草稿，draft=%q input=%q", draft, h.app.Composer.Input)
	}
	if len(h.app.PendingToasts) != 1 || h.app.PendingToasts[0].Type != "info" ||
		h.app.PendingToasts[0].Title != locales.SideChatRequiresActiveSession() {
		t.Fatalf("空白新对话手敲 /side 应推送温和提示，got=%+v", h.app.PendingToasts)
	}
	if len(h.app.Sessions) != 0 || h.app.panelCtrl.IsPanelOpen() {
		t.Fatalf("空白新对话拦截 /side 不得创建会话或打开面板: sessions=%d panelOpen=%v", len(h.app.Sessions), h.app.panelCtrl.IsPanelOpen())
	}

	// 3. 空白新对话手敲 /subagents-panel 回车：同样温和提示并保留草稿。
	h.app.PendingToasts = nil
	subDraft := "/subagents-panel"
	h.app.Composer.Input = subDraft
	h.app.turns.SubmitComposer(subDraft, false, func(next string) { subDraft = next })
	if subDraft != "/subagents-panel" || h.app.Composer.Input != "/subagents-panel" {
		t.Fatalf("空白新对话手敲 /subagents-panel 应保留草稿，draft=%q input=%q", subDraft, h.app.Composer.Input)
	}
	if len(h.app.PendingToasts) != 1 || h.app.PendingToasts[0].Type != "info" ||
		h.app.PendingToasts[0].Title != locales.SubagentsRequiresActiveSession() {
		t.Fatalf("空白新对话手敲 /subagents-panel 应推送温和提示，got=%+v", h.app.PendingToasts)
	}

	// 4. 打开已有会话后命令恢复可见；再切回空白新对话后重新隐藏，且手敲 /side 不会串挂到旧会话。
	s1 := seedTestSession(t, h, "已有主会话", nil)
	h.app.sessions.OpenSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)
	h.applyUntil("切入活跃会话后 /side、/btw、/subagents-panel 恢复出现在斜杠补全", func() bool {
		return hasSlashItem("side", "/side") && hasSlashItem("btw", "/btw") && hasSlashItem("sub", "/subagents-panel")
	})

	h.app.sessions.OpenSession("")
	if hasSlashItem("side", "/side") || hasSlashItem("btw", "/btw") || hasSlashItem("sub", "/subagents-panel") {
		t.Fatal("从已有会话切回空白新对话后，侧聊与子 Agent 命令必须重新隐藏")
	}
	h.app.PendingToasts = nil
	draftAfterReturn := "/side 回到空白页后手敲"
	h.app.Composer.Input = draftAfterReturn
	h.app.turns.SubmitComposer(draftAfterReturn, false, func(next string) { draftAfterReturn = next })
	if draftAfterReturn != "/side 回到空白页后手敲" || h.app.Composer.Input != "/side 回到空白页后手敲" {
		t.Fatalf("切回空白页后手敲 /side 应保留草稿，draft=%q input=%q", draftAfterReturn, h.app.Composer.Input)
	}
	if len(h.app.PendingToasts) != 1 || h.app.PendingToasts[0].Type != "info" {
		t.Fatalf("切回空白页后手敲 /side 应推送 info 提示而非报错，got=%+v", h.app.PendingToasts)
	}
	children, err := h.store.ListChildren(context.Background(), s1.ID)
	if err != nil {
		t.Fatalf("ListChildren: %v", err)
	}
	if len(children) != 0 {
		t.Fatalf("切回空白页后手敲 /side 不得误挂载到旧会话 %s，got children=%+v", s1.ID, children)
	}
}

func TestCollabDynamicRightPanelsCoexistWithSplitView(t *testing.T) {
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	m := locales.In("zh-Hans")
	now := time.Now().UnixMilli()

	s1 := seedTestSession(t, h, "分屏左主会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "左侧对话内容"}}, Timestamp: now - 2000},
	})
	s2 := seedTestSession(t, h, "分屏右对照会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "右侧对话内容"}}, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)

	// 1. 通过侧栏「打开方式 › 分屏」激活双会话分屏（对齐 Electron 入口）。
	openSplitViaSidebarMenu(t, h, m, s2.ID)
	if !h.app.Composer.Panes.IsSplit() {
		t.Fatal("通过侧栏「打开方式 › 分屏」应开启双会话分屏")
	}

	// 2. 验证右侧面板开始页顶层平铺呈现原生 subagents 与 side-chat 入口。
	h.setPanelOpen(true)
	h.notifyAll()
	h.settle()
	if !h.tester.HasText(m.SubagentsPanelTitle()) || !h.tester.HasText(m.SideChatPanelTitle()) {
		t.Fatalf("右侧面板开始页应呈现子智能体与侧边聊天原生入口，画面=%q", h.tester.Texts())
	}

	// 3. 通过全局快捷键 ⌥⌘U 打开子智能体面板，再按 ⌥⌘S 打开侧边聊天面板，与 split-view 明暗双主题同屏共存不崩溃。
	h.tester.Key(ui.Cmd|ui.Alt, ui.KeyU)
	h.settle()
	if tab, ok := h.activePanelTab(); !h.app.panelCtrl.IsPanelOpen() || !ok || tab.Kind != string(statewf.PanelSubagents) {
		t.Fatalf("按 ⌥⌘U 应打开原生 subagents 面板，open=%v active=%+v", h.app.panelCtrl.IsPanelOpen(), tab)
	}
	if !h.app.Composer.Panes.IsSplit() {
		t.Fatal("打开 subagents 面板不应破坏双会话分屏")
	}

	h.tester.Key(ui.Cmd|ui.Alt, ui.KeyS)
	h.settle()
	if tab, ok := h.activePanelTab(); !h.app.panelCtrl.IsPanelOpen() || !ok || tab.Kind != string(statewf.PanelSideChat) {
		t.Fatalf("按 ⌥⌘S 应打开原生 side-chat 面板，open=%v active=%+v", h.app.panelCtrl.IsPanelOpen(), tab)
	}
	if !h.app.Composer.Panes.IsSplit() {
		t.Fatal("打开 side-chat 面板不应破坏双会话分屏")
	}

	// 切换暗色主题渲染数帧，验证明暗双主题与分屏+协作面板同屏无崩溃。
	h.app.Prefs.SetTheme("dark")
	h.notifyAll()
	h.settle()
	if !h.app.Composer.Panes.IsSplit() || !h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("暗色主题切换后双分屏与右侧协作面板应持续保持稳定")
	}
	h.app.Prefs.SetTheme("light")
	h.notifyAll()
	h.settle()

	// 4. 分屏与右侧面板同开时尝试停用常驻核心协作模块均被拒绝，分屏与右侧面板保持完好。
	if err := h.app.actions.SetPluginEnabled("plume.subagents", false); err == nil {
		t.Fatal("常驻核心模块 plume.subagents 必须拒绝停用")
	}
	if err := h.app.actions.SetPluginEnabled("plume.side-chat", false); err == nil {
		t.Fatal("常驻核心模块 plume.side-chat 必须拒绝停用")
	}
	h.settle()
	if !h.app.Composer.Panes.IsSplit() || !h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("拒绝停用常驻协作模块后双会话分屏与右侧面板应保持完好")
	}
	_ = s2
}
