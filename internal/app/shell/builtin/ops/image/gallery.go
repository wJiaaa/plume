// gallery.go 实现画廊活动栏主舞台页（RailPageContributor）：
// 对齐旧版 Electron GalleryPage.tsx：相册层常驻保留滚动位、页头随内容滚动无底边、
// 空库与无匹配区分、搜索实时多词过滤与 Esc 清空、改图完成自动切到新图及全页详情覆盖层。
package image

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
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
	if p.openMedia != "" {
		return true
	}
	return p.searchEl.Valid() && ui.Untrack(p.searchEl.Focused) && p.searchQuery != ""
}

// BuildRailPage 渲染画廊主舞台：底层常驻按天相册保留滚动位置，选中图片时叠加全页详情覆盖层。
func (p *Plugin) BuildRailPage(pal theme.Palette, m locales.Messages, pageID string, width, height float32) {
	if pageID != galleryRailPageID || !p.enabled.Load() {
		return
	}
	// 在惰性构造 Signal 前先落定初始栏宽与待切图状态，避免外层 Dynamic 重建时写既有信号触发 OwnedWrites。
	initPanelW, _ := p.resolvedPanelWidth(width)
	if p.panelWidthSig == nil {
		p.panelWidth = initPanelW
	}
	if p.openMediaSig == nil {
		if st := p.Store(); st != nil {
			p.reconcileAwaitEdit(st.ListTopLevelRecords())
		}
	}
	p.ensureUISignals()
	p.uiMounted.Store(true)
	p.mountGalleryMotionLoop()
	reduced := p.reduceMotion()

	var pageBox ui.Element
	pageBox = ui.Box().Key("gallery-page").Ref(&pageBox).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell),
	)
	pageSize := pageBox.Size()

	viewDims := func() (float32, float32) {
		sz := pageSize.Get()
		w, h := sz.Width, sz.Height
		if w <= 0 {
			w = width
		}
		if h <= 0 {
			h = height
		}
		return w, h
	}
	narrowMemo := ui.NewMemo(func() bool {
		w, _ := viewDims()
		return w > 0 && w < galleryNarrowBreakpoint
	})
	idxMemo := ui.NewMemo(func() *domain.GalleryIndex {
		_ = p.watchUI()
		v := domain.IndexRecords(p.Store().ListTopLevelRecords())
		return &v
	})
	shownMemo := ui.NewMemo(func() *[]domain.GalleryEntry {
		idx := idxMemo.Get()
		q := p.searchQuerySig.Get()
		shown := make([]domain.GalleryEntry, 0, len(idx.Drawn))
		for _, entry := range idx.Drawn {
			if domain.MatchesQuery(entry, p.liveSessionTitle(entry.Record), q) {
				shown = append(shown, entry)
			}
		}
		return &shown
	})

	pageBox.Children(func() {
		// 第一层：相册层始终挂载，打开详情时仅忽略输入以保留滚动位。
		album := ui.Column().Key("gallery-album").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
		).IgnoreInput(func() bool {
			return p.openMediaSig.Get() != ""
		})
		album.Draw(func(_ *ui.Painter, r ui.Rect) {
			p.detailMotion.albumBounds = r
		})
		album.Children(func() {
			layout.NativeScroll(pal, "gallery-scroll", kit.EnsureScroll(&p.galleryScroll), layout.NativeScrollOptions{
				Reduced:     reduced,
				TopInset:    6,
				BottomInset: 6,
			}, func() {
				ui.Column().Key("gallery-center").Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					ui.Column().Key("gallery-content").Style(
						s.Width(s.Fill), s.MaxWidth(galleryMaxContentWidth),
						s.Dynamic(func() s.Attr {
							padX := float32(32)
							if narrowMemo.Get() {
								padX = 16
							}
							return s.Padding(24, padX, 40, padX)
						}),
					).Children(func() {
						p.buildGalleryAlbumHeader(pal, m, idxMemo, viewDims, narrowMemo)
						ui.Dynamic(func() {
							idx := *idxMemo.Get()
							shown := *shownMemo.Get()
							narrow := narrowMemo.Get()
							w, _ := viewDims()
							padX := float32(32)
							if narrow {
								padX = 16
							}
							contentW := w
							if contentW <= 0 {
								contentW = 960
							}
							if contentW > galleryMaxContentWidth {
								contentW = galleryMaxContentWidth
							}
							gridW := max(float32(120), contentW-2*padX)
							switch {
							case len(idx.Drawn) == 0:
								p.buildGalleryEmptyState(pal, m)
							case len(shown) == 0:
								p.buildGalleryNoMatchState(pal, m)
							default:
								p.buildGalleryGrid(pal, m, shown, idx, narrow, gridW, reduced)
							}
						})
					})
				})
			})
		})

		// 第二层：全页作品详情覆盖层（含关闭飞回缩略图阶段的只读退场层）。
		ui.Dynamic(func() {
			openMedia := p.openMediaSig.Get()
			closing := p.closingDetailSig.Get()
			if openMedia == "" && !closing {
				return
			}
			idx := *idxMemo.Get()
			narrow := narrowMemo.Get()
			if openMedia != "" {
				if opened, ok := idx.ByMedia[openMedia]; ok {
					p.buildGalleryDetail(pal, m, opened, idx, shownMemo, narrow, viewDims, reduced, false)
				}
				return
			}
			if p.detailMotion.closingActive() {
				p.buildGalleryDetail(pal, m, p.detailMotion.closingEntry, idx, shownMemo, narrow, viewDims, reduced, true)
			}
		})
	})
}

