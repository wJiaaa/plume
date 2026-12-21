// buttons.go 提供输入框工具栏两端的圆形按钮：发送/停止键（SendButton）和图标工具键（ToolButton，如添加附件），
// 悬停放大、按下回弹用同一根短弹簧，减弱动效时瞬切。
package composer

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// SendButtonSize 是发送键直径，调用方按它给工具栏预留宽度。
	SendButtonSize float32 = 28
	// ToolButtonSize 是工具栏图标键的直径。
	ToolButtonSize float32 = 28
	// BarGap 是工具栏里相邻按钮的间距。
	BarGap float32 = 4

	sendHoverScale  float32 = 1.06
	sendPressScale  float32 = 0.92
	toolHoverScale  float32 = 1.04
	toolIconSize    float32 = 15
	sendIconSize    float32 = 15
	stopIconSize    float32 = 15.5
	toolDimOpacity  float32 = 0.45
	idleInkAlpha    float32 = 0.14
	idleIconAlpha   float32 = 0.62
	darkSoftenRatio float32 = 0.16
)

// microSpring 是工具栏按钮缩放用的短弹簧：170ms、轻微回弹。
var microSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 170 * time.Millisecond, Bounce: 0.22}}

// SendMode 是发送键当前的形态。
type SendMode uint8

const (
	// SendIdle 表示没有可发的内容：淡色、不可点。
	SendIdle SendMode = iota
	// SendStop 表示正在回复且没有新内容：显示停止方块。
	SendStop
	// SendReady 表示可以发送。
	SendReady
)

// SendButtonSpec 描述右下角的发送/停止键。
type SendButtonSpec struct {
	Key string
	// Mode 返回当前形态；组件内部会用 Memo 稳定它。
	Mode      func() SendMode
	SendLabel func() string
	// SendTooltip 可选；为空时回退使用 SendLabel。
	SendTooltip func() string
	StopLabel   func() string
	OnSend      func()
	OnStop      func()
	// Reduced 为真时缩放瞬切；nil 时跟随系统「减弱动效」。
	Reduced func() bool
}

// SendButton 渲染发送/停止键。可发送时实心墨色，悬停放大、按下回弹；停止态换成方块图标。
func SendButton(spec SendButtonSpec) ui.Element {
	pal := theme.Reader()
	reduced := spec.Reduced
	if reduced == nil {
		reduced = theme.ReducedOf(pal)
	}
	hovered, pressed := ui.NewSignal(false), ui.NewSignal(false)
	mode := ui.NewMemo(func() SendMode {
		if spec.Mode == nil {
			return SendIdle
		}
		return spec.Mode()
	})
	scale := theme.AnimateToOrJump(func() float32 {
		switch {
		case mode.Get() == SendIdle:
			return 1
		case pressed.Get():
			return sendPressScale
		case hovered.Get():
			return sendHoverScale
		default:
			return 1
		}
	}, microSpring, reduced)
	label := func() string {
		if mode.Get() == SendStop {
			return readLabel(spec.StopLabel)
		}
		return readLabel(spec.SendLabel)
	}
	tooltip := func() string {
		if mode.Get() == SendStop {
			return readLabel(spec.StopLabel)
		}
		if spec.SendTooltip != nil {
			return spec.SendTooltip()
		}
		return readLabel(spec.SendLabel)
	}
	isStop := ui.NewMemo(func() bool { return mode.Get() == SendStop })
	btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          spec.Key,
		Label:        label,
		Tooltip:      tooltip,
		Tone:         primitive.ToneBare,
		Width:        SendButtonSize,
		Height:       SendButtonSize,
		CustomRadius: SendButtonSize / 2,
		Justify:      s.Center,
		ShrinkZero:   true,
		Disabled:     func() bool { return mode.Get() == SendIdle },
		OnHover:      hovered.Set,
		ExtraStyle: []s.Attr{
			theme.HoverOf(pal),
			centerScalePose(scale),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				if mode.Get() == SendIdle {
					return s.Background(cur.Ink.Alpha(idleInkAlpha))
				}
				// 深色下略微柔化主按钮白度，避免暗画布右下角出现刺眼的亮白圆点。
				base := cur.Ink.MixOklab(cur.Shell, darkSoftenRatio*cur.DarkMix)
				bg := base
				if pressed.Get() {
					bg = base.Alpha(0.76)
				} else if hovered.Get() {
					bg = cur.Ink.Alpha(0.92)
				}
				return s.Background(bg)
			}),
		},
		OnClick: func() {
			switch mode.Peek() {
			case SendStop:
				if spec.OnStop != nil {
					spec.OnStop()
				}
			case SendReady:
				if spec.OnSend != nil {
					spec.OnSend()
				}
			}
		},
		Children: func(primitive.InteractiveState) {
			ui.Box().Style(s.NoShrink(true), s.TextColor(func() s.Color {
				cur := pal.Get()
				if mode.Get() == SendIdle {
					return cur.Icon.Alpha(idleIconAlpha)
				}
				return cur.Float
			})).Children(func() {
				ui.DynamicOn(isStop.Get, func(stop bool) {
					icon, size := icons.Send, sendIconSize
					if stop {
						icon, size = icons.Stop, stopIconSize
					}
					action.AnimatedIcon(spec.Key+"-ico", icon, size, s.Color{}, func() bool {
						return mode.Get() != SendIdle && hovered.Get()
					})
				})
			})
		},
	})
	// 空输入禁用态依赖 MyGo 原生禁用透明度降暗，与主对话一直以来的外观一致。
	btn.DimDisabled(true)
	bindPressState(btn, func() bool { return mode.Peek() != SendIdle }, pressed)
	return btn
}

