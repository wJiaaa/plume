//go:build visual

// welcome_fox_visual_test.go 承载首页与对话页小狐狸装饰动画的高成本逐帧像素扫图测试（默认单测跳过，按需执行 make test-visual）。
package composer

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/ui/atoms/mascot/pixelfox"
)

func saveCut9Shot(t *testing.T, name string, img image.Image) {
	t.Helper()
	if os.Getenv("PLUME_UPDATE_CUT9_SHOTS") != "1" {
		return
	}
	dir := filepath.Join("..", "..", "..", "..", "notes", "agy", "shots", "px-5-cut9")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败: %v", err)
	}
	dst := filepath.Join(dir, name)
	f, err := os.Create(dst)
	if err != nil {
		t.Fatalf("创建截图失败 %s: %v", dst, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("写入 PNG 失败 %s: %v", dst, err)
	}
	t.Logf("saved shot: %s", dst)
}

func drawTinyLabel(img *image.RGBA, x, y int, text string, col color.RGBA) {
	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(col),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(text)
}

// sendFromHome 在首页发出 text 并切到对话页，返回承载演出的运行态。
func (h *welcomeFoxHarness) sendFromHome(t *testing.T, text string, attachImg bool) *welcomeFoxRuntime {
	t.Helper()
	submitted := 0
	h.host.SubmitComposer = func(_ string, _ bool, setText func(string)) {
		submitted++
		comp := h.cp.EnsureComposer()
		comp.Attachments = nil
		comp.Input = ""
		if setText != nil {
			setText("")
		}
		h.modeSig.Set(2)
	}
	comp := h.cp.EnsureComposer()
	comp.Input = text
	if attachImg {
		comp.Attachments = []pane.PendingAttachment{{Id: "img-1", Name: "shot.png", IsImage: true}}
	}
	h.syncSignals()
	h.tt.Frame()

	v := newView(h.app, h.host)
	v.submitComposerForPane(v.composerBinding(h.cp), nil, false)
	if submitted != 1 {
		t.Fatalf("应立即调用 SubmitComposer，got=%d", submitted)
	}
	rt := welcomeFoxRuntimeFor(h.app, h.cp)
	if rt == nil || !rt.ctrl.SendShowActive() {
		t.Fatal("发送后狐狸应立刻开始演出")
	}
	return rt
}

// step 推进一帧（Tester.Frame 自带一个刷新周期的时间）。
func (h *welcomeFoxHarness) step() { h.tt.Frame() }

// maxShowFrames 是下落、最长反应再走回座位所需的帧数，超过即视为卡住。
const maxShowFrames = 7*60 + 10

// waitSeated 推进到狐狸演完并坐回座位。
func (h *welcomeFoxHarness) waitSeated(t *testing.T, rt *welcomeFoxRuntime) {
	t.Helper()
	for i := 0; rt.ctrl.SendShowActive(); i++ {
		if i > maxShowFrames {
			act, at := rt.ctrl.Action()
			t.Fatalf("没有按时坐回去，停在 %q %.2fs", act, at)
		}
		h.step()
	}
}

// requireSeated 核对狐狸稳稳坐在对话页的输入框上，并且之后一直都在。
func (h *welcomeFoxHarness) requireSeated(t *testing.T) {
	t.Helper()
	for i := range 240 {
		h.step()
		box, n := h.orange()
		card := h.cardRect()
		if n < 60 {
			t.Fatalf("第 %d 帧狐狸不见了", i)
		}
		if float64(box.Max.Y) < float64(card.Y)-24 || float64(box.Min.Y) < float64(card.Y)-90 {
			t.Fatalf("第 %d 帧狐狸离开了座位: %v 输入框顶 %.1f", i, box, card.Y)
		}
	}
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
				h.syncSignals()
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
		if diffCnt, maxCh := guard.diff(); diffCnt != 0 {
			t.Fatalf("英文 2x 静置动作 %q 期间问候语出现像素侵入: diff=%d maxCh=%d", act, diffCnt, maxCh)
		}
	}

	if len(unique) < 5 {
		t.Fatalf("英文 2x 静置 60 秒不同小动作不足 5 种: got=%d (%v) order=%v", len(unique), unique, order)
	}
	t.Logf("en 2x 60s idle ok: unique=%d actions=%v order=%v", len(unique), unique, order)
}

