// welcome_fox_yield_test.go 验证窄屏/侧栏/分屏恢复、英文问候语宽距与普通动效逐帧淡入淡出（巡逻/扑蝶全宽度像素扫描已移至 //go:build visual）。
package composer

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/ui/tokens/theme"
)

func (h *welcomeFoxHarness) pumpFrames(n int, step time.Duration) {
	for range n {
		h.tt.Advance(step)
		h.tt.Frame()
	}
}

func (h *welcomeFoxHarness) foxOrangeCountNearCard() int {
	card := h.cardRect()
	region := ui.Rect{X: card.X, Y: max(float32(0), card.Y-140), W: card.W + 40, H: 148}
	_, cnt := findFoxOrangeBounds(h.tt.Image(), region, 1)
	return cnt
}

// 审核项 1：同一 harness 不重建，验证宽度缩放、侧栏开合、分屏变单格后的自动恢复，以及英文界面 7 字母名字正常显示且零重叠。
func TestWelcomeFoxNarrowRecoveryAndEnglishGreeting(t *testing.T) {
	t.Run("resize_1180_to_760_and_back", func(t *testing.T) {
		h := newWelcomeFoxHarness(t, 1180, 800, false)
		h.sidebarSig.Set(kit.SidebarDefaultWidth)
		h.pumpFrames(12, 16*time.Millisecond)
		if cnt := h.foxOrangeCountNearCard(); cnt < 80 {
			t.Fatalf("初始 1180 宽应显示狐狸: orange=%d card=%+v greet=%+v", cnt, h.cardRect(), h.greetingRect())
		}

		// 缩窄到 760（侧栏展开）→ 触碰问候语安全边界，淡出归 0 并彻底停钟。
		h.tt.Resize(760, 800)
		h.pumpFrames(20, 16*time.Millisecond)
		if cnt := h.foxOrangeCountNearCard(); cnt != 0 {
			t.Fatalf("缩窄至 760（侧栏展开）时狐狸应隐藏: orange=%d card=%+v greet=%+v", cnt, h.cardRect(), h.greetingRect())
		}
		if alpha := welcomeFoxAlphaFor(h.app, h.cp); alpha > 0.01 {
			t.Fatalf("缩窄至 760 后狐狸 alpha 应淡出至 0 并停钟: alpha=%.4f", alpha)
		}

		// 拉回 1180，不按任何键、不移动鼠标 → 狐狸必须自动唤醒并平滑淡入恢复（>= 80 橙色像素）。
		h.tt.Resize(1180, 800)
		h.pumpFrames(16, 16*time.Millisecond)
		if cnt := h.foxOrangeCountNearCard(); cnt < 80 {
			t.Fatalf("拉回 1180 后不按任何键狐狸未自动恢复: orange=%d alpha=%.4f card=%+v greet=%+v", cnt, welcomeFoxAlphaFor(h.app, h.cp), h.cardRect(), h.greetingRect())
		}
		if alpha := welcomeFoxAlphaFor(h.app, h.cp); alpha < 0.99 {
			t.Fatalf("拉回 1180 后狐狸 alpha 应恢复至 1: alpha=%.4f", alpha)
		}
		assertComposerReactiveClean(t, h.tt)
	})

	t.Run("mount_narrow_760_then_widen", func(t *testing.T) {
		h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
			width:           760,
			height:          800,
			initialSidebarW: kit.SidebarDefaultWidth,
		})
		if cnt := h.foxOrangeCountNearCard(); cnt != 0 {
			t.Fatalf("初始窄屏 760+侧栏应隐藏狐狸: orange=%d card=%+v greet=%+v", cnt, h.cardRect(), h.greetingRect())
		}
		if alpha := welcomeFoxAlphaFor(h.app, h.cp); alpha > 0.01 {
			t.Fatalf("初始窄屏挂载时狐狸 alpha 应为 0: alpha=%.4f", alpha)
		}
		h.tt.Resize(1180, 800)
		h.pumpFrames(16, 16*time.Millisecond)
		if cnt := h.foxOrangeCountNearCard(); cnt < 80 {
			t.Fatalf("初始窄屏拉宽到 1180 后不按任何键狐狸未自动恢复: orange=%d alpha=%.4f card=%+v greet=%+v", cnt, welcomeFoxAlphaFor(h.app, h.cp), h.cardRect(), h.greetingRect())
		}
	})

	t.Run("sidebar_toggle_at_780", func(t *testing.T) {
		h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
			width:           780,
			height:          800,
			initialSidebarW: kit.SidebarDefaultWidth,
		})
		if cnt := h.foxOrangeCountNearCard(); cnt != 0 {
			t.Fatalf("780 宽展开侧栏时狐狸应隐藏: orange=%d card=%+v greet=%+v", cnt, h.cardRect(), h.greetingRect())
		}
		if alpha := welcomeFoxAlphaFor(h.app, h.cp); alpha > 0.01 {
			t.Fatalf("780 宽展开侧栏时 alpha 应为 0: alpha=%.4f", alpha)
		}

		// 收起侧栏（不按任何键）→ 狐狸自动恢复。
		h.sidebarSig.Set(0)
		h.pumpFrames(16, 16*time.Millisecond)
		if cnt := h.foxOrangeCountNearCard(); cnt < 80 {
			t.Fatalf("780 宽收起侧栏后狐狸未自动恢复: orange=%d alpha=%.4f card=%+v greet=%+v", cnt, welcomeFoxAlphaFor(h.app, h.cp), h.cardRect(), h.greetingRect())
		}

		// 再次展开侧栏 → 淡出至 0 并停钟；再收起 → 再次自动恢复。
		h.sidebarSig.Set(kit.SidebarDefaultWidth)
		h.pumpFrames(16, 16*time.Millisecond)
		if cnt := h.foxOrangeCountNearCard(); cnt != 0 || welcomeFoxAlphaFor(h.app, h.cp) > 0.01 {
			t.Fatalf("780 宽再次展开侧栏时狐狸应隐藏归 0: orange=%d alpha=%.4f", cnt, welcomeFoxAlphaFor(h.app, h.cp))
		}
		h.sidebarSig.Set(0)
		h.pumpFrames(16, 16*time.Millisecond)
		if cnt := h.foxOrangeCountNearCard(); cnt < 80 || welcomeFoxAlphaFor(h.app, h.cp) < 0.99 {
			t.Fatalf("780 宽第二次收起侧栏后狐狸未自动恢复: orange=%d alpha=%.4f", cnt, welcomeFoxAlphaFor(h.app, h.cp))
		}
	})

	t.Run("split_pane_to_single_pane", func(t *testing.T) {
		h := newWelcomeFoxHarness(t, 1180, 800, false)
		h.sidebarSig.Set(kit.SidebarDefaultWidth)
		sec, ok := h.app.Composer.Panes.OpenSecondary("")
		if !ok || sec == nil {
			t.Fatal("打开右侧分屏失败")
		}
		h.secondaryCP = sec
		h.app.Composer.Panes.SetActive(h.cp.ID)
		h.splitSig.Set(true)
		h.syncSignals()
		h.pumpFrames(16, 16*time.Millisecond)

		if cnt := h.foxOrangeCountNearCard(); cnt != 0 || welcomeFoxAlphaFor(h.app, h.cp) > 0.01 {
			t.Fatalf("1180 宽含侧栏分屏时左格偏窄应隐藏狐狸: orange=%d alpha=%.4f card=%+v greet=%+v", cnt, welcomeFoxAlphaFor(h.app, h.cp), h.cardRect(), h.greetingRect())
		}

		// 关闭分屏变回单格，不按任何键 → 狐狸自动恢复。
		h.app.Composer.Panes.ClosePane(sec.ID)
		h.splitSig.Set(false)
		h.secondaryCP = nil
		h.syncSignals()
		h.pumpFrames(16, 16*time.Millisecond)

		if cnt := h.foxOrangeCountNearCard(); cnt < 80 || welcomeFoxAlphaFor(h.app, h.cp) < 0.99 {
			t.Fatalf("分屏变回单格后狐狸未自动恢复: orange=%d alpha=%.4f card=%+v greet=%+v", cnt, welcomeFoxAlphaFor(h.app, h.cp), h.cardRect(), h.greetingRect())
		}
	})

	t.Run("english_greeting_with_7_letter_name", func(t *testing.T) {
		h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
			width:  1180,
			height: 800,
			dark:   false,
			locale: "en",
		})
		h.pumpFrames(10, 16*time.Millisecond)
		card := h.cardRect()
		greet := h.greetingRect()
		if greet.W < 360 {
			t.Fatalf("英文问候语宽度异常偏窄，疑似未切到英文: greet=%+v", greet)
		}
		img := h.tt.Image()
		searchRegion := ui.Rect{X: card.X, Y: max(float32(0), card.Y-140), W: card.W + 40, H: 148}
		foxBox, orangeCnt := findFoxOrangeBounds(img, searchRegion, 1)
		if orangeCnt < 80 {
			t.Fatalf("英文界面下狐狸被错误隐藏: orange=%d card=%+v greet=%+v", orangeCnt, card, greet)
		}
		if _, greetOrange := findFoxOrangeBounds(img, greet, 1); greetOrange > 0 {
			t.Fatalf("英文界面下狐狸侵入问候语: greetOrange=%d greet=%+v foxBox=%v", greetOrange, greet, foxBox)
		}
		if minX, minY, maxX, maxY, ok := h.foxCtrl().PixelBounds(); ok {
			foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(maxX - minX), H: float32(maxY - minY)}
			if rectsOverlap(foxRect, greet) {
				t.Fatalf("英文界面下狐狸包围盒与问候语重叠: fox=%+v greet=%+v", foxRect, greet)
			}
		}
		// 显式核对最宽 530pt 英文晚间问候语在 719pt 输入框上（含 2x Retina）的纯布局计算不会误杀狐狸。
		worstCard := ui.Rect{X: 350, Y: 407, W: 719, H: 89}
		worstGreet := ui.Rect{X: 350 + (719-530)/2, Y: 348, W: 530, H: 31}
		layout, blocked := computeWelcomeFoxLayout(worstCard, worstGreet, ui.Rect{}, 2.0)
		if blocked {
			t.Fatalf("530pt 英文问候语在 719pt 输入框上不应被误判隐藏: layout=%+v", layout)
		}
		if layout.SeatX()-14*layout.EffectiveCellSize() <= float64(worstGreet.X+worstGreet.W) {
			t.Fatalf("530pt 英文问候语坐姿安全距不足: seatX=%.1f greetRight=%.1f effCell=%.2f",
				layout.SeatX(), worstGreet.X+worstGreet.W, layout.EffectiveCellSize())
		}
		t.Logf("english ok: card=%+v greet=%+v foxBox=%v orange=%d worstSeatOffset=%.1f", card, greet, foxBox, orangeCnt, layout.SeatOffsetFromRight)
	})
}

