// fox_intro_frame.go 推进开场透明层的每一帧：等显卡就绪、建播放器、贴合首页座位、衔接真窗口，最后淡出收尾。
package foxintro

import (
	"fmt"
	"image"
	"log"
	"math"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/platform"
	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/engines/backdrop/foxintro"
)

// introOverlayRun 保存一次开场播放逐帧推进所需的状态，只在透明层的绘制回调里读写。
type introOverlayRun struct {
	c       *FoxIntroController
	planned FoxIntroLayout
	overlay *mygo.Window
	fade    *ui.Signal[float32]
	blank   [3]float32
	scale   float64

	player      *foxintro.Player
	warmedUp    bool
	seatApplied bool
	seat        FoxIntroSeatSnapshot
	targetLocal image.Rectangle
	settle      overlaySettleFox

	frames        int
	pacer         foxIntroPacer
	lastFrameAt   time.Time
	lastMousePoll time.Time
	lateHoldSince time.Time
	logStart      time.Time
	handoffAt     time.Time
	handoffSimSec float64

	accelWaitStart time.Time
	accelChecks    int
	accelWake      *time.Timer
}

func newIntroOverlayRun(c *FoxIntroController, planned FoxIntroLayout) *introOverlayRun {
	run := &introOverlayRun{c: c, planned: planned, blank: c.opts.BlankColor, scale: planned.Display.Scale}
	if run.blank == ([3]float32{}) {
		run.blank = foxintro.DefaultLightBlankColor()
		if c.opts.IsDark {
			run.blank = foxintro.DefaultDarkBlankColor()
		}
	}
	if run.scale <= 0 {
		run.scale = 2.0
	}
	return run
}

func (o *introOverlayRun) fallback(reason, errText string) {
	o.c.finish(FoxIntroResult{Fallback: true, Reason: reason, ErrText: errText}, true)
}

func (o *introOverlayRun) draw(p *ui.Painter, r ui.Rect) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("fox intro draw panic recovered: %v", rec)
			o.fallback("draw_panic", fmt.Sprint(rec))
		}
	}()
	c := o.c
	if !c.IsActive() {
		return
	}
	if o.player == nil && !o.preparePlayer(p) {
		return
	}
	// 在输出第一帧可见画面、变暗桌面之前先在 4×4 离屏画布预热全部 9 个着色器的 GPU PSO，
	// 本帧保持 100% 全透明且不推进时间线，确保正式首帧起即为流畅 60fps 且受首帧看门狗保护。
	if !o.warmedUp {
		o.player.Warmup(p)
		o.warmedUp = true
		p.AnimationFrame()
		return
	}
	o.applySeat()

	now := time.Now()
	dtMS, hold := o.frameDelta(now)
	o.pollMouse(now)
	hold = o.dissolveIntoMainWindow() || hold
	if !o.player.CanAdvance() {
		if o.lateHoldSince.IsZero() {
			o.lateHoldSince = now
		} else if now.Sub(o.lateHoldSince) > c.opts.PrepareTimeout {
			o.fallback("late_shaders_not_ready", "")
			return
		}
		hold = true
	}
	if hold || (c.handedOff.Load() && !c.mainRevealed.Load()) {
		o.drawHeldFrame(p, r)
		return
	}
	o.drawMovingFrame(p, r, now, dtMS)
}

// preparePlayer 等显卡就绪并创建播放器；返回 false 表示这一帧不能播（还在等，或已经退回普通启动）。
func (o *introOverlayRun) preparePlayer(p *ui.Painter) bool {
	opts := o.c.opts
	if opts.ForceNoAccel {
		log.Printf("fox intro disabled: GPU acceleration unavailable (forced)")
		o.fallback("no_gpu_acceleration", "")
		return false
	}
	if !o.waitAcceleration(p) {
		return false
	}
	if opts.FollowSystemReduceMotion && p.ReduceMotion() {
		log.Printf("fox intro disabled: system reduce motion enabled")
		o.fallback("reduce_motion", "")
		return false
	}
	actualLayer := rectFromMyGo(o.overlay.Bounds())
	if actualLayer.Empty() {
		actualLayer = o.planned.LayerRect
	}
	actualMain := windowContentOrOuterRect(opts.MainWindow)
	adapted := AdaptFoxIntroLayoutToActualBounds(o.planned, actualLayer, actualMain)
	o.c.result.ActualLayer = rectToArr4(actualLayer)
	o.c.result.MainBounds = rectToArr4(actualMain)
	o.c.result.TargetWindowLocal = rectToArr4(adapted.TargetWindowLocal)
	if !adapted.Playable {
		log.Printf("fox intro aborted after bounds check: reason=%s layer=%v main=%v", adapted.Reason, actualLayer, actualMain)
		o.fallback(adapted.Reason, "")
		return false
	}
	pl, err := opts.PlayerFactory(o.playerConfig(adapted))
	if err != nil {
		log.Printf("fox intro player init failed: %v", err)
		o.fallback("shader_init_failed", err.Error())
		return false
	}
	o.player, o.targetLocal = pl, adapted.TargetWindowLocal
	o.c.player = pl
	return true
}