// TestWelcomeFoxAllActionsInBoundsNoOverlapOrSink 验证 2 倍屏 1240x760 下逐一播放全部动作，
// 确认无出画、无压问候语、无陷进输入框。
func TestWelcomeFoxAllActionsInBoundsNoOverlapOrSink(t *testing.T) {
	const (
		winW  float32 = 1240
		winH  float32 = 760
		scale float32 = 2.0
	)
	h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
		width:  winW,
		height: winH,
		scale:  scale,
		locale: "zh-CN",
	})
	ctrl := h.foxCtrl()
	baseGreet, greet := h.captureGreetingBaseline(scale)
	card := h.cardRect()
	// 先点击窗口左上空白区取消输入框焦点，排除光标周期闪烁对像素对比的干扰。
	h.tt.ClickAt(ui.Point{X: 16, Y: 16})
	h.pumpFrames(2, 16*time.Millisecond)
	// 采样输入框内部基准图（上沿往下 2pt 至底边），确保任何动作（含 shy/error 下躲）都不陷进输入框内部。
	cardInterior := ui.Rect{
		X: float32(math.Ceil(float64(card.X))) + 2,
		Y: float32(math.Ceil(float64(card.Y))) + 2,
		W: float32(math.Floor(float64(card.W))) - 4,
		H: float32(math.Floor(float64(card.H))) - 4,
	}
	baseCardInterior := cropRectRGBA(h.tt.Image(), cardInterior, scale)

	names := pixelfox.ActionNames()
	if len(names) < 20 {
		t.Fatalf("动作表数量异常: %d", len(names))
	}
	rt := welcomeFoxRuntimeFor(h.app, h.cp)
	checkedTotal := 0
	for _, actName := range names {
		ctrl.ResetToRestSeat()
		h.pumpFrames(1, 16*time.Millisecond)
		if !ctrl.Play(actName) {
			t.Fatalf("1240x760 下动作 %q 无法播放 (clearance=%.1fpt)", actName, ctrl.Layout().LeftClearance)
		}
		if rt != nil && rt.onSent != nil {
			rt.onSent()
		}
		h.tt.Frame()
		effCell := pixelfox.EffectiveCellSize(ctrl.Layout().CellSize, float64(scale))
		for f := 0; f < 260; f++ {
			h.tt.Advance(16 * time.Millisecond)
			h.tt.Frame()
			checkedTotal++

			if minX, minY, maxX, maxY, ok := ctrl.PixelBounds(); ok {
				if minX < 0 || minY < 0 || maxX > float64(winW) {
					t.Fatalf("动作 %q 第 %d 帧出画: bounds=(%.1f,%.1f)-(%.1f,%.1f) win=%.0fx%.0f",
						actName, f, minX, minY, maxX, maxY, winW, winH)
				}
				// bow 趴下打大哈欠时下巴外描边最多贴到输入框上沿 1 格（1.5pt），不得进一步下沉。
				if maxY > float64(card.Y)+effCell+1.0 {
					t.Fatalf("动作 %q 第 %d 帧底边陷进输入框: maxY=%.2f cardY=%.2f", actName, f, maxY, card.Y)
				}
				foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(maxX - minX), H: float32(maxY - minY)}
				if rectsOverlap(foxRect, greet) {
					t.Fatalf("动作 %q 第 %d 帧 PixelBounds 压到问候语: fox=%+v greet=%+v", actName, f, foxRect, greet)
				}
			}
			if f%pixelSampleEvery == 0 && !raceDetectorEnabled {
				img := h.tt.Image()
				if diffCnt, maxCh := countDiffPixelsInRect(img, greet, scale, baseGreet); diffCnt != 0 {
					t.Fatalf("动作 %q 第 %d 帧侵入问候语像素: diff=%d maxCh=%d", actName, f, diffCnt, maxCh)
				}
				if diffCnt, maxCh := countDiffPixelsInRect(img, cardInterior, scale, baseCardInterior); diffCnt != 0 {
					t.Fatalf("动作 %q 第 %d 帧像素陷进输入框内部: diff=%d maxCh=%d", actName, f, diffCnt, maxCh)
				}
			}
			curAct, _ := ctrl.Action()
			if curAct == "" && !ctrl.NeedsContinuousFrame() {
				break
			}
		}
	}
	t.Logf("all %d actions verified across %d frames at 1240x760@2x: 0 out-of-bounds, 0 greeting overlap, 0 composer sink",
		len(names), checkedTotal)
}

