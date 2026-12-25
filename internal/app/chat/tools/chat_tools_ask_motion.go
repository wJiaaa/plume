// chat_tools_ask_motion.go 实现提问卡 28×28 字母键帽/复选框、对勾缩放淡入与 150ms 按压反馈状态（计时器归属卡片生命周期）。
package tools

import (
	"fmt"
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

// askLetterLabel 返回选项对应的字母键帽文本（A..Z），超出 26 项时回落数字序号。
func askLetterLabel(idx int) string {
	if idx >= 0 && idx < 26 {
		return string(rune('A' + idx))
	}
	return fmt.Sprintf("%d", idx+1)
}

// askKeycapPressState 维护单张提问卡各键帽（0..optCount-1 为选项，optCount 为自定义行）的按压信号与独立定时复位器。
// 因为选中自定义行获焦会卸载快捷键子树，所以计时器必须挂在卡片作用域的 ui.OnCleanup，而不是快捷键子树里。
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

// renderAskCheckEnter 渲染提问卡对勾（多选复选框与单选选中态共用），从 0.68 缩放到 1 并从 0 淡入到 1；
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

func renderAskKeycap(
	key string,
	pal ui.Reader[theme.Palette],
	letter string,
	isMulti bool,
	selected, pressed ui.Reader[bool],
	reducedFn func() bool,
	topMargin float32,
) {
	if isMulti {
		renderAskMultiCheckbox(key, pal, selected, pressed, reducedFn, topMargin)
		return
	}
	attrs := []s.Attr{
		s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			cur, sel := pal.Get(), selected.Get()
			isDown := pressed != nil && pressed.Get() && (reducedFn == nil || !reducedFn())
			bg := cur.Ink.Alpha(theme.Lerp(0.05, 0.08, cur.DarkMix))
			if sel {
				bg = cur.Ink.Alpha(theme.Lerp(0.11, 0.16, cur.DarkMix))
			}
			if isDown {
				bg = cur.Ink.Alpha(theme.Lerp(0.32, 0.38, cur.DarkMix))
			}
			return s.Of(s.Radius(cur.RSM), s.Background(bg))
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
		ui.Text(letter).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
			s.TextColor(func() s.Color {
				cur := pal.Get()
				if selected.Get() {
					return cur.Ink
				}
				return cur.InkMuted
			}),
		)
	})
}

func renderAskMultiCheckbox(
	key string,
	pal ui.Reader[theme.Palette],
	selected, pressed ui.Reader[bool],
	reducedFn func() bool,
	topMargin float32,
) {
	wrapAttrs := []s.Attr{
		s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	}
	if topMargin > 0 {
		wrapAttrs = append(wrapAttrs, s.Margin(topMargin, 0, 0, 0))
	}
	ui.Box().Key(key).Style(wrapAttrs...).Children(func() {
		ui.Box().Style(
			s.Width(18), s.Height(18), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				cur, sel := pal.Get(), selected.Get()
				if sel {
					return s.Of(s.Background(cur.Ink), s.BorderWidth(0))
				}
				return s.Of(s.Background(s.Transparent), s.BorderWidth(1.5), s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.22, 0.28, cur.DarkMix))))
			}),
			ui.LivePose(func() s.Transform {
				if pressed != nil && pressed.Get() && (reducedFn == nil || !reducedFn()) {
					return s.Transform{Scale: askKeycapPressScale, Y: askKeycapPressOffsetY, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
				}
				return s.Transform{OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
			}),
		).Children(func() {
			ui.Show(selected.Get, func() {
				renderAskCheckEnter(
					key+"-check",
					11,
					theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Shell }),
					reducedFn,
				)
			})
		})
	})
}

func buildAskMetaPill(label func() string, pal ui.Reader[theme.Palette]) {
	ui.Box().Style(s.Padding(1, 7), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RPill), s.Background(cur.Ink.Alpha(theme.Lerp(0.05, 0.09, cur.DarkMix))))
		})).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(palMuted(pal)), s.SingleLine(true))
	})
}

func askChoiceAttr(p theme.Palette, selected, reduced bool) s.Attr {
	d := p.DarkMix
	if selected {
		return s.Of(
			s.Radius(p.RBtn),
			theme.HoverAttr(p.Animating || reduced),
			s.Background(p.Ink.Alpha(theme.Lerp(0.06, 0.11, d))),
		)
	}
	return s.Of(
		s.Radius(p.RBtn),
		theme.HoverAttr(p.Animating || reduced),
		s.Background(s.Transparent),
		s.Hover(s.Background(p.Ink.Alpha(theme.Lerp(0.04, 0.07, d)))),
	)
}
