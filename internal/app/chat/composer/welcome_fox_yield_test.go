// welcome_fox_yield_test.go 验证窄屏/侧栏/分屏恢复、英文问候语宽距、普通动效逐帧淡入淡出及巡逻/扑蝶全程零重叠。
package composer

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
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
		h.app.Signals.Notify(kit.DomainLayout, kit.DomainChat, kit.DomainComposer)
		h.pumpFrames(16, 16*time.Millisecond)

		if cnt := h.foxOrangeCountNearCard(); cnt != 0 || welcomeFoxAlphaFor(h.app, h.cp) > 0.01 {
			t.Fatalf("1180 宽含侧栏分屏时左格偏窄应隐藏狐狸: orange=%d alpha=%.4f card=%+v greet=%+v", cnt, welcomeFoxAlphaFor(h.app, h.cp), h.cardRect(), h.greetingRect())
		}

		// 关闭分屏变回单格，不按任何键 → 狐狸自动恢复。
		h.app.Composer.Panes.ClosePane(sec.ID)
		h.splitSig.Set(false)
		h.secondaryCP = nil
		h.app.Signals.Notify(kit.DomainLayout, kit.DomainChat, kit.DomainComposer)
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
	h.app.AgentRuntime.Approvals = []*state.PendingApproval{
		{
			Req: agent.ApprovalRequest{
				ID:        "ap-normal-1",
				SessionID: "s-welcome-approve-normal",
				ToolName:  "bash",
				Title:     "需要批准执行命令",
			},
		},
	}
	h.app.Signals.Notify(kit.DomainChat, kit.DomainComposer, kit.DomainOverlays)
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
	h.app.AgentRuntime.Approvals = nil
	h.app.Signals.Notify(kit.DomainChat, kit.DomainComposer, kit.DomainOverlays)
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

// 审核项 3B：在 1x 与 2x 缩放、720/1180/1600 三种宽度下直接播放 patrol 和 pounce，逐帧断言实际格宽 PixelBounds 与问候语不相交且问候语内橙色像素为 0。
func TestWelcomeFoxPatrolAndPounceNoGreetingOverlap(t *testing.T) {
	scales := []float32{1, 2}
	widths := []float32{720, 1180, 1600}
	actions := []struct {
		name   string
		frames int
	}{
		{"patrol", 240},
		{"pounce", 250},
	}
	for _, sc := range scales {
		for _, w := range widths {
			for _, tc := range actions {
				h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
					width:  w,
					height: 800,
					scale:  sc,
				})
				ctrl := h.foxCtrl()
				if ctrl == nil {
					t.Fatalf("scale=%.0f width=%.0f act=%s: 未初始化狐狸控制器", sc, w, tc.name)
				}
				greet := h.greetingRect()
				if greet.W <= 0 || greet.H <= 0 {
					t.Fatalf("scale=%.0f width=%.0f act=%s: 问候语矩形无效: %+v", sc, w, tc.name, greet)
				}
				if !ctrl.Play(tc.name) {
					t.Fatalf("scale=%.0f width=%.0f act=%s: Play 返回 false", sc, w, tc.name)
				}
				// 触发活跃帧循环以 16ms 真实步进（与界面播放路径一致）。
				minFoxX := 1e9
				for f := 0; f < tc.frames; f++ {
					h.tt.Advance(16 * time.Millisecond)
					h.tt.Frame()
					if minX, minY, maxX, maxY, ok := ctrl.PixelBounds(); ok {
						if minX < minFoxX {
							minFoxX = minX
						}
						foxRect := ui.Rect{
							X: float32(minX),
							Y: float32(minY),
							W: float32(maxX - minX),
							H: float32(maxY - minY),
						}
						if rectsOverlap(foxRect, greet) {
							t.Fatalf("scale=%.0f width=%.0f act=%s frame=%d: 狐狸包围盒与问候语重叠: fox=%+v greet=%+v", sc, w, tc.name, f, foxRect, greet)
						}
					}
					if f%4 == 0 && !raceDetectorEnabled {
						if _, orange := findFoxOrangeBounds(h.tt.Image(), greet, sc); orange > 0 {
							t.Fatalf("scale=%.0f width=%.0f act=%s frame=%d: 问候语区域内出现狐狸橙色像素: orange=%d greet=%+v", sc, w, tc.name, f, orange, greet)
						}
					}
				}
				t.Logf("scale=%.0f width=%.0f act=%s ok: minFoxX=%.1f greetRight=%.1f gap=%.1f",
					sc, w, tc.name, minFoxX, greet.X+greet.W, minFoxX-float64(greet.X+greet.W))
			}
		}
	}
}
