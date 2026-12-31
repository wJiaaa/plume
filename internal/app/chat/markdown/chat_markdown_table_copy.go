// chat_markdown_table_copy.go 负责 Markdown 表格的 Markdown/TSV 剪贴板文本序列化与表头右上角悬停操作条。
package markdown

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

type mdTableActionsSpec struct {
	pal                ui.Reader[theme.Palette]
	readProf           func() markdownstyle.Profile
	tableKey           string
	defaultH           float32
	headRowSize        *ui.Reader[ui.Size]
	hscroll            *ui.ScrollState
	wrappedSig         *ui.Signal[bool]
	hoveredSig         *ui.Signal[bool]
	actionsHoveredSig  *ui.Signal[bool]
	showWrapToggleMemo *ui.Memo[bool]
	readRed            func() bool
	markdownText       string
	tsvText            string
}

func sanitizeTableCellInline(raw string) string {
	cleaned := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(raw)
	return strings.TrimSpace(cleaned)
}

func formatTableAlignMarker(a parser.Align) string {
	switch a {
	case parser.AlignCenter:
		return ":---:"
	case parser.AlignRight:
		return "---:"
	case parser.AlignLeft:
		return ":---"
	default:
		return "---"
	}
}

func formatTableMarkdown(d *parser.Document, aligns []parser.Align, mc *TableMeasureCache) string {
	if d == nil || mc == nil || len(mc.rows) == 0 || mc.cols <= 0 {
		return ""
	}
	src := d.Source()
	var out strings.Builder
	writeRow := func(rd tableRowData) {
		out.WriteString("| ")
		for col := range mc.cols {
			if col > 0 {
				out.WriteString(" | ")
			}
			cellIdx := mc.cellsFlat[rd.cellsStart+col]
			if cellIdx < 0 || cellIdx >= d.Len() {
				continue
			}
			cb := d.Block(cellIdx)
			if cb.Start >= 0 && cb.End <= len(src) && cb.Start <= cb.End {
				out.WriteString(sanitizeTableCellInline(src[cb.Start:cb.End]))
			}
		}
		out.WriteString(" |")
	}
	for rIdx, rd := range mc.rows {
		if rIdx > 0 {
			out.WriteByte('\n')
		}
		writeRow(rd)
		if rIdx == 0 && rd.header {
			out.WriteString("\n| ")
			for col := range mc.cols {
				if col > 0 {
					out.WriteString(" | ")
				}
				var a parser.Align
				if col < len(aligns) {
					a = aligns[col]
				}
				out.WriteString(formatTableAlignMarker(a))
			}
			out.WriteString(" |")
		}
	}
	return out.String()
}

func formatTableTSV(d *parser.Document, mc *TableMeasureCache) string {
	if d == nil || mc == nil || len(mc.rows) == 0 || mc.cols <= 0 {
		return ""
	}
	var out strings.Builder
	for rIdx, rd := range mc.rows {
		if rIdx > 0 {
			out.WriteByte('\n')
		}
		for col := range mc.cols {
			if col > 0 {
				out.WriteByte('\t')
			}
			cellIdx := mc.cellsFlat[rd.cellsStart+col]
			if cellIdx < 0 || cellIdx >= d.Len() {
				continue
			}
			out.WriteString(sanitizeTableCellInline(parser.PlainText(d.Inlines(cellIdx))))
		}
	}
	return out.String()
}

