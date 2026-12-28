// controller.go 实现共享 Satin 视频播放器的主线程零锁响应式控制器（Controller）。
package videoplayer

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
)

// Controller 独占单个视频视图的主线程响应式状态机（零互斥锁），
// 弥合 MyGo VideoPlayer 非响应式 getter（Muted/Volume/Rate/Loop）与 250ms 位置发布节拍。
type Controller struct {
	vp                *ui.VideoPlayer
	ctx               *ui.Context
	title             string
	mode              Mode
	standaloneFS      bool
	lightboxMode      bool
	poster            *ui.Bitmap
	naturalW          int
	naturalH          int
	openFlightStarted bool
	readReduced       func() bool
	textFn            TextFunc
	errDetailFn       func() string
	onRetry           func()
	onOpenExt         func()
	onOpenPreview     func(pos time.Duration)
	onPosition        func(pos time.Duration)
	onCloseFS         func(pos time.Duration)
	pendingSeek       time.Duration
	pendingPlay       bool
	alive             bool

	mutedSig          *ui.Signal[bool]
	volumeSig         *ui.Signal[float64]
	lastNonZeroVol    float64
	rateSig           *ui.Signal[float64]
	loopSig           *ui.Signal[bool]
	fullscreenSig     *ui.Signal[bool]
	fsMountedSig      *ui.Signal[bool]
	expandedSig       *ui.Signal[bool]
	fsOriginSig       *ui.Signal[FlightOrigin]
	fsFlightAnim      *ui.Animated
	fsBackdropAnim    *ui.Animated
	hoverCtrlSig      *ui.Signal[bool]
	hoverVolSig       *ui.Signal[bool]
	focusVolSig       *ui.Signal[bool]
	scrubbingSig      *ui.Signal[bool]
	volDraggingSig    *ui.Signal[bool]
	idleSig           *ui.Signal[bool]
	bufferingShownSig *ui.Signal[bool]
	hudTextSig        *ui.Signal[string]
	hudVisibleSig     *ui.Signal[bool]
	hoverTimeSig      *ui.Signal[time.Duration]
	hoverFracSig      *ui.Signal[float64]
	scrubHoverSig     *ui.Signal[bool]
	displayPosSig     *ui.Signal[time.Duration]
	durSig            *ui.Signal[time.Duration]
	playingSig        *ui.Signal[bool]

	isPlayingMemo  *ui.Memo[bool]
	videoReadyMemo *ui.Memo[bool]
	loadingMemo    *ui.Memo[bool]
	hasErrMemo     *ui.Memo[bool]
	errTextMemo    *ui.Memo[string]
	timeTextMemo   *ui.Memo[string]

	anchorPos      time.Duration
	anchorAt       time.Time
	seekAnimActive bool
	seekAnimFrom   time.Duration
	seekAnimTo     time.Duration
	seekAnimAt     time.Time
	lastSeekSentAt time.Time
	scrubDown      bool
	scrubDownX     float32
	scrubTarget    time.Duration
	frameLoop      *ui.FrameLoop
	inlineRoot     ui.Element

	cancelIdle      func()
	cancelHud       func()
	cancelBuf       func()
	cancelFsUnmount func()
}

type controllerFSInit struct {
	standaloneFS bool
	lightboxMode bool
	origin       FlightOrigin
	onCloseFS    func(pos time.Duration)
}

// NewController 创建视频播放器控制器实例，供视图组件与单测使用。
func NewController(opts Options) *Controller {
	return newController(opts, controllerFSInit{
		lightboxMode: opts.Mode == ModeInline,
	})
}

