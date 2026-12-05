// gallery.go 实现 RailPageContributor：
// 在活动栏注册独立「画廊」主舞台页，按天倒序汇总非子会话生图作品，
// 支持详情谱系链路浏览、页内改图草稿回送、停止所属会话当前轮与跳回转录定位闪烁。
package image

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// RailPages 向左侧活动栏注册「画廊」顶层页面入口。
func (p *Plugin) RailPages(m locales.Messages) []stateplugins.RailPageSpec {
	if p == nil || !p.enabled.Load() {
		return nil
	}
	p.syncHostSnapshotOnUI()
	return []stateplugins.RailPageSpec{{
		ID:      galleryRailPageID,
		Title:   m.GalleryPageTitle(),
		Tooltip: m.GalleryPageTooltip(),
		Icon:    icons.FileImage,
		Order:   40,
	}}
}

// BuildRailPage 渲染画廊主舞台（左：按天分组画廊网格，右：选中作品详情与衍生谱系抽屉）。
func (p *Plugin) BuildRailPage(c *ui.Context, pal theme.Palette, m locales.Messages, pageID string, width, _ float32) {
	if pageID != galleryRailPageID || !p.enabled.Load() {
		return
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)

	p.uiMu.Lock()
	query := p.searchQuery
	selectedID := p.selectedID
	p.uiMu.Unlock()

	st := p.Store()
	groups := st.ListTopLevelByDay(query)
	total := 0
	for _, g := range groups {
		total += len(g.Records)
	}

	var selectedRec domain.Record
	hasSelected := false
	if selectedID != "" {
		selectedRec, hasSelected = st.Get(selectedID)
	}

	ui.Row(c.Key("gallery-root")).Fill().AlignItems(ui.Stretch).Children(func() {
		// 左侧主画廊列表区
		ui.Column(c.Key("gallery-main")).Grow(1).MinWidth(0).FillHeight().Children(func() {
			p.buildGalleryHeader(c, pal, m, total)

			if len(groups) == 0 {
				ui.Column(c.Key("gallery-empty")).Grow(1).FillWidth().Center().Padding(32).Gap(10).Children(func() {
					ui.Icon(c, icons.FileImage).Size(32, 32).TextColor(pal.InkFaint)
					ui.Text(c, m.GalleryEmptyTitle()).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
					ui.Text(c, m.GalleryEmptyBody()).FontSize(theme.FontControl).LineHeight(1.5).TextColor(pal.InkMuted).MaxWidth(420)
				})
				return
			}

			gridW := width
			if hasSelected && width > 780 {
				gridW -= 340
			}
			cols := max(2, min(5, int((gridW-48)/190)))

			anim.NativeScroll(c, pal, "gallery-scroll", &p.galleryScroll, anim.NativeScrollOptions{
				Reduced:     reduced,
				TopInset:    6,
				BottomInset: 6,
			}, func() {
				ui.Column(c.Key("gallery-days")).FillWidth().Padding(16, 24, 32, 24).Gap(22).Children(func() {
					for _, grp := range groups {
						g := grp
						ui.Column(c.Key("gallery-day-" + g.Day)).FillWidth().Gap(10).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
								ui.Text(c, g.Day).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
								ui.Text(c, m.GalleryCountLabel(len(g.Records))).FontSize(theme.FontCaption).TextColor(pal.InkFaint)
							})
							for start := 0; start < len(g.Records); start += cols {
								ui.Row(c.Key(fmt.Sprintf("gday-%s-r-%d", g.Day, start))).FillWidth().Gap(12).Children(func() {
									for col := 0; col < cols; col++ {
										idx := start + col
										if idx < len(g.Records) {
											p.buildGalleryGridCard(c, pal, m, g.Records[idx], hasSelected && g.Records[idx].ID == selectedRec.ID)
										} else {
											ui.Box(c).Grow(1).MinWidth(0)
										}
									}
								})
							}
						})
					}
				})
			})
		})

		// 右侧作品详情、衍生谱系与页内改图抽屉
		if hasSelected {
			p.buildGalleryDetailPane(c, pal, m, selectedRec, reduced)
		}
	})
}

