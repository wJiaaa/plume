// slide_state.go 实现 1:1 复刻 GlassSlideToConfirm 的物理状态机、弹簧步进、速度采样与转场时序编排。
package liquidglass

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// SlidePhase 表示液态玻璃滑动确认控件的生命周期阶段。
type SlidePhase uint8

const (
	SlideIdle SlidePhase = iota
	SlidePending
	SlideSuccess
	SlideSweepTriggered
)

const (
	slideDefaultW     float32 = 384
	slideDefaultH     float32 = 96
	slidePad          float32 = 4
	slideOverflow     float64 = 16
	slideConfirmProg  float64 = 0.90
	slideFlingMinProg float64 = 0.50
	slideFlingMinVel  float64 = 600.0 // 0.6 px/ms = 600 px/s
	slidePendingDur           = 1150 * time.Millisecond
	slideBeatDur              = 380 * time.Millisecond
	slideSnapDur              = 180 * time.Millisecond
	slideHintInterval         = 4200 * time.Millisecond
)

type velSample struct {
	t time.Time
	x float64
}

// SlideState 保存液态玻璃滑块的全部物理弹簧、拖拽跟踪与加载/确认时序状态。
type SlideState struct {
	Phase        SlidePhase
	Pos          Spring // 滑块位移 px [0, travel]
	Press        Spring // 按压/折射清晰度 [0, 1]
	Collapse     Spring // 轨道收拢进度 [0, 1]
	Spin         Spring // 旋转环可见度 [0, 1]
	Dissolve     Spring // 亮蓝融色进度 [0, 1]
	Morph        Spring // 箭头 -> 对勾形变 [0, 1]
	PopX         Spring // 确认果冻水平弹跳
	PopY         Spring // 确认果冻垂直弹跳
	Membrane     Spring // 轨道膜鼓包弹性
	Flash        float64
	Squash       float64
	Dragging     bool
	DragStartPos float64
	DragAccumX   float64
	AutoSliding  bool
	LastTick     time.Time
	PhaseStart   time.Time
	LastHintAt   time.Time
	Element      ui.Element // 1.0 Retained 元素引用（通过 .Ref(&st.Element) 绑定）
	ThumbCenter  ui.Point   // 窗口坐标系下玻璃圆球最新中心点（供全屏波面转场作圆心）
	samples      [8]velSample
	sampleCount  int
	sampleHead   int
	viewWake     *func()
	hostWake     *func()
}

func (s *SlideState) notifyWake() {
	if s == nil {
		return
	}
	if s.viewWake != nil && *s.viewWake != nil {
		(*s.viewWake)()
	}
	if s.hostWake != nil && *s.hostWake != nil {
		(*s.hostWake)()
	}
}

// Reset 将滑块恢复到初始静止态，同时保留已挂载的 Retained 元素与帧循环唤醒回调。
func (s *SlideState) Reset(now time.Time) {
	if s == nil {
		return
	}
	el, vw, hw := s.Element, s.viewWake, s.hostWake
	*s = SlideState{
		Phase:      SlideIdle,
		LastTick:   now,
		LastHintAt: now,
		Element:    el,
		viewWake:   vw,
		hostWake:   hw,
	}
	s.notifyWake()
}

// TriggerAutoSlide 供键盘回车/空格触发一次完整的平滑自动右滑确认体验。
func (s *SlideState) TriggerAutoSlide(now time.Time) {
	if s == nil || s.Phase != SlideIdle || s.AutoSliding {
		return
	}
	s.AutoSliding = true
	s.Dragging = false
	s.PhaseStart = now
	s.notifyWake()
}

// BeginDrag 在指针按下开始拖动时记录基准位移。
func (s *SlideState) BeginDrag(now time.Time) {
	if s == nil || s.Phase != SlideIdle {
		return
	}
	s.Dragging = true
	s.AutoSliding = false
	s.DragStartPos = s.Pos.X
	s.DragAccumX = 0
	s.sampleCount = 0
	s.sampleHead = 0
	s.pushSample(now, s.Pos.X)
	s.notifyWake()
}

// UpdateDrag 按水平增量推进目标位置，到达终点立即进入 SlidePending。
func (s *SlideState) UpdateDrag(dx float64, travel float64, now time.Time) {
	if s == nil || !s.Dragging || s.Phase != SlideIdle {
		return
	}
	s.DragAccumX += dx
	raw := s.DragStartPos + s.DragAccumX
	target := raw
	if raw < 0 {
		target = RubberBand(raw, slideOverflow, 0.55)
	} else if raw > travel {
		target = travel + RubberBand(raw-travel, slideOverflow, 0.55)
	}
	s.Pos.X = target
	s.pushSample(now, target)
	if raw >= travel-1.5 && travel > 0 {
		s.enterPending(travel, now)
	}
	s.notifyWake()
}

