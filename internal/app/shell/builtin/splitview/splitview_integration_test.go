// splitview_integration_test.go 验证侧栏菜单/角标/修饰键拦截、关闭左右屏、删除/归档回退、全局快捷键与热停用清理。
package splitview

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/theme"
)

func TestSidebarMenuBadgesClickInterceptAndDoubleHighlight(t *testing.T) {
	h := newSplitTestHarness(t)
	h.app.LastWinW = 1200
	m := locales.In("zh-Hans")
	pal := theme.Compute(false, ui.Hex("#339cff"), 0.6)

	// 1. 侧栏菜单注入「打开方式 › 分屏」；标题栏菜单省略。
	items := h.plugin.SessionMenuItems(stateplugins.SidebarSessionReq{SessionID: "s2", InTitleBar: false}, m)
	if len(items) != 1 || items[0].Placement != stateplugins.SidebarMenuOpenIn || items[0].Title != m.SplitMenuOpenIn() {
		t.Fatalf("unexpected sidebar menu items: %+v", items)
	}
	if titleItems := h.plugin.SessionMenuItems(stateplugins.SidebarSessionReq{SessionID: "s2", InTitleBar: true}, m); len(titleItems) != 0 {
		t.Fatalf("titlebar menu must omit split item, got %+v", titleItems)
	}

	// 2. 点击注入的菜单项触发分屏，验证侧栏双高亮与角标（s1 左非焦点柔淡、s2 右焦点强调色）。
	items[0].OnClick(nil)
	if !h.plugin.IsStageActive() || h.app.CurrentID != "s2" {
		t.Fatalf("clicking menu item should open split on s2, active=%v cur=%q", h.plugin.IsStageActive(), h.app.CurrentID)
	}
	if !deskwin.IsSessionHighlightedInSidebar(h.app, "s1") || !deskwin.IsSessionHighlightedInSidebar(h.app, "s2") || deskwin.IsSessionHighlightedInSidebar(h.app, "s3") {
		t.Fatalf("expected double highlight for s1 & s2 only: s1=%v s2=%v s3=%v",
			deskwin.IsSessionHighlightedInSidebar(h.app, "s1"),
			deskwin.IsSessionHighlightedInSidebar(h.app, "s2"),
			deskwin.IsSessionHighlightedInSidebar(h.app, "s3"))
	}
	leftBadges := h.plugin.SessionBadges(stateplugins.SidebarSessionReq{SessionID: "s1"}, pal, m)
	rightBadges := h.plugin.SessionBadges(stateplugins.SidebarSessionReq{SessionID: "s2"}, pal, m)
	if len(leftBadges) != 1 || leftBadges[0].Label != m.SplitBadgeLeft() || !leftBadges[0].Muted {
		t.Fatalf("expected muted left badge for s1, got %+v", leftBadges)
	}
	if len(rightBadges) != 1 || rightBadges[0].Label != m.SplitBadgeRight() || rightBadges[0].Muted {
		t.Fatalf("expected active right badge for s2, got %+v", rightBadges)
	}

	// 3. 侧栏点击拦截：无修饰键不拦截；Cmd 或 Alt 点击拦截并在分屏打开 s3。
	if h.plugin.InterceptSessionClick(nil, "s3", 0) {
		t.Fatal("plain click without modifier must not be intercepted")
	}
	if !h.plugin.InterceptSessionClick(nil, "s3", ui.Cmd) {
		t.Fatal("Cmd+Click should be intercepted")
	}
	if h.app.CurrentID != "s3" || !slices.Equal(h.plugin.VisibleSessionIDs(), []string{"s3", "s2"}) {
		t.Fatalf("Cmd+Click s3 should replace unfocused left pane and focus s3: cur=%q vis=%v",
			h.app.CurrentID, h.plugin.VisibleSessionIDs())
	}
	if !h.plugin.InterceptSessionClick(nil, "s1", ui.Alt) {
		t.Fatal("Alt+Click should be intercepted")
	}
	if h.app.CurrentID != "s1" {
		t.Fatalf("Alt+Click s1 should focus s1, got %q", h.app.CurrentID)
	}
}

