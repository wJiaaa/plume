// splitview_integration_test.go 验证侧栏菜单注入、无额外角标与修饰键拦截、顶行关闭按钮、删除/归档回退与热停用清理。
package splitview

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/theme"
)

func TestSidebarMenuDoubleHighlightAndNoExtraEntries(t *testing.T) {
	h := newSplitTestHarness(t)
	h.app.Overlays.LastWinW = 1200
	m := locales.In("zh-Hans")
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)

	// 1. 侧栏菜单注入「打开方式 › 分屏」；标题栏菜单省略。
	items := h.plugin.SessionMenuItems(stateplugins.SidebarSessionReq{SessionID: "s2", InTitleBar: false}, m)
	if len(items) != 1 || items[0].Placement != stateplugins.SidebarMenuOpenIn || items[0].Title != m.SplitMenuOpenIn() {
		t.Fatalf("unexpected sidebar menu items: %+v", items)
	}
	if titleItems := h.plugin.SessionMenuItems(stateplugins.SidebarSessionReq{SessionID: "s2", InTitleBar: true}, m); len(titleItems) != 0 {
		t.Fatalf("titlebar menu must omit split item, got %+v", titleItems)
	}

	// 2. 点击注入的菜单项触发分屏，验证侧栏仅双高亮、不叠加「左/右」角标。
	items[0].OnClick()
	if !h.plugin.IsStageActive() || h.app.CurrentID != "s2" {
		t.Fatalf("clicking menu item should open split on s2, active=%v cur=%q", h.plugin.IsStageActive(), h.app.CurrentID)
	}
	if !deskwin.IsSessionHighlightedInSidebar(h.app, "s1") || !deskwin.IsSessionHighlightedInSidebar(h.app, "s2") || deskwin.IsSessionHighlightedInSidebar(h.app, "s3") {
		t.Fatalf("expected double highlight for s1 & s2 only: s1=%v s2=%v s3=%v",
			deskwin.IsSessionHighlightedInSidebar(h.app, "s1"),
			deskwin.IsSessionHighlightedInSidebar(h.app, "s2"),
			deskwin.IsSessionHighlightedInSidebar(h.app, "s3"))
	}
	if badges := h.plugin.SessionBadges(stateplugins.SidebarSessionReq{SessionID: "s1"}, pal, m); len(badges) != 0 {
		t.Fatalf("aligned with Electron: must not render sidebar split badges, got %+v", badges)
	}
	if badges := h.plugin.SessionBadges(stateplugins.SidebarSessionReq{SessionID: "s2"}, pal, m); len(badges) != 0 {
		t.Fatalf("aligned with Electron: must not render sidebar split badges, got %+v", badges)
	}

	// 3. 不拦截 Cmd+Click / Alt+Click 修饰键点击，也不注册 CommandContributor / SettingsContributor。
	for _, mod := range []ui.Modifiers{0, ui.Cmd, ui.Alt} {
		if h.plugin.InterceptSessionClick("s3", mod) {
			t.Fatalf("aligned with Electron: must not intercept sidebar click with mods=%v", mod)
		}
	}
	if _, ok := any(h.plugin).(stateplugins.CommandContributor); ok {
		t.Fatal("aligned with Electron: plugin must not implement CommandContributor")
	}
	if _, ok := any(h.plugin).(stateplugins.SettingsContributor); ok {
		t.Fatal("aligned with Electron: plugin must not implement SettingsContributor")
	}
}

