// snapshot_png.go 实现交互网页「复制整页」的分段滚屏截屏、临时 WebView 等待加载完成防白图、
// 安全切片步长/面积门禁（step>=100、slices<=64、width<=16384、height<=32767、area<=64M）与剪贴板写入。
package preview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/shell/builtin/web/capture"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
)

const previewSliceCaptureTimeout = 5 * time.Second

// CaptureFullPagePNG 对目标交互网页执行分段滚屏截屏并拼合为整页 PNG；临时 WebView 先等待 OnDidFinishLoad 再测高截屏。
func (p *Plugin) CaptureFullPagePNG(ctx context.Context, snapID string) ([]byte, error) {
	wv := p.hostMgr.liveHandle(snapID)
	ephemeral := false
	if wv == nil {
		var err error
		wv, err = p.hostMgr.NewSandboxedWebViewAndWait(ctx, snapID, true)
		if err != nil {
			return nil, err
		}
		if wv == nil {
			// 无原生 WebView 时若已有静帧缓存则返回静帧。
			if rt := p.hostMgr.cardSnapshot(snapID); len(rt.posterPNG) > 0 {
				return append([]byte(nil), rt.posterPNG...), nil
			}
			return nil, errors.New("preview: native WebView unavailable for full-page capture")
		}
		ephemeral = true
	}
	if ephemeral {
		defer p.hostMgr.destroyHandle(wv)
	}
	pngBytes, err := captureWebViewFullPage(ctx, wv)
	if err != nil && ephemeral && ctx.Err() == nil &&
		!errors.Is(err, domain.ErrSnapshotTooTall) && !errors.Is(err, domain.ErrSnapshotTooLarge) {
		if rt := p.hostMgr.cardSnapshot(snapID); len(rt.posterPNG) > 0 {
			return append([]byte(nil), rt.posterPNG...), nil
		}
	}
	return pngBytes, err
}

// computeFullPageScrollOffsets 计算安全的分段滚屏纵向偏移列表，强校验宽/高/总像素面积/最小步长(≥100)/最大切片数(≤64)。
func computeFullPageScrollOffsets(totalWidth, totalHeight, viewportHeight int) ([]int, error) {
	if totalHeight > domain.MaxSnapshotHeightPx {
		return nil, fmt.Errorf("%w: %d px", domain.ErrSnapshotTooTall, totalHeight)
	}
	if totalWidth <= 0 || totalHeight <= 0 {
		return nil, fmt.Errorf("preview: invalid page dimensions %dx%d", totalWidth, totalHeight)
	}
	if totalWidth > domain.MaxSnapshotWidthPx {
		return nil, fmt.Errorf("%w: width=%d px (max %d px)", domain.ErrSnapshotTooLarge, totalWidth, domain.MaxSnapshotWidthPx)
	}
	if int64(totalWidth)*int64(totalHeight) > domain.MaxSnapshotPixels {
		return nil, fmt.Errorf("%w: area %dx%d exceeds %d pixels", domain.ErrSnapshotTooLarge, totalWidth, totalHeight, domain.MaxSnapshotPixels)
	}
	step := viewportHeight
	if step <= 0 {
		step = totalHeight
	}
	if step < domain.MinSnapshotStepPx {
		if totalHeight < domain.MinSnapshotStepPx {
			step = totalHeight
		} else {
			step = domain.MinSnapshotStepPx
		}
	}
	offsets := make([]int, 0, min(domain.MaxSnapshotSlices, totalHeight/step+1))
	for y := 0; y < totalHeight; y += step {
		if len(offsets) >= domain.MaxSnapshotSlices {
			return nil, fmt.Errorf("%w: scroll slices exceed max %d", domain.ErrSnapshotTooLarge, domain.MaxSnapshotSlices)
		}
		offsets = append(offsets, y)
		if y+step >= totalHeight {
			break
		}
	}
	return offsets, nil
}

func captureWebViewFullPage(ctx context.Context, wv wvHandle) ([]byte, error) {
	pg := wv.Page()
	if pg == nil {
		return nil, errors.New("preview: page unavailable")
	}
	val, err := pg.EvalContext(ctx, "window.__plumeMeasure ? window.__plumeMeasure() : ''")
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
	offsets, err := computeFullPageScrollOffsets(dims.Width, dims.Height, dims.ViewportHeight)
	if err != nil {
		return nil, err
	}

	var capGate capture.Gate
	slices := make([]domain.ScrollSlice, 0, len(offsets))
	for _, y := range offsets {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		_, _ = pg.EvalContext(ctx, fmt.Sprintf("window.scrollTo(0, %d)", y))
		t := time.NewTimer(60 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
		shot, cErr := capGate.Run(ctx, previewSliceCaptureTimeout, wv.CapturePage)
		if cErr != nil {
			return nil, cErr
		}
		slices = append(slices, domain.ScrollSlice{OffsetY: y, PNG: shot})
	}
	_, _ = pg.EvalContext(ctx, "window.scrollTo(0, 0)")
	return domain.StitchFullPagePNG(dims.Width, dims.Height, slices)
}

func (p *Plugin) resolveClipboardImageWriter() func([]byte) error {
	if p.app != nil && p.app.Host.WriteClipboardImage != nil {
		return p.app.Host.WriteClipboardImage
	}
	if mygo.App.IsReady() {
		return mygo.Clipboard.WriteImage
	}
	return nil
}

func (p *Plugin) copyFullPageAsync(snapID string, m locales.Messages) {
	writeClip := p.resolveClipboardImageWriter()
	go func() {
		pngBytes, err := p.CaptureFullPagePNG(p.lifeCtx(), snapID)
		if err != nil {
			if errors.Is(err, domain.ErrSnapshotTooTall) {
				p.notifyToast(m.PreviewWebCopyTooTall(), true)
			} else {
				p.notifyToast(err.Error(), true)
			}
			return
		}
		if writeClip == nil {
			p.notifyToast("preview: clipboard image writer unavailable", true)
			return
		}
		if cErr := writeClip(pngBytes); cErr != nil {
			p.notifyToast(cErr.Error(), true)
			return
		}
		p.notifyToast(m.PreviewWebCopySuccess(), false)
	}()
}
