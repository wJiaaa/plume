// gallery_panel.go 实现画廊详情页右侧（窄屏折叠到底部）4 分区信息栏：
// 会话与快捷操作、衍生谱系入口、提示词展示与一键复制、生成参数事实表。
package image

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildGalleryDetailPanel(
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	idx domain.GalleryIndex,
	narrow bool,
	availDims func() (float32, float32),
	reduced bool,
	leaving bool,
) {
	panelAttrs := []s.Attr{s.NoShrink(true), s.Background(pal.Shell), s.BorderColor(pal.LineSoft), p.galleryChromeAttr()}
	if narrow {
		panelAttrs = append(panelAttrs,
			s.Width(s.Fill),
			s.MaxHeight(func() s.Length {
				_, availH := availDims()
				return s.Px(max(float32(180), availH*0.46))
			}),
			s.BorderWidth(1, 0, 0, 0),
		)
	} else {
		panelAttrs = append(panelAttrs,
			s.Width(func() s.Length { return s.Px(p.panelWidthSig.Get()) }),
			s.Height(s.Fill),
			s.BorderWidth(0, 0, 0, 1),
		)
	}

	panel := ui.Column().Key("gallery-detail-panel").Style(panelAttrs...)
	if leaving {
		panel.IgnoreInput(true).AccessHidden(true)
	}
	panel.Children(func() {
		layout.NativeScroll(pal, "gallery-detail-scroll", kit.EnsureScroll(&p.detailScroll), layout.NativeScrollOptions{
			Reduced: reduced, TopInset: 4, BottomInset: 4,
		}, func() {
			ui.Column().Key("gallery-detail-panel-content").Style(
				s.Width(s.Fill), s.Padding(16, 20, 32, 20), s.Gap(28),
			).Children(func() {
				p.buildGallerySessionSection(pal, m, entry, idx)
				p.buildGalleryLineageSection(pal, m, entry, idx)
				if entry.IsDrawn() {
					p.buildGalleryPromptSection(pal, m, entry.Record)
					p.buildGalleryFactsSection(pal, m, entry.Record)
				}
			})
		})
	})
}

func (p *Plugin) buildGallerySessionSection(
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	idx domain.GalleryIndex,
) {
	drawing, hasDrawing := domain.DrawingFor(entry, idx)
	sessTitle := p.liveSessionTitle(entry.Record)
	if sessTitle == "" {
		sessTitle = m.GalleryUntitled()
	}
	when := formatGalleryWhen(ui.Current().Locale(), entry.Record.CreatedAt)
	if proj := p.liveProjectName(entry.Record); proj != "" {
		if when != "" {
			when += " · " + proj
		} else {
			when = proj
		}
	}

	ui.Column().Key("gallery-detail-session-sec").Style(s.Width(s.Fill)).Children(func() {
		sessAttrs := []s.Attr{s.Width(s.Fill), s.Justify(s.Start), s.Align(s.Center)}
		if hasDrawing {
			sessAttrs = append(sessAttrs, s.Cursor(s.CursorPointer))
		}
		sessBtn := ui.ButtonBase().Key("gallery-detail-session").Group().
			Label(sessTitle).Disabled(!hasDrawing).Style(sessAttrs...)
		sessBtn.Children(func() {
			tAttrs := []s.Attr{
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold),
				s.TextColor(pal.Ink), s.SingleLine(true),
			}
			if hasDrawing {
				tAttrs = append(tAttrs, s.GroupHover(s.Underline(true)))
			}
			ui.Text(sessTitle).Style(tAttrs...)
		})
		if hasDrawing {
			sessBtn.OnClick(func() { p.locateInTranscript(drawing.Record) })
		}
		if when != "" {
			ui.Text(when).Style(
				s.Margin(4, 0, 0, 0), s.FontSize(theme.FontCaption),
				s.TextColor(pal.InkFaint), s.SingleLine(true),
			)
		}

		ui.Row().Key("gallery-detail-actions").Style(
			s.Margin(12, 0, 0, 0), s.Gap(6), s.Align(s.Center),
		).Children(func() {
			action.Button(pal, action.ButtonSpec{
				Key: "gallery-detail-locate", Label: m.GalleryLocateChat(), Icon: icons.ArrowUpRight, IconSize: 14,
				Size: action.SizeMD, Tone: action.ToneSoft, Disabled: !hasDrawing,
				OnClick: func() { p.locateInTranscript(drawing.Record) },
			})
			action.IconButton(pal, action.IconSpec{
				Key: "gallery-detail-save", Icon: icons.Download, Label: m.GallerySaveAs(),
				Size: theme.HeightMD, IconSize: 15, Tone: action.IconToneMuted,
				OnClick: func() { p.downloadRecordImage(m, entry.Record) },
			})
		})
	})
}

