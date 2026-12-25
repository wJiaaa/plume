// motion_count_pill.go 实现带方向纵向滚入与 pop/dip 弹缩反馈的数字计数徽章（稳态 0fps，减弱动效自动瞬切）。
package anim

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// CountPillSpec 描述动态数字计数徽章的样式、色板、计数源与减弱动效读取器。
type CountPillSpec struct {
	Key     string
	Pal     ui.Reader[theme.Palette]
	PadV    float32
	PadH    float32
	BgOf    func(theme.Palette) s.Color
	FgCol   func() s.Color
	Count   func() int
	Reduced func() bool
}

// CountPill 渲染数字计数胶囊：计数增加时数字从 +70% 向上滚入且胶囊 pop 至 1.32× 回弹；
// 计数减少时数字从 -70% 向下滚入且胶囊 dip 至 0.82× 复位；减弱动效下直接静态换字。
func CountPill(spec CountPillSpec) ui.Element {
	pal := spec.Pal
	if pal == nil {
		pal = theme.Reader()
	}
	readCount := spec.Count
	if readCount == nil {
		readCount = func() int { return 0 }
	}
	readThemeRed := theme.ReducedOf(pal)
	isReduced := func() bool {
		return (spec.Reduced != nil && spec.Reduced()) || readThemeRed()
	}

	pillScale := ui.NewAnimated(float32(1), ui.Animation{Duration: motion.DurationPillRoll, Ease: EasePlumeOut})
	rollProg := ui.NewAnimated(float32(1), ui.Animation{
		Duration:  motion.DurationPillRoll,
		Ease:      EasePlumeOut,
		NonMotion: true,
	})
	rollDir := ui.NewSignal(float32(1))

	// 因为 ui.Watch 在挂载期会以 (initVal, zero) 同步触发首帧，所以跳过首帧避免首绘误弹跳。
	first := true
	ui.Watch(readCount, func(next, prev int) {
		if first {
			first = false
			return
		}
		if next == prev {
			return
		}
		if ui.Untrack(isReduced) {
			pillScale.Jump(1)
			rollProg.Jump(1)
			return
		}
		// 因为 MyGo Animated.Play 首段从当前 val.Peek() 起算，所以先复位到起始值再播放关键帧。
		pillScale.Jump(1)
		if next > prev {
			rollDir.Set(1)
			pillScale.Play([]ui.Keyframe{
				{At: 0, Value: 1},
				{At: 80 * time.Millisecond, Value: 1.32, Ease: motion.EaseOut},
				{At: motion.DurationPillRoll, Value: 1, Ease: motion.EasePlumeOvershoot},
			})
		} else {
			rollDir.Set(-1)
			pillScale.Play([]ui.Keyframe{
				{At: 0, Value: 1},
				{At: 80 * time.Millisecond, Value: 0.82, Ease: motion.EaseOut},
				{At: 160 * time.Millisecond, Value: 1, Ease: motion.EaseOut},
			})
		}
		rollProg.Jump(0)
		rollProg.Play([]ui.Keyframe{
			{At: 0, Value: 0},
			{At: motion.DurationPillRoll, Value: 1, Ease: EasePlumeOut},
		}, ui.KeyframeOptions{NonMotion: true})
	})

	box := ui.Row()
	if spec.Key != "" {
		box.Key(spec.Key)
	}
	box.Style(
		s.Padding(spec.PadV, spec.PadH), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg := cur.CardHover
			if spec.BgOf != nil {
				bg = spec.BgOf(cur)
			}
			return s.Of(s.Radius(cur.RPill), s.Background(bg))
		}),
		ui.LivePose(func() s.Transform {
			if isReduced() {
				return s.Transform{}
			}
			sc := pillScale.Get()
			if sc == 1 {
				return s.Transform{}
			}
			return s.Transform{Scale: sc, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
		}),
	).Children(func() {
		attrs := []s.Attr{
			s.FontSize(11), s.FontWeight(theme.WeightMedium),
			s.SingleLine(true), s.FontFeatures("tnum"),
			ui.LiveOpacity(rollProg),
			ui.LivePose(func() s.Transform {
				if isReduced() {
					return s.Transform{}
				}
				p := rollProg.Get()
				if p >= 0.999 {
					return s.Transform{}
				}
				return s.Transform{YPercent: rollDir.Get() * 70 * (1 - p)}
			}),
		}
		if spec.FgCol != nil {
			attrs = append(attrs, s.TextColor(spec.FgCol))
		}
		ui.Text(func() string { return strconv.Itoa(readCount()) }).Style(attrs...)
	})
	return box
}
