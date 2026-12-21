// swipe_nav_physics.go 实现触控板双指水平历史导航的耦合多弹簧物理状态机：
// 结合连续无折点弹性阻尼曲线、120Hz 跟随弹簧、欠阻尼磁吸 pop、内层箭头视差随动及真实手速轻甩/回拉惯性。
package layout

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	swipeLockDist          = float32(5)             // 极小水平锁定死区（DIP），手指微动即有即时响应
	swipeVerticalLockDist  = float32(12)            // 竖向锁定阈值（DIP），确立竖滚后本波彻底避让
	swipeAxisLockRatio     = float32(1.15)          // 兼容自然微斜手势的横纵位移比
	swipeArmDist           = float32(73)            // 慢拉进入可提交磁吸高亮态的距离（DIP）
	swipeDisarmDist        = float32(60)            // 回拉解除高亮态的迟滞阈值（DIP）
	swipeFlickMinPull      = float32(42)            // 快速轻甩触发提交所需的最小位移（DIP）
	swipeFlickCommitVel    = float32(420)           // 正向轻甩触发提交的手指速度阈值（DIP/s）
	swipeCancelPullbackVel = float32(-160)          // 主动回拉手速超过该值时强制撤回，即便仍贴近阈值线
	swipeMaxSampleVel      = float32(2400)          // 手指瞬时速度采样上限（DIP/s）
	swipeVelStaleGap       = 75 * time.Millisecond  // 手指停顿超过该窗口后衰减清零残余手速
	swipePillDiameter      = float32(40)            // 边缘圆形指示器基础直径（DIP）
	swipePillIconSize      = float32(18)            // 指示器内部矢量箭头尺寸（DIP）
	swipeTargetSlide       = float32(56)            // 越阈稳态滑出总行程（40 直径 + 16 边距，中心距边缘 36）
	swipeAsymptoteSlide    = float32(88)            // 过度拉扯的渐近上限行程（DIP）
	swipeCurveGain         = float32(1.75)          // 连续无折点渐近拉出曲线系数（u=1 时恰好等于 56 DIP）
	swipeFollowOmega       = float64(34.0)          // 跟随手指的高刚度临界阻尼角频率（顺滑消抖且贴手）
	swipeRetractOmega      = float64(20.0)          // 取消回弹的临界阻尼角频率（承接真实回拉惯性）
	swipePopOmega          = float64(28.0)          // 磁吸高亮弹性 pop 欠阻尼弹簧角频率
	swipePopZeta           = float64(0.48)          // 欠阻尼阻尼比（~18% 灵动微弹过冲）
	swipeArrowOmega        = float64(24.0)          // 内层箭头视差随动弹簧角频率
	swipeArrowZeta         = float64(0.56)          // 箭头视差微弹阻尼比
	swipeArmedTauSec       = float64(0.036)         // 高亮盛放色阶过渡时间常数
	swipeCommitFadeDur     = 185 * time.Millisecond // 提交后脉冲滑出淡出时长
	swipeCommitGlide       = float32(16)            // 提交后沿滑动方向的轻盈惯性滑出距离（DIP）
	swipeStopEps           = float32(0.25)          // 归零位移阈值（DIP）
	swipeStopVel           = float32(8)             // 归零速度阈值（DIP/s）
	swipeSpringEps         = float32(0.004)         // 弹簧收敛阈值
	swipeMomentumSuppress  = 450 * time.Millisecond // 接管手势抬手后抑制尾部横向惯性串扰窗口
	swipeStuckSafetyWindow = 10 * time.Second       // 极端丢包未收到 ScrollEnded 时的兜底清理时长
)

type swipeGestureMode uint8

const (
	swipeModeIdle swipeGestureMode = iota
	swipeModePending
	swipeModeActive
	swipeModeBlocked
)

type swipeAnimPhase uint8

const (
	swipePhaseIdle swipeAnimPhase = iota
	swipePhaseTracking
	swipePhaseRetracting
	swipePhaseCommitting
)

// SwipeNavOptions 配置触控板双指水平历史导航的行为边界与业务回调。
type SwipeNavOptions struct {
	Enabled    func() bool             // 系统或全局开关（nil 默认开启）
	CanStartAt func(x, y float32) bool // 判断手势起点坐标是否允许触发（如排除右侧面板、弹窗与独立插件页）
	CanStep    func(delta int) bool    // 判断方向 delta（-1 后退，+1 前进）是否存在可达历史目标
	OnNavigate func(delta int)         // 越过阈值或轻甩抬手确认后触发实际历史跳转
	Reduced    func() bool             // 实时读取减弱动效设置（nil 时回退 theme.Reduced）
}

