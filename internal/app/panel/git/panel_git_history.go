// panel_git_history.go 渲染对齐 Electron HistoryView 与 CommitGraph 的提交历史列表、分支曲线图谱及展开提交 Diff。
package git

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	gitCommitRowHeight float32 = 46
	GitGraphLaneWidth  float32 = 13
	gitGraphStrokeW    float32 = 1.5
	gitGraphOpacity    float32 = 0.85
	gitHistoryPageSize         = 80
)

func (a *view) loadGitHistory(st *TabState, force bool) {
	if st == nil || st.disposed || !st.Status.IsRepo || st.Status.Root == "" || (!force && (st.HistoryLoaded || st.HistoryLoading)) {
		return
	}
	st.HistoryGen++
	gen, root := st.HistoryGen, st.Status.Root
	update := a.app.RT.DispatchFn()
	if update == nil {
		st.HistoryLoading = false
		return
	}
	st.HistoryLoading = true
	st.HistoryLoadingMore = false
	tabCtx := a.tabLifeCtx(st)
	go func() {
		commits, err := gitutil.Log(tabCtx, root, gitHistoryPageSize+1, 0)
		update(func() {
			if st.disposed || st.HistoryGen != gen {
				return
			}
			st.HistoryLoading, st.HistoryLoaded = false, true
			if err != nil {
				st.Commits = nil
				st.HistoryHasMore = false
			} else {
				hasMore := len(commits) > gitHistoryPageSize
				if hasMore {
					commits = commits[:gitHistoryPageSize]
				}
				st.Commits = commits
				st.HistoryHasMore = hasMore
			}
			st.CommitsRev++
			a.app.PanelSignals().BumpGit()
			if err == nil {
				a.notifyPopoutWindows()
			}
		})
	}()
}

func (a *view) loadMoreGitHistory(st *TabState) {
	if st == nil || st.disposed || !st.Status.IsRepo || st.Status.Root == "" ||
		!st.HistoryLoaded || st.HistoryLoading || st.HistoryLoadingMore || !st.HistoryHasMore {
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	gen, root, offset := st.HistoryGen, st.Status.Root, len(st.Commits)
	st.HistoryLoadingMore = true
	a.app.PanelSignals().BumpGit()
	tabCtx := a.tabLifeCtx(st)
	go func() {
		page, err := gitutil.Log(tabCtx, root, gitHistoryPageSize+1, offset)
		update(func() {
			if st.disposed || st.HistoryGen != gen {
				return
			}
			st.HistoryLoadingMore = false
			if err != nil {
				a.app.PanelSignals().BumpGit()
				return
			}
			hasMore := len(page) > gitHistoryPageSize
			if hasMore {
				page = page[:gitHistoryPageSize]
			}
			seen := make(map[string]struct{}, len(st.Commits))
			for _, c := range st.Commits {
				seen[c.SHA] = struct{}{}
			}
			for _, c := range page {
				if _, dup := seen[c.SHA]; !dup {
					seen[c.SHA] = struct{}{}
					st.Commits = append(st.Commits, c)
				}
			}
			st.HistoryHasMore = hasMore
			st.CommitsRev++
			a.app.PanelSignals().BumpGit()
			a.notifyPopoutWindows()
		})
	}()
}

func (a *view) toggleGitHistoryCommit(st *TabState, sha string) {
	if st == nil || st.disposed || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	st.EnsureMaps()
	if st.ExpandedCommit == sha {
		st.ExpandedCommit, st.CommitFiles, st.CommitFilesLoading = "", nil, false
		st.CommitOpenFiles = map[string]bool{}
		st.evictDiffCache("")
		a.app.PanelSignals().BumpGit()
		return
	}
	st.ExpandedCommit, st.CommitFiles = sha, nil
	st.CommitOpenFiles, st.CommitFilesGen = map[string]bool{}, st.CommitFilesGen+1
	st.evictDiffCache("")
	update := a.app.RT.DispatchFn()
	if update == nil {
		st.CommitFilesLoading = false
		a.app.PanelSignals().BumpGit()
		return
	}
	st.CommitFilesLoading = true
	a.app.PanelSignals().BumpGit()
	gen, root, tabCtx := st.CommitFilesGen, st.Status.Root, a.tabLifeCtx(st)
	go func() {
		files, err := gitutil.CommitFiles(tabCtx, root, sha)
		update(func() {
			if st.disposed || st.CommitFilesGen != gen || st.ExpandedCommit != sha {
				return
			}
			st.CommitFilesLoading = false
			if err != nil {
				st.CommitFiles = nil
			} else {
				st.CommitFiles = files
			}
			a.app.PanelSignals().BumpGit()
			if err == nil {
				a.notifyPopoutWindows()
			}
		})
	}()
}

func (a *view) loadGitCommitFileDiff(st *TabState, sha string, ch gitutil.RefFileChange) {
	key := "c:" + sha + ":" + ch.Path
	fileCopy := ch
	a.loadGitDiffCacheEntry(st, key, ch.Path, ch.Added, ch.Removed, ch.Added+ch.Removed > 0, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.CommitFileDiffDetail(ctx, root, sha, fileCopy)
	})
}