func TestCloseLeftRightDeleteArchiveAndHotDisable(t *testing.T) {
	h := newSplitTestHarness(t)
	h.app.LastWinW = 1200

	// 1. 打开分屏（s1 左非焦点、s2 右焦点），通过 UI 关闭按钮关闭左屏 → 保留右屏 s2。
	h.plugin.OpenSplit(nil, "s2")
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.Hex("#339cff"), 0.6)
		p.Reduced = true
		h.plugin.BuildStageBody(c, p, 1200, 640, func(req stateplugins.PaneRenderReq) {
			ui.Box(c.Key("close-pane-" + req.PaneID)).Fill()
		})
	}, 1200, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 点击左屏标题栏关闭按钮（X 在左屏右端，靠近 x=585, y=18）。
	tester.ClickAt(584, 18)
	tester.Frame()
	if h.plugin.IsStageActive() || h.app.Panes.IsSplit() || h.app.CurrentID != "s2" {
		t.Fatalf("closing unfocused left pane must keep s2 single-pane: active=%v split=%v cur=%q",
			h.plugin.IsStageActive(), h.app.Panes.IsSplit(), h.app.CurrentID)
	}

	// 2. 重开分屏（s2 左非焦点、s1 右焦点），点击右屏关闭按钮关闭焦点屏 → 扶正左屏 s2。
	h.plugin.OpenSplit(nil, "s1")
	tester.Frame()
	tester.ClickAt(1184, 18)
	tester.Frame()
	if h.plugin.IsStageActive() || h.app.Panes.IsSplit() || h.app.CurrentID != "s2" {
		t.Fatalf("closing focused right pane must promote s2: active=%v split=%v cur=%q",
			h.plugin.IsStageActive(), h.app.Panes.IsSplit(), h.app.CurrentID)
	}

	// 3. 删除/归档非焦点屏：自动收起分屏；删除/归档焦点屏：焦点屏置空保留另一屏。
	h.plugin.OpenSplit(nil, "s1") // s2 left unfocused, s1 right focused
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionArchived,
		SessionID: "s2",
		Archived:  true,
	})
	if h.plugin.IsStageActive() || h.app.Panes.IsSplit() || h.app.CurrentID != "s1" {
		t.Fatalf("archiving unfocused s2 must collapse split keeping s1: active=%v split=%v cur=%q",
			h.plugin.IsStageActive(), h.app.Panes.IsSplit(), h.app.CurrentID)
	}

	h.plugin.OpenSplit(nil, "s3") // s1 left unfocused, s3 right focused
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionDeleted,
		SessionID: "s3",
		Deleted:   true,
	})
	if !h.plugin.IsStageActive() || h.app.Panes.Active().SessionID != "" || h.plugin.Controller().State().OtherSessionID != "s1" {
		t.Fatalf("deleting focused s3 must clear active pane and preserve s1: active=%v paneSess=%q state=%+v",
			h.plugin.IsStageActive(), h.app.Panes.Active().SessionID, h.plugin.Controller().State())
	}

	// 4. 模拟宿主 openSession 直接切焦到另一屏（发 EventPaneFocusChanged）：控制器同步切焦且不双开同会话。
	h.plugin.CloseScreen(nil, "s1")
	h.app.CurrentID = "s1"
	h.plugin.OpenSplit(nil, "s2") // s1 left unfocused, s2 right focused
	h.app.CurrentID = "s1"
	h.app.Panes.SetActive(pane.PrimaryID)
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
	if h.plugin.IsStageActive() || h.app.Panes.IsSplit() || h.app.CurrentID != "s1" || h.app.Panes.Primary.SessionID != "s1" {
		t.Fatalf("hot disable must collapse to active s1 cleanly: stage=%v split=%v cur=%q primary=%q",
			h.plugin.IsStageActive(), h.app.Panes.IsSplit(), h.app.CurrentID, h.app.Panes.Primary.SessionID)
	}
	if deskwin.IsSessionHighlightedInSidebar(h.app, "s2") {
		t.Fatal("hot disable must unregister extra visibility check for s2")
	}
	tester.Frame()
	if h.plugin.BuildStageBody(nil, theme.Palette{}, 1200, 640, nil) {
		t.Fatal("disabled plugin BuildStageBody must return false")
	}
}

func TestGlobalShortcutsAndCmdKEntries(t *testing.T) {
	h := newSplitTestHarness(t)
	h.app.LastWinW = 1200
	m := locales.In("zh-Hans")

	entries := h.plugin.CmdKEntries("s1", m)
	if len(entries) != 4 {
		t.Fatalf("expected 4 Cmd+K entries, got %d: %+v", len(entries), entries)
	}

	// 验证全局快捷键：Cmd+\ 开关分屏、Cmd+Alt+Left / Cmd+Alt+Right 切换焦点。
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.Hex("#339cff"), 0.6)
		p.Reduced = true
		h.plugin.HandleGlobalShortcut(c, h.app.CurrentID)
		ui.Box(c.Key("shortcut-root")).Fill()
	}, 1200, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// Cmd+\ 开启分屏（自动选择最近活跃的 s2）。
	tester.Key(ui.Cmd, ui.KeyBackslash)
	tester.Frame()
	if !h.plugin.IsStageActive() || h.app.CurrentID != "s2" {
		t.Fatalf("Cmd+\\ should open split with most recent session s2: active=%v cur=%q", h.plugin.IsStageActive(), h.app.CurrentID)
	}

	// Cmd+Alt+Left 切焦点至左屏 s1。
	tester.Key(ui.Cmd|ui.Alt, ui.KeyLeft)
	tester.Frame()
	if h.app.CurrentID != "s1" || h.plugin.Controller().State().FocusedSide != splitdomain.SideLeft {
		t.Fatalf("Cmd+Alt+Left should focus left s1: cur=%q state=%+v", h.app.CurrentID, h.plugin.Controller().State())
	}

	// Cmd+Alt+Right 切焦点回右屏 s2。
	tester.Key(ui.Cmd|ui.Alt, ui.KeyRight)
	tester.Frame()
	if h.app.CurrentID != "s2" || h.plugin.Controller().State().FocusedSide != splitdomain.SideRight {
		t.Fatalf("Cmd+Alt+Right should focus right s2: cur=%q state=%+v", h.app.CurrentID, h.plugin.Controller().State())
	}

	// Cmd+\ 再次按下关闭非焦点屏退出分屏。
	tester.Key(ui.Cmd, ui.KeyBackslash)
	tester.Frame()
	if h.plugin.IsStageActive() || h.app.CurrentID != "s2" {
		t.Fatalf("second Cmd+\\ should close split keeping s2: active=%v cur=%q", h.plugin.IsStageActive(), h.app.CurrentID)
	}

	// 无其他未归档会话时按 Cmd+\ 弹警告提示。
	h.app.Sessions = h.app.Sessions[:1]
	h.app.CurrentID = "s1"
	h.app.PendingToasts = nil
	tester.Key(ui.Cmd, ui.KeyBackslash)
	tester.Frame()
	if h.plugin.IsStageActive() || len(h.app.PendingToasts) == 0 || h.app.PendingToasts[0].Title != m.SplitNoOtherSession() {
		t.Fatalf("expected SplitNoOtherSession toast when no fallback exists: active=%v toasts=%+v",
			h.plugin.IsStageActive(), h.app.PendingToasts)
	}
}