func newController(opts Options, fsInit controllerFSInit) *Controller {
	vp := opts.Player
	initVol, initMuted, initRate, initLoop := DefaultVolume, false, 1.0, false
	var initPos, initDur time.Duration
	initPlaying := false
	if vp != nil {
		initVol = clampVolume(vp.Volume())
		initMuted = vp.Muted()
		if r := vp.Rate(); r > 0 {
			initRate = r
		}
		initLoop = vp.Loop()
		// 在构建体初始化期间通过 ui.Untrack 读取播放器信号，避免产生 Untracked 诊断。
		initPos = max(time.Duration(0), ui.Untrack(vp.Position))
		initDur = max(time.Duration(0), ui.Untrack(vp.Duration))
		initPlaying = ui.Untrack(vp.IsPlaying)
	}
	lastNZ := initVol
	if lastNZ <= 0.001 {
		lastNZ = DefaultVolume
	}
	var poster *ui.Bitmap
	natW, natH := opts.NaturalWidth, opts.NaturalHeight
	if opts.Poster != nil {
		if pw, ph := opts.Poster.Size(); pw > 0 && ph > 0 {
			poster = opts.Poster
			if natW <= 0 || natH <= 0 {
				natW, natH = pw, ph
			}
		}
	}
	ctrl := &Controller{
		vp:                vp,
		title:             opts.Title,
		mode:              opts.Mode,
		standaloneFS:      fsInit.standaloneFS,
		lightboxMode:      fsInit.lightboxMode,
		poster:            poster,
		naturalW:          natW,
		naturalH:          natH,
		readReduced:       opts.Reduced,
		textFn:            opts.Text,
		errDetailFn:       opts.ErrorDetail,
		onRetry:           opts.OnRetry,
		onOpenExt:         opts.OnOpenExternal,
		onOpenPreview:     opts.OnOpenPreview,
		onPosition:        opts.OnPosition,
		onCloseFS:         fsInit.onCloseFS,
		pendingSeek:       max(time.Duration(0), opts.InitialSeek),
		pendingPlay:       opts.AutoPlay,
		alive:             true,
		mutedSig:          ui.NewSignal(initMuted),
		volumeSig:         ui.NewSignal(initVol),
		lastNonZeroVol:    lastNZ,
		rateSig:           ui.NewSignal(initRate),
		loopSig:           ui.NewSignal(initLoop),
		fullscreenSig:     ui.NewSignal(fsInit.standaloneFS),
		fsMountedSig:      ui.NewSignal(fsInit.standaloneFS),
		expandedSig:       ui.NewSignal(false),
		fsOriginSig:       ui.NewSignal(fsInit.origin),
		hoverCtrlSig:      ui.NewSignal(false),
		hoverVolSig:       ui.NewSignal(false),
		focusVolSig:       ui.NewSignal(false),
		scrubbingSig:      ui.NewSignal(false),
		volDraggingSig:    ui.NewSignal(false),
		idleSig:           ui.NewSignal(false),
		bufferingShownSig: ui.NewSignal(false),
		hudTextSig:        ui.NewSignal(""),
		hudVisibleSig:     ui.NewSignal(false),
		hoverTimeSig:      ui.NewSignal(time.Duration(0)),
		hoverFracSig:      ui.NewSignal(0.0),
		scrubHoverSig:     ui.NewSignal(false),
		displayPosSig:     ui.NewSignal(initPos),
		durSig:            ui.NewSignal(initDur),
		playingSig:        ui.NewSignal(initPlaying),
		anchorPos:         initPos,
	}
	ctrl.initMemos()
	return ctrl
}

func (ctrl *Controller) initMemos() {
	ctrl.isPlayingMemo = ui.NewMemo(func() bool {
		return ctrl.vp != nil && ctrl.vp.IsPlaying()
	})
	ctrl.videoReadyMemo = ui.NewMemo(func() bool {
		return ctrl.vp != nil && ctrl.vp.Ready()
	})
	ctrl.loadingMemo = ui.NewMemo(func() bool {
		return ctrl.vp != nil && ((!ctrl.vp.Ready() && ctrl.vp.Err() == nil) || ctrl.vp.Buffering())
	})
	ctrl.hasErrMemo = ui.NewMemo(func() bool {
		return ctrl.vp != nil && ctrl.vp.Err() != nil
	})
	ctrl.errTextMemo = ui.NewMemo(func() string {
		if ctrl.vp != nil {
			if err := ctrl.vp.Err(); err != nil {
				return err.Error()
			}
		}
		if ctrl.errDetailFn != nil {
			return ctrl.errDetailFn()
		}
		return ""
	})
	ctrl.timeTextMemo = ui.NewMemo(func() string {
		return FormatDuration(ctrl.displayPosSig.Get()) + " / " + FormatDuration(ctrl.durSig.Get())
	})
}

func (ctrl *Controller) text(key TextKey) string {
	if ctrl.textFn != nil {
		if s := ctrl.textFn(key); s != "" {
			return s
		}
	}
	return defaultText(key)
}

func (ctrl *Controller) textReader(key TextKey) func() string {
	return func() string { return ctrl.text(key) }
}

func (ctrl *Controller) now() time.Time {
	if ctrl.ctx != nil {
		return ctrl.ctx.Now()
	}
	return time.Now()
}

func (ctrl *Controller) isReduced() bool {
	return ctrl.readReduced != nil && ui.Untrack(ctrl.readReduced)
}

// DisplayPosition 返回当前展示的播放进度（用于断点记忆与右侧预览交接）。
func (ctrl *Controller) DisplayPosition() time.Duration {
	if ctrl == nil {
		return 0
	}
	return ctrl.displayPosSig.Peek()
}

