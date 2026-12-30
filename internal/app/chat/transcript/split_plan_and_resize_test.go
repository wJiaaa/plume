// split_plan_and_resize_test.go 回归验证分屏拖拽与弹出窗跨 1000px 缩放时的停靠态联动、
// Composer 实例身份保持，以及双分屏右侧/底部计划卡按 ChatPane 严格隔离。
package transcript

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func seedActivePlanSession(a *state.App, sid, goal string) *state.SessionView {
	sv := &state.SessionView{
		Id: sid,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请执行计划：" + goal, Done: true},
			{Id: 2, Seq: 1, Mine: false, Text: "正在按计划推进。", Done: true},
		},
	}
	a.Views[sid] = sv
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.Plans.SyncTodos(sid, goal, []workflow.TodoItem{
		{ID: "step-1", Content: goal + " · 步骤 1", Status: workflow.TodoInProgress},
		{ID: "step-2", Content: goal + " · 步骤 2", Status: workflow.TodoPending},
	})
	return sv
}

// TestSplitPaneStageWResizeUpdatesDockAndKeepsComposer 验证双分屏左屏宽度在 1100 -> 700 -> 1100 之间拖拽变化时，
// 右侧停靠态与主对话列宽同步切换，同时常驻 Composer 节点与文档实例全程零重建。
func TestSplitPaneStageWResizeUpdatesDockAndKeepsComposer(t *testing.T) {
	a := newPersistentComposerTestApp()
	envPrefs := a.Prefs.EnvironmentCardPrefs()
	envPrefs.Open = true
	a.Prefs.SetEnvironmentCard(&envPrefs)

	a.ReplaceSessionList([]session.Summary{
		{ID: "split-w-left", Title: "左分屏", CWD: "/tmp/left"},
		{ID: "split-w-right", Title: "右分屏", CWD: "/tmp/right"},
	})
	seedActivePlanSession(a, "split-w-left", "左屏宽窄切换计划")
	a.Views["split-w-right"] = &state.SessionView{
		Id:       "split-w-right",
		Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 0, Mine: true, Text: "右屏消息", Done: true}},
	}

	left := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	left.SessionID = "split-w-left"
	left.StageW = 1100
	right := pane.NewChatPane(pane.SecondaryID, pane.ModeFull)
	right.SessionID = "split-w-right"
	right.StageW = 500
	a.Composer.Panes.Primary = left
	a.Composer.Panes.Secondary = right
	a.Composer.Panes.ActiveID = left.ID
	a.CurrentID = left.SessionID

	leftWSig := ui.NewSignal(float32(1100))
	host := &Host{Deps: Deps{
		Composer: &composer.Host{ChromeHost: composer.ChromeHost{Tools: &chattools.Host{}}},
		BuildEnvironmentCard: func(_ *state.SessionView, _ float32) {
			ui.Box().Key("mock-split-env-card").Style(s.Width(s.Fill), s.Height(140))
		},
	},
	}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)

	tt := ui.NewTester(func() {
		a.BindWindowMotion(ui.Current())
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Key("left-slot").Style(
				s.Width(func() s.Length { return s.Px(leftWSig.Get()) }),
				s.NoShrink(true),
				s.Height(s.Fill),
			).Children(func() {
				BuildChatPaneFor(a, host, left)
			})
			ui.Box().Key("right-slot").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
				BuildChatPaneFor(a, host, right)
			})
		})
	}, 1600, 760)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 6, 16*time.Millisecond)

	leftComp := left.EnsureComposer()
	compHandle0 := leftComp.ComposerHandle
	inputHandle0 := leftComp.InputHandle
	docPtr0 := leftComp.ComposerField.EnsureDoc()
	if !compHandle0.Valid() || !inputHandle0.Valid() || docPtr0 == nil {
		t.Fatal("初始常驻 Composer 句柄或文档未初始化")
	}

	laneW := a.MainWindow().EnvCard.DockLaneWidth()
	leftPlan := a.PlanCardStateFor(left)

	assertDocked := func(stage string, wantDocked bool, stageW float32) {
		t.Helper()
		if leftPlan.IsRightPlanDocked() != wantDocked {
			t.Fatalf("[%s] left PlanCardState.IsRightPlanDocked=%v, want %v", stage, leftPlan.IsRightPlanDocked(), wantDocked)
		}
		if a.MainWindow().EnvCard.PeekDockedActive() != wantDocked {
			t.Fatalf("[%s] EnvCard.PeekDockedActive=%v, want %v", stage, a.MainWindow().EnvCard.PeekDockedActive(), wantDocked)
		}
		wantColW := stageW
		if wantDocked {
			wantColW = stageW - laneW
		}
		gotColW := left.EnsureMainColWidth().Peek()
		if math.Abs(float64(gotColW-wantColW)) > 2 {
			t.Fatalf("[%s] MainColWidth=%.1f, want %.1f (stageW=%.0f laneW=%.0f)", stage, gotColW, wantColW, stageW, laneW)
		}
		if leftComp.ComposerHandle != compHandle0 || leftComp.InputHandle != inputHandle0 || leftComp.ComposerField.EnsureDoc() != docPtr0 {
			t.Fatalf("[%s] 分屏宽度变更不应重建常驻 Composer 实例", stage)
		}
	}

	assertDocked("initial-1100", true, 1100)

	// 缩窄到 700px（仅改变容器实际宽，不手动调用 SetStageW，验证 AfterFrame 解除 cp.StageW<=0 倒置守卫后的实时反馈）。
	leftWSig.Set(700)
	advanceFrames(tt, 6, 16*time.Millisecond)
	assertDocked("shrink-700-layout-feedback", false, 700)
	if !leftPlan.IsComposerPlanAlive() {
		t.Fatal("缩窄至 700px 后左屏计划卡应回落至底部输入框停靠区")
	}

	// 再经 SetStageW 同步拉宽回 1100px（模拟分屏拖拽热区驱动）。
	leftWSig.Set(1100)
	left.SetStageW(1100)
	advanceFrames(tt, 6, 16*time.Millisecond)
	assertDocked("widen-1100", true, 1100)
	if !left.RightPlanHandle.Valid() {
		t.Fatal("拉宽回 1100px 后左屏右侧停靠计划卡应重新挂载")
	}

	assertCleanReactive(t, tt)
}

