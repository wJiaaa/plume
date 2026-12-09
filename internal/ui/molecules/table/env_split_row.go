// env_split_row.go 提供环境卡片分体操作行与整行下拉触发按钮原语 EnvironmentSplitRow。
// 零信号、零绑定实现悬停/焦点高亮与下拉锚点捕获，支持静态 Open 与响应式 OpenFunc 双通道。
package table

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// EnvironmentSplitRowSpec 描述环境卡片分体操作行或整行下拉触发按钮的状态与回调。
type EnvironmentSplitRowSpec struct {
	Key          string
	Icon         *ui.SVG
	IconBitmap   *ui.Bitmap
	Title        string
	Tip          string
	AriaLabel    string
	Disabled     bool
	Busy         bool
	Working      bool
	Feedback     bool
	Open         bool
	OpenFunc     func() bool // 可选响应式菜单展开态，传入时优先于 Open
	HideMenu     bool
	MenuDisabled bool
	MenuLabel    string
	MenuTip      string
	Anchor       *ui.Element // 捕获根元素引用，供下拉浮层锚定（取代 0.x 的 *ui.Handle）
	OnClick      func()
	OnMenuClick  func()
	OnHover      func()
}

// EnvironmentSplitRow 渲染分体操作行或整行下拉按钮：
// 当 OnClick == nil 且 OnMenuClick != nil 时渲染整行下拉按钮；其余情况渲染左半主按钮 + 悬停/展开竖线 + 右半 32px 下拉箭头。
func EnvironmentSplitRow(spec EnvironmentSplitRowSpec) ui.Element {
	r := theme.Reader()
	if spec.OnClick == nil && spec.OnMenuClick != nil {
		return renderEnvSelectRow(r, spec)
	}
	return renderEnvSplitButtons(r, spec)
}

func renderEnvSelectRow(r ui.Reader[theme.Palette], spec EnvironmentSplitRowSpec) ui.Element {
	disabled := spec.Disabled || spec.MenuDisabled
	label := envFirstNonEmpty(spec.AriaLabel, spec.Title)

	attrs := make([]s.Attr, 0, 5)
	attrs = append(attrs,
		envRowBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			baseBg := s.Transparent
			if spec.Open || spec.Working {
				baseBg = cur.CardHover
			}
			a := []s.Attr{s.Radius(cur.RBtn), s.Background(baseBg), theme.HoverAttr(cur.Animating)}
			if !disabled {
				a = append(a,
					s.Hover(s.Background(cur.CardHover)),
					s.FocusWithin(s.Background(cur.CardHover)),
					s.Pressed(s.Background(cur.Elevated)),
				)
			}
			if spec.OpenFunc != nil {
				a = append(a, s.When(spec.OpenFunc, s.Background(cur.CardHover)))
			}
			return s.Of(a...)
		}),
	)
	if disabled {
		attrs = append(attrs, envDisabledStyle)
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
		if spec.Busy {
			attrs = append(attrs, envBusyStyle)
		}
	}

	btn := applyKey(ui.ButtonBase(), spec.Key).Style(attrs...).Label(label).Disabled(disabled).DimDisabled(false)
	if !disabled {
		btn.Group()
		btn.OnClick(spec.OnMenuClick)
	}
	if spec.OpenFunc != nil {
		btn.Expanded(spec.OpenFunc)
	} else {
		btn.Expanded(spec.Open)
	}
	if spec.Anchor != nil {
		btn.Ref(spec.Anchor)
	}
	if spec.Tip != "" {
		btn.Tooltip(spec.Tip)
	}
	attachEnvHoverEnter(btn, spec.OnHover)

	lit := spec.Open || spec.Working
	iconAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return envSplitColorAttr(cur.InkFaint, cur.Ink, lit, !disabled, true, spec.OpenFunc)
	})
	titleAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return envSplitColorAttr(cur.Ink.Alpha(0.85), cur.Ink, lit, !disabled, true, spec.OpenFunc)
	})

	btn.Children(func() {
		ui.Row().Style(envInnerRowStyle).Children(func() {
			ui.Row().Style(envSelectMainRowStyle).Children(func() {
				renderEnvIconTitle(spec.Icon, spec.IconBitmap, spec.Title, iconAttr, titleAttr)
			})
			if !spec.HideMenu {
				renderEnvSplitSep(r, spec.Open, spec.OpenFunc, !disabled)
				ui.Box().Style(envSplitMenuBaseStyle).Children(func() {
					ui.Icon(icons.ChevronDown).Style(envIconSVGStyle, iconAttr)
				})
			}
		})
	})
	return btn
}