type swipeVisualSnap struct {
	visible     bool
	dir         int     // -1 后退（左边缘 ←），+1 前进（右边缘 →）
	slide       float32 // 相对完全隐藏位置沿滑出方向的行程（DIP），0=完全隐于边外，56=距边 16px
	progress    float32 // 连续拉出进度 [0..1]，驱动圆形进度环与底色渐暖
	overswipe   float32 // 越过阈值后的弹性张力 [0..1]，驱动体积守恒横向微拉
	armedMix    float32 // 高亮盛放插值 [0..1]
	opacity     float32 // 整体不透明度 [0..1]
	scaleX      float32 // 体积守恒横向缩放（含磁吸 pop 与弹性拉伸）
	scaleY      float32 // 体积守恒纵向缩放
	arrowOffset float32 // 内层箭头沿滑动方向的独立视差偏移（DIP）
}

// swipeNavPhysics 承载纯数学手势状态机与耦合弹簧推进逻辑，零 UI 树依赖以支持确定性单测。
type swipeNavPhysics struct {
	mode            swipeGestureMode
	phase           swipeAnimPhase
	dir             int
	accumX          float32
	accumY          float32
	rawX            float32
	armed           bool
	targetSlide     float32
	slide           float32
	slideVel        float32
	progress        float32
	overswipe       float32
	armedMix        float32
	popScale        float32
	popScaleVel     float32
	arrowOffset     float32
	arrowVel        float32
	handVelX        float32
	lastMoveAt      time.Time
	commitStart     time.Time
	commitBaseSlide float32
	lastStepAt      time.Time
	retractFresh    bool
	ownedGesture    bool
	lastOwnedEndAt  time.Time
}

// mapSwipePullCurve 使用 C∞ 连续渐近阻力曲线映射手指净拉动量，消除线性段撞橡皮筋的生硬折点。
func mapSwipePullCurve(pull float32) (slide, progress, overswipe float32) {
	effective := pull - swipeLockDist
	if effective <= 0 {
		return 0, 0, 0
	}
	armSpan := swipeArmDist - swipeLockDist
	u := effective / armSpan
	slide = swipeAsymptoteSlide * (1 - 1/(1+swipeCurveGain*u))
	progress = min(float32(1), u)
	if u > 1 {
		over := u - 1
		overswipe = over / (over + 1.1)
	}
	return slide, progress, overswipe
}

// stepUnderdampedSpring 解析求解欠阻尼二阶弹簧一步（带真实自然微弹过冲、帧率无关且绝不发散）。
func stepUnderdampedSpring(x0, v0, target, omega, zeta, dt float64) (x, v float64) {
	if dt <= 0 {
		return x0, v0
	}
	if dt > bounceMaxStepDt {
		dt = bounceMaxStepDt
	}
	d := x0 - target
	if zeta >= 1 {
		nx, nv := stepCriticallyDamped(d, v0, omega, dt)
		return target + nx, nv
	}
	wd := omega * math.Sqrt(1-zeta*zeta)
	decay := math.Exp(-zeta * omega * dt)
	cosW := math.Cos(wd * dt)
	sinW := math.Sin(wd * dt)
	b := (v0 + zeta*omega*d) / wd
	nd := decay * (d*cosW + b*sinW)
	nv := decay * ((b*wd-zeta*omega*d)*cosW - (d*wd+zeta*omega*b)*sinW)
	return target + nd, nv
}

func (p *swipeNavPhysics) initSpringsIfNeeded() {
	if p.popScale <= 0 {
		p.popScale = 1
	}
}

