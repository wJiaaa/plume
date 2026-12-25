// motion_swap_readout_test.go 回归验证 #011：PlumeSwapText 换句零原地叠字与旧句快照隔离、PlumeReadout 零硬裁断字。
package anim

import (
	"fmt"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func assertAnimCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在非法 OwnedWrite: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态无效 Effect/Watch: %v", got)
	}
}

func countDarkInkInBand(tt *ui.Tester, x0, y0, x1, y1 int) int {
	img := tt.Image()
	b := img.Bounds()
	x0 = max(b.Min.X, x0)
	y0 = max(b.Min.Y, y0)
	x1 = min(b.Max.X, x1)
	y1 = min(b.Max.Y, y1)
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			off := img.PixOffset(x, y)
			luma := (int(img.Pix[off]) + int(img.Pix[off+1]) + int(img.Pix[off+2])) / 3
			if luma < 238 {
				n++
			}
		}
	}
	return n
}

// TestPlumeSwapTextZeroOverlapAndSnapshotIsolation 验证 #011：
//  1. 无论静息（glide=false，供 Agent Plan Footer 复用）还是扫光（glide=true，供流式运行栏使用），
//     换句过渡任意中间帧新旧两句严格错峰分离，绝不同屏原地叠字；
//  2. 切键退场期旧层文案严格快照冻结，绝不窜入新句长文本造成双重残影；
//  3. ReduceMotion 开启时首帧一步到位零延迟。
func TestPlumeSwapTextZeroOverlapAndSnapshotIsolation(t *testing.T) {
	bg := s.Hex("#ffffff")
	ink := s.Hex("#111111")
	lit := s.Hex("#000000")

	for _, glide := range []bool{false, true} {
		t.Run(fmt.Sprintf("glide=%v", glide), func(t *testing.T) {
			// 先测量纯上部字形 "^^^^^^" 与纯下部字形 "______" 在稳态下各自垂直分布带，构造互斥像素探针。
			const oldGlyph = "^^^^^^"
			const newGlyph = "______"
			keySig := ui.NewSignal("k-old")
			textSig := ui.NewSignal(oldGlyph)

			tt := ui.NewTester(func() {
				ui.Row().Style(s.Width(260), s.Height(36), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
					PlumeSwapText("swap-overlap", keySig, textSig, 14, ink, lit, glide, false)
				})
			}, 260, 36)
			tt.Frame()

			// 找到旧句与新句各自的垂直核心行带（先用独立无动画参照帧标定互斥带，避免硬编码字形基线）。
			refOld := ui.NewTester(func() {
				ui.Row().Style(s.Width(260), s.Height(36), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
					PlumeSwapText("ref-old", "o", oldGlyph, 14, ink, lit, false, true)
				})
			}, 260, 36)
			refNew := ui.NewTester(func() {
				ui.Row().Style(s.Width(260), s.Height(36), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
					PlumeSwapText("ref-new", "n", newGlyph, 14, ink, lit, false, true)
				})
			}, 260, 36)

			// 寻找顶部独有带（仅 oldGlyph 有墨水、newGlyph 在任意上下偏移 ±5px 内均无墨水）与底部独有带。
			oldTopMaxY, newBotMinY := -1, 36
			for y := 0; y < 36; y++ {
				if countDarkInkInBand(refOld, 8, y, 120, y+1) > 0 {
					oldTopMaxY = max(oldTopMaxY, y)
				}
				if countDarkInkInBand(refNew, 8, y, 120, y+1) > 0 {
					newBotMinY = min(newBotMinY, y)
				}
			}
			if oldTopMaxY < 0 || newBotMinY >= 36 || oldTopMaxY >= newBotMinY {
				t.Fatalf("互斥字形垂直带标定失败：oldTopMaxY=%d newBotMinY=%d", oldTopMaxY, newBotMinY)
			}
			// 退场旧句上移（Y: 0 -> -5），始终处于 y <= oldTopMaxY；入场新句从下方上滑（Y: +5 -> 0），始终处于 y >= newBotMinY。
			topBandY0, topBandY1 := 0, oldTopMaxY+1
			botBandY0, botBandY1 := newBotMinY, 36

			// 触发换句并按 8ms 细粒度步进全过渡周期（0..256ms），校验每一帧绝不出现上下两带同屏并存叠字。
			keySig.Set("k-new")
			textSig.Set(newGlyph)
			tt.Frame()

			sawOnlyOld, sawOnlyNew := false, false
			for step := 0; step <= 32; step++ {
				if step > 0 {
					tt.Advance(8 * time.Millisecond)
				}
				topInk := countDarkInkInBand(tt, 8, topBandY0, 120, topBandY1)
				botInk := countDarkInkInBand(tt, 8, botBandY0, 120, botBandY1)
				if topInk > 0 && botInk > 0 {
					t.Fatalf("t=%dms 出现新旧句原地叠字：topInk(旧句)=%d botInk(新句)=%d", step*8, topInk, botInk)
				}
				if topInk > 0 && botInk == 0 {
					sawOnlyOld = true
				}
				if botInk > 0 && topInk == 0 {
					sawOnlyNew = true
				}
			}
			if !sawOnlyOld || !sawOnlyNew {
				t.Fatalf("换句应经历旧句先独立淡出、新句再独立滑入（sawOnlyOld=%v sawOnlyNew=%v）", sawOnlyOld, sawOnlyNew)
			}
			assertAnimCleanReactive(t, tt)
		})
	}

	// 验证旧句快照隔离：短旧句 "Nearly there…" 切换为长新句 "Wrestling with it… and verifying extra long tail" 时，
	// 退场期（16ms..48ms）旧层不得窜入新句长尾文本（右侧 [140..320] 必须保持零红色字形像素）。
	pSnap := theme.Compute(false, s.Hex("#339cff"), 0)
	redInk := s.RGB(210, 20, 20)
	redLit := s.RGB(255, 60, 60)
	countRedInk := func(tt *ui.Tester, x0, y0, x1, y1 int) int {
		img := tt.Image()
		b := img.Bounds()
		x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
		x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				off := img.PixOffset(x, y)
				r, g, bl := int(img.Pix[off]), int(img.Pix[off+1]), int(img.Pix[off+2])
				if r-g > 15 && r-bl > 15 {
					n++
				}
			}
		}
		return n
	}
	keySig := ui.NewSignal("mood:old")
	textSig := ui.NewSignal("Nearly there…")
	ttSnap := ui.NewTester(func() {
		ApplyPlumeThemeContextWithFont(pSnap, "")
		ui.Row().Style(s.Width(360), s.Height(32), s.Padding(0, 8), s.Align(s.Center), s.Background(pSnap.Shell)).Children(func() {
			PlumeSwapText("swap-snap", keySig, textSig, 13, redInk, redLit, true, false)
		})
	}, 360, 32)
	ttSnap.Frame()
	if rightInit := countRedInk(ttSnap, 140, 0, 340, 32); rightInit != 0 {
		t.Fatalf("初始短句右侧 [140..340] 应无墨水，实际=%d", rightInit)
	}

	keySig.Set("mood:new")
	textSig.Set("Wrestling with it… and verifying extra long tail")
	ttSnap.Frame() // T=0ms（退场启动，ExitDuration=70ms）
	// Tester.Frame() 每帧精确前进 16ms：验证 T=0/16/32/48/64ms 整个退场期内绝不窜入新句长尾文本。
	for step := 0; step <= 4; step++ {
		if step > 0 {
			ttSnap.Frame()
		}
		if leaked := countRedInk(ttSnap, 140, 0, 340, 32); leaked != 0 {
			t.Fatalf("第 %d 帧 (T=%dms) 旧句退场期内窜入了新句长尾文案（快照隔离失效）：rightTailInk=%d", step, step*16, leaked)
		}
	}
	ttSnap.Advance(240 * time.Millisecond)
	if settledRight := countRedInk(ttSnap, 140, 0, 340, 32); settledRight < 20 {
		t.Fatalf("换句落定后应完整呈现新句长尾，实际 rightTailInk=%d", settledRight)
	}
	assertAnimCleanReactive(t, ttSnap)

	// 验证 PlumeRollText（SwapStyleRoll）换词同样错峰零原地叠字。
	rollKey := ui.NewSignal("rk-1")
	rollText := ui.NewSignal("^^^^^^")
	ttRoll := ui.NewTester(func() {
		ui.Row().Style(s.Width(260), s.Height(36), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
			PlumeRollText("roll-overlap", rollKey, rollText, 14, ink, lit, false, false)
		})
	}, 260, 36)
	ttRoll.Frame()
	refRollOld := ui.NewTester(func() {
		ui.Row().Style(s.Width(260), s.Height(36), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
			PlumeRollText("ref-ro", "o", "^^^^^^", 14, ink, lit, false, true)
		})
	}, 260, 36)
	refRollNew := ui.NewTester(func() {
		ui.Row().Style(s.Width(260), s.Height(36), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
			PlumeRollText("ref-rn", "n", "______", 14, ink, lit, false, true)
		})
	}, 260, 36)
	rollTopMax, rollBotMin := -1, 36
	for y := 0; y < 36; y++ {
		if countDarkInkInBand(refRollOld, 8, y, 120, y+1) > 0 {
			rollTopMax = max(rollTopMax, y)
		}
		if countDarkInkInBand(refRollNew, 8, y, 120, y+1) > 0 {
			rollBotMin = min(rollBotMin, y)
		}
	}
	rollKey.Set("rk-2")
	rollText.Set("______")
	ttRoll.Frame()
	for step := 0; step <= 18; step++ {
		if step > 0 {
			ttRoll.Frame()
		}
		// SwapStyleRoll 旧词向下滑（Y: 0→+5）、新词从上方滑落（Y: -5→0），错峰 AfterExits 确保两词绝不同帧并存。
		topInk := countDarkInkInBand(ttRoll, 8, 0, 120, rollTopMax+1)
		botInk := countDarkInkInBand(ttRoll, 8, rollBotMin, 120, 36)
		if topInk > 0 && botInk > 0 {
			t.Fatalf("PlumeRollText 第 %d 帧 (T=%dms) 出现新旧词同屏叠字：top=%d bot=%d", step, step*16, topInk, botInk)
		}
	}
	assertAnimCleanReactive(t, ttRoll)

	// ReduceMotion 瞬切验证。
	redKey := ui.NewSignal("r1")
	redText := ui.NewSignal("旧状态")
	ttRed := ui.NewTester(func() {
		ui.Row().Style(s.Width(280), s.Height(32), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
			PlumeSwapText("swap-red", redKey, redText, 13, ink, lit, false, true)
		})
	}, 280, 32)
	ttRed.Frame()
	redKey.Set("r2")
	redText.Set("新状态已就绪")
	ttRed.Frame()
	if !ttRed.HasText("新状态已就绪") {
		t.Fatalf("ReduceMotion 换句首帧应立即切换，实际=%q", ttRed.Texts())
	}
	snap0 := append([]byte(nil), ttRed.Image().Pix...)
	ttRed.Advance(200 * time.Millisecond)
	if string(snap0) != string(ttRed.Image().Pix) {
		t.Fatalf("ReduceMotion 换句后像素应首帧落定不再演变")
	}
	assertAnimCleanReactive(t, ttRed)
}

