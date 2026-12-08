// card.go 实现 ChatCardContributor：
// 对齐旧版 Electron ImageCard.tsx 与 image.css：240px 定高多块占位、双层流动点阵与估算百分比、
// 顶部滚动阶段/模型尺寸标题、650ms 模糊显影过渡、底部两端毛玻璃悬停条、右键 5 项、中性分类错误卡与框外无抖动闪烁。
package image

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// MatchToolCard 声明接管对话流中 image_generate 工具调用卡片的自绘。
func (p *Plugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return p != nil && p.enabled.Load() && req.ToolName == domain.ToolName
}

// MatchDeliveryRow 不接管投递行。
func (p *Plugin) MatchDeliveryRow(stateplugins.DeliveryRowReq) bool { return false }

// BuildDeliveryRow 为空实现。
func (p *Plugin) BuildDeliveryRow(theme.Palette, locales.Messages, stateplugins.DeliveryRowReq) {}

// BuildToolCard 根据进行中/错误/完成态渲染对应生图对话卡。
func (p *Plugin) BuildToolCard(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	c := ui.Current()
	p.ensureUISignals()
	p.uiMounted.Store(true)
	reduced := p.reduceMotion()
	mountedAt := c.Now()

	ui.Column().Key("imggen-card-"+req.CallID).Style(
		s.Width(s.Fill), s.Gap(8), s.Align(s.Start),
	).Children(func() {
		if !req.Done {
			p.buildGeneratingCard(pal, m, req, mountedAt, reduced)
			return
		}
		var det domain.ToolOutputDetails
		if len(req.Details) > 0 {
			_ = json.Unmarshal(req.Details, &det)
		}
		if req.IsError || len(det.Records) == 0 {
			p.buildErrorOrFallbackCard(pal, m, req, det)
			return
		}
		p.buildCompletedCard(pal, m, req, det, mountedAt, reduced)
	})
}

func (p *Plugin) buildGeneratingCard(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq, mountedAt time.Time, reduced bool) {
	c := ui.Current()
	info := parseRunningProgress(req, mountedAt)
	expected := estimateExpectedMs(info.Model, info.Quality, info.Count, info.Edit)

	nowSig := ui.NewSignal(c.Now())
	if !reduced {
		// 对齐 Electron useNow(running, 400)：百分比是读数而非逐帧节拍。
		var cancel func()
		var schedule func()
		schedule = func() {
			cancel = c.After(400*time.Millisecond, func() {
				nowSig.Set(c.Now())
				schedule()
			})
		}
		schedule()
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
	}

	progressOf := func() float64 {
		elapsedMs := max(0.0, float64(nowSig.Get().Sub(info.StartedAt).Milliseconds()))
		return estimateProgressAt(elapsedMs, expected)
	}
	captionFn := func() string {
		if info.Retrying {
			return m.ImgGenRetrying()
		}
		return stageLabelForProgress(m, progressOf())
	}
	anim.PlumeRollText("imggen-cap-"+req.CallID, captionFn, captionFn, theme.FontControl, pal.InkMuted, pal.InkMuted, false, reduced)

	tileW, tileH := cardCanvasDims(info.Ratio, cardRowMaxWidth(req.Width))
	ui.Row().Key("imggen-row-"+req.CallID).Style(
		s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Start),
	).Children(func() {
		for idx := 0; idx < info.Count; idx++ {
			box := ui.Box().Key("imggen-canvas-"+req.CallID+"-"+strconv.Itoa(idx)).
				Label(m.ImgGenGenerating()).
				Style(s.Width(tileW), s.Height(tileH), s.Radius(pal.RCard), s.Overflow(s.Clip))
			box.Draw(func(painter *ui.Painter, r ui.Rect) {
				drawDotMatrixCanvas(painter, r, pal, pal.RCard, reduced)
			})
			if idx == info.Count-1 {
				box.Children(func() {
					shadowAlpha := float32(0.12 + 0.20*pal.DarkMix)
					ui.Box().Key("imggen-pct-"+req.CallID).Style(
						s.Position(s.Absolute), s.Right(10), s.Bottom(10),
						s.Padding(2, 10), s.Radius(pal.RBtn), s.Background(pal.Float),
						s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, shadowAlpha)}),
					).IgnoreInput(true).Children(func() {
						ui.Text(func() string {
							return fmt.Sprintf("%d%%", int(math.Round(progressOf()*100)))
						}).Style(
							s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
							s.TextColor(pal.Ink), s.FontFeatures("tnum"), s.SingleLine(true),
						)
					})
				})
			}
		}
	})
}