// Bind 将控制器绑定到当前 MyGo UI 上下文并挂载响应式监听与平滑推进时钟。
func (ctrl *Controller) Bind(c *ui.Context) {
	ctrl.ctx = c
	ctrl.anchorAt = ctrl.now()
	initFlight := float32(0)
	if ctrl.standaloneFS && ctrl.isReduced() {
		initFlight = 1
	}
	ctrl.fsFlightAnim = ui.NewAnimated(initFlight, motion.FlightOpenAnim())
	ctrl.fsBackdropAnim = ui.NewAnimated(initFlight, motion.FlightBackdropAnim(true))
	if ctrl.vp == nil {
		return
	}

	watchAfterFirst(ctrl.isPlayingMemo.Get, func(playing bool) {
		if !ctrl.alive {
			return
		}
		ctrl.playingSig.Set(playing)
		if !ctrl.scrubbingSig.Peek() {
			ctrl.anchorTo(max(time.Duration(0), ui.Untrack(ctrl.vp.Position)))
		}
		if playing {
			ctrl.ensureClock()
			ctrl.wake()
			return
		}
		stopTimer(&ctrl.cancelIdle)
		ctrl.idleSig.Set(false)
	})
	watchAfterFirst(ctrl.vp.Duration, func(dur time.Duration) {
		if !ctrl.alive {
			return
		}
		dur = max(time.Duration(0), dur)
		ctrl.durSig.Set(dur)
		if dur <= 0 {
			ctrl.anchorTo(0)
			ctrl.displayPosSig.Set(0)
		}
	})
	watchAfterFirst(ctrl.vp.Position, func(pos time.Duration) {
		if !ctrl.alive || ctrl.scrubbingSig.Peek() {
			return
		}
		ctrl.anchorTo(max(time.Duration(0), pos))
		if !ctrl.seekAnimActive {
			ctrl.displayPosSig.Set(ctrl.anchorPos)
		}
	})
	watchAfterFirst(ctrl.vp.Ready, func(ready bool) {
		if ctrl.alive && ready {
			ctrl.applyPendingStart()
		}
	})
	watchAfterFirst(ctrl.loadingMemo.Get, func(loading bool) {
		if ctrl.alive {
			ctrl.syncBuffering(loading)
		}
	})
	watchAfterFirst(ctrl.hasErrMemo.Get, func(failed bool) {
		if ctrl.alive && failed {
			stopTimer(&ctrl.cancelIdle)
			stopTimer(&ctrl.cancelBuf)
			ctrl.bufferingShownSig.Set(false)
			ctrl.idleSig.Set(false)
		}
	})

	// 挂载期单次创建帧循环；stepFrame 仅通过返回值控制续帧，绝不在返回 false 前自调 Start。
	ctrl.frameLoop = ui.OnFrame(func(f ui.Frame) bool {
		return ctrl.stepFrame(f.Now)
	})

	// 构建体末尾仅启动定时器与延迟就绪续播，不在此同步写任何 Signal。
	if ui.Untrack(ctrl.vp.Ready) && (ctrl.pendingSeek > 0 || ctrl.pendingPlay) {
		c.Post(func() {
			if ctrl.alive {
				ctrl.applyPendingStart()
			}
		})
	}
	if ui.Untrack(ctrl.loadingMemo.Get) {
		ctrl.startBufferTimer()
	}
	if ctrl.playingSig.Peek() {
		ctrl.scheduleIdle()
	}
}

// Dispose 停止所有定时器和帧循环，并在需要时向宿主汇报最后播放位置。
func (ctrl *Controller) Dispose() {
	if ctrl.onPosition != nil {
		ctrl.onPosition(ctrl.displayPosSig.Peek())
	}
	ctrl.alive = false
	stopTimer(&ctrl.cancelIdle)
	stopTimer(&ctrl.cancelHud)
	stopTimer(&ctrl.cancelBuf)
	stopTimer(&ctrl.cancelFsUnmount)
	if ctrl.frameLoop != nil {
		ctrl.frameLoop.Stop()
	}
	ctrl.scrubDown = false
	ctrl.seekAnimActive = false
}

func (ctrl *Controller) anchorTo(pos time.Duration) {
	dur := ctrl.durSig.Peek()
	pos = max(time.Duration(0), pos)
	if dur > 0 && pos > dur {
		pos = dur
	}
	ctrl.anchorPos = pos
	ctrl.anchorAt = ctrl.now()
}

