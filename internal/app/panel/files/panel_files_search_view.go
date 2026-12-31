// panel_files_search_view.go 渲染文件树文件名检索与分组内容检索结果列表、截断提示及键盘上下回车导航。
package files

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type searchViewMode uint8

const (
	searchModeSearching searchViewMode = iota
	searchModeEmpty
	searchModeNameHits
	searchModeContentHits
)

type contentSearchRow struct {
	Key     string
	IsGroup bool
	Path    string
	Rel     string
	Line    int
	Text    string
	Count   int
	HitIdx  int
}

func flattenContentGroups(groups []FileContentFileGroup) []contentSearchRow {
	if len(groups) == 0 {
		return nil
	}
	rows := make([]contentSearchRow, 0, len(groups)*3)
	hitIdx := 0
	for _, g := range groups {
		rows = append(rows, contentSearchRow{
			Key:     "grp:" + g.Path,
			IsGroup: true,
			Path:    g.Path,
			Rel:     g.Rel,
			Count:   len(g.Matches),
			HitIdx:  -1,
		})
		for i, m := range g.Matches {
			rows = append(rows, contentSearchRow{
				Key:    fmt.Sprintf("hit:%s:%d:%d", m.Path, m.Line, i),
				Path:   m.Path,
				Rel:    m.Rel,
				Line:   m.Line,
				Text:   m.Text,
				HitIdx: hitIdx,
			})
			hitIdx++
		}
	}
	return rows
}

func selectableSearchHitCount(st *TabState) int {
	if st == nil {
		return 0
	}
	if st.SearchMode == FileSearchModeContent {
		total := 0
		for _, g := range st.ContentGroups {
			total += len(g.Matches)
		}
		return total
	}
	return len(st.SearchHits)
}

func (a *view) stepFilesSearchSelection(st *TabState, delta int) {
	total := selectableSearchHitCount(st)
	if total == 0 {
		return
	}
	cur := st.searchActiveIdxSig().Peek()
	next := (cur + delta + total) % total
	st.setSearchActiveIdx(next)
}

func (a *view) activateFilesSearchSelection(st *TabState) {
	if st == nil {
		return
	}
	idx := st.searchActiveIdxSig().Peek()
	if st.SearchMode == FileSearchModeContent {
		cur := 0
		for _, g := range st.ContentGroups {
			for _, m := range g.Matches {
				if cur == idx {
					st.SetSelectedPath(m.Path)
					a.openFilePreviewAtLine(m.Path, m.Line)
					return
				}
				cur++
			}
		}
		return
	}
	if idx >= 0 && idx < len(st.SearchHits) {
		hit := st.SearchHits[idx]
		st.SetSelectedPath(hit.Path)
		if a.host.OpenFilePreview != nil {
			a.host.OpenFilePreview(hit.Path)
		}
	}
}

func (a *view) buildFilesSearchResults(tabID int, st *TabState, panelRev *ui.Signal[uint64]) {
	pal := theme.Reader()
	activeIdxSig := st.searchActiveIdxSig()

	modeFn := func() searchViewMode {
		_ = panelRev.Get()
		if st.Searching {
			return searchModeSearching
		}
		if st.SearchMode == FileSearchModeContent {
			if len(st.ContentGroups) == 0 {
				return searchModeEmpty
			}
			return searchModeContentHits
		}
		if len(st.SearchHits) == 0 {
			return searchModeEmpty
		}
		return searchModeNameHits
	}

	ui.DynamicOn(modeFn, func(mode searchViewMode) {
		switch mode {
		case searchModeSearching:
			ui.Box().Key(fmt.Sprintf("files-searching-%d", tabID)).Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(6, 6, 12, 6),
			).Children(func() {
				ui.Text(locales.FilesSearching).Style(
					s.FontSize(12.5), s.Padding(12, 8),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			})
		case searchModeEmpty:
			ui.Box().Key(fmt.Sprintf("files-nomatch-%d", tabID)).Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(6, 6, 12, 6),
			).Children(func() {
				emptyFn := func() string {
					_ = panelRev.Get()
					if st.SearchMode == FileSearchModeContent {
						return locales.FilesContentNoMatch()
					}
					return locales.FilesNoMatch()
				}
				ui.Text(emptyFn).Style(
					s.FontSize(12.5), s.Padding(12, 8),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			})
		case searchModeNameHits:
			a.buildFilenameSearchList(tabID, st, panelRev, activeIdxSig, pal)
		case searchModeContentHits:
			a.buildContentSearchList(tabID, st, panelRev, activeIdxSig, pal)
		}
	})
}

