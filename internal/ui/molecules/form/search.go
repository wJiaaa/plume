// search.go 提供卡片式搜索框（SearchBox）与浮层顶部 34px 无内框搜索栏（PopoverSearchBar）。
package form

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// SearchBoxSpec 描述面板与设置页通用的带边框搜索输入框。
type SearchBoxSpec struct {
	BoxKey         string
	InputKey       string
	ClearKey       string
	Query          *ui.Signal[string]
	Label          string
	Placeholder    string
	ClearLabel     string
	ClearLabelFunc func() string // 可选响应式清除按钮文案，非空时优先于 ClearLabel
	Height         float32
	FontSize       float32
	IconSize       float32
	PadX           float32
	Ref            *ui.Element // 可选输入框元素引用捕获（替代 0.x 的 Handle *ui.Handle）
	OnChange       func(string)
}

// SearchBox 渲染带左侧放大镜图标与条件清除按钮的卡片式搜索输入框。
func SearchBox(spec SearchBoxSpec) ui.Element {
	r := theme.Reader()
	h := spec.Height
	if h <= 0 {
		h = theme.HeightMD
	}
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontSmall
	}
	iconSize := spec.IconSize
	if iconSize <= 0 {
		iconSize = 13
	}
	padX := spec.PadX
	if padX <= 0 {
		padX = theme.Space8
	}
	clearLabel := spec.ClearLabel
	if clearLabel == "" {
		clearLabel = "Clear search"
	}
	query := spec.Query
	if query == nil {
		query = ui.NewSignal("")
	}

	field := ui.Row().Key(spec.BoxKey).Style(
		s.Grow(1), s.MinWidth(0), s.Height(h),
		s.Padding(0, padX), s.Gap(theme.Space6),
		s.BorderWidth(1), s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			focusBorder := cur.InkFaint.Alpha(0.55)
			return s.Of(
				s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft),
				s.Hover(s.BorderColor(focusBorder)),
				s.FocusWithin(s.BorderColor(focusBorder)),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			)
		}),
	)
	field.Children(func() {
		ui.Icon(icons.Search).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.NoShrink(true))
		ti := ui.TextInputBase(query).Placeholder(spec.Placeholder)
		if spec.OnChange != nil {
			ti.OnChange(func() { spec.OnChange(query.Peek()) })
		}
		in := ti.Key(spec.InputKey).
			Label(spec.Label).
			Style(
				s.FontSize(fontSize), s.Grow(1), s.MinWidth(0),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
				}),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if spec.Ref != nil {
			in.Ref(spec.Ref)
		}
		ui.Show(func() bool { return query.Get() != "" }, func() {
			action.IconButton(action.IconSpec{
				Key:       spec.ClearKey,
				Icon:      icons.Close,
				Label:     clearLabel,
				LabelFunc: spec.ClearLabelFunc,
				Size:      18,
				IconSize:  11,
				OnClick: func() {
					query.Set("")
					if spec.OnChange != nil {
						spec.OnChange("")
					}
					if in.Valid() {
						in.Focus()
					}
				},
			})
		})
	})
	return field
}

// PopoverSearchSpec 描述浮层顶部 34px 无内框搜索栏。
type PopoverSearchSpec struct {
	BarKey      string
	InputKey    string
	ClearKey    string
	Query       *ui.Signal[string]
	Ref         *ui.Element // 可选输入框元素引用捕获（替代 0.x 的 Handle *ui.Handle）
	Placeholder string
	// PlaceholderFunc 为可选响应式占位与无障碍标签（非空时优先于 Placeholder）：
	// 浮层子体延后执行，外层预先说出的 locales 文案无法被 MyGo 认领为绑定，需传函数才能随语言原地更新。
	PlaceholderFunc func() string
	ClearLabel      string
	ClearLabelFunc  func() string // 可选响应式清除按钮文案，非空时优先于 ClearLabel
	FontSize        float32
	AutoFocus       bool
	OnChange        func(string)
	OnKey           func(ui.TextKey) bool // 返回 true 时吞掉按键
	OnEscape        func()                // 查询为空按 Esc 时触发（仅在 OnKey 未拦截时）
	OnClear         func()                // 清空搜索时的额外重置回调
}

// PopoverSearchBar 渲染浮层头部 34px 无内框搜索条，内置 Esc 先清空后关闭交互。
func PopoverSearchBar(spec PopoverSearchSpec) {
	r := theme.Reader()
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontBody
	}
	clearLabel := spec.ClearLabel
	if clearLabel == "" {
		clearLabel = "Clear search"
	}
	query := spec.Query
	if query == nil {
		query = ui.NewSignal("")
	}
	ui.Row().Key(spec.BarKey).Style(
		s.Width(s.Fill), s.Height(theme.HeightLG), s.NoShrink(true),
		s.Padding(0, theme.Space12), s.Gap(theme.Space8), s.Align(s.Center),
	).Children(func() {
		ui.Icon(icons.Search).Style(s.Width(13), s.Height(13), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.NoShrink(true))
		ti := ui.TextInputBase(query)
		// 字符串保持原样传入，MyGo 才能把调用方同步说出的 locales 文案认领为绑定。
		if spec.PlaceholderFunc != nil {
			ti.Placeholder(spec.PlaceholderFunc).Label(spec.PlaceholderFunc)
		} else {
			ti.Placeholder(spec.Placeholder).Label(spec.Placeholder)
		}
		if spec.OnChange != nil {
			ti.OnChange(func() { spec.OnChange(query.Peek()) })
		}
		ti.OnTextKey(func(k ui.TextKey) bool {
			if spec.OnKey != nil && spec.OnKey(k) {
				return true
			}
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				if query.Peek() != "" {
					k.SetText("")
					query.Set("")
					if spec.OnChange != nil {
						spec.OnChange("")
					}
					if spec.OnClear != nil {
						spec.OnClear()
					}
					return true
				}
				if spec.OnEscape != nil {
					spec.OnEscape()
					return true
				}
			}
			return false
		})
		in := ti.Key(spec.InputKey).
			Style(
				s.FontSize(fontSize), s.Grow(1), s.MinWidth(0),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
				}),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if spec.Ref != nil {
			in.Ref(spec.Ref)
		}
		if spec.AutoFocus {
			in.AutoFocus()
		}
		ui.Show(func() bool { return query.Get() != "" }, func() {
			action.IconButton(action.IconSpec{
				Key:       spec.ClearKey,
				Icon:      icons.Close,
				Label:     clearLabel,
				LabelFunc: spec.ClearLabelFunc,
				Size:      18,
				IconSize:  11,
				OnClick: func() {
					query.Set("")
					if spec.OnChange != nil {
						spec.OnChange("")
					}
					if spec.OnClear != nil {
						spec.OnClear()
					}
					if in.Valid() {
						in.Focus()
					}
				},
			})
		})
	})
}
