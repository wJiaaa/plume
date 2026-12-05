// png_stitch.go 实现「复制整页」的分段滚屏 PNG 无缝拼接纯 Go 引擎，
// 强制检查总高度 > 32767 px 报错，并自动处理最后一段滚动触底时的纵向重叠裁剪。
package preview

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
)

// ScrollSlice 表示单次分段滚屏截取到的 PNG 位图及其在整页中的纵向逻辑像素起点 Y。
type ScrollSlice struct {
	OffsetY int
	PNG     []byte
}

// StitchFullPagePNG 将按纵轴滚动截取的多段 PNG 拼合成一张整页 PNG。
// 若总高度 > MaxSnapshotHeightPx（32767 px）或输入为空则返回错误。
func StitchFullPagePNG(totalWidth, totalHeight int, slices []ScrollSlice) ([]byte, error) {
	if totalHeight > MaxSnapshotHeightPx {
		return nil, fmt.Errorf("%w: totalHeight=%d px (max %d px)", ErrSnapshotTooTall, totalHeight, MaxSnapshotHeightPx)
	}
	if totalWidth <= 0 || totalHeight <= 0 || len(slices) == 0 {
		return nil, fmt.Errorf("preview: empty snapshot dimensions (%dx%d, slices=%d)", totalWidth, totalHeight, len(slices))
	}

	// 按首张截图的实际像素尺寸计算 DPR 缩放比例，确保高分屏与 1x 截图均严格受 32767 px 硬上限约束。
	firstImg, err := png.Decode(bytes.NewReader(slices[0].PNG))
	if err != nil {
		return nil, fmt.Errorf("preview: decode slice 0: %w", err)
	}
	firstBounds := firstImg.Bounds()
	scale := 1.0
	if firstBounds.Dx() > totalWidth && totalWidth > 0 {
		scale = float64(firstBounds.Dx()) / float64(totalWidth)
	}
	canvasW := int(float64(totalWidth)*scale + 0.5)
	canvasH := int(float64(totalHeight)*scale + 0.5)
	if canvasW <= 0 {
		canvasW = firstBounds.Dx()
	}
	if canvasH <= 0 {
		canvasH = firstBounds.Dy()
	}
	if canvasH > MaxSnapshotHeightPx {
		return nil, fmt.Errorf("%w: pixel height=%d px (max %d px)", ErrSnapshotTooTall, canvasH, MaxSnapshotHeightPx)
	}

	canvas := image.NewNRGBA(image.Rect(0, 0, canvasW, canvasH))
	for i, sl := range slices {
		var img image.Image
		if i == 0 {
			img = firstImg
		} else {
			dec, dErr := png.Decode(bytes.NewReader(sl.PNG))
			if dErr != nil {
				return nil, fmt.Errorf("preview: decode slice %d: %w", i, dErr)
			}
			img = dec
		}
		sb := img.Bounds()
		dstY := int(float64(sl.OffsetY)*scale + 0.5)
		if dstY < 0 {
			dstY = 0
		}
		// 若最后一段高度超出画布底部，将源图底部对齐画布底部以避免重复或越界。
		srcStartY := sb.Min.Y
		copyH := sb.Dy()
		if dstY+copyH > canvasH {
			overflow := (dstY + copyH) - canvasH
			if overflow < copyH {
				srcStartY += overflow
				copyH -= overflow
			} else {
				continue
			}
		}
		copyW := min(sb.Dx(), canvasW)
		dstRect := image.Rect(0, dstY, copyW, dstY+copyH)
		draw.Draw(canvas, dstRect, img, image.Pt(sb.Min.X, srcStartY), draw.Src)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		return nil, fmt.Errorf("preview: encode stitched png: %w", err)
	}
	return buf.Bytes(), nil
}
