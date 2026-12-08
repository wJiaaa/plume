// gallery_lineage.go 实现画廊详情页衍生谱系单列拓扑树与左侧槽道矢量圆角折线：
// 对齐旧版 Electron Lineage.tsx：64px 行高 / 44px 缩略图 / 9px 槽距 / 5px 拐角半径，
// 使用 ui.Path + Painter.StrokePath 分层绘制旁支淡线与当前图祖先路径强调色线。
package image

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	lineageRowH    float32 = 64
	lineageThumb   float32 = 44
	lineageThumbPx         = 128
	lineageTop     float32 = (lineageRowH - lineageThumb) / 2
	lineageClear   float32 = 4
	lineageRadius  float32 = 5
	lineageLane    float32 = 9
	lineageFirst   float32 = 11
	lineageInset   float32 = 6
)

func (p *Plugin) buildGalleryLineageSection(
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	idx domain.GalleryIndex,
) {
	family := domain.FamilyOf(entry.Record.MediaPath, idx.Nodes)
	ui.Column().Key("gallery-lineage-sec").Style(s.Width(s.Fill)).Children(func() {
		ui.Row().Key("gallery-lineage-head").Style(
			s.Align(s.Baseline), s.Gap(8), s.Margin(0, 0, 8, 0),
		).Children(func() {
			ui.Text(m.GalleryDetailLineage()).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkMuted),
			)
			ui.Text(m.GalleryStepsCount(len(family))).Style(
				s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.FontFeatures("tnum"),
			)
		})
		p.buildGalleryLineage(pal, m, entry.Record.MediaPath, family, idx)
	})
}

func (p *Plugin) buildGalleryLineage(
	pal theme.Palette,
	m locales.Messages,
	currentMedia string,
	family []domain.FamilyNode,
	idx domain.GalleryIndex,
) {
	tree := domain.BuildLineageTree(family, currentMedia)
	if len(tree.Order) == 0 {
		return
	}
	column := lineageInset
	if tree.Lanes > 0 {
		column = lineageFirst + 3 + float32(tree.Lanes-1)*lineageLane
	}

	ui.Box().Key("gallery-lineage-list").Style(
		s.Width(s.Fill), s.Height(float32(len(tree.Order))*lineageRowH),
	).Children(func() {
		ui.Column().Key("gallery-lineage-rows").Style(s.Width(s.Fill)).Children(func() {
			for _, node := range tree.Order {
				entry, ok := idx.ByMedia[node.ID]
				if !ok {
					continue
				}
				p.buildGalleryLineageRow(pal, m, node, entry, node.ID == currentMedia, column)
			}
		})

		if len(tree.Links) > 0 {
			links := append([]domain.TreeLink(nil), tree.Links...)
			ui.Box().Key("gallery-lineage-links").Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
				drawLineageLinks(painter, r, pal, column, links)
			})
		}
	})
}

func (p *Plugin) buildGalleryLineageRow(
	pal theme.Palette,
	m locales.Messages,
	node domain.FamilyNode,
	entry domain.GalleryEntry,
	active bool,
	column float32,
) {
	words := lineageStepWords(m, entry)
	meta := lineageStepMeta(m, node, entry)

	ui.Box().Key("glin-row-"+node.ID).Style(
		s.Width(s.Fill), s.Height(lineageRowH), s.Padding(0, 0, 0, column-lineageInset),
	).Children(func() {
		btnAttrs := []s.Attr{
			s.Width(s.Fill), s.Height(s.Fill),
			s.Padding(0, 12, 0, lineageInset), s.Radius(pal.RBtn),
			s.Cursor(s.CursorPointer), theme.HoverAttr(pal.Animating),
		}
		if active {
			btnAttrs = append(btnAttrs, s.Background(pal.CardHover))
		} else {
			btnAttrs = append(btnAttrs,
				s.Background(s.Transparent),
				s.Hover(s.Background(pal.CardHover.Alpha(0.60))),
			)
		}
		btn := ui.ButtonBase().Key("glin-step-" + node.ID).Label(words).Tooltip(words).Style(btnAttrs...)

		btn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				thumb := ui.Box().Key("glin-thumb-"+node.ID).Style(
					s.Width(lineageThumb), s.Height(lineageThumb), s.NoShrink(true),
				)
				if active {
					// 在 44×44 缩略图外侧隔 2px 画 1.5px 强调色外框，不偏移列几何坐标。
					thumb.DrawOver(func(painter *ui.Painter, r ui.Rect) {
						out := ui.Rect{X: r.X - 2.75, Y: r.Y - 2.75, W: r.W + 5.5, H: r.H + 5.5}
						painter.Border(out, pal.Accent, 1.5, pal.RBtn+2.75)
					})
				}
				thumb.Children(func() {
					ui.Box().Style(
						s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
						s.Radius(pal.RBtn), s.Background(pal.Card), s.Overflow(s.Clip),
					).Children(func() {
						if bmp, _ := p.thumbBitmapState(node.ID, lineageThumbPx); bmp != nil {
							ui.Image(bmp).Fit(ui.Cover).Style(
								s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
							)
						} else {
							ui.Box().Style(
								s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
								s.Align(s.Center), s.Justify(s.Center),
							).Children(func() {
								ui.Icon(icons.Images).Style(s.Width(16), s.Height(16), s.TextColor(pal.InkFaint))
							})
						}
					})
				})

				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					wordCol := pal.Ink
					if entry.IsGiven() {
						wordCol = pal.InkMuted
					}
					ui.Text(words).Style(s.FontSize(theme.FontControl), s.TextColor(wordCol), s.SingleLine(true))
					ui.Text(meta).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint), s.SingleLine(true))
				})
			})
		})

		targetID := node.ID
		btn.OnClick(func() {
			p.openGalleryMedia(targetID)
		})
	})
}