func (ctrl *Controller) ensureClock() {
	if ctrl.alive && ctrl.frameLoop != nil {
		ctrl.frameLoop.Start()
	}
}

func (ctrl *Controller) stepFrame(now time.Time) bool {
	if !ctrl.alive || ctrl.vp == nil || ctrl.scrubbingSig.Peek() {
		return false
	}
	dur := ctrl.durSig.Peek()
	playing := ctrl.playingSig.Peek() && !ui.Untrack(ctrl.hasErrMemo.Get) && !ui.Untrack(ctrl.loadingMemo.Get)
	var shown time.Duration
	needNext := false

	if ctrl.seekAnimActive {
		k := float64(now.Sub(ctrl.seekAnimAt)) / float64(seekAnimDur)
		if k >= 1 {
			ctrl.seekAnimActive = false
			shown = ctrl.seekAnimTo
		} else {
			k = max(0, k)
			ease := 1 - math.Pow(1-k, 3)
			shown = ctrl.seekAnimFrom + time.Duration(float64(ctrl.seekAnimTo-ctrl.seekAnimFrom)*ease)
			needNext = true
		}
	} else {
		shown = ctrl.anchorPos
		if playing && !ctrl.anchorAt.IsZero() && now.After(ctrl.anchorAt) {
			rate := ctrl.rateSig.Peek()
			if rate <= 0 {
				rate = 1
			}
			shown += time.Duration(float64(now.Sub(ctrl.anchorAt)) * rate)
		}
	}

	if dur > 0 && shown >= dur {
		shown = dur
	} else if playing {
		needNext = true
	}
	shown = max(time.Duration(0), shown)
	if ctrl.displayPosSig.Peek() != shown {
		ctrl.displayPosSig.Set(shown)
	}
	return needNext
}

func (ctrl *Controller) displayFraction() float32 {
	dur := ctrl.durSig.Peek()
	if dur <= 0 {
		return 0
	}
	return min(float32(1), max(float32(0), float32(float64(ctrl.displayPosSig.Peek())/float64(dur))))
}

// TogglePlay 在播放与暂停之间切换。
func (ctrl *Controller) TogglePlay() {
	if ctrl.vp == nil || ui.Untrack(ctrl.hasErrMemo.Get) {
		return
	}
	if ctrl.vp.Playing() {
		ctrl.vp.Pause()
		ctrl.playingSig.Set(false)
		stopTimer(&ctrl.cancelIdle)
		ctrl.idleSig.Set(false)
		return
	}
	// MyGo VideoPlayer.Play 内部在 Ended 态会自动 seekEngine(0)，此处不再重复 Seek(0)。
	ctrl.vp.Play()
	ctrl.playingSig.Set(true)
	ctrl.anchorTo(max(time.Duration(0), ui.Untrack(ctrl.vp.Position)))
	ctrl.ensureClock()
	ctrl.wake()
}

// SeekTo 跳转至指定时间点，可选启用进度条平滑补间。
func (ctrl *Controller) SeekTo(target time.Duration, smooth bool) {
	dur := ctrl.durSig.Peek()
	if ctrl.vp == nil || dur <= 0 {
		return
	}
	target = min(dur, max(time.Duration(0), target))
	from := ctrl.displayPosSig.Peek()
	ctrl.vp.Seek(target)
	ctrl.lastSeekSentAt = ctrl.now()
	ctrl.anchorTo(target)
	if smooth && !ctrl.isReduced() && from != target {
		ctrl.seekAnimActive = true
		ctrl.seekAnimFrom = from
		ctrl.seekAnimTo = target
		ctrl.seekAnimAt = ctrl.now()
		ctrl.ensureClock()
		return
	}
	ctrl.seekAnimActive = false
	ctrl.displayPosSig.Set(target)
}

func (ctrl *Controller) seekBy(delta time.Duration) {
	if ctrl.vp == nil || ctrl.durSig.Peek() <= 0 {
		return
	}
	base := ctrl.displayPosSig.Peek()
	if ctrl.seekAnimActive {
		base = ctrl.seekAnimTo
	}
	ctrl.SeekTo(base+delta, true)
	if delta > 0 {
		ctrl.showHud(ctrl.text(TextSeekForward))
	} else {
		ctrl.showHud(ctrl.text(TextSeekBack))
	}
	ctrl.wake()
}

func (ctrl *Controller) resyncPosition() {
	if ctrl.vp == nil {
		return
	}
	ctrl.seekAnimActive = false
	ctrl.anchorTo(max(time.Duration(0), ui.Untrack(ctrl.vp.Position)))
	ctrl.displayPosSig.Set(ctrl.anchorPos)
	if ctrl.playingSig.Peek() {
		ctrl.ensureClock()
	}
}