// EndDrag 结束拖动：达到终点阈值或快速前甩时确认，否则松手弹簧回弹。
func (s *SlideState) EndDrag(travel float64, now time.Time) {
	if s == nil || !s.Dragging {
		return
	}
	s.Dragging = false
	if s.Phase != SlideIdle || travel <= 0 {
		s.notifyWake()
		return
	}
	prog := s.Pos.X / travel
	vel := s.recentVelocity(now)
	if prog >= slideConfirmProg || (prog >= slideFlingMinProg && vel >= slideFlingMinVel) {
		s.enterPending(travel, now)
		s.notifyWake()
		return
	}
	// 将释放瞬时速度带入弹簧，回弹触左壁时自然产生挤压感。
	s.Pos.V = Clamp64(vel, -2400, 1400)
	s.LastHintAt = now
	s.notifyWake()
}

// CancelDrag 在失焦/手势打断时安全清态（对应 MyGo 1.0 ui.PointerCancel 契约）。
func (s *SlideState) CancelDrag(now time.Time) {
	if s == nil || !s.Dragging {
		return
	}
	s.Dragging = false
	s.LastHintAt = now
	s.notifyWake()
}

func (s *SlideState) enterPending(travel float64, now time.Time) {
	s.Dragging = false
	s.AutoSliding = false
	s.Phase = SlidePending
	s.PhaseStart = now
	s.Pos.X = travel
	s.Pos.V = 0
}

func (s *SlideState) pushSample(now time.Time, x float64) {
	s.samples[s.sampleHead] = velSample{t: now, x: x}
	s.sampleHead = (s.sampleHead + 1) % len(s.samples)
	if s.sampleCount < len(s.samples) {
		s.sampleCount++
	}
}

func (s *SlideState) recentVelocity(now time.Time) float64 {
	if s.sampleCount < 2 {
		return 0
	}
	newestIdx := (s.sampleHead - 1 + len(s.samples)) % len(s.samples)
	newest := s.samples[newestIdx]
	oldest := newest
	for i := 1; i < s.sampleCount; i++ {
		idx := (newestIdx - i + len(s.samples)) % len(s.samples)
		cand := s.samples[idx]
		if now.Sub(cand.t) > 90*time.Millisecond {
			break
		}
		oldest = cand
	}
	dt := newest.t.Sub(oldest.t).Seconds()
	if dt < 0.004 {
		return 0
	}
	return (newest.x - oldest.x) / dt
}

// GatherStrength 返回当前向心弯曲吸合强度（0 ~ 1.8）与径向涟漪进度，供外部 GatherShader 直接消费。
func (s *SlideState) GatherStrength(now time.Time, travel float64) (gather, haze, ringFront, ringAmp float32) {
	if s == nil {
		return 0, 0, 0, 0
	}
	switch s.Phase {
	case SlideIdle:
		if travel <= 0 || (!s.Dragging && !s.AutoSliding) {
			return 0, 0, 0, 0
		}
		prog := Clamp64(s.Pos.X/travel, 0, 1)
		// 拖拽后段三次方发力微吸合（drag=0.2, dragCurve=3）
		g := float32(0.22 * prog * prog * prog)
		return g, g * 4.0, 0, 0
	case SlidePending:
		t := Clamp64(now.Sub(s.PhaseStart).Seconds()/slidePendingDur.Seconds(), 0, 1)
		eased := EaseWaveFront(min(1.0, t*1.35))
		g := float32(Lerp64(0.22, 1.35, eased))
		hz := float32(Lerp64(1.0, 11.0, eased))
		// 径向涟漪自 120ms 起向外扫出
		ringT := Clamp64((now.Sub(s.PhaseStart).Seconds()-0.12)/0.95, 0, 1)
		var rAmp float32
		if ringT > 0 && ringT < 1 {
			rAmp = float32(math.Sin(ringT * math.Pi))
		}
		return g, hz, float32(Lerp64(36, 560, EaseWaveFront(ringT))), rAmp
	case SlideSuccess:
		elapsed := now.Sub(s.PhaseStart)
		if elapsed <= slideBeatDur {
			return 1.35, 11.0, 560, 0
		}
		// snap 蓄力阶段：最后 180ms 从 1.35 猛拉到 1.8
		snapT := Clamp64(float64(elapsed-slideBeatDur)/float64(slideSnapDur), 0, 1)
		land := 1.0 - math.Pow(1.0-snapT, 3)
		return float32(Lerp64(1.35, 1.80, land)), float32(Lerp64(11.0, 16.0, land)), 560, 0
	default:
		return 1.80, 16.0, 560, 0
	}
}

