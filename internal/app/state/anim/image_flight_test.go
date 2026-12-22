package anim

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestImageFlightTrackOpenCloseAndFallback(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 21, 0, 0, 0, time.UTC)
	from := ImageFlightRect{Rect: ui.Rect{X: 40, Y: 80, W: 200, H: 120}, Radius: 6}
	to := ImageFlightRect{Rect: ui.Rect{X: 200, Y: 100, W: 600, H: 360}, Radius: 12}

	var tr ImageFlightTrack
	tr.StartOpen(t0, from, GalleryFlightDuration, ImageFlightFallbackEnterDuration, false)
	tr.SetTarget(to.Rect, to.Radius)

	// 首帧仍停在起点（startPending），不吃掉前半段曲线。
	cur0, a0, mov0, ok0 := tr.SampleVisual(t0)
	if !ok0 || !mov0 || a0 != 1 || math.Abs(float64(cur0.Rect.W-200)) > 0.5 || math.Abs(float64(cur0.Radius-6)) > 0.1 {
		t.Fatalf("frame 0 should anchor at from: cur=%+v alpha=%.2f mov=%v ok=%v", cur0, a0, mov0, ok0)
	}

	// 首个更晚帧定锚，再推进 90ms 后应落在起点与终点之间且完全不透明。
	tAnchor := t0.Add(16 * time.Millisecond)
	_, _, _, _ = tr.SampleVisual(tAnchor)
	curMid, aMid, movMid, okMid := tr.SampleVisual(tAnchor.Add(90 * time.Millisecond))
	if !okMid || !movMid || aMid != 1 {
		t.Fatalf("mid flight should be opaque and moving: alpha=%.2f mov=%v ok=%v", aMid, movMid, okMid)
	}
	if curMid.Rect.W <= from.Rect.W+20 || curMid.Rect.W >= to.Rect.W-20 {
		t.Fatalf("mid flight width should be intermediate: from=%.1f mid=%.1f to=%.1f", from.Rect.W, curMid.Rect.W, to.Rect.W)
	}
	if curMid.Radius <= from.Radius || curMid.Radius >= to.Radius {
		t.Fatalf("mid flight radius should interpolate: from=%.1f mid=%.1f to=%.1f", from.Radius, curMid.Radius, to.Radius)
	}

	// 半途折返关闭：从当前中段位置直接飞回缩略图，不跳回终点。
	closeAt := tAnchor.Add(90 * time.Millisecond)
	tr.StartClose(closeAt, curMid, from, GalleryFlightDuration, ImageFlightFallbackExitDuration, false)
	cStart, _, cMov0, cOk0 := tr.SampleVisual(closeAt)
	if !cOk0 || !cMov0 || math.Abs(float64(cStart.Rect.W-curMid.Rect.W)) > 0.5 {
		t.Fatalf("interrupted close must start from mid-air rect: mid=%.1f closeStart=%.1f", curMid.Rect.W, cStart.Rect.W)
	}
	cMid, cAlpha, cMovMid, _ := tr.SampleVisual(closeAt.Add(90 * time.Millisecond))
	if !cMovMid || cAlpha != 1 || cMid.Rect.W >= curMid.Rect.W || cMid.Rect.W <= from.Rect.W {
		t.Fatalf("close mid should move smoothly toward from: curMid=%.1f cMid=%.1f from=%.1f", curMid.Rect.W, cMid.Rect.W, from.Rect.W)
	}
	cEnd, _, cMovEnd, _ := tr.SampleVisual(closeAt.Add(GalleryFlightDuration))
	if cMovEnd || math.Abs(float64(cEnd.Rect.W-from.Rect.W)) > 0.5 {
		t.Fatalf("close end should land on from: got=%+v mov=%v", cEnd, cMovEnd)
	}

	// 无起点矩形时走温和缩放淡入回退。
	tr.StartOpen(t0, ImageFlightRect{}, LightboxFlightDuration, ImageFlightFallbackEnterDuration, false)
	tr.SetTarget(to.Rect, to.Radius)
	_, _, _, _ = tr.SampleVisual(t0.Add(16 * time.Millisecond))
	fbMid, fbAlpha, fbMov, fbOk := tr.SampleVisual(t0.Add(66 * time.Millisecond))
	if !fbOk || !fbMov || fbAlpha <= 0 || fbAlpha >= 1 || fbMid.Rect.W >= to.Rect.W {
		t.Fatalf("fallback open should scale and fade smoothly: cur=%+v alpha=%.2f mov=%v", fbMid, fbAlpha, fbMov)
	}

	// ReduceMotion 直接瞬切落定/归零。
	tr.StartOpen(t0, from, GalleryFlightDuration, ImageFlightFallbackEnterDuration, true)
	if tr.Phase != ImageFlightSettled {
		t.Fatalf("reduced open should settle immediately, phase=%v", tr.Phase)
	}
	tr.StartClose(t0, to, from, GalleryFlightDuration, ImageFlightFallbackExitDuration, true)
	if tr.Phase != ImageFlightIdle {
		t.Fatalf("reduced close should idle immediately, phase=%v", tr.Phase)
	}
}

