// p8_regression_test.go 回归验证 Phase P8 MyGo 1.0 迁移：
// 1) HandleGlobalShortcut 单次挂载后切换 CurrentID 实时命中最新活跃会话（仅空时回退参数 sid）；
// 2) theme.Bind 驱动明暗与减弱动效热切、语言热切均零重建且 Untracked/StaticEffects/OwnedWrites 全空。
package subagents

import (
	"encoding/json"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/tokens/theme"
)

func TestP8GlobalShortcutTracksLiveActiveSession(t *testing.T) {
	h := newUITestHarness(t)
	h.app.Sessions = append(h.app.Sessions, session.Summary{ID: "parent-2", Title: "第二会话", CWD: h.wsDir, UpdatedAt: 200})
	h.app.Views["parent-2"] = nil

	// 场景 A：挂载时无活跃会话（sid=""），随后切换至 parent-2 仍可凭单次挂载的 ⌥⌘U 打开面板。
	h.app.CurrentID = ""
	h.app.Composer.Panes.Primary.SessionID = ""
	h.app.Panels.PanelOpen = false

	mountBuilds := 0
	tt := ui.NewTester(func() {
		mountBuilds++
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
		h.plugin.HandleGlobalShortcut("")
	}, 200, 100)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Alt, ui.KeyU)
	tt.Frame()
	if h.app.Panels.PanelOpen {
		t.Fatal("无活跃会话且无面板标签时，⌥⌘U 不应打开面板")
	}

	// 不重建视图直接切换活跃会话为 parent-2，按下 ⌥⌘U 必须实时读取 ActiveSessionID()。
	h.app.CurrentID = "parent-2"
	h.app.Composer.Panes.Primary.SessionID = "parent-2"
	tt.Key(ui.Cmd|ui.Alt, ui.KeyU)
	tt.Frame()
	if !h.app.Panels.PanelOpen || h.app.FindPanelTabByKind(domain.PanelKind) == nil {
		t.Fatal("切换至 parent-2 后，单次挂载的 ⌥⌘U 应打开子 Agent 面板")
	}
	if mountBuilds != 1 {
		t.Fatalf("快捷键根视图不应因切换会话重建，builds=%d", mountBuilds)
	}
	// 再按一次应关闭面板。
	tt.Key(ui.Cmd|ui.Alt, ui.KeyU)
	tt.Frame()
	if h.app.Panels.PanelOpen {
		t.Fatal("再次按下 ⌥⌘U 应关闭当前已激活的子 Agent 面板")
	}
	assertCleanReactive(t, tt)

	// 场景 B：挂载时传入 fallbackSID="parent-1"，先切至 parent-2 优先命中 parent-2，清空活跃会话后回退 fallbackSID。
	h2 := newUITestHarness(t)
	h2.app.Sessions = append(h2.app.Sessions, session.Summary{ID: "parent-2", Title: "第二会话", CWD: h2.wsDir, UpdatedAt: 200})
	h2.app.CurrentID = "parent-1"
	h2.app.Composer.Panes.Primary.SessionID = "parent-1"
	h2.app.Panels.PanelOpen = false
	var toggledAtSID []string
	h2.plugin.shellHost.TogglePanelKindShortcut = func(_ state.PanelTabKind) {
		toggledAtSID = append(toggledAtSID, h2.app.ActiveSessionID())
		h2.app.Panels.PanelOpen = !h2.app.Panels.PanelOpen
	}

	tt2 := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
		h2.plugin.HandleGlobalShortcut("parent-1")
	}, 200, 100)
	tt2.Frame()

	h2.app.CurrentID = "parent-2"
	h2.app.Composer.Panes.Primary.SessionID = "parent-2"
	tt2.Key(ui.Cmd|ui.Alt, ui.KeyU)
	tt2.Frame()
	if !h2.app.Panels.PanelOpen || len(toggledAtSID) != 1 || toggledAtSID[0] != "parent-2" {
		t.Fatalf("切换至 parent-2 后 ⌥⌘U 应实时命中 parent-2，open=%v toggledAtSID=%v", h2.app.Panels.PanelOpen, toggledAtSID)
	}

	// 关闭并移除标签，再把活跃会话清空，按下 ⌥⌘U 应回退 fallbackSID="parent-1" 仍可响应。
	h2.app.Panels.PanelOpen = false
	h2.app.Panels.PanelTabs = nil
	h2.app.CurrentID = ""
	h2.app.Composer.Panes.Primary.SessionID = ""
	tt2.Key(ui.Cmd|ui.Alt, ui.KeyU)
	tt2.Frame()
	if !h2.app.Panels.PanelOpen || len(toggledAtSID) != 2 {
		t.Fatalf("ActiveSessionID 为空时，⌥⌘U 应回退到挂载期传入的 fallbackSID，open=%v toggledAtSID=%v", h2.app.Panels.PanelOpen, toggledAtSID)
	}
	assertCleanReactive(t, tt2)
}

