// preview_capture.go 实现交互网页预览的分段滚屏偏移计算、受限 PNG 拼接引擎与整页截图入口。
package preview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/desktop/bridge/web/preview/pagekit"
)

// ScrollSlice 表示单次分段滚屏截取到的 PNG 位图及其在整页中的纵向逻辑像素起点 Y。
type ScrollSlice struct {
	OffsetY int
	PNG     []byte
}

// ComputeFullPageScrollOffsets 计算安全的分段滚屏纵向偏移列表，强校验宽/高/面积/步长/切片数上限。
func ComputeFullPageScrollOffsets(totalWidth, totalHeight, viewportHeight int) ([]int, error) {
	if totalHeight > MaxSnapshotHeightPx {
		return nil, fmt.Errorf("%w: %d px", ErrSnapshotTooTall, totalHeight)
	}
	if totalWidth <= 0 || totalHeight <= 0 {
		return nil, fmt.Errorf("preview: invalid page dimensions %dx%d", totalWidth, totalHeight)
	}
	if totalWidth > MaxSnapshotWidthPx || int64(totalWidth)*int64(totalHeight) > MaxSnapshotPixels {
		return nil, fmt.Errorf("%w: bounds %dx%d exceed limit", ErrSnapshotTooLarge, totalWidth, totalHeight)
	}
	step := viewportHeight
	if step <= 0 {
		step = totalHeight
	}
	if step < MinSnapshotStepPx {
		step = min(totalHeight, MinSnapshotStepPx)
	}
	offsets := make([]int, 0, min(MaxSnapshotSlices, totalHeight/step+1))
	for y := 0; y < totalHeight; y += step {
		if len(offsets) >= MaxSnapshotSlices {
			return nil, fmt.Errorf("%w: scroll slices exceed max %d", ErrSnapshotTooLarge, MaxSnapshotSlices)
		}
		offsets = append(offsets, y)
		if y+step >= totalHeight {
			break
		}
	}
	return offsets, nil
}

// StitchFullPagePNG 将多段滚屏 PNG 拼合为单张整页 PNG（强校验 32767px 高、16384px 宽、64M 面积、64 切片）。
func StitchFullPagePNG(totalWidth, totalHeight int, parts []ScrollSlice) ([]byte, error) {
	if totalHeight > MaxSnapshotHeightPx {
		return nil, fmt.Errorf("%w: totalHeight=%d px", ErrSnapshotTooTall, totalHeight)
	}
	if totalWidth <= 0 || totalHeight <= 0 || len(parts) == 0 {
		return nil, fmt.Errorf("preview: empty snapshot dimensions (%dx%d, slices=%d)", totalWidth, totalHeight, len(parts))
	}
	if len(parts) > MaxSnapshotSlices || totalWidth > MaxSnapshotWidthPx || int64(totalWidth)*int64(totalHeight) > MaxSnapshotPixels {
		return nil, fmt.Errorf("%w: logical bounds %dx%d slices=%d", ErrSnapshotTooLarge, totalWidth, totalHeight, len(parts))
	}
	firstImg, err := decodeBoundedPNG(parts[0].PNG, 0)
	if err != nil {
		return nil, err
	}
	firstBounds := firstImg.Bounds()
	scale := 1.0
	if firstBounds.Dx() > totalWidth {
		scale = float64(firstBounds.Dx()) / float64(totalWidth)
	}
	canvasW := max(int(float64(totalWidth)*scale+0.5), firstBounds.Dx())
	canvasH := max(int(float64(totalHeight)*scale+0.5), firstBounds.Dy())
	if canvasH > MaxSnapshotHeightPx {
		return nil, fmt.Errorf("%w: pixel height=%d px", ErrSnapshotTooTall, canvasH)
	}
	if canvasW > MaxSnapshotWidthPx || int64(canvasW)*int64(canvasH) > MaxSnapshotPixels {
		return nil, fmt.Errorf("%w: pixel bounds %dx%d exceed limit", ErrSnapshotTooLarge, canvasW, canvasH)
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, canvasW, canvasH))
	for i, sl := range parts {
		img := firstImg
		if i > 0 {
			dec, dErr := decodeBoundedPNG(sl.PNG, i)
			if dErr != nil {
				return nil, dErr
			}
			img = dec
		}
		sb := img.Bounds()
		dstY := max(int(float64(sl.OffsetY)*scale+0.5), 0)
		srcStartY := sb.Min.Y
		copyH := sb.Dy()
		if dstY+copyH > canvasH {
			overflow := (dstY + copyH) - canvasH
			if overflow >= copyH {
				continue
			}
			srcStartY += overflow
			copyH -= overflow
		}
		draw.Draw(canvas, image.Rect(0, dstY, min(sb.Dx(), canvasW), dstY+copyH), img, image.Pt(sb.Min.X, srcStartY), draw.Src)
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
		return nil, fmt.Errorf("%w: slice %d (%dx%d)", ErrSnapshotTooLarge, idx, cfg.Width, cfg.Height)
	}
	return png.Decode(bytes.NewReader(raw))
}