// ToolButtonSpec 描述工具栏里的一个圆形图标键，例如左下角的「添加附件」。
type ToolButtonSpec struct {
	Key      string
	Icon     *ui.SVG
	Label    func() string
	Tooltip  func() string
	Disabled bool
	OnClick  func()
	// Reduced 为真时缩放瞬切；nil 时跟随系统「减弱动效」。
	Reduced func() bool
}

// ToolButton 渲染工具栏图标键：悬停浅底并微微放大，按下加深并回弹；禁用时整体半透明。
func ToolButton(spec ToolButtonSpec) ui.Element {
	pal := theme.Reader()
	reduced := spec.Reduced
	if reduced == nil {
		reduced = theme.ReducedOf(pal)
	}
	hovered, pressed := ui.NewSignal(false), ui.NewSignal(false)
	var extra []s.Attr
	if spec.Disabled {
		extra = append(extra, s.Opacity(toolDimOpacity))
	} else {
		scale := theme.AnimateToOrJump(func() float32 {
			if pressed.Get() {
				return theme.PressScaleDown
			}
			if hovered.Get() {
				return toolHoverScale
			}
			return 1
		}, microSpring, reduced)
		extra = append(extra, centerScalePose(scale), theme.HoverOf(pal), theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if pressed.Get() {
				return s.Background(cur.Elevated)
			}
			if hovered.Get() {
				return s.Background(cur.CardHover)
			}
			return s.Background(s.Transparent)
		}))
	}
	disabled := spec.Disabled
	box := primitive.ClickableBoxSpec{
		Key:          spec.Key,
		Label:        spec.Label,
		Tooltip:      spec.Tooltip,
		Tone:         primitive.ToneBare,
		Width:        ToolButtonSize,
		Height:       ToolButtonSize,
		CustomRadius: ToolButtonSize / 2,
		Justify:      s.Center,
		ShrinkZero:   true,
		Disabled:     func() bool { return disabled },
		ExtraStyle:   extra,
		Children: func(primitive.InteractiveState) {
			ui.Box().Style(s.NoShrink(true), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Icon }))).Children(func() {
				action.AnimatedIcon(spec.Key+"-ico", spec.Icon, toolIconSize, s.Color{}, func() bool {
					return !disabled && hovered.Get()
				})
			})
		},
	}
	if !disabled {
		box.OnHover = hovered.Set
		box.OnClick = spec.OnClick
	}
	btn := primitive.ClickableBox(box)
	if !disabled {
		bindPressState(btn, nil, pressed)
	}
	return btn
}

// bindPressState 把左键按下、松开写进 dst；active 为 nil 或返回真时才记按下。
func bindPressState(el ui.Element, active func() bool, dst *ui.Signal[bool]) {
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && (active == nil || active()) {
			dst.Set(true)
		} else if ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel {
			dst.Set(false)
		}
	})
}

// centerScalePose 以元素中心为原点按 sc 缩放；sc 为 1 时不挂变换。
func centerScalePose(sc *ui.Animated) s.Attr {
	return ui.LivePose(func() s.Transform {
		if v := sc.Get(); v != 1 {
			return s.Transform{Scale: v, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
		}
		return s.Transform{}
	})
}

func readLabel(fn func() string) string {
	if fn == nil {
		return ""
	}
	return fn()
}
