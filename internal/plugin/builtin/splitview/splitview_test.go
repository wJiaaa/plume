// splitview_test.go 全面验证 L1 双会话分屏状态机的开启、同会话互斥、空白页规则、关闭、删除归档、窄屏退化恢复、拖拽/键盘钳制与并发竞态安全。
package splitview

import (
	"errors"
	"math"
	"slices"
	"sync"
	"testing"
)

func TestOpenSplitRulesAndNoDuplicateSession(t *testing.T) {
	ctrl := NewController(0)
	if ctrl.Share() != DefaultShare {
		t.Fatalf("expected default share 0.5, got %v", ctrl.Share())
	}

	// 1. 窄屏 < 760px 拒绝新开分屏。
	narrow := ctrl.OpenSplit("s1", "s2", 759)
	if !errors.Is(narrow.Err, ErrTooNarrow) || narrow.SplitActive || ctrl.Active() {
		t.Fatalf("expected ErrTooNarrow on 759px, got %+v", narrow)
	}

	// 2. 空目标拒绝。
	empty := ctrl.OpenSplit("s1", "", 1200)
	if !errors.Is(empty.Err, ErrEmptyTarget) || ctrl.Active() {
		t.Fatalf("expected ErrEmptyTarget, got %+v", empty)
	}

	// 3. 单屏对当前会话调用 OpenSplit 严禁双开同会话。
	same := ctrl.OpenSplit("s1", "s1", 1200)
	if same.Err != nil || same.SplitActive || ctrl.Active() || same.NextCurrentID != "s1" {
		t.Fatalf("must not duplicate current session in split: %+v", same)
	}

	// 4. 正常打开分屏：s1 留左成为非焦点，s2 落右成为焦点。
	open1 := ctrl.OpenSplit("s1", "s2", 1200)
	if open1.Err != nil || !open1.SplitActive || open1.Action != ActionOpen || open1.NextCurrentID != "s2" {
		t.Fatalf("unexpected open1: %+v", open1)
	}
	if open1.State.OtherSessionID != "s1" || open1.State.OtherSide != SideLeft || open1.State.FocusedSide != SideRight {
		t.Fatalf("expected s1 on left unfocused & s2 on right focused, got %+v", open1.State)
	}
	if vis := ctrl.VisibleSessionIDs(open1.NextCurrentID); !slices.Equal(vis, []string{"s1", "s2"}) {
		t.Fatalf("expected visible [s1 s2], got %v", vis)
	}

	// 5. 对已打开的另一侧会话 s1 再调 OpenSplit：原子对调焦点，两屏原地不动。
	swap := ctrl.OpenSplit("s2", "s1", 1200)
	if swap.Err != nil || swap.Action != ActionSwapFocus || swap.NextCurrentID != "s1" {
		t.Fatalf("expected atomic swap to s1, got %+v", swap)
	}
	if swap.State.OtherSessionID != "s2" || swap.State.OtherSide != SideRight || swap.State.FocusedSide != SideLeft {
		t.Fatalf("sessions must stay in place after swap: %+v", swap.State)
	}

	// 6. 已分屏时打开新会话 s3：替换非焦点侧（右侧），焦点给 s3，原焦点 s1 留左侧成为非焦点。
	open3 := ctrl.OpenSplit("s1", "s3", 1200)
	if open3.Err != nil || open3.Action != ActionOpen || open3.NextCurrentID != "s3" {
		t.Fatalf("unexpected open3: %+v", open3)
	}
	if open3.State.OtherSessionID != "s1" || open3.State.OtherSide != SideLeft || open3.State.FocusedSide != SideRight {
		t.Fatalf("expected s1 left unfocused & s3 right focused, got %+v", open3.State)
	}
}

func TestOpenSplitFromBlankPageAndAutoCollapse(t *testing.T) {
	ctrl := NewController(0.5)

	// 焦点屏为空白页（currentID == ""）：target 置于右侧，空白页保持左侧焦点。
	res := ctrl.OpenSplit("", "s2", 1200)
	if res.Err != nil || !res.SplitActive || res.NextCurrentID != "" || res.ReadSessionID != "s2" {
		t.Fatalf("expected blank page to keep focus with s2 on other side, got %+v", res)
	}
	if res.State.OtherSessionID != "s2" || res.State.OtherSide != SideRight || res.State.FocusedSide != SideLeft {
		t.Fatalf("unexpected blank split state: %+v", res.State)
	}

	// 切离空白页到另一屏会话 s2：自动收起分屏并扶正 s2，且保留右侧 PaneID 防重挂。
	sel := ctrl.SelectSession("", "s2")
	if sel.Action != ActionCollapse || sel.SplitActive || sel.NextCurrentID != "s2" || sel.State.FocusedSide != SideRight {
		t.Fatalf("expected collapse promoting s2 on right, got %+v", sel)
	}

	// 再次在空白页开分屏后切离到第三会话 s3：同样自动收起分屏。
	ctrl.OpenSplit("", "s2", 1200)
	sel3 := ctrl.SelectSession("", "s3")
	if sel3.Action != ActionCollapse || sel3.SplitActive || sel3.NextCurrentID != "s3" {
		t.Fatalf("leaving blank page for s3 must collapse split: %+v", sel3)
	}
}