func (p *Plugin) buildCompletedCard(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq, det domain.ToolOutputDetails, mountedAt time.Time, reduced bool) {
	c := ui.Current()
	if caption := formatCompletedCaption(m, det); caption != "" {
		buildCardCaption(pal, "imggen-cap-"+req.CallID, caption, reduced)
	}

	var row ui.Element
	row = ui.Row().Key("imggen-row-"+req.CallID).Ref(&row).Style(
		s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Start),
	)

	var flashStartAt time.Time
	var flashKey string
	flashActive := false
	refreshFlash := func() bool {
		flashing, needScroll := p.checkCardFlash(c.Now(), req.CallID, det.Records)
		if flashing {
			nextKey := p.flashCallID + "|" + p.flashMedia + "|" + strconv.FormatInt(p.flashUntil.UnixNano(), 10)
			if flashKey != nextKey {
				flashKey = nextKey
				flashStartAt = c.Now()
			}
		}
		flashActive = flashing
		if needScroll && row.Valid() {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
		return flashing
	}
	refreshFlash()

	maxW := cardRowMaxWidth(req.Width)
	fallbackRatio := parseRunningProgress(req, mountedAt).Ratio
	tiles := make([]ui.Element, 0, len(det.Records))
	row.Children(func() {
		for i, rec := range det.Records {
			tEl := p.buildCompletedShot(pal, m, req.PaneID, req.CallID, i, det.Records, rec, fallbackRatio, maxW, &flashActive, &flashStartAt, reduced)
			tiles = append(tiles, tEl)
		}
	})

	ui.Effect(func() {
		_ = p.watchUI()
		if refreshFlash() {
			for _, tEl := range tiles {
				if tEl.Valid() {
					tEl.Repaint()
				}
			}
		}
	})
}

func (p *Plugin) buildCompletedShot(
	pal theme.Palette,
	m locales.Messages,
	paneID, callID string,
	idx int,
	allRecs []domain.Record,
	rec domain.Record,
	fallbackRatio, maxW float32,
	flashActive *bool,
	flashStartAt *time.Time,
	reduced bool,
) ui.Element {
	ratio := recordAspectRatio(rec, fallbackRatio)
	targetW, targetH := cardCanvasDims(ratio, maxW)

	var bmp *ui.Bitmap
	var loading bool
	if p.shellHost.MediaThumbBitmapState != nil && strings.TrimSpace(rec.MediaPath) != "" {
		bmp, loading = p.shellHost.MediaThumbBitmapState(rec.MediaPath, 800)
	}
	loaded := bmp != nil
	failed := !loaded && !loading

	hoveredSig := ui.NewSignal(false)
	var tile ui.Element
	tile = ui.Box().Key("imggen-canvas-"+callID+"-"+strconv.Itoa(idx)).Ref(&tile).Style(
		s.Width(targetW), s.Height(targetH), s.Radius(pal.RCard), s.Overflow(s.Clip),
	).OnHover(hoveredSig.Set)

	tile.Draw(func(painter *ui.Painter, r ui.Rect) {
		if !loaded && !failed {
			drawDotMatrixCanvas(painter, r, pal, pal.RCard, reduced)
		} else {
			painter.Fill(r, pal.Ink.Alpha(0.05), pal.RCard)
		}
	})
	tile.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if !*flashActive {
			return
		}
		elapsed := float64(painter.Now().Sub(*flashStartAt).Milliseconds())
		drawCardFlashOutline(painter, r, pal, pal.RCard, elapsed, reduced)
	})

	// 右键 5 项完整对齐旧版 Electron。
	tile.ContextMenu(func(menu *ui.Menu) {
		menu.Item(m.ImgGenMenuOpenInTab()).OnClick(func() {
			p.openCardImageInTab(m, rec)
		})
		menu.Item(m.ImgGenMenuAddToChat()).OnClick(func() {
			p.addCardImageToChat(m, rec)
		})
		menu.Item(m.ImgGenMenuCopy()).OnClick(func() {
			p.copyRecordImage(m, rec)
		})
		menu.Separator()
		menu.Item(cardRevealMenuLabel(m)).OnClick(func() {
			p.revealCardImageInFileManager(rec)
		})
		menu.Item(m.ImgGenMenuDownload()).OnClick(func() {
			p.downloadRecordImage(m, rec)
		})
	})

	tile.Children(func() {
		if failed {
			ui.Row().Key("imggen-load-err-"+rec.ID).Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(0, 16),
			).Children(func() {
				ui.Icon(icons.Image).Style(s.Width(14), s.Height(14), s.TextColor(pal.InkMuted), s.NoShrink(true))
				ui.Text(m.ImgGenLoadFailed()).Style(s.FontSize(theme.FontControl), s.TextColor(pal.InkMuted), s.SingleLine(true))
			})
			return
		}

		openBtn := ui.ButtonBase().Key("imggen-open-"+rec.ID).
			Label(m.ImgGenMenuView()).
			Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Cursor(s.CursorPointer),
			)
		c := ui.Current()
		openBtn.Children(func() {
			if !loaded {
				return
			}
			ui.Show(func() bool { return !anim.LightboxOwnsSource(c, rec.MediaPath) }, func() {
				imgEl := ui.Image(bmp).Fit(ui.Cover)
				attrs := []s.Attr{s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0)}
				if !reduced {
					reveal := ui.NewAnimated(0, ui.Animation{
						Duration:  time.Duration(cardFadeDurMs) * time.Millisecond,
						Ease:      theme.EasePlumeOut,
						NonMotion: true,
					})
					cancelReveal := ui.Current().After(0, func() { reveal.Set(1) })
					ui.OnCleanup(cancelReveal)
					attrs = append(attrs, ui.LiveOpacity(reveal))
				}
				imgEl.Style(attrs...)
			})
		})
		openBtn.OnClick(func() { p.openCardLightboxFor(paneID, m, allRecs, idx, tile.Bounds(), pal.RCard) })

		ui.Show(func() bool {
			return loaded && (hoveredSig.Get() || tile.FocusWithin())
		}, func() {
			buildCardHoverActionBar(pal, m, rec, reduced, func() {
				p.editCardImageWithAnnotate(m, rec)
			}, func() {
				p.downloadRecordImage(m, rec)
			})
		})
	})
	return tile
}