// CaptureFullPagePNG 对交互网页执行分段滚屏截屏并拼合为整页 PNG。
func (h *PreviewHost) CaptureFullPagePNG(ctx context.Context, lease webpage.Lease, snapID string) ([]byte, error) {
	wv := h.LiveHandle(snapID)
	ephemeral := false
	if wv == nil {
		if h.opts.Store == nil {
			return nil, ErrSnapshotNotFound
		}
		snap, ok := h.opts.Store.Get(snapID)
		if !ok {
			return nil, ErrSnapshotNotFound
		}
		binding := h.temporaryBinding(lease, snap, "preview-capture:")
		if binding.MountSeq == 0 {
			return nil, webpage.ErrLeaseRevoked
		}
		defer h.opts.Registry.ReleaseTemporarySurface(binding)
		var err error
		wv, err = h.createSandboxedHandleAndWait(ctx, binding, true, h.opts.DefaultNewWebView)
		if err != nil {
			return nil, err
		}
		if wv == nil {
			if poster := h.PosterPNG(snapID); len(poster) > 0 {
				return poster, nil
			}
			return nil, errors.New("preview: native WebView unavailable for full-page capture")
		}
		ephemeral = true
	}
	if ephemeral {
		defer h.destroyHandle(wv)
	}
	pngBytes, err := capturePreviewFullPage(ctx, wv)
	pngBytes = pagekit.FlattenPNG(pngBytes, h.theme().Page)
	// 因为静帧卡片临时离屏抓图在无头或隐藏环境下可能失败，所以非取消/非超限错误时安全回退缓存静帧 PNG。
	if err != nil && ephemeral && ctx.Err() == nil &&
		!errors.Is(err, ErrSnapshotTooTall) && !errors.Is(err, ErrSnapshotTooLarge) {
		if poster := h.PosterPNG(snapID); len(poster) > 0 {
			return poster, nil
		}
	}
	return pngBytes, err
}

func capturePreviewFullPage(ctx context.Context, wv PageHandle) ([]byte, error) {
	val, err := wv.EvalContext(ctx, previewMeasureJS)
	if err != nil {
		return nil, err
	}
	var dims struct {
		Width          int `json:"width"`
		Height         int `json:"height"`
		ViewportHeight int `json:"viewportHeight"`
	}
	if raw, ok := val.(string); ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &dims)
	}
	if dims.Width <= 0 {
		dims.Width = 640
	}
	if dims.Height <= 0 {
		dims.Height = 480
	}
	offsets, err := ComputeFullPageScrollOffsets(dims.Width, dims.Height, dims.ViewportHeight)
	if err != nil {
		return nil, err
	}
	capGate := wv.CaptureGate()
	if capGate == nil {
		capGate = &webpage.CaptureGate{}
	}
	parts := make([]ScrollSlice, 0, len(offsets))
	for _, y := range offsets {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		_, _ = wv.EvalContext(ctx, fmt.Sprintf("window.scrollTo(0, %d)", y))
		shot, cErr := capGate.Run(ctx, previewSliceCaptureTimeout, wv.CapturePage)
		if cErr != nil {
			return nil, cErr
		}
		parts = append(parts, ScrollSlice{OffsetY: y, PNG: shot})
	}
	_, _ = wv.EvalContext(ctx, "window.scrollTo(0, 0)")
	return StitchFullPagePNG(dims.Width, dims.Height, parts)
}