func TestCoverCropAndContainImageBox(t *testing.T) {
	// 16:9 位图填入 1:1 缩略图应水平居中裁切。
	crop := CoverCropRect(1600, 900, 100, 100)
	if math.Abs(float64(crop.X-350)) > 0.5 || math.Abs(float64(crop.W-900)) > 0.5 || crop.H != 900 {
		t.Fatalf("unexpected landscape->square cover crop: %+v", crop)
	}
	// 1600×900 放入 880×560 应按宽等比缩至 880×495。
	w, h := ContainImageBox(1600, 900, 880, 560)
	if math.Abs(float64(w-880)) > 0.5 || math.Abs(float64(h-495)) > 0.5 {
		t.Fatalf("unexpected contain box: w=%.1f h=%.1f", w, h)
	}
	// 小图 640×400 放入 880×560 保持原尺寸不拉伸放大。
	w, h = ContainImageBox(640, 400, 880, 560)
	if w != 640 || h != 400 {
		t.Fatalf("small image should keep intrinsic size: w=%.1f h=%.1f", w, h)
	}
}

func TestLightboxChromeTransitionReducedMotionInstantSnap(t *testing.T) {
	// 1. 静态规格契约：reduced=true 不得返回零时长（会被 MyGo 退化为 500ms Smooth 弹簧），必须以负时长关闭过渡。
	sp := LightboxChromeTransition(true)
	if sp.Transition.Animation.Duration >= 0 || sp.Transition.ExitDuration >= 0 {
		t.Fatalf("LightboxChromeTransition(true) 必须使用负时长禁用过渡，避免退化为 500ms Smooth 弹簧，got=%+v", sp.Transition)
	}

	// 2. 真实渲染入口：初始灯箱打开（reduced=false），随后热切换 reduced=true，下一次透明度变化/退场动作必须首帧瞬切到位。
	reducedSig := ui.NewSignal(false)
	showBarSig := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0))).Children(func() {
			ui.Show(showBarSig.Get, func() {
				ui.Box().Key("lb-bar").Style(
					s.Width(120), s.Height(40), s.Background(s.RGB(240, 40, 40)),
					s.Dynamic(func() s.Attr {
						return theme.MotionAttr(LightboxChromeTransition(reducedSig.Get()))
					}),
				)
			})
		})
	}, 200, 100)
	defer tt.Close()
	tt.Frame()
	tt.Advance(320 * time.Millisecond)
	tt.Frame()

	countRed := func() int {
		img := tt.Image()
		b := img.Bounds()
		n := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				px := img.RGBAAt(x, y)
				if int(px.R) > 100 && int(px.R) > int(px.G)+40 {
					n++
				}
			}
		}
		return n
	}
	if before := countRed(); before < 1000 {
		t.Fatalf("初始灯箱工具条应完整可见，redPixels=%d", before)
	}

	// 已打开状态下切换减弱动效，下一动作隐藏工具条：首帧必须立刻完全消失，无残影。
	reducedSig.Set(true)
	tt.Frame()
	showBarSig.Set(false)
	tt.Frame()
	if left := countRed(); left != 0 {
		t.Fatalf("已打开灯箱切换减弱动效后隐藏工具条应首帧瞬切消失，leftRedPixels=%d（存在退场拖尾/500ms 默认弹簧）", left)
	}
}

