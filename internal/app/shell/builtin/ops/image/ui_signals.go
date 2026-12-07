// ui_signals.go 管理生图卡片与画廊页面的 MyGo 1.0 响应式信号、状态同步与跨线程安全重绘入口。
package image

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
)

func (p *Plugin) ensureUISignals() {
	if p == nil {
		return
	}
	if p.uiRev == nil {
		p.uiRev = ui.NewSignal[uint64](0)
	}
	if p.searchQuerySig == nil {
		p.searchQuerySig = ui.NewSignal(p.searchQuery)
	}
	if p.openMediaSig == nil {
		p.openMediaSig = ui.NewSignal(p.openMedia)
	}
	if p.panelWidthSig == nil {
		initW := p.panelWidth
		if initW <= 0 {
			initW = galleryPanelDefaultW
		}
		p.panelWidthSig = ui.NewSignal(initW)
	}
	if p.editDraftSig == nil {
		p.editDraftSig = ui.NewSignal(p.editDraft)
	}
	if p.markedRev == nil {
		p.markedRev = ui.NewSignal[uint64](0)
	}
	if p.runningRev == nil {
		p.runningRev = ui.NewSignal[uint64](0)
	}
	if p.copiedPromptSig == nil {
		p.copiedPromptSig = ui.NewSignal(false)
	}
}

func (p *Plugin) watchUI() uint64 {
	p.ensureUISignals()
	p.uiMounted.Store(true)
	return p.uiRev.Get()
}

func (p *Plugin) notifyUI() {
	if p == nil || !p.uiMounted.Load() {
		return
	}
	if p.awaitEditFrom != "" {
		if st := p.Store(); st != nil {
			p.reconcileAwaitEdit(st.ListTopLevelRecords())
		}
	}
	if p.uiRev != nil {
		p.uiRev.Set(p.uiRev.Peek() + 1)
	}
}

func (p *Plugin) bumpMarked() {
	if p == nil || !p.uiMounted.Load() {
		return
	}
	if p.markedRev != nil {
		p.markedRev.Set(p.markedRev.Peek() + 1)
	}
}

func (p *Plugin) bumpRunning() {
	if p == nil || !p.uiMounted.Load() {
		return
	}
	if p.runningRev != nil {
		p.runningRev.Set(p.runningRev.Peek() + 1)
	}
}

func (p *Plugin) dispatchUI(fn func()) {
	if p == nil || fn == nil || !p.uiMounted.Load() {
		return
	}
	if p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
		p.app.RT.PostUI(fn)
		return
	}
	fn()
}

func (p *Plugin) requestRepaint() {
	if rt := p.rt.Load(); rt != nil && rt.host != nil {
		rt.host.RequestRepaint()
	}
	p.dispatchUI(p.notifyUI)
}

func (p *Plugin) reduceMotion() bool {
	if p != nil && p.app != nil {
		return p.app.ReduceMotion()
	}
	if c := ui.Current(); c != nil {
		return c.Preferences().ReduceMotion
	}
	return false
}

func (p *Plugin) setSearchQuery(q string) {
	if p == nil {
		return
	}
	p.searchQuery = q
	if p.searchQuerySig != nil && p.searchQuerySig.Peek() != q {
		p.searchQuerySig.Set(q)
	}
}

func (p *Plugin) setEditDraft(text string) {
	if p == nil {
		return
	}
	p.editDraft = text
	if p.editDraftSig != nil && p.editDraftSig.Peek() != text {
		p.editDraftSig.Set(text)
	}
}

func (p *Plugin) setOpenMedia(mediaPath string) {
	if p == nil {
		return
	}
	clean := filepath.Base(strings.TrimSpace(mediaPath))
	if clean == "." {
		clean = ""
	}
	p.openMedia = clean
	if p.openMediaSig != nil && p.openMediaSig.Peek() != clean {
		p.openMediaSig.Set(clean)
	}
}

func (p *Plugin) setPanelWidth(w float32) {
	if p == nil {
		return
	}
	p.panelWidth = w
	if p.panelWidthSig != nil && p.panelWidthSig.Peek() != w {
		p.panelWidthSig.Set(w)
	}
}

func (p *Plugin) setMarkedImage(rawPNG []byte) {
	if len(rawPNG) == 0 {
		return
	}
	cp := append([]byte(nil), rawPNG...)
	p.markedPNG = cp
	bmp, err := ui.DecodeBitmapScaled(cp, 128)
	if err != nil {
		bmp, _ = ui.DecodeBitmap(cp)
	}
	p.markedBmp = bmp
	p.bumpMarked()
	p.requestRepaint()
}

func (p *Plugin) clearMarkedImage() {
	p.markedPNG = nil
	p.markedBmp = nil
	p.bumpMarked()
}

func (p *Plugin) clearDetailTransient() {
	p.clearMarkedImage()
	if p.copiedPromptSig != nil && p.uiMounted.Load() && p.copiedPromptSig.Peek() {
		p.copiedPromptSig.Set(false)
	}
}

func (p *Plugin) openGalleryMedia(mediaPath string) {
	wasClosed := p.openMedia == ""
	p.setOpenMedia(mediaPath)
	p.clearDetailTransient()
	if wasClosed && p.openMedia != "" {
		p.pendingDetailBack = true
		if p.detailBackEl.Valid() {
			p.detailBackEl.Focus()
			p.pendingDetailBack = false
		}
	}
}

func (p *Plugin) closeGalleryDetail() {
	p.setOpenMedia("")
	p.setEditDraft("")
	p.pendingDetailBack = false
	p.clearDetailTransient()
}
