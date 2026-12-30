// navigation_test.go 验证舞台布局信号、侧栏响应式信号、快捷导航/悬停状态与设置导航分组元数据的核心契约。
package navigation

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

func TestWindowLayoutSignalsSnapshotSummaryAndEpochs(t *testing.T) {
	initial := StageNavSnapshot{
		CurrentID:      "s1",
		SplitShare:     float32(math.NaN()),
		DraftEpoch:     2,
		NavEpoch:       5,
		PanelSessionID: "s1",
		PanelOpen:      true,
		PanelMax:       false,
	}
	layout := NewWindowLayoutSignals(initial, true)
	if layout.StageNav.Peek().SplitShare != 0 {
		t.Fatalf("初始 NaN SplitShare 必须归一化为 0，got=%v", layout.StageNav.Peek().SplitShare)
	}

	var (
		navUpdates   int
		lastNav      StageNavSnapshot
		sidebarOpen  bool
		widthRev     uint64
		dragging     bool
		panelGeomRev uint64
	)
	tt := ui.NewTester(func() {
		ui.Watch(layout.StageNav.Get, func(cur, _ StageNavSnapshot) {
			navUpdates++
			lastNav = cur
		})
		ui.DynamicOn(layout.SidebarOpen.Get, func(v bool) { sidebarOpen = v })
		ui.DynamicOn(layout.SidebarWidthRev.Get, func(v uint64) { widthRev = v })
		ui.DynamicOn(layout.IsSidebarResizerDragging, func(v bool) { dragging = v })
		ui.DynamicOn(layout.PanelGeomRev.Get, func(v uint64) { panelGeomRev = v })
	}, 320, 200)
	defer tt.Close()
	tt.Frame()

	if navUpdates != 1 || !sidebarOpen || widthRev != 0 || dragging || panelGeomRev != 0 {
		t.Fatalf("首帧订阅状态不符：navUpdates=%d sidebarOpen=%v widthRev=%d dragging=%v panelGeomRev=%d",
			navUpdates, sidebarOpen, widthRev, dragging, panelGeomRev)
	}

	// 同值快照（含 NaN/Inf 归一化为 0）应去重且不触发新通知。
	dup := initial
	dup.SplitShare = float32(math.Inf(1))
	if layout.CommitStageNav(dup) {
		t.Fatal("归一化后与当前一致的快照不应重复发布")
	}
	tt.Frame()
	if navUpdates != 1 {
		t.Fatalf("重复提交不应唤醒 StageNav 订阅者，got=%d", navUpdates)
	}

	// 静默更新面板摘要与递增世代不应立刻推送，须在 ApplyCachedMeta + CommitStageNav 时原子合流发布。
	layout.SetPanelSummaryQuiet("s2", true, true)
	if got := layout.NextDraftEpoch(); got != 3 {
		t.Fatalf("NextDraftEpoch 应返回 3，got=%d", got)
	}
	if got := layout.NextNavEpoch(); got != 6 {
		t.Fatalf("NextNavEpoch 应返回 6，got=%d", got)
	}
	tt.Frame()
	if navUpdates != 1 {
		t.Fatalf("SetPanelSummaryQuiet 与世代递增不应单独推送 StageNav，got=%d", navUpdates)
	}

	captured := layout.ApplyCachedMeta(StageNavSnapshot{
		CurrentID:  "s2",
		SplitShare: float32(math.Inf(-1)),
	})
	if captured.DraftEpoch != 3 || captured.NavEpoch != 6 ||
		captured.PanelSessionID != "s2" || !captured.PanelOpen || !captured.PanelMax ||
		captured.SplitShare != 0 {
		t.Fatalf("ApplyCachedMeta 回填结果异常：%+v", captured)
	}
	if !layout.CommitStageNav(captured) {
		t.Fatal("变更后的快照应成功提交")
	}
	tt.Frame()
	if navUpdates != 2 || lastNav.CurrentID != "s2" || !lastNav.PanelMax || lastNav.NavEpoch != 6 {
		t.Fatalf("CommitStageNav 未推送最新快照：updates=%d snap=%+v", navUpdates, lastNav)
	}

	// SyncPanelSummary 相同值去重，变化值触发单次更新。
	if layout.SyncPanelSummary("s2", true, true) {
		t.Fatal("相同面板摘要不应重复推送")
	}
	if !layout.SyncPanelSummary("s2", false, false) {
		t.Fatal("变更面板摘要应推送更新")
	}
	tt.Frame()
	if navUpdates != 3 || lastNav.PanelOpen || lastNav.PanelMax {
		t.Fatalf("SyncPanelSummary 更新异常：updates=%d snap=%+v", navUpdates, lastNav)
	}

	// 侧栏展开、宽度修订、拖拽态与面板几何修订号应独立响应并去重。
	if layout.SetSidebarOpen(true) {
		t.Fatal("侧栏已展开时重复设 true 应返回 false")
	}
	if !layout.SetSidebarOpen(false) {
		t.Fatal("侧栏切换为关闭应返回 true")
	}
	layout.BumpSidebarWidth()
	layout.SetSidebarResizerDragging(true)
	layout.BumpPanelGeom()
	tt.Frame()
	if sidebarOpen || widthRev != 1 || !dragging || panelGeomRev != 1 {
		t.Fatalf("布局控制信号未同步：sidebarOpen=%v widthRev=%d dragging=%v panelGeomRev=%d",
			sidebarOpen, widthRev, dragging, panelGeomRev)
	}

	var nilLayout *WindowLayoutSignals
	if nilLayout.CommitStageNav(StageNavSnapshot{}) ||
		nilLayout.SyncPanelSummary("s1", true, false) ||
		nilLayout.SetSidebarOpen(true) ||
		nilLayout.IsSidebarResizerDragging() ||
		nilLayout.NextDraftEpoch() != 0 ||
		nilLayout.NextNavEpoch() != 0 {
		t.Fatal("nil WindowLayoutSignals 接收者应安全返回零值")
	}
	nilLayout.SetPanelSummaryQuiet("s1", true, true)
	nilLayout.BumpSidebarWidth()
	nilLayout.SetSidebarResizerDragging(true)
	nilLayout.BumpPanelGeom()
	if got := nilLayout.ApplyCachedMeta(StageNavSnapshot{CurrentID: "keep"}); got.CurrentID != "keep" {
		t.Fatalf("nil ApplyCachedMeta 应原样返回快照，got=%+v", got)
	}

	assertCleanReactiveState(t, tt)
}

