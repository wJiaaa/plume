// rail_panel_lifecycle_test.go 验证右侧面板外提常驻、切页同步作用域归属以及主窗模态单点策略在 WebView 遮挡与快捷键间的一致性。
package shell

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/uischema"

	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/core/session"
)

func TestSidePanelPersistsAndSyncsScopeAcrossStandalonePages(t *testing.T) {
	h, chatID, borrowedPageID, _ := setupChromeTSXRailHarness(t, mainChromeProfiles[0], "on")

	dirs := scopeDirs(t, "chat", "rail")
	chatDir, railDir := dirs[0], dirs[1]
	h.app.PatchSessionSummary(chatID, func(sum *session.Summary) {
		sum.CWD = chatDir
	})
	h.app.sessions.OpenSession(chatID)
	h.applyUntil("主对话加载", func() bool { v := h.app.Views[chatID]; return v != nil && !v.Loading })

	// 在对话页打开右侧面板与文件树页签。
	h.setPanelOpen(true)
	panelfiles.OpenFilesPanelFor(&h.app.App, &h.app.panels.files, chatDir, nil)
	h.notifyWithLayout()
	h.settle()

	if !h.app.panelCtrl.PanelHandle().Valid() {
		t.Fatal("对话页打开右侧面板后 panel-shell 句柄应有效")
	}
	if h.app.PanelSessionID() != chatID {
		t.Fatalf("对话页 PanelSessionID 应为 %q，实际=%q", chatID, h.app.PanelSessionID())
	}

	// 为常驻 TSX 独立页声明指向 railDir 的借用右侧面板作用域，切入后打开右侧面板建立基线句柄。
	wantScopeKey := state.PanelScopeKey(borrowedPageID, "proj-b")
	h.app.declareRailPanelScope(borrowedPageID, state.PanelScope{
		Key:      "proj-b",
		Default:  railDir,
		Projects: []state.PanelScopeProject{{ID: "pb", Name: "项目乙", Dir: railDir}},
	})
	h.app.OpenPluginRailPage(borrowedPageID)
	if h.app.PanelSessionID() != wantScopeKey || h.app.railPanel.applied != wantScopeKey {
		t.Fatalf("切到借用面板独立页必须在 Frame 前同步切换作用域：sid=%q applied=%q want=%q",
			h.app.PanelSessionID(), h.app.railPanel.applied, wantScopeKey)
	}
	if gotCWD := h.app.PanelSessionCWD(); !samePath(gotCWD, railDir) {
		t.Fatalf("切到借用面板独立页后 PanelSessionCWD 应同步为 %q，实际=%q", railDir, gotCWD)
	}
	h.setPanelOpen(true)
	panelfiles.OpenFilesPanelFor(&h.app.App, &h.app.panels.files, railDir, nil)
	h.notifyWithLayout()
	h.settle()

	borrowedHandle := h.app.panelCtrl.PanelHandle()
	if !borrowedHandle.Valid() {
		t.Fatal("借用面板独立页打开右侧面板后句柄应有效")
	}

	// 1. 从借用面板独立页直接切回对话页：Frame 前同步恢复对话作用域，且复用同一外提常驻面板实例（零销毁重建）。
	h.app.LeavePluginRailPage()
	if h.app.PanelSessionID() != chatID || h.app.railPanel.applied != "" {
		t.Fatalf("离开借用页切回对话页必须在 Frame 前同步恢复对话作用域：sid=%q applied=%q",
			h.app.PanelSessionID(), h.app.railPanel.applied)
	}
	if !h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("切回对话页后应同步恢复对话页先前保存的右侧面板展开状态")
	}
	h.tester.Frame()
	if gotHandle := h.app.panelCtrl.PanelHandle(); gotHandle != borrowedHandle {
		t.Fatalf("借用页与对话页间切换应复用同一外提常驻右侧面板实例，不应销毁重建：before=%v after=%v", borrowedHandle, gotHandle)
	}

	// 2. 再次从对话页切回借用面板独立页：同步切换作用域且常驻实例不变。
	h.app.OpenPluginRailPage(borrowedPageID)
	if h.app.PanelSessionID() != wantScopeKey || h.app.railPanel.applied != wantScopeKey {
		t.Fatalf("再次切入借用页应立即同步切换作用域：sid=%q applied=%q", h.app.PanelSessionID(), h.app.railPanel.applied)
	}
	h.tester.Frame()
	if gotHandle := h.app.panelCtrl.PanelHandle(); gotHandle != borrowedHandle {
		t.Fatalf("对话页切回借用页时外提常驻右侧面板实例不应重建：before=%v after=%v", borrowedHandle, gotHandle)
	}

	// 3. 切到无右面板的独立页（扩展中心 via OpenPluginMarket）：同步归还对话作用域并卸载右面板，再切回对话页不误绑 railDir。
	h.app.panels.frame.OpenPluginMarket()
	if h.app.railPanel.applied != "" || h.app.PanelSessionID() != chatID {
		t.Fatalf("经 OpenPluginMarket 切扩展中心应同步复位面板作用域：sid=%q applied=%q", h.app.PanelSessionID(), h.app.railPanel.applied)
	}
	h.tester.Frame()
	if h.app.panelCtrl.PanelHandle().Valid() {
		t.Fatal("无右面板的扩展中心页不应继续挂载右侧面板")
	}
	h.app.AgentRuntime.LeaveExtensions()
	h.app.SyncStageNav()
	h.tester.Frame()
	if !h.app.panelCtrl.PanelHandle().Valid() || !h.app.panelCtrl.IsPanelOpen() || !samePath(h.app.PanelSessionCWD(), chatDir) {
		t.Fatalf("从扩展中心切回对话页应恢复对话面板与目录：valid=%v open=%v cwd=%q",
			h.app.panelCtrl.PanelHandle().Valid(), h.app.panelCtrl.IsPanelOpen(), h.app.PanelSessionCWD())
	}

	// 4. 直接经 SidebarNav.SwitchTo("extensions") 触发兜底 ui.Watch：必须在同帧同步复位作用域（无 c.Post 延迟错绑）。
	h.app.OpenPluginRailPage(borrowedPageID)
	h.tester.Frame()
	h.app.AgentRuntime.SidebarNav.SwitchTo("extensions")
	h.app.SyncStageNav()
	h.tester.Frame()
	if h.app.railPanel.applied != "" || h.app.PanelSessionID() != chatID {
		t.Fatalf("兜底 ui.Watch 切到扩展中心必须在同帧同步复位面板作用域（零 c.Post 滞后）：sid=%q applied=%q",
			h.app.PanelSessionID(), h.app.railPanel.applied)
	}
	if h.app.panelCtrl.PanelHandle().Valid() {
		t.Fatal("同帧切到扩展中心后右侧面板必须已卸载")
	}

	// 5. 切到取消借用右面板的插件独立页（无右面板独立页）再切回对话页：作用域与面板生命周期一致。
	h.app.AgentRuntime.LeaveExtensions()
	h.app.declareRailPanelScope(borrowedPageID, state.PanelScope{})
	h.app.OpenPluginRailPage(borrowedPageID)
	h.tester.Frame()
	if h.app.railPanel.applied != "" || h.app.PanelSessionID() != chatID {
		t.Fatalf("无右面板独立页不应劫持面板作用域：sid=%q applied=%q", h.app.PanelSessionID(), h.app.railPanel.applied)
	}
	if h.app.panelCtrl.PanelHandle().Valid() {
		t.Fatal("未借用右面板的插件独立页不应挂载右侧面板")
	}
	h.app.LeavePluginRailPage()
	h.tester.Frame()
	if !h.app.panelCtrl.PanelHandle().Valid() || !h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("从无右面板插件独立页切回对话页后右侧面板应正常恢复")
	}

	panelframe.SetPanelMaximized(&h.app.panels.frame, false)
	h.settle()
	if got := h.tester.Untracked(); len(got) != 0 {
		t.Fatalf("存在未跟踪信号读取：%v", got)
	}
	if got := h.tester.OwnedWrites(); len(got) != 0 {
		t.Fatalf("存在构建期信号写入：%v", got)
	}
	if got := h.tester.StaticEffects(); len(got) != 0 {
		t.Fatalf("存在静态无依赖 Effect：%v", got)
	}
}