func (p *Plugin) buildGalleryAlbumHeader(
	pal theme.Palette,
	m locales.Messages,
	idxMemo *ui.Memo[*domain.GalleryIndex],
	viewDims func() (float32, float32),
	narrowMemo *ui.Memo[bool],
) {
	ui.Row().Key("gallery-header").Style(
		s.Width(s.Fill), s.Wrap(true), s.Align(s.End), s.Justify(s.SpaceBetween),
		s.Gap(12), s.Padding(0, 0, 8, 0),
	).Children(func() {
		ui.Column().Key("gallery-heading").Style(s.MinWidth(0)).Children(func() {
			ui.Text(m.GalleryPageTitle()).Style(
				s.FontSize(theme.FontH1), s.FontWeight(theme.WeightSemibold), s.TextColor(pal.Ink),
			)
			ui.Text(func() string {
				return m.GalleryCountLabel(len(idxMemo.Get().Drawn))
			}).Style(
				s.Margin(6, 0, 0, 0), s.FontSize(theme.FontControl),
				s.TextColor(pal.InkMuted), s.FontFeatures("tnum"),
			)
		})
		ui.Show(func() bool { return len(idxMemo.Get().Drawn) > 0 }, func() {
			wrap := ui.Row().Key("gallery-search-wrap").Style(
				s.NoShrink(true),
				s.Width(func() s.Length {
					w, _ := viewDims()
					padX := float32(32)
					if narrowMemo.Get() {
						padX = 16
					}
					searchW := float32(240)
					if w > 0 {
						searchW = min(float32(240), max(float32(140), w-2*padX))
					}
					return s.Px(searchW)
				}),
			)
			// 搜索框聚焦且不在详情层时按 Esc 清空查询，保持与 Electron SearchField onEscape 一致。
			wrap.OnKey(func(ev ui.KeyEvent) bool {
				if ev.Mods == 0 && ev.Key == ui.KeyEscape && p.openMedia == "" && p.searchQuery != "" {
					p.setSearchQuery("")
					return true
				}
				return false
			})
			wrap.Children(func() {
				form.SearchBox(pal, form.SearchBoxSpec{
					BoxKey:      "gallery-search-box",
					InputKey:    "gallery-search-input",
					ClearKey:    "gallery-search-clear",
					Query:       p.searchQuerySig,
					Label:       m.GallerySearchPlaceholder(),
					Placeholder: m.GallerySearchPlaceholder(),
					ClearLabel:  m.CommonClearSearch(),
					Ref:         &p.searchEl,
					OnChange:    func(q string) { p.searchQuery = q },
				})
			})
		})
	})
}

func (p *Plugin) buildGalleryEmptyState(pal theme.Palette, m locales.Messages) {
	ui.Column().Key("gallery-empty").Style(
		s.Width(s.Fill), s.Padding(112, 0), s.Align(s.Center), s.Gap(8),
	).Children(func() {
		ui.Icon(icons.Images).Style(
			s.Width(28), s.Height(28), s.TextColor(pal.InkFaint), s.Margin(0, 0, 8, 0),
		)
		ui.Text(m.GalleryEmptyTitle()).Style(
			s.FontSize(theme.FontBody), s.TextColor(pal.Ink), s.TextAlign(s.Center),
		)
		ui.Text(m.GalleryEmptyBody()).Style(
			s.MaxWidth(360), s.FontSize(theme.FontControl), s.LineHeight(1.5),
			s.TextColor(pal.InkMuted), s.TextAlign(s.Center),
		)
	})
}

func (p *Plugin) buildGalleryNoMatchState(pal theme.Palette, m locales.Messages) {
	ui.Column().Key("gallery-no-match").Style(
		s.Width(s.Fill), s.Padding(96, 0), s.Align(s.Center),
	).Children(func() {
		ui.Text(m.GalleryNoMatch()).Style(
			s.FontSize(theme.FontControl), s.TextColor(pal.InkMuted), s.TextAlign(s.Center),
		)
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

func isGalleryZhLocale(locale string) bool {
	low := strings.ToLower(strings.TrimSpace(locale))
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

func formatGalleryWhen(locale string, ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	local := ts.In(time.Local)
	if isGalleryZhLocale(locale) {
		return fmt.Sprintf("%d月%d日 %s", int(local.Month()), local.Day(), local.Format("15:04"))
	}
	return local.Format("Jan 2, 15:04")
}
