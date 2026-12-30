// textfield.go 提供统一单行文本输入框（收口全库分散的 TextInputBase，统一高度档位、描边、聚焦态与清除钮）。
package form

import (
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// TextFieldSpec 描述标准单行文本输入框的外观、状态与交互回调。
type TextFieldSpec struct {
	BoxKey        string
	InputKey      string
	ClearKey      string
	Value         *ui.Signal[string]
	Label         func() string // 可选无障碍标签读取器（nil 时回退 Placeholder）
	Placeholder   func() string // 可选占位文案读取器（nil 视为空串）
	ClearLabel    func() string // 可选清除按钮标签读取器（nil 或空串默认 "Clear"）
	PrefixIcon    *ui.SVG
	Height        float32 // 0 时默认 HeightDefault(30)；常用 28 / 30 / 32 / 34
	FontSize      float32
	PadX          float32
	Radius        float32
	BorderWidth   float32 // 0 时默认 1px
	CardBg        bool    // true 时使用 Card 底色（工具栏/搜索）；false 使用 Input 底色（表单/弹窗）
	FocusAccent   bool    // true 时聚焦态使用主题强调色边框（如胶囊 Omnibox 搜索框）
	Invalid       bool
	Clearable     bool
	Password      bool
	Monospace     bool // true 时使用等宽字体（适用于命令、路径、JSON 等代码型输入）
	NoInputMethod bool // 为 true 时禁用系统输入法组合（适用于密码、API Key、URL 与快捷键等非自然语言输入）
	AutoFocus     bool
	CaretEnd      bool // 为 true 时内容被程序改写后光标移到末尾（默认停在原位，接着打的字会插进中间）
	Disabled      bool
	Ref           *ui.Element // 可选输入框元素引用捕获（替代 0.x 的 Handle *ui.Handle）
	OnChange      func(string)
	OnSubmit      func()
	OnTextKey     func(ui.TextKey) bool
	OnClear       func()
	MaxLength     int // 可选：最多能输入多少字（按 UTF-16 计，同 HTML maxlength），0 不限
}

// TextField 渲染统一视觉与交互契约的单行输入框，返回外框容器与内部输入元素。
func TextField(spec TextFieldSpec) (box, input ui.Element) {
	r := theme.Reader()
	h := spec.Height
	if h <= 0 {
		h = theme.HeightDefault
	}
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontControl
	}
	padX := spec.PadX
	if padX <= 0 {
		padX = theme.Space8
	}
	boxKey := spec.BoxKey
	if boxKey == "" {
		boxKey = spec.InputKey + "-box"
	}
	clearKey := spec.ClearKey
	if clearKey == "" {
		clearKey = spec.InputKey + "-clear"
	}
	clearLabelFn := func() string {
		if spec.ClearLabel != nil {
			if v := spec.ClearLabel(); v != "" {
				return v
			}
		}
		return "Clear"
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
	val := spec.Value
	if val == nil {
		val = ui.NewSignal("")
	}

	bw := spec.BorderWidth
	if bw <= 0 {
		bw = 1
	}

	boxAttrs := buildInputFrameAttrs(r, inputFrameSpec{
		height:      h,
		padX:        padX,
		radius:      spec.Radius,
		borderWidth: bw,
		cardBg:      spec.CardBg,
		focusAccent: spec.FocusAccent,
		explicitBW:  spec.BorderWidth > 0,
		invalid:     spec.Invalid,
		disabled:    spec.Disabled,
		fillWidth:   true,
	})

	box = ui.Row().Key(boxKey).Style(boxAttrs...)
	box.Children(func() {
		if spec.PrefixIcon != nil {
			ui.Icon(spec.PrefixIcon).Style(s.Width(13), s.Height(13), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.NoShrink(true))
		}
		ti := ui.TextInputBase(val)
		if spec.Placeholder != nil {
			ti.Placeholder(spec.Placeholder)
		} else {
			ti.Placeholder("")
		}
		if spec.OnTextKey != nil {
			ti.OnTextKey(spec.OnTextKey)
		}
		if spec.MaxLength > 0 {
			ti.MaxLength(spec.MaxLength)
		}
		if spec.Password {
			ti.Password(true)
		}
		if spec.Password || spec.NoInputMethod {
			ti.InputMethod(false)
		}
		if spec.OnSubmit != nil {
			ti.OnSubmit(spec.OnSubmit)
		}
		onChange := spec.OnChange
		if spec.CaretEnd {
			onChange = caretEndOnRewrite(val, func(end int) { ti.SetTextSelection(end, end) }, onChange)
		}
		if onChange != nil {
			ti.OnChange(func() { onChange(val.Peek()) })
		}
		input = ti.Key(spec.InputKey)
		if labelFn != nil {
			input.Label(labelFn)
		} else {
			input.Label("")
		}
		inAttrs := []s.Attr{
			s.FontSize(fontSize), s.Grow(1), s.MinWidth(0),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
			}),
		}
		if spec.Monospace {
			inAttrs = append(inAttrs, s.Font("monospace"))
		}
		input.
			Style(inAttrs...).
			Disabled(spec.Disabled).
			ContextMenu(theme.EditContextMenu)
		if spec.Ref != nil {
			input.Ref(spec.Ref)
		}
		if spec.AutoFocus {
			input.AutoFocus()
		}
		if spec.Clearable && !spec.Disabled {
			renderInputClearButton(clearKey, clearLabelFn, val, input, spec.OnChange, spec.OnClear)
		}
	})
	return box, input
}

