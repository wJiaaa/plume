// card.go 实现 ChatCardContributor：
// 渲染 image_generate 对话流卡片（流光比例占位进度卡、悬停编辑与下载、右键 5 项、错误卡与定位闪烁）。
package image

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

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
func (p *Plugin) BuildDeliveryRow(*ui.Context, theme.Palette, locales.Messages, stateplugins.DeliveryRowReq) {
}

// BuildToolCard 根据进行中/错误/完成态渲染对应生图对话卡，并处理画廊跳回时的定位滚动与闪烁。
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if !req.Done {
		p.buildGeneratingPlaceholderCard(c, pal, m, req)
		return
	}
	if req.IsError {
		p.buildImageErrorCard(c, pal, m, req)
		return
	}
	var det domain.ToolOutputDetails
	if len(req.Details) > 0 {
		_ = json.Unmarshal(req.Details, &det)
	}
	if len(det.Records) == 0 {
		p.buildImageErrorCard(c, pal, m, req)
		return
	}
	p.buildCompletedGalleryCard(c, pal, m, req, det)
}

func (p *Plugin) buildGeneratingPlaceholderCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	ratio, count := parseProgressAspectAndCount(req)
	cardW := min(float32(340), max(float32(220), req.Width*0.6))
	cardH := min(float32(340), max(float32(140), cardW/ratio))
	reduced := p.app != nil && p.app.ReduceMotion(c)

	label := m.ImgGenGenerating()
	if count > 1 {
		label = m.ImgGenGeneratingCount(count)
	}

	holder := ui.Box(c.Key("imggen-prog-"+req.CallID)).Width(cardW).Height(cardH).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.Line).Clip().Center()
	holder.Draw(func(painter *ui.Painter, r ui.Rect) {
		painter.Fill(r, pal.Card, pal.RCard)
		if reduced {
			return
		}
		// 流光扫掠波段：低饱和主题强调色光带，60fps 纯重绘不重建视图树。
		t := float64(painter.Now().UnixMilli()%1800) / 1800.0
		sweepX := r.X - r.W*0.45 + float32(t)*(r.W*1.9)
		bandW := r.W * 0.45
		shimmerCol := pal.Accent.Alpha(0.11 + 0.05*pal.DarkMix)
		painter.Clip(r, pal.RCard, func() {
			painter.FillGradient(
				ui.Rect{X: sweepX, Y: r.Y, W: bandW, H: r.H},
				ui.LinearGradient{From: ui.Transparent, To: shimmerCol, Angle: 110, Oklab: true},
				0,
			)
		})
		painter.AnimationFrame()
	})
	holder.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(6, 12).Radius(pal.RBtn).
			Background(pal.Float.Alpha(0.82)).Border(1, pal.LineSoft).Children(func() {
			ui.Icon(c, icons.Sparkles).Size(14, 14).TextColor(pal.Accent)
			ui.Text(c, label).FontSize(theme.FontCaption).TextColor(pal.InkMuted).SingleLine()
		})
	})
}

func (p *Plugin) buildImageErrorCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	msg := strings.TrimSpace(req.Result)
	if len(req.Details) > 0 {
		var det domain.ToolOutputDetails
		if json.Unmarshal(req.Details, &det) == nil && strings.TrimSpace(det.Error) != "" {
			msg = strings.TrimSpace(det.Error)
		}
	}
	if msg == "" {
		msg = m.ImgGenFailedTitle()
	}
	ui.Row(c.Key("imggen-err-"+req.CallID)).FillWidth().MaxWidth(520).Padding(10, 12).Gap(10).
		Radius(pal.RCard).Background(pal.Danger.Alpha(0.08)).Border(1, pal.Danger.Alpha(0.32)).
		AlignItems(ui.Start).Children(func() {
		ui.Icon(c, icons.CircleAlert).Size(16, 16).TextColor(pal.Danger).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, m.ImgGenFailedTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).TextColor(pal.Danger)
			ui.Text(c, msg).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.InkMuted)
		})
	})
}

func (p *Plugin) buildCompletedGalleryCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq, det domain.ToolOutputDetails) {
	flashing, needScroll := p.checkCardFlash(c.Now(), req.CallID, det.Records)
	wrap := ui.Row(c.Key("imggen-done-" + req.CallID)).FillWidth().Wrap().Gap(10).AlignItems(ui.Start)
	if needScroll {
		wrap.ScrollIntoView()
	}
	if flashing {
		phase := float32(0.5 + 0.5*math.Sin(float64(c.Now().UnixMilli())/140.0))
		wrap.Padding(4).Radius(pal.RCard+2).Border(2, pal.Accent.Alpha(0.35+0.55*phase))
		c.AnimationFrame()
	}
	wrap.Children(func() {
		tileW := float32(300)
		if len(det.Records) > 1 {
			tileW = 210
		}
		for i, rec := range det.Records {
			r := rec
			p.buildSingleGeneratedTile(c, pal, m, req.CallID, i, tileW, r)
		}
	})
}