func (a *view) toggleGitCommitFile(st *TabState, sha string, ch gitutil.RefFileChange) {
	st.EnsureMaps()
	if st.CommitOpenFiles[ch.Path] {
		delete(st.CommitOpenFiles, ch.Path)
		st.evictDiffCache("")
		a.app.PanelSignals().BumpGit()
		return
	}
	st.CommitOpenFiles[ch.Path] = true
	a.loadGitCommitFileDiff(st, sha, ch)
	a.app.PanelSignals().BumpGit()
}

type gitHistoryFlatKind uint8

const (
	gitHistoryRowCommit gitHistoryFlatKind = iota
	gitHistoryRowCommitLoading
	gitHistoryRowCommitEmpty
	gitHistoryRowCommitFile
	gitHistoryRowLoadMore
)

type gitHistoryFlatRow struct {
	kind      gitHistoryFlatKind
	repo      string
	commitSHA string
	filePath  string
}

type gitHistoryEmptyKey struct {
	loading bool
	empty   bool
}

func (a *view) ensureGitGraphCache(st *TabState) ([]gitutil.GraphRow, []float32, map[string]int) {
	if st == nil || len(st.Commits) == 0 {
		return nil, nil, nil
	}
	cache := &st.changesCache
	headSHA := st.Commits[0].SHA
	if cache.graphRev != st.CommitsRev || cache.graphCount != len(st.Commits) ||
		cache.graphHeadSHA != headSHA || len(cache.graphRows) != len(st.Commits) ||
		len(cache.graphWidths) != len(st.Commits) || len(cache.graphIndexBySHA) != len(st.Commits) {
		cache.graphRows = gitutil.BuildCommitGraph(st.Commits)
		cache.graphWidths = gitutil.CommitGraphWidths(cache.graphRows, GitGraphLaneWidth)
		idxMap := make(map[string]int, len(cache.graphRows))
		for i, r := range cache.graphRows {
			idxMap[r.Commit.SHA] = i
		}
		cache.graphIndexBySHA = idxMap
		cache.graphRev = st.CommitsRev
		cache.graphCount = len(st.Commits)
		cache.graphHeadSHA = headSHA
	}
	return cache.graphRows, cache.graphWidths, cache.graphIndexBySHA
}

func (a *view) flattenGitHistoryRows(st *TabState) []gitHistoryFlatRow {
	rows, _, _ := a.ensureGitGraphCache(st)
	if len(rows) == 0 {
		return nil
	}
	repo := st.Status.Root
	out := make([]gitHistoryFlatRow, 0, len(rows)+len(st.CommitFiles)+2)
	for _, r := range rows {
		sha := r.Commit.SHA
		out = append(out, gitHistoryFlatRow{kind: gitHistoryRowCommit, repo: repo, commitSHA: sha})
		if st.ExpandedCommit != sha {
			continue
		}
		switch {
		case st.CommitFilesLoading:
			out = append(out, gitHistoryFlatRow{kind: gitHistoryRowCommitLoading, repo: repo, commitSHA: sha})
		case len(st.CommitFiles) == 0:
			out = append(out, gitHistoryFlatRow{kind: gitHistoryRowCommitEmpty, repo: repo, commitSHA: sha})
		default:
			for _, f := range st.CommitFiles {
				out = append(out, gitHistoryFlatRow{kind: gitHistoryRowCommitFile, repo: repo, commitSHA: sha, filePath: f.Path})
			}
		}
	}
	if st.HistoryLoadingMore {
		out = append(out, gitHistoryFlatRow{kind: gitHistoryRowLoadMore, repo: repo})
	}
	return out
}

