// capture_export.go 实现截屏放大镜像素取色渲染、合成导出 PNG、写剪贴板与可选自动落盘/下载桌面。
package screenshot

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	domain "plume/internal/plugin/builtin/ops/screenshot"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/theme"
)

func drawColorLoupe(painter *ui.Painter, bounds ui.Rect, src *image.NRGBA, px, py int, pal theme.Palette) {
	if painter == nil || src == nil {
		return
	}
	r, g, b, hex, ok := screencap.SampleColor(src, px, py)
	if !ok {
		return
	}
	const cells = 9
	const cellPx float32 = 12
	boxW := float32(cells) * cellPx
	const infoBarH float32 = 34
	boxH := boxW + infoBarH
	lx := bounds.X + float32(px)*bounds.W/max(float32(1), float32(src.Bounds().Dx())) + 18
	ly := bounds.Y + float32(py)*bounds.H/max(float32(1), float32(src.Bounds().Dy())) + 18
	if lx+boxW > bounds.X+bounds.W-8 {
		lx -= boxW + 36
	}
	if ly+boxH > bounds.Y+bounds.H-8 {
		ly -= boxH + 36
	}
	if lx < bounds.X+8 {
		lx = bounds.X + 8
	}
	if ly < bounds.Y+8 {
		ly = bounds.Y + 8
	}
	outer := ui.Rect{X: lx, Y: ly, W: boxW, H: boxH}
	painter.Fill(outer, ui.RGBA(18, 18, 22, 0.92), 6)
	painter.Stroke(outer, ui.RGBA(255, 255, 255, 0.25), 6, 1)

	half := cells / 2
	for dy := -half; dy <= half; dy++ {
		for dx := -half; dx <= half; dx++ {
			cr, cg, cb, _, valid := screencap.SampleColor(src, px+dx, py+dy)
			if !valid {
				continue
			}
			cellRect := ui.Rect{
				X: lx + float32(dx+half)*cellPx,
				Y: ly + float32(dy+half)*cellPx,
				W: cellPx, H: cellPx,
			}
			painter.Fill(cellRect, ui.RGB(cr, cg, cb), 0)
		}
	}
	center := ui.Rect{X: lx + float32(half)*cellPx, Y: ly + float32(half)*cellPx, W: cellPx, H: cellPx}
	painter.Stroke(center, pal.Accent, 0, 1.5)
	swatch := ui.Rect{X: lx + 8, Y: ly + boxW + 9, W: 16, H: 16}
	painter.Fill(swatch, ui.RGB(r, g, b), 3)
	textX := lx + 30
	painter.Text(textX, ly+boxW+4, hex, 10.5, ui.RGB(245, 245, 245))
	painter.Text(textX, ly+boxW+18, fmt.Sprintf("%d,%d", px, py), 9.5, ui.RGBA(215, 218, 226, 0.88))
}

func (p *Plugin) exportSessionPNG(sess *captureSession) ([]byte, *image.NRGBA, error) {
	if sess == nil || sess.croppedImg == nil {
		return nil, nil, os.ErrInvalid
	}
	composed := eng.Composite(sess.croppedImg, sess.doc)
	raw, err := screencap.EncodePNG(composed)
	return raw, composed, err
}

func (p *Plugin) finishCaptureToClipboard(m locales.Messages, sess *captureSession) {
	raw, _, err := p.exportSessionPNG(sess)
	if err != nil {
		p.notifyToast(m.ShotFailedToast(err.Error()), true)
		return
	}
	if err := p.writeClipboardImage(raw); err != nil {
		p.notifyToast(m.ShotFailedToast(err.Error()), true)
		return
	}
	p.mu.RLock()
	cfg := p.settings
	p.mu.RUnlock()
	if cfg.AutoSave {
		dst := domain.BuildSaveFilePath(cfg.SaveDir, time.Now())
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err == nil {
			_ = os.WriteFile(dst, raw, 0o644)
		}
	}
	p.closeCaptureWindow()
	p.notifyToast(m.ShotCopiedToast(), false)
}

func (p *Plugin) downloadCaptureToDesktop(m locales.Messages, sess *captureSession) {
	raw, _, err := p.exportSessionPNG(sess)
	if err != nil {
		p.notifyToast(m.ShotFailedToast(err.Error()), true)
		return
	}
	p.mu.RLock()
	saveDir := p.settings.SaveDir
	p.mu.RUnlock()
	dst := domain.BuildSaveFilePath(saveDir, time.Now())
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		p.notifyToast(m.ShotFailedToast(err.Error()), true)
		return
	}
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		p.notifyToast(m.ShotFailedToast(err.Error()), true)
		return
	}
	p.closeCaptureWindow()
	p.notifyToast(m.ShotSavedToast(filepath.Base(dst)), false)
}

func (p *Plugin) writeClipboardImage(raw []byte) error {
	if p.app != nil && p.app.WriteClipboardImage != nil {
		return p.app.WriteClipboardImage(raw)
	}
	return mygo.Clipboard.WriteImage(raw)
}

func (p *Plugin) writeClipboardText(text string) {
	if p.app != nil && p.app.WriteClipboardText != nil {
		p.app.WriteClipboardText(text)
		return
	}
	mygo.Clipboard.WriteText(text)
}
