// welcome_fox_clearance_test.go 验证 2x 缩放下英文长问候语、中文窄侧栏与分屏场景中动作与道具全程不侵入问候语，
// 以及英文 60 秒静置动作丰富度和动作途中缩窄窗口的即时打断回座。
package composer

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/mascot/pixelfox"
)

func cropRectRGBA(img *image.RGBA, r ui.Rect, scale float32) *image.RGBA {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(r.X*scale))))
	y0 := max(b.Min.Y, int(math.Floor(float64(r.Y*scale))))
	x1 := min(b.Max.X, int(math.Ceil(float64((r.X+r.W)*scale))))
	y1 := min(b.Max.Y, int(math.Ceil(float64((r.Y+r.H)*scale))))
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			out.SetRGBA(x-x0, y-y0, img.RGBAAt(x, y))
		}
	}
	return out
}

func countDiffPixelsInRect(img *image.RGBA, r ui.Rect, scale float32, baseline *image.RGBA) (int, int) {
	if img == nil || baseline == nil {
		return 0, 0
	}
	cur := cropRectRGBA(img, r, scale)
	if cur == nil || cur.Bounds() != baseline.Bounds() {
		return -1, 0
	}
	diffCnt := 0
	maxChDiff := 0
	b := cur.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := cur.RGBAAt(x, y)
			c := baseline.RGBAAt(x, y)
			d := maxRGBADiff(a, c)
			if d > 2 {
				diffCnt++
				if d > maxChDiff {
					maxChDiff = d
				}
			}
		}
	}
	return diffCnt, maxChDiff
}

// greetingGuard 逐帧比对问候语矩形与没有狐狸时的基准图。
type greetingGuard struct {
	h       *welcomeFoxHarness
	ctrl    *pixelfox.Controller
	greet   ui.Rect
	scale   float32
	base    *image.RGBA
	lastSig uint64
	settled bool
}

// diff 返回当前帧问候语内的差异像素数与最大通道差。狐狸画面连续两帧没变就不重复拍图；
// 竞态检测构建只为查数据竞争，整窗拍图会慢几十倍，像素比对留给常规构建。
func (g *greetingGuard) diff() (int, int) {
	if raceDetectorEnabled {
		return 0, 0
	}
	sig := g.ctrl.VisualSignature()
	same := sig == g.lastSig
	if same && g.settled {
		return 0, 0
	}
	g.lastSig, g.settled = sig, same
	return countDiffPixelsInRect(g.h.tt.Image(), g.greet, g.scale, g.base)
}

func maxRGBADiff(a, b color.RGBA) int {
	d := absIntDiff(int(a.R), int(b.R))
	if v := absIntDiff(int(a.G), int(b.G)); v > d {
		d = v
	}
	if v := absIntDiff(int(a.B), int(b.B)); v > d {
		d = v
	}
	if v := absIntDiff(int(a.A), int(b.A)); v > d {
		d = v
	}
	return d
}

