// render_shortcut.go 实现原生轻槽位的实时快捷键录制控件（NodeShortcut）、
// 纯图标 composer_item 圆形按钮以及 native_settings 的 Satin 左右分栏动作行（NodeRow align=between）。
package pluginsurface

import (
	"cmp"
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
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

type shortcutRecorderState struct {
	recording bool
	handle    ui.Handle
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
	for _, s := range items {
		if !isHiddenInlineSurface(s) {
			out = append(out, s)
		}
	}
	return out
}

func isHiddenInlineSurface(s Surface) bool {
	return s.Document.Slot == uischema.SlotComposerItem && s.Document.Disabled && isIconOnlySurface(s.Document)
}

func (st *State) renderIconOnlyComposerButton(c *ui.Context, p Palette, keyPrefix string, s Surface) {
	doc := s.Document
	icon := resolveSurfaceIcon(doc.Icon)
	tip := inlineTooltip(s)
	lbl := strings.TrimSpace(tip)
	if lbl == "" {
		lbl = doc.ID
	}
	btn := ui.ButtonBase(c.Key(keyPrefix+"-icon-btn")).Size(28, 28).Shrink(0).Radius(14).Center().
		Cursor(ui.CursorPointer).Label(lbl).Disabled(doc.Disabled)
	if tip != "" {
		btn.Tooltip(tip)
	}
	p.Hover(btn)
	fg := p.InkMuted
	if !doc.Disabled && btn.Hovered() {
		btn.Background(p.CardHover)
		fg = p.Ink
	}
	if doc.Disabled {
		btn.Opacity(0.45)
	}
	btn.Children(func() { ui.Icon(c, icon).Size(15, 15).TextColor(fg) })
	owner, gen, docID, rev := s.Owner, s.Generation, doc.ID, s.Revision
	btn.OnClick(func() {
		_ = st.submitUIAction(owner, gen, docID, rev, docID, true)
	})
}

func (st *State) renderShortcutNode(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, draft *draftState) {
	fieldErr := ""
	if draft != nil {
		fieldErr = draft.fieldErrors[n.ID]
	}
	stableKey := fmt.Sprintf("ps-hk-%s-%s-%s", s.Owner, s.Document.ID, n.ID)
	form.Field(c, p, form.FieldSpec{
		Key:      key + "-fld-" + n.ID,
		Label:    n.Label,
		Required: n.Required,
		Hint:     n.Tooltip,
		Error:    fieldErr,
	}, func() {
		st.renderShortcutControl(c, p, key, stableKey, s, n, draft)
	})
}

func (st *State) renderSettingsShortcutRow(
	c *ui.Context, p Palette, key, stableKey string, s Surface, n uischema.Node, draft *draftState,
) {
	disabled := s.Document.Disabled || n.Disabled
	fieldErr := ""
	if draft != nil {
		fieldErr = draft.fieldErrors[n.ID]
	}
	row := ui.Row(c.Key(key+"-hk-row-"+n.ID)).FillWidth().Padding(13, theme.Space16).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space12)
	if disabled {
		row.Opacity(0.50)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
				ui.Text(c, n.Label).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				if n.Required {
					ui.Text(c, "*").FontSize(theme.FontControl).TextColor(p.Danger)
				}
			})
			if tip := strings.TrimSpace(n.Tooltip); tip != "" {
				ui.Text(c, tip).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(nodeTextColor(p, n.Tone, true))
			}
			if fieldErr != "" {
				ui.Text(c, fieldErr).FontSize(theme.FontCaption).TextColor(p.Danger)
			}
		})
		st.renderShortcutControl(c, p, key, stableKey+"-hk-"+n.ID, s, n, draft)
	})
}

