// view.go 把卡片、富文本输入、可选 @ 候选、工具栏和发送/停止键拼成一个完整输入框，核心入口为 View。
// 外观和交互与主对话输入框一致；调用方只提供草稿信号、文案、候选数据和发送/停止回调。
package composer

import (
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/theme"
)

const (
	// DefaultFontSize 是输入框正文与占位文字的默认字号。
	DefaultFontSize float32 = 14
	// DefaultLineHeight 是输入框默认行高倍率（20px / 14px）。
	DefaultLineHeight float32 = 20.0 / 14.0
	// InputPadTop、InputPadRight、InputPadBottom、InputPadLeft 定义输入区的四向内边距。
	// InputPadBottom 取 11px，叠加下方工具栏上边距 BarPadTop(2) 与按钮行内居中余量 1px 合计 14px，与 InputPadTop 对称。
	InputPadTop    float32 = 14
	InputPadRight  float32 = 18
	InputPadBottom float32 = 11
	InputPadLeft   float32 = 18
	// BarPadTop、BarPadRight、BarPadBottom、BarPadLeft 定义输入框底部工具栏的四向内边距。
	BarPadTop       float32 = 2
	BarPadRight     float32 = 16
	BarPadBottom    float32 = 10
	BarPadLeft      float32 = 12
	defaultMaxLines         = 8
)

// Spec 描述一个完整输入框。除 Key 和 Value 外都可省略。
type Spec struct {
	Key string
	// Value 是草稿（Markdown），由调用方持有；发送成功后由调用方清空，输入框会跟着重置。
	Value       *ui.Signal[string]
	Label       func() string
	Placeholder func() string
	AutoFocus   bool
	// MeasureWidth > 0 时按该可用宽度预先估算首帧文本高度，避免新建编辑框第 1→2 帧高度跳动。
	MeasureWidth float32
	// FontSize 为 0 时用 14。
	FontSize float32
	// MaxLines 为 0 时最多长到 8 行，再多就在框内滚动。
	MaxLines int
	// MaxHeight 可选，返回输入区最大高度；不设时只按 MaxLines 限高。
	MaxHeight func() float32

	// Header 在输入区上方渲染一行（例如待发送的附件），nil 不渲染。
	Header func()
	// HeaderShown 非 nil 时只在它返回真时渲染 Header 那一行，免得没内容时多出一截空白。
	HeaderShown func() bool
	// Leading 在工具栏左侧渲染（附件、模型、推理强度等胶囊）。
	Leading func()
	// Trailing 在发送键左边渲染额外按钮。
	Trailing func()

	// Mentions 返回与查询匹配的 @ 候选；nil 表示不支持 @。
	Mentions func(query string) []MentionItem
	// MentionsLabel 是候选列表的无障碍标签。
	MentionsLabel func() string

	// CanSend 为 nil 时，有非空白文字就能发送。
	CanSend func() bool
	// Running 为真且没有可发内容时，发送键变成停止键。
	Running     func() bool
	OnSend      func()
	OnStop      func()
	OnCancel    func()
	SendLabel   func() string
	SendTooltip func() string
	StopLabel   func() string
	// StaticSurface 为真时卡片固定使用静止态描边与阴影，不随聚焦加深；悬停照常。
	StaticSurface bool
	// Reduced 为真时按钮缩放瞬切；nil 时跟随系统「减弱动效」。
	Reduced func() bool
}

// Handle 让调用方在输入框之外操作它，例如消息上的「回复」把「@名字 」插到光标处。
type Handle struct {
	st       richinput.State
	value    *ui.Signal[string]
	editor   ui.Element
	card     ui.Element
	mentions *mentionState
}

// Editor 返回底层编辑器元素（挂载前为零值）。
func (h *Handle) Editor() ui.Element { return h.editor }

// Card 返回输入框卡片元素，可作为浮层锚点。
func (h *Handle) Card() ui.Element { return h.card }

// Focus 把键盘焦点放进输入框。
func (h *Handle) Focus() {
	if h.editor.Valid() {
		h.editor.Focus()
	}
}

// InsertAtCaret 用 text 替换当前选区，光标落在插入内容之后，并把焦点留在输入框。
func (h *Handle) InsertAtCaret(text string) {
	anchor, caret := h.st.Selection()
	start, end := min(anchor, caret), max(anchor, caret)
	md := h.value.Peek()
	h.st.ReplacePlainRange(start, end, text, start+utf8.RuneCountInString(text), &md)
	h.value.Set(md)
	h.Focus()
}

