// gallery_grid.go 实现画廊相册按本地日分组与等高自适应排版（Justify）网格：
// 对齐旧版 Electron GalleryGrid.tsx：本地化日标题（今天/昨天/同年/跨年）、无框圆角图块、
// 悬停 1.03 柔缓缩放、左上多步谱系角标及底部双行渐变悬浮说明条。
package image

import (
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	galleryTileThumb         = 800
	galleryGridGap   float32 = 8
	galleryTargetW   float32 = 220
	galleryTargetN   float32 = 150
)

var zhWeekdays = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

func formatGalleryDayHeading(c *ui.Context, m locales.Messages, day, now time.Time) string {
	nowLocal := now.In(time.Local)
	today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, time.Local)
	// 按日历退一天，不减 24 小时，兼容夏令时切换日。
	yesterday := today.AddDate(0, 0, -1)

	dayLocal := day.In(time.Local)
	dayStart := time.Date(dayLocal.Year(), dayLocal.Month(), dayLocal.Day(), 0, 0, 0, 0, time.Local)

	if dayStart.Equal(today) {
		return m.GalleryToday()
	}
	if dayStart.Equal(yesterday) {
		return m.GalleryYesterday()
	}
	sameYear := dayStart.Year() == today.Year()
	if isGalleryZhLocale(c) {
		if sameYear {
			return fmt.Sprintf("%d月%d日 %s", int(dayStart.Month()), dayStart.Day(), zhWeekdays[dayStart.Weekday()])
		}
		return fmt.Sprintf("%d年%d月%d日", dayStart.Year(), int(dayStart.Month()), dayStart.Day())
	}
	if sameYear {
		return dayStart.Format("Mon, Jan 2")
	}
	return dayStart.Format("Jan 2, 2006")
}

func (p *Plugin) buildGalleryGrid(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	entries []domain.GalleryEntry,
	idx domain.GalleryIndex,
	narrow bool,
	gridW float32,
	reduced bool,
) {
	sections := domain.GroupByLocalDay(entries)
	targetH := galleryTargetW
	if narrow {
		targetH = galleryTargetN
	}
	now := c.Now()
	p.detailMotion.beginTileFrame()

	ui.Column(c.Key("gallery-grid")).FillWidth().Children(func() {
		for _, sec := range sections {
			dayKey := sec.Day.Format("2006-01-02")
			aspects := make([]float32, len(sec.Items))
			for i, item := range sec.Items {
				aspects[i] = domain.AspectOf(item.Record.Width, item.Record.Height, item.Record.AspectRatio)
			}
			rows := domain.Justify(aspects, gridW, targetH, galleryGridGap)

			ui.Column(c.Key("gallery-day-"+dayKey)).FillWidth().Padding(20, 0, 0, 0).Children(func() {
				ui.Row(c.Key("gallery-day-head-"+dayKey)).AlignItems(ui.Baseline).Gap(8).
					Margin(0, 0, 10, 0).Children(func() {
					ui.Text(c, formatGalleryDayHeading(c, m, sec.Day, now)).
						FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
					ui.Text(c, strconv.Itoa(len(sec.Items))).
						FontSize(theme.FontCaption).TextColor(pal.InkFaint).FontFeatures("tnum")
				})

				ui.Column(c.Key("gallery-rows-" + dayKey)).FillWidth().Gap(galleryGridGap).Children(func() {
					for rIdx, row := range rows {
						ui.Row(c.Key(fmt.Sprintf("gallery-row-%s-%d", dayKey, rIdx))).FillWidth().
							Gap(galleryGridGap).Children(func() {
							for _, placed := range row.Tiles {
								if placed.Index < 0 || placed.Index >= len(sec.Items) {
									continue
								}
								entry := sec.Items[placed.Index]
								p.buildGalleryTile(c, pal, m, entry, placed.Width, placed.Height, idx.FamilySizes[entry.Record.MediaPath], reduced)
							}
						})
					}
				})
			})
		}
	})
}