func (p *Plugin) buildGalleryHeader(c *ui.Context, pal theme.Palette, m locales.Messages, total int) {
	ui.Row(c.Key("gallery-header")).FillWidth().Height(52).Padding(0, 24).Gap(12).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(pal.Line).Shrink(0).Children(func() {
		ui.Icon(c, icons.FileImage).Size(17, 17).TextColor(pal.InkMuted)
		ui.Text(c, m.GalleryPageTitle()).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
		ui.Text(c, m.GalleryCountLabel(total)).FontSize(theme.FontCaption).TextColor(pal.InkFaint)
		ui.Spacer(c)

		p.uiMu.Lock()
		q := p.searchQuery
		p.uiMu.Unlock()
		inp := ui.TextInput(c.Key("gallery-search"), &q).Width(220).Height(30).Padding(0, 10).
			Radius(pal.RBtn).Background(pal.Input).Border(1, pal.Line).TextColor(pal.Ink).
			FontSize(theme.FontCaption).Placeholder(m.GallerySearchPlaceholder())
		if inp.Changed() {
			p.uiMu.Lock()
			p.searchQuery = q
			p.uiMu.Unlock()
		}
	})
}

func (p *Plugin) buildGalleryGridCard(c *ui.Context, pal theme.Palette, m locales.Messages, rec domain.Record, selected bool) {
	card := ui.ButtonBase(c.Key("gcard-" + rec.ID)).Grow(1).MinWidth(0).Radius(pal.RCard).
		Background(pal.Card).Clip().Cursor(ui.CursorPointer).Label(rec.Prompt)
	borderCol := pal.Line
	if selected || card.Hovered() {
		borderCol = pal.Accent
	}
	pal.Hover(card.Border(1, borderCol))
	card.Children(func() {
		ui.Column(c).FillWidth().Children(func() {
			ui.Box(c).FillWidth().Height(148).Background(pal.Elevated).Clip().Center().Children(func() {
				var bmp *ui.Bitmap
				if p.app != nil && p.app.Bus.MediaThumbBitmapState != nil {
					bmp, _ = p.app.Bus.MediaThumbBitmapState(rec.MediaPath, 800)
				}
				if bmp != nil {
					ui.Image(c, bmp).Absolute().Fill().Fit(ui.Cover)
				} else {
					ui.Icon(c, icons.FileImage).Size(22, 22).TextColor(pal.InkFaint)
				}
			})
			ui.Column(c).FillWidth().Padding(8, 10).Gap(2).Children(func() {
				ui.Text(c, rec.Prompt).FontSize(theme.FontCaption).TextColor(pal.Ink).SingleLine()
				ui.Text(c, rec.Model).FontSize(11).TextColor(pal.InkFaint).SingleLine()
			})
		})
	})
	card.OnClick(func() {
		p.uiMu.Lock()
		p.selectedID = rec.ID
		p.editDraft = ""
		p.uiMu.Unlock()
	})
}

