// image_flight_test.go 回归验证通用 L2 共享元素图片飞行组件 ImageFlight：
//  1. 真实像素轨迹：open 展开与 close 回飞在起点、中段、终点的像素边界单调逼近且结束后卸载画布（0fps）；
//  2. 中途折返：open 进行中立即切 close 从实时视觉宽度平滑折返，绝不跳到终点再回飞；
//  3. 延迟目标矩形：open 启动后次帧补齐 To 矩形能自动 SetTarget 并完成过渡；
//  4. seenPart 滚动视口裁切、完全滚出视口降级淡出、缺失目标矩形超时防空转与 ReduceMotion 瞬切；
//  5. 全链路零 Untracked、零 OwnedWrites、零 StaticEffects（含静态 theme.With 与全静态入参）。
package lightbox

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func redPixelBounds(img *image.RGBA) (rect image.Rectangle, count int) {
	if img == nil {
		return image.Rectangle{}, 0
	}
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R >= 180 && c.G <= 95 && c.B <= 95 {
				count++
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}
	if count == 0 {
		return image.Rectangle{}, 0
	}
	return image.Rect(minX, minY, maxX, maxY), count
}

func TestImageFlightOpenMidReverseCloseAndPixelTrajectory(t *testing.T) {
	bmp := makeSolidTestBitmap(t, 240, 180, color.RGBA{R: 225, G: 55, B: 55, A: 255})
	pal := theme.Compute(false, theme.AccentBlue, 0.5)

	tileRect := ui.Rect{X: 40, Y: 440, W: 120, H: 90}
	stageRect := ui.Rect{X: 200, Y: 80, W: 480, H: 360}

	phaseSig := ui.NewSignal(ImageFlightPhaseIdle)
	fkeySig := ui.NewSignal("img-1")
	fromSig := ui.NewSignal(tileRect)
	toSig := ui.NewSignal(stageRect)
	var settled []string

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell)).Children(func() {
				ImageFlight(ImageFlightSpec{
					Key:       "test-flight",
					Phase:     phaseSig.Get,
					FlightKey: fkeySig.Get,
					Source:    func() ui.ImageSource { return bmp },
					From:      fromSig.Get,
					To:        toSig.Get,
					Overlay:   true,
					ZIndex:    4,
					OnSettled: func(phase string) {
						settled = append(settled, phase)
					},
				})
			})
		})
	}, 900, 640)
	defer tt.Close()

	// 1. 空闲态画布未挂载，屏上零红色像素。
	tt.Frame()
	if _, cnt := redPixelBounds(tt.Image()); cnt != 0 {
		t.Fatalf("空闲态不应绘制任何飞行像素，got=%d", cnt)
	}

	// 2. open 展开：首帧在缩略图位置，中段平滑放大移向舞台，结束后卸载画布并回调 OnSettled("open")。
	phaseSig.Set(ImageFlightPhaseOpen)
	tt.Frame()
	startBox, startCnt := redPixelBounds(tt.Image())
	if startCnt == 0 || math.Abs(float64(startBox.Dx()-120)) > 8 || startBox.Min.Y < 430 {
		t.Fatalf("展开首帧像素应位于缩略图起飞区域：box=%v cnt=%d", startBox, startCnt)
	}

	// 次帧定锚后推进 32ms（SatinOpen 缓出曲线前段加速明显，32ms 处清晰位于起止矩形之间）。
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	tt.Advance(32 * time.Millisecond)
	tt.Frame()
	midBox, midCnt := redPixelBounds(tt.Image())
	if midCnt == 0 || midBox.Dx() <= 180 || midBox.Dx() >= 460 || midBox.Min.Y >= 400 || midBox.Min.Y <= 85 {
		t.Fatalf("展开中段像素应平滑放大并向舞台中心移动：box=%v cnt=%d", midBox, midCnt)
	}

	// 推进至 320ms 以后：落定回调触发一次，随后同帧卸载画布（零残影、0fps）。
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if len(settled) != 1 || settled[0] != ImageFlightPhaseOpen {
		t.Fatalf("展开完成后应精确回调一次 open，got=%v", settled)
	}
	if _, afterCnt := redPixelBounds(tt.Image()); afterCnt != 0 {
		t.Fatalf("展开落定后应卸载飞行画布释放渲染开销，got red pixels=%d", afterCnt)
	}

	// 3. close 回飞：从舞台飞回缩略图，中段收拢，260ms 后卸载并回调 OnSettled("close")。
	fromSig.Set(stageRect)
	toSig.Set(tileRect)
	phaseSig.Set(ImageFlightPhaseClose)
	tt.Frame()
	tt.Advance(130 * time.Millisecond)
	tt.Frame()
	closeMidBox, closeMidCnt := redPixelBounds(tt.Image())
	if closeMidCnt == 0 || closeMidBox.Dx() <= 125 || closeMidBox.Dx() >= 470 {
		t.Fatalf("回飞中段像素应从舞台向缩略图收拢：box=%v cnt=%d", closeMidBox, closeMidCnt)
	}
	tt.Advance(180 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if len(settled) != 2 || settled[1] != ImageFlightPhaseClose {
		t.Fatalf("回飞完成后应精确回调一次 close，got=%v", settled)
	}
	if _, afterCloseCnt := redPixelBounds(tt.Image()); afterCloseCnt != 0 {
		t.Fatalf("回飞结束后应卸载飞行画布，got red pixels=%d", afterCloseCnt)
	}

	// 4. 展开中途折返：open 推进约 32ms 后立刻切 close，起点须衔接实时宽度，绝不跳回 480。
	fromSig.Set(tileRect)
	toSig.Set(stageRect)
	fkeySig.Set("img-2")
	phaseSig.Set(ImageFlightPhaseOpen)
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	tt.Advance(32 * time.Millisecond)
	tt.Frame()
	revBeforeBox, revBeforeCnt := redPixelBounds(tt.Image())
	if revBeforeCnt == 0 || revBeforeBox.Dx() <= 140 || revBeforeBox.Dx() >= 460 {
		t.Fatalf("折返前应处于展开中段：box=%v cnt=%d", revBeforeBox, revBeforeCnt)
	}

	toSig.Set(tileRect)
	phaseSig.Set(ImageFlightPhaseClose)
	tt.Frame()
	revStartBox, revStartCnt := redPixelBounds(tt.Image())
	// tt.Frame() 推进一帧后应立刻从实时宽度（revBeforeBox）向缩略图回缩，绝不能跳回终点（480）或瞬回起点（120）。
	if revStartCnt == 0 || revStartBox.Dx() >= revBeforeBox.Dx() || revStartBox.Dx() <= 240 {
		t.Fatalf("中途折返首帧应从实时宽度（%d）平滑回缩，绝不能跳到终点（480）或起点（120）：got=%v", revBeforeBox.Dx(), revStartBox)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if len(settled) != 3 || settled[2] != ImageFlightPhaseClose {
		t.Fatalf("中途折返结束后应回调 close，got=%v", settled)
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

func TestImageFlightDeferredTargetClipOffscreenTimeoutAndReduceMotion(t *testing.T) {
	bmp := makeSolidTestBitmap(t, 200, 150, color.RGBA{R: 225, G: 55, B: 55, A: 255})
	pal := theme.Compute(false, theme.AccentBlue, 0.5)

	phaseSig := ui.NewSignal(ImageFlightPhaseIdle)
	fkeySig := ui.NewSignal("seq-1")
	fromSig := ui.NewSignal(ui.Rect{X: 40, Y: 80, W: 120, H: 100})
	toSig := ui.NewSignal(ui.Rect{})
	clipSig := ui.NewSignal(ui.Rect{X: 0, Y: 120, W: 800, H: 400})
	reducedSig := ui.NewSignal(false)
	var settled []string

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell)).Children(func() {
				ImageFlight(ImageFlightSpec{
					Key:          "test-flight-edge",
					Phase:        phaseSig.Get,
					FlightKey:    fkeySig.Get,
					Source:       func() ui.ImageSource { return bmp },
					From:         fromSig.Get,
					To:           toSig.Get,
					ClipViewport: clipSig.Get,
					Reduced:      reducedSig.Get,
					Overlay:      false,
					OnSettled: func(phase string) {
						settled = append(settled, phase)
					},
				})
			})
		})
	}, 800, 600)
	defer tt.Close()
	tt.Frame()

	// 1. 延迟目标矩形 + seenPart 裁切：open 启动时 To 为空，次帧送入 To，首帧起飞像素顶边应被 ClipViewport(Y=120) 裁切。
	phaseSig.Set(ImageFlightPhaseOpen)
	tt.Frame()
	if _, cnt := redPixelBounds(tt.Image()); cnt != 0 {
		t.Fatalf("To 尚未到达前不应误绘错误目标矩形，got cnt=%d", cnt)
	}
	toSig.Set(ui.Rect{X: 180, Y: 90, W: 400, H: 300})
	tt.Frame()
	clippedBox, clippedCnt := redPixelBounds(tt.Image())
	if clippedCnt == 0 || clippedBox.Min.Y < 118 {
		t.Fatalf("部分滚出顶部的源图首帧起飞应保留 seenPart 裁切（Min.Y>=120），got box=%v cnt=%d", clippedBox, clippedCnt)
	}
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	tt.Advance(360 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if len(settled) != 1 || settled[0] != ImageFlightPhaseOpen {
		t.Fatalf("延迟目标矩形补齐后应正常落定 open，got=%v", settled)
	}

	// 2. 完全滚出视口的目标矩形回飞：自动降级原地淡出并在 ~200ms 后回调 close。
	fromSig.Set(ui.Rect{X: 180, Y: 90, W: 400, H: 300})
	toSig.Set(ui.Rect{X: 40, Y: 580, W: 120, H: 100}) // 完全位于 ClipViewport(Y=120..520) 下方
	phaseSig.Set(ImageFlightPhaseClose)
	tt.Frame()
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if len(settled) != 2 || settled[1] != ImageFlightPhaseClose {
		t.Fatalf("目标滚出视口时降级淡出应正常结束并回调 close，got=%v", settled)
	}

	// 3. 缺失 To 超时防空转：To 始终为空时超过 320ms 自动收口，避免无限动画循环。
	fromSig.Set(ui.Rect{X: 40, Y: 200, W: 120, H: 90})
	toSig.Set(ui.Rect{})
	fkeySig.Set("seq-timeout")
	phaseSig.Set(ImageFlightPhaseOpen)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if len(settled) != 3 || settled[2] != ImageFlightPhaseOpen {
		t.Fatalf("To 长期缺失时应触发超时保护主动收口，got=%v", settled)
	}

	// 4. ReduceMotion=true 瞬切：不绘制飞行像素，直接触发 OnSettled。
	reducedSig.Set(true)
	toSig.Set(ui.Rect{X: 180, Y: 90, W: 400, H: 300})
	fkeySig.Set("seq-reduced")
	phaseSig.Set(ImageFlightPhaseOpen)
	tt.Frame()
	tt.Frame()
	if _, cnt := redPixelBounds(tt.Image()); cnt != 0 {
		t.Fatalf("ReduceMotion=true 不应播放飞行帧，got cnt=%d", cnt)
	}
	if len(settled) != 4 || settled[3] != ImageFlightPhaseOpen {
		t.Fatalf("ReduceMotion=true 应瞬切回调 open，got=%v", settled)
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

func TestImageFlightStaticPropsZeroStaticEffects(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ImageFlight(ImageFlightSpec{
					Key:   "static-flight",
					Phase: func() string { return ImageFlightPhaseIdle },
				})
			})
		})
	}, 320, 240)
	defer tt.Close()

	tt.Frame()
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

