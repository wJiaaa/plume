// motion_swap.go 实现换句动画内核（对齐旧 Plume SwapText / RollWords）：按 key 换句交叉淡入淡出，同一句变长变短只缓宽度。
package anim

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// swapStyle 是一种换句动画的节奏：宽度缓多久、新句怎么进来。
type swapStyle struct {
	slot       string
	widthDur   time.Duration
	enterDur   time.Duration
	enterEase  ui.Easing
	enterY     float32
	shrinkable bool
}

var (
	// SwapStyleSwap 对齐 Arc motionTokens：旧项 100ms 轻抬淡出、新项 160ms 轻落淡入，宽度采用无过冲弹簧（260ms, bounce=0）。
	SwapStyleSwap = swapStyle{slot: "swap-w", widthDur: 260 * time.Millisecond, enterDur: 160 * time.Millisecond, enterEase: ui.CubicBezier(0.22, 1, 0.36, 1), enterY: 2.5, shrinkable: true}
	// swapStyleRoll 对齐 RollWords：新词从上方 4px 轻落（180ms），宽度临界阻尼弹簧平滑自适应。
	swapStyleRoll = swapStyle{slot: "roll-w", widthDur: 260 * time.Millisecond, enterDur: 180 * time.Millisecond, enterEase: ui.CubicBezier(0.22, 1, 0.36, 1), enterY: -4}
)

// swapState 是换句内核跨帧记下的东西。draw 是上一帧画那一句的函数：换句时它就是要淡出去的那一层，
// 闭包里带着那一句自己的字和颜色，所以旧句照它原来的样子淡完。
type swapState struct {
	initialized  bool
	key          string
	draw         func(moving bool)
	seq          int
	leaveDraw    func(moving bool)
	leaveSeq     int
	leaveStarted bool
	leaveStart   time.Time
}

// plumeSwapContent 画一格会换句的内容。swapKey 变了才算换了一句：旧句原地淡出、新句淡入（或落入）；
// swapKey 不变而内容变宽变窄（参数流进来、句尾多了「失败」「+3 −1」）不淡，只把宽度从此刻画着的宽缓过去。
// contentW 是内容的自然宽度，fadeBg 为宿主背景色（零值回退画布底色），draw 画内容，moving 为真时宽度还在缓：
// 这时只裁不打省略号，仅在向右溢出裁切时补右缘渐隐，停下后才按框宽打省略号。
func PlumeSwapContent(c *ui.Context, key, swapKey string, contentW, boxH float32, style swapStyle, fadeBg ui.Color, reduced bool, draw func(moving bool)) {
	targetW := float32(0)
	if contentW > 0 {
		targetW = contentW + 2
	}
	wrap := ui.Box(c.Key(key)).Height(boxH).Justify(ui.Center).AlignItems(ui.Start).Clip()
	if style.shrinkable {
		wrap.Shrink(1).MinWidth(0)
	} else {
		wrap.Shrink(0)
	}

	now := c.Now()
	st := ui.Local(wrap, "swap-content", func() swapState { return swapState{} })
	switch {
	case !st.initialized:
		st.initialized, st.key, st.seq = true, swapKey, 1
	case swapKey != st.key:
		st.leaveDraw, st.leaveSeq, st.leaveStarted, st.leaveStart = nil, 0, false, time.Time{}
		if !reduced && st.draw != nil {
			st.leaveDraw, st.leaveSeq = st.draw, st.seq
		}
		st.key = swapKey
		st.seq++
	}
	st.draw = draw
	if reduced {
		st.leaveDraw = nil
	}

	showLeaving := false
	if st.leaveDraw != nil {
		showLeaving = true
		if st.leaveStarted {
			if st.leaveStart.IsZero() {
				st.leaveStart = now
			}
			if elapsed := now.Sub(st.leaveStart); elapsed >= plumeDurationQuick {
				st.leaveDraw, st.leaveStarted, st.leaveStart = nil, false, time.Time{}
				showLeaving = false
			} else {
				c.After(plumeDurationQuick - elapsed)
			}
		}
	}

	w := targetW
	if reduced {
		wrap.Jump(style.slot, targetW)
	} else {
		w = wrap.AnimateTo(style.slot, targetW, ui.Animation{Spring: ui.SpringOptions{Duration: style.widthDur, Bounce: 0}})
	}
	wrap.Width(w)

	// 宽度过渡期间：仅在容器窄于目标宽度（右侧确实被裁切）时以宿主底色补右缘柔化渐隐，
	// 渐隐宽度随剩余溢出平滑收敛至 0，避免变窄或微幅跳动时盖住末尾字形。
	moving := !reduced && math.Abs(float64(w-targetW)) > 0.5
	overflow := targetW - w
	if !reduced && overflow > 0.5 && w > 4 {
		bg := fadeBg
		if bg.A == 0 {
			bg = plumeCurrentShellColor(c)
		}
		wrap.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			fadeW := min(float32(18), overflow, r.W)
			if fadeW <= 0.5 || r.H <= 0 {
				return
			}
			painter.FillGradient(
				ui.Rect{X: r.X + r.W - fadeW, Y: r.Y, W: fadeW, H: r.H},
				ui.LinearGradient{Angle: 90, From: bg.Alpha(0), To: bg},
				0,
			)
		})
	}

	wrap.Children(func() {
		if showLeaving {
			out := ui.Row(c.Key(fmt.Sprintf("%s-out-%d", key, st.leaveSeq))).
				Absolute().Top(0).Left(0).Height(boxH).AlignItems(ui.Center).IgnoreInput(true)
			exitY := -style.enterY
			AnimateFrom(c, out, ui.Pose{}, ui.Pose{Y: exitY, Fade: 1}, ui.Animation{Duration: 100 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)})
			st.leaveStarted = true
			leave := st.leaveDraw
			out.Children(func() { leave(true) })
		}
		inner := ui.Row(c.Key(fmt.Sprintf("%s-in-%d", key, st.seq))).Height(boxH).AlignItems(ui.Center)
		if !moving {
			inner.FillWidth()
		}
		if !reduced && st.seq > 1 {
			AnimateFrom(c, inner, ui.Pose{Y: style.enterY, Fade: 1}, ui.Pose{}, ui.Animation{Duration: style.enterDur, Ease: style.enterEase})
		}
		inner.Children(func() { draw(moving) })
	})
}

