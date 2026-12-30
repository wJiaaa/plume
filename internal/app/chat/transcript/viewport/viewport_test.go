// viewport_test.go 验证 viewport 子包的停靠栏单调交接、窗口几何计算、回合锚定收窄与零响应式违例不变量。
package viewport

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func assertCleanViewportReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("检测到未追踪信号读取 Untracked=%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("检测到静态副作用 StaticEffects=%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("检测到构建期写信号 OwnedWrites=%v", got)
	}
}

func TestDockHandoverMonotonicWidth(t *testing.T) {
	const laneW float32 = 280
	const targetPanelW float32 = 420
	prevTotal := float32(-1)
	for step := 0; step <= 20; step++ {
		prog := float32(step) / 20
		curPanelW := targetPanelW * prog
		eff := ComputeEffectiveDockLayout(dockHandoverYield, laneW, 1, false, pane.PanelHandoverState{
			Active:        true,
			PanelOpen:     true,
			CurPanelW:     curPanelW,
			TargetPanelW:  targetPanelW,
			PanelProgress: prog,
		})
		total := curPanelW + eff.Width
		if prevTotal >= 0 && total < prevTotal-0.6 {
			t.Fatalf("开面板让位总宽出现回缩：step=%d prev=%.2f cur=%.2f (panel=%.2f dock=%.2f)", step, prevTotal, total, curPanelW, eff.Width)
		}
		prevTotal = total
	}
}

func TestViewportGeometryAndQuestionBounds(t *testing.T) {
	if got := BottomPadding(false, 0, 0, 800); got != BottomInset {
		t.Fatalf("非悬浮模式底边距应为 %.1f，实际 %.1f", BottomInset, got)
	}
	if got := BottomPadding(true, 120, 100, 800); math.Abs(float64(got-(120+FloatingComposerGap))) > 0.5 {
		t.Fatalf("悬浮模式底边距异常：got=%.1f", got)
	}
	start, end := QuestionWindowBounds(25, 10)
	if end-start != QuestionNavLimit || start < 0 || end > 25 {
		t.Fatalf("提问导航窗口区间异常：[%d,%d)", start, end)
	}
	if got := SessionSwitchDir([]session.Summary{{ID: "a"}, {ID: "b"}}, "a", "b"); got != 1 {
		t.Fatalf("下切方向应为 +1，实际 %d", got)
	}
}

func TestViewportReactiveComponentsClean(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0)
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SetComposerDockH(116)
	scroll := ui.NewScrollState()
	a := &state.App{}
	vp := &statetranscript.TranscriptViewport{}

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		_ = SmoothDockHeight(cp, true, func() bool { return false })
		_ = SmoothApprovalBottom(cp, func() bool { return false })
		_ = NewJumpFlashTracker(vp)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildBackToBottom(a, "vp-back-bottom", scroll, nil, nil)
		})
	}, 640, 400)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(24 * time.Millisecond)
	assertCleanViewportReactive(t, tt)
}
