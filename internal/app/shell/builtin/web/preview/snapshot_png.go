// snapshot_png.go 实现交互网页「复制整页」的分段滚屏截屏、调用纯 Go 拼接引擎与剪贴板写入（>32767 px 报错）。
package preview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
)

// CaptureFullPagePNG 对目标交互网页执行分段滚屏截屏并拼合为整页 PNG；若页面高度 > 32767 px 立即报错。
func (p *Plugin) CaptureFullPagePNG(ctx context.Context, snapID string) ([]byte, error) {
	wv := p.hostMgr.LiveWebView(snapID)
	ephemeral := false
	if wv == nil {
		var err error
		wv, err = p.hostMgr.NewSandboxedWebView(snapID)
		if err != nil || wv == nil {
			// 无原生 WebView 时若已有静帧缓存则返回静帧。
			p.hostMgr.mu.Lock()
			var cached []byte
			if rt := p.hostMgr.cards[snapID]; rt != nil && len(rt.posterPNG) > 0 {
				cached = append([]byte(nil), rt.posterPNG...)
			}
			p.hostMgr.mu.Unlock()
			if len(cached) > 0 {
				return cached, nil
			}
			return nil, errors.New("preview: native WebView unavailable for full-page capture")
		}
		ephemeral = true
	}
	if ephemeral {
		defer func() {
			if !wv.IsDestroyed() {
				wv.Destroy()
			}
		}()
	}
	return captureWebViewFullPage(ctx, wv)
}

func captureWebViewFullPage(ctx context.Context, wv *mygo.WebView) ([]byte, error) {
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
	if dims.Height > domain.MaxSnapshotHeightPx {
		return nil, fmt.Errorf("%w: %d px", domain.ErrSnapshotTooTall, dims.Height)
	}
	if dims.Width <= 0 {
		dims.Width = 640
	}
	if dims.Height <= 0 {
		dims.Height = 480
	}
	step := dims.ViewportHeight
	if step <= 0 {
		step = dims.Height
	}

	var slices []domain.ScrollSlice
	for y := 0; y < dims.Height; y += step {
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
		shot, cErr := wv.CapturePage()
		if cErr != nil {
			return nil, cErr
		}
		slices = append(slices, domain.ScrollSlice{OffsetY: y, PNG: shot})
		if y+step >= dims.Height {
			break
		}
	}
	_, _ = pg.EvalContext(ctx, "window.scrollTo(0, 0)")
	return domain.StitchFullPagePNG(dims.Width, dims.Height, slices)
}

func (p *Plugin) copyFullPageAsync(snapID string, m locales.Messages) {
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
		if p.app != nil && p.app.WriteClipboardImage != nil {
			if cErr := p.app.WriteClipboardImage(pngBytes); cErr != nil {
				p.notifyToast(cErr.Error(), true)
				return
			}
		}
		p.notifyToast(m.PreviewWebCopySuccess(), false)
	}()
}