func TestLayeredModalPolicyMatchesWebViewOcclusionAndShortcuts(t *testing.T) {
	h := newHarness(t)
	h.app.pluginUIMgr = htmlhost.NewManager(htmlhost.ManagerConfig{SessionIDFn: h.app.RT.CurrentSessionID})
	t.Cleanup(h.app.pluginUIMgr.Close)
	h.app.SetSidebarOpen(true)
	h.settle()

	// 1. 仅打开设置页：SlotPanel 遮挡、SlotSettings 保持可见；Cmd+K 可顶掉设置页，Cmd+B 被暗幕阻塞。
	h.app.OpenSettings(statenav.SecPlugins)
	h.settle()
	m := h.app.mainModalState()
	if !m.Settings || m.SettingsChild || !m.HasBackdrop() || !m.CanLeaveSettings() || m.OccludesSettingsWebView() {
		t.Fatalf("仅开设置页时模态事实异常：%#v", m)
	}
	if !h.app.pluginUIMgr.IsOccludedFor(uischema.SlotPanel) || h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) {
		t.Fatal("仅开设置页时仅 SlotPanel 应被遮挡，SlotSettings 不应被自身遮挡")
	}
	h.app.triggerToggleSidebarShortcut()
	if !h.app.SidebarOpen {
		t.Fatal("设置页打开时 Cmd+B 必须被暗幕模态阻塞")
	}

	// 2. 设置页叠加模型子弹窗：SlotSettings 与 SlotPanel 均遮挡，且 Cmd+K 不可顶掉设置页。
	h.app.OpenSettings(statenav.SecModels)
	h.app.settings.providers.ModelsState().OpenFetchModal("custom", []string{"m1"})
	h.settle()
	m = h.app.mainModalState()
	if !m.Settings || !m.SettingsChild || m.CanLeaveSettings() || !m.OccludesSettingsWebView() {
		t.Fatalf("设置页叠加子弹窗时模态事实异常：%#v", m)
	}
	if !h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) || !h.app.pluginUIMgr.IsOccludedFor(uischema.SlotPanel) {
		t.Fatal("设置页叠加子弹窗时 SlotSettings 与 SlotPanel 均须被遮挡")
	}
	h.app.triggerCmdKShortcut()
	if h.app.MainWindow().CmdK.IsOpen() || !h.app.Settings.SettingsOpen {
		t.Fatal("设置页有二级子弹窗时 Cmd+K 不得顶掉设置页")
	}
	h.app.settings.providers.ModelsState().SetFetchModal(nil)

	// 3. 设置页叠加更新重启确认框：同样阻断设置页 WebView 与 Cmd+K 切出。
	h.app.HostRuntime.Upd.RelaunchConfirmOpen = true
	h.app.BumpUpd()
	h.settle()
	m = h.app.mainModalState()
	if !m.Update || !m.OccludesSettingsWebView() || m.CanLeaveSettings() {
		t.Fatalf("更新重启确认框叠加设置页时模态事实异常：%#v", m)
	}
	if !h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) {
		t.Fatal("更新重启确认框打开时必须遮挡 SlotSettings")
	}
	h.app.triggerCmdKShortcut()
	if h.app.MainWindow().CmdK.IsOpen() || !h.app.Settings.SettingsOpen {
		t.Fatal("更新重启确认框打开时 Cmd+K 不得顶掉设置页")
	}
	h.app.HostRuntime.Upd.RelaunchConfirmOpen = false
	h.app.BumpUpd()
	h.settle()

	// 4. 清除子模态后，Cmd+K 可干净切出设置页并打开 Cmd+K，此时 SlotSettings/SlotPanel 仍受 Cmd+K 遮挡。
	h.app.triggerCmdKShortcut()
	h.settle()
	if h.app.Settings.SettingsOpen || !h.app.MainWindow().CmdK.IsOpen() {
		t.Fatalf("无阻塞子模态时 Cmd+K 应切出设置页并打开命令面板：settings=%v cmdk=%v", h.app.Settings.SettingsOpen, h.app.MainWindow().CmdK.IsOpen())
	}
	if !h.app.pluginUIMgr.IsOccludedFor(uischema.SlotPanel) || !h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) {
		t.Fatal("Cmd+K 打开时应遮挡主窗与设置槽位 WebView")
	}

	// 5. 再按 Cmd+K 关闭命令面板，全部模态与遮挡归零。
	h.app.triggerCmdKShortcut()
	h.settle()
	if h.app.mainModalState().HasBackdrop() || h.app.pluginUIMgr.IsOccludedFor(uischema.SlotPanel) || h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) {
		t.Fatal("关闭全部模态后模态事实与插件遮挡均应归零")
	}

	// 6. 仅打开侧栏下拉菜单或输入框自动补全等非暗幕浮层时，外部插件 WebView 不得退出 placement 闪白。
	h.app.SessionList.ProjectSortMenuOpen = true
	h.app.SidebarSignals().BumpMenus()
	h.settle()
	if !h.app.hasAnyOverlayOpen() {
		t.Fatal("侧栏排序下拉菜单打开时 hasAnyOverlayOpen 应为 true")
	}
	if h.app.pluginUIMgr.IsOccludedFor(uischema.SlotPanel) || h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) {
		t.Fatal("侧栏下拉菜单属于非暗幕浮层，不得令插件 WebView 退出 placement")
	}
	h.app.SessionList.ProjectSortMenuOpen = false
	h.app.SidebarSignals().BumpMenus()
	h.app.Composer.Ac.Open = true
	h.app.Composer.ComposerSignals().BumpAutocomplete()
	h.settle()
	if !h.app.hasAnyOverlayOpen() {
		t.Fatal("输入框自动补全打开时 hasAnyOverlayOpen 应为 true")
	}
	if h.app.pluginUIMgr.IsOccludedFor(uischema.SlotPanel) || h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) {
		t.Fatal("自动补全属于非暗幕浮层，不得令插件 WebView 退出 placement")
	}
	h.app.Composer.Ac.Open = false
	h.app.Composer.ComposerSignals().BumpAutocomplete()
	h.settle()
}
