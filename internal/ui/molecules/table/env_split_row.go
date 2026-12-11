// env_split_row.go 提供环境卡片分体操作行与整行下拉触发按钮原语 EnvironmentSplitRow。
// 零信号、零绑定实现悬停/焦点高亮与下拉锚点捕获，通过单一 Open 读取器响应展开态。
package table

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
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
	Open         func() bool // 可选菜单展开态读取器（nil 表示未展开）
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

	extra := make([]s.Attr, 0, 4)
	extra = append(extra,
		envRowBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			a := make([]s.Attr, 0, 4)
			if spec.Working {
				a = append(a, s.Background(cur.CardHover))
			}
			if !disabled {
				a = append(a, s.FocusWithin(s.Background(cur.CardHover)))
			}
			if spec.Open != nil {
				a = append(a, s.When(spec.Open, s.Background(cur.CardHover)))
			}
			return s.Of(a...)
		}),
	)
	if disabled {
		extra = append(extra, envDisabledStyle)
	} else if spec.Busy {
		extra = append(extra, envBusyStyle)
	}

	var tipFn func() string
	if spec.Tip != "" {
		tip := spec.Tip
		tipFn = func() string { return tip }
	}
	var onHover func(bool)
	if spec.OnHover != nil {
		cb := spec.OnHover
		onHover = func(in bool) {
			if in {
				cb()
			}
		}
	}
	var onClick func()
	if !disabled {
		onClick = spec.OnMenuClick
	}

	iconAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return envSplitColorAttr(cur.InkFaint, cur.Ink, envSplitColorOpts{
			lit:          spec.Working,
			interactive:  !disabled,
			includeFocus: true,
			openFunc:     spec.Open,
		})
	})
	titleAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return envSplitColorAttr(cur.Ink.Alpha(0.85), cur.Ink, envSplitColorOpts{
			lit:          spec.Working,
			interactive:  !disabled,
			includeFocus: true,
			openFunc:     spec.Open,
		})
	})

	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:         spec.Key,
		Label:       func() string { return label },
		Tooltip:     tipFn,
		Tone:        primitive.ToneGhost,
		Radius:      primitive.RadiusBtn,
		FillWidth:   true,
		MinHeight:   theme.HeightForm,
		Disabled:    func() bool { return disabled },
		Expanded:    spec.Open,
		HasExpanded: true,
		Ref:         spec.Anchor,
		ExtraStyle:  extra,
		OnHover:     onHover,
		OnClick:     onClick,
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(envInnerRowStyle).Children(func() {
				ui.Row().Style(envSelectMainRowStyle).Children(func() {
					renderEnvIconTitle(spec.Icon, spec.IconBitmap, spec.Title, iconAttr, titleAttr)
				})
				if !spec.HideMenu {
					renderEnvSplitSep(r, spec.Open, !disabled)
					ui.Box().Style(envSplitMenuBaseStyle).Children(func() {
						ui.Icon(icons.ChevronDown).Style(envIconSVGStyle, iconAttr)
					})
				}
			})
		},
	})
}

