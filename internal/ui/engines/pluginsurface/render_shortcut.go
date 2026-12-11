// render_shortcut.go 实现原生轻槽位的实时快捷键录制控件（NodeShortcut）、
// 纯图标 composer_item 圆形按钮以及 native_settings 的 Satin 左右分栏动作行（NodeRow align=between）。
package pluginsurface

import (
	"cmp"
	"fmt"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var surfaceIconMap = map[string]*ui.SVG{
	"camera": icons.Camera, "scissors": icons.Scissors, "folder": icons.FolderOpen,
	"pin": icons.Pin, "download": icons.Download, "eraser": icons.Eraser,
	"rotate-ccw": icons.RotateCcw, "grid": icons.LayoutGrid, "code": icons.Code2,
	"terminal": icons.Terminal, "git": icons.GitBranch, "settings": icons.Settings,
	"search": icons.Search, "bell": icons.Bell, "clock": icons.Clock,
	"file": icons.FileText, "globe": icons.Globe, "sparkles": icons.Sparkles,
	"wrench": icons.Wrench, "house": icons.House, "home": icons.House,
	"server": icons.Server, "images": icons.Images,
}

func resolveSurfaceIcon(name string) *ui.SVG {
	return cmp.Or(surfaceIconMap[strings.ToLower(strings.TrimSpace(name))], icons.Puzzle)
}

func isIconOnlySurface(doc uischema.Document) bool {
	return len(doc.Nodes) == 0 &&
		strings.TrimSpace(doc.Title) == "" &&
		strings.TrimSpace(doc.Badge) == "" &&
		strings.TrimSpace(doc.Icon) != ""
}

func visibleInlineSurfaces(items []Surface) []Surface {
	var out []Surface
	for _, item := range items {
		if !isHiddenInlineSurface(item) {
			out = append(out, item)
		}
	}
	return out
}

func isHiddenInlineSurface(surf Surface) bool {
	return surf.Document.Slot == uischema.SlotComposerItem && surf.Document.Disabled && isIconOnlySurface(surf.Document)
}

func (st *State) renderIconOnlyComposerButton(keyPrefix string, surf Surface) {
	doc := surf.Document
	icon := resolveSurfaceIcon(doc.Icon)
	tip := inlineTooltip(surf)
	lbl := strings.TrimSpace(tip)
	if lbl == "" {
		lbl = doc.ID
	}
	var disFn func() bool
	var extra []s.Attr
	if doc.Disabled {
		disFn = func() bool { return true }
		extra = append(extra, s.Opacity(0.45))
	}
	var tipFn func() string
	if tip != "" {
		tipFn = func() string { return tip }
	}
	owner, gen, docID, rev := surf.Owner, surf.Generation, doc.ID, surf.Revision
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          keyPrefix + "-icon-btn",
		Label:        func() string { return lbl },
		Tooltip:      tipFn,
		Tone:         primitive.ToneSubtle,
		CustomRadius: 14,
		Width:        28,
		Height:       28,
		ShrinkZero:   true,
		Align:        s.Center,
		Justify:      s.Center,
		Disabled:     disFn,
		ExtraStyle:   extra,
		OnClick: func() {
			_ = st.submitUIAction(owner, gen, docID, rev, docID, true)
		},
		Children: func(primitive.InteractiveState) {
			ui.Icon(icon).Style(s.Width(15), s.Height(15))
		},
	})
}

func (st *State) renderShortcutNode(key string, surf Surface, n uischema.Node, draft *draftState) {
	errSig := draft.errorSignal(n.ID)
	var errFn func() string
	if errSig != nil {
		errFn = errSig.Get
	}
	stableKey := fmt.Sprintf("ps-hk-%s-%s-%s", surf.Owner, surf.Document.ID, n.ID)
	form.Field(form.FieldSpec{
		Key:      key + "-fld-" + n.ID,
		Label:    n.Label,
		Required: n.Required,
		Hint:     n.Tooltip,
		Error:    errFn,
	}, func() {
		st.renderShortcutControl(key, stableKey, surf, n, draft)
	})
}

func (st *State) renderSettingsShortcutRow(
	key, stableKey string, surf Surface, n uischema.Node, draft *draftState,
) {
	r := theme.Reader()
	disabled := surf.Document.Disabled || n.Disabled
	errSig := draft.errorSignal(n.ID)
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Padding(13, theme.Space16), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space12)}
	if disabled {
		rowAttrs = append(rowAttrs, s.Opacity(0.50))
	}
	tone := n.Tone
	ui.Row().Key(key + "-hk-row-" + n.ID).Style(rowAttrs...).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space2)).Children(func() {
				ui.Text(n.Label).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(r, colorInk)))
				if n.Required {
					ui.Text("*").Style(s.FontSize(theme.FontControl), s.TextColor(theme.ColorOf(r, colorDanger)))
				}
			})
			if tip := strings.TrimSpace(n.Tooltip); tip != "" {
				ui.Text(tip).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return nodeTextColor(cur, tone, true) })))
			}
			renderInlineFieldError(errSig)
		})
		st.renderShortcutControl(key, stableKey+"-hk-"+n.ID, surf, n, draft)
	})
}