func (a *view) buildSearchTruncatedHint(key string, st *TabState, panelRev *ui.Signal[uint64], pal ui.Reader[theme.Palette]) {
	ui.Show(func() bool {
		_ = panelRev.Get()
		return st.SearchTruncated
	}, func() {
		ui.Box().Key(key).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(4, 10),
			s.BorderWidth(0, 0, 1, 0),
			s.Background(s.Palette.Surface),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			ui.Text(func() string {
				_ = panelRev.Get()
				return locales.FilesSearchTruncatedHint(selectableSearchHitCount(st))
			}).Style(
				s.FontSize(11), s.SingleLine(true),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
	})
}

func (a *view) buildFilenameSearchList(
	tabID int,
	st *TabState,
	panelRev *ui.Signal[uint64],
	activeIdxSig *ui.Signal[int],
	pal ui.Reader[theme.Palette],
) {
	hitsMemo := ui.NewMemoFunc(func() []FileSearchHit {
		_ = panelRev.Get()
		return st.SearchHits
	}, slices.Equal)
	scrollSt := kit.EnsureScroll(&st.SearchScroll)

	ui.Column().Key(fmt.Sprintf("files-search-col-%d", tabID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	).Children(func() {
		a.buildSearchTruncatedHint(fmt.Sprintf("files-search-trunc-%d", tabID), st, panelRev, pal)
		searchWrap := ui.Box().Key(fmt.Sprintf("files-search-wrap-%d", tabID)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
		)
		searchWrap.Children(func() {
			listEl := ui.List(hitsMemo, func(hit FileSearchHit) string { return hit.Path }, func(hit FileSearchHit, r ui.ListRow) {
				action.RowSurface(primitive.ClickableBoxSpec{
					Key:     fmt.Sprintf("fhit-%d-%s", tabID, hit.Path),
					Label:   func() string { return hit.Rel },
					Tone:    primitive.ToneBare,
					Height:  28,
					Padding: s.Padding(0, 8),
					ExtraStyle: []s.Attr{
						s.Dynamic(func() s.Attr {
							cur := pal.Get()
							bg := s.Transparent
							if activeIdxSig.Get() == r.Index() || st.cursorSig().Get() == treeNodeKey(hit.Path) {
								bg = cur.CardHover
							}
							return s.Of(
								s.Radius(cur.RSM),
								s.Background(bg),
								s.Hover(s.Background(cur.CardHover.Alpha(0.7))),
								theme.HoverAttr(cur.Animating),
							)
						}),
					},
					OnClick: func() {
						st.setSearchActiveIdx(r.Index())
						st.SetSelectedPath(hit.Path)
						if a.host.OpenFilePreview != nil {
							a.host.OpenFilePreview(hit.Path)
						}
					},
					Children: func(primitive.InteractiveState) {
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
							look := icons.FileLookFor(hit.Rel, false, false)
							ui.Icon(look.Icon).Style(
								s.Width(13), s.Height(13), s.NoShrink(true),
								s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return look.Color(cur.DarkMix) })),
							)
							ui.Text(hit.Rel).Style(
								s.FontSize(12.5), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
								s.TextColor(s.Palette.Text),
							)
						})
					},
				})
			})
			listEl.Key(fmt.Sprintf("files-search-list-%d", tabID))
			listEl.Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(6, 6, 12, 6), s.Gap(2))
			listEl.TrackScroll(scrollSt).Scrollbars(false)
			firstWatch := true
			ui.Watch(activeIdxSig.Get, func(idx, _ int) {
				if firstWatch {
					firstWatch = false
					return
				}
				if idx >= 0 && idx < len(hitsMemo.Peek()) {
					listEl.ScrollTo(idx, s.Center)
				}
			})
			layout.AttachNativeListPhysics(fmt.Sprintf("files-search-list-%d", tabID), searchWrap, listEl.Element, scrollSt, layout.NativeScrollOptions{
				TopInset:    4,
				BottomInset: func() float32 { return 4 },
			})
		})
	})
}