// TextAreaSpec 描述标准多行文本输入框的外观、行数边界与交互回调。
type TextAreaSpec struct {
	BoxKey      string // InputKey 为空时的兼容回退键名
	InputKey    string
	Value       *ui.Signal[string]
	Label       func() string // 可选无障碍标签读取器（nil 时回退 Placeholder）
	Placeholder func() string // 可选占位文案读取器（nil 视为空串）
	MinLines    int           // Height <= 0 时生效，<= 0 默认 3
	MaxLines    int           // Height <= 0 时生效，若 < MinLines 自动抬高至 MinLines
	MinHeight   float32       // >0 时施加最小边框盒高度
	Height      float32       // >0 时施加固定边框盒高度（忽略 MinLines/MaxLines 自动撑高）
	FontSize    float32
	LineHeight  float32
	PadX        float32
	PadY        float32
	Radius      float32
	BorderWidth float32
	CardBg      bool
	FocusAccent bool
	Monospace   bool // true 时使用等宽字体（适用于脚本、命令或结构化配置输入）
	Invalid     bool
	AutoFocus   bool
	CaretEnd    bool // 同 TextFieldSpec.CaretEnd
	Disabled    bool
	Ref         *ui.Element
	OnChange    func(string)
	OnTextKey   func(ui.TextKey) bool
	Attach      func(*ui.TextAreaElement) // 交出底层输入控件，供按选区改写文字或给片段上样式
}

// TextArea 渲染与 TextField 同源输入表面（Input 纯白底、统一描边与聚焦过渡）的多行文本输入框。
// 与需要容纳前缀图标/清除钮的单行 TextField 不同，多行输入直接由单节点 TextAreaBase 承载外框、
// 内边距、圆角裁切与高度约束，返回 (ta, ta) 保持与 TextField 相同的调用签名。
func TextArea(spec TextAreaSpec) (box, input ui.Element) {
	r := theme.Reader()
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontControl
	}
	padX := spec.PadX
	if padX <= 0 {
		padX = theme.Space12
	}
	padY := spec.PadY
	if padY <= 0 {
		padY = theme.Space10
	}
	elKey := spec.InputKey
	if elKey == "" {
		elKey = spec.BoxKey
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
	val := spec.Value
	if val == nil {
		val = ui.NewSignal("")
	}
	bw := spec.BorderWidth
	if bw <= 0 {
		bw = 1
	}

	// 因为 TextArea 无前缀图标/清除钮等兄弟节点，外框与内容必须绑定在同一 TextAreaBase 节点，
	// 防止外框定高时内层按 Lines 撑破底框、在 MinHeight 下出现底部点击死区或滚动条压住右侧文字。
	ta := ui.TextAreaBase(val)
	if spec.Height <= 0 {
		minLines := spec.MinLines
		if minLines <= 0 {
			minLines = 3
		}
		maxLines := spec.MaxLines
		if maxLines < minLines {
			maxLines = minLines
		}
		ta.Lines(minLines, maxLines)
	}
	if spec.Placeholder != nil {
		ta.Placeholder(spec.Placeholder)
	} else {
		ta.Placeholder("")
	}
	if spec.OnTextKey != nil {
		ta.OnTextKey(spec.OnTextKey)
	}
	onChange := spec.OnChange
	if spec.CaretEnd {
		onChange = caretEndOnRewrite(val, func(end int) { ta.SetTextSelection(end, end) }, onChange)
	}
	if onChange != nil {
		ta.OnChange(func() { onChange(val.Peek()) })
	}
	input = ta.Element
	if elKey != "" {
		input = ta.Key(elKey)
	}
	if labelFn != nil {
		input.Label(labelFn)
	} else {
		input.Label("")
	}
	inAttrs := buildInputFrameAttrs(r, inputFrameSpec{
		height:      spec.Height,
		minHeight:   spec.MinHeight,
		padX:        padX,
		padY:        padY,
		radius:      spec.Radius,
		borderWidth: bw,
		cardBg:      spec.CardBg,
		focusAccent: spec.FocusAccent,
		explicitBW:  spec.BorderWidth > 0,
		invalid:     spec.Invalid,
		disabled:    spec.Disabled,
		fillWidth:   true,
		multiLine:   true,
	})
	inAttrs = append(inAttrs,
		s.FontSize(fontSize), s.MinWidth(0),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
		}),
	)
	if spec.Monospace {
		inAttrs = append(inAttrs, s.Font("monospace"))
	}
	if spec.LineHeight > 0 {
		inAttrs = append(inAttrs, s.LineHeight(spec.LineHeight))
	}
	input.Style(inAttrs...).
		Disabled(spec.Disabled).
		ContextMenu(theme.EditContextMenu)
	handOverTextArea(spec, ta, input)
	return input, input
}

