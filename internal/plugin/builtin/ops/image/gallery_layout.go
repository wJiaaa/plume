// gallery_layout.go 实现画廊等高自适应行排版（Justify）、宽高比归一化（AspectOf）与按本地日分组（GroupByLocalDay）。
package image

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	minTileAspect = 0.25
	maxTileAspect = 4.0
)

// PlacedTile 描述自适应排版行内单张图片的位置索引与最终宽高。
type PlacedTile struct {
	Index  int
	Width  float32
	Height float32
}

// PlacedRow 描述一行等高且两端对齐的排版结果。
type PlacedRow struct {
	Tiles  []PlacedTile
	Height float32
}

// DaySection 按本地自然日零点聚合的一天画廊条目（新的一天在前）。
type DaySection struct {
	Day   time.Time
	Items []GalleryEntry
}

// AspectOf 根据像素尺寸或宽高比文本（如 "16:9"）计算裁剪到 [0.25, 4.0] 的宽高比；缺失时按方图 1.0 处理。
func AspectOf(width, height int, aspectRatio string) float32 {
	var ratio float64
	if width > 0 && height > 0 {
		ratio = float64(width) / float64(height)
	} else if parsed, ok := parseAspectRatioString(aspectRatio); ok {
		ratio = parsed
	} else {
		return 1.0
	}
	if ratio < minTileAspect {
		return minTileAspect
	}
	if ratio > maxTileAspect {
		return maxTileAspect
	}
	return float32(ratio)
}

func parseAspectRatioString(raw string) (float64, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return 0, false
	}
	w, errW := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	h, errH := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if errW != nil || errH != nil || w <= 0 || h <= 0 || math.IsNaN(w) || math.IsNaN(h) || math.IsInf(w, 0) || math.IsInf(h, 0) {
		return 0, false
	}
	return w / h, true
}

// Justify 将一组宽高比排成接近 target 行高的等高行：非末行恰好撑满列宽，末行停在不超过 target 的高度靠左排布。
func Justify(aspects []float32, width, target, gap float32) []PlacedRow {
	if width <= 0 || target <= 0 || len(aspects) == 0 {
		return nil
	}
	safeAspect := func(i int) float64 {
		a := float64(aspects[i])
		if a <= 0 || math.IsNaN(a) || math.IsInf(a, 0) {
			return 1.0
		}
		return a
	}
	fit := func(from, to int) float64 {
		var sum float64
		for i := from; i < to; i++ {
			sum += safeAspect(i)
		}
		return (float64(width) - float64(gap)*float64(to-from-1)) / sum
	}
	rows := make([]PlacedRow, 0)
	closeRow := func(from, to int, height float64) {
		tiles := make([]PlacedTile, 0, to-from)
		h32 := float32(height)
		for i := from; i < to; i++ {
			tiles = append(tiles, PlacedTile{
				Index:  i,
				Width:  float32(safeAspect(i) * height),
				Height: h32,
			})
		}
		rows = append(rows, PlacedRow{Tiles: tiles, Height: h32})
	}

	target64 := float64(target)
	start := 0
	for start < len(aspects) {
		end := start + 1
		for end < len(aspects) && fit(start, end+1) >= target64 {
			end++
		}
		if end == len(aspects) {
			// 剩余项按目标高度可放下甚至更高：作为末行停在目标高度，避免被异常拉高。
			h := math.Min(target64, fit(start, end))
			closeRow(start, end, h)
			break
		}
		without := fit(start, end)
		withNext := fit(start, end+1)
		if math.Abs(withNext-target64) < math.Abs(without-target64) {
			end++
		}
		closeRow(start, end, fit(start, end))
		start = end
	}
	return rows
}

type localDayKey struct {
	year  int
	month time.Month
	day   int
}

// GroupByLocalDay 按本地日期零点归组画廊条目，新的一天在前，同一天内保持传入顺序。
func GroupByLocalDay(entries []GalleryEntry) []DaySection {
	if len(entries) == 0 {
		return nil
	}
	sections := make([]DaySection, 0)
	index := make(map[localDayKey]int)
	for _, entry := range entries {
		local := entry.Record.CreatedAt.In(time.Local)
		key := localDayKey{year: local.Year(), month: local.Month(), day: local.Day()}
		pos, exists := index[key]
		if !exists {
			dayStart := time.Date(key.year, key.month, key.day, 0, 0, 0, 0, time.Local)
			pos = len(sections)
			index[key] = pos
			sections = append(sections, DaySection{Day: dayStart})
		}
		sections[pos].Items = append(sections[pos].Items, entry)
	}
	sort.SliceStable(sections, func(i, j int) bool {
		return sections[i].Day.After(sections[j].Day)
	})
	return sections
}