func TestSidebarReactiveSignalsBumpsAndHoverCardOrder(t *testing.T) {
	sig := NewSidebarReactiveSignals()
	var (
		sessionsRev   uint64
		projectsRev   uint64
		groupsRev     uint64
		menusRev      uint64
		shortcutsRev  uint64
		dragRev       uint64
		railMeterRev  uint64
		hoverStatsRev uint64
		hoverKind     SidebarHoverCardKind
		hoverID       string
		hoverRect     ui.Rect
		kindEvents    []SidebarHoverCardKind
		idAtShow      string
		rectAtShow    ui.Rect
	)
	tt := ui.NewTester(func() {
		ui.DynamicOn(sig.WatchSessions, func(v uint64) { sessionsRev = v })
		ui.DynamicOn(sig.WatchProjects, func(v uint64) { projectsRev = v })
		ui.DynamicOn(sig.WatchGroups, func(v uint64) { groupsRev = v })
		ui.DynamicOn(sig.WatchMenus, func(v uint64) { menusRev = v })
		ui.DynamicOn(sig.WatchShortcuts, func(v uint64) { shortcutsRev = v })
		ui.DynamicOn(sig.WatchDrag, func(v uint64) { dragRev = v })
		ui.DynamicOn(sig.WatchRailMeter, func(v uint64) { railMeterRev = v })
		ui.DynamicOn(sig.WatchHoverStats, func(v uint64) { hoverStatsRev = v })
		ui.DynamicOn(sig.WatchHoverID, func(v string) { hoverID = v })
		ui.DynamicOn(sig.WatchHoverRect, func(v ui.Rect) { hoverRect = v })
		ui.Watch(sig.WatchHoverKind, func(cur, _ SidebarHoverCardKind) {
			hoverKind = cur
			kindEvents = append(kindEvents, cur)
			if cur == HoverCardSession {
				idAtShow = sig.HoverID.Peek()
				rectAtShow = sig.HoverRect.Peek()
			}
		})
	}, 320, 200)
	defer tt.Close()
	tt.Frame()

	// BumpList 递增 ListRev 并联动推进 SessionsRev，不得波及其他修订域。
	if got := sig.BumpList(); got != 1 || sig.PeekList() != 1 || sig.PeekSessions() != 1 {
		t.Fatalf("BumpList 结果异常：got=%d list=%d sessions=%d", got, sig.PeekList(), sig.PeekSessions())
	}
	tt.Frame()
	if sessionsRev != 1 || projectsRev != 0 || groupsRev != 0 || menusRev != 0 ||
		shortcutsRev != 0 || dragRev != 0 || railMeterRev != 0 || hoverStatsRev != 0 {
		t.Fatalf("BumpList 不应污染其他侧栏修订域：sessions=%d projects=%d groups=%d menus=%d",
			sessionsRev, projectsRev, groupsRev, menusRev)
	}

	// 各域独立递增。
	if got := sig.BumpSessions(); got != 2 {
		t.Fatalf("BumpSessions 应返回 2，got=%d", got)
	}
	sig.BumpProjects()
	sig.BumpGroups()
	sig.BumpMenus()
	sig.BumpShortcuts()
	sig.BumpDrag()
	sig.BumpRailMeter()
	sig.BumpHoverStats()
	tt.Frame()
	if sessionsRev != 2 || projectsRev != 1 || groupsRev != 1 || menusRev != 1 ||
		shortcutsRev != 1 || dragRev != 1 || railMeterRev != 1 || hoverStatsRev != 1 {
		t.Fatalf("各域修订号未准确推进：sess=%d proj=%d grp=%d menu=%d sc=%d drag=%d meter=%d stats=%d",
			sessionsRev, projectsRev, groupsRev, menusRev, shortcutsRev, dragRev, railMeterRev, hoverStatsRev)
	}

	// ApplyHoverCard 展示时先写 ID/Rect 再置位 HoverKind，且同值去重。
	targetRect := ui.Rect{X: 16, Y: 120, W: 220, H: 34}
	sig.ApplyHoverCard(HoverCardSession, "sess-1", targetRect)
	tt.Frame()
	if hoverKind != HoverCardSession || hoverID != "sess-1" || hoverRect != targetRect {
		t.Fatalf("ApplyHoverCard 展示态异常：kind=%v id=%q rect=%+v", hoverKind, hoverID, hoverRect)
	}
	if idAtShow != "sess-1" || rectAtShow != targetRect {
		t.Fatalf("HoverKind 切换为展示态时 ID/Rect 必须已就绪：id=%q rect=%+v", idAtShow, rectAtShow)
	}

	beforeEvents := len(kindEvents)
	sig.ApplyHoverCard(HoverCardSession, "sess-1", targetRect)
	tt.Frame()
	if len(kindEvents) != beforeEvents {
		t.Fatalf("相同悬停卡片状态不应触发重复通知：before=%d after=%d", beforeEvents, len(kindEvents))
	}

	// 切换至插件行再隐藏时应保留传入锚点并正确清空展示种类。
	rowRect := ui.Rect{X: 16, Y: 180, W: 220, H: 30}
	sig.ApplyHoverCard(HoverCardRow, "buddy:1", rowRect)
	tt.Frame()
	if hoverKind != HoverCardRow || hoverID != "buddy:1" || hoverRect != rowRect {
		t.Fatalf("切换至 HoverCardRow 异常：kind=%v id=%q rect=%+v", hoverKind, hoverID, hoverRect)
	}
	sig.ApplyHoverCard(HoverCardNone, "", rowRect)
	tt.Frame()
	if hoverKind != HoverCardNone || hoverID != "" || hoverRect != rowRect {
		t.Fatalf("隐藏悬停卡片异常：kind=%v id=%q rect=%+v", hoverKind, hoverID, hoverRect)
	}

	var nilSig *SidebarReactiveSignals
	if nilSig.PeekList() != 0 || nilSig.BumpList() != 0 ||
		nilSig.WatchSessions() != 0 || nilSig.PeekSessions() != 0 || nilSig.BumpSessions() != 0 ||
		nilSig.WatchProjects() != 0 || nilSig.WatchGroups() != 0 || nilSig.WatchMenus() != 0 ||
		nilSig.WatchShortcuts() != 0 || nilSig.WatchDrag() != 0 || nilSig.WatchRailMeter() != 0 ||
		nilSig.WatchHoverStats() != 0 || nilSig.WatchHoverKind() != HoverCardNone ||
		nilSig.WatchHoverID() != "" || nilSig.WatchHoverRect() != (ui.Rect{}) {
		t.Fatal("nil SidebarReactiveSignals 接收者应安全返回零值")
	}
	nilSig.BumpProjects()
	nilSig.BumpGroups()
	nilSig.BumpMenus()
	nilSig.BumpShortcuts()
	nilSig.BumpDrag()
	nilSig.BumpRailMeter()
	nilSig.BumpHoverStats()
	nilSig.ApplyHoverCard(HoverCardProject, "p1", targetRect)

	assertCleanReactiveState(t, tt)
}