// 审核项 3A：普通动效（reduced=false）下按 16ms 逐帧量补全浮层与批准条出现/消失全过程，
// 断言浮层/批准条矩形内狐狸橙色像素每帧均为 0，且透明度单向平滑变化无回跳。
func TestWelcomeFoxNormalMotionYieldFrameByFrame(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	if cnt := h.foxOrangeCountNearCard(); cnt < 80 {
		t.Fatalf("初始应可见狐狸: orange=%d", cnt)
	}
	comp := h.cp.EnsureComposer()
	if comp.InputHandle.Valid() {
		comp.InputHandle.Focus()
	}
	h.tt.Frame()

	// 1. 打开 "/" 补全浮层 → 按 16ms 逐帧检查：浮层内每帧狐狸像素=0，alpha 单向下降且经历中间过渡帧。
	h.tt.Type("/")
	if !comp.Ac.Open {
		t.Fatal("键入 '/' 后自动补全浮层未打开")
	}
	prevAlpha := welcomeFoxAlphaFor(h.app, h.cp)
	midFadeFrames := 0
	acBoxSeen := false
	for frame := 0; frame < 14; frame++ {
		if frame > 0 {
			h.tt.Advance(16 * time.Millisecond)
			h.tt.Frame()
		}
		img := h.tt.Image()
		if acRect, ok := h.tt.Find("/clear"); ok && acRect.W > 0 {
			card := h.cardRect()
			popTop := max(float32(0), acRect.Y-36)
			popRect := ui.Rect{X: card.X, Y: popTop, W: card.W, H: max(float32(10), card.Y-popTop-4)}
			acBoxSeen = true
			if _, cnt := findFoxOrangeBounds(img, popRect, 1); cnt > 0 {
				t.Fatalf("补全浮层让位第 %d 帧浮层区域内出现狐狸橙色像素: cnt=%d popRect=%+v", frame, cnt, popRect)
			}
		}
		curAlpha := welcomeFoxAlphaFor(h.app, h.cp)
		if curAlpha > prevAlpha+1e-4 {
			t.Fatalf("补全浮层让位第 %d 帧透明度回跳增加: prev=%.4f cur=%.4f", frame, prevAlpha, curAlpha)
		}
		if curAlpha > 0.05 && curAlpha < 0.95 {
			midFadeFrames++
		}
		prevAlpha = curAlpha
	}
	if !acBoxSeen {
		t.Fatal("未定位到补全浮层区域")
	}
	if midFadeFrames == 0 {
		t.Fatal("补全浮层让位未经过普通动效 120ms 平滑淡出（疑似仍走了瞬切）")
	}
	if prevAlpha > 0.01 || h.foxOrangeCountNearCard() != 0 {
		t.Fatalf("补全浮层打开后狐狸未完全隐藏: alpha=%.4f orange=%d", prevAlpha, h.foxOrangeCountNearCard())
	}

	// 关闭补全浮层 → 按 16ms 逐帧检查透明度单向回升且经历中间过渡帧。
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	prevAlpha = welcomeFoxAlphaFor(h.app, h.cp)
	midFadeInFrames := 0
	for frame := 0; frame < 14; frame++ {
		if frame > 0 {
			h.tt.Advance(16 * time.Millisecond)
			h.tt.Frame()
		}
		curAlpha := welcomeFoxAlphaFor(h.app, h.cp)
		if curAlpha < prevAlpha-1e-4 {
			t.Fatalf("补全浮层关闭恢复第 %d 帧透明度回跳减少: prev=%.4f cur=%.4f", frame, prevAlpha, curAlpha)
		}
		if curAlpha > 0.05 && curAlpha < 0.95 {
			midFadeInFrames++
		}
		prevAlpha = curAlpha
	}
	if midFadeInFrames == 0 {
		t.Fatal("补全浮层关闭恢复未经过普通动效平滑淡入")
	}
	if prevAlpha < 0.99 || h.foxOrangeCountNearCard() < 80 {
		t.Fatalf("补全浮层关闭后狐狸未恢复显示: alpha=%.4f orange=%d", prevAlpha, h.foxOrangeCountNearCard())
	}

	// 2. 注入批准条 → 按 16ms 逐帧检查每帧批准条区域内狐狸像素为 0、alpha 单向平滑下降。
	h.cp.SessionID = "s-welcome-approve-normal"
	h.app.CurrentID = "s-welcome-approve-normal"
	h.app.AgentRuntime.ClearApprovals()
	h.app.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Req: agent.ApprovalRequest{
			ID:        "ap-normal-1",
			SessionID: "s-welcome-approve-normal",
			ToolName:  "bash",
			Title:     "需要批准执行命令",
		},
	})
	h.syncSignals()
	h.tt.Frame()

	prevAlpha = welcomeFoxAlphaFor(h.app, h.cp)
	midApprovalFadeOut := 0
	approvalSeen := false
	for frame := 0; frame < 16; frame++ {
		if frame > 0 {
			h.tt.Advance(16 * time.Millisecond)
			h.tt.Frame()
		}
		img := h.tt.Image()
		if titleRect, ok := h.tt.Find("需要批准执行命令"); ok && titleRect.W > 0 {
			card := h.cardRect()
			bannerTop := max(float32(0), titleRect.Y-16)
			bannerRect := ui.Rect{
				X: card.X,
				Y: bannerTop,
				W: card.W,
				H: max(float32(20), card.Y-8-bannerTop),
			}
			approvalSeen = true
			if _, cnt := findFoxOrangeBounds(img, bannerRect, 1); cnt > 0 {
				t.Fatalf("批准条让位第 %d 帧批准条区域内出现狐狸橙色像素: cnt=%d bannerRect=%+v", frame, cnt, bannerRect)
			}
		}
		curAlpha := welcomeFoxAlphaFor(h.app, h.cp)
		if curAlpha > prevAlpha+1e-4 {
			t.Fatalf("批准条让位第 %d 帧透明度回跳增加: prev=%.4f cur=%.4f", frame, prevAlpha, curAlpha)
		}
		if curAlpha > 0.05 && curAlpha < 0.95 {
			midApprovalFadeOut++
		}
		prevAlpha = curAlpha
	}
	if !approvalSeen {
		t.Fatal("未定位到批准条区域")
	}
	if midApprovalFadeOut == 0 {
		t.Fatal("批准条让位未经过普通动效平滑淡出")
	}
	if prevAlpha > 0.01 || h.foxOrangeCountNearCard() != 0 {
		t.Fatalf("批准条出现后狐狸未完全隐藏: alpha=%.4f orange=%d", prevAlpha, h.foxOrangeCountNearCard())
	}

	// 清除批准条 → 按 16ms 逐帧检查透明度单向平滑恢复（等待批准条退场后再淡入）。
	h.app.AgentRuntime.ClearApprovals()
	h.syncSignals()
	h.tt.Frame()
	prevAlpha = welcomeFoxAlphaFor(h.app, h.cp)
	midApprovalFadeIn := 0
	for frame := 0; frame < 30; frame++ {
		if frame > 0 {
			h.tt.Advance(16 * time.Millisecond)
			h.tt.Frame()
		}
		curAlpha := welcomeFoxAlphaFor(h.app, h.cp)
		if curAlpha < prevAlpha-1e-4 {
			t.Fatalf("批准条消失恢复第 %d 帧透明度回跳减少: prev=%.4f cur=%.4f", frame, prevAlpha, curAlpha)
		}
		if curAlpha > 0.05 && curAlpha < 0.95 {
			midApprovalFadeIn++
		}
		prevAlpha = curAlpha
	}
	if midApprovalFadeIn == 0 {
		t.Fatal("批准条消失恢复未经过普通动效平滑淡入")
	}
	if prevAlpha < 0.99 || h.foxOrangeCountNearCard() < 80 {
		t.Fatalf("批准条消失后狐狸未恢复显示: alpha=%.4f orange=%d", prevAlpha, h.foxOrangeCountNearCard())
	}
	t.Logf("normal-motion yield ok: acFadeOut=%d acFadeIn=%d approvalFadeOut=%d approvalFadeIn=%d",
		midFadeFrames, midFadeInFrames, midApprovalFadeOut, midApprovalFadeIn)
}

