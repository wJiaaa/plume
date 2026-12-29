// inline_confirm.go 1:1 封装基座行内就地确认条 internal/ui/molecules/form.InlineConfirm，
// 自动挂载相对定位与 InlineConfirmRowExit 收起动效，防误触守卫与 Enter/Esc 键盘交互与原生一致。
package form

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uiform "plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

type plumeInlineConfirmProps struct {
	Key          string  `json:"key,omitempty"`
	Open         bool    `json:"open,omitempty"`
	Question     string  `json:"question"`
	ConfirmLabel string  `json:"confirmLabel"`
	CancelLabel  string  `json:"cancelLabel"`
	Background   string  `json:"background,omitempty"`
	PadX         float64 `json:"padX,omitempty"`
	RowExit      bool    `json:"rowExit,omitempty"`
	OnConfirm    func()  `json:"onConfirm,omitempty"`
	OnCancel     func()  `json:"onCancel,omitempty"`
}

func resolveInlineConfirmBg(raw string) func(theme.Palette) s.Color {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "card":
		return func(cur theme.Palette) s.Color { return cur.Card }
	case "shell":
		return func(cur theme.Palette) s.Color { return cur.Shell }
	case "sidebar":
		return func(cur theme.Palette) s.Color { return cur.Sidebar }
	case "elevated":
		return func(cur theme.Palette) s.Color { return cur.Elevated }
	default:
		return func(cur theme.Palette) s.Color { return cur.SettingsCard }
	}
}

func mountPlumeInlineConfirm(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-inline-confirm")
	}
	openFn := p.BoolFunc("open", false)
	questionFn := p.StringFunc("question")
	confirmLblFn := p.StringFunc("confirmLabel")
	cancelLblFn := p.StringFunc("cancelLabel")
	bgFn := resolveInlineConfirmBg(p.String("background"))
	padX := float32(p.Float("padX", float64(theme.Space16)))
	onConfirm := p.Callback("onConfirm")
	onCancel := p.Callback("onCancel")

	attrs := []s.Attr{s.Width(s.Fill), s.Position(s.Relative)}
	if p.Bool("rowExit", true) {
		attrs = append(attrs, uiform.InlineConfirmRowExit())
	}
	wrap := ui.Box().Key(key + "-wrap").Style(attrs...)
	p.ApplyStyle(wrap)
	wrap.Children(func() {
		p.MountChildren()
		uiform.InlineConfirm(uiform.InlineConfirmSpec{
			Key:          key,
			Open:         openFn,
			Question:     questionFn,
			ConfirmLabel: confirmLblFn,
			CancelLabel:  cancelLblFn,
			Background:   bgFn,
			PadX:         padX,
			OnConfirm: func() {
				h.markTrustedInput()
				if onConfirm != nil {
					onConfirm()
				}
			},
			OnCancel: func() {
				h.markTrustedInput()
				if onCancel != nil {
					onCancel()
				}
			},
		})
	})
}
