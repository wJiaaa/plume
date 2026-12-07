// gallery.go 实现画廊活动栏主舞台页（RailPageContributor）：
// 对齐旧版 Electron GalleryPage.tsx：相册层常驻保留滚动位、页头随内容滚动无底边、
// 空库与无匹配区分、搜索实时多词过滤与 Esc 清空、改图完成自动切到新图及全页详情覆盖层。
package image

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	galleryNarrowBreakpoint float32 = 760
	galleryMaxContentWidth  float32 = 1320
	galleryAwaitEditTimeout         = 10 * time.Minute
	galleryPanelDefaultW    float32 = 340
	galleryPanelMinW        float32 = 280
	galleryPanelMaxW        float32 = 520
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
		Icon:    icons.Images,
		Order:   40,
	}}
}

// HasRailPageOverlay 报告画廊页内是否正展示全页作品详情层或搜索框带查询聚焦，使 Escape 优先关闭详情或清空搜索。
func (p *Plugin) HasRailPageOverlay() bool {
	if p == nil || !p.enabled.Load() {
		return false
	}
	return p.openMedia != "" || (p.searchFocused && p.searchQuery != "")
}

// BuildRailPage 渲染画廊主舞台：底层常驻按天相册保留滚动位置，选中图片时叠加全页详情覆盖层。
func (p *Plugin) BuildRailPage(c *ui.Context, pal theme.Palette, m locales.Messages, pageID string, width, height float32) {
	if pageID != galleryRailPageID || !p.enabled.Load() {
		return
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)

	records := p.Store().ListTopLevelRecords()
	p.reconcileAwaitEdit(records)
	idx := domain.IndexRecords(records)

	var opened domain.GalleryEntry
	hasOpened := false
	if p.openMedia != "" {
		if entry, ok := idx.ByMedia[p.openMedia]; ok {
			opened = entry
			hasOpened = true
		} else {
			p.closeGalleryDetail()
		}
	}

	shown := make([]domain.GalleryEntry, 0, len(idx.Drawn))
	for _, entry := range idx.Drawn {
		if domain.MatchesQuery(entry, p.liveSessionTitle(entry.Record), p.searchQuery) {
			shown = append(shown, entry)
		}
	}

	narrow := width > 0 && width < galleryNarrowBreakpoint
	padX := float32(32)
	if narrow {
		padX = 16
	}
	contentW := width
	if contentW <= 0 {
		contentW = 960
	}
	if contentW > galleryMaxContentWidth {
		contentW = galleryMaxContentWidth
	}
	gridW := max(float32(120), contentW-2*padX)

	// 搜索框聚焦且不在详情层时按 Esc 清空查询，保持与 Electron SearchField onEscape 一致。
	p.searchFocused = !hasOpened && p.searchHandle.Focused(c)
	if p.searchFocused && p.searchQuery != "" && c.Shortcut(0, ui.KeyEscape) {
		p.searchQuery = ""
	}

	p.detailMotion.syncBuild(c, hasOpened, reduced)

	ui.Box(c.Key("gallery-page")).Fill().Background(pal.Shell).Children(func() {
		// 第一层：相册层始终挂载，打开详情时仅忽略输入以保留滚动位。
		album := ui.Column(c.Key("gallery-album")).Absolute().Fill()
		p.detailMotion.albumBounds = album.Bounds()
		if hasOpened {
			album.IgnoreInput(true)
		}
		album.Children(func() {
			layout.NativeScroll(c, pal, "gallery-scroll", &p.galleryScroll, layout.NativeScrollOptions{
				Reduced:     reduced,
				TopInset:    6,
				BottomInset: 6,
			}, func() {
				ui.Column(c.Key("gallery-center")).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Column(c.Key("gallery-content")).FillWidth().MaxWidth(galleryMaxContentWidth).
						Padding(24, padX, 40, padX).Children(func() {
						p.buildGalleryAlbumHeader(c, pal, m, len(idx.Drawn), width, padX)
						switch {
						case len(idx.Drawn) == 0:
							p.buildGalleryEmptyState(c, pal, m)
						case len(shown) == 0:
							p.buildGalleryNoMatchState(c, pal, m)
						default:
							p.buildGalleryGrid(c, pal, m, shown, idx, narrow, gridW, reduced)
						}
					})
				})
			})
		})

		// 第二层：全页作品详情覆盖层（含关闭飞回缩略图阶段的只读退场层）。
		if hasOpened {
			p.buildGalleryDetail(c, pal, m, opened, idx, shown, narrow, width, height, reduced, false)
		} else if p.detailMotion.closingActive() {
			p.buildGalleryDetail(c, pal, m, p.detailMotion.closingEntry, idx, shown, narrow, width, height, reduced, true)
		}
	})
}

func (p *Plugin) buildGalleryAlbumHeader(c *ui.Context, pal theme.Palette, m locales.Messages, total int, width, padX float32) {
	ui.Row(c.Key("gallery-header")).FillWidth().Wrap().AlignItems(ui.End).Justify(ui.SpaceBetween).
		Gap(12).Padding(0, 0, 8, 0).Children(func() {
		ui.Column(c.Key("gallery-heading")).MinWidth(0).Children(func() {
			ui.Text(c, m.GalleryPageTitle()).FontSize(theme.FontH1).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
			ui.Text(c, m.GalleryCountLabel(total)).Margin(6, 0, 0, 0).
				FontSize(theme.FontControl).TextColor(pal.InkMuted).FontFeatures("tnum")
		})
		if total > 0 {
			searchW := float32(240)
			if width > 0 {
				searchW = min(float32(240), max(float32(140), width-2*padX))
			}
			ui.Row(c.Key("gallery-search-wrap")).Width(searchW).Shrink(0).Children(func() {
				form.SearchBox(c, pal, form.SearchBoxSpec{
					BoxKey:      "gallery-search-box",
					InputKey:    "gallery-search-input",
					ClearKey:    "gallery-search-clear",
					Query:       &p.searchQuery,
					Label:       m.GallerySearchPlaceholder(),
					Placeholder: m.GallerySearchPlaceholder(),
					ClearLabel:  m.CommonClearSearch(),
					Handle:      &p.searchHandle,
				})
			})
		}
	})
}

