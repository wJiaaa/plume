// gallery_detail.go 实现画廊全页作品详情舞台与右侧可拖拽调宽（窄屏折叠到底部）信息栏：
// 对齐旧版 Electron GalleryDetail.tsx：Esc/←/→ 键控、双层缩略图+原图无缝大图舞台、
// 4 分区信息栏（会话与操作 / 生成链路 / 提示词复制 / 参数）与底部改图条。
package image

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildGalleryDetail(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	idx domain.GalleryIndex,
	order []domain.GalleryEntry,
	narrow bool,
	width, height float32,
	reduced bool,
	leaving bool,
) {
	at := -1
	for i, item := range order {
		if item.Record.MediaPath == entry.Record.MediaPath {
			at = i
			break
		}
	}
	step := func(delta int) {
		if leaving || at < 0 || len(order) < 2 {
			return
		}
		p.openGalleryMedia(order[(at+delta+len(order))%len(order)].Record.MediaPath)
	}
	closeAnimated := func() {
		if leaving {
			return
		}
		p.closeGalleryDetailAnimated(entry, c.Now(), pal.RBtn, pal.RCard, reduced)
	}

	typing := p.editHandle.Focused(c)
	modalAbove := (p.app != nil && p.app.Overlays.Lightbox != nil) ||
		(p.shellHost.HasAnnotateOpen != nil && p.shellHost.HasAnnotateOpen())
	if !leaving && !typing && !modalAbove {
		if c.Shortcut(0, ui.KeyEscape) {
			closeAnimated()
			return
		}
		if c.Shortcut(0, ui.KeyLeft) {
			step(-1)
		}
		if c.Shortcut(0, ui.KeyRight) {
			step(1)
		}
	}

	detail := ui.Box(c.Key("gallery-detail")).Absolute().Fill().ZIndex(30)
	detail.Draw(func(painter *ui.Painter, r ui.Rect) {
		p.paintGalleryBackdrop(painter, r, pal)
	})
	if leaving {
		detail.IgnoreInput(true).AccessHidden(true)
	} else {
		detail.OnClick(func() {}) // 阻断点击穿透到底层相册
	}

	availW, availH := width, height
	if availW <= 0 {
		availW = max(float32(960), detail.Bounds().W)
	}
	if availH <= 0 {
		availH = max(float32(640), detail.Bounds().H)
	}

	panelW, panelMaxW := p.resolvedPanelWidth(availW)
	running := p.isSessionRunning(entry.Record.SessionID)
	chromeAlpha, chromeOffsetY, _ := p.detailMotion.track.GalleryChromeState(c.Now())
	showChrome := !leaving || chromeAlpha > 0.01

	detail.Children(func() {
		persistWidth := func() { _ = p.Store().SetPanelWidth(p.panelWidth) }
		if !leaving && !narrow {
			panelW, _ = layout.EdgeResizer(c, &p.panelResizer, layout.EdgeResizerSpec{
				Key:          "gallery-panel-resizer",
				Label:        m.GalleryResizePanel(),
				Enabled:      true,
				CurWidth:     panelW,
				MinWidth:     galleryPanelMinW,
				MaxWidth:     panelMaxW,
				DefaultWidth: galleryPanelDefaultW,
				PrefWidth:    &p.panelWidth,
				InvertDelta:  true,
				LeftX:        func(w float32) float32 { return availW - w - 4 },
				Recompute:    func() float32 { cur, _ := p.resolvedPanelWidth(availW); return cur },
				OnReset:      persistWidth,
				OnCommit:     persistWidth,
			})
		} else {
			p.panelResizer.Finish(persistWidth)
		}

		if showChrome || !leaving {
			var body ui.Element
			if narrow {
				body = ui.Column(c.Key("gallery-detail-layout")).Fill().AlignItems(ui.Stretch)
			} else {
				body = ui.Row(c.Key("gallery-detail-layout")).Fill().AlignItems(ui.Stretch)
			}
			body.Children(func() {
				p.buildGalleryDetailMain(c, pal, m, entry, at, len(order), step, closeAnimated, running, narrow, availW, availH, panelW, chromeAlpha, chromeOffsetY, leaving)
				if showChrome {
					p.buildGalleryDetailPanel(c, pal, m, entry, idx, narrow, availH, panelW, reduced, chromeAlpha, chromeOffsetY, leaving)
				}
			})
		}

		p.buildGalleryFlightLayer(c, entry.Record.MediaPath)
	})
}