// TestPopoutWindowResizeAcrossDockThresholdUpdatesDocking 验证独立会话弹出窗跨 1000px 阈值缩放时，
// 通过 cp.SetStageW(winW) 响应式切换右侧停靠态与底部回落态。
func TestPopoutWindowResizeAcrossDockThresholdUpdatesDocking(t *testing.T) {
	a := newPersistentComposerTestApp()
	envPrefs := a.Prefs.EnvironmentCardPrefs()
	envPrefs.Open = true
	a.Prefs.SetEnvironmentCard(&envPrefs)

	const sid = "sess-popout-resize"
	a.ReplaceSessionList([]session.Summary{{ID: sid, Title: "独立弹出窗", CWD: "/tmp/popout"}})
	seedActivePlanSession(a, sid, "弹出窗计划")

	sw := &state.SessionPopoutWindow{SessionID: sid}
	swScope := sw.EnsureScope(a)
	cp := sw.EnsurePane()
	cp.SessionID = sid
	a.SessionWindows = map[string]*state.SessionPopoutWindow{sid: sw}

	host := &Host{Deps: Deps{
		Composer: &composer.Host{ChromeHost: composer.ChromeHost{Tools: &chattools.Host{}}},
		BuildEnvironmentCard: func(_ *state.SessionView, _ float32) {
			ui.Box().Key("mock-popout-env").Style(s.Width(s.Fill), s.Height(140))
		},
	},
	}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)

	tt := ui.NewTester(func() {
		c := ui.Current()
		swScope.BindContext(c)
		a.BindWindowMotion(c)
		theme.Bind(theme.StaticReader(p))

		winSize := c.Size()
		firstWinSync := true
		ui.Watch(func() float32 { return winSize.Get().Width }, func(winW, _ float32) {
			if winW > 0 {
				swScope.LastWinW = winW
				if firstWinSync {
					cp.StageW = winW
					if _, changed := swScope.EnvCard.SyncStageWidthQuiet(winW); changed {
						c.Post(swScope.EnvCard.Touch)
					}
				} else {
					cp.SetStageW(winW)
					swScope.EnvCard.SyncStageWidth(winW)
				}
			}
			firstWinSync = false
		})

		BuildChatPaneFor(a, host, cp)
	}, 1100, 760)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 6, 16*time.Millisecond)

	popPlan := a.PlanCardStateFor(cp)
	if !swScope.EnvCard.PeekDockedActive() || !popPlan.IsRightPlanDocked() || !cp.RightPlanHandle.Valid() {
		t.Fatalf("1100px 弹出窗应停靠右侧环境与计划卡：docked=%v rightPlan=%v handle=%v",
			swScope.EnvCard.PeekDockedActive(), popPlan.IsRightPlanDocked(), cp.RightPlanHandle.Valid())
	}

	// 缩窄跨越 1000px 阈值到 900px：右侧停靠关闭，计划卡回落至底部。
	tt.Resize(900, 760)
	advanceFrames(tt, 6, 16*time.Millisecond)
	if swScope.EnvCard.PeekDockedActive() || popPlan.IsRightPlanDocked() {
		t.Fatalf("900px 弹出窗应退出右侧停靠态：docked=%v rightPlan=%v",
			swScope.EnvCard.PeekDockedActive(), popPlan.IsRightPlanDocked())
	}
	if !popPlan.IsComposerPlanAlive() {
		t.Fatal("900px 弹出窗计划卡应回落至底部输入框停靠区")
	}

	// 再次拉宽跨越 1000px 到 1100px：右侧停靠重新激活。
	tt.Resize(1100, 760)
	advanceFrames(tt, 6, 16*time.Millisecond)
	if !swScope.EnvCard.PeekDockedActive() || !popPlan.IsRightPlanDocked() || !cp.RightPlanHandle.Valid() {
		t.Fatalf("重新拉宽至 1100px 后弹出窗应恢复右侧停靠态：docked=%v rightPlan=%v handle=%v",
			swScope.EnvCard.PeekDockedActive(), popPlan.IsRightPlanDocked(), cp.RightPlanHandle.Valid())
	}
	assertCleanReactive(t, tt)
}

