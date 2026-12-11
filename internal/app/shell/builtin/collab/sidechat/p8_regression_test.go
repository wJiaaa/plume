// p8_regression_test.go 回归验证 Phase P8 MyGo 1.0 迁移：
// 1) HandleGlobalShortcut 单次挂载后切换 CurrentID 实时命中最新活跃会话（仅空时回退参数 sid）；
// 2) theme.Bind 驱动明暗与减弱动效热切、语言热切均零重建且 Untracked/StaticEffects/OwnedWrites 全空。
package sidechat

import (
	"encoding/json"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/tokens/theme"
)

func TestP8GlobalShortcutTracksLiveActiveSession(t *testing.T) {
	h := newSideChatHarness(t)
	h.app.CurrentID = h.parent.ID
	h.app.Composer.Panes.Primary.SessionID = h.parent.ID
	h.app.Panels.PanelOpen = false

	mountBuilds := 0
	tt := ui.NewTester(func() {
		mountBuilds++
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
		// 单次挂载时传入旧会话 h.parent.ID，随后不重建视图直接切到 h.peer.ID。
		h.plugin.HandleGlobalShortcut(h.parent.ID)
	}, 200, 100)
	tt.Frame()

	h.app.CurrentID = h.peer.ID
	h.app.Composer.Panes.Primary.SessionID = h.peer.ID
	tt.Key(ui.Cmd|ui.Alt, ui.KeyS)
	tt.Frame()

	if !h.app.Panels.PanelOpen {
		t.Fatal("切换 CurrentID 后，单次挂载的 ⌥⌘S 应打开侧边聊天面板")
	}
	if peerTabs := h.plugin.Bindings().TabsForParent(h.peer.ID); len(peerTabs) != 1 {
		t.Fatalf("⌥⌘S 应实时命中当前活跃会话 peer(%s)，got peerTabs=%+v parentTabs=%+v", h.peer.ID, peerTabs, h.plugin.Bindings().TabsForParent(h.parent.ID))
	}
	if parentTabs := h.plugin.Bindings().TabsForParent(h.parent.ID); len(parentTabs) != 0 {
		t.Fatalf("⌥⌘S 不应误绑到挂载时的旧会话 parent(%s)，got parentTabs=%+v", h.parent.ID, parentTabs)
	}
	if mountBuilds != 1 {
		t.Fatalf("快捷键视图不应随会话切换重建，got=%d", mountBuilds)
	}

	// 再按一次关闭面板。
	tt.Key(ui.Cmd|ui.Alt, ui.KeyS)
	tt.Frame()
	if h.app.Panels.PanelOpen {
		t.Fatal("再次按下 ⌥⌘S 应关闭侧边聊天面板")
	}

	// 清空活跃会话后，按下 ⌥⌘S 应回退挂载期参数 h.parent.ID。
	h.app.CurrentID = ""
	h.app.Composer.Panes.Primary.SessionID = ""
	tt.Key(ui.Cmd|ui.Alt, ui.KeyS)
	tt.Frame()
	if !h.app.Panels.PanelOpen {
		t.Fatal("ActiveSessionID 为空时，⌥⌘S 应回退参数 sid 打开侧边聊天面板")
	}
	if parentTabs := h.plugin.Bindings().TabsForParent(h.parent.ID); len(parentTabs) != 1 {
		t.Fatalf("回退参数 sid 后应绑定至 parent(%s)，got=%+v", h.parent.ID, parentTabs)
	}
	assertCleanReactive(t, tt)
}

func TestP8ThemeSwitchZeroRebuildAndCleanReactive(t *testing.T) {
	h := newSideChatHarness(t)
	tab, sideID, err := h.plugin.openNewSidePanelTab(h.parent.ID, sideMessages{en: false})
	if err != nil || tab == nil || sideID == "" {
		t.Fatalf("openNewSidePanelTab: %v", err)
	}
	h.app.RT.Collab.ChildTasks().Enqueue(delivery.ChildTask{
		ID: "sc-p8-task", ParentID: h.parent.ID, ChildID: sideID,
		Title: "侧边核对 API 兼容", Instruction: "检查热切主题零重建", Status: delivery.ChildTaskQueued,
	})
	cardDetails, _ := json.Marshal(sidechatdomain.DispatchCardPayload{
		Mode: "card", CallID: "call-sc-p8", ParentID: h.parent.ID, ChildID: sideID,
		Title: "核对并发契约", Instruction: "确认热切主题时不重建外框", Status: "pending",
	})

	light := theme.Compute(false, theme.AccentBlue, 0.6)
	light.Reduced = true
	palSig := ui.NewSignal(light)

	outerBuilds := 0
	var cardWrapEl ui.Element
	tt := ui.NewTester(func() {
		outerBuilds++
		theme.Bind(palSig)
		initM := locales.In("zh-Hans")
		ui.ScrollView().Key("p8-sidechat-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Ref(&cardWrapEl).Children(func() {
				h.plugin.BuildToolCard(initM, stateplugins.ToolCardReq{
					PaneID: "main", SessionID: sideID, CallID: "call-sc-p8",
					ToolName: sidechatdomain.ToolDispatchTask, Details: cardDetails, Done: true, Width: 360,
				})
				h.plugin.BuildSettingsBody(initM)
			})
		})
	}, 720, 680)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if outerBuilds != 1 {
		t.Fatalf("初始挂载应仅构建一次，got=%d", outerBuilds)
	}
	wrapBefore := cardWrapEl
	if !tt.HasText("交给主会话") {
		t.Fatalf("中文初始渲染缺少「交给主会话」，texts=%q", tt.Texts())
	}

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
	if !tt.HasText("Main session") || !tt.HasText("Confirm before closing tab") {
		t.Fatalf("热切英文后 DispatchCard/Settings 未响应式更新为英文，texts=%q", tt.Texts())
	}

	palSig.Set(light)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if outerBuilds != 1 {
		t.Fatalf("主题与语言热切期间根视图不应重建，got=%d", outerBuilds)
	}
	if cardWrapEl != wrapBefore {
		t.Fatal("主题与语言热切期间容器节点被意外重建")
	}
	assertCleanReactive(t, tt)

	// 验证包含 TaskStrip 的 BuildPanelBody 在主题热切期间零重建且响应式审计洁净。
	panelBuilds := 0
	panelTester := ui.NewTester(func() {
		panelBuilds++
		theme.Bind(palSig)
		h.plugin.BuildPanelBody(locales.In("zh-Hans"), stateplugins.PanelBodyReq{
			TabID: tab.Id, Kind: sidechatdomain.PanelKind, SessionID: h.parent.ID, PanelW: 360, PanelH: 520, Shown: true,
		})
	}, 360, 520)
	panelTester.SetLocale("zh-Hans")
	panelTester.Frame()
	panelTester.Frame()

	palSig.Set(dark)
	panelTester.Frame()
	palSig.Set(light)
	panelTester.Frame()

	if panelBuilds != 1 {
		t.Fatalf("侧边聊天面板在主题热切期间不应重建，got=%d", panelBuilds)
	}
	assertCleanReactive(t, panelTester)
}
