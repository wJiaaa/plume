// ghost.go 实现输入框空态下的 :followup 灰字幽灵建议层与 Tab 一键填入逻辑。
package richinput

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

func canShowGhostSuggestion(doc *richtext.Document, value *string, opts Options, composing bool) bool {
	if composing {
		return false
	}
	if strings.TrimSpace(opts.GhostSuggestion) == "" {
		return false
	}
	if value != nil && *value != "" {
		return false
	}
	return doc == nil || doc.Text().Len() == 0
}

func buildGhostSuggestionOverlay(c *ui.Context, key string, p theme.Palette, opts Options, fontSize, lineHeight float32) {
	sug := strings.TrimSpace(opts.GhostSuggestion)
	if sug == "" {
		return
	}
	hint := strings.TrimSpace(opts.GhostHint)
	if hint == "" {
		hint = "Tab"
	}
	row := ui.Row(c.Key(key + "-ghost")).Absolute().Top(opts.PadTop).Left(opts.PadLeft).Right(opts.PadRight).
		AlignItems(ui.Center).Gap(theme.Space8).PassThrough()
	row.Children(func() {
		ui.Text(c, sug).FontSize(fontSize).LineHeight(lineHeight).TextColor(p.InkFaint).
			SingleLine().Shrink(1).MinWidth(0).Unselectable()
		ui.Box(c).Height(18).Padding(0, 5).Radius(p.RXS).Border(1, p.LineSoft).
			Background(p.Card.Alpha(theme.Lerp(0.65, 0.55, p.DarkMix))).Center().Shrink(0).Children(func() {
			ui.Text(c, hint).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Unselectable()
		})
	})
}

func acceptGhostSuggestion(st *State, value *string, opts Options, availW, fontSize, lineHeight float32) bool {
	sug := strings.TrimSpace(opts.GhostSuggestion)
	if sug == "" {
		return false
	}
	if opts.OnAcceptGhost != nil {
		opts.OnAcceptGhost(sug)
		return true
	}
	st.ReplaceMarkdownWithChips(sug, value, opts.Chips, availW, fontSize, lineHeight)
	st.SetCaretEnd()
	return true
}

func updateIMEComposingFromEvent(mod *pointerModState, ev ui.InputEvent, svc ui.Services) {
	switch ev.Kind {
	case ui.InputCompose:
		if next := ev.Text != ""; mod.composing != next {
			mod.composing = next
			svc.Invalidate()
		}
	case ui.InputText:
		if mod.composing {
			mod.composing = false
			svc.Invalidate()
		}
	}
}

func syncIMEComposingFromEmptyDoc(mod *pointerModState, paraIndex int, doc *richtext.Document, text string, svc ui.Services) {
	if paraIndex != 0 || doc.Text().Len() != 0 {
		return
	}
	if next := text != ""; mod.composing != next {
		mod.composing = next
		svc.Invalidate()
	}
}