func (p *swipeNavPhysics) snapshot(now time.Time) swipeVisualSnap {
	if p.phase == swipePhaseIdle || p.dir == 0 {
		return swipeVisualSnap{}
	}
	p.initSpringsIfNeeded()
	if p.phase == swipePhaseCommitting {
		t := float32(0)
		if !p.commitStart.IsZero() && now.After(p.commitStart) {
			t = min(float32(1), float32(now.Sub(p.commitStart))/float32(swipeCommitFadeDur))
		}
		easeOut := 1 - (1-t)*(1-t)*(1-t)
		fade := max(float32(0), 1-t*t)
		shrink := theme.Lerp(1.0, 0.80, easeOut)
		sc := shrink * p.popScale
		return swipeVisualSnap{
			visible:     t < 1,
			dir:         p.dir,
			slide:       p.commitBaseSlide + swipeCommitGlide*easeOut,
			progress:    1,
			overswipe:   0,
			armedMix:    1,
			opacity:     fade,
			scaleX:      sc,
			scaleY:      sc,
			arrowOffset: p.arrowOffset,
		}
	}

	reveal := min(float32(1), max(float32(0), p.slide/swipeTargetSlide))
	easeReveal := 1 - (1-reveal)*(1-reveal)*(1-reveal)
	baseScale := theme.Lerp(0.68, 1.0, easeReveal)
	opacity := min(float32(1), float32(math.Pow(float64(reveal), 0.72))*1.18)

	// 体积守恒挤压拉伸：轻拉脱壁与过阈拉扯时微幅沿拉动轴拉长，回弹时轻微收束。
	velStretch := max(float32(-0.05), min(float32(0.06), p.slideVel/2200))
	stretch := 1 + 0.12*p.overswipe + 0.05*(1-p.armedMix)*reveal + velStretch
	stretch = max(float32(0.92), min(float32(1.16), stretch))
	scaleX := baseScale * p.popScale * stretch
	scaleY := baseScale * p.popScale / float32(math.Sqrt(float64(stretch)))

	return swipeVisualSnap{
		visible:     p.slide > swipeStopEps || p.armedMix > swipeSpringEps || p.phase == swipePhaseTracking,
		dir:         p.dir,
		slide:       p.slide,
		progress:    p.progress,
		overswipe:   p.overswipe,
		armedMix:    p.armedMix,
		opacity:     opacity,
		scaleX:      scaleX,
		scaleY:      scaleY,
		arrowOffset: p.arrowOffset,
	}
}

func (p *swipeNavPhysics) resetGestureOnly() {
	p.mode = swipeModeIdle
	p.accumX = 0
	p.accumY = 0
	p.rawX = 0
	p.armed = false
	p.handVelX = 0
	p.lastMoveAt = time.Time{}
	p.ownedGesture = false
}

func (p *swipeNavPhysics) cancelImmediate() {
	p.resetGestureOnly()
	p.phase = swipePhaseIdle
	p.dir = 0
	p.targetSlide = 0
	p.slide = 0
	p.slideVel = 0
	p.progress = 0
	p.overswipe = 0
	p.armedMix = 0
	p.popScale = 1
	p.popScaleVel = 0
	p.arrowOffset = 0
	p.arrowVel = 0
	p.retractFresh = false
}

func (p *swipeNavPhysics) startRetract(now time.Time, reduced bool, releaseHandVel float32) {
	p.armed = false
	p.targetSlide = 0
	p.overswipe = 0
	if reduced || p.dir == 0 || (p.slide <= swipeStopEps && p.armedMix <= swipeSpringEps) {
		p.cancelImmediate()
		return
	}
	p.phase = swipePhaseRetracting
	p.initSpringsIfNeeded()
	// 继承真实手指回拉速度：主动往回甩手时指示器顺势利落收边，避免原地顿一下再机械回弹。
	if releaseHandVel < 0 {
		boosted := releaseHandVel * 0.55
		if boosted < p.slideVel {
			p.slideVel = max(float32(-1400), boosted)
		}
	}
	p.retractFresh = true
	p.lastStepAt = now
}

func (p *swipeNavPhysics) startCommit(now time.Time, reduced bool) {
	p.armed = false
	if reduced || p.dir == 0 {
		p.cancelImmediate()
		return
	}
	p.initSpringsIfNeeded()
	p.phase = swipePhaseCommitting
	p.commitStart = now
	p.commitBaseSlide = p.slide
	p.armedMix = 1
	p.progress = 1
	p.overswipe = 0
	p.popScaleVel += 3.2
	p.arrowVel += 55
	p.lastStepAt = now
}