func absIntDiff(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

// captureGreetingBaseline 临时切走活动窗格隐藏狐狸一帧，采下问候语矩形内纯粹的文字与背景基准像素。
func (h *welcomeFoxHarness) captureGreetingBaseline(scale float32) (*image.RGBA, ui.Rect) {
	greet := h.greetingRect()
	prevRed := h.reducedSig.Peek()
	h.reducedSig.Set(true)
	prevActive := h.app.Composer.Panes.ActiveID
	h.app.Composer.Panes.ActiveID = "baseline-inactive-sentinel"
	h.app.Signals.Notify(kit.DomainLayout, kit.DomainChat, kit.DomainComposer)
	h.pumpFrames(4, 16*time.Millisecond)

	base := cropRectRGBA(h.tt.Image(), greet, scale)

	h.app.Composer.Panes.ActiveID = prevActive
	h.app.Signals.Notify(kit.DomainLayout, kit.DomainChat, kit.DomainComposer)
	h.pumpFrames(4, 16*time.Millisecond)
	h.reducedSig.Set(prevRed)
	h.pumpFrames(4, 16*time.Millisecond)
	return base, greet
}

// TestWelcomeFoxRetinaClearanceAcrossScenarios 在 2 倍缩放下验证三组紧间距场景：
// 1) 英文 Kittors、窗口 1180；
// 2) 中文、窗口 860 且侧栏展开；
// 3) 分屏且单格输入框宽约 540pt；
// 逐个触发闲时动作池、点击池与消息反应，按 16ms 逐帧量：问候语矩形内狐狸与所有道具像素为 0，
// 且按实际格宽算的 PixelBounds 与问候语全程不相交。
func TestWelcomeFoxRetinaClearanceAcrossScenarios(t *testing.T) {
	const scale float32 = 2.0

	type scenario struct {
		name  string
		setup func(t *testing.T) *welcomeFoxHarness
	}
	scenarios := []scenario{
		{
			name: "en_kittors_1180_2x",
			setup: func(t *testing.T) *welcomeFoxHarness {
				return newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
					width:  1180,
					height: 800,
					scale:  scale,
					locale: "en",
				})
			},
		},
		{
			name: "zh_860_sidebar_2x",
			setup: func(t *testing.T) *welcomeFoxHarness {
				return newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
					width:           860,
					height:          800,
					scale:           scale,
					locale:          "zh-CN",
					initialSidebarW: kit.SidebarDefaultWidth,
				})
			},
		},
		{
			name: "zh_split_540_2x",
			setup: func(t *testing.T) *welcomeFoxHarness {
				// 窗口 1440 + 侧栏 240，分屏后单格内输入框净宽恰好 540pt。
				h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
					width:           1440,
					height:          800,
					scale:           scale,
					locale:          "zh-CN",
					initialSidebarW: kit.SidebarDefaultWidth,
				})
				sec, ok := h.app.Composer.Panes.OpenSecondary("")
				if !ok || sec == nil {
					t.Fatal("打开右侧分屏失败")
				}
				h.secondaryCP = sec
				h.app.Composer.Panes.SetActive(h.cp.ID)
				h.splitSig.Set(true)
				h.app.Signals.Notify(kit.DomainLayout, kit.DomainChat, kit.DomainComposer)
				h.pumpFrames(16, 16*time.Millisecond)
				return h
			},
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			h := sc.setup(t)
			card := h.cardRect()
			greet := h.greetingRect()
			ctrl := h.foxCtrl()
			if ctrl == nil {
				t.Fatal("未初始化狐狸控制器")
			}
			if greet.W <= 0 || greet.H <= 0 {
				t.Fatalf("问候语矩形无效: %+v", greet)
			}
			if lay := ctrl.Layout(); math.Abs(lay.Scale-float64(scale)) > 0.01 || lay.LeftClearance <= 0 {
				t.Fatalf("场景 %s 布局未同步真实缩放或左侧空隙: layout=%+v", sc.name, lay)
			}
			// 确认狐狸处于可见状态（保留 40pt 坐姿间距，三组均看得到狐狸）。
			searchRegion := ui.Rect{X: card.X, Y: max(float32(0), card.Y-140), W: card.W + 40, H: 148}
			_, orangeCnt := findFoxOrangeBounds(h.tt.Image(), searchRegion, scale)
			if orangeCnt < 200 {
				t.Fatalf("场景 %s 下狐狸未正常显示: orange=%d card=%+v greet=%+v", sc.name, orangeCnt, card, greet)
			}
			if sc.name == "en_kittors_1180_2x" {
				savePNGIfEnabled(t, "home-en-2x.png", h.tt.Image())
			}

			baseGreet, greet := h.captureGreetingBaseline(scale)
			if baseGreet == nil {
				t.Fatal("未能采样问候语基准图")
			}

			guard := &greetingGuard{h: h, ctrl: ctrl, greet: greet, scale: scale, base: baseGreet}
			// 动作结束后再看 45 帧收势即停；之后的闲时动作由上面的动作池与静置 60 秒测试覆盖。
			assertCurrentFramesClean := func(tag string) {
				for f, idle := 0, 0; f < 500 && idle < 45; f++ {
					h.tt.Advance(16 * time.Millisecond)
					h.tt.Frame()

					if minX, minY, maxX, maxY, hasBox := ctrl.PixelBounds(); hasBox {
						foxRect := ui.Rect{
							X: float32(minX),
							Y: float32(minY),
							W: float32(maxX - minX),
							H: float32(maxY - minY),
						}
						if rectsOverlap(foxRect, greet) {
							t.Fatalf("scenario=%s %s frame=%d: 实际格宽 PixelBounds 与问候语重叠: fox=%+v greet=%+v",
								sc.name, tag, f, foxRect, greet)
						}
					}

					diffCnt, maxCh := guard.diff()
					if diffCnt != 0 {
						t.Fatalf("scenario=%s %s frame=%d: 问候语矩形内出现狐狸或道具像素: diffPixels=%d maxChDiff=%d greet=%+v",
							sc.name, tag, f, diffCnt, maxCh, greet)
					}

					curAct, _ := ctrl.Action()
					if curAct != "" || len(ctrl.Particles()) > 0 || ctrl.Butterfly().Active {
						idle = 0
						continue
					}
					idle++
					if !ctrl.NeedsContinuousFrame() {
						break
					}
				}
			}

			// 1. 逐个触发闲时池 + 点击池 + 全部注册动作。
			poolSet := make([]string, 0, len(pixelfox.ActionNames()))
			seenPool := map[string]bool{}
			for _, list := range [][]string{pixelfox.IdlePoolNames(), pixelfox.ClickPoolNames(), pixelfox.ActionNames()} {
				for _, n := range list {
					if !seenPool[n] {
						seenPool[n] = true
						poolSet = append(poolSet, n)
					}
				}
			}
			played, filtered := 0, 0
			for _, actName := range poolSet {
				if !ctrl.Play(actName) {
					filtered++
					continue
				}
				played++
				assertCurrentFramesClean("act=" + actName)
			}

			// 2. 连续真实点击 6 次（走 ClickAt 与连点 5 次分支），验证全程不触发越界动作且零像素侵入。
			fx, fy, _ := ctrl.Pos()
			clickReactions := map[string]int{}
			for clickIdx := 1; clickIdx <= 6; clickIdx++ {
				if !ctrl.ClickAt(fx, fy-36) {
					t.Fatalf("scenario=%s 第 %d 次点击未命中", sc.name, clickIdx)
				}
				act, _ := ctrl.Action()
				if act == "" || !ctrl.ActionFitsClearance(act) {
					t.Fatalf("scenario=%s 第 %d 次点击触发越界动作 %q", sc.name, clickIdx, act)
				}
				clickReactions[act]++
				for range 6 {
					h.tt.Advance(16 * time.Millisecond)
					h.tt.Frame()
					if diffCnt, maxCh := guard.diff(); diffCnt != 0 {
						t.Fatalf("scenario=%s click=%d(%s): 问候语出现像素侵入 diff=%d maxCh=%d",
							sc.name, clickIdx, act, diffCnt, maxCh)
					}
				}
			}
			if len(clickReactions) < 2 {
				t.Fatalf("scenario=%s 连点反应少于 2 种: %v", sc.name, clickReactions)
			}
			assertCurrentFramesClean("after-clicks")

			// 3. 验证全部消息分类发送反应（含 greet/praise/flip/question/code/long/error）均自动过滤且零侵入。
			for _, sampleMsg := range []string{"hello", "太棒了谢谢", "panic error", "写个 func a(){}", "为什么？", "普通消息"} {
				act := ctrl.SendMessage(sampleMsg)
				if act == "" || !ctrl.ActionFitsClearance(act) {
					t.Fatalf("scenario=%s SendMessage(%q) 返回越界动作 %q", sc.name, sampleMsg, act)
				}
				assertCurrentFramesClean("msg=" + act)
			}

			t.Logf("scenario=%s ok: card.W=%.0f greet.W=%.1f gap=%.1fpt clearance=%.1fpt effCell=%.2f played=%d filtered=%d clicks=%v",
				sc.name, card.W, greet.W, ctrl.Layout().SeatX()-float64(greet.X+greet.W),
				ctrl.Layout().LeftClearance, ctrl.Layout().EffectiveCellSize(), played, filtered, clickReactions)
		})
	}
}