func renderEnvSplitButtons(r ui.Reader[theme.Palette], spec EnvironmentSplitRowSpec) ui.Element {
	mainLocked := spec.Working || spec.Feedback
	mainDisabled := mainLocked || spec.Disabled
	showMenu := !spec.HideMenu && spec.OnMenuClick != nil

	row := applyKey(ui.Row(), spec.Key).Group().Style(
		envSplitRowBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			rowBg := envSelectColor(spec.Working, cur.CardHover, s.Transparent)
			a := []s.Attr{
				s.Radius(cur.RBtn), s.Background(rowBg),
				s.Hover(s.Background(cur.CardHover)), s.FocusWithin(s.Background(cur.CardHover)),
				theme.HoverAttr(cur.Animating),
			}
			if spec.Open != nil {
				a = append(a, s.When(spec.Open, s.Background(cur.CardHover)))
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
		mainExtra := make([]s.Attr, 0, 3)
		mainExtra = append(mainExtra, envSplitMainBaseStyle)
		if !mainDisabled && spec.OnClick == nil {
			mainExtra = append(mainExtra, s.Cursor(s.CursorDefault))
		}
		if !mainLocked && spec.Disabled {
			mainExtra = append(mainExtra, envDisabledStyle)
		}
		var tipFn func() string
		if spec.Tip != "" {
			tip := spec.Tip
			tipFn = func() string { return tip }
		}
		var mainClick func()
		if !mainDisabled && spec.OnClick != nil {
			mainClick = spec.OnClick
		}
		mainLabel := envFirstNonEmpty(envIfString(!showMenu, spec.AriaLabel), spec.Title)
		iconAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return envInteractiveTextAttr(envSelectColor(mainLocked, cur.Ink, cur.InkFaint), cur.Ink, !mainDisabled && !mainLocked, false)
		})
		titleAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return envInteractiveTextAttr(envSelectColor(mainLocked, cur.Ink, cur.Ink.Alpha(0.85)), cur.Ink, !mainDisabled && !mainLocked, false)
		})
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        "main",
			Label:      func() string { return mainLabel },
			Tooltip:    tipFn,
			Tone:       primitive.ToneGhost,
			Radius:     primitive.RadiusNone,
			Disabled:   func() bool { return mainDisabled },
			ExtraStyle: mainExtra,
			OnClick:    mainClick,
			Children: func(primitive.InteractiveState) {
				ui.Row().Style(envSplitMainInStyle).Children(func() {
					renderEnvIconTitle(spec.Icon, spec.IconBitmap, spec.Title, iconAttr, titleAttr)
				})
			},
		})
		if showMenu {
			renderEnvSplitSep(r, spec.Open, true)
			renderEnvSplitMenuButton(r, spec)
		}
	})
	return row
}

func renderEnvSplitMenuButton(r ui.Reader[theme.Palette], spec EnvironmentSplitRowSpec) {
	extra := make([]s.Attr, 0, 3)
	extra = append(extra,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			a := []s.Attr{s.TextColor(cur.InkFaint)}
			if !spec.MenuDisabled {
				a = append(a, s.Hover(s.TextColor(cur.Ink)), s.Pressed(s.TextColor(cur.Ink)))
			}
			if spec.Open != nil {
				a = append(a, s.When(spec.Open, s.Background(cur.CardHover), s.TextColor(cur.Ink)))
			}
			return s.Of(a...)
		}),
	)
	if spec.MenuDisabled {
		extra = append(extra, envDisabledStyle)
	}

	var labelFn func() string
	if spec.MenuLabel != "" {
		lbl := spec.MenuLabel
		labelFn = func() string { return lbl }
	}
	var tipFn func() string
	if tip := envFirstNonEmpty(spec.MenuTip, spec.MenuLabel); tip != "" {
		tipFn = func() string { return tip }
	}
	var onClick func()
	if !spec.MenuDisabled {
		onClick = spec.OnMenuClick
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:         "menu",
		Label:       labelFn,
		Tooltip:     tipFn,
		Tone:        primitive.ToneGhost,
		Radius:      primitive.RadiusNone,
		Width:       theme.HeightForm,
		Height:      theme.HeightForm,
		Justify:     s.Center,
		ShrinkZero:  true,
		Disabled:    func() bool { return spec.MenuDisabled },
		Expanded:    spec.Open,
		HasExpanded: true,
		ExtraStyle:  extra,
		OnClick:     onClick,
		Children: func(primitive.InteractiveState) {
			ui.Icon(icons.ChevronDown).Style(envIconSVGStyle)
		},
	})
}

func renderEnvSplitSep(r ui.Reader[theme.Palette], openFunc func() bool, followGroup bool) {
	ui.Box().Style(
		envSplitSepBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			a := []s.Attr{s.Background(s.Transparent), theme.HoverAttr(cur.Animating)}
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

type envSplitColorOpts struct {
	lit          bool
	interactive  bool
	includeFocus bool
	openFunc     func() bool
}

func envSplitColorAttr(base, hot s.Color, opts envSplitColorOpts) s.Attr {
	if opts.lit {
		return s.TextColor(hot)
	}
	attr := envInteractiveTextAttr(base, hot, opts.interactive, opts.includeFocus)
	if opts.openFunc != nil {
		return s.Of(attr, s.When(opts.openFunc, s.TextColor(hot)))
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