func TestCloseLeftRightDeleteArchiveAndHotDisable(t *testing.T) {
	h := newSplitTestHarness(t)
	h.app.Overlays.LastWinW = 1200

	// 1. 打开分屏（s1 左非焦点、s2 右焦点），通过窗口顶行关闭按钮关闭左屏，保留右屏 s2 且光标回到输入框。
	h.plugin.OpenSplit("s2")
	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.6)
		p.Reduced = true
		ui.Column().Key("test-shell").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Key("test-top").Style(s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill)).Children(func() {
				ui.Show(func() bool {
					h.plugin.ensureRev().Get()
					return h.plugin.IsStageActive()
				}, func() {
					h.plugin.BuildStageTopRow(p, 1200, 600, 10, 10, nil)
				})
			})
			ui.Row().Key("test-body").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Show(func() bool {
					h.plugin.ensureRev().Get()
					return h.plugin.IsStageActive()
				}, func() {
					h.plugin.BuildStageBody(p, 1200, 600, func(req stateplugins.PaneRenderReq) {
						ui.Box().Key("close-pane-"+req.PaneID).Style(s.Width(s.Fill), s.Height(s.Fill))
					})
				})
			})
		})
	}, 1200, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 点击左屏顶行关闭按钮（X 在左屏右端，靠近 x=576, y=20）。
	tester.ClickAt(ui.Point{X: 576, Y: 20})
	tester.Frame()
	if h.plugin.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != "s2" {
		t.Fatalf("closing unfocused left pane must keep s2 single-pane: active=%v split=%v cur=%q",
			h.plugin.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID)
	}
	if !h.app.Composer.ComposerDraftState.PendingFocus {
		t.Fatal("closing pane must restore composer focus (aligned with Electron closeScreen)")
	}

	// 2. 重开分屏（s2 左非焦点、s1 右焦点），点击右屏顶行关闭按钮关闭焦点屏，扶正左屏 s2。
	h.app.Composer.ComposerDraftState.PendingFocus = false
	h.plugin.OpenSplit("s1")
	tester.Frame()
	tester.ClickAt(ui.Point{X: 1176, Y: 20})
	tester.Frame()
	if h.plugin.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != "s2" {
		t.Fatalf("closing focused right pane must promote s2: active=%v split=%v cur=%q",
			h.plugin.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID)
	}
	if !h.app.Composer.ComposerDraftState.PendingFocus {
		t.Fatal("closing focused pane must restore composer focus on surviving session")
	}

	// 3. 删除/归档非焦点屏：自动收起分屏；删除/归档焦点屏：焦点屏置空保留另一屏。
	h.plugin.OpenSplit("s1") // s2 left unfocused, s1 right focused
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionArchived,
		SessionID: "s2",
		Archived:  true,
	})
	if h.plugin.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != "s1" {
		t.Fatalf("archiving unfocused s2 must collapse split keeping s1: active=%v split=%v cur=%q",
			h.plugin.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID)
	}

	h.plugin.OpenSplit("s3") // s1 left unfocused, s3 right focused
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionDeleted,
		SessionID: "s3",
		Deleted:   true,
	})
	if !h.plugin.IsStageActive() || h.app.Composer.Panes.Active().SessionID != "" || h.plugin.Controller().State().OtherSessionID != "s1" {
		t.Fatalf("deleting focused s3 must clear active pane and preserve s1: active=%v paneSess=%q state=%+v",
			h.plugin.IsStageActive(), h.app.Composer.Panes.Active().SessionID, h.plugin.Controller().State())
	}

	// 4. 模拟宿主 openSession 直接切焦到另一屏（发 EventPaneFocusChanged）：控制器同步切焦且不双开同会话。
	h.plugin.CloseScreen("s1")
	h.app.CurrentID = "s1"
	h.plugin.OpenSplit("s2") // s1 left unfocused, s2 right focused
	h.app.CurrentID = "s1"
	h.app.Composer.Panes.SetActive(pane.PrimaryID)
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventPaneFocusChanged,
		SessionID: "s1",
		PaneID:    pane.PrimaryID,
	})
	if st := h.plugin.Controller().State(); !st.Active || st.FocusedSide != splitdomain.SideLeft || st.OtherSessionID != "s2" {
		t.Fatalf("external EventPaneFocusChanged must sync controller cleanly: %+v", st)
	}

	// 5. 热停用 plume.split-view：优雅收拢回当前激活单屏、注销扩展可见性、多帧渲染零 panic。
	if err := h.reg.SetEnabled(splitdomain.PluginID, false, nil); err != nil {
		t.Fatalf("hot disable failed: %v", err)
	}
	if h.plugin.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != "s1" || h.app.Composer.Panes.Primary.SessionID != "s1" {
		t.Fatalf("hot disable must collapse to active s1 cleanly: stage=%v split=%v cur=%q primary=%q",
			h.plugin.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID, h.app.Composer.Panes.Primary.SessionID)
	}
	if deskwin.IsSessionHighlightedInSidebar(h.app, "s2") {
		t.Fatal("hot disable must unregister extra visibility check for s2")
	}
	tester.Frame()
	if h.plugin.BuildStageBody(theme.Palette{}, 1200, 640, nil) {
		t.Fatal("disabled plugin BuildStageBody must return false")
	}
	assertCleanSignals(t, tester)
}
