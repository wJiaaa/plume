// search.go 提供卡片式搜索框（SearchBox）与浮层顶部 34px 无内框搜索栏（PopoverSearchBar）。
package form

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// SearchBoxSpec 描述面板与设置页通用的带边框搜索输入框。
type SearchBoxSpec struct {
	BoxKey      string
	InputKey    string
	ClearKey    string
	Query       *ui.Signal[string]
	Label       func() string // 可选无障碍标签读取器（nil 或返回空串时回退 Placeholder）
	Placeholder func() string // 可选占位文案读取器（nil 视为空串）
	ClearLabel  func() string // 可选清除按钮文案读取器（nil 或返回空串时默认 "Clear search"）
	Height      float32
	FontSize    float32
	IconSize    float32
	PadX        float32
	Ref         *ui.Element // 可选输入框元素引用捕获（替代 0.x 的 Handle *ui.Handle）
	OnChange    func(string)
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
	clearLabelFn := func() string {
		if spec.ClearLabel != nil {
			if v := spec.ClearLabel(); v != "" {
				return v
			}
		}
		return "Clear search"
	}
	query := spec.Query
	if query == nil {
		query = ui.NewSignal("")
	}

	var labelFn func() string
	if spec.Label != nil || spec.Placeholder != nil {
		labelFn = func() string {
			if spec.Label != nil {
				if v := spec.Label(); v != "" {
					return v
				}
			}
			if spec.Placeholder != nil {
				return spec.Placeholder()
			}
			return ""
		}
	}
	field := ui.Row().Key(spec.BoxKey).Style(buildInputFrameAttrs(r, inputFrameSpec{
		height: h,
		padX:   padX,
	})...)
	field.Children(func() {
		ui.Icon(icons.Search).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.NoShrink(true))
		ti := ui.TextInputBase(query).Search()
		if spec.Placeholder != nil {
			ti.Placeholder(spec.Placeholder)
		} else {
			ti.Placeholder("")
		}
		if spec.OnChange != nil {
			ti.OnChange(func() { spec.OnChange(query.Peek()) })
		}
		in := ti.Key(spec.InputKey)
		if labelFn != nil {
			in.Label(labelFn)
		} else {
			in.Label("")
		}
		in.Style(
			s.FontSize(fontSize), s.Grow(1), s.MinWidth(0),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
			}),
		).ContextMenu(theme.EditContextMenu)
		if spec.Ref != nil {
			in.Ref(spec.Ref)
		}
		renderInputClearButton(spec.ClearKey, clearLabelFn, query, in, spec.OnChange, nil)
	})
	return field
}

// PopoverSearchSpec 描述浮层顶部 34px 无内框搜索栏。
type PopoverSearchSpec struct {
	BarKey      string
	InputKey    string
	ClearKey    string
	Query       *ui.Signal[string]
	Ref         *ui.Element   // 可选输入框元素引用捕获（替代 0.x 的 Handle *ui.Handle）
	Placeholder func() string // 占位与无障碍标签读取器（nil 视为空串；支持语言切换原地更新）
	ClearLabel  func() string // 可选清除按钮文案读取器（nil 或返回空串时默认 "Clear search"）
	FontSize    float32
	AutoFocus   bool
	OnChange    func(string)
	OnKey       func(ui.TextKey) bool // 返回 true 时吞掉按键
	OnEscape    func()                // 查询为空按 Esc 时触发（仅在 OnKey 未拦截时）
	OnClear     func()                // 清空搜索时的额外重置回调
}

// PopoverSearchBar 渲染浮层头部 34px 无内框搜索条，内置 Esc 先清空后关闭交互。
func PopoverSearchBar(spec PopoverSearchSpec) {
	r := theme.Reader()
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontBody
	}
	clearLabelFn := func() string {
		if spec.ClearLabel != nil {
			if v := spec.ClearLabel(); v != "" {
				return v
			}
		}
		return "Clear search"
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
		ti := ui.TextInputBase(query).Search()
		if spec.Placeholder != nil {
			ti.Placeholder(spec.Placeholder).Label(spec.Placeholder)
		} else {
			ti.Placeholder("").Label("")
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
					// TextKey.SetText 已同步清空输入法组合态与绑定信号 query，此处无需再重复 query.Set("")。
					k.SetText("")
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
			ContextMenu(theme.EditContextMenu)
		if spec.Ref != nil {
			in.Ref(spec.Ref)
		}
		if spec.AutoFocus {
			in.AutoFocus()
		}
		ui.Show(func() bool { return query.Get() != "" }, func() {
			action.IconButton(action.IconSpec{
				Key:      spec.ClearKey,
				Icon:     icons.Close,
				Label:    clearLabelFn,
				Size:     18,
				IconSize: 11,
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