// TestWelcomeFoxEnglishRetinaIdle60s 验证英文界面 2 倍缩放（1180 宽，Kittors）静置 60 秒：
// 至少出现 5 种不同闲时小动作且不连续重复，且全程问候语内像素为 0、PixelBounds 不相交。
func TestWelcomeFoxEnglishRetinaIdle60s(t *testing.T) {
	const scale float32 = 2.0
	h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
		width:  1180,
		height: 800,
		scale:  scale,
		locale: "en",
	})
	ctrl := h.foxCtrl()
	baseGreet, greet := h.captureGreetingBaseline(scale)

	guard := &greetingGuard{h: h, ctrl: ctrl, greet: greet, scale: scale, base: baseGreet}

	// 鼠标移至远离狐狸处进入纯静置态。
	h.tt.MoveTo(ui.Point{X: 60, Y: 60})
	h.pumpFrames(4, 16*time.Millisecond)

	startNow := h.tt.Now()
	const totalDur = 60 * time.Second
	const step = 16 * time.Millisecond

	unique := map[string]int{}
	var order []string
	prevAct := ""
	checkedFrames := 0

	for h.tt.Now().Sub(startNow) < totalDur {
		h.tt.Advance(step)
		if h.tt.FrameRequested() {
			h.tt.Frame()
		}
		act, _ := ctrl.Action()
		if act != "" && act != prevAct {
			if len(order) > 0 && order[len(order)-1] == act {
				t.Fatalf("英文 2x 静置出现连续重复小动作: %q (order=%v)", act, order)
			}
			unique[act]++
			order = append(order, act)
		}
		prevAct = act

		if minX, minY, maxX, maxY, ok := ctrl.PixelBounds(); ok {
			foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(maxX - minX), H: float32(maxY - minY)}
			if rectsOverlap(foxRect, greet) {
				t.Fatalf("英文 2x 静置动作 %q 期间 PixelBounds 与问候语重叠: fox=%+v greet=%+v", act, foxRect, greet)
			}
		}
		if checkedFrames%4 == 0 {
			if diffCnt, maxCh := guard.diff(); diffCnt != 0 {
				t.Fatalf("英文 2x 静置动作 %q 期间问候语出现像素侵入: diff=%d maxCh=%d", act, diffCnt, maxCh)
			}
		}
		checkedFrames++
	}

	if len(unique) < 5 {
		t.Fatalf("英文 2x 静置 60 秒不同小动作不足 5 种: got=%d (%v) order=%v", len(unique), unique, order)
	}
	t.Logf("en 2x 60s idle ok: unique=%d actions=%v order=%v", len(unique), unique, order)
}