// waitAcceleration 区分「显卡还在准备」与「真的没有硬件加速」：MyGo 首帧异步准备 GPU Surface，
// 期间 p.Accelerated() 短暂返回 false 并在就绪后回调重绘；个别显卡驱动首次建设备接近一秒，所以给足宽限期。
func (o *introOverlayRun) waitAcceleration(p *ui.Painter) bool {
	stopWake := func() {
		if o.accelWake != nil {
			o.accelWake.Stop()
			o.accelWake = nil
		}
	}
	if p.Accelerated() {
		stopWake()
		return true
	}
	if o.accelWaitStart.IsZero() {
		c := o.c
		o.accelWaitStart = time.Now()
		o.accelWake = time.AfterFunc(foxIntroAccelGrace+20*time.Millisecond, func() {
			if !c.IsActive() || c.firstPainted.Load() {
				return
			}
			if ov := c.overlay.Load(); ov != nil && !ov.IsDestroyed() {
				ov.Update(func() {})
			}
		})
	}
	o.accelChecks++
	if waited := time.Since(o.accelWaitStart); waited >= foxIntroAccelGrace {
		stopWake()
		log.Printf("fox intro disabled: GPU acceleration unavailable after %v (%d checks)", waited, o.accelChecks)
		o.fallback("no_gpu_acceleration", "")
		return false
	}
	p.AnimationFrame()
	return false
}

func (o *introOverlayRun) playerConfig(adapted FoxIntroLayout) foxintro.PlayerConfig {
	target := adapted.TargetWindowLocal
	targetW, targetH := float64(target.Dx()), float64(target.Dy())
	return foxintro.PlayerConfig{
		LogicalW:       float64(adapted.LayerRect.Dx()),
		LogicalH:       float64(adapted.LayerRect.Dy()),
		GroundPt:       adapted.GroundPt,
		TargetWindowPt: [4]float64{float64(target.Min.X), float64(target.Min.Y), targetW, targetH},
		LandingCellPt:  pixelfox.DefaultCellSize,
		BlankColor:     o.blank,
		WindowVisual:   introWindowVisual(o.c.opts, targetW, targetH),
		Radius:         10,
		Quality: foxintro.QualityConfig{
			InitialScale:    o.scale,
			InitialFoxScale: defaultFoxIntroInitFoxScale,
		},
	}
}

// introWindowVisual 按真窗口的红绿灯位置配置开场里的窗口外观，换成真窗口时按钮不会跳。
func introWindowVisual(opts FoxIntroStartOptions, targetW, targetH float64) foxintro.WindowVisualConfig {
	visual := foxintro.DefaultWindowVisualConfig(!opts.IsDark, targetW, targetH)
	if runtime.GOOS == "windows" {
		visual.TrafficLights.WindowsStyle = true
		return visual
	}
	if opts.MainWindow == nil || targetW <= 0 || targetH <= 0 {
		return visual
	}
	tl, ok := platform.QueryWindowTrafficLights(opts.MainWindow.NativeHandle())
	if !ok || !tl.Valid {
		return visual
	}
	visual.TrafficLights.Enabled = true
	visual.TrafficLights.WindowsStyle = false
	for i := range visual.TrafficLights.CenterXNorm {
		visual.TrafficLights.CenterXNorm[i] = float32(tl.CenterX[i] / targetW)
	}
	visual.TrafficLights.CenterYNorm = float32(tl.CenterY / targetH)
	visual.TrafficLights.RadiusNormH = float32(tl.Radius / targetH)
	return visual
}

func (o *introOverlayRun) applySeat() {
	snap := o.c.seatSnap.Swap(nil)
	if snap == nil {
		return
	}
	o.player.SetMainLeftPt(snap.MainLeftPt)
	if !snap.Valid {
		return
	}
	o.player.SetSeatWindowPt(snap.SeatXPt, snap.SeatYPt, snap.CellPt)
	o.player.SetFeatherPt(snap.LogoPt, snap.Logo)
	o.seatApplied, o.seat = true, *snap
	res := &o.c.result
	res.SeatAligned = true
	res.SeatXPt, res.SeatYPt, res.SeatCellPt = snap.SeatXPt, snap.SeatYPt, snap.CellPt
}