// Step 推进一帧全部物理弹簧与阶段切换，返回 (是否需要继续请求动画帧, 本帧是否刚刚触发全屏波面转场)。
func (s *SlideState) Step(now time.Time, travel float64, reduced bool) (animating bool, triggerSweep bool) {
	if s == nil {
		return false, false
	}
	if s.LastTick.IsZero() {
		s.LastTick = now
		s.LastHintAt = now
	}
	dt := now.Sub(s.LastTick).Seconds()
	s.LastTick = now
	if dt < 0 {
		dt = 0
	}

	if reduced {
		return s.stepReduced(now, travel)
	}

	// 自动键盘滑行：0.55s 内平滑滑到终点并确认
	if s.AutoSliding && s.Phase == SlideIdle {
		t := Clamp64(now.Sub(s.PhaseStart).Seconds()/0.55, 0, 1)
		eased := EaseWaveFront(t)
		s.Pos.X = eased * travel
		s.Pos.V = travel * 1.8 * (1.0 - t)
		if t >= 1 {
			s.enterPending(travel, now)
		}
		animating = true
	}

	// 空闲每 4.2s 轻推一次，自然暗示可向右拖动
	if s.Phase == SlideIdle && !s.Dragging && !s.AutoSliding && travel > 0 {
		if now.Sub(s.LastHintAt) >= slideHintInterval && math.Abs(s.Pos.X) < 1 && math.Abs(s.Pos.V) < 2 {
			s.Pos.V = 155
			s.LastHintAt = now
		}
	}

	// 推进滑块位置
	if s.Phase == SlideIdle && !s.Dragging && !s.AutoSliding {
		if StepSpring(&s.Pos, 0, SpringSlide, dt) {
			animating = true
		}
		if s.Pos.X < 0 {
			push := -s.Pos.X
			s.Squash = min(0.20, 1.15*push/max(travel*0.3, 40))
		} else {
			s.Squash *= math.Exp(-14 * dt)
		}
	} else {
		s.Squash *= math.Exp(-18 * dt)
	}

	// 推进阶段流转：Pending -> Success -> SweepTriggered
	switch s.Phase {
	case SlidePending:
		animating = true
		if now.Sub(s.PhaseStart) >= slidePendingDur {
			s.Phase = SlideSuccess
			s.PhaseStart = now
			s.PopX.V = 29.0
			s.PopY.V = 18.7
			s.Flash = 1.0
		}
	case SlideSuccess:
		animating = true
		if now.Sub(s.PhaseStart) >= slideBeatDur+slideSnapDur {
			s.Phase = SlideSweepTriggered
			triggerSweep = true
		}
	}

	// 各物理弹簧目标（避免短路求值，确保全部弹簧同步步进）。
	var (
		pressTarget    float64
		collapseTarget float64
		spinTarget     float64
		dissolveTarget float64
		morphTarget    float64
		memTarget      float64
	)
	if s.Dragging || s.AutoSliding || s.Phase != SlideIdle {
		pressTarget = 1.0
	}
	if s.Phase != SlideIdle {
		collapseTarget = 1.0
	}
	if s.Phase == SlidePending && s.Collapse.X > 0.55 {
		spinTarget = 1.0
	}
	if s.Phase == SlideSuccess || s.Phase == SlideSweepTriggered {
		dissolveTarget, morphTarget = 1.0, 1.0
	}
	if s.Dragging || s.AutoSliding {
		memTarget = 1.0
	}
	step := func(sp *Spring, target float64, p SpringParams) {
		if StepSpring(sp, target, p, dt) {
			animating = true
		}
	}
	step(&s.Press, pressTarget, SpringPress)
	step(&s.Collapse, collapseTarget, SpringDraw)
	step(&s.Spin, spinTarget, SpringSpin)
	step(&s.Dissolve, dissolveTarget, SpringDissolve)
	step(&s.Morph, morphTarget, SpringMorph)
	step(&s.PopX, 0, SpringHoverX)
	step(&s.PopY, 0, SpringHoverY)
	step(&s.Membrane, memTarget, SpringMembrane)
	if s.Flash > 0.002 {
		s.Flash *= math.Exp(-5.2 * dt)
		animating = true
	} else {
		s.Flash = 0
	}
	return animating, triggerSweep
}

func (s *SlideState) stepReduced(now time.Time, travel float64) (bool, bool) {
	if s.AutoSliding && s.Phase == SlideIdle {
		s.enterPending(travel, now)
	}
	switch s.Phase {
	case SlideIdle:
		if !s.Dragging {
			s.Pos.X, s.Pos.V = 0, 0
		}
		s.Press.X, s.Collapse.X, s.Spin.X, s.Dissolve.X, s.Morph.X = 0, 0, 0, 0, 0
		return false, false
	case SlidePending:
		s.Pos.X, s.Press.X, s.Collapse.X, s.Spin.X = travel, 1, 1, 1
		if now.Sub(s.PhaseStart) >= 260*time.Millisecond {
			s.Phase = SlideSuccess
			s.PhaseStart = now
			s.Dissolve.X, s.Morph.X, s.Spin.X = 1, 1, 0
		}
		return true, false
	case SlideSuccess:
		s.Pos.X, s.Press.X, s.Collapse.X, s.Dissolve.X, s.Morph.X = travel, 1, 1, 1, 1
		if now.Sub(s.PhaseStart) >= 220*time.Millisecond {
			s.Phase = SlideSweepTriggered
			return false, true
		}
		return true, false
	default:
		return false, false
	}
}