func TestImageFlightConditionalMountSameFrameTarget(t *testing.T) {
	bmp := makeSolidTestBitmap(t, 200, 150, color.RGBA{R: 225, G: 55, B: 55, A: 255})
	pal := theme.Compute(false, theme.AccentBlue, 0.5)

	mountedSig := ui.NewSignal(false)
	fromSig := ui.NewSignal(ui.Rect{X: 40, Y: 400, W: 100, H: 80})
	toSig := ui.NewSignal(ui.Rect{})
	var settled []string

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell)).Children(func() {
				ui.Show(mountedSig.Get, func() {
					ImageFlight(ImageFlightSpec{
						Key:     "cond-mount-flight",
						Phase:   func() string { return ImageFlightPhaseOpen },
						Source:  func() ui.ImageSource { return bmp },
						From:    fromSig.Get,
						To:      toSig.Get,
						Overlay: true,
						OnSettled: func(phase string) {
							settled = append(settled, phase)
						},
					})
				})
			})
		})
	}, 800, 600)
	defer tt.Close()

	tt.Frame()

	// 条件挂载直接以 phase="open" 入场，并在首帧 c.Post 执行前同帧补入 toRect：
	// postStart 必须读取 latestKey 而非挂载瞬间空 toRect 的旧快照。
	mountedSig.Set(true)
	toSig.Set(ui.Rect{X: 200, Y: 90, W: 400, H: 300})
	tt.Frame()
	tt.Frame()
	if _, cnt := redPixelBounds(tt.Image()); cnt == 0 {
		t.Fatal("条件挂载同帧补齐 toRect 后应立即启动绘制，不应丢失目标矩形")
	}

	tt.Advance(32 * time.Millisecond)
	tt.Frame()
	midBox, midCnt := redPixelBounds(tt.Image())
	if midCnt == 0 || midBox.Dx() <= 140 {
		t.Fatalf("条件挂载飞图应推进至起止矩形之间：box=%v cnt=%d", midBox, midCnt)
	}

	tt.Advance(340 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if len(settled) != 1 || settled[0] != ImageFlightPhaseOpen {
		t.Fatalf("条件挂载飞图结束后应回调一次 open，got=%v", settled)
	}
	if _, afterCnt := redPixelBounds(tt.Image()); afterCnt != 0 {
		t.Fatalf("落定后应卸载画布，got red pixels=%d", afterCnt)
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