// plumeTextSwapLayer 返回画一句纯文字的函数：跑着的扫光，缓宽度时只裁不省略，停下后单行省略。
func plumeTextSwapLayer(c *ui.Context, text string, fontSize float32, baseCol, litCol ui.Color, glide, reduced bool) func(moving bool) {
	return func(moving bool) {
		switch {
		case glide:
			PlumeGlideText(c, text, fontSize, baseCol, litCol, reduced)
		case moving:
			ui.Text(c, text).FontSize(fontSize).TextColor(baseCol).FontFeatures("tnum").NoWrap()
		default:
			ui.Text(c, text).FontSize(fontSize).TextColor(baseCol).FontFeatures("tnum").SingleLine().Shrink(1).MinWidth(0)
		}
	}
}

// plumeAnimatedText 是一句纯文字的换句：按 swapKey 换句，同一 swapKey 里字变了只缓宽度。
func plumeAnimatedText(c *ui.Context, key, swapKey, text string, fontSize float32, baseCol, litCol, fadeBg ui.Color, glide bool, style swapStyle, reduced bool) {
	textW, textH := c.MeasureText(0, ui.Span{Text: text, Size: fontSize, Features: "tnum"})
	PlumeSwapContent(c, key, swapKey, textW, max(textH, fontSize*1.45), style, fadeBg, reduced,
		plumeTextSwapLayer(c, text, fontSize, baseCol, litCol, glide, reduced))
}

// plumeRollText 对齐旧 Plume RollWords：rollKey 换了才滚（旧词 120ms 柔和淡出、新词从上方 5px 以 200ms 落入），
// 同一 rollKey 里字变了（停住时秒数在走）只缓宽度；宽度推开后续内容，变宽裁切期间右沿以 fadeBg 柔化渐隐。
func PlumeRollText(c *ui.Context, key, rollKey, text string, fontSize float32, baseCol, litCol, fadeBg ui.Color, glide, reduced bool) {
	plumeAnimatedText(c, key, rollKey, text, fontSize, baseCol, litCol, fadeBg, glide, swapStyleRoll, reduced)
}