// MyGo 要窗口连续 2 秒没有新帧才归还显存；久无互动后狐狸必须让出这段安静，动一下鼠标又能醒来。
func TestWelcomeFoxNapsSoWindowCanIdle(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode int
	}{{"首页", 1}, {"对话页", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newWelcomeFoxHarness(t, 1180, 800, false)
			h.modeSig.Set(tc.mode)
			h.pumpFrames(90*20, 50*time.Millisecond)
			ctrl := h.foxCtrl()
			if !ctrl.Napping() {
				act, at := ctrl.Action()
				t.Fatalf("90 秒没人理应睡着，act=%q t=%.2f", act, at)
			}
			for i := range 300 {
				h.tt.Advance(100 * time.Millisecond)
				if h.tt.FrameRequested() || h.tt.Animating() {
					t.Fatalf("睡着后第 %.1f 秒仍在请求新帧，窗口进不了空闲", float64(i)/10)
				}
			}

			h.tt.MoveTo(ui.Point{X: 300, Y: 200})
			h.pumpFrames(20, 16*time.Millisecond)
			if ctrl.Napping() || ctrl.Pose().Eyes == "sleep" {
				t.Fatalf("动鼠标后没有醒来：pose=%+v", ctrl.Pose())
			}
		})
	}
}

