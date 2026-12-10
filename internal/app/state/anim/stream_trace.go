// stream_trace.go 实现流式到达记录裁剪与心电图脉冲条绘制。
package anim

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	streamTraceWidth     = 36
	streamTraceHeight    = 14
	streamTracePxPerSec  = 9.0
	streamTraceSpan      = 4 * time.Second
	streamTraceBin       = 200 * time.Millisecond
	streamTraceFullChars = 60.0
)

// TextArrival 记录单次流式字符增量到达时间与字符数。
type TextArrival struct {
	at    time.Time
	chars int
}

// ArrivalsValue 接受静态流式到达切片，或函数、信号与 Memo，供 DrawStreamTrace 响应式重绘。
type ArrivalsValue interface {
	[]TextArrival | func() []TextArrival | *ui.Signal[[]TextArrival] | *ui.Memo[[]TextArrival]
}

func arrivalsValueReader[A ArrivalsValue](v A) (read func() []TextArrival, staticVal []TextArrival, isStatic bool) {
	switch x := any(v).(type) {
	case []TextArrival:
		return func() []TextArrival { return x }, x, true
	case func() []TextArrival:
		if x == nil {
			return func() []TextArrival { return nil }, nil, true
		}
		return x, nil, false
	case *ui.Signal[[]TextArrival]:
		return x.Get, nil, false
	case *ui.Memo[[]TextArrival]:
		return x.Get, nil, false
	default:
		return func() []TextArrival { return nil }, nil, true
	}
}

// AppendTextArrival 裁剪过期时间窗并追加本次字符到达记录。
func AppendTextArrival(arrivals []TextArrival, now time.Time, chars int) []TextArrival {
	cutoff := now.Add(-(streamTraceSpan + streamTraceBin))
	kept := arrivals[:0]
	for _, a := range arrivals {
		if !a.at.Before(cutoff) {
			kept = append(kept, a)
		}
	}
	return append(kept, TextArrival{at: now, chars: chars})
}

// DrawStreamTrace 画回复流式到达时的心电图脉冲条（在 Draw 内按 painter.Now() 推进，只重绘不重排）。
func DrawStreamTrace[A ArrivalsValue](arrivals A, accent s.Color, reduced bool) {
	readArrivals, staticArrivals, isStatic := arrivalsValueReader(arrivals)
	box := ui.Box().Style(s.Width(streamTraceWidth), s.Height(streamTraceHeight), s.NoShrink(true), s.Overflow(s.Clip))
	theme.RepaintOnTheme(box)

	var snapshot []TextArrival
	if isStatic {
		snapshot = append(snapshot, staticArrivals...)
	} else {
		snapshot = append(snapshot, ui.Untrack(readArrivals)...)
		ui.Effect(func() {
			next := readArrivals()
			snapshot = append(snapshot[:0], next...)
			box.Repaint()
		})
	}

	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		if !reduced && !theme.Peek().Reduced {
			painter.AnimationFrameRate(DecorativeFrameRate)
		}
		if len(snapshot) == 0 {
			return
		}
		nowMs := painter.Now().UnixMilli()
		spanMs := streamTraceSpan.Milliseconds()
		binMs := streamTraceBin.Milliseconds()
		maxBin := nowMs / binMs
		// 窗口最多跨越 spanMs/binMs + 2 格（默认 20+2=22 <= 64），固定栈数组零堆分配。
		const maxBuckets = 64
		var counts [maxBuckets]int
		for _, a := range snapshot {
			atMs := a.at.UnixMilli()
			if nowMs-atMs > spanMs+binMs {
				continue
			}
			idx := int(maxBin - atMs/binMs)
			if idx >= 0 && idx < maxBuckets {
				counts[idx] += a.chars
			}
		}
		for idx, count := range counts {
			if count <= 0 {
				continue
			}
			bin := maxBin - int64(idx)
			endMs := min(nowMs, (bin+1)*binMs)
			ageMs := max(int64(0), nowMs-endMs)
			if ageMs >= spanMs {
				continue
			}
			barH := float32(2) + min(float32(1), float32(count)/streamTraceFullChars)*9.5
			grow := min(float32(1), max(float32(0), float32(nowMs-bin*binMs))/250.0)
			alpha := max(float32(0), 1-float32(ageMs)/float32(spanMs)) * 0.95
			h := barH * grow
			x := r.X + r.W - (float32(ageMs)/1000.0)*streamTracePxPerSec - 1.5
			y := r.Y + r.H - 1.5 - h
			painter.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: h}, accent.Alpha(alpha), 0)
		}
	})
}
