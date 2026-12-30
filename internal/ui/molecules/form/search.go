// search.go 提供卡片式搜索框（SearchBox）、浮层顶部 34px 搜索栏（PopoverSearchBar）与支持浮卡/顶部内嵌双形态的内容查找条（FindBar）。
package form

import (
	"fmt"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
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

// FindBarVariant 指定内容查找条的外观形态（默认浮卡或顶部内嵌条）。
type FindBarVariant uint8

const (
	// FindBarFloating 渲染悬浮在视口右上角的 Satin 浮卡查找条。
	FindBarFloating FindBarVariant = iota
	// FindBarDocked 渲染铺满容器顶部、带底边分隔线的嵌入式查找条。
	FindBarDocked
)

// FindBarElement 包装已挂载查找条的根元素与内部输入控件，提供统一的聚焦并全选查询词能力。
type FindBarElement struct {
	ui.Element
	c     *ui.Context
	input *ui.TextInputElement
	query *ui.Signal[string]
}

// Focus 将键盘焦点返回查找输入框并选中全部已有查询词（对齐 MyGo 1.0 FindBarElement.Focus 语义）；
// 通过 c.Post 在同批 Query.Set 刷新后执行选中，未挂载或 nil 时安全忽略。
func (b *FindBarElement) Focus() {
	if b == nil || b.input == nil || !b.input.Valid() {
		return
	}
	b.c.Post(func() {
		if b.input == nil || !b.input.Valid() {
			return
		}
		b.input.Focus()
		b.input.SetTextSelection(0, utf8.RuneCountInString(b.query.Peek()))
	})
}

// InputFocused 报告查找输入框当前是否持有键盘焦点（非追踪读取，未挂载或 nil 时返回 false）。
func (b *FindBarElement) InputFocused() bool {
	if b == nil || b.input == nil || !b.input.Valid() {
		return false
	}
	return ui.Untrack(b.input.Focused)
}

// FindBarSpec 描述内容查找条（输入框 + 匹配计数 + 上/下一个 + 关闭）的交互与外观契约。
type FindBarSpec struct {
	Variant     FindBarVariant
	BarKey      string
	InputKey    string
	PrevKey     string
	NextKey     string
	CloseKey    string
	Query       *ui.Signal[string]
	Placeholder func() string
	PrevLabel   func() string
	NextLabel   func() string
	CloseLabel  func() string
	Count       func() (current, total int) // 1-based current 与命中总数 total（total == 0 时 current 为 0）
	ShiftHeld   func() bool                 // 可选兜底：当键盘事件仅触发 Enter 时感知窗口 Shift 按下态
	AutoFocus   bool
	OnChange    func(string)
	OnPrev      func()
	OnNext      func()
	OnClose     func()
}

// FindBar 渲染符合 Satin 规范的内容查找条，内置 Enter/Shift+Enter、Cmd/Ctrl+G 导航与 Esc 关闭，
// 并返回可安全重聚焦且自动全选查询词的 *FindBarElement。
func FindBar(spec FindBarSpec) *FindBarElement {
	c := ui.Current()
	r := theme.Reader()
	query := spec.Query
	if query == nil {
		query = ui.NewSignal("")
	}
	readCount := spec.Count
	if readCount == nil {
		readCount = func() (int, int) { return 0, 0 }
	}
	bar := ui.Row().Key(spec.BarKey).Style(findBarRootAttrs(r, spec.Variant)...)
	var ti *ui.TextInputElement
	bar.Children(func() {
		ti = buildFindBarInput(r, spec, query)
		buildFindBarStatus(r, query, readCount)
		if spec.Variant != FindBarDocked {
			ui.Box().Style(
				s.Width(1), s.Height(16), s.NoShrink(true),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
			)
		}
		buildFindBarActions(r, spec, readCount)
	})
	return &FindBarElement{
		Element: bar,
		c:       c,
		input:   ti,
		query:   query,
	}
}

func findBarRootAttrs(r ui.Reader[theme.Palette], variant FindBarVariant) []s.Attr {
	if variant == FindBarDocked {
		return []s.Attr{
			s.NoShrink(true), s.Width(s.Fill),
			s.Padding(6, 10), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
			s.Background(s.Palette.Surface),
			s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		}
	}
	return []s.Attr{
		s.Height(36), s.Align(s.Center), s.Gap(theme.Space4),
		s.Padding(4, 6, 4, 10), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.Float),
				s.BorderColor(cur.LineFloat),
				theme.DialogShadowAttr(cur.DarkMix),
			)
		}),
		theme.MotionAttr(motion.PopoverSpec()),
	}
}