// handleScroll 消费单笔滚动事件，返回 consumed（压制底层默认翻页与纵向抖动）、
// navDelta（-1/+1 表示松手确认触发跳转，0 表示未触发）及 needAnim（是否启动 120Hz 物理帧循环）。
func (p *swipeNavPhysics) handleScroll(
	now time.Time,
	ev ui.ScrollEvent,
	horizClaimed bool,
	opts SwipeNavOptions,
	reduced bool,
) (consumed bool, navDelta int, needAnim bool) {
	if ev.Mods&(ui.Ctrl|ui.Cmd|ui.Alt|ui.Shift) != 0 {
		return false, 0, false
	}

	if ev.Momentum || ev.Phase == ui.ScrollNoPhase {
		if ev.Momentum && ev.Precise && !p.lastOwnedEndAt.IsZero() &&
			now.Sub(p.lastOwnedEndAt) <= swipeMomentumSuppress &&
			abs32(ev.DX) > abs32(ev.DY) {
			return true, 0, false
		}
		return false, 0, false
	}

	if !ev.Precise {
		return false, 0, false
	}

	switch ev.Phase {
	case ui.ScrollBegan:
		if opts.Enabled != nil && !opts.Enabled() {
			p.mode = swipeModeBlocked
			return false, 0, false
		}
		if opts.CanStartAt != nil && !opts.CanStartAt(ev.X, ev.Y) {
			p.mode = swipeModeBlocked
			return false, 0, false
		}
		p.resetGestureOnly()
		p.mode = swipeModePending
		if p.phase == swipePhaseRetracting || p.phase == swipePhaseCommitting {
			p.cancelImmediate()
			p.mode = swipeModePending
		}
		if ev.DX != 0 || ev.DY != 0 {
			return p.handleMove(now, ev, horizClaimed, opts, reduced)
		}
		return false, 0, false

	case ui.ScrollMoved:
		if p.mode == swipeModeIdle {
			if opts.Enabled != nil && !opts.Enabled() {
				p.mode = swipeModeBlocked
				return false, 0, false
			}
			if opts.CanStartAt != nil && !opts.CanStartAt(ev.X, ev.Y) {
				p.mode = swipeModeBlocked
				return false, 0, false
			}
			p.resetGestureOnly()
			p.mode = swipeModePending
		}
		return p.handleMove(now, ev, horizClaimed, opts, reduced)

	case ui.ScrollEnded:
		wasActive := p.mode == swipeModeActive
		wasOwned := p.ownedGesture
		commitDir := 0
		releaseVel := p.currentHandVel(now)
		if wasActive && p.dir != 0 && (opts.CanStep == nil || opts.CanStep(p.dir)) {
			pull := abs32(p.rawX)
			// 主动回拉手速强制撤回；否则满足「已进入磁吸高亮态」或「足够位移 + 明确正向轻甩」即可提交。
			if releaseVel > swipeCancelPullbackVel &&
				(p.armed || (pull >= swipeFlickMinPull && releaseVel >= swipeFlickCommitVel)) {
				commitDir = p.dir
			}
		}
		p.resetGestureOnly()
		if wasOwned {
			p.lastOwnedEndAt = now
		}
		if !wasActive {
			return wasOwned, 0, false
		}
		if commitDir != 0 {
			p.startCommit(now, reduced)
			return true, commitDir, !reduced
		}
		p.startRetract(now, reduced, releaseVel)
		return true, 0, p.phase == swipePhaseRetracting

	case ui.ScrollCanceled:
		wasActive := p.mode == swipeModeActive
		wasOwned := p.ownedGesture
		releaseVel := p.currentHandVel(now)
		p.resetGestureOnly()
		if wasActive {
			p.startRetract(now, reduced, releaseVel)
			return true, 0, p.phase == swipePhaseRetracting
		}
		return wasOwned, 0, false
	}
	return false, 0, false
}

func (p *swipeNavPhysics) currentHandVel(now time.Time) float32 {
	if p.lastMoveAt.IsZero() || now.Sub(p.lastMoveAt) > swipeVelStaleGap {
		return 0
	}
	return p.handVelX
}

func (p *swipeNavPhysics) sampleHandVel(now time.Time, signedPullDelta float32) {
	dt := float32(0.016)
	if !p.lastMoveAt.IsZero() && now.After(p.lastMoveAt) {
		gap := now.Sub(p.lastMoveAt)
		if gap > swipeVelStaleGap {
			p.handVelX = 0
		}
		if sec := float32(gap.Seconds()); sec > 0.002 && sec < 0.12 {
			dt = sec
		}
	}
	p.lastMoveAt = now
	inst := max(-swipeMaxSampleVel, min(swipeMaxSampleVel, signedPullDelta/dt))
	p.handVelX = p.handVelX*0.35 + inst*0.65
}

