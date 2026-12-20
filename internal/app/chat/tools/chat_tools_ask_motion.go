// chat_tools_ask_motion.go 实现提问卡对勾缩放淡入与数字键帽 150ms 按压反馈状态（计时器归属卡片生命周期）。
package tools

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	askKeycapPressDuration = 150 * time.Millisecond
	askCheckFromScale      = float32(0.68)
	askKeycapPressScale    = float32(0.86)
	askKeycapPressOffsetY  = float32(1)
)

// askKeycapPressState 维护单张提问卡各键帽（0..optCount-1 为选项，optCount 为自定义行）的按压信号与独立定时复位器。
// 因为选中「其他」获焦会卸载快捷键子树，所以计时器必须挂在卡片作用域的 ui.OnCleanup，而不是快捷键子树里。
type askKeycapPressState struct {
	ctx      *ui.Context
	pressed  []*ui.Signal[bool]
	cancels  []func()
	disposed bool
}

func newAskKeycapPressState(c *ui.Context, optCount int) *askKeycapPressState {
	n := max(0, optCount) + 1
	sigs := make([]*ui.Signal[bool], n)
	for i := range n {
		sigs[i] = ui.NewSignal(false)
	}
	return &askKeycapPressState{
		ctx:     c,
		pressed: sigs,
		cancels: make([]func(), n),
	}
}

func (k *askKeycapPressState) signal(slot int) *ui.Signal[bool] {
	if k == nil || slot < 0 || slot >= len(k.pressed) {
		return nil
	}
	return k.pressed[slot]
}

// press 独立触发指定槽位键帽的 150ms 按下态；重按取消该槽位旧计时并重新计时，减少动效时保持终态不挂定时器。
func (k *askKeycapPressState) press(slot int, reduced bool) {
	if k == nil || k.disposed || slot < 0 || slot >= len(k.pressed) {
		return
	}
	if k.cancels[slot] != nil {
		k.cancels[slot]()
		k.cancels[slot] = nil
	}
	if reduced || k.ctx == nil {
		k.pressed[slot].Set(false)
		return
	}
	k.pressed[slot].Set(true)
	k.cancels[slot] = k.ctx.After(askKeycapPressDuration, func() {
		k.cancels[slot] = nil
		if !k.disposed {
			k.pressed[slot].Set(false)
		}
	})
}

func (k *askKeycapPressState) dispose() {
	if k == nil {
		return
	}
	k.disposed = true
	for i, cancel := range k.cancels {
		if cancel != nil {
			cancel()
			k.cancels[i] = nil
		}
	}
}

// renderAskCheckEnter 渲染提问卡对勾（单选右侧、多选键帽内与「其他」多选共用），从 0.68 缩放到 1 并从 0 淡入到 1；
// 减少动效时直接挂载终态。
func renderAskCheckEnter(key string, size float32, colorFn func() s.Color, reducedFn func() bool) {
	box := ui.Box().Key(key).Style(
		s.Width(size), s.Height(size),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	)
	box.Children(func() {
		ui.Icon(icons.Check).Style(s.Width(size), s.Height(size), s.TextColor(colorFn))
	})
	// 仅在挂载瞬间判定是否播入场，避免热切开关导致已静止的对勾重播。
	if reducedFn == nil || !ui.Untrack(reducedFn) {
		anim.AnimateFrom(
			box,
			s.Transform{Scale: askCheckFromScale, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)},
			s.Transform{Scale: 1, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)},
			0, 1,
			ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true},
		)
	}
}

func renderAskKeycap(key string, pal ui.Reader[theme.Palette], digit string, isMulti bool, selected, pressed ui.Reader[bool], reducedFn func() bool, topMargin float32) {
	showCheck := func() bool { return isMulti && selected.Get() }
	attrs := []s.Attr{
		s.Width(18), s.Height(18), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			cur, sel := pal.Get(), selected.Get()
			isDown := pressed != nil && pressed.Get() && (reducedFn == nil || !reducedFn())
			if isMulti && sel {
				bg := cur.Ink
				if isDown {
					bg = cur.Ink.Alpha(0.80)
				}
				return s.Of(s.Background(bg), s.BorderWidth(0))
			}
			bg := cur.Ink.Alpha(theme.Lerp(0.055, 0.10, cur.DarkMix))
			if sel {
				bg = cur.Ink.Alpha(theme.Lerp(0.12, 0.18, cur.DarkMix))
			}
			if isDown {
				bg = cur.Ink.Alpha(theme.Lerp(0.20, 0.28, cur.DarkMix))
			}
			if isMulti {
				return s.Of(s.Background(bg), s.BorderWidth(1), s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.11, 0.18, cur.DarkMix))))
			}
			return s.Background(bg)
		}),
		ui.LivePose(func() s.Transform {
			if pressed != nil && pressed.Get() && (reducedFn == nil || !reducedFn()) {
				return s.Transform{
					Scale:   askKeycapPressScale,
					Y:       askKeycapPressOffsetY,
					OriginX: s.Frac(0.5),
					OriginY: s.Frac(0.5),
				}
			}
			return s.Transform{OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
		}),
	}
	if topMargin > 0 {
		attrs = append(attrs, s.Margin(topMargin, 0, 0, 0))
	}
	ui.Box().Key(key).Style(attrs...).Children(func() {
		ui.Show(showCheck, func() {
			renderAskCheckEnter(
				key+"-check",
				11,
				theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Shell }),
				reducedFn,
			)
		})
		ui.Show(func() bool { return !showCheck() }, func() {
			ui.Text(digit).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"), s.SingleLine(true), s.TextColor(func() s.Color {
				if cur := pal.Get(); selected.Get() {
					return cur.Ink
				} else {
					return cur.InkMuted
				}
			}))
		})
	})
}