// TestWelcomeFoxSendReactionsEightByFourStrip 在 2 倍屏首页依次触发八种发送反应，
// 每种拍 4 个关键时刻拼图，并断言每类标志性小道具出现且不被裁切。
func TestWelcomeFoxSendReactionsEightByFourStrip(t *testing.T) {
	const (
		winW  float32 = 1240
		winH  float32 = 760
		scale float32 = 2.0
	)
	type reactionSpec struct {
		cat           pixelfox.SendCategory
		label         string
		input         pixelfox.SendInput
		wantAction    string
		sampleTimes   [4]float64
		requiredGlyph string
	}
	specs := []reactionSpec{
		{
			cat:           pixelfox.SendKindPraise,
			label:         "1.praise",
			input:         pixelfox.SendInput{Text: "太棒了谢谢你"},
			wantAction:    "praise",
			sampleTimes:   [4]float64{0.25, 0.72, 1.52, 2.45},
			requiredGlyph: "heart",
		},
		{
			cat:           pixelfox.SendKindError,
			label:         "2.error",
			input:         pixelfox.SendInput{Text: "程序报错崩溃了 panic"},
			wantAction:    "error",
			sampleTimes:   [4]float64{0.20, 0.78, 1.90, 2.95},
			requiredGlyph: "!",
		},
		{
			cat:           pixelfox.SendKindQuestion,
			label:         "3.question",
			input:         pixelfox.SendInput{Text: "这个怎么实现？"},
			wantAction:    "question",
			sampleTimes:   [4]float64{0.35, 1.25, 2.10, 2.70},
			requiredGlyph: "bulb",
		},
		{
			cat:           pixelfox.SendKindCode,
			label:         "4.code",
			input:         pixelfox.SendInput{Text: "func main() { fmt.Println(1) }"},
			wantAction:    "code",
			sampleTimes:   [4]float64{0.35, 1.00, 1.85, 3.00},
			requiredGlyph: "c1",
		},
		{
			cat:           pixelfox.SendKindLong,
			label:         "5.long",
			input:         pixelfox.SendInput{Text: strings.Repeat("这是一段很长的业务背景说明文字，包含多个段落与约束条件。", 10)},
			wantAction:    "readScroll",
			sampleTimes:   [4]float64{0.25, 1.05, 2.20, 2.95},
			requiredGlyph: "star",
		},
		{
			cat:           pixelfox.SendKindAttachment,
			label:         "6.image",
			input:         pixelfox.SendInput{Text: "帮我看下这张图", AttachmentCount: 1, ImageCount: 1},
			wantAction:    "inspect",
			sampleTimes:   [4]float64{0.22, 0.58, 1.10, 1.85},
			requiredGlyph: "pic",
		},
		{
			cat:           pixelfox.SendKindShort,
			label:         "7.short",
			input:         pixelfox.SendInput{Text: "好的"},
			wantAction:    "greet",
			sampleTimes:   [4]float64{0.30, 0.90, 1.50, 2.40},
			requiredGlyph: "",
		},
		{
			cat:           pixelfox.SendKindOther,
			label:         "8.other",
			input:         pixelfox.SendInput{Text: "今天下午一起整理一下首页交互方案"},
			wantAction:    "flip",
			sampleTimes:   [4]float64{0.12, 0.44, 0.85, 1.45},
			requiredGlyph: "",
		},
	}

	var sheet *image.RGBA
	var tileW, tileH int
	const (
		cols = 4
		pad  = 8
	)

	for rowIdx, sp := range specs {
		gotCat := pixelfox.ClassifySend(sp.input)
		if gotCat != sp.cat {
			t.Fatalf("%s 分类错误: got=%q want=%q", sp.label, gotCat, sp.cat)
		}
		// 每类反应使用独立干净的首页 harness，避免跨行遗留定时唤醒或前序粒子干扰。
		h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
			width:  winW,
			height: winH,
			scale:  scale,
			dark:   false,
			locale: "zh-CN",
		})
		ctrl := h.foxCtrl()
		rt := welcomeFoxRuntimeFor(h.app, h.cp)
		card := h.cardRect()
		// 1:1 实际大小裁切「输入框右半+狐狸+顶部小道具区」（坐标取整避免亚像素舍入差 1px，2x 下严格 720×352 物理像素，绝不放大）。
		cropRect := ui.Rect{
			X: float32(math.Round(float64(card.X + card.W - 350))),
			Y: float32(math.Round(float64(card.Y - 108))),
			W: 360,
			H: 176,
		}
		if sheet == nil {
			tileW = int(math.Round(float64(cropRect.W * scale)))
			tileH = int(math.Round(float64(cropRect.H * scale)))
			sheet = image.NewRGBA(image.Rect(0, 0, cols*tileW+(cols+1)*pad, len(specs)*tileH+(len(specs)+1)*pad))
			draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{R: 235, G: 237, B: 240, A: 255}), image.Point{}, draw.Src)
		}
		if !ctrl.Play(sp.wantAction) {
			t.Fatalf("%s 无法播放动作 %q", sp.label, sp.wantAction)
		}
		if rt != nil && rt.onSent != nil {
			rt.onSent()
		}
		h.tt.Frame()

		sawGlyph := sp.requiredGlyph == ""
		for colIdx, targetT := range sp.sampleTimes {
			for step := 0; step < 300; step++ {
				curAct, curEl := ctrl.Action()
				if curAct != sp.wantAction {
					t.Fatalf("%s col=%d target=%.2fs step=%d 动作提前结束: got=%q el=%.3f clearance=%.1f",
						sp.label, colIdx, targetT, step, curAct, curEl, ctrl.Layout().LeftClearance)
				}
				if curEl >= targetT-0.009 {
					break
				}
				h.tt.Advance(16667 * time.Microsecond)
				h.tt.Frame()
				for _, pt := range ctrl.Particles() {
					if pt.Kind == sp.requiredGlyph {
						sawGlyph = true
					}
					if pt.Y < float64(cropRect.Y)+8 {
						t.Fatalf("%s 道具 %q 顶部接近/越出裁切区: ptY=%.1f cropTop=%.1f", sp.label, pt.Kind, pt.Y, cropRect.Y)
					}
				}
			}
			curAct, curEl := ctrl.Action()
			if curAct != sp.wantAction {
				t.Fatalf("%s t=%.2fs 期望动作=%q 实际=%q(el=%.2fs)", sp.label, targetT, sp.wantAction, curAct, curEl)
			}
			for _, pt := range ctrl.Particles() {
				if pt.Kind == sp.requiredGlyph {
					sawGlyph = true
				}
			}
			tile := cropRectRGBA(h.tt.Image(), cropRect, scale)
			if tile == nil || tile.Bounds().Dx() != tileW || tile.Bounds().Dy() != tileH {
				t.Fatalf("%s 第 %d 格裁切尺寸异常", sp.label, colIdx)
			}
			// 在左上极小角落标时刻，不压狐狸和输入框。
			drawTinyLabel(tile, 10, 20, fmt.Sprintf("%s t=%.2fs", sp.label, targetT), color.RGBA{R: 96, G: 102, B: 112, A: 255})
			dstMin := image.Point{
				X: pad + colIdx*(tileW+pad),
				Y: pad + rowIdx*(tileH+pad),
			}
			draw.Draw(sheet, image.Rect(dstMin.X, dstMin.Y, dstMin.X+tileW, dstMin.Y+tileH), tile, image.Point{}, draw.Src)
		}
		if !sawGlyph {
			t.Fatalf("%s 全程未出现预期标志性小道具 %q", sp.label, sp.requiredGlyph)
		}
	}
	saveCut9Shot(t, "send-reactions-8x4.png", sheet)
	t.Logf("8x4 send reactions 1:1 strip verified: tile=%dx%dpx sheet=%dx%dpx", tileW, tileH, sheet.Bounds().Dx(), sheet.Bounds().Dy())
}