func (p *Plugin) buildGalleryDetailPane(c *ui.Context, pal theme.Palette, m locales.Messages, rec domain.Record, reduced bool) {
	ancestors, children := p.Store().Lineage(rec.ID)
	sessRunning := p.isSessionRunning(rec.SessionID)

	ui.Column(c.Key("gallery-detail")).Width(340).Shrink(0).FillHeight().Background(pal.Sidebar).
		BorderWidth(0, 0, 0, 1).BorderColor(pal.Line).Children(func() {
		// 详情顶栏
		ui.Row(c.Key("gallery-detail-head")).FillWidth().Height(48).Padding(0, 14).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.Line).Shrink(0).Children(func() {
			ui.Text(c, m.GalleryDetailTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
			ui.Spacer(c)
			closeBtn := ui.ButtonBase(c.Key("gallery-detail-close")).Size(26, 26).Radius(pal.RBtn).Center().
				Cursor(ui.CursorPointer).Label(m.GalleryCloseDetail())
			if closeBtn.Hovered() {
				pal.Hover(closeBtn.Background(pal.CardHover))
			}
			closeBtn.Children(func() {
				ui.Icon(c, icons.Close).Size(14, 14).TextColor(pal.InkMuted)
			})
			closeBtn.OnClick(func() {
				p.uiMu.Lock()
				p.selectedID = ""
				p.uiMu.Unlock()
			})
		})

		anim.NativeScroll(c, pal, "gallery-detail-scroll", &p.detailScroll, anim.NativeScrollOptions{
			Reduced: reduced, TopInset: 4, BottomInset: 4,
		}, func() {
			ui.Column(c.Key("gallery-detail-body")).FillWidth().Padding(14).Gap(14).Children(func() {
				// 预览大图（点击进灯箱）
				previewBtn := ui.ButtonBase(c.Key("gallery-detail-img-"+rec.ID)).FillWidth().Height(200).
					Radius(pal.RCard).Background(pal.Card).Border(1, pal.Line).Clip().Center().Cursor(ui.CursorPointer).Label(m.ImgGenMenuView())
				previewBtn.Children(func() {
					var bmp *ui.Bitmap
					if p.app != nil && p.app.Bus.MediaThumbBitmapState != nil {
						bmp, _ = p.app.Bus.MediaThumbBitmapState(rec.MediaPath, 800)
					}
					if bmp != nil {
						ui.Image(c, bmp).Absolute().Fill().Fit(ui.Contain)
					} else {
						ui.Icon(c, icons.FileImage).Size(28, 28).TextColor(pal.InkFaint)
					}
				})
				previewBtn.OnClick(func() { p.openLightboxForRecord(rec) })

				// 快捷操作行：跳回对话定位 / 停止所属会话 / 下载 / 复制
				ui.Row(c.Key("gallery-detail-actions")).FillWidth().Wrap().Gap(6).Children(func() {
					if rec.SessionID != "" {
						action.Button(c, pal, action.ButtonSpec{
							Key:     "gallery-locate-" + rec.ID,
							Label:   m.GalleryLocateChat(),
							Tone:    action.ToneOutline,
							Size:    action.SizeXS,
							OnClick: func() { p.locateInTranscript(rec) },
						})
					}
					if sessRunning && p.app != nil && p.app.Bus.StopSession != nil {
						action.Button(c, pal, action.ButtonSpec{
							Key:     "gallery-stop-" + rec.ID,
							Label:   m.GalleryStopTurn(),
							Tone:    action.ToneDanger,
							Size:    action.SizeXS,
							OnClick: func() { p.app.Bus.StopSession(rec.SessionID) },
						})
					}
					action.Button(c, pal, action.ButtonSpec{
						Key:     "gallery-dl-" + rec.ID,
						Label:   m.ImgGenMenuDownload(),
						Tone:    action.ToneOutline,
						Size:    action.SizeXS,
						OnClick: func() { p.downloadRecordImage(m, rec) },
					})
					action.Button(c, pal, action.ButtonSpec{
						Key:     "gallery-cp-" + rec.ID,
						Label:   m.ImgGenMenuCopy(),
						Tone:    action.ToneOutline,
						Size:    action.SizeXS,
						OnClick: func() { p.copyRecordImage(c, m, rec) },
					})
				})

				// 提示词与参数
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, m.GalleryDetailPrompt()).FontSize(theme.FontCaption).FontWeight(theme.WeightSemibold).TextColor(pal.InkMuted)
					ui.Text(c, rec.Prompt).FontSize(theme.FontControl).LineHeight(1.45).TextColor(pal.Ink)
				})
				params := formatRecordParams(rec)
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					ui.Text(c, m.GalleryDetailModel()+": "+rec.Model).FontSize(theme.FontCaption).TextColor(pal.InkMuted)
					if params != "" {
						ui.Text(c, m.GalleryDetailParams()+": "+params).FontSize(theme.FontCaption).TextColor(pal.InkFaint)
					}
				})

				// 页内改图回送草稿表单
				p.buildGalleryInlineEditBox(c, pal, m, rec)

				// 衍生谱系链路
				if len(ancestors) > 0 || len(children) > 0 {
					p.buildGalleryLineageSection(c, pal, m, ancestors, children)
				}
			})
		})
	})
}