// TestPlumeReadoutNoHardClipOnFirstAppearAndClose 验证 #011：
//  1. tok/s 读数首现时容器宽度平滑推开后续元素，且任意帧只要有可读字形墨水，
//     前半数字（"6.3"）与末尾字符（"s"）均同步完整浮现，绝不出现逐字符硬裁切残缺字形；
//  2. 收起时同样零硬裁切、宽度平滑拉回并在结束后自动卸载；
//  3. ReduceMotion 首帧即完整呈现。
func TestPlumeReadoutNoHardClipOnFirstAppearAndClose(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0)
	bg := s.Hex("#ffffff")
	// 用独立通道色彩隔离：HEAD/TAIL 蓝色、tok/s 读数红色，彻底消除 TAIL 平滑右移期间的重叠干扰。
	otherCol := s.RGB(20, 60, 220)
	rateCol := s.RGB(210, 20, 20)
	countRateInk := func(tt *ui.Tester, x0, x1 int) int {
		img := tt.Image()
		b := img.Bounds()
		x0, x1 = max(b.Min.X, x0), min(b.Max.X, x1)
		n := 0
		for y := 0; y < b.Max.Y; y++ {
			for x := x0; x < x1; x++ {
				off := img.PixOffset(x, y)
				r, g, bl := int(img.Pix[off]), int(img.Pix[off+1]), int(img.Pix[off+2])
				if r-g > 15 && r-bl > 15 {
					n++
				}
			}
		}
		return n
	}

	openSig := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			sep := PlumeReadoutSeparator()
			ui.Row().Style(s.Width(420), s.Height(28), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
				ui.Text("HEAD").Style(s.FontSize(13), s.TextColor(otherCol), s.NoShrink(true))
				PlumeReadout("rate-clip", openSig, true, sep, false, func() {
					ui.Text("6.3 tok/s").Style(s.FontSize(13), s.TextColor(rateCol), s.FontFeatures("tnum"), s.NoShrink(true))
				})
				ui.Text("TAIL").Style(s.FontSize(13), s.TextColor(otherCol), s.NoShrink(true))
			})
		})
	}, 420, 28)
	tt.Frame()
	tailClosed, ok := tt.Find("TAIL")
	if !ok {
		t.Fatal("初始未找到 TAIL")
	}

	// 先在静态全开参照中定位 "6.3 tok/s" 的精确位置，切分前段（"6.3 "）与末尾字符（"s"）像素区。
	ref := ui.NewTester(func() {
		theme.With(p, func() {
			sep := PlumeReadoutSeparator()
			ui.Row().Style(s.Width(420), s.Height(28), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
				ui.Text("HEAD").Style(s.FontSize(13), s.TextColor(otherCol), s.NoShrink(true))
				PlumeReadout("rate-ref", true, true, sep, true, func() {
					ui.Text("6.3 tok/s").Style(s.FontSize(13), s.TextColor(rateCol), s.FontFeatures("tnum"), s.NoShrink(true))
				})
				ui.Text("TAIL").Style(s.FontSize(13), s.TextColor(otherCol), s.NoShrink(true))
			})
		})
	}, 420, 28)
	rateRect, ok := ref.Find("6.3 tok/s")
	if !ok || rateRect.W < 30 {
		t.Fatalf("参照帧未定位到 6.3 tok/s：%v", rateRect)
	}
	// 考虑柔滑浮现时的 X(-4→0) 位移，左右各放宽 4px 采样窗，保证前段与末尾字符均落在各自探测带内。
	headX0 := int(math.Floor(float64(rateRect.X))) - 4
	headX1 := int(math.Floor(float64(rateRect.X + rateRect.W*0.35)))
	tailCharX0 := int(math.Floor(float64(rateRect.X+rateRect.W*0.78))) - 4
	tailCharX1 := int(math.Ceil(float64(rateRect.X + rateRect.W + 1)))

	// 1. 打开 tok/s：按 12ms 步进全过程（0..240ms），验证宽度平滑推开且任意帧零硬裁断字。
	openSig.Set(true)
	tt.Frame()
	tailF0, _ := tt.Find("TAIL")
	if tailF0.X-tailClosed.X > 2 {
		t.Fatalf("tok/s 首帧不应硬跳满宽：closed=%.1f f0=%.1f", tailClosed.X, tailF0.X)
	}
	sawMidWidth, sawVisible := false, false
	prevTailX := tailF0.X
	for step := 1; step <= 20; step++ {
		tt.Advance(12 * time.Millisecond)
		curTail, _ := tt.Find("TAIL")
		if curTail.X < prevTailX-0.5 {
			t.Fatalf("打开过程 TAIL.X 不应倒退：step=%d prev=%.1f cur=%.1f", step, prevTailX, curTail.X)
		}
		prevTailX = curTail.X
		if curTail.X > tailClosed.X+4 && curTail.X < tailClosed.X+rateRect.W-4 {
			sawMidWidth = true
		}
		headInk := countRateInk(tt, headX0, headX1)
		tailInk := countRateInk(tt, tailCharX0, tailCharX1)
		if headInk > 0 && tailInk == 0 {
			t.Fatalf("打开第 %d 帧 (t=%dms) 发生 tok/s 末尾字符硬裁切：headInk=%d tailInk=%d", step, step*12, headInk, tailInk)
		}
		if headInk > 0 && tailInk > 0 {
			sawVisible = true
		}
	}
	if !sawMidWidth {
		t.Fatalf("打开过程应平滑推开后续 TAIL 元素（closed=%.1f final=%.1f）", tailClosed.X, prevTailX)
	}
	if !sawVisible {
		t.Fatal("打开完成后应完整渲染 6.3 tok/s")
	}

	// 2. 收起 tok/s：同样逐帧零硬裁切，最终宽度收回并卸载内容。
	openSig.Set(false)
	tt.Frame()
	for step := 1; step <= 22; step++ {
		tt.Advance(12 * time.Millisecond)
		headInk := countRateInk(tt, headX0, headX1)
		tailInk := countRateInk(tt, tailCharX0, tailCharX1)
		if headInk > 0 && tailInk == 0 {
			t.Fatalf("收起第 %d 帧 (t=%dms) 发生 tok/s 末尾字符硬裁切：headInk=%d tailInk=%d", step, step*12, headInk, tailInk)
		}
	}
	if tt.HasText("6.3 tok/s") {
		t.Fatalf("收起完毕后应卸载 6.3 tok/s，实际 texts=%q", tt.Texts())
	}
	tailAfterClose, _ := tt.Find("TAIL")
	if math.Abs(float64(tailAfterClose.X-tailClosed.X)) > 1.0 {
		t.Fatalf("收起完毕后 TAIL 应回到初始位置：closed=%.1f after=%.1f", tailClosed.X, tailAfterClose.X)
	}
	assertAnimCleanReactive(t, tt)

	// 3. ReduceMotion 首帧即完整可见零硬裁。
	redOpen := ui.NewSignal(false)
	ttRed := ui.NewTester(func() {
		theme.With(p, func() {
			sep := PlumeReadoutSeparator()
			ui.Row().Style(s.Width(420), s.Height(28), s.Padding(0, 8), s.Align(s.Center), s.Background(bg)).Children(func() {
				ui.Text("HEAD").Style(s.FontSize(13), s.TextColor(otherCol), s.NoShrink(true))
				PlumeReadout("rate-red", redOpen, true, sep, true, func() {
					ui.Text("6.3 tok/s").Style(s.FontSize(13), s.TextColor(rateCol), s.FontFeatures("tnum"), s.NoShrink(true))
				})
			})
		})
	}, 420, 28)
	ttRed.Frame()
	redOpen.Set(true)
	ttRed.Frame()
	if hInk, tInk := countRateInk(ttRed, headX0, headX1), countRateInk(ttRed, tailCharX0, tailCharX1); hInk == 0 || tInk == 0 {
		t.Fatalf("ReduceMotion 首帧应完整呈现 6.3 tok/s：headInk=%d tailInk=%d", hInk, tInk)
	}
	assertAnimCleanReactive(t, ttRed)
}