func renderEnvSplitButtons(r ui.Reader[theme.Palette], spec EnvironmentSplitRowSpec) ui.Element {
	mainLocked := spec.Working || spec.Feedback
	mainDisabled := mainLocked || spec.Disabled
	showMenu := !spec.HideMenu && spec.OnMenuClick != nil

	row := applyKey(ui.Row(), spec.Key).Group().Style(
		envSplitRowBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			rowBg := envSelectColor(spec.Open || spec.Working, cur.CardHover, s.Transparent)
			a := []s.Attr{
				s.Radius(cur.RBtn), s.Background(rowBg),
				s.Hover(s.Background(cur.CardHover)), s.FocusWithin(s.Background(cur.CardHover)),
				theme.HoverAttr(cur.Animating),
			}
			if spec.OpenFunc != nil {
				a = append(a, s.When(spec.OpenFunc, s.Background(cur.CardHover)))
			}
			return s.Of(a...)
		}),
	)
	if spec.Anchor != nil {
		row.Ref(spec.Anchor)
	}
	if spec.AriaLabel != "" {
		row.Label(spec.AriaLabel)
	}
	attachEnvHoverEnter(row, spec.OnHover)

	row.Children(func() {
		mainAttrs := make([]s.Attr, 0, 5)
		mainAttrs = append(mainAttrs,
			envSplitMainBaseStyle,
			s.Background(s.Transparent),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				if mainDisabled {
					return theme.HoverAttr(cur.Animating)
				}
				return s.Of(s.Hover(s.Background(cur.CardHover)), s.Pressed(s.Background(cur.Elevated)), theme.HoverAttr(cur.Animating))
			}),
		)
		if !mainDisabled && spec.OnClick != nil {
			mainAttrs = append(mainAttrs, s.Cursor(s.CursorPointer))
		}
		if !mainLocked && spec.Disabled {
			mainAttrs = append(mainAttrs, envDisabledStyle)
		}
		mainBtn := ui.ButtonBase().Key("main").Style(mainAttrs...).
			Label(envFirstNonEmpty(envIfString(!showMenu, spec.AriaLabel), spec.Title)).
			Disabled(mainDisabled).DimDisabled(false)
		if !mainDisabled {
			mainBtn.Group()
			if spec.OnClick != nil {
				mainBtn.OnClick(spec.OnClick)
			}
		}
		if spec.Tip != "" {
			mainBtn.Tooltip(spec.Tip)
		}

		iconAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return envInteractiveTextAttr(envSelectColor(mainLocked, cur.Ink, cur.InkFaint), cur.Ink, !mainDisabled && !mainLocked, false)
		})
		titleAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return envInteractiveTextAttr(envSelectColor(mainLocked, cur.Ink, cur.Ink.Alpha(0.85)), cur.Ink, !mainDisabled && !mainLocked, false)
		})
		mainBtn.Children(func() {
			ui.Row().Style(envSplitMainInStyle).Children(func() {
				renderEnvIconTitle(spec.Icon, spec.IconBitmap, spec.Title, iconAttr, titleAttr)
			})
		})
		if showMenu {
			renderEnvSplitSep(r, spec.Open, spec.OpenFunc, true)
			renderEnvSplitMenuButton(r, spec)
		}
	})
	return row
}

func renderEnvSplitMenuButton(r ui.Reader[theme.Palette], spec EnvironmentSplitRowSpec) {
	attrs := make([]s.Attr, 0, 4)
	attrs = append(attrs,
		envSplitMenuBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			baseBg := envSelectColor(spec.Open, cur.CardHover, s.Transparent)
			baseFg := envSelectColor(spec.Open, cur.Ink, cur.InkFaint)
			a := []s.Attr{s.Background(baseBg), s.TextColor(baseFg), theme.HoverAttr(cur.Animating)}
			if !spec.MenuDisabled {
				a = append(a,
					s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
					s.Pressed(s.Background(cur.Elevated), s.TextColor(cur.Ink)),
				)
			}
			if spec.OpenFunc != nil {
				a = append(a, s.When(spec.OpenFunc, s.Background(cur.CardHover), s.TextColor(cur.Ink)))
			}
			return s.Of(a...)
		}),
	)
	if spec.MenuDisabled {
		attrs = append(attrs, envDisabledStyle)
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
	}

	menuBtn := ui.ButtonBase().Key("menu").Style(attrs...).Disabled(spec.MenuDisabled).DimDisabled(false)
	if spec.OpenFunc != nil {
		menuBtn.Expanded(spec.OpenFunc)
	} else {
		menuBtn.Expanded(spec.Open)
	}
	if spec.MenuLabel != "" {
		menuBtn.Label(spec.MenuLabel)
	}
	if tip := envFirstNonEmpty(spec.MenuTip, spec.MenuLabel); tip != "" {
		menuBtn.Tooltip(tip)
	}
	if !spec.MenuDisabled {
		menuBtn.OnClick(spec.OnMenuClick)
	}
	menuBtn.Children(func() {
		ui.Icon(icons.ChevronDown).Style(envIconSVGStyle)
	})
}

func renderEnvSplitSep(r ui.Reader[theme.Palette], open bool, openFunc func() bool, followGroup bool) {
	ui.Box().Style(
		envSplitSepBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			a := []s.Attr{s.Background(envSelectColor(open, cur.LineFloat, s.Transparent)), theme.HoverAttr(cur.Animating)}
			if followGroup {
				a = append(a, s.GroupHover(s.Background(cur.LineFloat)), s.GroupFocusWithin(s.Background(cur.LineFloat)))
			}
			if openFunc != nil {
				a = append(a, s.When(openFunc, s.Background(cur.LineFloat)))
			}
			return s.Of(a...)
		}),
	)
}

func attachEnvHoverEnter(el ui.Element, onHover func()) {
	if onHover == nil {
		return
	}
	el.OnHover(func(in bool) {
		if in {
			onHover()
		}
	})
}

func envSplitColorAttr(base, hot s.Color, lit, interactive, includeFocus bool, openFunc func() bool) s.Attr {
	if lit {
		return s.TextColor(hot)
	}
	attr := envInteractiveTextAttr(base, hot, interactive, includeFocus)
	if openFunc != nil {
		return s.Of(attr, s.When(openFunc, s.TextColor(hot)))
	}
	return attr
}

func envFirstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func envIfString(cond bool, str string) string {
	if cond {
		return str
	}
	return ""
}
