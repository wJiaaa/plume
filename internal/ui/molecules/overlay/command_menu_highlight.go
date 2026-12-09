// command_menu_highlight.go 提供命令菜单单行文字的主题蓝关键词精准高亮与响应式颜色属性辅助。
package overlay

import (
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func commandMenuIconColorAttr(r ui.Reader[theme.Palette], custom s.Color, customFn func() s.Color, activeMemo *ui.Memo[bool], staticActive bool) s.Attr {
	if customFn != nil {
		return s.TextColor(customFn)
	}
	if custom.IsSet() {
		return s.TextColor(custom)
	}
	if activeMemo != nil {
		return s.TextColor(func() s.Color {
			cur := r.Get()
			if activeMemo.Get() {
				return cur.Ink
			}
			return cur.IconMuted
		})
	}
	if staticActive {
		return s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink }))
	}
	return s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted }))
}

func commandMenuDescColorAttr(r ui.Reader[theme.Palette], activeMemo *ui.Memo[bool], staticActive bool) s.Attr {
	if activeMemo != nil {
		return s.TextColor(func() s.Color {
			cur := r.Get()
			if activeMemo.Get() {
				return cur.InkMuted
			}
			return cur.InkFaint
		})
	}
	if staticActive {
		return s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted }))
	}
	return s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint }))
}

func renderCommandMenuName(r ui.Reader[theme.Palette], item CommandMenuItem, query string) {
	boxAttrs := []s.Attr{s.NoShrink(true), s.Overflow(s.Clip), s.Align(s.Center)}
	if item.Description != "" {
		boxAttrs = append(boxAttrs, s.MaxWidth(commandMenuNameMaxWithSub))
	} else {
		boxAttrs = []s.Attr{s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip), s.Align(s.Center)}
	}
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	accentCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	ui.Box().Style(boxAttrs...).Children(func() {
		segs, _ := matchHighlightSegments(item.Name, query)
		ui.RichText(func() {
			if item.Prefix != "" {
				ui.Text(item.Prefix).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(inkFaint),
				)
			}
			for _, seg := range segs {
				col := inkCol
				if seg.matched {
					col = accentCol
				}
				ui.Text(seg.text).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.TextColor(col),
				)
			}
		}).Style(s.SingleLine(true), s.Ellipsis("…"))
	})
}

func renderCommandMenuDescription(r ui.Reader[theme.Palette], desc, query string, baseColorAttr s.Attr) {
	segs, hasMatch := matchHighlightSegments(desc, query)
	if !hasMatch {
		ui.Text(desc).Style(
			s.FontSize(theme.FontSmall), baseColorAttr,
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		return
	}
	accentCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	ui.RichText(func() {
		for _, seg := range segs {
			if seg.matched {
				ui.Text(seg.text).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(accentCol),
				)
				continue
			}
			ui.Text(seg.text).Style(s.FontSize(theme.FontSmall), baseColorAttr)
		}
	}).Style(s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
}

type highlightSegment struct {
	text    string
	matched bool
}

// matchHighlightSegments 按 UTF-8 rune 安全的忽略大小写子串匹配切分高亮片段，用于主题蓝关键词精准高亮。
func matchHighlightSegments(text, query string) ([]highlightSegment, bool) {
	if text == "" {
		return nil, false
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []highlightSegment{{text: text}}, false
	}
	textRunes, queryRunes := []rune(text), []rune(q)
	if len(queryRunes) == 0 || len(queryRunes) > len(textRunes) {
		return []highlightSegment{{text: text}}, false
	}
	lowerText := make([]rune, len(textRunes))
	for i, r := range textRunes {
		lowerText[i] = unicode.ToLower(r)
	}
	lowerQuery := make([]rune, len(queryRunes))
	for i, r := range queryRunes {
		lowerQuery[i] = unicode.ToLower(r)
	}

	var segs []highlightSegment
	matchedAny, pos, qLen := false, 0, len(lowerQuery)
	for i := 0; i <= len(lowerText)-qLen; {
		eq := true
		for j := range qLen {
			if lowerText[i+j] != lowerQuery[j] {
				eq = false
				break
			}
		}
		if !eq {
			i++
			continue
		}
		matchedAny = true
		if i > pos {
			segs = append(segs, highlightSegment{text: string(textRunes[pos:i])})
		}
		segs = append(segs, highlightSegment{text: string(textRunes[i : i+qLen]), matched: true})
		i += qLen
		pos = i
	}
	if !matchedAny {
		return []highlightSegment{{text: text}}, false
	}
	if pos < len(textRunes) {
		segs = append(segs, highlightSegment{text: string(textRunes[pos:])})
	}
	return segs, true
}
