// ghost.go 实现输入框空态下的幽灵建议层、占位符兜底、选项访问器以及外层指针/IME/键盘交互分发。
package richinput

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

func canShowGhostSuggestion(doc *richtext.Document, value *ui.Signal[string], opts Options, composing bool) bool {
	if composing {
		return false
	}
	if strings.TrimSpace(opts.ghostSuggestion()) == "" {
		return false
	}
	if value != nil && value.Get() != "" {
		return false
	}
	return doc == nil || doc.Text().Len() == 0
}

func (o Options) placeholder() string {
	if o.PlaceholderFunc != nil {
		return o.PlaceholderFunc()
	}
	return o.Placeholder
}

func canShowGhostOrPlaceholder(doc *richtext.Document, value *ui.Signal[string], opts Options, composing bool) bool {
	if composing {
		return false
	}
	if value != nil && value.Get() != "" {
		return false
	}
	if doc != nil && doc.Text().Len() != 0 {
		return false
	}
	if strings.TrimSpace(opts.ghostSuggestion()) != "" {
		return true
	}
	return (opts.GhostSuggestion != nil || opts.PlaceholderFunc != nil) && strings.TrimSpace(opts.placeholder()) != ""
}

func (o Options) ghostHint() string {
	raw := o.GhostHint
	if o.GhostHintFunc != nil {
		raw = o.GhostHintFunc()
	}
	if hint := strings.TrimSpace(raw); hint != "" {
		return hint
	}
	return "Tab"
}

func buildGhostSuggestionOverlay(key string, pal ui.Reader[theme.Palette], opts Options, fontSize, lineHeight float32) {
	c := ui.Current()
	if pal == nil {
		pal = theme.Reader()
	}
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	hasGhost := func() bool { return strings.TrimSpace(opts.ghostSuggestion()) != "" }
	row := ui.Row().Key(key+"-ghost").Style(
		s.Position(s.Absolute),
		s.Top(opts.PadTop), s.Left(opts.PadLeft), s.Right(opts.PadRight),
		s.Align(s.Center), s.Gap(theme.Space8),
	).IgnoreInput(true)
	row.Children(func() {
		ui.Show(hasGhost, func() {
			ui.Text(func() string { return strings.TrimSpace(opts.ghostSuggestion()) }).Style(
				s.FontSize(fontSize), s.LineHeight(lineHeight),
				s.TextColor(faintCol),
				s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			).Unselectable()
			ui.Box().Style(
				s.Height(18), s.Padding(0, 5), s.BorderWidth(1),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RXS),
						s.BorderColor(cur.LineSoft),
						s.Background(cur.Card.Alpha(theme.Lerp(0.65, 0.55, cur.DarkMix))),
					)
				}),
			).Children(func() {
				ui.Text(opts.ghostHint).Style(
					s.FontSize(theme.FontMicro),
					s.TextColor(faintCol),
					s.SingleLine(true),
				).Unselectable()
			})
		}, func() {
			lineH := fontSize * lineHeight
			attr := s.Of(s.FontSize(fontSize), s.LineHeight(lineHeight), s.SingleLine(true), s.Ellipsis("…"))
			ph := ui.Box().Key(key+"-placeholder").Style(s.Grow(1), s.MinWidth(0), s.Height(lineH), s.Overflow(s.Clip))
			theme.RepaintOn(ph, pal)
			if opts.PlaceholderFunc != nil {
				ui.Watch(opts.PlaceholderFunc, func(_, _ string) {
					if ph.Valid() {
						ph.Repaint()
					}
				})
			}
			ph.Draw(func(painter *ui.Painter, r ui.Rect) {
				text := strings.TrimSpace(ui.Untrack(opts.placeholder))
				if r.W > 0 && text != "" {
					painter.Text(c.ShapeText(text, attr, r.W), r.X, r.Y, pal.Peek().InkFaint)
				}
			})
		})
	})
}

func acceptGhostSuggestion(st *State, value *ui.Signal[string], opts Options, availW, fontSize, lineHeight float32) bool {
	sug := strings.TrimSpace(opts.ghostSuggestion())
	if sug == "" {
		return false
	}
	if opts.OnAcceptGhost != nil {
		opts.OnAcceptGhost(sug)
		return true
	}
	var out string
	st.ReplaceMarkdownWithChips(sug, &out, opts.chips(), availW, fontSize, lineHeight)
	st.SetCaretEnd()
	if value != nil && value.Peek() != out {
		value.Set(out)
	}
	return true
}