func TestAnimReadersNamedStringAndNilInputs(t *testing.T) {
	type customText string

	bg := s.Hex("#ffffff")
	ink := s.Hex("#111111")
	lit := s.Hex("#000000")

	var (
		heldNamed ui.Reader[string]
		heldNil   ui.Reader[string]
		nilFn     func() string
		nilSig    *ui.Signal[string]
	)

	tt := ui.NewTester(func() {
		heldNamed = PlumeHeldKey(customText("running"), 650*time.Millisecond, false)
		heldNil = PlumeHeldKey(nilSig, 650*time.Millisecond, false)
		ui.Column().Style(s.Width(280), s.Padding(8), s.Gap(6), s.Background(bg)).Children(func() {
			PlumeSwapText("swap-named", customText("k-alpha"), customText("alpha-status"), 13, ink, lit, false, true)
			PlumeSwapText("swap-nil", nilFn, nilSig, 13, ink, lit, false, true)
			PlumeScrollText("scroll-named", customText("beta-title"), 13, 500, ink, false, true)
			PlumeScrollText("scroll-nil", nilSig, 13, 500, ink, false, true)
		})
	}, 280, 120)
	defer tt.Close()
	tt.Frame()

	if got := heldNamed.Peek(); got != "running" {
		t.Fatalf("PlumeHeldKey 传入具名 customText 期望 running，实际 %q", got)
	}
	if got := heldNil.Peek(); got != "" {
		t.Fatalf("PlumeHeldKey 传入 nil *ui.Signal[string] 期望空串，实际 %q", got)
	}
	if !tt.HasText("alpha-status") {
		t.Fatalf("PlumeSwapText 传入具名 customText 未渲染真实文案，texts=%v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleText, "beta-title"); !ok {
		t.Fatalf("PlumeScrollText 传入具名 customText 未写入真实文本标签")
	}
	assertAnimCleanReactive(t, tt)
}