func (p *Plugin) buildErrorOrFallbackCard(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq, det domain.ToolOutputDetails) {
	if det.ErrorInfo == nil && req.BuildFallback != nil {
		req.BuildFallback()
		return
	}
	model := strings.TrimSpace(det.ModelName)
	if model == "" {
		model = strings.TrimSpace(det.Model)
	}
	title := m.ImgGenFailedTitle()
	note := strings.TrimSpace(det.Error)
	if note == "" {
		note = strings.TrimSpace(req.Result)
	}
	detail := ""
	if info := det.ErrorInfo; info != nil {
		note = strings.TrimSpace(info.Summary)
		detail = strings.TrimSpace(info.Detail)
		switch info.Hint {
		case domain.ErrorHintBilling:
			title = m.ImgGenQuotaSpent(model)
			if info.RetryAfterMs > 0 {
				note = m.ImgGenResetsIn(formatRetrySpan(info.RetryAfterMs))
			} else {
				note = ""
			}
		case domain.ErrorHintKey:
			title = m.ImgGenNotAllowed(model)
			note = m.ImgGenNotAllowedHint()
		case domain.ErrorHintBlocked:
			title = m.ImgGenRefused()
			note = m.ImgGenRefusedHint()
		}
	}

	ui.Row().Key("imggen-err-"+req.CallID).Style(
		s.MaxWidth(420), s.Padding(10, 12), s.Gap(10),
		s.Radius(pal.RCard), s.Background(pal.Card.Alpha(0.30)),
		s.BorderWidth(1), s.BorderColor(pal.Line), s.Align(s.Start),
	).Children(func() {
		ui.Box().Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() {
			ui.Icon(icons.Image).Style(s.Width(16), s.Height(16), s.TextColor(pal.InkFaint))
		})
		ui.Column().Style(s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontBody), s.TextColor(pal.Ink))
			if note != "" {
				line := ui.Text(note).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.InkFaint),
				)
				if detail != "" {
					line.Tooltip(detail)
				}
			}
		})
	})
}

func buildCardCaption(pal theme.Palette, key, text string, reduced bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	anim.PlumeRollText(key, text, text, theme.FontControl, pal.InkMuted, pal.InkMuted, false, reduced)
}

func (p *Plugin) checkCardFlash(now time.Time, callID string, recs []domain.Record) (flashing, needScroll bool) {
	if p.flashUntil.IsZero() || now.After(p.flashUntil) {
		return false, false
	}
	matched := p.flashCallID != "" && callID == p.flashCallID
	if !matched && p.flashMedia != "" {
		for _, r := range recs {
			if r.MediaPath == p.flashMedia {
				matched = true
				break
			}
		}
	}
	if !matched {
		return false, false
	}
	if p.scrolledCall != callID {
		p.scrolledCall = callID
		needScroll = true
	}
	return true, needScroll
}