func (p *swipeNavPhysics) handleMove(
	now time.Time,
	ev ui.ScrollEvent,
	horizClaimed bool,
	opts SwipeNavOptions,
	reduced bool,
) (consumed bool, navDelta int, needAnim bool) {
	if p.mode == swipeModeBlocked {
		return false, 0, false
	}
	if horizClaimed && p.mode != swipeModeActive {
		p.mode = swipeModeBlocked
		return false, 0, false
	}

	pullDelta := -ev.DX

	if p.mode == swipeModePending {
		p.accumX += pullDelta
		p.accumY += abs32(ev.DY)
		absX := abs32(p.accumX)
		if p.accumY >= swipeVerticalLockDist && p.accumY >= absX {
			p.mode = swipeModeBlocked
			return false, 0, false
		}
		if absX < swipeLockDist {
			return false, 0, false
		}
		if absX <= p.accumY*swipeAxisLockRatio {
			p.mode = swipeModeBlocked
			return false, 0, false
		}
		dir := -1
		if p.accumX < 0 {
			dir = 1
		}
		if opts.CanStep != nil && !opts.CanStep(dir) {
			return false, 0, false
		}
		p.mode = swipeModeActive
		p.ownedGesture = true
		p.phase = swipePhaseTracking
		p.dir = dir
		p.rawX = p.accumX
		p.initSpringsIfNeeded()
		p.arrowOffset = -3.5
		p.lastStepAt = now
		p.sampleHandVel(now, pullDelta*float32(-dir))
		p.updateTrackingTargets(reduced)
		return true, 0, !reduced
	}

	p.rawX += pullDelta
	wantDir := p.dir
	if p.dir < 0 && p.rawX < 0 {
		if opts.CanStep != nil && opts.CanStep(1) {
			wantDir = 1
		} else {
			p.rawX = 0
		}
	} else if p.dir > 0 && p.rawX > 0 {
		if opts.CanStep != nil && opts.CanStep(-1) {
			wantDir = -1
		} else {
			p.rawX = 0
		}
	}
	if wantDir != p.dir {
		p.dir = wantDir
		p.armed = false
		p.armedMix = 0
		p.slide = 0
		p.slideVel = 0
		p.handVelX = 0
		p.arrowOffset = -3.5
		p.arrowVel = 0
	}
	p.sampleHandVel(now, pullDelta*float32(-p.dir))
	p.phase = swipePhaseTracking
	p.updateTrackingTargets(reduced)
	return true, 0, !reduced
}

func (p *swipeNavPhysics) updateTrackingTargets(reduced bool) {
	p.initSpringsIfNeeded()
	pull := abs32(p.rawX)
	targetSlide, progress, overswipe := mapSwipePullCurve(pull)
	p.targetSlide = targetSlide
	p.progress = progress
	p.overswipe = overswipe

	wasArmed := p.armed
	if !p.armed && pull >= swipeArmDist {
		p.armed = true
	} else if p.armed && pull < swipeDisarmDist {
		p.armed = false
	}

	if reduced {
		p.slide = targetSlide
		p.slideVel = 0
		p.popScale = 1
		p.popScaleVel = 0
		p.arrowOffset = 0
		p.arrowVel = 0
		if p.armed {
			p.armedMix = 1
		} else {
			p.armedMix = 0
		}
		return
	}

	if !wasArmed && p.armed {
		// 越过提交线瞬间注入欠阻尼磁吸 pop 与箭头前冲随动。
		p.popScaleVel += 3.8
		p.arrowVel += 48
	} else if wasArmed && !p.armed {
		// 回拉撤回线以下瞬间微幅收紧，提供清晰的“已解除触发”触觉视觉反馈。
		p.popScaleVel -= 2.2
		p.arrowVel -= 34
	}
}