// View 渲染输入框并返回它的 Handle。必须在 MyGo 构建体内调用。
func View(spec Spec) *Handle {
	pal := theme.Reader()
	h := &Handle{value: spec.Value}
	canSend := func() bool {
		if spec.CanSend != nil {
			return spec.CanSend()
		}
		return strings.TrimSpace(spec.Value.Get()) != ""
	}
	mode := func() SendMode {
		switch {
		case canSend():
			return SendReady
		case spec.Running != nil && spec.Running():
			return SendStop
		}
		return SendIdle
	}
	submit := func() {
		if !ui.Untrack(canSend) || spec.OnSend == nil {
			return
		}
		if h.mentions != nil {
			h.mentions.close()
		}
		spec.OnSend()
	}
	if spec.Mentions != nil {
		h.mentions = newMentionState(spec.Key+"-mentions", spec.Mentions, &h.st, spec.Value, h.Focus)
	}
	focused, hovered := ui.NewSignal(false), ui.NewSignal(false)
	card := ui.Column().Key(spec.Key + "-card").Ref(&h.card)
	card.Style(
		s.Width(s.Fill), s.Overflow(s.Clip), s.BorderWidth(1), theme.HoverOf(pal),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			focusedVisual := !spec.StaticSurface && (focused.Get() || (card.Valid() && card.FocusWithin()))
			return CardSurface(cur, focusedVisual, hovered.Get())
		}),
	).OnHover(hovered.Set)
	if spec.OnCancel != nil {
		// 焦点落在工具栏按钮上时不会经过输入框 OnKey，在这里先关 @ 候选再触发取消。
		card.OnKey(func(ev ui.KeyEvent) bool {
			if h.mentions != nil && h.mentions.onKey(ev.Key, ev.Mods) {
				return true
			}
			if ev.Key == ui.KeyEscape && ev.Mods == 0 {
				spec.OnCancel()
				return true
			}
			return false
		})
	}
	card.Children(func() {
		if spec.Header != nil {
			header := func() {
				ui.Row().Key(spec.Key+"-header").Style(
					s.Width(s.Fill), s.Padding(10, 18, 0, 18), s.Gap(theme.Space8), s.Align(s.Center),
				).Children(spec.Header)
			}
			if spec.HeaderShown != nil {
				ui.Show(spec.HeaderShown, header)
			} else {
				header()
			}
		}
		buildInput(spec, h, focused, submit)
		buildBar(spec, mode, submit)
	})
	if h.mentions != nil {
		h.mentions.build(card, spec.MentionsLabel)
		// ui.Watch 挂载时会先同步回调一次；初值结尾恰好是「@xx」时不该一打开就弹列表，所以跳过首次。
		first := true
		ui.Watch(spec.Value.Get, func(_, _ string) {
			if first {
				first = false
				return
			}
			h.mentions.refresh()
		})
	}
	return h
}

func buildInput(spec Spec, h *Handle, focused *ui.Signal[bool], submit func()) {
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = DefaultFontSize
	}
	maxLines := spec.MaxLines
	if maxLines <= 0 {
		maxLines = defaultMaxLines
	}
	input := richinput.View(&h.st, spec.Value, theme.Reader(), richinput.Options{
		Key:          spec.Key + "-input",
		Label:        spec.Label,
		Placeholder:  spec.Placeholder,
		FontSize:     fontSize,
		LineHeight:   DefaultLineHeight,
		MinLines:     1,
		MaxLines:     maxLines,
		MaxHeight:    spec.MaxHeight,
		PadTop:       InputPadTop,
		PadRight:     InputPadRight,
		PadBottom:    InputPadBottom,
		PadLeft:      InputPadLeft,
		AutoFocus:    spec.AutoFocus,
		MeasureWidth: spec.MeasureWidth,
		Ref:          &h.editor,
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			if h.mentions != nil && h.mentions.onKey(key, mods) {
				return true
			}
			if spec.OnCancel != nil && key == ui.KeyEscape && mods == 0 {
				spec.OnCancel()
				return true
			}
			return false
		},
		OnSubmit: func(bool) { submit() },
	})
	ui.Watch(input.Focused, func(in, _ bool) { focused.Set(in) })
}

func buildBar(spec Spec, mode func() SendMode, submit func()) {
	ui.Row().Key(spec.Key+"-bar").Style(
		s.Width(s.Fill), s.Padding(BarPadTop, BarPadRight, BarPadBottom, BarPadLeft), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(BarGap),
	).Children(func() {
		ui.Row().Key(spec.Key+"-bar-left").Style(
			s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip), s.Align(s.Center), s.Gap(BarGap),
		).Children(func() {
			if spec.Leading != nil {
				spec.Leading()
			}
		})
		ui.Row().Key(spec.Key+"-bar-right").Style(s.NoShrink(true), s.Align(s.Center), s.Gap(BarGap)).Children(func() {
			if spec.Trailing != nil {
				spec.Trailing()
			}
			SendButton(SendButtonSpec{
				Key:         spec.Key + "-send",
				Mode:        mode,
				SendLabel:   spec.SendLabel,
				SendTooltip: spec.SendTooltip,
				StopLabel:   spec.StopLabel,
				OnSend:      submit,
				OnStop:      spec.OnStop,
				Reduced:     spec.Reduced,
			})
		})
	})
}