func (p *Plugin) buildGalleryDetailMain(
	c *ui.Context, pal theme.Palette, m locales.Messages,
	entry domain.GalleryEntry, at, total int, step func(int), onClose func(),
	running, narrow bool, availW, availH, panelW, chromeAlpha, chromeOffsetY float32, leaving bool,
) {
	mainCol := ui.Column(c.Key("gallery-detail-main")).Grow(1).MinWidth(0).MinHeight(0)
	if narrow {
		mainCol.FillWidth()
	} else {
		mainCol.FillHeight()
	}
	mainCol.Children(func() {
		p.buildGalleryDetailTopBar(c, pal, m, at, total, step, onClose, chromeAlpha, chromeOffsetY, leaving)
		p.buildGalleryDetailStage(c, pal, m, entry, narrow, availW, availH, panelW, leaving)

		editRow := ui.Column(c.Key("gallery-edit-row")).FillWidth().AlignItems(ui.Center).Shrink(0)
		if narrow {
			editRow.Padding(12)
		} else {
			editRow.Padding(16, 32, 24, 32)
		}
		applyGalleryChromeMotion(editRow, chromeAlpha, chromeOffsetY, leaving)
		editRow.Children(func() { p.buildGalleryEditBar(c, pal, m, entry, running) })
	})
}

func (p *Plugin) buildGalleryDetailStage(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	narrow bool,
	availW, availH, panelW float32,
	leaving bool,
) {
	stage := ui.Box(c.Key("gallery-detail-stage")).Grow(1).FillWidth().MinHeight(0).Center()
	estW := availW
	if !narrow {
		estW = max(float32(0), availW-panelW)
	}
	estH := stage.Bounds().H
	if estH <= 0 {
		if narrow {
			estH = max(float32(120), availH-max(float32(180), availH*0.46)-44-68)
		} else {
			estH = max(float32(120), availH-44-84)
		}
	}
	padX := float32(40)
	if narrow {
		padX = 16
	}
	aspect := float32(1.0)
	if entry.IsDrawn() {
		aspect = domain.AspectOf(entry.Record.Width, entry.Record.Height, entry.Record.AspectRatio)
	} else if entry.Record.Width > 0 && entry.Record.Height > 0 {
		aspect = domain.AspectOf(entry.Record.Width, entry.Record.Height, "")
	}
	boxW, boxH := containStageBox(max(float32(0), estW-2*padX), max(float32(0), estH-24), aspect, entry.Record.Width)

	stage.Children(func() {
		if boxW <= 0 || boxH <= 0 {
			return
		}
		flying := leaving || p.detailMotion.flyingOpen()
		lightboxOwned := anim.LightboxOwnsSource(c, entry.Record.MediaPath)
		hideStatic := flying || lightboxOwned
		frameBg := pal.Card
		if hideStatic {
			frameBg = ui.Transparent
		}
		frame := ui.ButtonBase(c.Key("gallery-stage-frame-" + entry.Record.MediaPath)).
			Width(boxW).Height(boxH).Radius(pal.RCard).Background(frameBg).Clip().
			Cursor(ui.CursorZoomIn).Label(m.GalleryZoom())
		stageRect := frame.Bounds()
		if !leaving {
			frame.Draw(func(_ *ui.Painter, r ui.Rect) {
				p.detailMotion.stageRect = r
				if p.detailMotion.flyingOpen() {
					p.detailMotion.track.SetTarget(r, pal.RCard)
				}
			})
		}
		frame.Children(func() {
			if hideStatic {
				return
			}
			thumbBmp, _ := p.thumbBitmapState(entry.Record.MediaPath, galleryTileThumb)
			fullBmp, _ := p.fullBitmapState(entry.Record.MediaPath)
			if thumbBmp != nil {
				ui.Image(c, thumbBmp).Absolute().Fill().Fit(ui.Cover)
			}
			if fullBmp != nil {
				ui.Image(c, fullBmp).Absolute().Fill().Fit(ui.Cover)
			}
			if thumbBmp == nil && fullBmp == nil {
				ui.Box(c).Absolute().Fill().Center().Children(func() {
					ui.Icon(c, icons.Images).Size(28, 28).TextColor(pal.InkFaint)
				})
			}
		})
		if !leaving {
			frame.OnClick(func() { p.openGalleryLightboxFrom(entry, stageRect, pal.RCard) })
		}
	})
}

func (p *Plugin) buildGalleryDetailPanel(
	c *ui.Context, pal theme.Palette, m locales.Messages,
	entry domain.GalleryEntry, idx domain.GalleryIndex,
	narrow bool, availH, panelW float32, reduced bool, chromeAlpha, chromeOffsetY float32, leaving bool,
) {
	panel := ui.Column(c.Key("gallery-detail-panel")).Shrink(0).Background(pal.Shell)
	if narrow {
		panel.FillWidth().MaxHeight(max(float32(180), availH*0.46)).
			BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft)
	} else {
		panel.Width(panelW).FillHeight().BorderWidth(0, 0, 0, 1).BorderColor(pal.LineSoft)
	}
	applyGalleryChromeMotion(panel, chromeAlpha, chromeOffsetY, leaving)

	panel.Children(func() {
		layout.NativeScroll(c, pal, "gallery-detail-scroll", &p.detailScroll, layout.NativeScrollOptions{
			Reduced: reduced, TopInset: 4, BottomInset: 4,
		}, func() {
			ui.Column(c.Key("gallery-detail-panel-content")).FillWidth().
				Padding(16, 20, 32, 20).Gap(28).Children(func() {
				p.buildGallerySessionSection(c, pal, m, entry, idx)
				p.buildGalleryLineageSection(c, pal, m, entry, idx)
				if entry.IsDrawn() {
					p.buildGalleryPromptSection(c, pal, m, entry.Record)
					p.buildGalleryFactsSection(c, pal, m, entry.Record)
				}
			})
		})
	})
}