func (st *State) renderShortcutControl(
	c *ui.Context, p Palette, key, stableKey string, s Surface, n uischema.Node, draft *draftState,
) {
	disabled := s.Document.Disabled || n.Disabled
	ptr := draft.textPtr(n)
	val := strings.TrimSpace(*ptr)

	wrap := ui.Row(c.Key(stableKey + "-wrap")).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0)
	rec := ui.Local(wrap, "recorder", func() shortcutRecorderState { return shortcutRecorderState{} })
	if rec.recording && (disabled || !rec.handle.Focused(c)) {
		rec.recording = false
	}

	placeholder := strings.TrimSpace(n.Placeholder)
	if placeholder == "" {
		placeholder = "点击录制快捷键"
	}
	recordingHint := "按下快捷键…"
	if isASCIIOnly(placeholder) {
		recordingHint = "Press shortcut..."
	}

	displayText, textCol, bg, borderCol := placeholder, p.InkMuted, p.Input, p.Line
	switch {
	case rec.recording:
		displayText, textCol, bg, borderCol = recordingHint, p.Accent, p.AccentDim, p.Accent
	case val != "":
		displayText, textCol = formatShortcutDisplay(val, runtime.GOOS), p.Ink
	}

	owner, gen, docID, rev, fldID, submitOnChange := s.Owner, s.Generation, s.Document.ID, s.Revision, n.ID, n.SubmitOnChange
	applyNext := func(next string) {
		*ptr = next
		draft.clearFieldError(fldID)
		if submitOnChange {
			_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
		}
	}

	wrap.Children(func() {
		btn := ui.ButtonBase(c.Key(stableKey+"-btn")).MinWidth(148).Height(30).Padding(0, 12).
			Radius(p.RBtn).Center().Background(bg).Border(1, borderCol).
			Label(n.Label).Disabled(disabled).Bind(&rec.handle)
		if !disabled {
			btn.Cursor(ui.CursorPointer)
		}
		if !rec.recording && !disabled && btn.Hovered() {
			p.Hover(btn.Background(p.CardHover))
		} else {
			p.Hover(btn)
		}
		btn.HandleInput(func(ev ui.InputEvent) bool {
			if !rec.recording || ev.Kind != ui.InputKeyDown {
				return false
			}
			if ev.Key == ui.KeyEscape {
				rec.recording = false
				rec.handle.CancelFocus(c)
				return true
			}
			if ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete {
				rec.recording = false
				rec.handle.CancelFocus(c)
				applyNext("")
				return true
			}
			acc := recordAcceleratorFromEvent(ev)
			if acc == "" {
				return true
			}
			rec.recording = false
			rec.handle.CancelFocus(c)
			applyNext(acc)
			return true
		})
		btn.Children(func() {
			ui.Text(c, displayText).FontSize(theme.FontCaption).FontFeatures("tnum").
				FontWeight(theme.WeightMedium).TextColor(textCol).SingleLine()
		})
		if !disabled {
			btn.OnClick(func() {
				rec.recording = true
				rec.handle.Focus(c)
			})
		}

		if !disabled && val != "" {
			clearTip := "清除快捷键"
			if isASCIIOnly(placeholder) {
				clearTip = "Clear shortcut"
			}
			action.Button(c, p, action.ButtonSpec{
				Key:     key + "-hk-clr-" + n.ID,
				Icon:    icons.Eraser,
				Tooltip: clearTip,
				Tone:    action.ToneOutline,
				Size:    action.SizeXS,
				OnClick: func() {
					rec.recording = false
					rec.handle.CancelFocus(c)
					applyNext("")
				},
			})
		}
	})
}

func (st *State) renderSettingsActionRow(c *ui.Context, p Palette, key string, s Surface, n uischema.Node) {
	ui.Row(c.Key(key+"-act-row")).FillWidth().Padding(13, theme.Space16).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space12).Children(func() {
		if len(n.Children) == 0 {
			return
		}
		left := n.Children[0]
		if left.Kind == uischema.NodeStack {
			ui.Column(c.Key(key + "-act-l")).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				for i, ch := range left.Children {
					chKey := fmt.Sprintf("%s-l%d", key, i)
					if ch.Kind == uischema.NodeText {
						if i == 0 && !ch.Muted && ch.Tone == "" {
							ui.Text(c.Key(chKey), ch.Text).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
						} else {
							el := ui.Text(c.Key(chKey), ch.Text).FontSize(theme.FontCaption).LineHeight(1.4).
								TextColor(nodeTextColor(p, ch.Tone, true))
							if ch.Mono {
								el.Font("monospace")
							}
						}
						continue
					}
					st.buildNodes(c, p, chKey, s, []uischema.Node{ch}, false)
				}
			})
		} else {
			ui.Box(c.Key(key + "-act-l")).Grow(1).MinWidth(0).Children(func() {
				st.buildNodes(c, p, key+"-l", s, []uischema.Node{left}, false)
			})
		}
		if len(n.Children) > 1 {
			ui.Row(c.Key(key + "-act-r")).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
				for i, ch := range n.Children[1:] {
					st.renderSettingsRowTrailing(c, p, fmt.Sprintf("%s-r%d", key, i), s, ch)
				}
			})
		}
	})
}

func (st *State) renderSettingsRowTrailing(c *ui.Context, p Palette, key string, s Surface, n uischema.Node) {
	switch n.Kind {
	case uischema.NodeButton:
		st.renderSettingsToolbarButton(c, p, key, s, n)
	case uischema.NodeBadge:
		display.Badge(c, p, display.BadgeSpec{Key: key, Text: n.Text, Tone: mapBadgeTone(n.EffectiveTone()), Dot: true})
	case uischema.NodeRow:
		ui.Row(c.Key(key)).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
			for i, ch := range n.Children {
				st.renderSettingsRowTrailing(c, p, fmt.Sprintf("%s-%d", key, i), s, ch)
			}
		})
	default:
		st.buildNodes(c, p, key, s, []uischema.Node{n}, true)
	}
}

func isASCIIOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return s != ""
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
func recordAcceleratorFromEvent(ev ui.InputEvent) string {
	key := ev.PhysicalKey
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