func (p *swipeNavPhysics) step(now time.Time, reduced bool) bool {
	if p.phase == swipePhaseIdle {
		p.lastStepAt = now
		return false
	}
	if reduced {
		if p.phase == swipePhaseTracking {
			p.updateTrackingTargets(true)
			p.lastStepAt = now
			return false
		}
		p.cancelImmediate()
		p.lastStepAt = now
		return false
	}

	p.initSpringsIfNeeded()
	dt := float64(0)
	if !p.lastStepAt.IsZero() && now.After(p.lastStepAt) {
		dt = now.Sub(p.lastStepAt).Seconds()
	}
	p.lastStepAt = now
	if dt > bounceMaxStepDt {
		dt = bounceMaxStepDt
	}

	switch p.phase {
	case swipePhaseTracking:
		return p.stepTrackingSprings(dt)

	case swipePhaseRetracting:
		stepDt := dt
		if p.retractFresh {
			p.retractFresh = false
			if stepDt <= 0 || stepDt > bounceFirstFrameDt {
				stepDt = bounceFirstFrameDt
			}
		}
		return p.stepRetractSprings(stepDt)

	case swipePhaseCommitting:
		if dt > 0 {
			nx, nv := stepUnderdampedSpring(float64(p.popScale), float64(p.popScaleVel), 1.0, swipePopOmega, swipePopZeta, dt)
			p.popScale, p.popScaleVel = float32(nx), float32(nv)
			ax, av := stepUnderdampedSpring(float64(p.arrowOffset), float64(p.arrowVel), 6.0, swipeArrowOmega, swipeArrowZeta, dt)
			p.arrowOffset, p.arrowVel = float32(ax), float32(av)
		}
		if p.commitStart.IsZero() || now.Sub(p.commitStart) >= swipeCommitFadeDur {
			p.cancelImmediate()
			return false
		}
		return true
	}
	return false
}

func (p *swipeNavPhysics) stepTrackingSprings(dt float64) bool {
	armedTarget := float32(0)
	if p.armed {
		armedTarget = 1
	}
	arrowTarget := theme.Lerp(-3.5, 0, p.progress) + 2.5*p.overswipe

	if dt > 0 {
		dSlide := float64(p.slide - p.targetSlide)
		nx, nv := stepCriticallyDamped(dSlide, float64(p.slideVel), swipeFollowOmega, dt)
		p.slide = p.targetSlide + float32(nx)
		p.slideVel = float32(nv)

		px, pv := stepUnderdampedSpring(float64(p.popScale), float64(p.popScaleVel), 1.0, swipePopOmega, swipePopZeta, dt)
		p.popScale, p.popScaleVel = float32(px), float32(pv)

		ax, av := stepUnderdampedSpring(float64(p.arrowOffset), float64(p.arrowVel), float64(arrowTarget), swipeArrowOmega, swipeArrowZeta, dt)
		p.arrowOffset, p.arrowVel = float32(ax), float32(av)

		alpha := float32(1 - math.Exp(-dt/swipeArmedTauSec))
		p.armedMix += (armedTarget - p.armedMix) * alpha
	}

	slideDone := abs32(p.slide-p.targetSlide) <= swipeStopEps && abs32(p.slideVel) <= swipeStopVel
	popDone := abs32(p.popScale-1) <= swipeSpringEps && abs32(p.popScaleVel) <= 0.08
	arrowDone := abs32(p.arrowOffset-arrowTarget) <= 0.12 && abs32(p.arrowVel) <= 2.5
	armedDone := abs32(p.armedMix-armedTarget) <= swipeSpringEps

	if slideDone && popDone && arrowDone && armedDone {
		p.slide, p.slideVel = p.targetSlide, 0
		p.popScale, p.popScaleVel = 1, 0
		p.arrowOffset, p.arrowVel = arrowTarget, 0
		p.armedMix = armedTarget
		return false
	}
	return true
}

func (p *swipeNavPhysics) stepRetractSprings(dt float64) bool {
	if dt > 0 {
		nx, nv := stepCriticallyDamped(float64(p.slide), float64(p.slideVel), swipeRetractOmega, dt)
		if nx < 0 {
			nx, nv = 0, 0
		}
		p.slide, p.slideVel = float32(nx), float32(nv)
		p.progress = min(float32(1), max(float32(0), p.slide/swipeTargetSlide))

		px, pv := stepCriticallyDamped(float64(p.popScale-1), float64(p.popScaleVel), 22.0, dt)
		p.popScale, p.popScaleVel = 1+float32(px), float32(pv)

		ax, av := stepCriticallyDamped(float64(p.arrowOffset+4.5), float64(p.arrowVel), 22.0, dt)
		p.arrowOffset, p.arrowVel = -4.5+float32(ax), float32(av)

		alpha := float32(1 - math.Exp(-dt/swipeArmedTauSec))
		p.armedMix += (0 - p.armedMix) * alpha
	}

	if p.slide <= swipeStopEps && abs32(p.slideVel) <= swipeStopVel && p.armedMix <= swipeSpringEps {
		p.cancelImmediate()
		return false
	}
	return true
}
