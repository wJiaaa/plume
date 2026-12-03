// stream_trace.go 实现流式到达记录裁剪与心电图脉冲条绘制。
package anim

import (
	"time"

	"github.com/egoist/mygo/ui"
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

type streamTraceScratch struct {
	snapshot []TextArrival
}

// DrawStreamTrace 画回复流式到达时的心电图脉冲条（在 Draw 内按 painter.Now() 推进，只重绘不重排）。
func DrawStreamTrace(c *ui.Context, arrivals []TextArrival, accent ui.Color, reduced bool) {
	box := ui.Box(c).Size(streamTraceWidth, streamTraceHeight).Shrink(0).Clip()
	st := ui.Local(box, "stream-trace-buf", func() streamTraceScratch { return streamTraceScratch{} })
	st.snapshot = append(st.snapshot[:0], arrivals...)
	snapshot := st.snapshot
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		if !reduced {
			painter.AnimationFrameRate(DecorativeFrameRate)
		}
		if len(snapshot) == 0 {
			return
		}
		nowMs := painter.Now().UnixMilli()
		spanMs := streamTraceSpan.Milliseconds()
		binMs := streamTraceBin.Milliseconds()
		maxBin := nowMs / binMs
		// 窗口最多跨越 spanMs/binMs + 2 格（默认 40+2=42 <= 64），用固定栈数组彻底消除每帧 map 堆分配。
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