// TestDualPanePlanCardIsolationAcrossFocusCloseAndMidLeave 验证双分屏中左右两窗格计划卡互斥状态按 ChatPane 严格隔离：
// 1. 宽屏聚焦左屏显示右侧停靠计划卡时，非聚焦右屏仍正常显示底部输入框计划卡；
// 2. 焦点在左右屏之间切换时，两侧右侧/底部停靠无串扰互换；
// 3. 一侧处于底部计划卡退场态切焦时，不阻塞另一侧右侧计划卡挂载；
// 4. 关闭一侧分屏后清理该侧状态且不影响存活窗格。
func TestDualPanePlanCardIsolationAcrossFocusCloseAndMidLeave(t *testing.T) {
	a := newPersistentComposerTestApp()
	const (
		sidA  = "sess-plan-a"
		sidB  = "sess-plan-b"
		goalA = "左屏独立计划 Alpha"
		goalB = "右屏独立计划 Beta"
	)
	a.ReplaceSessionList([]session.Summary{
		{ID: sidA, Title: "会话 A", CWD: "/tmp/a"},
		{ID: sidB, Title: "会话 B", CWD: "/tmp/b"},
	})
	seedActivePlanSession(a, sidA, goalA)
	seedActivePlanSession(a, sidB, goalB)

	paneA := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	paneA.SessionID = sidA
	paneA.StageW = 1100
	paneB := pane.NewChatPane(pane.SecondaryID, pane.ModeFull)
	paneB.SessionID = sidB
	paneB.StageW = 1100
	a.Composer.Panes.Primary = paneA
	a.Composer.Panes.Secondary = paneB
	a.Composer.Panes.ActiveID = paneA.ID
	a.CurrentID = sidA

	showRightSig := ui.NewSignal(true)
	host := &Host{Deps: Deps{Composer: &composer.Host{ChromeHost: composer.ChromeHost{Tools: &chattools.Host{}}}}}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)

	tt := ui.NewTester(func() {
		a.BindWindowMotion(ui.Current())
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Key("pane-a-wrap").Style(s.Width(1100), s.NoShrink(true), s.Height(s.Fill)).Children(func() {
				BuildChatPaneFor(a, host, paneA)
			})
			ui.Show(showRightSig.Get, func() {
				ui.Box().Key("pane-b-wrap").Style(s.Width(1100), s.NoShrink(true), s.Height(s.Fill)).Children(func() {
					BuildChatPaneFor(a, host, paneB)
				})
			})
		})
	}, 2200, 760)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 6, 16*time.Millisecond)

	planA := a.PlanCardStateFor(paneA)
	planB := a.PlanCardStateFor(paneB)

	// 1. 初始左屏 A 聚焦（1100px）：A 在右侧独立栏显示计划，B 仍在底部输入框上方显示计划，互不压制。
	if !planA.IsRightPlanDocked() || !planA.IsRightPlanAlive() || planA.IsComposerPlanAlive() || !paneA.RightPlanHandle.Valid() {
		t.Fatalf("初始聚焦左屏 A 应仅在右侧显示计划卡：rightDocked=%v rightAlive=%v compAlive=%v handle=%v",
			planA.IsRightPlanDocked(), planA.IsRightPlanAlive(), planA.IsComposerPlanAlive(), paneA.RightPlanHandle.Valid())
	}
	if planB.IsRightPlanDocked() || planB.IsRightPlanAlive() || !planB.IsComposerPlanAlive() {
		t.Fatalf("初始非聚焦右屏 B 必须保留底部计划卡不被 A 抑制：rightDocked=%v rightAlive=%v compAlive=%v",
			planB.IsRightPlanDocked(), planB.IsRightPlanAlive(), planB.IsComposerPlanAlive())
	}
	if !tt.HasText(goalA) || !tt.HasText(goalB) {
		t.Fatalf("双分屏应同时可见两屏各自的计划卡标题：texts=%q", tt.Texts())
	}

	// 2. 切焦 A -> B：B 接管右侧独立栏，A 无缝回落底部计划卡。
	a.Composer.Panes.SetActive(pane.SecondaryID)
	a.CommitActiveSession(sidB)
	a.SyncStageNav()
	advanceFrames(tt, 6, 16*time.Millisecond)

	if !planB.IsRightPlanDocked() || !planB.IsRightPlanAlive() || planB.IsComposerPlanAlive() || !paneB.RightPlanHandle.Valid() {
		t.Fatalf("切焦至 B 后 B 应在右侧显示计划卡：rightDocked=%v rightAlive=%v compAlive=%v handle=%v",
			planB.IsRightPlanDocked(), planB.IsRightPlanAlive(), planB.IsComposerPlanAlive(), paneB.RightPlanHandle.Valid())
	}
	if planA.IsRightPlanDocked() || planA.IsRightPlanAlive() || !planA.IsComposerPlanAlive() {
		t.Fatalf("切焦至 B 后非聚焦 A 应在底部显示计划卡：rightDocked=%v rightAlive=%v compAlive=%v",
			planA.IsRightPlanDocked(), planA.IsRightPlanAlive(), planA.IsComposerPlanAlive())
	}
	if !tt.HasText(goalA) || !tt.HasText(goalB) {
		t.Fatalf("切焦后两屏计划卡均应可见：texts=%q", tt.Texts())
	}

	// 3. 模拟 B 处于底部计划卡退场态（ComposerPlanAlive=true）时切回 A：不得阻塞 A 挂载右侧计划卡。
	planB.SetComposerPlanAlive(true)
	a.Composer.Panes.SetActive(pane.PrimaryID)
	a.CommitActiveSession(sidA)
	a.SyncStageNav()
	advanceFrames(tt, 6, 16*time.Millisecond)

	if !planA.IsRightPlanDocked() || !planA.IsRightPlanAlive() || !paneA.RightPlanHandle.Valid() {
		t.Fatalf("B 的 ComposerPlanAlive 退场态不得阻塞 A 挂载右侧计划卡：rightDocked=%v rightAlive=%v handle=%v",
			planA.IsRightPlanDocked(), planA.IsRightPlanAlive(), paneA.RightPlanHandle.Valid())
	}

	// 4. 关闭右屏 B：B 卸载清理自身计划卡状态，存活左屏 A 右侧计划卡不受影响。
	a.Composer.Panes.ClosePane(pane.SecondaryID)
	showRightSig.Set(false)
	a.SyncStageNav()
	advanceFrames(tt, 6, 16*time.Millisecond)

	if planB.IsRightPlanDocked() || planB.IsRightPlanAlive() || planB.IsComposerPlanAlive() {
		t.Fatalf("关闭右屏 B 后应清空 B 计划卡状态：rightDocked=%v rightAlive=%v compAlive=%v",
			planB.IsRightPlanDocked(), planB.IsRightPlanAlive(), planB.IsComposerPlanAlive())
	}
	if !planA.IsRightPlanDocked() || !planA.IsRightPlanAlive() || !paneA.RightPlanHandle.Valid() {
		t.Fatalf("关闭右屏 B 不应破坏存活左屏 A 的右侧计划卡：rightDocked=%v rightAlive=%v handle=%v",
			planA.IsRightPlanDocked(), planA.IsRightPlanAlive(), paneA.RightPlanHandle.Valid())
	}

	assertCleanReactive(t, tt)
}
