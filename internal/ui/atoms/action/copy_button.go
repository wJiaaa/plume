// copy_button.go 提供带 1.8s 对勾反馈与自动定时复位的复制图标/胶囊按钮。
package action

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// CopyFeedbackDuration 是复制成功后保持对勾状态的标准时长（对齐 Arc CopyButton 1800ms）。
const CopyFeedbackDuration = 1800 * time.Millisecond

var copyCheckPopAttr = s.Of(
	s.Enter(s.Scale(0.68)),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0.25}},
		Pose:      true,
	}),
)

// CopySpec 描述复制按钮的尺寸、文本来源与外部状态信号。
type CopySpec struct {
	Key      string
	Label    string
	Tooltip  string
	Text     string
	TextFunc func() string    // 可选动态取词回调，非空时在点击瞬间调用（优先于 Text）
	Copied   *ui.Signal[bool] // 可选外部已复制状态信号（供父行保持悬停显示）；为 nil 时由组件内部托管
	Size     float32
	IconSize float32
	Radius   float32
	IdleBg   s.Color
	HoverBg  s.Color
	IdleFg   s.Color
	HoverFg  s.Color
	OnWrite  func(text string) // 可选自定义写入钩子（测试注入用，默认写系统剪贴板）
}

func bindCopyFeedback(c *ui.Context, external *ui.Signal[bool], text string, textFunc func() string, onWrite func(string)) (*ui.Signal[bool], func()) {
	copied := external
	if copied == nil {
		copied = ui.NewSignal(false)
	}
	var cancel func()
	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stopTimer)
	trigger := func() {
		payload := text
		if textFunc != nil {
			payload = textFunc()
		}
		if onWrite != nil {
			onWrite(payload)
		} else {
			c.WriteClipboard(payload)
		}
		copied.Set(true)
		stopTimer()
		cancel = c.After(CopyFeedbackDuration, func() {
			cancel = nil
			copied.Set(false)
		})
	}
	return copied, trigger
}

// CopyButton 渲染带 1.8s 已复制对勾反馈的复制图标按钮，返回按钮元素与已复制状态信号。
func CopyButton(p theme.Palette, spec CopySpec) (ui.Element, *ui.Signal[bool]) {
	c := ui.Current()
	size := spec.Size
	if size <= 0 {
		size = theme.HeightSM
	}
	iconSize := spec.IconSize
	if iconSize <= 0 {
		switch {
		case size >= theme.HeightCompact:
			iconSize = 12.5
		case size >= theme.HeightSM:
			iconSize = 13.5
		default:
			iconSize = 12
		}
	}
	radius := spec.Radius
	if radius <= 0 {
		if size >= theme.HeightCompact {
			radius = p.RBtn
		} else {
			radius = p.RSM
		}
	}
	label := spec.Label
	if label == "" {
		label = "Copy"
	}
	tip := spec.Tooltip
	if tip == "" {
		tip = label
	}

	bg := spec.IdleBg
	if !bg.IsSet() {
		bg = s.Transparent
	}
	hoverBg := spec.HoverBg
	if !hoverBg.IsSet() {
		hoverBg = p.CardHover
	}
	fg := spec.IdleFg
	if !fg.IsSet() {
		fg = p.Icon
	}
	hoverFg := spec.HoverFg
	if !hoverFg.IsSet() {
		hoverFg = p.Ink
	}

	copied, onCopy := bindCopyFeedback(c, spec.Copied, spec.Text, spec.TextFunc, spec.OnWrite)

	attrs := []s.Attr{
		s.Width(size), s.Height(size),
		s.Radius(radius),
		s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(bg),
		s.TextColor(fg),
		s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
	}
	if p.Reduced {
		attrs = append(attrs,
			s.Pressed(s.Background(p.Elevated), s.TextColor(hoverFg)),
			theme.HoverAttr(p.Animating),
		)
	} else {
		attrs = append(attrs,
			s.Pressed(s.Background(p.Elevated), s.TextColor(hoverFg), s.Scale(theme.PressScaleDown)),
			theme.HoverWithAttr(motion.ButtonTransitionSpec(), p.Animating),
		)
	}
	attrs = append(attrs, s.When(copied,
		s.TextColor(p.Ok),
		s.Hover(s.TextColor(p.Ok)),
		s.Pressed(s.TextColor(p.Ok)),
	))

	btn := ui.ButtonBase().Key(spec.Key).Group().Style(attrs...).Label(label).Tooltip(tip).OnClick(onCopy)
	btn.Children(func() {
		ui.Show(copied, func() {
			slotAttrs := []s.Attr{
				s.Width(iconSize), s.Height(iconSize),
				s.Align(s.Center), s.Justify(s.Center),
			}
			if !p.Reduced {
				slotAttrs = append(slotAttrs, copyCheckPopAttr)
			}
			ui.Box().Key(spec.Key + "-check").Style(slotAttrs...).Children(func() {
				ui.Icon(icons.Check).Style(s.Width(iconSize), s.Height(iconSize))
			})
		}, func() {
			AnimatedIconGroup(spec.Key+"-copy-anim", icons.Copy, iconSize, s.Color{}, p.Reduced)
		})
	})
	return btn, copied
}