func TestSidebarShortcutsAndHoverCardState(t *testing.T) {
	var st SidebarShortcutsUIState
	if st.HasOverlay() || st.HasAnyEditMode() {
		t.Fatal("零值 SidebarShortcutsUIState 不应处于浮层或编辑态")
	}

	overlayCases := []struct {
		name string
		set  func(*SidebarShortcutsUIState)
	}{
		{name: "PickerOpen", set: func(s *SidebarShortcutsUIState) { s.PickerOpen = true }},
		{name: "TopNavPickerOpen", set: func(s *SidebarShortcutsUIState) { s.TopNavPickerOpen = true }},
		{name: "ContextMenu", set: func(s *SidebarShortcutsUIState) { s.ContextMenu = &SidebarShortcutMenuState{ItemID: "new"} }},
		{name: "TopMoreOpen", set: func(s *SidebarShortcutsUIState) { s.TopMoreOpen = true }},
		{name: "ListMoreOpen", set: func(s *SidebarShortcutsUIState) { s.ListMoreOpen = true }},
	}
	for _, tc := range overlayCases {
		var cur SidebarShortcutsUIState
		tc.set(&cur)
		if !cur.HasOverlay() {
			t.Fatalf("%s 打开时 HasOverlay 必须返回 true", tc.name)
		}
		cur.CloseTransient()
		if cur.HasOverlay() {
			t.Fatalf("%s 调用 CloseTransient 后 HasOverlay 必须返回 false", tc.name)
		}
	}

	// CloseTransient 仅收起临时浮层，不得退出编辑态；ExitAllEditModes 须清空双编辑态与拖拽态。
	st.EditMode = true
	st.TopNavEditMode = true
	st.PickerOpen = true
	st.TopMoreOpen = true
	st.ContextMenu = &SidebarShortcutMenuState{ItemID: "market", Slot: "top"}
	st.Drag = SidebarShortcutDragState{Active: true, Started: true, ItemID: "a"}
	st.TopNavDrag = SidebarShortcutDragState{Active: true, Started: true, ItemID: "b"}

	st.CloseTransient()
	if st.HasOverlay() || !st.HasAnyEditMode() || !st.EditMode || !st.TopNavEditMode {
		t.Fatalf("CloseTransient 应仅关闭临时浮层并保留编辑态：%+v", st)
	}

	st.ExitAllEditModes()
	if st.HasAnyEditMode() || st.Drag.Active || st.Drag.ItemID != "" || st.TopNavDrag.Active || st.TopNavDrag.ItemID != "" {
		t.Fatalf("ExitAllEditModes 应清空双编辑态与拖拽态：%+v", st)
	}

	// HoverCardState.CancelLoad 应调用一次并清空句柄，重复调用与 nil 接收者均安全。
	canceled := 0
	hc := &SidebarHoverCardState{
		LoadCancel: func() { canceled++ },
	}
	hc.CancelLoad()
	hc.CancelLoad()
	if canceled != 1 || hc.LoadCancel != nil {
		t.Fatalf("CancelLoad 应精确执行一次并置空句柄：canceled=%d fn=%v", canceled, hc.LoadCancel)
	}

	var nilShortcuts *SidebarShortcutsUIState
	nilShortcuts.CloseTransient()
	nilShortcuts.ExitAllEditModes()
	var nilHover *SidebarHoverCardState
	nilHover.CancelLoad()

	// 核验侧栏分区常量与拖拽阈值。
	if SectionKeyPinned == "" || SectionKeyGroups == "" || SectionKeyRecent == "" || SectionKeyProjects == "" ||
		GroupKeyPrefix == "" || ProjectKeyPrefix == "" || SidebarDragThreshold <= 0 {
		t.Fatal("侧栏分区键前缀常量或拖拽阈值不应为零值")
	}
}

