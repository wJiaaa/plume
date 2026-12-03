// search.go 提供卡片式搜索框（SearchBox）与浮层顶部 34px 无内框搜索栏（PopoverSearchBar）。
package form

import (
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
	Query       *string
	Label       string
	Placeholder string
	ClearLabel  string
	Height      float32
	FontSize    float32
	IconSize    float32
	PadX        float32
	Handle      *ui.Handle
}

// SearchBox 渲染带左侧放大镜图标与条件清除按钮的卡片式搜索输入框。
func SearchBox(c *ui.Context, p theme.Palette, spec SearchBoxSpec) ui.Element {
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

	field := ui.Row(c.Key(spec.BoxKey)).Grow(1).MinWidth(0).Height(h).Padding(0, padX).Gap(theme.Space6).
		Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center)
	field.Children(func() {
		ui.Icon(c, icons.Search).Size(iconSize, iconSize).TextColor(p.InkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key(spec.InputKey), spec.Query).
			Label(spec.Label).Placeholder(spec.Placeholder).PlaceholderColor(p.InkFaint).
			FontSize(fontSize).TextColor(p.Ink).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if spec.Handle != nil {
			in.Bind(spec.Handle)
		}
		if spec.Query != nil && *spec.Query != "" {
			action.IconButton(c, p, action.IconSpec{
				Key:      spec.ClearKey,
				Icon:     icons.Close,
				Label:    clearLabel,
				Size:     18,
				IconSize: 11,
				Radius:   p.RSM,
				OnClick: func() {
					*spec.Query = ""
					if spec.Handle != nil {
						spec.Handle.Focus(c)
					}
				},
			})
		}
	})
	return field
}

// PopoverSearchSpec 描述浮层顶部 34px 无内框搜索栏。
type PopoverSearchSpec struct {
	BarKey      string
	InputKey    string
	ClearKey    string
	Query       *string
	Handle      *ui.Handle
	Placeholder string
	ClearLabel  string
	FontSize    float32
	AutoFocus   bool
	OnKey       func(ui.TextKey) bool // 返回 true 时吞掉按键
	OnEscape    func()                // 查询为空按 Esc 时触发（仅在 OnKey 未拦截时）
	OnClear     func()                // 清空搜索时的额外重置回调
}

// PopoverSearchBar 渲染浮层头部 34px 无内框搜索条，内置 Esc 先清空后关闭交互。
func PopoverSearchBar(c *ui.Context, p theme.Palette, spec PopoverSearchSpec) {
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontBody
	}
	clearLabel := spec.ClearLabel
	if clearLabel == "" {
		clearLabel = "Clear search"
	}
	ui.Row(c.Key(spec.BarKey)).FillWidth().Height(theme.HeightLG).Shrink(0).Padding(0, theme.Space12).Gap(theme.Space8).
		AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icons.Search).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key(spec.InputKey), spec.Query).
			Label(spec.Placeholder).Placeholder(spec.Placeholder).PlaceholderColor(p.InkFaint).
			FontSize(fontSize).TextColor(p.Ink).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if spec.Handle != nil {
			in.Bind(spec.Handle)
		}
		if spec.AutoFocus {
			in.AutoFocus()
		}
		in.OnTextKey(func(k ui.TextKey) bool {
			if spec.OnKey != nil && spec.OnKey(k) {
				return true
			}
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				if spec.Query != nil && *spec.Query != "" {
					k.SetText("")
					*spec.Query = ""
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
		if spec.Query != nil && *spec.Query != "" {
			action.IconButton(c, p, action.IconSpec{
				Key:      spec.ClearKey,
				Icon:     icons.Close,
				Label:    clearLabel,
				Size:     18,
				IconSize: 11,
				Radius:   p.RSM,
				OnClick: func() {
					*spec.Query = ""
					if spec.OnClear != nil {
						spec.OnClear()
					}
					if spec.Handle != nil {
						spec.Handle.Focus(c)
					}
				},
			})
		}
	})
}