// CopyPillSpec 描述带文字标签的固定宽度复制按钮参数，用于代码块与工具卡片顶栏。
type CopyPillSpec struct {
	Key        string
	Label      string
	Tooltip    string
	CopyText   string
	CopiedText string
	Text       string
	TextFunc   func() string
	Copied     *ui.Signal[bool]
	Height     float32
	FontSize   float32
	IconSize   float32
	Radius     float32
	Ink        s.Color
	OnWrite    func(text string)
}

// CopyPillButton 渲染锁定固定宽度、零横向跳动与零白色遮罩的图标+文字复制按钮（支持 Lucide Animated 与对勾弹性弹出）。
func CopyPillButton(p theme.Palette, spec CopyPillSpec) (ui.Element, *ui.Signal[bool]) {
	c := ui.Current()
	copyText := spec.CopyText
	if copyText == "" {
		copyText = "Copy"
	}
	copiedText := spec.CopiedText
	if copiedText == "" {
		copiedText = "Copied"
	}
	label := spec.Label
	if label == "" {
		label = copyText
	}
	tip := spec.Tooltip
	if tip == "" {
		tip = label
	}
	height := spec.Height
	if height <= 0 {
		height = 26
	}
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = 12
	}
	iconSize := spec.IconSize
	if iconSize <= 0 {
		iconSize = 13.5
	}
	radius := spec.Radius
	if radius <= 0 {
		radius = p.RSM
	}
	ink := spec.Ink
	if !ink.IsSet() || ink.A == 0 {
		ink = p.Ink
	}

	wCopy := ui.ShapeText(copyText, s.FontSize(fontSize), 0).Width
	wCopied := ui.ShapeText(copiedText, s.FontSize(fontSize), 0).Width
	padX := float32(8)
	gap := float32(5)
	if height <= 22 {
		padX = 6
		gap = 4
	}
	stableW := float32(math.Ceil(float64(max(wCopy, wCopied)))) + iconSize + gap + padX*2 + 6

	copied, onCopy := bindCopyFeedback(c, spec.Copied, spec.Text, spec.TextFunc, spec.OnWrite)

	attrs := []s.Attr{
		s.Height(height), s.Width(stableW),
		s.Padding(0, padX),
		s.Radius(radius),
		s.Justify(s.Center), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.NoShrink(true),
		s.Background(s.Transparent),
		s.TextColor(ink.Alpha(0.74)),
		s.Hover(s.Background(ink.Alpha(0.07)), s.TextColor(ink)),
	}
	if p.Reduced {
		attrs = append(attrs,
			s.Pressed(s.Background(ink.Alpha(0.12)), s.TextColor(ink)),
			theme.HoverAttr(p.Animating),
		)
	} else {
		attrs = append(attrs,
			s.Pressed(s.Background(ink.Alpha(0.12)), s.TextColor(ink), s.Scale(theme.PressScaleDown)),
			theme.HoverWithAttr(motion.ButtonTransitionSpec(), p.Animating),
		)
	}
	attrs = append(attrs, s.When(copied,
		s.TextColor(p.Ok),
		s.Hover(s.TextColor(p.Ok)),
		s.Pressed(s.TextColor(p.Ok)),
	))

	btn := ui.ButtonBase().Key(spec.Key).Group().Style(attrs...).Label(label).Tooltip(tip).OnClick(onCopy)
	btn.Children(func() {
		ui.Row().Style(s.Gap(gap), s.Align(s.Center)).Children(func() {
			ui.Show(copied, func() {
				slotAttrs := []s.Attr{
					s.Width(iconSize), s.Height(iconSize),
					s.Align(s.Center), s.Justify(s.Center),
					s.NoShrink(true),
				}
				if !p.Reduced {
					slotAttrs = append(slotAttrs, copyCheckPopAttr)
				}
				ui.Box().Key(spec.Key + "-ico-copied").Style(slotAttrs...).Children(func() {
					ui.Icon(icons.Check).Style(s.Width(iconSize), s.Height(iconSize))
				})
			}, func() {
				AnimatedIconGroup(spec.Key+"-ico-copy", icons.Copy, iconSize, s.Color{}, p.Reduced)
			})
			ui.Text(func() string {
				if copied.Get() {
					return copiedText
				}
				return copyText
			}).Key(spec.Key+"-txt").Style(s.FontSize(fontSize), s.SingleLine(true)).Unselectable()
		})
	})
	return btn, copied
}