// frameDelta 返回这一帧要推进的毫秒数；第二个返回值为 true 时画面停住不推进。
func (o *introOverlayRun) frameDelta(now time.Time) (float64, bool) {
	dtMS := 16.6667
	if !o.lastFrameAt.IsZero() {
		dtMS = o.pacer.step(float64(now.Sub(o.lastFrameAt).Microseconds()) / 1000.0)
	}
	o.lastFrameAt = now
	override := o.c.opts.FrameStepOverride
	if override == nil {
		return dtMS, false
	}
	overrideMS, hold := override(o.player.Scene().Time(), o.c.handedOff.Load())
	if overrideMS > 0 {
		dtMS = overrideMS
	}
	return dtMS, hold
}

func (o *introOverlayRun) pollMouse(now time.Time) {
	if !o.lastMousePoll.IsZero() && now.Sub(o.lastMousePoll) < foxIntroMousePollInterval {
		return
	}
	o.lastMousePoll = now
	cur, wb := mygo.Screen.CursorScreenPoint(), o.overlay.Bounds()
	o.player.SetMouseScreen(float64(cur.X), float64(cur.Y), float64(wb.X), float64(wb.Y))
}

// dissolveIntoMainWindow 在界面对焦到 100% 匹配真首页底色与布局后（12.582s），让真主窗口在透明层正下方无焦点就位（此时首页狐狸仍受抑制）；
// 待底层 GPU 首帧提交后，在 12.595s..12.660s 将透明层玻璃窗口与投影平滑溶解至 0，使真实 GPU 主窗口在落地前无缝接管，
// 消除 CPU 截图与 GPU 窗口（交通灯/圆角/字形抗锯齿）在交接淡出期的色差，且避免透明层内底图与落地狐狸双层半透明重影。
// 返回 true 表示真窗口还没准备好，这一帧要停住等它。
func (o *introOverlayRun) dissolveIntoMainWindow() (hold bool) {
	c, t := o.c, o.player.Scene().Time()
	if !c.handedOff.Load() {
		if t >= foxIntroPreShowMainSec && c.mainPreShown.CompareAndSwap(false, true) {
			c.preShowMainWindowBehindOverlay()
		}
		hold = c.mainPreShown.Load() && !c.mainSurfaceReady.Load() && t >= foxIntroWinDissolveEndSec-0.02
	}
	if !c.mainSurfaceReady.Load() || t <= foxIntroWinDissolveStartSec {
		return hold
	}
	u := min((t-foxIntroWinDissolveStartSec)/(foxIntroWinDissolveEndSec-foxIntroWinDissolveStartSec), 1)
	o.player.SetWindowAlpha(1 - u*u*(3-2*u))
	return hold
}

// drawHeldFrame 重画当前画面而不推进时间，用于等真窗口就位。
func (o *introOverlayRun) drawHeldFrame(p *ui.Painter, r ui.Rect) {
	if !o.beforeRender() {
		return
	}
	o.player.Render(p, r, o.c.uiBitmap.Load())
	o.c.markFirstFrame()
	o.settle.draw(p, o.c.opts.IsDark)
	o.reportFrame(o.player.Scene().Time(), o.c.handedOff.Load() && o.c.mainRevealed.Load(), o.fade.Peek())
	p.AnimationFrame()
}

func (o *introOverlayRun) drawMovingFrame(p *ui.Painter, r ui.Rect, now time.Time, dtMS float64) {
	c := o.c
	prevT := o.player.Scene().Time()
	dtMS, landing := o.clampToLanding(prevT, dtMS)
	if !o.beforeRender() {
		return
	}
	drawStart := time.Now()
	if dtMS > 0 {
		o.player.AdvanceAndRender(p, r, dtMS, c.uiBitmap.Load())
	} else {
		o.player.Render(p, r, c.uiBitmap.Load())
	}
	o.logFrame(now, dtMS, float64(time.Since(drawStart).Microseconds())/1000.0)
	o.c.markFirstFrame()

	curT := o.player.Scene().Time()
	o.drawSettleFox(p, prevT, curT, dtMS)
	o.frames++
	c.result.Frames = o.frames
	c.result.FinalTimeSec = curT
	if (landing || curT >= foxintro.LandTimeSec) && c.handedOff.CompareAndSwap(false, true) {
		o.handoffAt, o.handoffSimSec = now, 0
		c.result.HandoffDone = true
		c.triggerMainWindowHandoff()
	}

	fade := float32(1)
	if c.handedOff.Load() && c.mainRevealed.Load() {
		fade = o.fadeAfterHandoff(now, dtMS)
		if fade < 1 {
			o.fade.Set(fade)
		}
		if fade <= 0 {
			o.reportFrame(curT, true, 0)
			c.finish(FoxIntroResult{Completed: true}, false)
			return
		}
	} else if !c.handedOff.Load() && curT >= c.opts.DurationSec {
		c.triggerMainWindowHandoff()
		c.finish(FoxIntroResult{Completed: true}, false)
		return
	}
	o.reportFrame(curT, c.handedOff.Load() && c.mainRevealed.Load(), fade)
	p.AnimationFrame()
}