// 睡着后没有定时器在走，窗口变窄放不下趴姿时必须自己接着推进，不能停在半途。
func TestWelcomeFoxNapSurvivesResize(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	h.pumpFrames(90*20, 50*time.Millisecond)
	ctrl := h.foxCtrl()
	if act, _ := ctrl.Action(); !ctrl.Napping() || act != "doze" {
		t.Fatalf("宽窗口应趴着睡，act=%q", act)
	}
	for w := float32(1140); w >= 560 && ctrl.Napping(); w -= 20 {
		h.tt.Resize(w, 800)
		h.pumpFrames(2, 16*time.Millisecond)
	}
	if ctrl.Napping() {
		t.Skip("这个版式缩到最窄也放得下趴姿")
	}
	h.pumpFrames(20*20, 50*time.Millisecond)
	if act, _ := ctrl.Action(); !ctrl.Napping() || act != "nap" {
		t.Fatalf("变窄后应换成坐着睡，act=%q napping=%v", act, ctrl.Napping())
	}
}

func TestWelcomeFoxPausesWhileWindowHidden(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	// 先让欢迎页标题与徽标的一次性入场动画播完，随后仅由鼠标移动唤醒狐狸动画。
	h.pumpFrames(100, 16*time.Millisecond)
	h.tt.MoveTo(ui.Point{X: 300, Y: 200})
	h.pumpFrames(2, 16*time.Millisecond)
	if !h.tt.Animating() {
		t.Fatal("隐藏前移动鼠标应已唤醒狐狸逐帧动画")
	}

	h.tt.SetWindowHidden(true)
	h.tt.Frame()
	for i := range 50 {
		h.tt.Advance(100 * time.Millisecond)
		if h.tt.FrameRequested() || h.tt.Animating() {
			t.Fatalf("窗口隐藏后第 %.1f 秒仍在请求新帧或保持动画", float64(i)/10)
		}
	}

	h.tt.SetWindowHidden(false)
	h.tt.Frame()
	h.tt.MoveTo(ui.Point{X: 360, Y: 220})
	h.pumpFrames(6, 16*time.Millisecond)
	if cnt := h.foxOrangeCountNearCard(); cnt < 80 {
		t.Fatalf("窗口取消隐藏后狐狸未恢复绘制: orange=%d", cnt)
	}
	assertComposerReactiveClean(t, h.tt)
}

