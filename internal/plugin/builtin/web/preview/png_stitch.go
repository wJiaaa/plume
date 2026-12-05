// png_stitch.go 实现「复制整页」的分段滚屏 PNG 无缝拼接纯 Go 引擎：
// 强制检查高度 ≤ 32767px、宽度 ≤ 16384px、总像素面积 ≤ 64M、切片数 ≤ 64 防 OOM，
// 并自动处理最后一段滚动触底时的纵向重叠裁剪。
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
// 强制约束：height <= 32767、width <= 16384、总像素面积 <= 64_000_000、切片数 <= 64。
func StitchFullPagePNG(totalWidth, totalHeight int, slices []ScrollSlice) ([]byte, error) {
	if totalHeight > MaxSnapshotHeightPx {
		return nil, fmt.Errorf("%w: totalHeight=%d px (max %d px)", ErrSnapshotTooTall, totalHeight, MaxSnapshotHeightPx)
	}
	if totalWidth <= 0 || totalHeight <= 0 || len(slices) == 0 {
		return nil, fmt.Errorf("preview: empty snapshot dimensions (%dx%d, slices=%d)", totalWidth, totalHeight, len(slices))
	}
	if len(slices) > MaxSnapshotSlices {
		return nil, fmt.Errorf("%w: slices=%d (max %d)", ErrSnapshotTooLarge, len(slices), MaxSnapshotSlices)
	}
	if totalWidth > MaxSnapshotWidthPx {
		return nil, fmt.Errorf("%w: totalWidth=%d px (max %d px)", ErrSnapshotTooLarge, totalWidth, MaxSnapshotWidthPx)
	}
	if int64(totalWidth)*int64(totalHeight) > MaxSnapshotPixels {
		return nil, fmt.Errorf("%w: logical area %dx%d exceeds %d pixels", ErrSnapshotTooLarge, totalWidth, totalHeight, MaxSnapshotPixels)
	}

	firstImg, err := decodeBoundedPNG(slices[0].PNG, 0)
	if err != nil {
		return nil, err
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
	if canvasW > MaxSnapshotWidthPx {
		return nil, fmt.Errorf("%w: pixel width=%d px (max %d px)", ErrSnapshotTooLarge, canvasW, MaxSnapshotWidthPx)
	}
	if int64(canvasW)*int64(canvasH) > MaxSnapshotPixels {
		return nil, fmt.Errorf("%w: pixel area %dx%d exceeds %d pixels", ErrSnapshotTooLarge, canvasW, canvasH, MaxSnapshotPixels)
	}

	canvas := image.NewNRGBA(image.Rect(0, 0, canvasW, canvasH))
	for i, sl := range slices {
		var img image.Image
		if i == 0 {
			img = firstImg
		} else {
			dec, dErr := decodeBoundedPNG(sl.PNG, i)
			if dErr != nil {
				return nil, dErr
			}
			img = dec
		}
		sb := img.Bounds()
		dstY := int(float64(sl.OffsetY)*scale + 0.5)
		if dstY < 0 {
			dstY = 0
		}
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

func decodeBoundedPNG(raw []byte, idx int) (image.Image, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("preview: decode slice %d config: %w", idx, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("preview: slice %d has empty dimensions", idx)
	}
	if cfg.Width > MaxSnapshotWidthPx || cfg.Height > MaxSnapshotHeightPx || int64(cfg.Width)*int64(cfg.Height) > MaxSnapshotPixels {
		return nil, fmt.Errorf("%w: slice %d (%dx%d) exceeds safe bounds", ErrSnapshotTooLarge, idx, cfg.Width, cfg.Height)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("preview: decode slice %d: %w", idx, err)
	}
	return img, nil
}