// SetVolume 同步设置音量与静音状态。
func (ctrl *Controller) SetVolume(v float64, mute bool) {
	vol := clampVolume(v)
	muted := mute || vol <= 0.001
	if vol > 0.001 {
		ctrl.lastNonZeroVol = vol
	}
	if ctrl.vp != nil {
		ctrl.vp.SetVolume(vol)
		ctrl.vp.SetMuted(muted)
	}
	ctrl.volumeSig.Set(vol)
	ctrl.mutedSig.Set(muted)
}

func (ctrl *Controller) effectiveVolume() float64 {
	if ctrl.mutedSig.Peek() {
		return 0
	}
	return ctrl.volumeSig.Peek()
}

// ToggleMute 切换静音态，必要时恢复先前的有效音量。
func (ctrl *Controller) ToggleMute(withHud bool) {
	if ctrl.mutedSig.Peek() || ctrl.volumeSig.Peek() <= 0.001 {
		target := ctrl.lastNonZeroVol
		if target <= 0.001 {
			target = restoreVolume
		}
		ctrl.SetVolume(target, false)
		if withHud {
			ctrl.showHud(ctrl.text(TextUnmuted))
		}
		ctrl.wake()
		return
	}
	ctrl.SetVolume(ctrl.volumeSig.Peek(), true)
	if ctrl.isReduced() {
		ctrl.showHud(ctrl.text(TextMutedReducedHint))
	} else if withHud {
		ctrl.showHud(ctrl.text(TextMuted))
	}
	ctrl.wake()
}

func (ctrl *Controller) stepVolume(delta float64) {
	wasMuted := ctrl.mutedSig.Peek()
	ctrl.SetVolume(ctrl.effectiveVolume()+delta, false)
	if ctrl.mutedSig.Peek() {
		if !wasMuted && ctrl.isReduced() {
			ctrl.showHud(ctrl.text(TextMutedReducedHint))
		} else {
			ctrl.showHud(ctrl.text(TextMuted))
		}
	} else {
		pct := int(math.Round(ctrl.volumeSig.Peek() * 100))
		ctrl.showHud(fmt.Sprintf("%s %d%%", ctrl.text(TextVolume), pct))
	}
	ctrl.wake()
}

// CycleRate 步进到下一档播放倍速。
func (ctrl *Controller) CycleRate() {
	next := NextRate(ctrl.rateSig.Peek())
	if ctrl.vp != nil {
		ctrl.vp.SetRate(next)
	}
	if !ctrl.seekAnimActive {
		ctrl.anchorTo(ctrl.displayPosSig.Peek())
	}
	ctrl.rateSig.Set(next)
	ctrl.showHud(FormatRate(next))
	ctrl.wake()
}

// ToggleLoop 切换单曲循环播放状态。
func (ctrl *Controller) ToggleLoop() {
	next := !ctrl.loopSig.Peek()
	if ctrl.vp != nil {
		ctrl.vp.SetLoop(next)
	}
	ctrl.loopSig.Set(next)
	if ctrl.hudVisibleSig.Peek() {
		stopTimer(&ctrl.cancelHud)
		ctrl.hudVisibleSig.Set(false)
	}
	ctrl.wake()
}

func (ctrl *Controller) openPreviewWithCurrentPos() {
	if ctrl.onOpenPreview == nil {
		return
	}
	pos := ctrl.displayPosSig.Peek()
	if ctrl.vp != nil {
		ctrl.vp.Pause()
		ctrl.playingSig.Set(false)
	}
	ctrl.onOpenPreview(pos)
}

func (ctrl *Controller) applyPendingStart() {
	if ctrl.vp == nil || (ctrl.pendingSeek <= 0 && !ctrl.pendingPlay) {
		return
	}
	seekTarget := ctrl.pendingSeek
	shouldPlay := ctrl.pendingPlay
	ctrl.pendingSeek = 0
	ctrl.pendingPlay = false
	if seekTarget > 0 {
		dur := max(time.Duration(0), ui.Untrack(ctrl.vp.Duration))
		if dur > 0 {
			ctrl.durSig.Set(dur)
			seekTarget = min(dur, seekTarget)
		}
		ctrl.vp.Seek(seekTarget)
		ctrl.anchorTo(seekTarget)
		ctrl.displayPosSig.Set(seekTarget)
	}
	if shouldPlay && !ctrl.vp.Playing() {
		ctrl.vp.Play()
		ctrl.playingSig.Set(true)
		ctrl.ensureClock()
		ctrl.wake()
	}
}
