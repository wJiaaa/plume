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

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type cardLocalState struct {
	Live         bool
	MountedAt    time.Time
	FlashStartAt time.Time
	FlashKey     string
	LoadedAt     map[int]time.Time
}

// MatchToolCard 声明接管对话流中 image_generate 工具调用卡片的自绘。
func (p *Plugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return p != nil && p.enabled.Load() && req.ToolName == domain.ToolName
}

// MatchDeliveryRow 不接管投递行。
func (p *Plugin) MatchDeliveryRow(stateplugins.DeliveryRowReq) bool { return false }

// BuildDeliveryRow 为空实现。
func (p *Plugin) BuildDeliveryRow(*ui.Context, theme.Palette, locales.Messages, stateplugins.DeliveryRowReq) {
}

// BuildToolCard 根据进行中/错误/完成态渲染对应生图对话卡，共用根节点保持 live 显影连续性。
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	reduced := p.app != nil && p.app.ReduceMotion(c)
	root := ui.Column(c.Key("imggen-card-" + req.CallID)).FillWidth().Gap(8).AlignItems(ui.Start)
	st := ui.Local(root, "card-state", func() cardLocalState {
		return cardLocalState{
			Live:      !req.Done,
			MountedAt: c.Now(),
			LoadedAt:  map[int]time.Time{},
		}
	})

	root.Children(func() {
		if !req.Done {
			p.buildGeneratingCard(c, pal, m, req, st, reduced)
			return
		}
		var det domain.ToolOutputDetails
		if len(req.Details) > 0 {
			_ = json.Unmarshal(req.Details, &det)
		}
		if req.IsError || len(det.Records) == 0 {
			p.buildErrorOrFallbackCard(c, pal, m, req, det)
			return
		}
		p.buildCompletedCard(c, pal, m, req, det, st, reduced)
	})
}

func (p *Plugin) buildGeneratingCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq, st *cardLocalState, reduced bool) {
	info := parseRunningProgress(req, st.MountedAt)
	elapsedMs := max(0.0, float64(c.Now().Sub(info.StartedAt).Milliseconds()))
	expected := estimateExpectedMs(info.Model, info.Quality, info.Count, info.Edit)
	progress := estimateProgressAt(elapsedMs, expected)
	pct := int(math.Round(progress * 100))

	caption := stageLabelForProgress(m, progress)
	if info.Retrying {
		caption = m.ImgGenRetrying()
	}
	if !reduced {
		// 对齐 Electron useNow(running, 400)：百分比是读数而非逐帧节拍。
		c.After(400 * time.Millisecond)
	}

	buildCardCaption(c, pal, "imggen-cap-"+req.CallID, caption, reduced)
	tileW, tileH := cardCanvasDims(info.Ratio, cardRowMaxWidth(req.Width))

	ui.Row(c.Key("imggen-row-" + req.CallID)).FillWidth().Wrap().Gap(8).AlignItems(ui.Start).Children(func() {
		for idx := 0; idx < info.Count; idx++ {
			box := ui.Box(c.Key("imggen-canvas-" + req.CallID + "-" + strconv.Itoa(idx))).
				Height(tileH).Radius(pal.RCard).Clip().Label(m.ImgGenGenerating())
			// 在占位态先落定 glide-w 初始锚点，成图态宽度变化时无缝平滑过渡。
			box.Width(theme.AnimateToOrJump(box, "glide-w", tileW, ui.Animation{
				Duration: 300 * time.Millisecond,
				Ease:     theme.EasePlumeOut,
			}, true))
			box.Draw(func(painter *ui.Painter, r ui.Rect) {
				drawDotMatrixCanvas(painter, r, pal, pal.RCard, reduced)
			})
			if idx == info.Count-1 {
				pctText := fmt.Sprintf("%d%%", pct)
				box.Children(func() {
					shadowAlpha := float32(0.12 + 0.20*pal.DarkMix)
					ui.Box(c.Key("imggen-pct-"+req.CallID)).Absolute().Right(10).Bottom(10).
						Padding(2, 10).Radius(pal.RBtn).Background(pal.Float).
						Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, shadowAlpha)).PassThrough().Children(func() {
						ui.Text(c, pctText).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
							TextColor(pal.Ink).FontFeatures("tnum").SingleLine()
					})
				})
			}
		}
	})
}