func (p *Plugin) buildGalleryPromptSection(pal theme.Palette, m locales.Messages, rec domain.Record) {
	ui.Column().Key("gallery-prompt-sec").Style(s.Width(s.Fill)).Children(func() {
		ui.Row().Key("gallery-prompt-head").Style(
			s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Margin(0, 0, 8, 0),
		).Children(func() {
			ui.Text(m.GalleryDetailPrompt()).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkMuted),
			)
			action.CopyButton(pal, action.CopySpec{
				Key: "gallery-copy-prompt", Label: m.GalleryCopyPrompt(), Tooltip: m.GalleryCopyPrompt(),
				Text: rec.Prompt, Copied: p.copiedPromptSig, Size: theme.HeightXS, IconSize: 13,
			})
		})
		ui.Text(rec.Prompt).Style(
			s.FontSize(theme.FontControl), s.LineHeight(1.5), s.TextColor(pal.Ink),
		).Selectable()
		if rev := strings.TrimSpace(rec.RevisedPrompt); rev != "" && rev != strings.TrimSpace(rec.Prompt) {
			ui.Text(m.GalleryRevisedPrefix()+rev).Style(
				s.Margin(8, 0, 0, 0), s.FontSize(theme.FontSmall),
				s.LineHeight(1.45), s.TextColor(pal.InkMuted),
			).Selectable()
		}
	})
}

func (p *Plugin) buildGalleryFactsSection(pal theme.Palette, m locales.Messages, rec domain.Record) {
	model := strings.TrimSpace(rec.ModelName)
	if model == "" {
		model = strings.TrimSpace(rec.Model)
	}
	sizeStr, durStr := "", ""
	if rec.Width > 0 && rec.Height > 0 {
		sizeStr = fmt.Sprintf("%d × %d", rec.Width, rec.Height)
	}
	if rec.DurationMs > 0 {
		durStr = fmt.Sprintf("%.1fs", float64(rec.DurationMs)/1000.0)
	}
	ratio, quality := strings.TrimSpace(rec.AspectRatio), strings.TrimSpace(rec.Quality)
	if ratio == "" {
		ratio = m.GalleryFactAuto()
	}
	if quality == "" {
		quality = m.GalleryFactAuto()
	}

	facts := [][2]string{
		{m.GalleryDetailModel(), model},
		{m.GalleryFactSize(), sizeStr},
		{m.GalleryFactRatio(), ratio},
		{m.GalleryFactQuality(), quality},
		{m.GalleryFactDuration(), durStr},
	}

	ui.Column().Key("gallery-facts-sec").Style(s.Width(s.Fill)).Children(func() {
		ui.Text(m.GalleryDetailParams()).Style(
			s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
			s.TextColor(pal.InkMuted), s.Margin(0, 0, 8, 0),
		)
		ui.Column().Key("gallery-detail-facts").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			for _, f := range facts {
				if f[1] == "" {
					continue
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Align(s.Start)).Children(func() {
					ui.Text(f[0]).Style(
						s.Width(56), s.NoShrink(true), s.FontSize(theme.FontSmall),
						s.TextColor(pal.InkFaint), s.SingleLine(true),
					)
					ui.Text(f[1]).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontSmall),
						s.TextColor(pal.Ink), s.SingleLine(true),
					)
				})
			}
		})
	})
}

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
	if p.motionRev == nil {
		p.motionRev = ui.NewSignal[uint64](0)
	}
	if p.closingDetailSig == nil {
		p.closingDetailSig = ui.NewSignal(false)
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
	if p != nil && p.uiMounted.Load() && p.markedRev != nil {
		p.markedRev.Set(p.markedRev.Peek() + 1)
	}
}

func (p *Plugin) bumpRunning() {
	if p != nil && p.uiMounted.Load() && p.runningRev != nil {
		p.runningRev.Set(p.runningRev.Peek() + 1)
	}
}

func (p *Plugin) bumpMotion() {
	if p != nil && p.motionRev != nil {
		p.motionRev.Set(p.motionRev.Peek() + 1)
	}
}

func (p *Plugin) setClosingDetail(v bool) {
	if p != nil && p.closingDetailSig != nil && p.closingDetailSig.Peek() != v {
		p.closingDetailSig.Set(v)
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
	p.markedPNG, p.markedBmp = nil, nil
	p.bumpMarked()
}

func (p *Plugin) clearDetailTransient() {
	p.clearMarkedImage()
	if p.copiedPromptSig != nil && p.uiMounted.Load() && p.copiedPromptSig.Peek() {
		p.copiedPromptSig.Set(false)
	}
}