func updateIMEComposingFromEvent(composingSig *ui.Signal[bool], ev ui.InputEvent) {
	switch ev.Kind {
	case ui.InputCompose:
		next := ev.Text != ""
		if composingSig.Peek() != next {
			composingSig.Set(next)
		}
	case ui.InputText:
		if composingSig.Peek() {
			composingSig.Set(false)
		}
	}
}

func syncIMEComposingFromEmptyDoc(c *ui.Context, composingSig *ui.Signal[bool], paraIndex int, doc *richtext.Document, text string) {
	if paraIndex != 0 || ui.Untrack(func() int { return doc.Text().Len() }) != 0 {
		return
	}
	next := text != ""
	if composingSig.Peek() != next {
		c.Post(func() {
			if composingSig.Peek() != next {
				composingSig.Set(next)
			}
		})
	}
}

func (o Options) tokensVersion() int {
	if o.TokensVersion != nil {
		return o.TokensVersion()
	}
	return 0
}

func (o Options) chips() []InlineChip {
	if o.Chips != nil {
		return o.Chips()
	}
	return nil
}

func (o Options) chipsVersion() int {
	if o.ChipsVersion != nil {
		return o.ChipsVersion()
	}
	return 0
}

func (o Options) ghostSuggestion() string {
	if o.GhostSuggestion != nil {
		return o.GhostSuggestion()
	}
	return ""
}

func (o Options) maxHeight(minH, lineMaxH float32) float32 {
	mh := o.MaxHeight
	if o.MaxHeightFunc != nil {
		mh = o.MaxHeightFunc()
	}
	if mh > 0 {
		return max(minH, min(lineMaxH, mh))
	}
	return lineMaxH
}

func wireWrapInteractions(st *State, wrap ui.Element, ed *ui.Element, composingSig *ui.Signal[bool], hoverChipRev *ui.Signal[int], modsDown, modsUp *ui.Modifiers) {
	wrap.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			*modsDown, *modsUp = ev.Mods, ev.Mods
			if ev.Button == 1 {
				wb := wrap.Bounds()
				if id, _, ok := st.hitChipAtWindowPoint(wb.X+ev.X, wb.Y+ev.Y); ok {
					st.contextChipID = id
				} else {
					st.contextChipID = ""
				}
			}
		case ui.InputPointerUp:
			*modsUp = ev.Mods
		case ui.InputCompose, ui.InputText:
			updateIMEComposingFromEvent(composingSig, ev)
		}
	})
	wrap.OnPointerMove(func(x, y float32) {
		wb := wrap.Bounds()
		nextHover := ""
		if id, _, ok := st.hitChipAtWindowPoint(wb.X+x, wb.Y+y); ok {
			nextHover = id
		}
		if nextHover != st.hoveredChipID {
			st.hoveredChipID = nextHover
			hoverChipRev.Set(hoverChipRev.Peek() + 1)
		}
	})
	wrap.OnHover(func(in bool) {
		if !in && st.hoveredChipID != "" {
			st.hoveredChipID = ""
			hoverChipRev.Set(hoverChipRev.Peek() + 1)
		}
	})
	wrap.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ed.Valid() && !ui.Untrack(ed.Focused) {
			ed.Focus()
		}
	})
}

func handleEditorKey(
	c *ui.Context,
	st *State,
	doc *richtext.Document,
	value *ui.Signal[string],
	composingSig *ui.Signal[bool],
	opts Options,
	currentAvailW func() float32,
	fontSize, lineHeight float32,
	syncDocToValue func(),
	k ui.Key,
	mods ui.Modifiers,
) bool {
	if opts.OnKey != nil && opts.OnKey(k, mods) {
		return true
	}
	if k == ui.KeyTab && mods == 0 && !composingSig.Peek() &&
		ui.Untrack(func() bool { return canShowGhostSuggestion(doc, value, opts, false) }) {
		return acceptGhostSuggestion(st, value, opts, currentAvailW(), fontSize, lineHeight)
	}
	if (k == ui.KeyC || k == ui.KeyX) && mods == ui.Cmd && handleChipCopyOrCut(doc, c, k == ui.KeyX) {
		syncDocToValue()
		return true
	}
	if k == ui.KeyV && mods == ui.Cmd && opts.OnPasteImage != nil && opts.OnPasteImage() {
		return true
	}
	if k == ui.KeyEnter && (mods == 0 || mods == ui.Cmd) && opts.OnSubmit != nil {
		syncDocToValue()
		opts.OnSubmit(mods == ui.Cmd)
		return true
	}
	if k == ui.KeyEnter && mods == ui.Shift {
		if handleShiftEnter(doc) {
			syncDocToValue()
			return true
		}
	}
	return false
}