func (a *view) buildContentSearchList(
	tabID int,
	st *TabState,
	panelRev *ui.Signal[uint64],
	activeIdxSig *ui.Signal[int],
	pal ui.Reader[theme.Palette],
) {
	rowsMemo := ui.NewMemoFunc(func() []contentSearchRow {
		_ = panelRev.Get()
		return flattenContentGroups(st.ContentGroups)
	}, slices.Equal)
	scrollSt := kit.EnsureScroll(&st.SearchScroll)

	ui.Column().Key(fmt.Sprintf("files-content-col-%d", tabID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	).Children(func() {
		a.buildSearchTruncatedHint(fmt.Sprintf("files-content-trunc-%d", tabID), st, panelRev, pal)
		searchWrap := ui.Box().Key(fmt.Sprintf("files-content-wrap-%d", tabID)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
		)
		searchWrap.Children(func() {
			listEl := ui.List(rowsMemo, func(row contentSearchRow) string { return row.Key }, func(row contentSearchRow, _ ui.ListRow) {
				if row.IsGroup {
					ui.Row().Key(fmt.Sprintf("fgrp-%d-%s", tabID, row.Path)).Style(
						s.Width(s.Fill), s.Height(24), s.Padding(0, 8), s.Gap(6), s.Align(s.Center),
					).Children(func() {
						look := icons.FileLookFor(row.Rel, false, false)
						ui.Icon(look.Icon).Style(
							s.Width(12.5), s.Height(12.5), s.NoShrink(true),
							s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return look.Color(cur.DarkMix) })),
						)
						ui.Text(row.Rel).Style(
							s.FontSize(12), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
							s.TextColor(s.Palette.Text),
						)
						ui.Text(func() string { return locales.FilesContentMatchCount(row.Count) }).Style(
							s.FontSize(10.5), s.NoShrink(true),
							s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						)
					})
					return
				}
				hitIdx := row.HitIdx
				action.RowSurface(primitive.ClickableBoxSpec{
					Key:     fmt.Sprintf("fmatch-%d-%s", tabID, row.Key),
					Label:   func() string { return fmt.Sprintf("%s:%d %s", row.Rel, row.Line, row.Text) },
					Tone:    primitive.ToneBare,
					Height:  24,
					Padding: s.Padding(0, 8, 0, 24),
					ExtraStyle: []s.Attr{
						s.Dynamic(func() s.Attr {
							cur := pal.Get()
							bg := s.Transparent
							if activeIdxSig.Get() == hitIdx {
								bg = cur.CardHover
							}
							return s.Of(
								s.Radius(cur.RSM),
								s.Background(bg),
								s.Hover(s.Background(cur.CardHover.Alpha(0.7))),
								theme.HoverAttr(cur.Animating),
							)
						}),
					},
					OnClick: func() {
						st.setSearchActiveIdx(hitIdx)
						st.SetSelectedPath(row.Path)
						a.openFilePreviewAtLine(row.Path, row.Line)
					},
					Children: func(primitive.InteractiveState) {
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(fmt.Sprintf("%d", row.Line)).Style(
								s.FontSize(11), s.Font("monospace"), s.NoShrink(true), s.MinWidth(24),
								s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
							)
							ui.Text(row.Text).Style(
								s.FontSize(12), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
								s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
							)
						})
					},
				})
			})
			listEl.Key(fmt.Sprintf("files-content-list-%d", tabID))
			listEl.Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(6, 6, 12, 6), s.Gap(1))
			listEl.TrackScroll(scrollSt).Scrollbars(false)
			firstWatch := true
			ui.Watch(activeIdxSig.Get, func(idx, _ int) {
				if firstWatch {
					firstWatch = false
					return
				}
				rows := rowsMemo.Peek()
				for rowIdx, r := range rows {
					if r.HitIdx == idx {
						listEl.ScrollTo(rowIdx, s.Center)
						break
					}
				}
			})
			layout.AttachNativeListPhysics(fmt.Sprintf("files-content-list-%d", tabID), searchWrap, listEl.Element, scrollSt, layout.NativeScrollOptions{
				TopInset:    4,
				BottomInset: func() float32 { return 4 },
			})
		})
	})
}