func TestWindowLightboxOwnershipIsolationAndReopen(t *testing.T) {
	showSubtreeA := ui.NewSignal(true)
	var ctxA, ctxB *ui.Context

	ttA := ui.NewTester(func() {
		ctxA = ui.Current()
		BindWindowLightboxOwnership(ctxA)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(showSubtreeA.Get, func() {
				ui.Text(func() string {
					if LightboxOwnsSource(ctxA, "media/a.png") {
						return "A-OWNED"
					}
					return "A-FREE"
				})
			})
		})
	}, 240, 120)
	ttA.Frame()

	ttB := ui.NewTester(func() {
		ctxB = ui.Current()
		BindWindowLightboxOwnership(ctxB)
		ui.Text(func() string {
			if LightboxOwnsSource(ctxB, "media/b.png") {
				return "B-OWNED"
			}
			return "B-FREE"
		})
	}, 240, 120)
	defer ttB.Close()
	ttB.Frame()

	rawA1, okA1 := lightboxOwnedByCtx.Load(ctxA)
	rawB1, okB1 := lightboxOwnedByCtx.Load(ctxB)
	if !okA1 || !okB1 {
		t.Fatalf("两窗根挂载后均应登记 lightboxOwnedByCtx：okA=%v okB=%v", okA1, okB1)
	}
	sigA := rawA1.(*ui.Signal[string])
	sigB := rawB1.(*ui.Signal[string])
	if sigA == sigB {
		t.Fatal("两窗 A/B 必须持有独立的灯箱归属信号")
	}

	SetLightboxOwnedSource(ctxA, "media/a.png")
	SetLightboxOwnedSource(ctxB, "media/b.png")
	ttA.Frame()
	ttB.Frame()
	if !ttA.HasText("A-OWNED") || !ttB.HasText("B-OWNED") {
		t.Fatalf("两窗应各自响应式感知自身灯箱来源：A=%q B=%q", ttA.Texts(), ttB.Texts())
	}

	// 1. 窗 A 收起再展开读取子树：窗口级归属信号仍在，归属值不丢失。
	showSubtreeA.Set(false)
	ttA.Frame()
	if rawAfterHide, ok := lightboxOwnedByCtx.Load(ctxA); !ok || rawAfterHide.(*ui.Signal[string]) != sigA {
		t.Fatalf("收起 A 子树不得释放窗口级灯箱归属条目：ok=%v", ok)
	}
	if sigA.Peek() != "media/a.png" {
		t.Fatalf("收起 A 子树后 A 灯箱归属状态应保留，got=%q", sigA.Peek())
	}
	showSubtreeA.Set(true)
	ttA.Frame()
	if !ttA.HasText("A-OWNED") {
		t.Fatalf("重展开 A 子树后应继续看到 A-OWNED：texts=%q", ttA.Texts())
	}

	// 2. 关闭窗 A：仅释放 A，窗 B 归属不受影响且可继续切换。
	ttA.Close()
	if _, stillA := lightboxOwnedByCtx.Load(ctxA); stillA {
		t.Fatal("关闭窗 A 后应立即释放 A 的 lightboxOwnedByCtx 条目")
	}
	if rawB, ok := lightboxOwnedByCtx.Load(ctxB); !ok || rawB.(*ui.Signal[string]) != sigB {
		t.Fatalf("关闭窗 A 不得影响窗 B 的灯箱归属条目：ok=%v", ok)
	}
	SetLightboxOwnedSource(ctxB, "")
	ttB.Frame()
	if !ttB.HasText("B-FREE") {
		t.Fatalf("关闭窗 A 后窗 B 应继续正常响应灯箱来源变更：texts=%q", ttB.Texts())
	}

	// 3. 重开新窗 A2：获得全新初始为空的灯箱归属信号，关闭后释放。
	var ctxA2 *ui.Context
	ttA2 := ui.NewTester(func() {
		ctxA2 = ui.Current()
		BindWindowLightboxOwnership(ctxA2)
		ui.Text(func() string {
			if LightboxOwnsSource(ctxA2, "media/a.png") {
				return "A2-OWNED"
			}
			return "A2-FREE"
		})
	}, 240, 120)
	ttA2.Frame()
	rawA2, okA2 := lightboxOwnedByCtx.Load(ctxA2)
	if !okA2 || rawA2.(*ui.Signal[string]) == sigA || rawA2.(*ui.Signal[string]).Peek() != "" || !ttA2.HasText("A2-FREE") {
		t.Fatalf("重开新窗 A2 应获得独立新状态：ok=%v texts=%q", okA2, ttA2.Texts())
	}
	ttA2.Close()
	if _, stillA2 := lightboxOwnedByCtx.Load(ctxA2); stillA2 {
		t.Fatal("关闭新窗 A2 后应释放其 lightboxOwnedByCtx 条目")
	}
}
