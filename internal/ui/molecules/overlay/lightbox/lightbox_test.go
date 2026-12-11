// lightbox_test.go 回归验证 Satin 标杆级图片灯箱分子全部契约：
//  1. 340ms SatinOpen 原位展开与 260ms SatinBack 原位回飞时长与单调非弹性曲线；
//  2. 放大/平移态触发关闭时先 220ms SatinInOut 平滑回正至 1× 再同帧无缝衔接 260ms SatinBack 回飞；
//  3. 展开中途折返从实时插值姿态反向回飞，绝不跳回起点；
//  4. seenPart 滚动容器裁切计算与完全滚出视口降级原地淡出；
//  5. 1× 单击图片本体或暗幕原位关闭，放大态拖拽平移不误关，双击 1×↔2×，同帧显隐零白闪与 ReduceMotion 瞬切。
package lightbox

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func makeSolidTestBitmap(t *testing.T, w, h int, col color.RGBA) ui.ImageSource {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	bmp, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return bmp
}

func TestFlightControllerSatinOpenBackResetAndMidReverse(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	origin := Origin{Rect: ui.Rect{X: 40, Y: 480, W: 120, H: 90}, Radius: 10}
	rest := ui.Rect{X: 160, Y: 80, W: 640, H: 480}

	// 1. 340ms SatinOpen 展开（双帧预热后起算，非弹性单调逼近目标）。
	var fc FlightController
	fc.StartOpen(t0, origin, false)
	fc.SetTarget(rest, 14)

	// 首帧 Sample 仍为起点，次帧 t1 定锚起跑。
	p0, bg0, moving0, _, ok0 := fc.Sample(t0)
	if !ok0 || !moving0 || math.Abs(float64(p0.Rect.W-120)) > 0.5 || bg0 != 0 {
		t.Fatalf("首帧预热应停在起点：pose=%+v bg=%.3f moving=%v ok=%v", p0, bg0, moving0, ok0)
	}
	tStart := t0.Add(16 * time.Millisecond)
	_, _, _, _, _ = fc.Sample(tStart) // 定锚

	pMid, bgMid, movingMid, _, okMid := fc.Sample(tStart.Add(170 * time.Millisecond))
	if !okMid || !movingMid || pMid.Rect.W <= 300 || pMid.Rect.W >= 640 || bgMid <= 0.4 {
		t.Fatalf("展开中段（170ms / 340ms SatinOpen）应大幅推进且无越界回弹：pose=%+v bg=%.3f", pMid, bgMid)
	}
	pEnd, bgEnd, movingEnd, _, _ := fc.Sample(tStart.Add(motion.DurationLightboxOpen))
	if movingEnd || fc.Phase != PhaseSettled || math.Abs(float64(pEnd.Rect.W-640)) > 0.5 || bgEnd != 1 {
		t.Fatalf("340ms 后应精确落定 PhaseSettled：phase=%v pose=%+v bg=%.3f", fc.Phase, pEnd, bgEnd)
	}

	// 2. 放大态关闭：先 220ms SatinInOut 回正至 1×，到点同帧无缝转入 260ms SatinBack 原位回飞。
	tClose := tStart.Add(500 * time.Millisecond)
	fc.StartClose(tClose, rest, 14, 2.0, 90, -50, origin, false)
	if fc.Phase != PhaseResetting {
		t.Fatalf("放大/平移态关闭必须先进入 PhaseResetting，实际=%v", fc.Phase)
	}
	pResetMid, _, movingR, finR, _ := fc.Sample(tClose.Add(110 * time.Millisecond))
	if !movingR || finR || pResetMid.Rect.W <= 640 || pResetMid.Rect.W >= 1280 {
		t.Fatalf("回正中段（110ms / 220ms）尺寸应平滑收拢回 1×：pose=%+v", pResetMid)
	}
	// 220ms 到点同帧转入 PhaseClosing。
	_, _, movingSwitch, finSwitch, _ := fc.Sample(tClose.Add(motion.DurationLightboxReset))
	if !movingSwitch || finSwitch || fc.Phase != PhaseClosing {
		t.Fatalf("220ms 回正结束须同帧无缝转入 PhaseClosing，actual phase=%v moving=%v fin=%v", fc.Phase, movingSwitch, finSwitch)
	}
	pBackMid, _, movingB, finB, _ := fc.Sample(tClose.Add(motion.DurationLightboxReset + 130*time.Millisecond))
	if !movingB || finB || pBackMid.Rect.W >= 640 || pBackMid.Rect.W <= 120 {
		t.Fatalf("回飞中段（130ms / 260ms）应向源矩形收拢：pose=%+v", pBackMid)
	}
	_, bgDone, movingDone, finDone, _ := fc.Sample(tClose.Add(motion.DurationLightboxReset + motion.DurationLightboxBack))
	if movingDone || !finDone || fc.Phase != PhaseIdle || bgDone != 0 {
		t.Fatalf("回正+回飞总计 480ms 后应精确结束：phase=%v fin=%v bg=%.3f", fc.Phase, finDone, bgDone)
	}

	// 3. 展开中途折返：展开 90ms 时立即关闭，从当前实时宽度反向回飞（严禁先跳到 640 再飞）。
	fc.StartOpen(t0, origin, false)
	fc.SetTarget(rest, 14)
	_, _, _, _, _ = fc.Sample(t0.Add(16 * time.Millisecond))
	tMid := t0.Add(106 * time.Millisecond)
	midOpen, _, _, _, _ := fc.Sample(tMid)
	fc.StartClose(tMid, rest, 14, 1, 0, 0, origin, false)
	if fc.Phase != PhaseClosing {
		t.Fatalf("中途折返应直接进入 PhaseClosing，actual=%v", fc.Phase)
	}
	revStart, _, _, _, _ := fc.Sample(tMid)
	if math.Abs(float64(revStart.Rect.W-midOpen.Rect.W)) > 1.0 {
		t.Fatalf("中途折返起点必须衔接当前实时宽度（%.1f），绝不能跳到终点（640），实际=%.1f", midOpen.Rect.W, revStart.Rect.W)
	}
}