func lineageStepWords(m locales.Messages, entry domain.GalleryEntry) string {
	if entry.IsGiven() {
		if strings.TrimSpace(entry.Record.FromMedia) != "" {
			return m.GalleryMarkedStep()
		}
		return m.GalleryGivenStep()
	}
	if words := entryAskWords(entry.Record); words != "" {
		return words
	}
	return m.GalleryNoWords()
}

func lineageStepMeta(m locales.Messages, node domain.FamilyNode, entry domain.GalleryEntry) string {
	var parts []string
	if entry.IsDrawn() {
		if len(node.Parents) > 0 || len(entry.Record.SourceMedia) > 0 || strings.TrimSpace(entry.Record.ParentImageID) != "" {
			parts = append(parts, m.GalleryStepEdited())
		} else {
			parts = append(parts, m.GalleryStepDrawn())
		}
	}
	if !entry.Record.CreatedAt.IsZero() {
		parts = append(parts, entry.Record.CreatedAt.In(time.Local).Format("15:04"))
	}
	if entry.IsDrawn() && entry.Record.BatchCount > 1 {
		parts = append(parts, fmt.Sprintf("%d/%d", entry.Record.BatchIndex+1, entry.Record.BatchCount))
	}
	return strings.Join(parts, " · ")
}

func drawLineageLinks(painter *ui.Painter, r ui.Rect, pal theme.Palette, column float32, links []domain.TreeLink) {
	var quiet, onPath ui.Path
	quiet.Cap(ui.RoundCap).Join(ui.RoundJoin)
	onPath.Cap(ui.RoundCap).Join(ui.RoundJoin)
	hasQuiet, hasOnPath := false, false

	centre := r.X + column + lineageThumb/2
	edge := r.X + column - lineageClear

	for _, link := range links {
		dst := &quiet
		if link.OnPath {
			dst = &onPath
			hasOnPath = true
		} else {
			hasQuiet = true
		}
		if link.Lane < 0 {
			y0 := r.Y + float32(link.From)*lineageRowH + lineageTop + lineageThumb + lineageClear
			y1 := r.Y + float32(link.To)*lineageRowH + lineageTop - lineageClear
			dst.MoveTo(centre, y0).LineTo(centre, y1)
			continue
		}
		x := r.X + column - lineageFirst - float32(link.Lane)*lineageLane
		top := r.Y + float32(link.From)*lineageRowH + lineageRowH/2
		bot := r.Y + float32(link.To)*lineageRowH + lineageRowH/2
		dst.MoveTo(edge, top).
			LineTo(x+lineageRadius, top).
			QuadTo(x, top, x, top+lineageRadius).
			LineTo(x, bot-lineageRadius).
			QuadTo(x, bot, x+lineageRadius, bot).
			LineTo(edge, bot)
	}

	if hasQuiet {
		painter.StrokePath(&quiet, 1.5, pal.Ink.Alpha(0.24))
	}
	if hasOnPath {
		painter.StrokePath(&onPath, 1.5, pal.Accent.Alpha(0.80))
	}
}
