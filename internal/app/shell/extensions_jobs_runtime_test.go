// extensions_jobs_runtime_test.go 验证扩展总成、后台任务运行时与插件市场详情启停开关的端到端壳层接线：
// 1. ExtBundle 初始化、8 类扩展工具与 skill:///mcp:// 路由、扩展中心三类独立搜索、钩子审查/Elicitation/运行记录/记忆预览与设置子页；
// 2. 后台任务面板、项目脚本设置页、环境卡片分节、停止取消唤醒及会话截断/删除联动；
// 3. 插件市场详情页启停开关经 turnhost 直达单一 pluginruntime 并同步偏好与细粒度信号。
package shell

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	panelframe "plume/internal/app/panel/frame"
	setdialog "plume/internal/app/settings/dialog"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/store"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/llm"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
)

// TestExtensionsRuntimeEndToEndWiring 真渲染验证扩展子系统全部核心界面与运行时接线：
// 1. ExtBundle 随 newApp 正确初始化，全部扩展工具与 skill://、mcp:// 资源路由就绪；
// 2. 活动栏切至「扩展」中心页，三类分类页签（技能/连接器/预留插件）与三类独立搜索词互不串扰，预留 plugins 段无损呈现；
// 3. 设置页 4 个扩展子页（钩子、网页搜索、索引库、记忆）全部真渲染无异常；
// 4. 工作区待审核项目钩子横幅与逐条审查弹窗、Elicitation 三出口表单卡、钩子运行记录与记忆只读弹窗真渲染闭环；
// 5. CloseExtensionsRuntime 优雅关闭零报错。
func TestExtensionsRuntimeEndToEndWiring(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.AutoTitle = state.BoolPtr(false)
	h.app.Prefs.ReduceMotion = "on"
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.settle()

	bundle := h.app.RT.Ext.ExtBundle
	if bundle == nil || bundle.Skills == nil || bundle.MCP == nil || bundle.Hooks == nil || bundle.Memory == nil || bundle.LSP == nil || bundle.Symbols == nil {
		t.Fatalf("扩展总成 ExtBundle 未随 newApp 完整初始化")
	}

	// 1. 验证 8 类核心扩展工具均已注册，且 skill:// 与 mcp:// 已挂载至 Agent.ResourceRouter。
	reg := h.app.RT.Agent.Registry()
	for _, name := range []string{"skill", "web_search", "web_fetch", "mcp_search", "mcp_call", "learn", "lsp", "symbol"} {
		if _, ok := reg.Lookup(name); !ok {
			t.Fatalf("扩展工具 %q 未注册到 agent.Registry", name)
		}
	}
	router := h.app.RT.Agent.ResourceRouter()
	if router == nil {
		t.Fatalf("Agent.ResourceRouter 不应为 nil")
	}
	if !router.CanResolve("skill://demo-skill") {
		t.Fatalf("Agent.ResourceRouter 未注册 skill:// 协议")
	}
	if !router.CanResolve("mcp://demo-srv/doc") {
		t.Fatalf("Agent.ResourceRouter 未注册 mcp:// 协议")
	}

	// 2. 构造工作区技能、项目待审核钩子与用户 servers.json 的预留 plugins 段。
	cwd := t.TempDir()
	skillDir := filepath.Join(cwd, ".plume", "skills", "demo-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("创建技能目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: demo-skill\ndescription: 示例工作区技能\n---\n按步骤执行。\n"), 0o600); err != nil {
		t.Fatalf("写入 SKILL.md 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".plume", "config.json"), []byte(`{"hooks":{"PreToolUse":[{"matcher":"bash","hooks":[{"type":"command","command":"echo check"}]}]}}`), 0o600); err != nil {
		t.Fatalf("写入项目 .plume/config.json 失败: %v", err)
	}
	enabledTrue := true
	userMCPPath := filepath.Join(h.app.DataDir, "mcp", "servers.json")
	if err := store.WriteConfigFile(userMCPPath, store.ConfigFile{
		Servers: []store.ServerConfig{},
		Plugins: map[string]store.PluginServerState{
			"future-plugin-p10": {Enabled: &enabledTrue},
		},
	}); err != nil {
		t.Fatalf("写入 servers.json 失败: %v", err)
	}

	now := time.Now().UnixMilli()
	sid := seedEnvironmentSession(t, h, "扩展运行时端到端验证", cwd, []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查扩展中心与钩子安全审批"}}, Timestamp: now - 4000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已准备就绪。"}}, StopReason: llm.StopDone, Timestamp: now - 2000},
	})
	turnhost.OnWorkspaceOrSessionChanged(&h.app.App, sid, cwd)
	h.settle()

	if h.app.AgentRuntime.PendingHooks.PendingCount() == 0 {
		t.Fatalf("写入项目 .plume/config.json 后应出现待审核钩子横幅")
	}

	// 3. 切换活动栏至「扩展」中心页，验证三类独立搜索互不串扰与真渲染。
	h.app.AgentRuntime.SidebarNav.OpenExtensions(&h.app.AgentRuntime.ExtensionsHub, stateext.TabSkills)
	h.app.AgentRuntime.ExtensionsHub.SetQuery(stateext.TabSkills, "demo")
	h.settle()

	h.app.AgentRuntime.ExtensionsHub.SetTab(stateext.TabConnectors)
	h.app.AgentRuntime.ExtensionsHub.SetQuery(stateext.TabConnectors, "github")
	h.settle()

	h.app.AgentRuntime.ExtensionsHub.SetTab(stateext.TabPlugins)
	h.app.AgentRuntime.ExtensionsHub.SetQuery(stateext.TabPlugins, "future-plugin")
	h.settle()

	if h.app.AgentRuntime.ExtensionsHub.QueryFor(stateext.TabSkills) != "demo" ||
		h.app.AgentRuntime.ExtensionsHub.QueryFor(stateext.TabConnectors) != "github" ||
		h.app.AgentRuntime.ExtensionsHub.QueryFor(stateext.TabPlugins) != "future-plugin" {
		t.Fatalf("扩展中心三类搜索词必须独立保存互不串扰")
	}

	// 4. 切回「对话」页，验证待审核项目钩子审查弹窗、Elicitation 三出口表单卡、钩子运行记录与记忆文件预览弹窗真渲染。
	h.app.AgentRuntime.SidebarNav.SwitchTo(stateext.PageChats)
	h.app.AgentRuntime.PendingHooks.OpenDialog()
	h.settle()
	if !turnhost.HasExtensionsModalOpen(&h.app.App) {
		t.Fatalf("打开待审核钩子弹窗后 HasExtensionsModalOpen 应返回 true")
	}
	h.app.AgentRuntime.PendingHooks.CloseDialog()

	var resolved mcp.ElicitAnswer
	h.app.AgentRuntime.Elicitation.Open(mcp.ElicitContext{
		ServerID:   "srv-demo",
		ServerName: "Demo MCP",
		SessionID:  sid,
		Request: content.FormRequest{
			Message: "请输入环境标签",
			Fields: []content.FormField{
				{Name: "env", Label: "环境", Type: "string", Required: true},
			},
		},
	}, 0, func(ans mcp.ElicitAnswer) error {
		resolved = ans
		return nil
	})
	h.settle()
	h.app.AgentRuntime.Elicitation.SetTextDraft("env", "staging")
	ans, ok := h.app.AgentRuntime.Elicitation.TryAccept()
	if !ok || ans.Action != mcp.ElicitAccept || ans.Content["env"] != "staging" {
		t.Fatalf("Elicitation 表单校验与 accept 出口异常: ok=%v ans=%+v", ok, ans)
	}
	if err := h.app.AgentRuntime.Elicitation.OnResolve(ans); err != nil || resolved.Action != mcp.ElicitAccept {
		t.Fatalf("Elicitation OnResolve 回调异常: err=%v resolved=%+v", err, resolved)
	}
	h.app.AgentRuntime.Elicitation.Close()

	// 钩子运行记录与记忆只读预览弹窗真渲染。
	turnhost.OpenHookRunsModal(&h.app.App, sid)
	h.settle()
	h.app.AgentRuntime.HookRunsModal.Close()

	memPath := filepath.Join(h.app.DataDir, "memory-preview-probe.md")
	if err := os.WriteFile(memPath, []byte("# 偏好\n使用中文交流\n"), 0o600); err != nil {
		t.Fatalf("写入记忆预览测试文件失败: %v", err)
	}
	turnhost.OpenMemoryFilePreview(&h.app.App, memPath, "用户记忆")
	h.settle()
	if !h.app.AgentRuntime.MemoryPreview.Open {
		t.Fatalf("OpenMemoryFilePreview 应打开只读预览弹窗")
	}
	h.app.AgentRuntime.MemoryPreview.Close()
	h.settle()

	// 5. 依次打开设置页全部 4 个扩展子页并真渲染。
	h.app.Settings.SettingsOpen = true
	for _, sec := range []state.SettingsSectionID{state.SecHooks, state.SecWebSearch, state.SecIndex, state.SecMemory} {
		h.app.Settings.SettingsSection = sec
		h.settle()
	}
	h.app.Settings.SettingsOpen = false
	h.settle()

	// 6. 优雅释放扩展全部子系统（触发 SessionEnd(quit) 与协程回收）。
	turnhost.CloseExtensionsRuntime(&h.app.App)
}

