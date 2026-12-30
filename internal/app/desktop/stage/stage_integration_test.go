// stage_integration_test.go 验证双分屏顶行关闭、侧栏删除/归档草稿隔离、外部切焦同步、主题/语言零重建与热停用清理。
package stage

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestCloseLeftRightDeleteArchiveAndDisable(t *testing.T) {
	h := newStageTestHarness(t)
	h.app.MainWindow().LastWinW = 1200

	// 1. 打开分屏（s1 左非焦点、s2 右焦点），确认双屏侧栏高亮，再通过窗口顶行关闭按钮关闭左屏，保留右屏 s2 且光标回到输入框。
	if !h.stage.OpenSplit("s2") {
		t.Fatal("OpenSplit(s2) failed")
	}
	if !deskwin.IsSessionHighlightedInSidebar(h.app, "s1") || !deskwin.IsSessionHighlightedInSidebar(h.app, "s2") || deskwin.IsSessionHighlightedInSidebar(h.app, "s3") {
		t.Fatalf("expected double highlight for s1 & s2 only: s1=%v s2=%v s3=%v",
			deskwin.IsSessionHighlightedInSidebar(h.app, "s1"),
			deskwin.IsSessionHighlightedInSidebar(h.app, "s2"),
			deskwin.IsSessionHighlightedInSidebar(h.app, "s3"))
	}

	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.6)
		p.Reduced = true
		ui.Column().Key("test-shell").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Key("test-top").Style(s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill)).Children(func() {
				ui.Show(func() bool {
					h.stage.ensureRev().Get()
					return h.stage.IsStageActive()
				}, func() {
					h.stage.BuildStageTopRow(1200, 600, 10, 10, nil)
				})
			})
			ui.Row().Key("test-body").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Show(func() bool {
					h.stage.ensureRev().Get()
					return h.stage.IsStageActive()
				}, func() {
					h.stage.BuildStageBody(1200, 600, func(req PaneRenderReq) {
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
	if h.stage.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != "s2" {
		t.Fatalf("closing unfocused left pane must keep s2 single-pane: active=%v split=%v cur=%q",
			h.stage.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID)
	}
	if !h.app.Composer.ComposerDraftState.PendingFocus {
		t.Fatal("closing pane must restore composer focus")
	}

	// 2. 重开分屏（s2 左非焦点、s1 右焦点），点击右屏顶行关闭按钮关闭焦点屏，扶正左屏 s2。
	h.app.Composer.ComposerDraftState.PendingFocus = false
	h.stage.OpenSplit("s1")
	tester.Frame()
	tester.ClickAt(ui.Point{X: 1176, Y: 20})
	tester.Frame()
	if h.stage.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != "s2" {
		t.Fatalf("closing focused right pane must promote s2: active=%v split=%v cur=%q",
			h.stage.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID)
	}
	if !h.app.Composer.ComposerDraftState.PendingFocus {
		t.Fatal("closing focused pane must restore composer focus on surviving session")
	}

	// 3. 删除/归档非焦点屏：自动收起分屏；删除/归档焦点屏：焦点屏置空保留另一屏。
	h.stage.OpenSplit("s1") // s2 left unfocused, s1 right focused
	h.stage.OnSessionArchived("s2", true)
	if h.stage.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != "s1" {
		t.Fatalf("archiving unfocused s2 must collapse split keeping s1: active=%v split=%v cur=%q",
			h.stage.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID)
	}

	h.stage.OpenSplit("s3") // s1 left unfocused, s3 right focused
	h.stage.OnSessionDeleted("s3")
	if !h.stage.IsStageActive() || h.app.Composer.Panes.Active().SessionID != "" || h.stage.Controller().State().OtherSessionID != "s1" {
		t.Fatalf("deleting focused s3 must clear active pane and preserve s1: active=%v paneSess=%q state=%+v",
			h.stage.IsStageActive(), h.app.Composer.Panes.Active().SessionID, h.stage.Controller().State())
	}

	// 4. 模拟宿主 openSession 直接切焦到另一屏（回调 OnPaneFocusChanged）：控制器同步切焦且不双开同会话。
	h.stage.CloseScreen("s1")
	h.app.CommitActiveSession("s1")
	h.app.SyncStageNav()
	h.stage.OpenSplit("s2") // s1 left unfocused, s2 right focused
	h.app.CommitActiveSession("s1")
	h.app.Composer.Panes.SetActive(pane.PrimaryID)
	h.app.SyncStageNav()
	h.stage.OnPaneFocusChanged("s1")
	if st := h.stage.Controller().State(); !st.Active || st.FocusedSide != pane.SplitSideLeft || st.OtherSessionID != "s2" {
		t.Fatalf("external OnPaneFocusChanged must sync controller cleanly: %+v", st)
	}

	// 5. 关闭分屏开关：优雅收拢回当前激活单屏、注销扩展可见性、多帧渲染零 panic。
	h.stage.SetEnabled(false)
	if h.stage.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != "s1" || h.app.Composer.Panes.Primary.SessionID != "s1" {
		t.Fatalf("SetEnabled(false) must collapse to active s1 cleanly: stage=%v split=%v cur=%q primary=%q",
			h.stage.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID, h.app.Composer.Panes.Primary.SessionID)
	}
	if deskwin.IsSessionHighlightedInSidebar(h.app, "s2") {
		t.Fatal("SetEnabled(false) must unregister extra visibility check for s2")
	}
	tester.Frame()
	if h.stage.BuildStageBody(1200, 640, nil) {
		t.Fatal("disabled stage BuildStageBody must return false")
	}
	assertCleanSignals(t, tester)
}

func TestSplitStageThemeSwitchZeroRemountAndCleanSignals(t *testing.T) {
	h := newStageTestHarness(t)
	h.app.MainWindow().LastWinW = 1100
	if !h.stage.OpenSplit("s2") {
		t.Fatal("expected OpenSplit(s2) to activate split mode")
	}

	darkSig := ui.NewSignal(false)
	rootBuilds := 0
	paneBuilds := 0
	topTitleBuilds := 0

	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   s.Hex("#339cff"),
				Contrast: 0.6,
				Reduced:  true,
			}
		})
		theme.Bind(res)
		rootBuilds++
		ui.Column().Key("split-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Key("split-top").Style(s.Width(s.Fill), s.Height(36)).Children(func() {
				h.stage.BuildStageTopRow(1100, 36, 12, 12, func(req StagePaneTopRowReq) {
					topTitleBuilds++
					ui.Text(req.SessionID).Style(
						s.FontSize(13),
						s.TextColor(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
				})
			})
			ui.Box().Key("split-stage-wrap").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				h.stage.BuildStageBody(1100, 604, func(req PaneRenderReq) {
					paneBuilds++
					ui.Box().Key("pane-"+req.PaneID).Style(
						s.Width(s.Fill), s.Height(s.Fill),
						s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Shell })),
					)
				})
			})
		})
	}, 1100, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	if rootBuilds != 1 || paneBuilds != 2 || topTitleBuilds != 2 {
		t.Fatalf("unexpected initial build counts: root=%d panes=%d titles=%d", rootBuilds, paneBuilds, topTitleBuilds)
	}
	if _, found := tester.Find(locales.In("zh-Hans").SplitDividerLabel()); !found {
		t.Fatal("expected Chinese split divider accessibility label before locale switch")
	}

	// 悬停分割线以验证 DrawOver 握把在主题切换期也能响应式重绘。
	if rect, ok := tester.Find(locales.In("zh-Hans").SplitDividerLabel()); ok {
		tester.MoveTo(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
		tester.Frame()
	}
	lightPx := tester.Image().RGBAAt(20, 120)

	// 切换暗黑主题与英文语言：双屏子树与顶行零重建，底色实时变暗，分割线标签实时切换。
	darkSig.Set(true)
	tester.SetDark(true)
	tester.SetLocale("en")
	tester.Frame()
	tester.Frame()

	if rootBuilds != 1 || paneBuilds != 2 || topTitleBuilds != 2 {
		t.Fatalf("theme/locale switch must not remount split stage subtrees: root=%d panes=%d titles=%d", rootBuilds, paneBuilds, topTitleBuilds)
	}
	if tester.Image().RGBAAt(20, 120) == lightPx {
		t.Fatal("split stage background pixel must update reactively on dark theme switch")
	}
	if _, found := tester.Find(locales.In("en").SplitDividerLabel()); !found {
		t.Fatal("expected English split divider accessibility label after reactive locale switch")
	}

	assertCleanSignals(t, tester)
}