func buildFindBarInput(r ui.Reader[theme.Palette], spec FindBarSpec, query *ui.Signal[string]) *ui.TextInputElement {
	mountInput := func(fontSize float32) *ui.TextInputElement {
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
			return handleFindBarTextKey(k, spec)
		})
		ti.Key(spec.InputKey).Style(
			s.FontSize(fontSize), s.Grow(1), s.MinWidth(0),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
			}),
		).ContextMenu(theme.EditContextMenu)
		if spec.AutoFocus {
			ti.AutoFocus()
			if n := utf8.RuneCountInString(query.Peek()); n > 0 {
				ti.SetTextSelection(0, n)
			}
		}
		return ti
	}
	if spec.Variant == FindBarDocked {
		var ti *ui.TextInputElement
		frame := ui.Row().Style(buildInputFrameAttrs(r, inputFrameSpec{
			height: 26,
			padX:   theme.Space8,
		})...)
		frame.Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ti = mountInput(12.5)
		})
		return ti
	}
	ui.Icon(icons.Search).Style(
		s.Width(13), s.Height(13), s.NoShrink(true),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
	)
	return mountInput(theme.FontControl)
}

func buildFindBarStatus(r ui.Reader[theme.Palette], query *ui.Signal[string], readCount func() (int, int)) {
	ui.Show(func() bool { return query.Get() != "" }, func() {
		ui.Text(func() string {
			cur, total := readCount()
			return fmt.Sprintf("%d / %d", cur, total)
		}).Style(
			s.FontSize(11.5), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
			s.Padding(0, 4),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
				if _, total := readCount(); total == 0 {
					return cur.Danger.Alpha(theme.Lerp(0.82, 0.90, cur.DarkMix))
				}
				return cur.InkFaint
			})),
		)
	})
}

func buildFindBarActions(r ui.Reader[theme.Palette], spec FindBarSpec, readCount func() (int, int)) {
	noMatches := func() bool {
		_, total := readCount()
		return total <= 0
	}
	radius := r.Peek().RSM
	action.IconButton(action.IconSpec{
		Key:          spec.PrevKey,
		Icon:         icons.ChevronUp,
		Label:        spec.PrevLabel,
		TooltipBelow: true,
		Size:         24,
		IconSize:     13,
		Radius:       radius,
		ShrinkZero:   true,
		Disabled:     noMatches,
		OnClick:      spec.OnPrev,
	})
	action.IconButton(action.IconSpec{
		Key:          spec.NextKey,
		Icon:         icons.ChevronDown,
		Label:        spec.NextLabel,
		TooltipBelow: true,
		Size:         24,
		IconSize:     13,
		Radius:       radius,
		ShrinkZero:   true,
		Disabled:     noMatches,
		OnClick:      spec.OnNext,
	})
	action.IconButton(action.IconSpec{
		Key:          spec.CloseKey,
		Icon:         icons.Close,
		Label:        spec.CloseLabel,
		TooltipBelow: true,
		Size:         24,
		IconSize:     13,
		Radius:       radius,
		ShrinkZero:   true,
		OnClick:      spec.OnClose,
	})
}

func handleFindBarTextKey(k ui.TextKey, spec FindBarSpec) bool {
	switch k.Key {
	case ui.KeyEnter:
		isShift := k.Mods == ui.Shift || (k.Mods == 0 && spec.ShiftHeld != nil && spec.ShiftHeld())
		if isShift {
			if spec.OnPrev != nil {
				spec.OnPrev()
			}
			return true
		}
		if k.Mods == 0 {
			if spec.OnNext != nil {
				spec.OnNext()
			}
			return true
		}
	case ui.KeyG:
		if k.Mods == ui.Cmd|ui.Shift {
			if spec.OnPrev != nil {
				spec.OnPrev()
			}
			return true
		}
		if k.Mods == ui.Cmd {
			if spec.OnNext != nil {
				spec.OnNext()
			}
			return true
		}
	case ui.KeyEscape:
		if k.Mods == 0 {
			if spec.OnClose != nil {
				spec.OnClose()
			}
			return true
		}
	}
	return false
}