func (p *Plugin) buildGallerySessionSection(
	c *ui.Context,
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
	when := formatGalleryWhen(c, entry.Record.CreatedAt)
	if proj := p.liveProjectName(entry.Record); proj != "" {
		if when != "" {
			when += " · " + proj
		} else {
			when = proj
		}
	}

	ui.Column(c.Key("gallery-detail-session-sec")).FillWidth().Children(func() {
		sessBtn := ui.ButtonBase(c.Key("gallery-detail-session")).FillWidth().Justify(ui.Start).AlignItems(ui.Center).
			Label(sessTitle).Disabled(!hasDrawing)
		if hasDrawing {
			sessBtn.Cursor(ui.CursorPointer)
		}
		sessBtn.Children(func() {
			t := ui.Text(c, sessTitle).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).
				TextColor(pal.Ink).SingleLine()
			if hasDrawing && sessBtn.Hovered() {
				t.Underline()
			}
		})
		if hasDrawing {
			sessBtn.OnClick(func() { p.locateInTranscript(drawing.Record) })
		}
		if when != "" {
			ui.Text(c, when).Margin(4, 0, 0, 0).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine()
		}

		ui.Row(c.Key("gallery-detail-actions")).Margin(12, 0, 0, 0).Gap(6).AlignItems(ui.Center).Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key: "gallery-detail-locate", Label: m.GalleryLocateChat(), Icon: icons.ArrowUpRight, IconSize: 14,
				Size: action.SizeMD, Tone: action.ToneSoft, Disabled: !hasDrawing,
				OnClick: func() { p.locateInTranscript(drawing.Record) },
			})
			action.IconButton(c, pal, action.IconSpec{
				Key: "gallery-detail-save", Icon: icons.Download, Label: m.GallerySaveAs(),
				Size: theme.HeightMD, IconSize: 15, Tone: action.IconToneMuted,
				OnClick: func() { p.downloadRecordImage(m, entry.Record) },
			})
		})
	})
}

func (p *Plugin) buildGalleryPromptSection(c *ui.Context, pal theme.Palette, m locales.Messages, rec domain.Record) {
	copyLabel := m.GalleryCopyPrompt()
	if !p.copiedPromptUntil.IsZero() && c.Now().Before(p.copiedPromptUntil) {
		copyLabel = m.GalleryCopied()
	}

	ui.Column(c.Key("gallery-prompt-sec")).FillWidth().Children(func() {
		ui.Row(c.Key("gallery-prompt-head")).FillWidth().Justify(ui.SpaceBetween).
			AlignItems(ui.Center).Margin(0, 0, 8, 0).Children(func() {
			ui.Text(c, m.GalleryDetailPrompt()).FontSize(theme.FontSmall).
				FontWeight(theme.WeightMedium).TextColor(pal.InkMuted)
			action.CopyButton(c, pal, action.CopySpec{
				Key: "gallery-copy-prompt", Label: copyLabel, Tooltip: copyLabel,
				Text: rec.Prompt, Until: &p.copiedPromptUntil, Size: theme.HeightXS, IconSize: 13,
			})
		})
		ui.Text(c, rec.Prompt).FontSize(theme.FontControl).LineHeight(1.5).TextColor(pal.Ink).Selectable()
		if rev := strings.TrimSpace(rec.RevisedPrompt); rev != "" && rev != strings.TrimSpace(rec.Prompt) {
			ui.Text(c, m.GalleryRevisedPrefix()+rev).Margin(8, 0, 0, 0).
				FontSize(theme.FontSmall).LineHeight(1.45).TextColor(pal.InkMuted).Selectable()
		}
	})
}

func (p *Plugin) buildGalleryFactsSection(c *ui.Context, pal theme.Palette, m locales.Messages, rec domain.Record) {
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

	ui.Column(c.Key("gallery-facts-sec")).FillWidth().Children(func() {
		ui.Text(c, m.GalleryDetailParams()).FontSize(theme.FontSmall).
			FontWeight(theme.WeightMedium).TextColor(pal.InkMuted).Margin(0, 0, 8, 0)
		ui.Column(c.Key("gallery-detail-facts")).FillWidth().Gap(6).Children(func() {
			for _, f := range facts {
				if f[1] == "" {
					continue
				}
				ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
					ui.Text(c, f[0]).Width(56).Shrink(0).FontSize(theme.FontSmall).TextColor(pal.InkFaint).SingleLine()
					ui.Text(c, f[1]).Grow(1).MinWidth(0).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine()
				})
			}
		})
	})
}