func (st *State) renderShortcutControl(
	key, stableKey string, surf Surface, n uischema.Node, draft *draftState,
) {
	r := theme.Reader()
	disabled := surf.Document.Disabled || n.Disabled
	valSig := draft.textSignal(n)
	recording := ui.NewSignal(false)

	placeholder := strings.TrimSpace(n.Placeholder)
	if placeholder == "" {
		placeholder = "点击录制快捷键"
	}
	recordingHint := "按下快捷键…"
	if isASCIIOnly(placeholder) {
		recordingHint = "Press shortcut..."
	}

	commitField := st.fieldChangeCommitter(surf, n, draft)
	applyNext := func(next string) {
		valSig.Set(next)
		commitField()
	}

	ui.Row().Key(stableKey+"-wrap").Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
		var disFn func() bool
		if disabled {
			disFn = func() bool { return true }
		}
		var onClick func()
		if !disabled {
			onClick = func() { recording.Set(true) }
		}
		btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:      stableKey + "-btn",
			Label:    func() string { return n.Label },
			Tone:     primitive.ToneBare,
			Radius:   primitive.RadiusBtn,
			MinWidth: 148,
			Height:   30,
			Padding:  s.Padding(0, 12),
			Align:    s.Center,
			Justify:  s.Center,
			Disabled: disFn,
			ExtraStyle: []s.Attr{
				s.BorderWidth(1),
				theme.HoverOf(r),
				s.Dynamic(func() s.Attr {
					cur := r.Get()
					if recording.Get() {
						return s.Of(s.Background(cur.AccentDim), s.BorderColor(cur.Accent))
					}
					if disabled {
						return s.Of(s.Background(cur.Input), s.BorderColor(cur.Line))
					}
					return s.Of(s.Background(cur.Input), s.BorderColor(cur.Line), s.Hover(s.Background(cur.CardHover)))
				}),
			},
			OnClick: onClick,
			Children: func(primitive.InteractiveState) {
				ui.Text(func() string {
					if recording.Get() {
						return recordingHint
					}
					if v := strings.TrimSpace(valSig.Get()); v != "" {
						return formatShortcutDisplay(v, runtime.GOOS)
					}
					return placeholder
				}).Style(
					s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
					s.FontWeight(theme.WeightMedium), s.SingleLine(true),
					s.TextColor(func() s.Color {
						cur := r.Get()
						if recording.Get() {
							return cur.Accent
						}
						if strings.TrimSpace(valSig.Get()) != "" {
							return cur.Ink
						}
						return cur.InkMuted
					}),
				)
			},
		}).FocusBind(recording, true)

		btn.OnKey(func(ev ui.KeyEvent) bool {
			if !recording.Peek() {
				return false
			}
			if ev.Key == ui.KeyEscape {
				recording.Set(false)
				return true
			}
			if ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete {
				recording.Set(false)
				applyNext("")
				return true
			}
			acc := recordAcceleratorFromEvent(ev)
			if acc == "" {
				return true
			}
			recording.Set(false)
			applyNext(acc)
			return true
		})

		if !disabled {
			clearTip := "清除快捷键"
			if isASCIIOnly(placeholder) {
				clearTip = "Clear shortcut"
			}
			ui.Show(func() bool { return strings.TrimSpace(valSig.Get()) != "" }, func() {
				action.Button(action.ButtonSpec{
					Key:     key + "-hk-clr-" + n.ID,
					Icon:    icons.Eraser,
					Tooltip: func() string { return clearTip },
					Tone:    action.ToneOutline,
					Size:    action.SizeXS,
					OnClick: func() {
						recording.Set(false)
						applyNext("")
					},
				})
			})
		}
	})
}