func TestSidebarDeleteAndArchiveKeepOnlyExpectedSplitDrafts(t *testing.T) {
	for _, wired := range []bool{false, true} {
		mode := "fallback"
		if wired {
			mode = "wired"
		}
		for _, removedSide := range []string{pane.PrimaryID, pane.SecondaryID} {
			for _, action := range []string{"delete", "archive"} {
				t.Run(mode+"/"+removedSide+"/"+action, func(t *testing.T) {
					h := newStageTestHarness(t)
					h.app.MainWindow().LastWinW = 1200
					if !h.stage.OpenSplit("s2") {
						t.Fatal("未能打开分屏")
					}
					if removedSide == pane.SecondaryID {
						h.stage.FocusPane(pane.PrimaryID)
					}
					removed := h.app.Pane(removedSide)
					removedID := removed.SessionID
					survivorID := h.app.CurrentID
					survivor := h.app.ActivePane()
					removed.Composer.Input = "被移除分屏的未保存输入"
					removed.Composer.Attachments = []pane.PendingAttachment{{Id: "att-removed", MediaPath: "removed.png"}}
					removed.Composer.Quotes = []pane.DraftQuote{{Id: "q-removed", Text: "被移除分屏引用"}}
					survivor.Composer.Input = "存活分屏的未保存输入"
					survivor.Composer.Attachments = []pane.PendingAttachment{{Id: "att-survivor", MediaPath: "survivor.png"}}
					survivor.Composer.Quotes = []pane.DraftQuote{{Id: "q-survivor", Text: "存活分屏引用"}}
					h.app.SaveSessionDraft(removedID, state.SessionDraft{Text: "被移除分屏的旧快照"})

					var sessHost *sidebarsess.Host
					if wired {
						sessHost = &sidebarsess.Host{
							Deps: sidebarsess.Deps{
								OnSessionArchivedOrDeleted: func(id string, deleted, wasArchived bool) {
									if deleted {
										h.stage.OnSessionDeleted(id)
									} else if !wasArchived {
										h.stage.OnSessionArchived(id, true)
									}
								},
							},
						}
					}

					if action == "delete" {
						sidebarsess.DeleteSession(h.app, sessHost, removedID)
					} else {
						sidebarsess.SetSessionArchived(h.app, sessHost, removedID, true)
					}
					if h.stage.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != survivorID {
						t.Fatalf("移除非焦点分屏应收拢到存活会话，active=%v split=%v current=%q", h.stage.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID)
					}
					draft := h.app.SavedSessionDraft(removedID)
					if action == "delete" {
						if draft.HasContent() {
							t.Errorf("侧栏删除后分屏快照重新保存了已删会话草稿，实际=%+v", draft)
						}
					} else if draft.Text != "被移除分屏的未保存输入" || len(draft.Attachments) != 1 || len(draft.Quotes) != 1 {
						t.Errorf("归档应保存被移除分屏的未发送内容，实际=%+v", draft)
					}
					live := h.app.ActivePane().EnsureComposer()
					if live.Input != "存活分屏的未保存输入" || len(live.Attachments) != 1 || live.Attachments[0].Id != "att-survivor" || len(live.Quotes) != 1 || live.Quotes[0].Id != "q-survivor" {
						t.Errorf("收拢分屏丢失或混入其它会话内容，正文=%q 附件=%+v 引用=%+v", live.Input, live.Attachments, live.Quotes)
					}
				})
			}
		}
	}
}