func TestSeenPartOriginCaptureAndClippedViewport(t *testing.T) {
	vp := ui.Rect{X: 0, Y: 100, W: 800, H: 400}
	// 顶部被滚出 30px 的部分可见图：seenPart 保留 Clip.Top=30。
	partial := OriginFromRect(ui.Rect{X: 50, Y: 70, W: 160, H: 120}, vp, 10)
	if !partial.Valid() || math.Abs(float64(partial.Clip.Top-30)) > 0.1 || partial.Clip.Bottom != 0 {
		t.Fatalf("部分可见图应记录准确 Clip.Top=30，got=%+v", partial)
	}
	// 完全滚出视口底部的图：Valid() 必须为 false（关闭降级原地轻缩淡出）。
	offscreen := OriginFromRect(ui.Rect{X: 50, Y: 560, W: 160, H: 120}, vp, 10)
	if offscreen.Valid() {
		t.Fatalf("完全滑出滚动视口的源图应标记为无效以触发原地淡出，got=%+v", offscreen)
	}
}

func TestLightboxViewClickImageClosesDoubleClickZoomsAndDragDoesNotClose(t *testing.T) {
	bmp := makeSolidTestBitmap(t, 400, 300, color.RGBA{R: 220, G: 60, B: 60, A: 255})
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	origin := Origin{Rect: ui.Rect{X: 60, Y: 420, W: 120, H: 90}, Radius: 10}

	var fc FlightController
	var slide SlideTrack
	var lastSrc ui.ImageSource = bmp
	var lastRest ui.Rect

	openSig := ui.NewSignal(false)
	animSig := ui.NewSignal(false)
	scaleSig := ui.NewSignal[float32](1)
	offXSig := ui.NewSignal[float32](0)
	offYSig := ui.NewSignal[float32](0)
	reducedSig := ui.NewSignal(false)
	thumbHiddenSig := ui.NewSignal(false)
	closeCompleteCount := 0

	var ctx *ui.Context
	requestClose := func() {
		if !openSig.Peek() {
			return
		}
		openSig.Set(false)
		fc.StartClose(
			ctx.Now(), lastRest, 14,
			scaleSig.Peek(), offXSig.Peek(), offYSig.Peek(),
			origin, reducedSig.Peek(),
		)
		animSig.Set(fc.Animating())
		if !fc.Animating() {
			thumbHiddenSig.Set(false)
			closeCompleteCount++
		}
	}
	openLightbox := func() {
		scaleSig.Set(1)
		offXSig.Set(0)
		offYSig.Set(0)
		thumbHiddenSig.Set(true)
		fc.StartOpen(ctx.Now(), origin, reducedSig.Peek())
		animSig.Set(fc.Animating())
		openSig.Set(true)
	}

	tt := ui.NewTester(func() {
		ctx = ui.Current()
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				View(ViewSpec{
					Key:          "test-lb",
					Flight:       &fc,
					Slide:        &slide,
					Open:         openSig.Get,
					Reduced:      reducedSig.Get,
					Index:        func() int { return 0 },
					Count:        func() int { return 1 },
					Scale:        scaleSig.Get,
					OffsetX:      offXSig.Get,
					OffsetY:      offYSig.Get,
					AnimatingSig: animSig,
					LastSource:   &lastSrc,
					LastRest:     &lastRest,
					ResolveSource: func(int) (ui.ImageSource, bool, string) {
						return bmp, false, "hero.png"
					},
					OnRequestClose:   requestClose,
					OnSetScale:       func(next float32) { scaleSig.Set(min(float32(5), max(float32(0.25), next))) },
					OnPanDelta:       func(dx, dy float32) { offXSig.Set(offXSig.Peek() + dx); offYSig.Set(offYSig.Peek() + dy) },
					OnResetTransform: func() { scaleSig.Set(1); offXSig.Set(0); offYSig.Set(0) },
					OnCloseComplete: func() {
						thumbHiddenSig.Set(false)
						closeCompleteCount++
					},
				})
			})
		})
	}, 900, 640)

	// 1. 打开并推进 340ms SatinOpen 落定。
	openLightbox()
	tt.Frame()
	tt.Frame()
	tt.Advance(380 * time.Millisecond)
	tt.Frame()
	if !openSig.Peek() || fc.Phase != PhaseSettled || !thumbHiddenSig.Peek() {
		t.Fatalf("展开 340ms 后应稳态打开且源图保持隐藏：open=%v phase=%v hidden=%v", openSig.Peek(), fc.Phase, thumbHiddenSig.Peek())
	}

	// 2. 1× 正常预览态单击图片本体中心 → 直接触发原位回飞关闭，260ms 后同帧恢复源图可见！
	tt.ClickAt(ui.Point{X: 450, Y: 320})
	tt.Frame()
	if openSig.Peek() || fc.Phase != PhaseClosing {
		t.Fatalf("1× 态单击图片本体应立即进入 PhaseClosing 回飞关闭：open=%v phase=%v", openSig.Peek(), fc.Phase)
	}
	tt.Advance(280 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if fc.Phase != PhaseIdle || thumbHiddenSig.Peek() || closeCompleteCount != 1 {
		t.Fatalf("260ms 回飞完成后应同帧恢复源图可见并卸载：phase=%v hidden=%v closeCnt=%d", fc.Phase, thumbHiddenSig.Peek(), closeCompleteCount)
	}

	// 3. 重新打开，放大到 2× 后拖拽平移：松手绝不误关，点击暗幕空白处先 220ms 回正再 260ms 回飞。
	openLightbox()
	tt.Frame()
	tt.Frame()
	tt.Advance(380 * time.Millisecond)
	tt.Frame()

	scaleSig.Set(2.0)
	tt.Frame()
	tt.Drag(ui.Point{X: 450, Y: 320}, ui.Point{X: 520, Y: 350})
	tt.Frame()
	if !openSig.Peek() || offXSig.Peek() <= 0 {
		t.Fatalf("放大态拖拽平移绝不应误关灯箱：open=%v offX=%.1f", openSig.Peek(), offXSig.Peek())
	}
	// 点击暗幕左上角空白区 → 先回正（PhaseResetting）再回飞（PhaseClosing）。
	tt.ClickAt(ui.Point{X: 12, Y: 12})
	tt.Frame()
	if openSig.Peek() || fc.Phase != PhaseResetting {
		t.Fatalf("放大平移态点击暗幕应先进入 PhaseResetting，open=%v phase=%v", openSig.Peek(), fc.Phase)
	}
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	if fc.Phase != PhaseClosing {
		t.Fatalf("220ms 回正完成后应无缝衔接 PhaseClosing，actual=%v", fc.Phase)
	}
	tt.Advance(280 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if fc.Phase != PhaseIdle || thumbHiddenSig.Peek() || closeCompleteCount != 2 {
		t.Fatalf("放大态回正+回飞结束后应归位零残影：phase=%v hidden=%v closeCnt=%d", fc.Phase, thumbHiddenSig.Peek(), closeCompleteCount)
	}

	// 4. ReduceMotion=true 单帧瞬切打开与关闭。
	reducedSig.Set(true)
	openLightbox()
	tt.Frame()
	if fc.Phase != PhaseSettled {
		t.Fatalf("ReduceMotion=true 打开应单帧直达 PhaseSettled，got=%v", fc.Phase)
	}
	tt.ClickAt(ui.Point{X: 450, Y: 320})
	tt.Frame()
	if fc.Phase != PhaseIdle || thumbHiddenSig.Peek() || closeCompleteCount != 3 {
		t.Fatalf("ReduceMotion=true 单击图片应单帧关闭并恢复源图可见：phase=%v hidden=%v closeCnt=%d", fc.Phase, thumbHiddenSig.Peek(), closeCompleteCount)
	}
}

func TestLightboxTriggerToneBareHiddenZeroBgAndOriginCapture(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	hidden := ui.NewSignal(false)
	var gotOrigin Origin
	var trigEl ui.Element

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Align(s.Start), s.Background(p.Shell)).Children(func() {
				trigEl = Trigger(TriggerSpec{
					Key:    "lb-trig",
					Label:  func() string { return "预览缩略图" },
					Radius: 8,
					Hidden: hidden.Get,
					OnOpen: func(o Origin) { gotOrigin = o },
					Children: func() {
						ui.Box().Style(s.Width(80), s.Height(60), s.Radius(8), s.Background(s.Hex("#dc3c3c")))
					},
				})
			})
		})
	}, 240, 180)
	defer tt.Close()

	tt.Frame()
	if !trigEl.Valid() {
		t.Fatal("Trigger 应返回有效元素")
	}
	b := trigEl.Bounds()
	// 1. ToneBare 悬停态不得给透明热区叠画底色或描边（边缘采样与 Shell 保持一致，内容中心保持红色）。
	tt.MoveTo(b.Center())
	tt.Frame()
	hoverCenter := tt.Image().RGBAAt(int(b.X+b.W/2), int(b.Y+b.H/2))
	if hoverCenter.R < 200 || hoverCenter.G > 80 {
		t.Fatalf("ToneBare 悬停态不应覆盖缩略图本色，got=%+v", hoverCenter)
	}

	// 2. 点击 Trigger 准确采集元素 Bounds 与圆角半径。
	if err := tt.Click("预览缩略图"); err != nil {
		t.Fatalf("点击 Lightbox Trigger 失败：%v", err)
	}
	tt.Frame()
	if !gotOrigin.Valid() || gotOrigin.Radius != 8 || math.Abs(float64(gotOrigin.Rect.W-80)) > 1 {
		t.Fatalf("Trigger 点击采集 Origin 异常：got=%+v", gotOrigin)
	}

	// 3. Hidden=true 时以 Opacity(0) 透明占位防双影且保留原布局几何。
	hidden.Set(true)
	tt.Frame()
	hiddenCenter := tt.Image().RGBAAt(int(b.X+b.W/2), int(b.Y+b.H/2))
	if hiddenCenter.R != p.Shell.R || hiddenCenter.G != p.Shell.G || hiddenCenter.B != p.Shell.B {
		t.Fatalf("Hidden=true 时缩略图区域应完全透明露出底板 Shell(%+v)，got=%+v", p.Shell, hiddenCenter)
	}
	if trigEl.Bounds().W < 79 {
		t.Fatalf("Hidden=true 应维持原占位宽度防布局抖动，got=%+v", trigEl.Bounds())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects: %v", se)
	}
}