func TestP8ThemeSwitchZeroRebuildAndCleanReactive(t *testing.T) {
	h := newUITestHarness(t)
	now := time.Now().UnixMilli()
	if err := h.plugin.Registry().Store().SaveTask(domain.TaskRecord{
		ID: "task-p8-1", ParentID: "parent-1", SessionID: "child-run",
		Agent: "explore", Description: "追踪 P8 主题零重建", State: domain.TaskRunning,
		CreatedAt: now - 3000, StartedAt: now - 2500,
	}); err != nil {
		t.Fatal(err)
	}
	details, _ := json.Marshal(map[string]string{
		"taskId": "task-p8-1", "sessionId": "child-run", "agent": "explore", "description": "追踪 P8 主题零重建",
	})
	delivPayload, _ := json.Marshal([]domain.SubagentDeliveryEntry{{
		TaskID: "task-p8-1", SessionID: "child-run", Agent: "explore", Description: "追踪 P8 主题零重建", Status: string(domain.TaskDone),
	}})

	light := theme.Compute(false, theme.AccentBlue, 0.6)
	light.Reduced = true
	palSig := ui.NewSignal(light)

	outerBuilds := 0
	tt := ui.NewTester(func() {
		outerBuilds++
		theme.Bind(palSig)
		initM := locales.In("zh-Hans")
		ui.ScrollView().Key("p8-subagents-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Children(func() {
				h.plugin.BuildToolCard(initM, stateplugins.ToolCardReq{
					PaneID: "main", SessionID: "parent-1", CallID: "call-p8", ToolName: "task", Details: details,
				})
				h.plugin.BuildDeliveryRow(initM, stateplugins.DeliveryRowReq{
					PaneID: "main", SessionID: "parent-1", MessageSeq: 1, DeliveryKind: domain.PluginID, SourceSession: "child-run", Details: delivPayload,
				})
				h.plugin.BuildTranscriptStatus(initM, stateplugins.TranscriptStatusReq{
					PaneID: "main", SessionID: "parent-1", CWD: h.wsDir,
				})
				h.plugin.BuildSettingsBody(initM)
			})
		})
		h.plugin.BuildSettingsOverlays(initM)
	}, 960, 760)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if outerBuilds != 1 {
		t.Fatalf("初始挂载应仅构建一次，got=%d", outerBuilds)
	}
	scopeBtnBefore := h.plugin.settings.scopeBtn
	if !tt.HasText("智能体") {
		t.Fatalf("中文初始渲染缺少「智能体」，texts=%q", tt.Texts())
	}
	if !tt.HasText("追踪 P8 主题零重建") {
		t.Fatalf("中文初始渲染应包含灵动岛任务标题，texts=%q", tt.Texts())
	}

	// 热切暗色、减弱动效、再切回浅色与英文/中文：零重建且常驻锚点对象保持同一实例。
	dark := theme.Compute(true, theme.AccentBlue, 0.6)
	dark.Reduced = false
	palSig.Set(dark)
	tt.Frame()

	darkReduced := dark
	darkReduced.Reduced = true
	palSig.Set(darkReduced)
	tt.Frame()

	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Subagents") {
		t.Fatalf("热切英文后设置页标题未响应式切换为 Subagents，texts=%q", tt.Texts())
	}

	palSig.Set(light)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if outerBuilds != 1 {
		t.Fatalf("主题与语言热切期间根视图不应重建，got=%d", outerBuilds)
	}
	if h.plugin.settings.scopeBtn != scopeBtnBefore {
		t.Fatal("主题与语言热切期间设置页作用域按钮元素被意外重建")
	}
	if !tt.HasText("追踪 P8 主题零重建") {
		t.Fatalf("主题与语言热切后灵动岛任务标题不应丢失，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)

	// 验证 BuildPanelBody 在主题热切下零重建且响应式审计洁净。
	panelBuilds := 0
	panelTester := ui.NewTester(func() {
		panelBuilds++
		theme.Bind(palSig)
		h.plugin.BuildPanelBody(locales.In("zh-Hans"), stateplugins.PanelBodyReq{
			TabID: 7, SessionID: "parent-1", CWD: h.wsDir, PanelW: 380,
		})
	}, 400, 640)
	panelTester.SetLocale("zh-Hans")
	panelTester.Frame()
	panelTester.Frame()

	hdrBefore, ok := panelTester.Find("追踪 P8 主题零重建")
	if !ok {
		t.Fatalf("面板纯净单智能体详情头应展示当前任务标题，texts=%q", panelTester.Texts())
	}
	palSig.Set(dark)
	panelTester.Frame()
	palSig.Set(light)
	panelTester.Frame()

	if panelBuilds != 1 {
		t.Fatalf("面板在主题热切期间不应重建，got=%d", panelBuilds)
	}
	if hdrAfter, ok := panelTester.Find("追踪 P8 主题零重建"); !ok || hdrAfter.X != hdrBefore.X || hdrAfter.Y != hdrBefore.Y {
		t.Fatalf("主题热切期间面板纯净详情头位置发生异常跳动：ok=%v before=%+v after=%+v", ok, hdrBefore, hdrAfter)
	}
	assertCleanReactiveChildPane(t, panelTester)
}