func (p *Plugin) buildGalleryEmptyState(c *ui.Context, pal theme.Palette, m locales.Messages) {
	ui.Column(c.Key("gallery-empty")).FillWidth().Padding(112, 0).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Icon(c, icons.Images).Size(28, 28).TextColor(pal.InkFaint).Margin(0, 0, 8, 0)
		ui.Text(c, m.GalleryEmptyTitle()).FontSize(theme.FontBody).TextColor(pal.Ink).TextAlign(ui.Center)
		ui.Text(c, m.GalleryEmptyBody()).MaxWidth(360).FontSize(theme.FontControl).LineHeight(1.5).
			TextColor(pal.InkMuted).TextAlign(ui.Center)
	})
}

func (p *Plugin) buildGalleryNoMatchState(c *ui.Context, pal theme.Palette, m locales.Messages) {
	ui.Column(c.Key("gallery-no-match")).FillWidth().Padding(96, 0).AlignItems(ui.Center).Children(func() {
		ui.Text(c, m.GalleryNoMatch()).FontSize(theme.FontControl).TextColor(pal.InkMuted).TextAlign(ui.Center)
	})
}

// reconcileAwaitEdit 在主线程检查从画廊发出的改图请求是否已生成新图：
// 若当前仍停留在原图则自动切到新图，超过 10 分钟或人已翻走则停止等待。
func (p *Plugin) reconcileAwaitEdit(records []domain.Record) {
	if p.awaitEditFrom == "" {
		return
	}
	if time.Since(p.awaitEditSince) > galleryAwaitEditTimeout {
		p.awaitEditFrom = ""
		p.awaitEditSince = time.Time{}
		return
	}
	made, ok := domain.EditedFrom(records, p.awaitEditFrom, p.awaitEditSince)
	if !ok {
		return
	}
	from := p.awaitEditFrom
	p.awaitEditFrom = ""
	p.awaitEditSince = time.Time{}
	if p.openMedia == from {
		p.openGalleryMedia(made.MediaPath)
	}
}

func (p *Plugin) liveSessionTitle(rec domain.Record) string {
	if p.app != nil && strings.TrimSpace(rec.SessionID) != "" {
		if sum, ok := p.app.FindSession(rec.SessionID); ok && strings.TrimSpace(sum.Title) != "" {
			return strings.TrimSpace(sum.Title)
		}
	}
	return strings.TrimSpace(rec.SessionTitle)
}

func (p *Plugin) liveProjectName(rec domain.Record) string {
	if p.app != nil && strings.TrimSpace(rec.SessionID) != "" {
		if sum, ok := p.app.FindSession(rec.SessionID); ok && strings.TrimSpace(sum.ProjectID) != "" {
			if proj, _ := p.app.FindProject(sum.ProjectID); proj != nil && strings.TrimSpace(proj.Name) != "" {
				return strings.TrimSpace(proj.Name)
			}
		}
	}
	return strings.TrimSpace(rec.ProjectName)
}

func (p *Plugin) thumbBitmapState(mediaPath string, maxSide int) (*ui.Bitmap, bool) {
	if p.shellHost.MediaThumbBitmapState == nil || strings.TrimSpace(mediaPath) == "" {
		return nil, false
	}
	return p.shellHost.MediaThumbBitmapState(mediaPath, maxSide)
}

func (p *Plugin) fullBitmapState(mediaPath string) (*ui.Bitmap, bool) {
	if p.shellHost.MediaBitmapState == nil || strings.TrimSpace(mediaPath) == "" {
		return nil, false
	}
	return p.shellHost.MediaBitmapState(mediaPath)
}

func entryAskWords(rec domain.Record) string {
	if ask := strings.TrimSpace(rec.AskText); ask != "" {
		return ask
	}
	return strings.TrimSpace(rec.Prompt)
}

func isGalleryZhLocale(c *ui.Context) bool {
	if c == nil {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(c.Locale()))
	return low == "" || strings.HasPrefix(low, "zh")
}

func containStageBox(spaceW, spaceH, aspect float32, naturalW int) (float32, float32) {
	if spaceW <= 0 || spaceH <= 0 {
		return 0, 0
	}
	if aspect <= 0 {
		aspect = 1
	}
	w := min(spaceW, spaceH*aspect)
	if naturalW > 0 {
		w = min(w, float32(naturalW))
	}
	w = max(float32(0), w)
	return w, w / aspect
}

func (p *Plugin) resolvedPanelWidth(availW float32) (curW, maxW float32) {
	if p.panelWidth <= 0 {
		if saved := p.Store().PanelWidth(); saved >= galleryPanelMinW && saved <= galleryPanelMaxW {
			p.panelWidth = saved
		} else {
			p.panelWidth = galleryPanelDefaultW
		}
	}
	maxW = galleryPanelMaxW
	if availW > 0 {
		maxW = min(galleryPanelMaxW, max(galleryPanelMinW, availW*0.48))
	}
	return min(max(p.panelWidth, galleryPanelMinW), maxW), maxW
}

func formatGalleryWhen(c *ui.Context, ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	local := ts.In(time.Local)
	if isGalleryZhLocale(c) {
		return fmt.Sprintf("%d月%d日 %s", int(local.Month()), local.Day(), local.Format("15:04"))
	}
	return local.Format("Jan 2, 15:04")
}