func (p *Plugin) buildGalleryTile(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	tileW, tileH float32,
	familySize int,
	reduced bool,
) {
	media := entry.Record.MediaPath
	words := entryAskWords(entry.Record)
	sessTitle := p.liveSessionTitle(entry.Record)
	whiteText := ui.RGBA(255, 255, 255, 0.96)

	tileBg := pal.Card
	hideForFlight := p.detailMotion.hidesTile(media)
	if hideForFlight {
		tileBg = ui.Transparent
	}
	tile := ui.ButtonBase(c.Key("gtile-" + media)).Width(tileW).Height(tileH).Shrink(0).
		Radius(pal.RBtn).Background(tileBg).Clip().Cursor(ui.CursorPointer).Label(words)
	tileRect := tile.Bounds()
	p.detailMotion.recordTileBounds(media, tileRect)
	hovered := !hideForFlight && (tile.Hovered() || tile.FocusWithin())

	tile.Children(func() {
		if hideForFlight {
			return
		}
		imgWrap := ui.Box(c.Key("gtile-img-" + media)).Absolute().Fill().IgnoreInput(true)
		scale := float32(1.0)
		if hovered {
			scale = 1.03
		}
		theme.AnimatePoseOrInstant(imgWrap, ui.Pose{Scale: scale}, ui.Animation{
			Duration: 260 * time.Millisecond,
			Ease:     theme.EasePlumeOut,
		}, reduced)
		imgWrap.Children(func() {
			if bmp, _ := p.thumbBitmapState(media, galleryTileThumb); bmp != nil {
				ui.Image(c, bmp).Absolute().Fill().Fit(ui.Cover)
			}
		})

		if familySize > 1 {
			tip := m.GalleryChainTip(familySize)
			ui.Row(c.Key("gtile-chip-"+media)).Absolute().Top(8).Left(8).Height(20).
				Padding(0, 7).Radius(pal.RCard).Background(ui.RGBA(0, 0, 0, 0.42)).
				AlignItems(ui.Center).Gap(3).Label(tip).Tooltip(tip).Children(func() {
				ui.Icon(c, icons.Layers).Size(11, 11).TextColor(whiteText)
				ui.Text(c, strconv.Itoa(familySize)).FontSize(theme.FontCaption).
					FontWeight(theme.WeightSemibold).FontFeatures("tnum").TextColor(whiteText).SingleLine()
			})
		}

		targetAlpha := float32(0)
		if hovered {
			targetAlpha = 1
		}
		capAlpha := theme.AnimateToOrJump(tile, "cap", targetAlpha, ui.Animation{
			Duration: 140 * time.Millisecond,
			Ease:     theme.EasePlumeOut,
		}, reduced)
		if capAlpha > 0.01 {
			capBox := ui.Column(c.Key("gtile-cap-"+media)).Absolute().Left(0).Right(0).Bottom(0).
				Padding(28, 10, 9, 10).IgnoreInput(true).
				Translate(0, (1-capAlpha)*4).Opacity(capAlpha)
			gradAlpha := 0.62 * capAlpha
			capBox.Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, ui.LinearGradient{
					Angle: 180,
					From:  ui.Transparent,
					To:    ui.RGBA(0, 0, 0, gradAlpha),
				}, 0)
			})
			capBox.Children(func() {
				if words != "" {
					ui.Text(c, words).FontSize(theme.FontSmall).TextColor(whiteText).MaxLines(2)
				}
				if sessTitle != "" {
					ui.Text(c, sessTitle).Margin(2, 0, 0, 0).FontSize(theme.FontCaption).
						TextColor(ui.RGBA(255, 255, 255, 0.70)).SingleLine()
				}
			})
		}
	})

	tile.OnClick(func() {
		p.openGalleryMediaFrom(media, tileRect, pal.RBtn, c.Now(), reduced)
	})
}
