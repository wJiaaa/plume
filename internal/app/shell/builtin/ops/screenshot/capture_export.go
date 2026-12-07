// capture_export.go 实现截屏合成导出（支持整屏标注按选区无损裁切）、写剪贴板、
// 可选自动存盘、下载至独立下载目录（默认桌面）与自动插入当前对话输入框。
package screenshot

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	domain "plume/internal/plugin/builtin/ops/screenshot"
	eng "plume/internal/ui/engines/annotate"
)

func (p *Plugin) exportSessionPNG(sess *captureSession) ([]byte, *image.NRGBA, error) {
	if sess == nil || sess.res == nil || sess.res.Image == nil {
		return nil, nil, os.ErrInvalid
	}
	if sess.doc != nil {
		sess.canvas.FlushText(sess.doc)
	}
	crop := sess.selection.Canon().Intersect(sess.res.Image.Bounds())
	if crop.Empty() {
		if sess.croppedImg != nil {
			composed := eng.Composite(sess.croppedImg, sess.doc)
			raw, err := screencap.EncodePNG(composed)
			return raw, composed, err
		}
		return nil, nil, os.ErrInvalid
	}
	// 整屏坐标系下直接将全屏标注与原图合成为选区裁剪图；兼容单测里以裁剪尺寸构造的 doc。
	if sess.doc != nil && sess.doc.Width == sess.res.Image.Bounds().Dx() && sess.doc.Height == sess.res.Image.Bounds().Dy() {
		return eng.ExportRegionPNG(sess.res.Image, sess.doc, crop)
	}
	cropped := screencap.CropImage(sess.res.Image, crop)
	if cropped == nil {
		return nil, nil, os.ErrInvalid
	}
	composed := eng.Composite(cropped, sess.doc)
	raw, err := screencap.EncodePNG(composed)
	return raw, composed, err
}

func (p *Plugin) finishCaptureToClipboard(m locales.Messages, sess *captureSession) {
	raw, _, err := p.exportSessionPNG(sess)
	if err != nil {
		p.notifyToast(m.ShotFailedToast(err.Error()), true)
		return
	}
	cfg := p.currentSettings()
	if cfg.EffectiveCopyToClipboard() {
		if err := p.writeClipboardImage(raw); err != nil {
			p.notifyToast(m.ShotFailedToast(err.Error()), true)
			return
		}
	}
	if cfg.ShouldAutoSaveOnFinish() {
		dst := domain.BuildSaveFilePath(cfg.SaveDir, time.Now())
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err == nil {
			_ = os.WriteFile(dst, raw, 0o644) // 可选留档失败不阻塞主交付流程
		}
	}
	if cfg.InsertIntoComposer {
		p.insertScreenshotIntoComposer(raw)
	}
	p.closeCaptureWindow()
	if cfg.EffectiveCopyToClipboard() {
		p.notifyToast(m.ShotCopiedToast(), false)
	}
}

func (p *Plugin) insertScreenshotIntoComposer(raw []byte) {
	if len(raw) == 0 || p.shellHost == nil || p.shellHost.ApplyComposerDraft == nil {
		return
	}
	tmpDir, err := os.MkdirTemp("", "plume-shot-*")
	if err != nil {
		return
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	tmpPath := filepath.Join(tmpDir, "screenshot.png")
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return
	}
	sid := ""
	if p.app != nil {
		sid = strings.TrimSpace(p.app.CurrentID)
	}
	p.shellHost.ApplyComposerDraft(sid, "", true, []string{tmpPath})
	if p.shellHost.MainWindow != nil {
		if mw := p.shellHost.MainWindow(); mw != nil {
			mw.Show()
			mw.Focus()
		}
	}
}

func (p *Plugin) downloadCaptureToDesktop(m locales.Messages, sess *captureSession) {
	if sess == nil || sess.downloading {
		return
	}
	sess.downloading = true
	sess.toast = nil

	raw, _, err := p.exportSessionPNG(sess)
	if err != nil {
		sess.downloading = false
		sess.toast = &overlayToast{text: m.ShotToastSaveFailed(), detail: err.Error(), failed: true}
		sess.bump()
		p.requestRepaint()
		return
	}
	cfg := p.currentSettings()
	dst := domain.BuildSaveFilePath(cfg.DownloadDir, time.Now())
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		sess.downloading = false
		sess.toast = &overlayToast{text: m.ShotToastSaveFailed(), detail: err.Error(), failed: true}
		sess.bump()
		p.requestRepaint()
		return
	}
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		sess.downloading = false
		sess.toast = &overlayToast{text: m.ShotToastSaveFailed(), detail: err.Error(), failed: true}
		sess.bump()
		p.requestRepaint()
		return
	}
	if cfg.EffectiveCopyToClipboard() {
		_ = p.writeClipboardImage(raw) // 剪贴板为可选附加动作，不覆盖文件已保存成功的事实
	}
	sess.downloading = false
	p.leaveCaptureWithToast(sess, &overlayToast{text: m.ShotToastSaved()}, 3500*time.Millisecond)
	p.notifyToast(m.ShotSavedToast(filepath.Base(dst)), false)
}

func (p *Plugin) writeClipboardImage(raw []byte) error {
	if p.app != nil && p.app.Host.WriteClipboardImage != nil {
		return p.app.Host.WriteClipboardImage(raw)
	}
	return mygo.Clipboard.WriteImage(raw)
}

func (p *Plugin) writeClipboardText(text string) {
	if p.app != nil && p.app.Host.WriteClipboardText != nil {
		p.app.Host.WriteClipboardText(text)
		return
	}
	mygo.Clipboard.WriteText(text)
}
