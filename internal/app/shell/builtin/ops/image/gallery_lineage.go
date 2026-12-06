// gallery_lineage.go 实现画廊详情页衍生谱系单列拓扑树与左侧槽道矢量圆角折线：
// 对齐旧版 Electron Lineage.tsx：64px 行高 / 44px 缩略图 / 9px 槽距 / 5px 拐角半径，
// 使用 ui.Path + Painter.StrokePath 分层绘制旁支淡线与当前图祖先路径强调色线。
package image

import (
	"fmt"
	"strings"
	"time"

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
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	idx domain.GalleryIndex,
) {
	family := domain.FamilyOf(entry.Record.MediaPath, idx.Nodes)
	ui.Column(c.Key("gallery-lineage-sec")).FillWidth().Children(func() {
		ui.Row(c.Key("gallery-lineage-head")).AlignItems(ui.Baseline).Gap(8).Margin(0, 0, 8, 0).Children(func() {
			ui.Text(c, m.GalleryDetailLineage()).FontSize(theme.FontSmall).
				FontWeight(theme.WeightMedium).TextColor(pal.InkMuted)
			ui.Text(c, m.GalleryStepsCount(len(family))).FontSize(theme.FontCaption).
				TextColor(pal.InkFaint).FontFeatures("tnum")
		})
		p.buildGalleryLineage(c, pal, m, entry.Record.MediaPath, family, idx)
	})
}

func (p *Plugin) buildGalleryLineage(
	c *ui.Context,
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

	ui.Box(c.Key("gallery-lineage-list")).FillWidth().Height(float32(len(tree.Order)) * lineageRowH).Children(func() {
		ui.Column(c.Key("gallery-lineage-rows")).FillWidth().Children(func() {
			for _, node := range tree.Order {
				entry, ok := idx.ByMedia[node.ID]
				if !ok {
					continue
				}
				p.buildGalleryLineageRow(c, pal, m, node, entry, node.ID == currentMedia, column)
			}
		})

		if len(tree.Links) > 0 {
			links := append([]domain.TreeLink(nil), tree.Links...)
			ui.Box(c.Key("gallery-lineage-links")).Absolute().Fill().IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
				drawLineageLinks(painter, r, pal, column, links)
			})
		}
	})
}

func (p *Plugin) buildGalleryLineageRow(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	node domain.FamilyNode,
	entry domain.GalleryEntry,
	active bool,
	column float32,
) {
	words := lineageStepWords(m, entry)
	meta := lineageStepMeta(m, node, entry)

	ui.Box(c.Key("glin-row-"+node.ID)).FillWidth().Height(lineageRowH).
		Padding(0, 0, 0, column-lineageInset).Children(func() {
		btn := ui.ButtonBase(c.Key("glin-step-"+node.ID)).Fill().
			Padding(0, 12, 0, lineageInset).Radius(pal.RBtn).
			Cursor(ui.CursorPointer).Label(words).Tooltip(words)

		bg := ui.Transparent
		if active {
			bg = pal.CardHover
		} else if btn.Hovered() {
			bg = pal.CardHover.Alpha(0.60)
		}
		pal.Hover(btn.Background(bg))

		btn.Children(func() {
			ui.Row(c).Fill().AlignItems(ui.Center).Gap(12).Children(func() {
				thumb := ui.Box(c.Key("glin-thumb-"+node.ID)).Size(lineageThumb, lineageThumb).Shrink(0)
				if active {
					// 在 44×44 缩略图外侧隔 2px 画 1.5px 强调色外框，不偏移列几何坐标。
					thumb.DrawOver(func(painter *ui.Painter, r ui.Rect) {
						out := ui.Rect{X: r.X - 2.75, Y: r.Y - 2.75, W: r.W + 5.5, H: r.H + 5.5}
						painter.Stroke(out, pal.Accent, pal.RBtn+2.75, 1.5)
					})
				}
				thumb.Children(func() {
					ui.Box(c).Absolute().Fill().Radius(pal.RBtn).Background(pal.Card).Clip().Children(func() {
						if bmp, _ := p.thumbBitmapState(node.ID, lineageThumbPx); bmp != nil {
							ui.Image(c, bmp).Absolute().Fill().Fit(ui.Cover)
						} else {
							ui.Box(c).Absolute().Fill().Center().Children(func() {
								ui.Icon(c, icons.Images).Size(16, 16).TextColor(pal.InkFaint)
							})
						}
					})
				})

				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					wordCol := pal.Ink
					if entry.IsGiven() {
						wordCol = pal.InkMuted
					}
					ui.Text(c, words).FontSize(theme.FontControl).TextColor(wordCol).SingleLine()
					ui.Text(c, meta).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine()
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