func (p *Plugin) buildCompletedCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq, det domain.ToolOutputDetails, st *cardLocalState, reduced bool) {
	flashing, needScroll := p.checkCardFlash(c.Now(), req.CallID, det.Records)
	if flashing {
		flashKey := p.flashCallID + "|" + p.flashMedia + "|" + strconv.FormatInt(p.flashUntil.UnixNano(), 10)
		if st.FlashKey != flashKey {
			st.FlashKey = flashKey
			st.FlashStartAt = c.Now()
		}
	}

	if caption := formatCompletedCaption(m, det); caption != "" {
		buildCardCaption(c, pal, "imggen-cap-"+req.CallID, caption, reduced)
	}

	row := ui.Row(c.Key("imggen-row-" + req.CallID)).FillWidth().Wrap().Gap(8).AlignItems(ui.Start)
	if needScroll {
		row.ScrollIntoView()
	}

	maxW := cardRowMaxWidth(req.Width)
	fallbackRatio := parseRunningProgress(req, st.MountedAt).Ratio
	row.Children(func() {
		for i, rec := range det.Records {
			p.buildCompletedShot(c, pal, m, req.PaneID, req.CallID, i, det.Records, rec, fallbackRatio, maxW, st, flashing, reduced)
		}
	})
}

func (p *Plugin) buildCompletedShot(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	paneID, callID string,
	idx int,
	allRecs []domain.Record,
	rec domain.Record,
	fallbackRatio, maxW float32,
	st *cardLocalState,
	flashing, reduced bool,
) {
	ratio := recordAspectRatio(rec, fallbackRatio)
	targetW, targetH := cardCanvasDims(ratio, maxW)

	var bmp *ui.Bitmap
	var loading bool
	if p.shellHost.MediaThumbBitmapState != nil && strings.TrimSpace(rec.MediaPath) != "" {
		bmp, loading = p.shellHost.MediaThumbBitmapState(rec.MediaPath, 800)
	}
	loaded := bmp != nil
	failed := !loaded && !loading

	tile := ui.Box(c.Key("imggen-canvas-" + callID + "-" + strconv.Itoa(idx))).
		Height(targetH).Radius(pal.RCard).Clip()
	shownW := targetW
	if st.Live {
		shownW = theme.AnimateToOrJump(tile, "glide-w", targetW, ui.Animation{
			Duration: 300 * time.Millisecond,
			Ease:     theme.EasePlumeOut,
		}, reduced)
	}
	tile.Width(shownW)

	tile.Draw(func(painter *ui.Painter, r ui.Rect) {
		if !loaded && !failed {
			drawDotMatrixCanvas(painter, r, pal, pal.RCard, reduced)
		} else {
			painter.Fill(r, pal.Ink.Alpha(0.05), pal.RCard)
		}
	})
	if flashing {
		flashStart := st.FlashStartAt
		tile.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			elapsed := float64(painter.Now().Sub(flashStart).Milliseconds())
			drawCardFlashOutline(painter, r, pal, pal.RCard, elapsed, reduced)
		})
	}

	// 右键 5 项完整对齐旧版 Electron。
	tile.ContextMenu(func(menu *ui.Menu) {
		if menu.Item(m.ImgGenMenuOpenInTab()).Chosen() {
			p.openCardImageInTab(c, m, rec)
		}
		if menu.Item(m.ImgGenMenuAddToChat()).Chosen() {
			p.addCardImageToChat(m, rec)
		}
		if menu.Item(m.ImgGenMenuCopy()).Chosen() {
			p.copyRecordImage(c, m, rec)
		}
		menu.Separator()
		if menu.Item(cardRevealMenuLabel(m)).Chosen() {
			p.revealCardImageInFileManager(rec)
		}
		if menu.Item(m.ImgGenMenuDownload()).Chosen() {
			p.downloadRecordImage(m, rec)
		}
	})

	tileRect := tile.Bounds()
	hovered := tile.Hovered() || tile.FocusWithin()
	tile.Children(func() {
		if failed {
			ui.Row(c.Key("imggen-load-err-"+rec.ID)).Absolute().Fill().Center().Gap(8).Padding(0, 16).Children(func() {
				ui.Icon(c, icons.Image).Size(14, 14).TextColor(pal.InkMuted).Shrink(0)
				ui.Text(c, m.ImgGenLoadFailed()).FontSize(theme.FontControl).TextColor(pal.InkMuted).SingleLine()
			})
			return
		}

		openBtn := ui.ButtonBase(c.Key("imggen-open-" + rec.ID)).Absolute().Fill().
			Cursor(ui.CursorPointer).Label(m.ImgGenMenuView())
		openBtn.Children(func() {
			if !loaded || anim.LightboxOwnsSource(c, rec.MediaPath) {
				return
			}
			if st.LoadedAt == nil {
				st.LoadedAt = map[int]time.Time{}
			}
			firstLoaded, ok := st.LoadedAt[idx]
			if !ok {
				firstLoaded = c.Now()
				st.LoadedAt[idx] = firstLoaded
			}
			imgEl := ui.Image(c, bmp).Absolute().Fill().Fit(ui.Cover)
			elapsed := float64(c.Now().Sub(firstLoaded).Milliseconds())
			if st.Live {
				prog, active := revealEaseOut(elapsed, cardRevealDurMs, reduced)
				if active {
					imgEl.Opacity(prog)
					if sigma := 14 * (1 - prog); sigma > 0.2 {
						imgEl.Blur(sigma)
					}
					sc := 1 + 0.025*(1-prog)
					imgEl.Scale(sc, sc)
					c.AnimationFrame()
				}
			} else {
				op, active := revealEaseOut(elapsed, cardFadeDurMs, reduced)
				if active {
					imgEl.Opacity(op)
					c.AnimationFrame()
				}
			}
		})
		openBtn.OnClick(func() { p.openCardLightboxFor(c, paneID, m, allRecs, idx, tileRect, pal.RCard) })

		if loaded && hovered {
			buildCardHoverActionBar(c, pal, m, rec, func() {
				p.editCardImageWithAnnotate(m, rec)
			}, func() {
				p.downloadRecordImage(m, rec)
			})
		}
	})
}