func (p *Plugin) buildSingleGeneratedTile(c *ui.Context, pal theme.Palette, m locales.Messages, callID string, idx int, tileW float32, rec domain.Record) {
	ratio := aspectRatioFloat(rec.AspectRatio, rec.Width, rec.Height)
	tileH := min(float32(340), max(float32(130), tileW/ratio))

	tile := ui.Box(c.Key("imggen-tile-"+callID+"-"+strconv.Itoa(idx))).Width(tileW).Height(tileH).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.Line).Clip()
	hovered := tile.Hovered() || tile.FocusWithin()

	// 右键菜单 5 项：查看大图 / 复制图片 / 下载图片 / 基于此图继续编辑 / 在画廊中查看
	tile.ContextMenu(func(menu *ui.Menu) {
		if menu.Item(m.ImgGenMenuView()).Chosen() {
			p.openLightboxForRecord(rec)
		}
		if menu.Item(m.ImgGenMenuCopy()).Chosen() {
			p.copyRecordImage(c, m, rec)
		}
		if menu.Item(m.ImgGenMenuDownload()).Chosen() {
			p.downloadRecordImage(m, rec)
		}
		menu.Separator()
		if menu.Item(m.ImgGenMenuEdit()).Chosen() {
			p.sendEditDraftToSession(m, rec, "")
		}
		if menu.Item(m.ImgGenMenuGallery()).Chosen() {
			p.openInGallery(rec)
		}
	})

	tile.Children(func() {
		clickArea := ui.ButtonBase(c.Key("imggen-open-" + rec.ID)).Absolute().Fill().
			Cursor(ui.CursorPointer).Label(m.ImgGenMenuView())
		clickArea.Children(func() {
			var bmp *ui.Bitmap
			if p.app != nil && p.app.Bus.MediaThumbBitmapState != nil {
				bmp, _ = p.app.Bus.MediaThumbBitmapState(rec.MediaPath, 800)
			}
			if bmp != nil {
				ui.Image(c, bmp).Absolute().Fill().Fit(ui.Cover)
			} else {
				ui.Box(c).Absolute().Fill().Center().Children(func() {
					ui.Icon(c, icons.FileImage).Size(24, 24).TextColor(pal.InkFaint)
				})
			}
		})
		clickArea.OnClick(func() { p.openLightboxForRecord(rec) })

		// 悬停右上角快捷按钮：编辑 + 下载
		if hovered {
			ui.Row(c.Key("imggen-hover-acts-"+rec.ID)).Absolute().Top(8).Right(8).Gap(4).
				Padding(3).Radius(pal.RBtn).Background(ui.RGBA(18, 18, 20, 0.72)).
				Border(1, ui.RGBA(255, 255, 255, 0.14)).Children(func() {
				hoverOverlayBtn(c, pal, "imggen-h-edit-"+rec.ID, icons.Pencil, m.ImgGenHoverEdit(), func() {
					p.sendEditDraftToSession(m, rec, "")
				})
				hoverOverlayBtn(c, pal, "imggen-h-dl-"+rec.ID, icons.Download, m.ImgGenHoverDownload(), func() {
					p.downloadRecordImage(m, rec)
				})
			})
		}
	})
}

func hoverOverlayBtn(c *ui.Context, pal theme.Palette, key string, ic *ui.SVG, tip string, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(26, 26).Radius(pal.RBtn).Center().
		Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)
	bg := ui.Transparent
	if btn.Hovered() {
		bg = ui.RGBA(255, 255, 255, 0.18)
	}
	pal.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Icon(c, ic).Size(13, 13).TextColor(ui.RGB(255, 255, 255))
	})
	btn.OnClick(onClick)
}

func (p *Plugin) checkCardFlash(now time.Time, callID string, recs []domain.Record) (flashing, needScroll bool) {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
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

func parseProgressAspectAndCount(req stateplugins.ToolCardReq) (ratio float32, count int) {
	count = 1
	ratioStr := ""
	if strings.TrimSpace(req.Partial) != "" {
		var prog domain.ProgressPayload
		if json.Unmarshal([]byte(req.Partial), &prog) == nil {
			ratioStr = prog.AspectRatio
			if prog.Count > 0 {
				count = prog.Count
			}
		}
	}
	if ratioStr == "" && len(req.Input) > 0 {
		var args struct {
			AspectRatio string `json:"aspect_ratio"`
			Count       int    `json:"count"`
		}
		if json.Unmarshal(req.Input, &args) == nil {
			ratioStr = args.AspectRatio
			if args.Count > 0 {
				count = args.Count
			}
		}
	}
	return aspectRatioFloat(ratioStr, 0, 0), count
}

func aspectRatioFloat(ratio string, w, h int) float32 {
	if w > 0 && h > 0 {
		return min(float32(2.4), max(float32(0.45), float32(w)/float32(h)))
	}
	parts := strings.Split(strings.TrimSpace(ratio), ":")
	if len(parts) == 2 {
		a, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		b, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		if err1 == nil && err2 == nil && a > 0 && b > 0 {
			return min(float32(2.4), max(float32(0.45), float32(a/b)))
		}
	}
	return 1.0
}
