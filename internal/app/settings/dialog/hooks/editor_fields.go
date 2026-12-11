// editor_fields.go 承载新建/编辑钩子弹窗的输入控件、开关行与占位提示辅助。
package hooks

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	corehooks "plume/internal/core/agent/runtime/hooks"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func buildFocusInput[P ui.StringValue](
	r ui.Reader[theme.Palette],
	boxAttr s.Attr,
	key string,
	valSig *ui.Signal[string],
	dst *string,
	ref *ui.Element,
	focusSig *ui.Signal[string],
	focusVal, label string,
	placeholder P,
	mono bool,
	ed *EditorState,
	onChange func(),
) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key(key + "-box").Style(boxAttr).Children(func() {
		inAttrs := []s.Attr{s.PlaceholderColor(inkFaint), s.FontSize(theme.FontControl), s.TextColor(ink), s.Grow(1), s.MinWidth(0)}
		if mono {
			inAttrs = append(inAttrs, s.Font("monospace"))
		}
		ti := ui.TextInputBase(valSig).
			Placeholder(placeholder).
			OnChange(func() {
				if dst != nil {
					*dst = valSig.Peek()
				}
				if onChange != nil {
					onChange()
				}
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					if ed != nil {
						ed.FocusField = "dialog"
					}
					focusSig.Set("dialog")
					return true
				}
				return false
			})
		ti.Key(key+"-in").
			Ref(ref).
			FocusBind(focusSig, focusVal).
			Label(label).
			Style(inAttrs...).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
	})
}

func buildSwitchRow(r ui.Reader[theme.Palette], key, title, detail string, checked *ui.Signal[bool], topDivider bool, onChange func(bool)) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Align(s.Center), s.Gap(theme.Space12)}
	if topDivider {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })))
	}
	ui.Row().Key(key + "-row").Style(rowAttrs...).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
			if detail != "" {
				ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(inkFaint))
			}
		})
		form.Switch(key, title, checked, onChange)
	})
}

func matcherPlaceholder(ev corehooks.Event) string {
	if corehooks.IsToolEvent(ev) {
		return locales.HooksMatcherHintTool()
	}
	switch ev {
	case corehooks.EventSessionStart, corehooks.EventStopFailure, corehooks.EventSessionEnd:
		return locales.HooksMatcherHintReason()
	default:
		return locales.HooksMatcherHintGeneral()
	}
}