// handOverTextArea 按需抢焦点，并把元素引用与底层输入控件交给调用方。
func handOverTextArea(spec TextAreaSpec, ta *ui.TextAreaElement, input ui.Element) {
	if spec.Ref != nil {
		input.Ref(spec.Ref)
	}
	if spec.AutoFocus {
		input.AutoFocus()
	}
	if spec.Attach != nil {
		spec.Attach(ta)
	}
}

type inputFrameSpec struct {
	height      float32
	minHeight   float32
	padX        float32
	padY        float32
	radius      float32
	borderWidth float32
	cardBg      bool
	focusAccent bool
	explicitBW  bool
	invalid     bool
	disabled    bool
	fillWidth   bool
	multiLine   bool
}

// buildInputFrameAttrs 统一收口 TextField、TextArea 与 SearchBox 的容器圆角、描边、悬停与聚焦样式（复用 primitive.ResolveRadius）。
func buildInputFrameAttrs(r ui.Reader[theme.Palette], fs inputFrameSpec) []s.Attr {
	attrs := make([]s.Attr, 0, 10)
	if fs.fillWidth {
		attrs = append(attrs, s.Width(s.Fill))
	} else {
		attrs = append(attrs, s.Grow(1), s.MinWidth(0))
	}
	bw := fs.borderWidth
	if bw <= 0 {
		bw = 1
	}
	if fs.multiLine {
		if fs.height > 0 {
			attrs = append(attrs, s.Height(fs.height))
		}
		if fs.minHeight > 0 {
			attrs = append(attrs, s.MinHeight(fs.minHeight))
		}
		// 对齐 MyGo inputStyle，开启 Clip 让单节点 TextArea 在受限弹性列内可安全收缩而不撑破父容器。
		attrs = append(attrs, s.Padding(fs.padY, fs.padX), s.Overflow(s.Clip))
	} else {
		attrs = append(attrs, s.Height(fs.height), s.Padding(0, fs.padX), s.Gap(theme.Space6), s.Align(s.Center))
	}
	attrs = append(attrs,
		s.BorderWidth(bw),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			rad := fs.radius
			if rad <= 0 {
				rad = primitive.ResolveRadius(cur, primitive.RadiusBtn)
			}
			bg, border := cur.Input, cur.Line
			if fs.cardBg {
				bg, border = cur.Card, cur.LineSoft
			}
			if fs.invalid {
				border = cur.Danger
			}
			base := []s.Attr{
				s.Radius(rad), s.Background(bg), s.BorderColor(border),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			}
			if !fs.disabled && !fs.invalid {
				focusBorder := cur.InkFaint.Alpha(0.55)
				base = append(base, s.Hover(s.BorderColor(focusBorder)))
				focusAttrs := []s.Attr{s.BorderColor(focusBorder)}
				if fs.focusAccent {
					focusAttrs = []s.Attr{s.BorderColor(cur.Accent.Alpha(0.75))}
					if !fs.explicitBW {
						focusAttrs = append(focusAttrs, s.BorderWidth(1.5))
					}
				}
				if fs.multiLine {
					base = append(base, s.Focused(focusAttrs...))
				} else {
					base = append(base, s.FocusWithin(focusAttrs...))
				}
			}
			return s.Of(base...)
		}),
	)
	if fs.disabled {
		attrs = append(attrs, s.Opacity(0.50))
	}
	return attrs
}

func renderInputClearButton(key string, labelFn func() string, val *ui.Signal[string], input ui.Element, onChange func(string), onClear func()) {
	ui.Show(func() bool { return val.Get() != "" }, func() {
		action.IconButton(action.IconSpec{
			Key:      key,
			Icon:     icons.Close,
			Label:    labelFn,
			Size:     18,
			IconSize: 11,
			OnClick: func() {
				val.Set("")
				if onChange != nil {
					onChange("")
				}
				if onClear != nil {
					onClear()
				}
				if input.Valid() {
					input.Focus()
				}
			},
		})
	})
}

// caretEndOnRewrite 在 val 被程序改写（而不是用户键入）时调用 moveTo 把光标移到末尾，返回的函数须作为键入回调。
func caretEndOnRewrite(val *ui.Signal[string], moveTo func(end int), onChange func(string)) func(string) {
	typed := val.Peek()
	ui.Watch(val.Get, func(next, _ string) {
		if next != typed {
			typed = next
			moveTo(utf8.RuneCountInString(next))
		}
	})
	return func(next string) {
		typed = next
		if onChange != nil {
			onChange(next)
		}
	}
}
