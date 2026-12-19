// inline_confirm.go 提供行内就地确认：列表里移出一项这类操作点下去后，这一行原地变成一句问话和「取消 / 确认」，不另弹确认框。
// 确认条从行右端的触发按钮处展开盖住整行，焦点落在确认按钮上：回车确认，Esc 或「取消」收回并把焦点还给触发按钮。
// 刚展开的一小会儿不接受确认，免得双击触发按钮时第二下正好点中确认。确认后由调用方把这一行移出列表，行按 InlineConfirmRowExit 收起。
package form

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// InlineConfirmGuard 是确认条展开后不接受确认的时长。
const InlineConfirmGuard = 280 * time.Millisecond

const (
	inlineConfirmMorphDur  = 300 * time.Millisecond // 确认条展开：无回弹的弹簧
	inlineConfirmSmoothDur = 280 * time.Millisecond // 确认后整行收起
	inlineConfirmSnappyDur = 200 * time.Millisecond // 取消时收回
)

// InlineConfirmSpec 描述一行的就地确认条。确认条绝对定位盖住所在的行，行本身要能容纳绝对定位的子元素。
type InlineConfirmSpec struct {
	Key          string
	Open         func() bool                 // 这一行此刻是否在确认
	Question     func() string               // 问话，例如「把小猫移出开发群？」
	ConfirmLabel func() string               // 确认按钮文案，例如「移出」
	CancelLabel  func() string               // 取消按钮文案
	Background   func(theme.Palette) s.Color // 盖住整行的底色，和行所在的卡片一致
	PadX         float32                     // 左右内边距，和行本身一致，问话与行里原来的内容左对齐
	Return       *ui.Element                 // 收回后把焦点还给它，通常是触发按钮
	OnConfirm    func()                      // 过了 InlineConfirmGuard 之后点确认或按回车时调用
	OnCancel     func()                      // 点取消或按 Esc 时调用，调用方在这里让 Open 变假
}

// InlineConfirm 在当前父元素里画就地确认条；Open 为假时不画。
func InlineConfirm(spec InlineConfirmSpec) {
	c, r := ui.Current(), theme.Reader()
	reduced := theme.ReducedOf(r)
	var openedAt time.Time
	confirm := func() {
		if c.Now().Sub(openedAt) >= InlineConfirmGuard && spec.OnConfirm != nil {
			spec.OnConfirm()
		}
	}
	cancel := func() {
		if spec.OnCancel != nil {
			spec.OnCancel()
		}
		if spec.Return != nil {
			spec.Return.Focus()
		}
	}
	ui.Show(spec.Open, func() {
		openedAt = c.Now()
		ui.Row().Key(spec.Key).Style(
			s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Padding(0, spec.PadX), s.Gap(theme.Space8), s.Align(s.Center),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Background(spec.Background(cur)) }),
			theme.MotionAttr(inlineConfirmMotion(ui.Untrack(reduced))),
		).OnKey(func(ev ui.KeyEvent) bool {
			switch ev.Key {
			case ui.KeyEscape:
				cancel()
			case ui.KeyEnter:
				confirm()
			default:
				return false
			}
			return true
		}).Children(func() {
			ui.Text(spec.Question).Style(
				s.FontSize(theme.FontBody), s.LineHeight(1.35), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			action.Button(action.ButtonSpec{Key: spec.Key + "-cancel", Label: spec.CancelLabel, Tone: action.ToneGhost, Size: action.SizeSM, OnClick: cancel})
			action.Button(action.ButtonSpec{Key: spec.Key + "-ok", Label: spec.ConfirmLabel, Tone: action.ToneDanger, Size: action.SizeSM, OnClick: confirm}).AutoFocus()
		})
	})
}

// inlineConfirmMotion 是确认条的进出：从右端的触发按钮处向左展开，取消时收回右端；减少动效时只淡入淡出。
func inlineConfirmMotion(reduced bool) motion.Spec {
	if reduced {
		return motion.Spec{
			Transition: ui.Transition{Animation: ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut}, Opacity: true},
			Enter:      s.Opacity(0), Exit: s.Opacity(0), HasEnter: true, HasExit: true,
		}
	}
	folded := s.Of(s.ClipInset(s.Inset{Left: 88, Percent: true}), s.Opacity(0))
	return motion.Spec{
		Transition: ui.Transition{
			Animation: ui.Animation{Spring: ui.SpringOptions{Duration: inlineConfirmMorphDur, Bounce: 0}},
			ClipInset: true, Opacity: true, ExitDuration: inlineConfirmSnappyDur, ExitEase: motion.EaseOut,
		},
		Enter: folded, Exit: folded, HasEnter: true, HasExit: true,
	}
}

// InlineConfirmRowExit 是确认后整行离开列表时的收起：高度收到 0 并淡出；减少动效时只淡出。挂在列表的行上。
func InlineConfirmRowExit() s.Attr {
	if ui.Untrack(theme.ReducedOf(theme.Reader())) {
		return theme.MotionAttr(motion.Spec{
			Transition: ui.Transition{Animation: ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut}, Opacity: true},
			Exit:       s.Opacity(0), HasExit: true,
		})
	}
	return theme.MotionAttr(motion.Spec{
		Transition: ui.Transition{Animation: ui.Animation{Spring: ui.SpringOptions{Duration: inlineConfirmSmoothDur, Bounce: 0}}, Opacity: true},
		Exit:       s.Of(s.Collapse(true), s.Opacity(0)), HasExit: true,
	})
}