// TestWelcomeFoxMidActionNarrowInterruptsToSit 验证动作播放途中窗口变窄、空隙不足时立即打断并平滑回到坐姿，不压问候语。
func TestWelcomeFoxMidActionNarrowInterruptsToSit(t *testing.T) {
	const scale float32 = 2.0
	for _, actName := range []string{"chase", "patrol"} {
		t.Run(actName, func(t *testing.T) {
			h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
				width:           1400,
				height:          800,
				scale:           scale,
				locale:          "zh-CN",
				initialSidebarW: 0,
			})
			ctrl := h.foxCtrl()
			if !ctrl.Play(actName) {
				t.Fatalf("宽屏 1400 下应能播放 %s", actName)
			}
			// 推进至动作中段（chase 翻身甩尾 / patrol 奔跑偏离座位），核对真实经过的动作时间。
			reachedMid := false
			for f := 0; f < 40; f++ {
				h.tt.Advance(16 * time.Millisecond)
				h.tt.Frame()
				if act, el := ctrl.Action(); act == actName && el >= 0.85 {
					reachedMid = true
					break
				}
			}
			if !reachedMid {
				act, el := ctrl.Action()
				t.Fatalf("未能到达 %s 中段: act=%q el=%.3f", actName, act, el)
			}

			// 突然展开侧栏并把窗口缩窄到 720（中文问候语下空隙缩至约 32pt，放得下 21pt 坐姿但放不下 42pt 的 chase/patrol）。
			h.sidebarSig.Set(kit.SidebarDefaultWidth)
			h.tt.Resize(720, 800)
			h.pumpFrames(2, 16*time.Millisecond)

			if act, _ := ctrl.Action(); act == actName {
				t.Fatalf("窗口变窄至 720+侧栏后，超空隙的 %s 动作未被立即打断 (clearance=%.1fpt)", actName, ctrl.Layout().LeftClearance)
			}
			baseGreet, greet := h.captureGreetingBaseline(scale)
			guard := &greetingGuard{h: h, ctrl: ctrl, greet: greet, scale: scale, base: baseGreet}
			for f := 0; f < 30; f++ {
				h.tt.Advance(16 * time.Millisecond)
				h.tt.Frame()
				if minX, minY, maxX, maxY, ok := ctrl.PixelBounds(); ok {
					foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(maxX - minX), H: float32(maxY - minY)}
					if rectsOverlap(foxRect, greet) {
						t.Fatalf("中途变窄打断 %s 后第 %d 帧 PixelBounds 与问候语重叠: fox=%+v greet=%+v", actName, f, foxRect, greet)
					}
				}
				if diffCnt, maxCh := guard.diff(); diffCnt != 0 {
					t.Fatalf("中途变窄打断 %s 后第 %d 帧问候语出现像素侵入: diff=%d maxCh=%d", actName, f, diffCnt, maxCh)
				}
			}
			// 确认最终稳稳回到座位。
			fx, _, _ := ctrl.Pos()
			if math.Abs(fx-ctrl.Layout().SeatX()) > 1.0 {
				t.Fatalf("打断 %s 后未平滑回到座位: fx=%.1f seatX=%.1f", actName, fx, ctrl.Layout().SeatX())
			}
			t.Logf("mid-action narrow interrupt (%s) ok: card=%+v greet=%+v clearance=%.1fpt",
				actName, h.cardRect(), greet, ctrl.Layout().LeftClearance)
		})
	}
}