func TestWelcomeFoxSendPlaysEightReactionsInFullOnTheInputEdge(t *testing.T) {
	longText := strings.Repeat("请帮我梳理这份包含系统架构、并发边界、回滚策略与验收指标的长篇技术设计方案。", 24)
	cases := []struct {
		name      string
		text      string
		attachImg bool
		wantKind  pixelfox.SendCategory
	}{
		{"praise", "谢谢，太棒了", false, pixelfox.SendKindPraise},
		{"error", "报错了 panic: nil", false, pixelfox.SendKindError},
		{"question", "这是什么？", false, pixelfox.SendKindQuestion},
		{"code", "func sum(a, b int) int {\n\treturn a + b\n}", false, pixelfox.SendKindCode},
		{"long", longText, false, pixelfox.SendKindLong},
		{"attachment", "", true, pixelfox.SendKindAttachment},
		{"short", "嗯", false, pixelfox.SendKindShort},
		{"other", "帮我写个脚本", false, pixelfox.SendKindOther},
	}

	seenActions := map[string]pixelfox.SendCategory{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{width: 1180, height: 760})
			rt := h.sendFromHome(t, tc.text, tc.attachImg)

			var acts []string
			reactT := 0.0
			rideFrames := 0
			for i := 0; rt.ctrl.SendShowActive(); i++ {
				if i > maxShowFrames {
					t.Fatalf("演出没有按时结束，停在 %v", acts)
				}
				h.step()
				act, at := rt.ctrl.Action()
				if act == "" {
					continue
				}
				if len(acts) == 0 || acts[len(acts)-1] != act {
					acts = append(acts, act)
				}
				if len(acts) == 2 {
					reactT = at
				}
				// 下落阶段双脚不离地，用画面核对它和正在飞的输入框贴在一起。
				if len(acts) == 1 && at < 0.22 {
					rideFrames++
					box, n := h.orange()
					if card := h.cardRect(); n < 60 || math.Abs(float64(box.Max.Y)-float64(card.Y)) > 4 {
						t.Fatalf("第 %d 帧狐狸离开了输入框: 狐狸底 %d 输入框顶 %.1f 像素 %d", i, box.Max.Y, card.Y, n)
					}
				}
			}
			if rideFrames < 3 {
				t.Fatalf("下落阶段只核对到 %d 帧", rideFrames)
			}
			if len(acts) != 2 {
				t.Fatalf("演出顺序 %v，应为下落、反应", acts)
			}
			if got := pixelfox.ClassifySend(pixelfox.SendInput{Text: tc.text, ImageCount: map[bool]int{true: 1}[tc.attachImg]}); got != tc.wantKind {
				t.Fatalf("分类错误: got=%q want=%q", got, tc.wantKind)
			}
			if prev, dup := seenActions[acts[1]]; dup {
				t.Fatalf("类别 %s 与 %s 首选动作撞车: %q", tc.wantKind, prev, acts[1])
			}
			seenActions[acts[1]] = tc.wantKind
			if reactT < 1.9 {
				t.Fatalf("%s 只演了 %.2fs", acts[1], reactT)
			}
			h.requireSeated(t)
		})
	}
}