func TestSelectSessionSwapAndNormalSwitch(t *testing.T) {
	ctrl := NewController(0.5)
	openRes := ctrl.OpenSplit("left-s", "right-s", 1280)
	cur := openRes.NextCurrentID // "right-s" (focused on right), other="left-s" (left)

	// 选中另一侧会话：原地原子互换焦点与 OtherSide。
	swap := ctrl.SelectSession(cur, "left-s")
	if swap.Action != ActionSwapFocus || !swap.SplitActive || swap.NextCurrentID != "left-s" {
		t.Fatalf("expected ActionSwapFocus to left-s, got %+v", swap)
	}
	if swap.State.OtherSessionID != "right-s" || swap.State.OtherSide != SideRight || swap.State.FocusedSide != SideLeft {
		t.Fatalf("expected left-s left focused & right-s right unfocused, got %+v", swap.State)
	}

	// 选中新会话 s3：替换焦点侧，另一侧 right-s 保持不动。
	sw := ctrl.SelectSession("left-s", "s3")
	if sw.Action != ActionSwitch || !sw.SplitActive || sw.NextCurrentID != "s3" {
		t.Fatalf("expected focused switch to s3 keeping split, got %+v", sw)
	}
	if sw.State.OtherSessionID != "right-s" || sw.State.OtherSide != SideRight {
		t.Fatalf("unfocused pane must stay untouched: %+v", sw.State)
	}
}

func TestCloseScreenToggleAndFocusOther(t *testing.T) {
	ctrl := NewController(0.5)

	// ToggleSplit 无其他会话报错。
	noOther := ctrl.ToggleSplit("s1", "", 1200)
	if !errors.Is(noOther.Err, ErrNoOtherSession) {
		t.Fatalf("expected ErrNoOtherSession, got %+v", noOther)
	}

	// ToggleSplit 窄屏报错。
	tooNarrow := ctrl.ToggleSplit("s1", "s2", 700)
	if !errors.Is(tooNarrow.Err, ErrTooNarrow) {
		t.Fatalf("expected ErrTooNarrow, got %+v", tooNarrow)
	}

	// ToggleSplit 打开 s2。
	togOpen := ctrl.ToggleSplit("s1", "s2", 1200)
	if togOpen.Err != nil || !togOpen.SplitActive || togOpen.NextCurrentID != "s2" {
		t.Fatalf("unexpected ToggleSplit open: %+v", togOpen)
	}

	// FocusOther 切到 s1（左屏焦点）。
	foc := ctrl.FocusOther("s2")
	if foc.Action != ActionSwapFocus || foc.NextCurrentID != "s1" || foc.State.FocusedSide != SideLeft {
		t.Fatalf("unexpected FocusOther: %+v", foc)
	}

	// CloseScreen 关非焦点屏 s2：保留焦点屏 s1。
	closeUnfocused := ctrl.CloseScreen("s1", "s2")
	if closeUnfocused.Action != ActionClose || closeUnfocused.ClosedFocused || closeUnfocused.NextCurrentID != "s1" || closeUnfocused.SplitActive || closeUnfocused.SurvivingPaneID != PaneLeftID {
		t.Fatalf("unexpected close unfocused: %+v", closeUnfocused)
	}

	// 重新分屏后关闭焦点屏 s2（右屏）：左屏 s1 扶正为单屏焦点。
	ctrl.OpenSplit("s1", "s2", 1200) // s1 left unfocused, s2 right focused
	closeFocused := ctrl.CloseScreen("s2", "s2")
	if closeFocused.Action != ActionClose || !closeFocused.ClosedFocused || closeFocused.NextCurrentID != "s1" || closeFocused.SplitActive || closeFocused.SurvivingPaneID != PaneLeftID {
		t.Fatalf("unexpected close focused: %+v", closeFocused)
	}

	// 再次分屏后调用 ToggleSplit 即使窗口变窄也能关闭非焦点屏。
	ctrl.OpenSplit("s1", "s2", 1200)
	togClose := ctrl.ToggleSplit("s2", "s3", 600)
	if togClose.Err != nil || togClose.SplitActive || togClose.NextCurrentID != "s2" {
		t.Fatalf("ToggleSplit close must succeed even on narrow window: %+v", togClose)
	}
}