func TestWelcomeFoxPausesAfterWindowInactive(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	h.tt.MoveTo(ui.Point{X: 300, Y: 200})
	h.pumpFrames(4, 16*time.Millisecond)

	h.tt.SetWindowActive(false)
	h.pumpFrames(120, 100*time.Millisecond)
	ctrl := h.foxCtrl()
	if ctrl.Napping() {
		t.Fatal("失焦 12 秒内应由窗口失焦休眠接管停帧，而非走完 60 秒打盹流程")
	}
	for i := range 100 {
		h.tt.Advance(100 * time.Millisecond)
		if h.tt.FrameRequested() || h.tt.Animating() {
			t.Fatalf("窗口失焦超时后第 %.1f 秒仍在请求新帧，阻断空闲回收", float64(i)/10)
		}
	}

	h.tt.SetWindowActive(true)
	h.tt.Frame()
	h.tt.MoveTo(ui.Point{X: 360, Y: 220})
	h.pumpFrames(6, 16*time.Millisecond)
	if cnt := h.foxOrangeCountNearCard(); cnt < 80 {
		t.Fatalf("窗口重新激活后狐狸未恢复绘制: orange=%d", cnt)
	}
	assertComposerReactiveClean(t, h.tt)
}

// 验证对话态下像素狐狸的 132pt 绘制画布与 welcome-body 透明壳不再遮挡底层内嵌 WebView 点击，
// 同时坐姿狐狸本体仍可点击消费事件，且在 duck=2 避让或设置关闭时热区完全隐藏。
func TestWelcomeFoxAndComposerPassThroughWebViewClicks(t *testing.T) {
	app := &state.App{
		Prefs:       stateprefs.NewStore(stateprefs.DefaultPreferences()),
		SidebarOpen: false,
		CurrentID:   "sess-webview-hit",
		Views:       map[string]*state.SessionView{},
	}
	app.EnsurePanes()
	cp := app.PrimaryPane()
	cp.SessionID = "sess-webview-hit"
	sv := &state.SessionView{Id: cp.SessionID}
	app.Views[cp.SessionID] = sv

	wv := &ui.TestWebView{}
	host := &Host{}
	runHost := &chatrun.Host{}
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		mainWin := app.MainWindow()
		palMemo := ui.NewMemo(func() theme.Palette {
			return theme.Compute(true, s.Hex("#339cff"), 0)
		})
		theme.Bind(palMemo)
		c.Root().Style(s.Background(func() s.Color { return palMemo.Get().Shell })).
			ObserveInput(func(ev ui.InputEvent) {
				mainWin.ObserveRootInput(ev, c.Now())
			}).
			OnPointerMove(func(x, y float32) {
				mainWin.NotifyPointerMove(x, y)
			})
		ui.Box().Key("mock-chat-pane").Ref(&cp.PaneHandle).Style(
			s.Width(s.Fill), s.Height(s.Fill),
		).Children(func() {
			ui.WebView(wv).Key("mock-preview-wv").Style(s.Width(s.Fill), s.Height(s.Fill))
			mountFoxComposerStage(app, runHost, host, cp, func() bool { return false })
		})
	}, 1180, 800, ui.TesterOptions{
		Now: time.Date(2026, 12, 31, 23, 15, 0, 0, time.Local),
	})
	defer tt.Close()

	pump := func(n int) {
		for range n {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	pump(6)

	comp := cp.EnsureComposer()
	if !comp.ComposerHandle.Valid() {
		t.Fatal("未挂载输入框卡片")
	}
	card := comp.ComposerHandle.Bounds()
	ctrl := welcomeFoxControllerFor(app, cp)
	if ctrl == nil {
		t.Fatal("未初始化像素狐狸控制器")
	}

	// 1. 输入框上方 44pt..132pt 区间（预览卡片底部按钮落点）及输入框两侧透明留白均须直达底层 WebView。
	for _, tc := range []struct {
		name string
		pt   ui.Point
	}{
		{"按钮区右侧(card.Y-105)", ui.Point{X: card.X + card.W - 60, Y: card.Y - 105}},
		{"按钮区左侧(card.Y-105)", ui.Point{X: card.X + 40, Y: card.Y - 105}},
		{"低位区右侧(card.Y-60)", ui.Point{X: card.X + card.W - 60, Y: card.Y - 60}},
		{"输入框左侧留白", ui.Point{X: max(float32(12), card.X-24), Y: card.Y + 24}},
		{"输入框右侧留白", ui.Point{X: min(float32(1168), card.X+card.W+24), Y: card.Y + 24}},
	} {
		if got := tt.WebViewAt(tc.pt); got != wv {
			t.Fatalf("%s 应穿透命中底层 WebView，got=%v pt=%+v card=%+v", tc.name, got, tc.pt, card)
		}
	}

	// 2. 坐姿狐狸本体区域应由紧凑热区承接并消费点击，触发狐狸反应且不穿透到 WebView。
	fx, fy, _ := ctrl.Pos()
	foxPt := ui.Point{X: float32(fx), Y: float32(fy - 24)}
	if got := tt.WebViewAt(foxPt); got != nil {
		t.Fatalf("坐姿狐狸本体点位应由狐狸热区接管（不穿透 WebView），got=%v pt=%+v", got, foxPt)
	}
	tt.ClickAt(foxPt)
	pump(2)
	if act, _ := ctrl.Action(); act == "" {
		t.Fatalf("点击坐姿狐狸未触发反应: pt=%+v", foxPt)
	}

	// 3. 可交互内联块滚入狐狸脚下触发 duck=2 避让后，紧凑热区应立即隐藏并放行底层 WebView。
	vp := app.TranscriptViewportFor(cp, sv)
	block := ui.Rect{X: card.X, Y: card.Y - 120, W: card.W, H: 120}
	untrack := vp.TrackInlineBlock(func() ui.Rect { return block })
	pump(3)
	if got := tt.WebViewAt(foxPt); got != wv {
		t.Fatalf("duck=2 避让后狐狸热区应隐藏并放行 WebView，got=%v pt=%+v card=%+v block=%+v", got, foxPt, card, block)
	}

	// 4. 移开交互块后热区恢复；随后关闭偏好中的小狐狸开关，热区须彻底隐藏不再阻挡 WebView。
	untrack()
	pump(3)
	if got := tt.WebViewAt(foxPt); got != nil {
		t.Fatalf("移开交互块后坐姿狐狸热区应恢复，got=%v", got)
	}
	app.Prefs.SetHomePixelFox(stateprefs.BoolPtr(false))
	pump(3)
	if got := tt.WebViewAt(foxPt); got != wv {
		t.Fatalf("关闭小狐狸偏好后热区必须隐藏并放行 WebView，got=%v", got)
	}
	assertComposerReactiveClean(t, tt)
}