func (a *view) lookupGitGraphRow(st *TabState, sha string) (gitutil.GraphRow, float32, bool) {
	rows, widths, bySHA := a.ensureGitGraphCache(st)
	idx, ok := bySHA[sha]
	if !ok || idx < 0 || idx >= len(rows) {
		return gitutil.GraphRow{}, 0, false
	}
	return rows[idx], widths[idx], true
}

func (a *view) buildGitGraphCanvasBox(st *TabState, sha string, height float32, through bool) {
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	graphWMemo := ui.NewMemo(watchRev(panelRev, func() float32 {
		_, w, _ := a.lookupGitGraphRow(st, sha)
		return w
	}))
	attrs := []s.Attr{s.Width(graphWMemo), s.NoShrink(true)}
	if height > 0 {
		attrs = append(attrs, s.Height(height))
	}
	box := ui.Box().Style(attrs...).Draw(func(painter *ui.Painter, r ui.Rect) {
		row, _, ok := a.lookupGitGraphRow(st, sha)
		if !ok {
			return
		}
		if through {
			drawGitCommitThroughGraph(painter, r, row, pal.Peek())
		} else {
			drawGitCommitGraphRow(painter, r, row, pal.Peek())
		}
	})
	theme.RepaintOn(box, pal)
	firstRev := true
	ui.Watch(watchRev(panelRev, func() int { return st.CommitsRev }), func(_, _ int) {
		if firstRev {
			firstRev = false
			return
		}
		box.Repaint()
	})
}

func (a *view) findGitCommitFile(st *TabState, path string) (gitutil.RefFileChange, bool) {
	for _, f := range st.CommitFiles {
		if f.Path == path {
			return f, true
		}
	}
	return gitutil.RefFileChange{Path: path}, false
}

func (a *view) buildGitHistoryView(tabID int, st *TabState) {
	c, pal, panelRev := ui.Current(), theme.Reader(), a.app.PanelSignals().GitRev
	if !st.HistoryLoaded && !st.HistoryLoading {
		c.Post(func() { a.loadGitHistory(st, false) })
	}
	sc := kit.EnsureScroll(&st.HistoryScroll)
	host := ui.Box().Key(fmt.Sprintf("git-hist-wrap-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	hostSize := host.Size()
	canSplitMemo := ui.NewMemo(func() bool { return a.gitCanSplitWidth(hostSize.Get().Width) })

	host.Children(func() {
		ui.DynamicOn(func() gitHistoryEmptyKey {
			_ = panelRev.Get()
			return gitHistoryEmptyKey{loading: st.HistoryLoading && len(st.Commits) == 0, empty: len(st.Commits) == 0}
		}, func(hk gitHistoryEmptyKey) {
			if hk.loading {
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.CommonLoading).Style(s.FontSize(12.5), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				})
				return
			}
			if hk.empty {
				feedback.EmptyState(feedback.EmptySpec{
					Key:       fmt.Sprintf("git-hist-empty-%d", tabID),
					Icon:      icons.GitCommit,
					IconSize:  30,
					IconColor: pal.Peek().InkFaint,
					Title:     locales.GitHistoryNoCommits,
					Subtitle:  locales.GitHistoryAfterCommit,
					SubColor:  pal.Peek().InkMuted,
					SubSize:   13,
					Gap:       8,
				})
				return
			}

			rowsMemo := ui.NewMemoFunc(func() []gitHistoryFlatRow {
				_ = panelRev.Get()
				return a.flattenGitHistoryRows(st)
			}, slices.Equal)
			listEl := ui.List(rowsMemo, func(r gitHistoryFlatRow) gitHistoryFlatRow { return r }, func(row gitHistoryFlatRow, _ ui.ListRow) {
				a.renderGitHistoryFlatRow(tabID, st, row, canSplitMemo.Get)
			}).EstimatedRowHeight(gitCommitRowHeight).NearEnd(12).EndReached(func(int) {
				a.loadMoreGitHistory(st)
			}).RowStyle(s.Radius(0)).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(4, 6, 10, 6))
			listEl.Key(fmt.Sprintf("git-hist-list-%d", tabID)).TrackScroll(sc).Scrollbars(false)
			layout.AttachNativeListPhysics(fmt.Sprintf("git-hist-scroll-%d", tabID), host, listEl.Element, sc, layout.NativeScrollOptions{
				TopInset: 4, BottomInset: func() float32 { return 4 },
			})
			buildGitScrollFades(fmt.Sprintf("git-hist-fade-%d", tabID), sc, hostSize, pal, func() bool {
				_ = panelRev.Get()
				return len(st.CommitOpenFiles) == 0
			})
		})
	})
}