func buildCardHoverActionBar(c *ui.Context, pal theme.Palette, m locales.Messages, rec domain.Record, onEdit, onDownload func()) {
	ui.Row(c.Key("imggen-hover-acts-" + rec.ID)).Absolute().Left(10).Right(10).Bottom(10).
		AlignItems(ui.End).Justify(ui.SpaceBetween).PassThrough().Children(func() {
		editBtn := ui.ButtonBase(c.Key("imggen-h-edit-"+rec.ID)).Height(32).Padding(0, 12).
			Radius(pal.RBtn).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ImgGenEditBtn())
		editBg := ui.RGBA(0, 0, 0, 0.42)
		if editBtn.Hovered() {
			editBg = ui.RGBA(0, 0, 0, 0.58)
		}
		pal.Hover(editBtn.Background(editBg))
		editBtn.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, icons.Pencil).Size(14, 14).TextColor(ui.RGBA(255, 255, 255, 0.96))
				ui.Text(c, m.ImgGenEditBtn()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
					TextColor(ui.RGBA(255, 255, 255, 0.96)).SingleLine()
			})
		})
		editBtn.OnClick(onEdit)

		dlBtn := ui.ButtonBase(c.Key("imggen-h-dl-"+rec.ID)).Size(32, 32).
			Radius(pal.RBtn).Center().Cursor(ui.CursorPointer).
			Label(m.ImgGenDownloadBtn()).Tooltip(m.ImgGenDownloadBtn())
		dlBg := ui.RGBA(0, 0, 0, 0.42)
		if dlBtn.Hovered() {
			dlBg = ui.RGBA(0, 0, 0, 0.58)
		}
		pal.Hover(dlBtn.Background(dlBg))
		dlBtn.Children(func() {
			ui.Icon(c, icons.Download).Size(15, 15).TextColor(ui.RGBA(255, 255, 255, 0.96))
		})
		dlBtn.OnClick(onDownload)
	})
}

func (p *Plugin) buildErrorOrFallbackCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq, det domain.ToolOutputDetails) {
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

	ui.Row(c.Key("imggen-err-"+req.CallID)).MaxWidth(420).Padding(10, 12).Gap(10).
		Radius(pal.RCard).Background(pal.Card.Alpha(0.30)).Border(1, pal.Line).
		AlignItems(ui.Start).Children(func() {
		ui.Box(c).Padding(2, 0, 0, 0).Shrink(0).Children(func() {
			ui.Icon(c, icons.Image).Size(16, 16).TextColor(pal.InkFaint)
		})
		ui.Column(c).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(theme.FontBody).TextColor(pal.Ink)
			if note != "" {
				line := ui.Text(c, note).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.InkFaint)
				if detail != "" {
					line.Tooltip(detail)
				}
			}
		})
	})
}

func buildCardCaption(c *ui.Context, pal theme.Palette, key, text string, reduced bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	anim.PlumeRollText(c, key, text, text, theme.FontControl, pal.InkMuted, pal.InkMuted, pal.Shell, false, reduced)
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