func TestSettingsNavGroupsMetadata(t *testing.T) {
	expectedSections := map[SettingsSectionID]bool{
		SecAppearance:      false,
		SecReading:         false,
		SecMotion:          false,
		SecStreaming:       false,
		SecGeneral:         false,
		SecPersonalization: false,
		SecModels:          false,
		SecDefaultModels:   false,
		SecAgents:          false,
		SecCommands:        false,
		SecPlugins:         false,
		SecWebSearch:       false,
		SecMemory:          false,
		SecScripts:         false,
		SecWorktree:        false,
		SecBrowser:         false,
		SecUsage:           false,
		SecStorage:         false,
		SecArchived:        false,
		SecAbout:           false,
	}

	zh := locales.In("zh-Hans")
	en := locales.In("en")
	if len(SettingsNavGroups) == 0 {
		t.Fatal("SettingsNavGroups 不应为空")
	}
	seenGroupIDs := map[string]bool{}
	for _, group := range SettingsNavGroups {
		if group.ID == "" {
			t.Fatal("SettingsNavGroup.ID 不应为空")
		}
		if seenGroupIDs[group.ID] {
			t.Fatalf("重复的设置导航分组 ID：%q", group.ID)
		}
		seenGroupIDs[group.ID] = true
		if group.Title == nil || group.Title(zh) == "" || group.Title(en) == "" {
			t.Fatalf("分组 %q 缺少有效多语标题", group.ID)
		}
		if len(group.Items) == 0 {
			t.Fatalf("分组 %q 不应为空", group.ID)
		}
		for _, item := range group.Items {
			seen, known := expectedSections[item.ID]
			if !known {
				t.Fatalf("SettingsNavGroups 包含未登记的分组项 ID：%q", item.ID)
			}
			if seen {
				t.Fatalf("SettingsNavGroups 包含重复的分组项 ID：%q", item.ID)
			}
			expectedSections[item.ID] = true
			if item.Label == nil || item.Label(zh) == "" || item.Label(en) == "" {
				t.Fatalf("分组项 %q 缺少有效多语文案", item.ID)
			}
			if item.Icon == nil {
				t.Fatalf("分组项 %q 缺少图标定义", item.ID)
			}
		}
	}

	for id, covered := range expectedSections {
		if !covered {
			t.Fatalf("SettingsSectionID 常量 %q 未挂载到 SettingsNavGroups", id)
		}
	}
}

func assertCleanReactiveState(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪的信号读取：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在未订阅信号的静态效果（死监听）：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在构建期信号写入：%v", got)
	}
}