func (st *State) renderSettingsActionRow(key string, surf Surface, n uischema.Node) {
	r := theme.Reader()
	ui.Row().Key(key+"-act-row").Style(s.Width(s.Fill), s.Padding(13, theme.Space16), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space12)).Children(func() {
		if len(n.Children) == 0 {
			return
		}
		left := n.Children[0]
		if left.Kind == uischema.NodeStack {
			ui.Column().Key(key+"-act-l").Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				for i, ch := range left.Children {
					chKey := fmt.Sprintf("%s-l%d", key, i)
					if ch.Kind == uischema.NodeText {
						if i == 0 && !ch.Muted && ch.Tone == "" {
							ui.Text(ch.Text).Key(chKey).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(r, colorInk)))
						} else {
							chTone := ch.Tone
							attrs := []s.Attr{
								s.FontSize(theme.FontCaption),
								s.LineHeight(1.4),
								s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return nodeTextColor(cur, chTone, true) })),
							}
							if ch.Mono {
								attrs = append(attrs, s.Font("monospace"))
							}
							ui.Text(ch.Text).Key(chKey).Style(attrs...)
						}
						continue
					}
					st.buildNodes(chKey, surf, []uischema.Node{ch}, false)
				}
			})
		} else {
			ui.Box().Key(key+"-act-l").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				st.buildNodes(key+"-l", surf, []uischema.Node{left}, false)
			})
		}
		if len(n.Children) > 1 {
			ui.Row().Key(key+"-act-r").Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
				for i, ch := range n.Children[1:] {
					st.renderSettingsRowTrailing(fmt.Sprintf("%s-r%d", key, i), surf, ch)
				}
			})
		}
	})
}

func (st *State) renderSettingsRowTrailing(key string, surf Surface, n uischema.Node) {
	switch n.Kind {
	case uischema.NodeButton:
		st.renderSettingsToolbarButton(key, surf, n)
	case uischema.NodeBadge:
		display.Badge(display.BadgeSpec{
			Key:  key,
			Text: func() string { return n.Text },
			Tone: mapBadgeTone(n.EffectiveTone()),
			Dot:  true,
		})
	case uischema.NodeRow:
		ui.Row().Key(key).Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
			for i, ch := range n.Children {
				st.renderSettingsRowTrailing(fmt.Sprintf("%s-%d", key, i), surf, ch)
			}
		})
	default:
		st.buildNodes(key, surf, []uischema.Node{n}, true)
	}
}

func isASCIIOnly(str string) bool {
	for i := 0; i < len(str); i++ {
		if str[i] >= 0x80 {
			return false
		}
	}
	return str != ""
}

func formatShortcutDisplay(acc, goos string) string {
	parts := strings.Split(strings.TrimSpace(acc), "+")
	out := make([]string, 0, len(parts))
	for _, raw := range parts {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			continue
		}
		if goos == "darwin" {
			switch strings.ToLower(tok) {
			case "cmdorctrl", "cmd", "command", "meta", "super":
				out = append(out, "⌘")
			case "ctrl", "control":
				out = append(out, "⌃")
			case "alt", "option", "opt":
				out = append(out, "⌥")
			case "shift":
				out = append(out, "⇧")
			default:
				out = append(out, tok)
			}
		} else {
			if strings.EqualFold(tok, "cmdorctrl") {
				out = append(out, "Ctrl")
			} else {
				out = append(out, tok)
			}
		}
	}
	if goos == "darwin" {
		return strings.Join(out, " ")
	}
	return strings.Join(out, "+")
}

// recordAcceleratorFromEvent 将真实键盘按下事件转换为规范全局热键字符串（至少含一个修饰键，或 F1-F12 功能键）。
func recordAcceleratorFromEvent(ev ui.KeyEvent) string {
	key := ev.Physical
	if key == ui.KeyUnknown {
		key = ev.Key
	}
	keyName, isFuncKey := keyToAcceleratorName(key)
	if keyName == "" {
		return ""
	}
	var parts []string
	if ev.Mods&ui.Cmd != 0 {
		parts = append(parts, "CmdOrCtrl")
	}
	if ev.Mods&ui.Ctrl != 0 && ev.Mods&ui.Cmd == 0 {
		parts = append(parts, "Ctrl")
	}
	if ev.Mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if ev.Mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if len(parts) == 0 && !isFuncKey {
		return ""
	}
	parts = append(parts, keyName)
	return strings.Join(parts, "+")
}

func keyToAcceleratorName(k ui.Key) (string, bool) {
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('A' + (k - ui.KeyA))), false
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0))), false
	}
	if k >= ui.KeyF1 && k <= ui.KeyF12 {
		return fmt.Sprintf("F%d", int(k-ui.KeyF1)+1), true
	}
	keyNames := map[ui.Key]string{
		ui.KeySpace: "Space", ui.KeyMinus: "-", ui.KeyEqual: "=", ui.KeyComma: ",",
		ui.KeyPeriod: ".", ui.KeySlash: "/", ui.KeySemicolon: ";", ui.KeyQuote: "'",
		ui.KeyBracketLeft: "[", ui.KeyBracketRight: "]", ui.KeyBackslash: `\`,
		ui.KeyBackquote: "`", ui.KeyUp: "Up", ui.KeyDown: "Down", ui.KeyLeft: "Left", ui.KeyRight: "Right",
	}
	return keyNames[k], false
}