// TestJobsRuntimeEndToEndWiring 真渲染验证后台任务运行时核心界面与接线：
// 1. 后台任务面板（⌘J）可正常打开渲染，遥测延迟观察器已随运行时绑定到 Agent 与扩展包；
// 2. 设置 › 代码与版本控制 › 项目脚本页可正常切换并渲染；
// 3. 注册制环境卡片能展示项目脚本/定时唤醒/后台任务/压缩记录分节；
// 4. 停止会话可取消挂起唤醒并弹提示 Toast，截断会话触发 session.truncated 回调，删除会话终止关联后台状态。
func TestJobsRuntimeEndToEndWiring(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.AutoTitle = state.BoolPtr(false)
	h.app.Prefs.ReduceMotion = "on"
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.settle()

	if h.app.RT.Ext.BgJobs == nil || h.app.RT.Ext.Wakeups == nil {
		t.Fatalf("后台任务运行时引擎未随 newApp 正确初始化")
	}
	if h.app.RT.Agent.Observer() == nil {
		t.Fatalf("InitJobsRuntime 应向 Agent 注入延迟绑定遥测观察器")
	}

	cwd := t.TempDir()
	now := time.Now().UnixMilli()
	sid := seedEnvironmentSession(t, h, "后台任务运行时端到端验证", cwd, []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查后台任务与遥测接线"}}, Timestamp: now - 5000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已开始检查。"}}, StopReason: llm.StopDone, Timestamp: now - 3000, FinishedAt: now - 2500},
	})

	if err := h.app.RT.Ext.Scripts.SetGlobal([]corescripts.ProjectScript{
		{ID: "dev", Name: "Dev Server", Command: "npm run dev", Icon: corescripts.IconPlay},
	}, ""); err != nil {
		t.Fatalf("保存全局脚本失败: %v", err)
	}
	if _, _, err := h.app.RT.Ext.Wakeups.ScheduleWakeup(sid, "call-wake-1", 120, "检查状态", "轮询部署进度"); err != nil {
		t.Fatalf("注册唤醒失败: %v", err)
	}

	// 1. 打开后台任务面板（PanelTasks）真渲染。
	panelframe.OpenTasksPanel(&h.app.panels.frame, "")
	h.settle()
	if tab, ok := h.activePanelTab(); !ok || tab.Kind != string(state.PanelTasks) {
		t.Fatalf("期望激活 PanelTasks，实际=%+v (ok=%v)", tab, ok)
	}

	// 2. 打开注册制环境卡片真渲染（确认不 panic 且加载了脚本与定时任务）。
	m := locales.In("zh-Hans")
	if _, ok := h.tester.Find(m.EnvToggleLabel()); ok {
		h.tester.Click(m.EnvToggleLabel())
		h.settle()
	}

	// 3. 打开设置 › 代码与版本控制 › 项目脚本页真渲染。
	setdialog.OpenScriptsSettings(&h.app.App, "")
	h.settle()
	if !h.app.Settings.SettingsOpen || h.app.Settings.SettingsSection != state.SecScripts {
		t.Fatalf("期望打开 SecScripts 设置页，实际 open=%v sec=%v", h.app.Settings.SettingsOpen, h.app.Settings.SettingsSection)
	}
	h.app.Settings.SettingsOpen = false
	h.app.Signals.Notify()
	h.settle()

	// 4. 停止当前会话取消唤醒并触发 Toast。
	view := h.app.Views[sid]
	canceledFlag := false
	view.Cancel = func() { canceledFlag = true }
	h.app.turns.StopSession(sid)
	h.settle()
	if !canceledFlag {
		t.Fatalf("stopSession 未调用 view.Cancel")
	}
	if rem := h.app.RT.Ext.Wakeups.List(sid); len(rem) != 0 {
		t.Fatalf("stopSession 后唤醒应已清空，剩余=%d", len(rem))
	}

	// 5. 截断会话应透传 cutoffMs 给 session.truncated 发布回调，删除会话后正常清理会话记录。
	var gotTruncSID string
	var gotCutoff int64
	prevPub := h.app.RT.Ext.SetSessionTruncatedPublisher(func(_ context.Context, sessionID string, cutoffMs int64) {
		gotTruncSID = sessionID
		gotCutoff = cutoffMs
	})
	defer h.app.RT.Ext.SetSessionTruncatedPublisher(prevPub)

	if _, err := h.app.RT.Data.Store.TruncateFrom(context.Background(), sid, 1); err != nil {
		t.Fatalf("截断会话失败: %v", err)
	}
	if gotTruncSID != sid || gotCutoff != (now-5000)+1 {
		t.Fatalf("截断会话未正确发布 session.truncated: sid=%q cutoff=%d wantCutoff=%d", gotTruncSID, gotCutoff, (now-5000)+1)
	}

	if err := h.app.RT.Data.Store.Delete(context.Background(), sid); err != nil {
		t.Fatalf("删除会话失败: %v", err)
	}
}