// plumeSwapText 对齐旧 Plume SwapText：swapKey 换了才原地交叉淡入淡出（旧句 120ms 淡出、新句 200ms 淡入），
// 同一 swapKey 里字变了（参数流进来、汇总的数在长）只缓宽度，变宽裁切期间右沿以 fadeBg 柔化渐隐，防止推挤后续箭头与读数跳动。
func PlumeSwapText(c *ui.Context, key, swapKey, text string, fontSize float32, baseCol, litCol, fadeBg ui.Color, glide, reduced bool) {
	plumeAnimatedText(c, key, swapKey, text, fontSize, baseCol, litCol, fadeBg, glide, SwapStyleSwap, reduced)
}

const (
	// LightboxSlideDuration 与 LightboxSlideGap 对齐旧版 Electron ImageViewer.tsx（300ms 横滑与 56px 间距）。
	LightboxSlideDuration = 300 * time.Millisecond
	LightboxSlideGap      = float32(56)
)

// ImageSlideTrack 驱动灯箱左右切图时旧图离场与新图入场的 300ms 同屏横滑轨迹（零 CPU ClipMask）。
type ImageSlideTrack struct {
	Active        bool
	Dir           int
	Span          float32
	PartingSource ui.ImageSource
	PartingStart  ui.Rect
	PartingRadius float32
	StartAt       time.Time
	StartPending  bool
	Duration      time.Duration
}

// Start 启动一次灯箱横滑切图；reduced 为 true 或参数无效时立即复位为瞬切。
func (t *ImageSlideTrack) Start(now time.Time, dir int, span float32, partingSource ui.ImageSource, partingStart ui.Rect, partingRadius float32, reduced bool) {
	if reduced || dir == 0 || partingSource == nil || partingStart.W <= 0 || partingStart.H <= 0 || span <= 0 {
		t.Reset()
		return
	}
	stepDir := 1
	if dir < 0 {
		stepDir = -1
	}
	*t = ImageSlideTrack{
		Active:        true,
		Dir:           stepDir,
		Span:          span,
		PartingSource: partingSource,
		PartingStart:  partingStart,
		PartingRadius: partingRadius,
		StartAt:       now,
		StartPending:  true,
		Duration:      LightboxSlideDuration,
	}
}

// Reset 彻底清空进行中的切图滑动轨迹。
func (t *ImageSlideTrack) Reset() { *t = ImageSlideTrack{} }

// Elapsed 返回距离横滑实际起点已经过的时长，并在首个更晚时刻完成首帧延后定锚。
func (t *ImageSlideTrack) Elapsed(now time.Time) time.Duration {
	if t == nil || !t.Active || t.Duration <= 0 {
		return 0
	}
	if t.StartPending && now.After(t.StartAt) {
		t.StartAt = now
		t.StartPending = false
	}
	if !now.After(t.StartAt) {
		return 0
	}
	return now.Sub(t.StartAt)
}

// Sample 按实时时钟采样当前横滑进度 k∈[0,1]、是否仍在运动及剩余时长。
func (t *ImageSlideTrack) Sample(now time.Time) (k float32, moving bool, remaining time.Duration) {
	if t == nil || !t.Active || t.Duration <= 0 {
		return 1, false, 0
	}
	elapsed := t.Elapsed(now)
	if elapsed <= 0 {
		return 0, true, t.Duration
	}
	if elapsed >= t.Duration {
		return 1, false, 0
	}
	u := float32(elapsed.Seconds() / t.Duration.Seconds())
	return clamp01(theme.EasePlumeOut(u)), true, t.Duration - elapsed
}

// SampleOffsets 计算时刻 now 下离场旧图与入场新图各自的横向偏移（DIP）及是否仍在运动。
func (t *ImageSlideTrack) SampleOffsets(now time.Time) (partingDX, enteringDX float32, moving bool) {
	if t == nil || !t.Active {
		return 0, 0, false
	}
	k, mov, _ := t.Sample(now)
	d := float32(t.Dir)
	return -d * t.Span * k, d * t.Span * (1 - k), mov
}

// SyncBuild 在视图构建阶段推进横滑状态机并在过渡期内调度落定重建。
func (t *ImageSlideTrack) SyncBuild(c *ui.Context) bool {
	if t == nil || !t.Active {
		return false
	}
	_, moving, remaining := t.Sample(c.Now())
	if !moving {
		t.Reset()
		return false
	}
	if remaining > 0 {
		c.After(remaining)
	}
	return true
}