func (a *view) renderGitHistoryFlatRow(tabID int, st *TabState, flat gitHistoryFlatRow, canSplitFn func() bool) {
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	if flat.kind == gitHistoryRowLoadMore {
		ui.Box().Key(fmt.Sprintf("git-hist-more-%d", tabID)).Style(s.Width(s.Fill), s.Padding(10, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(locales.GitHistoryLoadingMore).Style(s.FontSize(12), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
		})
		return
	}
	row, _, ok := a.lookupGitGraphRow(st, flat.commitSHA)
	if !ok {
		return
	}
	switch flat.kind {
	case gitHistoryRowCommit:
		a.buildGitCommitHeaderRow(tabID, st, row.Commit)
	case gitHistoryRowCommitLoading, gitHistoryRowCommitEmpty:
		ui.Row().Key(fmt.Sprintf("git-cm-st-%d-%s-%d", tabID, flat.commitSHA, flat.kind)).Style(s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
			a.buildGitGraphCanvasBox(st, flat.commitSHA, 0, true)
			lbl := locales.GitHistoryNoFiles
			if flat.kind == gitHistoryRowCommitLoading {
				lbl = locales.CommonLoading
			}
			ui.Box().Style(
				s.Grow(1), s.MinWidth(0), s.Margin(2, 4, 8, 6), s.Padding(12), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RBtn), s.BorderColor(cur.LineSoft)) }),
			).Children(func() {
				ui.Text(lbl).Style(s.FontSize(12), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
			})
		})
	case gitHistoryRowCommitFile:
		sha, path := flat.commitSHA, flat.filePath
		keyPrefix := "c:" + sha + ":"
		diffKey := keyPrefix + path
		ui.Row().Key(fmt.Sprintf("git-cm-f-%d-%s", tabID, diffKey)).Style(s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
			a.buildGitGraphCanvasBox(st, sha, 0, true)
			ui.Column().Style(
				s.Grow(1), s.MinWidth(0), s.Margin(0, 4, 0, 6), s.BorderWidth(0, 1, 0, 1),
				s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
			).Children(func() {
				a.buildGitDiffFileItem(gitDiffFileItemSpec{
					tabID:   tabID,
					st:      st,
					rowKey:  diffKey,
					diffKey: diffKey,
					path:    path,
					readItem: watchRev(panelRev, func() gitutil.DiffItem {
						fc, _ := a.findGitCommitFile(st, path)
						return refFileDiffItem(keyPrefix, fc)
					}),
					openFn:     watchRev(panelRev, func() bool { return st.CommitOpenFiles[path] }),
					indent:     10,
					showDir:    true,
					canSplitFn: canSplitFn,
					onToggle: func() {
						if fc, found := a.findGitCommitFile(st, path); found {
							a.toggleGitCommitFile(st, sha, fc)
						}
					},
					onEnsureLoad: func() {
						if fc, found := a.findGitCommitFile(st, path); found {
							a.loadGitCommitFileDiff(st, sha, fc)
						}
					},
				})
			})
		})
	}
}

