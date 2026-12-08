// market_grid_window.go 为插件市场大卡片网格提供 MyGo 1.0 响应式视口裁剪的窗口化渲染：
// 当网格超过 6 行时仅通过 ui.For 挂载可见行与上下过扫缓冲行，借助固定行高与顶部/底部占位盒保持总滚动高度稳定，
// 免疫拖拽滚动条大幅跳转与筛选收缩触发的 clamp 白屏，零 Untracked/OwnedWrites。
package market

import (
	"fmt"
	"math"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	defaultMarketGridRowH = float32(124)
	marketWindowOverscan  = float32(260)
)

// CardGridWindowSpec 描述大卡片网格在 1.0 Retained Mode 下的响应式窗口化参数。
type CardGridWindowSpec struct {
	Key            string
	Cols           int
	ColsFunc       func() int
	Count          int
	CountFunc      func() int
	ScrollState    *ui.ScrollState
	ViewHeight     float32
	ViewHeightFunc func() float32
	ContentTopFunc func() (float32, bool)
	RowHeight      float32 // 0 时默认 defaultMarketGridRowH (124)
	Render         func(idx int)
}

type gridWindowLayout struct {
	cols     int
	count    int
	firstRow int
	lastRow  int
	topH     float32
	botH     float32
}

type gridRowSlot struct {
	cols   int
	count  int
	rowIdx int
}

// BuildCardGridWindowed 在大网格（> 6 行）下按外层滚动视口响应式裁剪，仅挂载可见行与上下过扫缓冲行；
// 小网格（<= 6 行）或未传入滚动状态时同样安全渲染全部行，确保拖拽滚动条与筛选收缩全程零白屏。
func BuildCardGridWindowed(spec CardGridWindowSpec) {
	if spec.Render == nil {
		return
	}
	readCols := func() int {
		cols := spec.Cols
		if spec.ColsFunc != nil {
			cols = spec.ColsFunc()
		}
		if cols < 1 {
			return 1
		}
		return cols
	}
	readCount := func() int {
		if spec.CountFunc != nil {
			return max(0, spec.CountFunc())
		}
		return max(0, spec.Count)
	}
	readViewH := func() float32 {
		if spec.ViewHeightFunc != nil {
			return spec.ViewHeightFunc()
		}
		return spec.ViewHeight
	}
	rowH := spec.RowHeight
	if rowH < 60 {
		rowH = defaultMarketGridRowH
	}
	gap := float32(theme.Space12)
	rowStep := rowH + gap

	grid := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.Gap(gap))
	gridOffsetSig := ui.NewSignal(float32(0))
	gridSize := grid.Size()
	if spec.ContentTopFunc != nil {
		type offsetKey struct {
			sz    ui.Size
			top   float32
			ready bool
		}
		ui.Watch(func() offsetKey {
			top, ready := spec.ContentTopFunc()
			return offsetKey{sz: gridSize.Get(), top: top, ready: ready}
		}, func(cur, _ offsetKey) {
			if cur.sz.Height <= 0 || !cur.ready {
				return
			}
			if off := grid.LayoutBounds().Y - cur.top; off >= 0 {
				gridOffsetSig.Set(off)
			}
		})
	}

	winMemo := ui.NewMemo(func() gridWindowLayout {
		cols := readCols()
		count := readCount()
		if count <= 0 {
			return gridWindowLayout{cols: cols, count: 0, firstRow: 0, lastRow: -1}
		}
		totalRows := (count + cols - 1) / cols
		viewH := readViewH()
		if spec.ScrollState == nil || totalRows <= 6 || viewH <= 0 {
			return gridWindowLayout{cols: cols, count: count, firstRow: 0, lastRow: totalRows - 1}
		}

		totalH := float32(totalRows)*rowStep - gap
		scrollY := spec.ScrollState.Y()
		relTop := scrollY - gridOffsetSig.Get()
		// 筛选瞬间收缩导致外层 ScrollState 尚未完成 clamp 时，先按可视底缘钳位防止当帧露白。
		if maxRel := max(float32(0), totalH-viewH); relTop > maxRel {
			relTop = maxRel
		}
		if relTop < 0 {
			relTop = 0
		}

		visMin := relTop - marketWindowOverscan
		visMax := relTop + viewH + marketWindowOverscan
		firstRow := int(math.Floor(float64(visMin / rowStep)))
		if firstRow < 0 {
			firstRow = 0
		}
		lastRow := int(math.Ceil(float64(visMax / rowStep)))
		if lastRow >= totalRows {
			lastRow = totalRows - 1
		}
		if firstRow > lastRow {
			firstRow = max(0, totalRows-8)
			lastRow = totalRows - 1
		}

		topH := float32(0)
		if firstRow > 0 {
			topH = max(float32(0), float32(firstRow)*rowStep-gap)
		}
		botH := float32(0)
		if lastRow < totalRows-1 {
			botH = max(float32(0), float32(totalRows-1-lastRow)*rowStep-gap)
		}
		return gridWindowLayout{
			cols:     cols,
			count:    count,
			firstRow: firstRow,
			lastRow:  lastRow,
			topH:     topH,
			botH:     botH,
		}
	})

	visibleRows := ui.NewMemoFunc(func() []gridRowSlot {
		w := winMemo.Get()
		if w.count <= 0 || w.lastRow < w.firstRow {
			return nil
		}
		out := make([]gridRowSlot, 0, w.lastRow-w.firstRow+1)
		for r := w.firstRow; r <= w.lastRow; r++ {
			out = append(out, gridRowSlot{cols: w.cols, count: w.count, rowIdx: r})
		}
		return out
	}, slices.Equal)

	grid.Children(func() {
		ui.Show(func() bool { return winMemo.Get().topH > 0 }, func() {
			ui.Box().Key(spec.Key+"-win-top").Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Height(func() s.Length { return s.Px(winMemo.Get().topH) }),
			)
		})
		ui.For(visibleRows, func(slot gridRowSlot) string {
			endIdx := min(slot.count, (slot.rowIdx+1)*slot.cols)
			return fmt.Sprintf("%d:%d:%d", slot.cols, slot.rowIdx, endIdx)
		}, func(slot gridRowSlot) {
			buildCardGridRow(spec.Key, slot.cols, slot.count, slot.rowIdx, spec.Render)
		})
		ui.Show(func() bool { return winMemo.Get().botH > 0 }, func() {
			ui.Box().Key(spec.Key+"-win-bot").Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Height(func() s.Length { return s.Px(winMemo.Get().botH) }),
			)
		})
	})
}

func buildCardGridRow(key string, cols, count, rowIdx int, render func(idx int)) ui.Element {
	start := rowIdx * cols
	row := ui.Row().Key(fmt.Sprintf("%s-r%d", key, rowIdx)).Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Stretch))
	row.Children(func() {
		for col := 0; col < cols; col++ {
			idx := start + col
			if idx < count {
				ui.Box().Key(fmt.Sprintf("%s-c%d", key, idx)).Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					render(idx)
				})
			} else {
				ui.Box().Key(fmt.Sprintf("%s-pad-%d-%d", key, rowIdx, col)).Style(s.Grow(1), s.MinWidth(0))
			}
		}
	})
	return row
}
