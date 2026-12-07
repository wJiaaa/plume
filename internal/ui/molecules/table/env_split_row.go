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
func EnvironmentSplitRow(p theme.Palette, spec EnvironmentSplitRowSpec) ui.Element {
	if spec.OnClick == nil && spec.OnMenuClick != nil {
		return renderEnvSelectRow(p, spec)
	}
	return renderEnvSplitButtons(p, spec)
}

func renderEnvSelectRow(p theme.Palette, spec EnvironmentSplitRowSpec) ui.Element {
	disabled := spec.Disabled || spec.MenuDisabled
	label := envFirstNonEmpty(spec.AriaLabel, spec.Title)
	hoverAnim := theme.HoverAttr(p.Animating)

	baseBg := s.Transparent
	if spec.Open || spec.Working {
		baseBg = p.CardHover
	}
	attrs := make([]s.Attr, 0, 10)
	attrs = append(attrs, envRowBaseStyle, s.Radius(p.RBtn), s.Background(baseBg), hoverAnim)
	if disabled {
		attrs = append(attrs, envDisabledStyle)
	} else {
		attrs = append(attrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.CardHover)),
			s.FocusWithin(s.Background(p.CardHover)),
			s.Pressed(s.Background(p.Elevated)),
		)
		if spec.Busy {
			attrs = append(attrs, envBusyStyle)
		}
	}
	if spec.OpenFunc != nil {
		attrs = append(attrs, s.When(spec.OpenFunc, s.Background(p.CardHover)))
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
	iconAttr := envSplitColorAttr(p.InkFaint, p.Ink, lit, !disabled, true, spec.OpenFunc)
	titleAttr := envSplitColorAttr(p.Ink.Alpha(0.85), p.Ink, lit, !disabled, true, spec.OpenFunc)

	btn.Children(func() {
		ui.Row().Style(envInnerRowStyle).Children(func() {
			ui.Row().Style(envSelectMainRowStyle).Children(func() {
				renderEnvIconTitle(p, spec.Icon, spec.IconBitmap, spec.Title, iconAttr, titleAttr)
			})
			if !spec.HideMenu {
				renderEnvSplitSep(p, spec.Open, spec.OpenFunc, !disabled)
				ui.Box().Style(envSplitMenuBaseStyle).Children(func() {
					ui.Icon(icons.ChevronDown).Style(envIconSVGStyle, iconAttr)
				})
			}
		})
	})
	return btn
}

func renderEnvSplitButtons(p theme.Palette, spec EnvironmentSplitRowSpec) ui.Element {
	hoverAnim := theme.HoverAttr(p.Animating)
	mainLocked := spec.Working || spec.Feedback
	mainDisabled := mainLocked || spec.Disabled
	showMenu := !spec.HideMenu && spec.OnMenuClick != nil

	rowBg := envSelectColor(spec.Open || spec.Working, p.CardHover, s.Transparent)
	rowAttrs := []s.Attr{
		envSplitRowBaseStyle, s.Radius(p.RBtn), s.Background(rowBg),
		s.Hover(s.Background(p.CardHover)), s.FocusWithin(s.Background(p.CardHover)), hoverAnim,
	}
	if spec.OpenFunc != nil {
		rowAttrs = append(rowAttrs, s.When(spec.OpenFunc, s.Background(p.CardHover)))
	}
	row := applyKey(ui.Row(), spec.Key).Group().Style(rowAttrs...)
	if spec.Anchor != nil {
		row.Ref(spec.Anchor)
	}
	if spec.AriaLabel != "" {
		row.Label(spec.AriaLabel)
	}
	attachEnvHoverEnter(row, spec.OnHover)

	row.Children(func() {
		mainAttrs := make([]s.Attr, 0, 8)
		mainAttrs = append(mainAttrs, envSplitMainBaseStyle, s.Background(s.Transparent), hoverAnim)
		if !mainDisabled {
			mainAttrs = append(mainAttrs, s.Hover(s.Background(p.CardHover)), s.Pressed(s.Background(p.Elevated)))
			if spec.OnClick != nil {
				mainAttrs = append(mainAttrs, s.Cursor(s.CursorPointer))
			}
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

		iconAttr := envInteractiveTextAttr(envSelectColor(mainLocked, p.Ink, p.InkFaint), p.Ink, !mainDisabled && !mainLocked, false)
		titleAttr := envInteractiveTextAttr(envSelectColor(mainLocked, p.Ink, p.Ink.Alpha(0.85)), p.Ink, !mainDisabled && !mainLocked, false)
		mainBtn.Children(func() {
			ui.Row().Style(envSplitMainInStyle).Children(func() {
				renderEnvIconTitle(p, spec.Icon, spec.IconBitmap, spec.Title, iconAttr, titleAttr)
			})
		})
		if showMenu {
			renderEnvSplitSep(p, spec.Open, spec.OpenFunc, true)
			renderEnvSplitMenuButton(p, spec)
		}
	})
	return row
}

func renderEnvSplitMenuButton(p theme.Palette, spec EnvironmentSplitRowSpec) {
	hoverAnim := theme.HoverAttr(p.Animating)
	baseBg := envSelectColor(spec.Open, p.CardHover, s.Transparent)
	baseFg := envSelectColor(spec.Open, p.Ink, p.InkFaint)
	attrs := make([]s.Attr, 0, 9)
	attrs = append(attrs, envSplitMenuBaseStyle, s.Background(baseBg), s.TextColor(baseFg), hoverAnim)
	if spec.MenuDisabled {
		attrs = append(attrs, envDisabledStyle)
	} else {
		attrs = append(attrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
			s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
		)
	}
	if spec.OpenFunc != nil {
		attrs = append(attrs, s.When(spec.OpenFunc, s.Background(p.CardHover), s.TextColor(p.Ink)))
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

func renderEnvSplitSep(p theme.Palette, open bool, openFunc func() bool, followGroup bool) {
	attrs := make([]s.Attr, 0, 6)
	attrs = append(attrs, envSplitSepBaseStyle, s.Background(envSelectColor(open, p.LineFloat, s.Transparent)), theme.HoverAttr(p.Animating))
	if followGroup {
		attrs = append(attrs, s.GroupHover(s.Background(p.LineFloat)), s.GroupFocusWithin(s.Background(p.LineFloat)))
	}
	if openFunc != nil {
		attrs = append(attrs, s.When(openFunc, s.Background(p.LineFloat)))
	}
	ui.Box().Style(attrs...)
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