func (a *view) buildGitCommitHeaderRow(tabID int, st *TabState, commit gitutil.CommitEntry) {
	c, pal, panelRev := ui.Current(), theme.Reader(), a.app.PanelSignals().GitRev
	sha := commit.SHA
	now := c.Now()
	expandedMemo := ui.NewMemo(watchRev(panelRev, func() bool { return st.ExpandedCommit == sha }))
	type commitRefsKey struct {
		count int
		refs  [2]string
	}
	refsMemo := ui.NewMemo(watchRev(panelRev, func() commitRefsKey {
		r, _, ok := a.lookupGitGraphRow(st, sha)
		if !ok || len(r.Commit.Refs) == 0 {
			return commitRefsKey{}
		}
		var out commitRefsKey
		out.count = min(2, len(r.Commit.Refs))
		copy(out.refs[:out.count], r.Commit.Refs[:out.count])
		return out
	}))
	ui.Row().Key(fmt.Sprintf("git-cm-wrap-%d-%s", tabID, sha)).Style(s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		a.buildGitGraphCanvasBox(st, sha, gitCommitRowHeight, false)

		faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
		metaFn := func() string {
			rel := formatGitRelativeTime(commit.Date, now, locales.In(c.Locale()))
			if rel != "" {
				return commit.Author + " · " + rel
			}
			return commit.Author
		}
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        fmt.Sprintf("git-cm-row-%d-%s", tabID, sha),
			Label:      func() string { return commit.Subject },
			Tone:       primitive.ToneGhost,
			Radius:     primitive.RadiusBtn,
			Height:     gitCommitRowHeight,
			Padding:    s.Padding(0, 6),
			Expanded:   expandedMemo.Get,
			ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0)},
			OnClick:    func() { a.toggleGitHistoryCommit(st, sha) },
			Children: func(primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(commit.Subject).Style(
							s.FontSize(13), s.SingleLine(true),
							s.TextColor(s.Palette.Text),
						)
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text(commit.ShortSHA).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(faintCol), s.SingleLine(true), s.NoShrink(true))
							ui.Text(metaFn).Style(s.FontSize(11.5), s.TextColor(faintCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						})
					})
					ui.DynamicOn(refsMemo.Get, func(rk commitRefsKey) {
						if rk.count == 0 {
							return
						}
						ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(4)).Children(func() {
							for i := range rk.count {
								refName := rk.refs[i]
								ui.Box().Style(
									s.MaxWidth(132), s.Padding(1, 5), s.BorderWidth(1),
									theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
										return s.Of(s.Radius(cur.RSM), s.Background(cur.Shell.MixOklab(cur.Card, 0.70)), s.BorderColor(cur.Line))
									}),
								).Tooltip(refName).Children(func() {
									ui.Text(refName).Style(
										s.FontSize(11.5), s.SingleLine(true),
										s.TextColor(s.Palette.TextMuted),
									)
								})
							}
						})
					})
				})
			},
		})
	})
}

func gitGraphLaneColor(index int, p theme.Palette) s.Color {
	cols := [6]s.Color{p.Accent, p.Ok, p.Violet, p.Warning, p.Danger, p.InkMuted}
	return cols[index%len(cols)]
}

func drawGitVerticalLine(painter *ui.Painter, x, y1, y2 float32, col s.Color) {
	if y2 <= y1 {
		return
	}
	painter.Fill(ui.Rect{X: x - gitGraphStrokeW*0.5, Y: y1, W: gitGraphStrokeW, H: y2 - y1}, col, 0)
}

func drawGitGraphCurve(painter *ui.Painter, x1, y1, x2, y2 float32, col s.Color) {
	if x1 == x2 {
		drawGitVerticalLine(painter, x1, y1, y2, col)
		return
	}
	mx := (x1 + x2) * 0.5
	my := (y1 + y2) * 0.5
	dy := y2 - y1
	path := (&ui.Path{}).MoveTo(x1, y1).
		QuadTo(x1, y1+dy*0.45, mx, my).
		QuadTo(x2, y2-dy*0.45, x2, y2)
	painter.StrokePath(path, gitGraphStrokeW, col)
}

