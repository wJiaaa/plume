// heatmap_view.go 自绘 53 周按天活动热力图（带月份刻度、悬停单日明细提示与热度层级图例显隐切换）。
package usage

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/usage"
	"plume/internal/ui/tokens/theme"
)

func heatmapLevelColors(pal theme.Palette) [5]ui.Color {
	empty := pal.Ink.Alpha(theme.Lerp(0.06, 0.09, pal.DarkMix))
	base := pal.Accent
	return [5]ui.Color{
		empty,
		base.Alpha(theme.Lerp(0.24, 0.28, pal.DarkMix)),
		base.Alpha(theme.Lerp(0.46, 0.50, pal.DarkMix)),
		base.Alpha(theme.Lerp(0.72, 0.76, pal.DarkMix)),
		base,
	}
}

func (p *Plugin) buildHeatmapCard(c *ui.Context, pal theme.Palette, m locales.Messages) {
	hm := p.report.Heatmap
	lvlCols := heatmapLevelColors(pal)

	ui.Column(c.Key("usage-heatmap-card")).FillWidth().Padding(theme.Space16).Gap(theme.Space10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		ui.Row(c.Key("usage-heatmap-hdr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, m.UsageHeatmapTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
				ui.Text(c, m.UsageHeatmapNote()).FontSize(theme.FontMicro).TextColor(pal.InkFaint)
			})
			// 悬停单日明细读数条
			if p.hoveredHeatIdx >= 0 && p.hoveredHeatIdx < len(hm.Cells) {
				cell := hm.Cells[p.hoveredHeatIdx]
				if !cell.InFuture {
					ui.Text(c, fmt.Sprintf("%s · %s tok · %s · %d req",
						cell.Date, formatCompactInt(cell.Tokens), formatCost(cell.Cost, false), cell.Requests,
					)).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink).NoWrap()
				}
			}
		})

		// 53×7 自绘网格画布
		canvas := ui.Box(c.Key("usage-heatmap-canvas")).FillWidth().Height(112).Cursor(ui.CursorPointer)
		if px, py, over := canvas.PointerPosition(); over {
			if b := canvas.Bounds(); b.W > 0 && b.H > 0 {
				p.hoveredHeatIdx = hitTestHeatmapCell(px, py, b, hm.Weeks)
			}
		} else {
			p.hoveredHeatIdx = -1
		}

		hoveredIdx := p.hoveredHeatIdx
		hiddenLevels := map[int]bool{}
		for lvl, h := range p.hiddenHeatLvl {
			hiddenLevels[lvl] = h
		}
		monthInk := pal.InkFaint
		hoverRing := pal.Ink

		canvas.Draw(func(pt *ui.Painter, r ui.Rect) {
			if hm.Weeks <= 0 || len(hm.Cells) == 0 || r.W <= 0 || r.H <= 0 {
				return
			}
			const topMonthH = float32(16)
			const gap = float32(2)
			gridH := max(float32(14), r.H-topMonthH)
			cellW := max(float32(3), (r.W-float32(hm.Weeks-1)*gap)/float32(hm.Weeks))
			cellH := max(float32(3), (gridH-6*gap)/7)
			cellSize := min(cellW, cellH)
			stepX := (r.W - cellSize) / max(float32(1), float32(hm.Weeks-1))
			if cellW <= cellH {
				stepX = cellW + gap
			}
			stepY := cellSize + gap

			for _, ml := range hm.MonthLabels {
				mx := r.X + float32(ml.Week)*stepX
				pt.Text(mx, r.Y+11, fmt.Sprintf("%dM", ml.Month), theme.FontMicro, monthInk)
			}

			for idx, cell := range hm.Cells {
				if cell.InFuture {
					continue
				}
				cx := r.X + float32(cell.Week)*stepX
				cy := r.Y + topMonthH + float32(cell.Weekday)*stepY
				cr := ui.Rect{X: cx, Y: cy, W: cellSize, H: cellSize}
				col := lvlCols[0]
				if cell.Level >= 0 && cell.Level < len(lvlCols) && !hiddenLevels[cell.Level] {
					col = lvlCols[cell.Level]
				}
				pt.Fill(cr, col, 2)
				if idx == hoveredIdx {
					pt.Stroke(cr, hoverRing, 2, 1.2)
				}
			}
		})

		// 热度层级图例（支持点击切换显隐高亮）
		ui.Row(c.Key("usage-heatmap-legend")).FillWidth().Justify(ui.End).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			for lvl := 0; lvl < len(lvlCols); lvl++ {
				level := lvl
				hidden := p.hiddenHeatLvl[level]
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("usage-heat-lvl-%d", level))).
					Height(theme.HeightXS).Padding(0, theme.Space6).Gap(theme.Space4).Radius(pal.RSM).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(fmt.Sprintf("L%d", level))
				if hidden {
					btn.Opacity(0.35)
				}
				pal.Hover(btn)
				btn.Children(func() {
					ui.Box(c).Size(10, 10).Radius(2).Background(lvlCols[level])
					ui.Text(c, fmt.Sprintf("L%d", level)).FontSize(theme.FontMicro).TextColor(pal.InkFaint)
				})
				if btn.Clicked() {
					p.hiddenHeatLvl[level] = !p.hiddenHeatLvl[level]
					c.Invalidate()
				}
			}
		})
	})
}

func hitTestHeatmapCell(px, py float32, b ui.Rect, weeks int) int {
	const topMonthH = float32(16)
	const gap = float32(2)
	if py < topMonthH || weeks <= 0 || b.W <= 0 || b.H <= topMonthH {
		return -1
	}
	gridH := max(float32(14), b.H-topMonthH)
	cellW := max(float32(3), (b.W-float32(weeks-1)*gap)/float32(weeks))
	cellH := max(float32(3), (gridH-6*gap)/7)
	cellSize := min(cellW, cellH)
	stepX := (b.W - cellSize) / max(float32(1), float32(weeks-1))
	if cellW <= cellH {
		stepX = cellW + gap
	}
	stepY := cellSize + gap

	w := int(px / max(float32(1), stepX))
	wd := int((py - topMonthH) / max(float32(1), stepY))
	if w < 0 || w >= weeks || wd < 0 || wd >= 7 {
		return -1
	}
	idx := w*7 + wd
	if idx < 0 || idx >= domain.HeatmapWeeks*7 {
		return -1
	}
	return idx
}