// clampToLanding 在即将跨过落地时刻时先钳位到落地末帧（此时落地狐狸已稳停在静坐姿态），再触发底层主窗显现。
func (o *introOverlayRun) clampToLanding(prevT, dtMS float64) (float64, bool) {
	const preLandEps = 0.002
	if o.c.handedOff.Load() || prevT+dtMS/1000.0 < foxintro.LandTimeSec {
		return dtMS, false
	}
	if prevT < foxintro.LandTimeSec-preLandEps {
		return (foxintro.LandTimeSec - preLandEps - prevT) * 1000.0, true
	}
	return 0, true
}

// drawSettleFox 在落地前后用首页同款像素狐狸接替 3D 狐狸，保证交接到真首页时一个像素都不跳。
func (o *introOverlayRun) drawSettleFox(p *ui.Painter, prevT, curT, dtMS float64) {
	startT := foxintro.LandTimeSec - foxintro.HandoffSettleLeadSec
	if !o.seatApplied || curT < startT {
		return
	}
	switch {
	case !o.settle.started:
		o.settle.start(o.seat, o.scale, o.targetLocal)
		if curT > startT {
			o.settle.step(curT - startT)
		}
	case dtMS > 0:
		stepSec := curT - prevT
		if stepSec <= 0 {
			stepSec = dtMS / 1000.0
		}
		o.settle.step(stepSec)
	}
	o.settle.draw(p, o.c.opts.IsDark)
}

// fadeAfterHandoff 返回交接后透明层的不透明度：先停留片刻再匀速淡出，0 表示淡完。
func (o *introOverlayRun) fadeAfterHandoff(now time.Time, dtMS float64) float32 {
	opts := o.c.opts
	elapsed := now.Sub(o.handoffAt).Seconds()
	if opts.FrameStepOverride != nil {
		o.handoffSimSec += dtMS / 1000.0
		elapsed = o.handoffSimSec
	}
	if elapsed < opts.HandoffHoldSec {
		return 1
	}
	return float32(1 - min((elapsed-opts.HandoffHoldSec)/math.Max(opts.FadeOutSec, 0.05), 1))
}

func (o *introOverlayRun) beforeRender() bool {
	if hook := o.c.opts.OnBeforeRender; hook != nil {
		hook(o.frames)
	}
	return o.c.IsActive()
}

func (o *introOverlayRun) logFrame(now time.Time, dtMS, drawCPUMS float64) {
	if o.c.opts.FrameLogPath == "" {
		return
	}
	if o.logStart.IsZero() {
		o.logStart = now
	}
	elapsedMS := float64(now.Sub(o.logStart).Microseconds()) / 1000.0
	q := o.player.Quality()
	o.c.frameLogLines = append(o.c.frameLogLines,
		fmt.Sprintf("F %.1f %.2f %.3f %.3f %.2f", elapsedMS, dtMS, o.player.Scene().Time(), q.FoxScale(), q.Scale()),
		fmt.Sprintf("D %.2f", drawCPUMS),
	)
}

// reportFrame 把这一帧的进度与几何交给诊断钩子；没有钩子时不做任何计算。
func (o *introOverlayRun) reportFrame(timeSec float64, handoffDone bool, fade float32) {
	hook := o.c.opts.OnFrameTick
	if hook == nil {
		return
	}
	info := FoxIntroFrameInfo{
		Frame:       o.frames,
		TimeSec:     timeSec,
		HandoffDone: handoffDone,
		FadeAlpha:   fade,
		OverlayRect: rectFromMyGo(o.overlay.Bounds()),
		MainRect:    windowContentOrOuterRect(o.c.opts.MainWindow),
		UICaptured:  o.c.uiBitmap.Load() != nil,
		SeatAligned: o.seatApplied,
	}
	scale := o.player.Quality().Scale()
	if scale <= 0 {
		scale = o.scale
	}
	sc := o.player.Scene().Frame().CompSc
	for i, v := range sc.Win {
		info.WinRectPt[i] = float64(v) / scale
	}
	for i := range info.RipplesPt {
		rip := sc.Rip[i*4 : i*4+4]
		info.RipplesPt[i] = [4]float64{float64(rip[0]) / scale, float64(rip[1]) / scale, float64(rip[2]), float64(rip[3])}
	}
	info.WinA = float64(sc.WinA)
	hook(info)
}