func drawGitCommitGraphRow(painter *ui.Painter, r ui.Rect, row gitutil.GraphRow, p theme.Palette) {
	laneX := func(lane int) float32 {
		return r.X + float32(lane)*GitGraphLaneWidth + GitGraphLaneWidth*0.5
	}
	midY := r.Y + r.H*0.5

	for _, line := range row.Through {
		drawGitVerticalLine(painter, laneX(line.Lane), r.Y, r.Y+r.H, gitGraphLaneColor(line.Colour, p).Alpha(gitGraphOpacity))
	}
	nodeX := laneX(row.Lane)
	nodeCol := gitGraphLaneColor(row.Colour, p)
	drawGitVerticalLine(painter, nodeX, r.Y, midY, nodeCol.Alpha(gitGraphOpacity))

	for _, mLine := range row.Merges {
		drawGitGraphCurve(painter, laneX(mLine.Lane), r.Y, nodeX, midY, gitGraphLaneColor(mLine.Colour, p).Alpha(gitGraphOpacity))
	}
	for _, oLine := range row.Out {
		drawGitGraphCurve(painter, nodeX, midY, laneX(oLine.Lane), r.Y+r.H, gitGraphLaneColor(oLine.Colour, p).Alpha(gitGraphOpacity))
	}

	// 合并提交画空心圆，普通提交画实心圆（painter.Border 为内描边，外扩半线宽以对齐原居中描边直径）。
	const dotR float32 = 3.5
	const outerR float32 = dotR + gitGraphStrokeW*0.5
	dotRect := ui.Rect{X: nodeX - dotR, Y: midY - dotR, W: dotR * 2, H: dotR * 2}
	strokeRect := ui.Rect{X: nodeX - outerR, Y: midY - outerR, W: outerR * 2, H: outerR * 2}
	fillCol := nodeCol
	if len(row.Commit.Parents) > 1 {
		fillCol = p.Shell
	}
	painter.Fill(dotRect, fillCol, dotR)
	painter.Border(strokeRect, nodeCol, gitGraphStrokeW, outerR)
}

func drawGitCommitThroughGraph(painter *ui.Painter, r ui.Rect, row gitutil.GraphRow, p theme.Palette) {
	var seen [64]bool
	var colByLane [64]int
	var overflow map[int]int
	maxLane := -1
	record := func(lane, colour int) {
		if lane >= 0 && lane < len(seen) {
			seen[lane] = true
			colByLane[lane] = colour
			if lane > maxLane {
				maxLane = lane
			}
			return
		}
		if overflow == nil {
			overflow = map[int]int{}
		}
		overflow[lane] = colour
	}
	for _, line := range row.Through {
		record(line.Lane, line.Colour)
	}
	for _, line := range row.Out {
		record(line.Lane, line.Colour)
	}
	for lane := 0; lane <= maxLane; lane++ {
		if !seen[lane] {
			continue
		}
		x := r.X + float32(lane)*GitGraphLaneWidth + GitGraphLaneWidth*0.5
		drawGitVerticalLine(painter, x, r.Y, r.Y+r.H, gitGraphLaneColor(colByLane[lane], p).Alpha(gitGraphOpacity))
	}
	for lane, colour := range overflow {
		x := r.X + float32(lane)*GitGraphLaneWidth + GitGraphLaneWidth*0.5
		drawGitVerticalLine(painter, x, r.Y, r.Y+r.H, gitGraphLaneColor(colour, p).Alpha(gitGraphOpacity))
	}
}

func recordCommitOneshotSpend(
	ctx context.Context,
	ag *agent.Kernel,
	sessionID string,
	cfg pane.ComposerModel,
	pricing *llm.ModelPricing,
	usage pluginapi.EngineTurnUsage,
	startedAt int64,
) {
	if ag == nil || strings.TrimSpace(sessionID) == "" || usage.InputTokens+usage.OutputTokens+usage.CacheReadTokens+usage.CacheWriteTokens <= 0 {
		return
	}
	nowMs, turns := time.Now().UnixMilli(), 1
	if err := ag.RecordSpend(ctx, agent.TurnSpendInput{
		Record: session.SpendRecord{
			SessionID:  sessionID,
			Timestamp:  nowMs,
			Provider:   cmp.Or(strings.TrimSpace(cfg.AgentID), strings.TrimSpace(cfg.ProviderID)),
			Model:      cfg.ModelID,
			Input:      max(0, usage.InputTokens),
			Output:     max(0, usage.OutputTokens),
			CacheRead:  max(0, usage.CacheReadTokens),
			CacheWrite: max(0, usage.CacheWriteTokens),
			Turns:      &turns,
		},
		StartedAt:  startedAt,
		FinishedAt: nowMs,
		Pricing:    pricing,
	}); err != nil {
		log.Printf("plume: git commit oneshot record spend (session=%q) failed: %v", sessionID, err)
	}
}