func TestOnSessionRemovedArchiveAndDelete(t *testing.T) {
	ctrl := NewController(0.5)
	ctrl.OpenSplit("s1", "s2", 1200) // s1 left unfocused, s2 right focused

	// 查看原本已归档会话（viewingArchived=true）不赶出。
	keep := ctrl.OnSessionRemoved("s2", "s2", true, true)
	if keep.Action != ActionNone || !keep.SplitActive || keep.NextCurrentID != "s2" {
		t.Fatalf("viewing already-archived session must not evict: %+v", keep)
	}

	// 新归档非焦点屏 s1：自动收起分屏，保留焦点 s2。
	col := ctrl.OnSessionRemoved("s2", "s1", true, false)
	if col.Action != ActionCollapse || col.SplitActive || col.NextCurrentID != "s2" {
		t.Fatalf("archiving unfocused pane must collapse split: %+v", col)
	}

	// 删除焦点屏 s2：焦点屏变空白，保留另一屏 s1。
	ctrl.OpenSplit("s1", "s2", 1200) // s1 left unfocused, s2 right focused
	clr := ctrl.OnSessionRemoved("s2", "s2", false, false)
	if clr.Action != ActionClearFocused || !clr.SplitActive || clr.NextCurrentID != "" {
		t.Fatalf("deleting focused pane must clear focused and preserve other pane: %+v", clr)
	}
	if clr.State.OtherSessionID != "s1" || clr.State.OtherSide != SideLeft || clr.State.FocusedSide != SideRight {
		t.Fatalf("preserved other pane state mismatch: %+v", clr.State)
	}

	// 随后删除剩余的非焦点屏 s1：自动收起分屏。
	col2 := ctrl.OnSessionRemoved("", "s1", false, false)
	if col2.Action != ActionCollapse || col2.SplitActive || col2.NextCurrentID != "" {
		t.Fatalf("deleting remaining other pane must collapse split: %+v", col2)
	}
}

func TestComputeLayoutDegradeRestoreAndClamping(t *testing.T) {
	ctrl := NewController(0.5)
	ctrl.OpenSplit("s1", "s2", 1400) // s1 left unfocused, s2 right focused

	// 1. 正常宽屏：渲染双屏，左 600 + 分割线 1 + 右 599 = 1200。
	lay := ctrl.ComputeLayout("s2", 1400, 1200)
	if !lay.SplitRendered || lay.Degraded || lay.LeftWidth != 600 || lay.RightWidth != 599 || lay.DividerX != 600 || lay.DividerWidth != 1 {
		t.Fatalf("unexpected normal layout: %+v", lay)
	}
	if len(lay.Panes) != 2 || lay.Panes[0].PaneID != PaneLeftID || lay.Panes[0].SessionID != "s1" || lay.Panes[0].Focused {
		t.Fatalf("unexpected left slot: %+v", lay.Panes)
	}
	if lay.Panes[1].PaneID != PaneRightID || lay.Panes[1].SessionID != "s2" || !lay.Panes[1].Focused || lay.FocusedPaneID != PaneRightID {
		t.Fatalf("unexpected right slot: %+v", lay.Panes)
	}

	// 2. 窗口窄于 760px：保留内存态，临时退化单屏，且保留右侧稳定 PaneID="right"。
	degWin := ctrl.ComputeLayout("s2", 759, 900)
	if degWin.SplitRendered || !degWin.Degraded || len(degWin.Panes) != 1 || degWin.Panes[0].PaneID != PaneRightID || degWin.Panes[0].SessionID != "s2" {
		t.Fatalf("unexpected window-narrow degraded layout: %+v", degWin)
	}

	// 3. 舞台窄于 641px（如右侧工具面板占宽）：同样临时退化单屏，拉宽自动恢复。
	degStage := ctrl.ComputeLayout("s2", 1200, 640)
	if degStage.SplitRendered || !degStage.Degraded || len(degStage.Panes) != 1 || degStage.Panes[0].PaneID != PaneRightID {
		t.Fatalf("unexpected stage-narrow degraded layout: %+v", degStage)
	}
	restored := ctrl.ComputeLayout("s2", 1200, 641)
	if !restored.SplitRendered || restored.Degraded || restored.LeftWidth != 320 || restored.RightWidth != 320 {
		t.Fatalf("expected auto-restore at 641px with 320/320 split, got %+v", restored)
	}

	// 4. 极端比例下左右单屏严格钳制 >= 320px。
	ctrl.SetShare(0.2)
	clamped := ctrl.ComputeLayout("s2", 1200, 1000)
	if clamped.LeftWidth != MinPaneWidth || clamped.RightWidth != 1000-DividerWidth-MinPaneWidth {
		t.Fatalf("expected left clamped to 320 at 1000px stage, got left=%v right=%v", clamped.LeftWidth, clamped.RightWidth)
	}
}