func (p *Plugin) buildGalleryInlineEditBox(c *ui.Context, pal theme.Palette, m locales.Messages, rec domain.Record) {
	p.uiMu.Lock()
	draft := p.editDraft
	p.uiMu.Unlock()
	ui.Column(c.Key("gallery-inline-edit")).FillWidth().Gap(6).Padding(10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		inp := ui.TextInput(c.Key("gallery-edit-input-"+rec.ID), &draft).FillWidth().Height(32).
			Padding(0, 8).Radius(pal.RBtn).Background(pal.Input).Border(1, pal.Line).
			TextColor(pal.Ink).FontSize(theme.FontCaption).Placeholder(m.GalleryEditPlaceholder()).Bind(&p.editHandle)
		if inp.Changed() {
			p.uiMu.Lock()
			p.editDraft = draft
			p.uiMu.Unlock()
		}
		action.Button(c, pal, action.ButtonSpec{
			Key:   "gallery-edit-send-" + rec.ID,
			Label: m.GalleryEditSend(),
			Tone:  action.ToneAccent,
			Size:  action.SizeXS,
			OnClick: func() {
				p.sendEditDraftToSession(m, rec, draft)
				p.uiMu.Lock()
				p.editDraft = ""
				p.uiMu.Unlock()
			},
		})
	})
}

func (p *Plugin) buildGalleryLineageSection(c *ui.Context, pal theme.Palette, m locales.Messages, ancestors, children []domain.Record) {
	ui.Column(c.Key("gallery-lineage")).FillWidth().Gap(8).Children(func() {
		ui.Text(c, m.GalleryDetailLineage()).FontSize(theme.FontCaption).FontWeight(theme.WeightSemibold).TextColor(pal.InkMuted)
		if len(ancestors) > 0 {
			ui.Text(c, m.GalleryDetailParent()).FontSize(11).TextColor(pal.InkFaint)
			for _, anc := range ancestors {
				p.buildLineageRow(c, pal, "anc", anc)
			}
		}
		if len(children) > 0 {
			ui.Text(c, m.GalleryDetailChildren()).FontSize(11).TextColor(pal.InkFaint)
			for _, ch := range children {
				p.buildLineageRow(c, pal, "ch", ch)
			}
		}
	})
}

func (p *Plugin) buildLineageRow(c *ui.Context, pal theme.Palette, kind string, rec domain.Record) {
	btn := ui.ButtonBase(c.Key("glin-"+kind+"-"+rec.ID)).FillWidth().Padding(6, 8).Radius(pal.RBtn).
		Border(1, pal.LineSoft).Cursor(ui.CursorPointer).Label(rec.Prompt)
	bg := pal.Card
	if btn.Hovered() {
		bg = pal.CardHover
	}
	pal.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Icon(c, icons.FileImage).Size(14, 14).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, rec.Prompt).FontSize(theme.FontCaption).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
		})
	})
	btn.OnClick(func() {
		p.uiMu.Lock()
		p.selectedID = rec.ID
		p.uiMu.Unlock()
	})
}

func formatRecordParams(rec domain.Record) string {
	var parts []string
	if rec.Width > 0 && rec.Height > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", rec.Width, rec.Height))
	}
	if rec.AspectRatio != "" {
		parts = append(parts, rec.AspectRatio)
	}
	if rec.Quality != "" {
		parts = append(parts, rec.Quality)
	}
	if rec.Background != "" {
		parts = append(parts, rec.Background)
	}
	return strings.Join(parts, " · ")
}