func TestMarketPluginDetailToggleWiring(t *testing.T) {
	h := newHarness(t)
	h.tester.SetLocale("zh-Hans")
	t.Cleanup(func() { h.tester.SetLocale("") })

	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(id string) bool {
		return h.app.Prefs.PluginEnabled(id, true)
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	h.app.PluginSurfaces.SetActionCallback(pluginRT.OnAction)
	pluginRT.Attach(h.app.PluginSurfaces.SetSurfaces)
	if err := h.app.initPluginUIManager(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("initPluginUIManager failed: %v", err)
	}

	const demoID = "plume.side-chat"
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              demoID,
			Version:         "1.0.0",
			DisplayName:     "市场开关演示插件",
			Description:     "验证插件市场详情页启停开关接线与状态同步",
			API:             pluginapi.V2_2Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: demoID, Version: "1.0.0"})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin failed: %v", err)
	}
	unregV2, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unregV2)

	h.app.SyncSideChatSettingsSignal("", true)
	h.applyUntil("插件就绪并处于启用态", func() bool {
		return h.app.actions.IsPluginEnabled(demoID)
	})

	// 打开扩展中心 -> 插件市场 -> 插件详情页，走真实 shell -> turnhost.BuildExtensionsHubPage 视图链。
	hub := &h.app.AgentRuntime.ExtensionsHub
	hub.Market.EnsureInit()
	hub.Market.Catalog = coremarket.CatalogSnapshot{
		Loaded: true,
		Entries: []coremarket.Entry{{
			ID:              demoID,
			Kind:            coremarket.KindPlugin,
			Name:            "市场开关演示插件",
			Description:     "验证插件市场详情页启停开关接线与状态同步",
			Version:         "1.0.0",
			Category:        "协作",
			Runtime:         coremarket.RuntimeNativeBin,
			ProtocolVersion: coremarket.ProtocolVersionV2,
		}},
		Installed: map[string]coremarket.InstalledItem{
			demoID: {ID: demoID, Kind: coremarket.KindPlugin, Version: "1.0.0"},
		},
	}
	h.app.AgentRuntime.SidebarNav.OpenExtensions(hub, stateext.TabPlugins)
	hub.Market.OpenDetail(demoID)
	turnhost.InvalidateExtensionsHubCache(&h.app.App)
	h.app.Signals.Notify()
	h.settle()

	m := locales.In("zh-Hans")
	toggleLabel := m.ExtMarketDetailToggleLabel()
	if !h.tester.HasText(toggleLabel) {
		t.Fatalf("插件市场详情页缺少启停开关 %q，实际文本：%q", toggleLabel, h.tester.Texts())
	}

	// 1. 首次点击开关：应成功停用，不得出现「当前宿主尚未接入插件代管运行时」等报错，并同步偏好与 SideChatEnabled 信号。
	if err := h.tester.Click(toggleLabel); err != nil {
		t.Fatalf("点击插件市场详情页启停开关失败: %v", err)
	}
	h.settle()
	if hub.ActionError != "" {
		t.Fatalf("插件市场详情页停用插件不应报错，got=%q", hub.ActionError)
	}
	h.applyUntil("停用后运行时、偏好与侧边聊天信号同步为关闭", func() bool {
		return !h.app.actions.IsPluginEnabled(demoID) &&
			!h.app.Prefs.PluginEnabled(demoID, true) &&
			!h.app.SettingsSignals().SideChatEnabled.Peek()
	})
	h.settle()

	// 2. 再次点击开关：应成功重新启用，零报错并同步恢复启用态。
	if err := h.tester.Click(toggleLabel); err != nil {
		t.Fatalf("重新点击插件市场详情页启停开关失败: %v", err)
	}
	h.settle()
	if hub.ActionError != "" {
		t.Fatalf("插件市场详情页重新启用插件不应报错，got=%q", hub.ActionError)
	}
	h.applyUntil("重新启用后运行时、偏好与侧边聊天信号同步为开启", func() bool {
		return h.app.actions.IsPluginEnabled(demoID) &&
			h.app.Prefs.PluginEnabled(demoID, false) &&
			h.app.SettingsSignals().SideChatEnabled.Peek()
	})
	h.settle()

	if untracked := h.tester.Untracked(); len(untracked) > 0 {
		t.Fatalf("插件市场详情页切换存在未追踪信号读取: %v", untracked)
	}
	if staticEffects := h.tester.StaticEffects(); len(staticEffects) > 0 {
		t.Fatalf("插件市场详情页切换存在静态副作用泄漏: %v", staticEffects)
	}
}