func TestWelcomeFoxInConversation(t *testing.T) {
	setup := func(t *testing.T) (*welcomeFoxHarness, *welcomeFoxRuntime, string) {
		h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{width: 1180, height: 760})
		// 两个会话共用同一窗格，用于演出途中切走。
		h.app.Views = map[string]*state.SessionView{"a": {Id: "a"}, "b": {Id: "b"}}
		h.cp.SessionID, h.app.CurrentID = "a", "a"
		rt := h.sendFromHome(t, "谢谢", false)
		for range 60 {
			h.step()
		}
		act, _ := rt.ctrl.Action()
		if act == "" || act == "sendRide" {
			t.Fatalf("约 1 秒时应正在演反应，实际 %q", act)
		}
		return h, rt, act
	}
	sendAgain := func(h *welcomeFoxHarness, text string) {
		h.host.SubmitComposer = func(_ string, _ bool, setText func(string)) {
			h.cp.EnsureComposer().Input = ""
			if setText != nil {
				setText("")
			}
		}
		h.cp.EnsureComposer().Input = text
		h.syncSignals()
		v := newView(h.app, h.host)
		v.submitComposerForPane(v.composerBinding(h.cp), nil, false)
		h.step()
	}
	fits := func(h *welcomeFoxHarness, act string) bool {
		return pixelfox.ActionMaxLeftCells(act) <= 14
	}

	t.Run("接着打字时看向光标", func(t *testing.T) {
		h, rt, act := setup(t)
		card := h.cardRect()
		h.tt.ClickAt(ui.Point{X: card.X + 60, Y: card.Y + 24})
		h.step()
		if got, _ := rt.ctrl.Action(); got != act {
			t.Fatalf("只点输入框不打字不应打断反应，实际 %q", got)
		}
		h.tt.Type("再补一句")
		h.step()
		if got := h.cp.EnsureComposer().Input; got != "再补一句" {
			t.Fatalf("演出期间打字应正常进入输入框，实际 %q", got)
		}
		if got, _ := rt.ctrl.Action(); got == act {
			t.Fatal("开始打字后应停下反应看向光标")
		}
		h.waitSeated(t, rt)
		h.requireSeated(t)
	})
	t.Run("接着发还有反应", func(t *testing.T) {
		h, rt, _ := setup(t)
		h.waitSeated(t, rt)
		sendAgain(h, "报错了")
		if act, _ := rt.ctrl.Action(); act != "error" {
			t.Fatalf("上方空着时应演完整反应，实际 %q", act)
		}
		h.waitSeated(t, rt)
		h.requireSeated(t)
	})
	t.Run("正文挨近时收小动作", func(t *testing.T) {
		h, rt, act := setup(t)
		h.app.Views["a"].TranscriptViewport.ContentBottomY = h.cardRect().Y - 40
		h.step()
		if got, _ := rt.ctrl.Action(); got == act {
			t.Fatal("正文挨近后应提前收起大反应")
		}
		h.waitSeated(t, rt)
		for _, text := range []string{"报错了", "这是什么？", "帮我写个脚本", "谢谢"} {
			sendAgain(h, text)
			got, _ := rt.ctrl.Action()
			if got == "" || !fits(h, got) {
				t.Fatalf("正文挨着时发 %q 应只做原地小动作，实际 %q", text, got)
			}
		}
		h.requireSeated(t)
	})
	t.Run("往上翻看时缩下去让出字", func(t *testing.T) {
		h, rt, _ := setup(t)
		h.waitSeated(t, rt)
		top := func() int { r, _ := h.orange(); return r.Min.Y }
		seated, vp := top(), &h.app.Views["a"].TranscriptViewport
		vp.ContentBelowView = 200
		for range 30 {
			h.step()
		}
		ducked, n := h.orange()
		if down := ducked.Min.Y - seated; down < 14 || down > 30 || n < 60 {
			t.Fatalf("应缩下去 21pt 上下（耳朵自己会动几个像素）且仍露着脸，实际下移 %d，像素 %d", down, n)
		}
		if card := h.cardRect(); float32(ducked.Max.Y) > card.Y+1 {
			t.Fatalf("缩下去的身子不应画到输入框上: fox=%+v card=%+v", ducked, card)
		}
		vp.ContentBelowView = 0
		for range 30 {
			h.step()
		}
		if back := top(); max(back-seated, seated-back) > 2 {
			t.Fatalf("翻回底部应坐回原位，原来 %d，现在 %d", seated, back)
		}
	})
	t.Run("身后是按钮时整只躲开", func(t *testing.T) {
		h, rt, _ := setup(t)
		h.waitSeated(t, rt)
		vp := &h.app.Views["a"].TranscriptViewport
		frames := func() int {
			for range 40 {
				h.step()
			}
			_, n := h.orange()
			return n
		}
		card := h.cardRect()
		seat := float32(rt.ctrl.Layout().SeatX())
		block := ui.Rect{X: card.X, Y: card.Y - 300, W: card.W, H: 200}
		defer vp.TrackInlineBlock(func() ui.Rect { return block })()

		if n := frames(); n < 60 {
			t.Fatalf("内容离得远时应坐好，像素 %d", n)
		}
		block.H = 290 // 底边离输入框 10pt，正好压在狐狸身上
		vp.ContentBelowView = 0
		if n := frames(); n != 0 {
			t.Fatalf("停在底部、按钮在身后时应整只躲开，像素 %d", n)
		}
		vp.ContentBelowView, block.H = 200, 400
		if n := frames(); n != 0 {
			t.Fatalf("往上翻、画面压在身后时应整只躲开，像素 %d", n)
		}
		block.W = seat - card.X - 80 // 画面只在左边，挡不着
		if n := frames(); n < 60 {
			t.Fatalf("身后只是文字时应露出耳朵和眼睛，像素 %d", n)
		}
		vp.ContentBelowView, block.H = 0, 200
		if n := frames(); n < 60 {
			t.Fatalf("让开以后应坐回来，像素 %d", n)
		}
	})
	t.Run("平时只做原地小动作", func(t *testing.T) {
		h, rt, _ := setup(t)
		h.waitSeated(t, rt)
		played := 0
		for range 60 * 60 {
			h.step()
			if act, at := rt.ctrl.Action(); act != "" {
				if !fits(h, act) {
					t.Fatalf("对话里不应走开或掏大道具，实际 %q", act)
				}
				if at < 0.02 {
					played++
				}
			}
		}
		if played == 0 {
			t.Fatal("一分钟里应有小动作，不能一直呆坐")
		}
	})
	t.Run("切会话还在", func(t *testing.T) {
		h, rt, _ := setup(t)
		h.cp.SessionID, h.app.CurrentID = "b", "b"
		h.syncSignals()
		h.waitSeated(t, rt)
		h.requireSeated(t)
	})
	t.Run("关掉开关立即消失", func(t *testing.T) {
		h, _, _ := setup(t)
		h.app.Prefs.SetHomePixelFox(prefs.BoolPtr(false))
		h.step()
		if _, n := h.orange(); n != 0 {
			t.Fatalf("关掉开关后应立即消失，像素 %d", n)
		}
	})
}

// TestWelcomeFoxPatrolAndPounceNoGreetingOverlap 在 1x 与 2x 缩放、720/1180/1600 三种宽度下直接播放 patrol 和 pounce，
// 逐帧断言实际格宽 PixelBounds 与问候语不相交且问候语内橙色像素为 0。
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
					if f%pixelSampleEvery == 0 && !raceDetectorEnabled {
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