func (a *view) buildMarkdownTableActions(spec mdTableActionsSpec) {
	copyMdCopied := ui.NewSignal(false)
	copyTsvCopied := ui.NewSignal(false)

	readHeaderBg := func(cur theme.Palette) s.Color {
		prof := markdownstyle.DefaultProfile()
		if spec.readProf != nil {
			prof = ui.Untrack(spec.readProf)
		}
		return markdownstyle.ResolveTableSurface(cur, prof).HeaderBg
	}

	actions := ui.Row().Key("mdtbl-act-"+spec.tableKey).Style(
		s.Position(s.Absolute), s.Top(0), s.Right(0),
		s.Height(func() s.Length {
			if *spec.headRowSize != nil {
				if h := (*spec.headRowSize).Get().Height; h > 1 {
					return s.Px(h - 1)
				}
			}
			return s.Px(spec.defaultH)
		}),
		s.Justify(s.End), s.Align(s.Center), s.Gap(2), s.Padding(0, 6, 0, 20),
	).OnHover(spec.actionsHoveredSig.Set)
	theme.RepaintOn(actions, spec.pal)
	actions.Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		// 渐变遮罩与表头使用同一套 ResolveTableSurface.HeaderBg，消除工具条左缘接缝色差。
		bg := readHeaderBg(spec.pal.Peek())
		fadeEnd := min(float32(1), 18.0/r.W)
		painter.FillGradient(r, ui.LinearGradient{
			From: bg.Alpha(0), To: bg, Angle: 90, End: fadeEnd,
		}, 0)
	})

	actionOpacity := theme.AnimateToOrJump(func() float32 {
		if spec.hoveredSig.Get() ||
			spec.actionsHoveredSig.Get() ||
			copyMdCopied.Get() ||
			copyTsvCopied.Get() ||
			actions.FocusWithin() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}, spec.readRed)
	actions.Style(ui.LiveOpacity(actionOpacity))

	inkFn := func(cur theme.Palette) s.Color { return cur.Ink }
	actions.Children(func() {
		action.CopyButton(action.CopySpec{
			Key:      "mdtbl-copy-md-" + spec.tableKey,
			Icon:     icons.Copy,
			Label:    locales.MdTableCopyMarkdown,
			Copied:   copyMdCopied,
			Size:     22,
			IconSize: 12.5,
			Radius:   6,
			Ink:      inkFn,
			Text:     func() string { return spec.markdownText },
		})
		action.CopyButton(action.CopySpec{
			Key:      "mdtbl-copy-tsv-" + spec.tableKey,
			Icon:     icons.Table,
			Label:    locales.MdTableCopyTSV,
			Copied:   copyTsvCopied,
			Size:     22,
			IconSize: 12.5,
			Radius:   6,
			Ink:      inkFn,
			Text:     func() string { return spec.tsvText },
		})
		ui.Show(spec.showWrapToggleMemo, func() {
			labelFn := func() string {
				if spec.wrappedSig.Get() {
					return locales.MdTableScrollX()
				}
				return locales.PreviewWrapTooltip()
			}
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:                  "mdtbl-wrapbtn-" + spec.tableKey,
				Label:                labelFn,
				TooltipFallbackLabel: true,
				TooltipPlacement:     theme.TooltipTop,
				Tone:                 primitive.ToneSubtle,
				Radius:               primitive.RadiusSM,
				CustomRadius:         6,
				Width:                22,
				Height:               22,
				Justify:              s.Center,
				PressScale:           theme.PressScaleDown,
				Active:               func() bool { return !spec.wrappedSig.Get() },
				OnClick: func() {
					next := !spec.wrappedSig.Peek()
					if a.host.cache.mdTableWrap == nil {
						a.host.cache.mdTableWrap = map[string]bool{}
					}
					a.host.cache.mdTableWrap[spec.tableKey] = next
					spec.hscroll.ScrollTo(0, 0)
					spec.wrappedSig.Set(next)
				},
				Children: func(_ primitive.InteractiveState) {
					ui.DynamicOn(spec.wrappedSig.Get, func(wrapped bool) {
						ic := icons.WrapText
						if wrapped {
							ic = icons.MoveHorizontal
						}
						action.AnimatedIconGroup("mdtbl-wrapbtn-"+spec.tableKey+"-anim", ic, 12.5, s.Color{})
					})
				},
			})
		})
	})
}