func TestDragKeyboardAndResetShare(t *testing.T) {
	ctrl := NewController(0.5)

	// 从 600px 向右拖 +120px（总宽 1200）→ 720 / 1200 = 0.6。
	s1 := ctrl.ApplyDrag(600, 120, 1200)
	if math.Abs(float64(s1-0.6)) > 1e-4 {
		t.Fatalf("expected share 0.6, got %v", s1)
	}

	// 拖拽越界向右 +900px（总宽 1200，maxLeft = 879）→ 879 / 1200 = 0.7325（满足右屏 >= 320px）。
	sMax := ctrl.ApplyDrag(600, 900, 1200)
	wantMax := float32(1200-DividerWidth-MinPaneWidth) / float32(1200)
	if math.Abs(float64(sMax-wantMax)) > 1e-4 {
		t.Fatalf("expected right-clamped share %v, got %v", wantMax, sMax)
	}

	// 超宽舞台 3000px 拖拽到极右/极左：仅受左右各 320px 最小宽钳制（无固定 0.2/0.8 比例封顶）。
	sWide := ctrl.ApplyDrag(1500, 1200, 3000)
	wantWideMax := float32(3000-DividerWidth-MinPaneWidth) / float32(3000)
	if math.Abs(float64(sWide-wantWideMax)) > 1e-4 {
		t.Fatalf("expected 320px-clamped max share %v on 3000px stage, got %v", wantWideMax, sWide)
	}
	sWideMin := ctrl.ApplyDrag(1500, -1400, 3000)
	wantWideMin := float32(MinPaneWidth) / float32(3000)
	if math.Abs(float64(sWideMin-wantWideMin)) > 1e-4 {
		t.Fatalf("expected 320px-clamped min share %v on 3000px stage, got %v", wantWideMin, sWideMin)
	}

	// 关闭分屏后内存比例复位至 0.5，重新开启分屏不沿用上次拖拽比例。
	ctrl.OpenSplit("s1", "s2", 1600)
	ctrl.ApplyDrag(800, 200, 1600)
	ctrl.CloseScreen("s2", "s1")
	if ctrl.Share() != DefaultShare {
		t.Fatalf("closing split must reset in-memory share to 0.5, got %v", ctrl.Share())
	}

	// ResetShare 复位 0.5。
	if r := ctrl.ResetShare(); r != DefaultShare || ctrl.Share() != DefaultShare {
		t.Fatalf("expected reset share 0.5, got %v / %v", r, ctrl.Share())
	}

	// 键盘步进 +16px 与 Shift -64px（总宽 1600：800 → 816 → 752）。
	k1 := ctrl.StepKeyboard(1600, KeyboardStepPx)
	if math.Abs(float64(k1-816.0/1600.0)) > 1e-4 {
		t.Fatalf("expected keyboard +16px share 0.51, got %v", k1)
	}
	k2 := ctrl.StepKeyboard(1600, -KeyboardFastStepPx)
	if math.Abs(float64(k2-752.0/1600.0)) > 1e-4 {
		t.Fatalf("expected keyboard -64px share 0.47, got %v", k2)
	}

	// NaN / Inf / 负值归一化回 DefaultShare。
	if got := ctrl.SetShare(float32(math.NaN())); got != DefaultShare {
		t.Fatalf("NaN share must normalize to 0.5, got %v", got)
	}
}

func TestControllerConcurrentRaceSafety(t *testing.T) {
	ctrl := NewController(0.5)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				switch (i + id) % 7 {
				case 0:
					ctrl.OpenSplit("s1", "s2", 1280)
				case 1:
					ctrl.SelectSession("s2", "s1")
				case 2:
					_ = ctrl.ComputeLayout("s1", 1280, 1080)
				case 3:
					ctrl.ApplyDrag(540, float32((i%9)-4)*12, 1080)
				case 4:
					ctrl.StepKeyboard(1080, KeyboardStepPx)
				case 5:
					ctrl.FocusOther("s1")
				case 6:
					ctrl.OnSessionRemoved("s1", "s2", false, false)
					ctrl.ResetShare()
				}
				_ = ctrl.VisibleSessionIDs("s1")
				_ = ctrl.State()
			}
		}(g)
	}
	wg.Wait()
}
