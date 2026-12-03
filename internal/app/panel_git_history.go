// panel_git_history.go 渲染对齐 Electron HistoryView 与 CommitGraph 的提交历史列表、分支曲线图谱及展开提交 Diff。
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/ui/layout"
)

const (
	gitCommitRowHeight float32 = 46
	gitGraphLaneWidth  float32 = 13
	gitGraphStrokeW    float32 = 1.5
	gitGraphOpacity    float32 = 0.85
)

func (a *app) loadGitHistory(st *gitPanelState, force bool) {
	if st == nil || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	if !force && (st.historyLoaded || st.historyLoading) {
		return
	}
	st.historyLoading = true
	st.historyGen++
	gen := st.historyGen
	root := st.status.Root
	update := a.update
	go func() {
		commits, err := gitutil.Log(context.Background(), root, 80)
		update(func() {
			if st.historyGen != gen {
				return
			}
			st.historyLoading = false
			st.historyLoaded = true
			if err != nil {
				st.commits = nil
				st.commitsRev++
				return
			}
			st.commits = commits
			st.commitsRev++
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) toggleGitHistoryCommit(st *gitPanelState, sha string) {
	if st == nil || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	st.ensureMaps()
	if st.expandedCommit == sha {
		st.expandedCommit = ""
		st.commitFiles = nil
		st.commitFilesLoading = false
		return
	}
	st.expandedCommit = sha
	st.commitFiles = nil
	st.commitFilesLoading = true
	st.commitOpenFiles = map[string]bool{}
	st.commitFilesGen++
	gen := st.commitFilesGen
	root := st.status.Root
	update := a.update
	go func() {
		files, err := gitutil.CommitFiles(context.Background(), root, sha)
		update(func() {
			if st.commitFilesGen != gen || st.expandedCommit != sha {
				return
			}
			st.commitFilesLoading = false
			if err != nil {
				st.commitFiles = nil
				return
			}
			st.commitFiles = files
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) toggleGitCommitFile(st *gitPanelState, sha string, ch gitutil.RefFileChange) {
	st.ensureMaps()
	key := "c:" + sha + ":" + ch.Path
	if st.commitOpenFiles[ch.Path] {
		delete(st.commitOpenFiles, ch.Path)
		return
	}
	st.commitOpenFiles[ch.Path] = true
	fileCopy := ch
	a.loadGitDiffCacheEntry(st, key, ch.Path, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.CommitFileDiffDetail(ctx, root, sha, fileCopy)
	})
}

func (a *app) buildGitHistoryView(c *ui.Context, tab *panelTab, st *gitPanelState, p palette) {
	m := locales.In(c.Locale())
	if !st.historyLoaded && !st.historyLoading {
		a.loadGitHistory(st, false)
	}
	if st.historyLoading && len(st.commits) == 0 {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
			ui.Text(c, m.CommonLoading()).FontSize(12.5).TextColor(p.inkFaint)
		})
		return
	}
	if len(st.commits) == 0 {
		panelPlaceholder(c, p, placeholderSpec{
			key:       fmt.Sprintf("git-hist-empty-%d", tab.id),
			icon:      iconGitCommit,
			iconSize:  30,
			iconColor: p.inkFaint,
			title:     m.GitHistoryNoCommits(),
			subtitle:  m.GitHistoryAfterCommit(),
			subColor:  p.inkMuted,
			subSize:   13,
			gap:       8,
		})
		return
	}

	headSHA := ""
	if len(st.commits) > 0 {
		headSHA = st.commits[0].SHA
	}
	if st.cachedGraphRev != st.commitsRev || st.cachedGraphCount != len(st.commits) || st.cachedGraphHeadSHA != headSHA || len(st.cachedGraphRows) != len(st.commits) {
		st.cachedGraphRows = gitutil.BuildCommitGraph(st.commits)
		st.cachedGraphWidths = gitutil.CommitGraphWidths(st.cachedGraphRows, gitGraphLaneWidth)
		st.cachedGraphRev = st.commitsRev
		st.cachedGraphCount = len(st.commits)
		st.cachedGraphHeadSHA = headSHA
	}
	rows := st.cachedGraphRows
	widths := st.cachedGraphWidths
	now := c.Now()

	host := ui.Box(c.Key(fmt.Sprintf("git-hist-wrap-%d", tab.id))).Grow(1).MinHeight(0).FillWidth()
	canSplit := host.Bounds().W == 0 || host.Bounds().W >= gitSplitMinWidth

	host.Children(func() {
		scroll := ui.Scroll(c.Key(fmt.Sprintf("git-hist-scroll-%d", tab.id))).Fill().
			TrackScroll(&st.historyScroll).ScrollbarStyle(layout.ScrollbarStyle(p.core))
		scroll.Children(func() {
			ui.Column(c.Key(fmt.Sprintf("git-hist-list-%d", tab.id))).FillWidth().Padding(4, 6, 10, 6).Children(func() {
				for idx, row := range rows {
					r := row
					w := widths[idx]
					expanded := st.expandedCommit == r.Commit.SHA
					a.buildGitCommitRow(c, tab.id, st, r, w, expanded, canSplit, now, p, m)
				}
			})
		})
		buildGitScrollFades(c, fmt.Sprintf("git-hist-fade-%d", tab.id), &st.historyScroll, host.Bounds().H, p.shell, len(st.commitOpenFiles) == 0)
	})
}

func (a *app) buildGitCommitRow(c *ui.Context, tabID int, st *gitPanelState, row gitutil.GraphRow, graphW float32, expanded, canSplit bool, now time.Time, p palette, m locales.Messages) {
	commit := row.Commit
	ui.Column(c.Key(fmt.Sprintf("git-cm-wrap-%d-%s", tabID, commit.SHA))).FillWidth().Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Stretch).Children(func() {
			ui.Box(c).Width(graphW).Height(gitCommitRowHeight).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
				drawGitCommitGraphRow(painter, r, row, p)
			})

			btn := ui.ButtonBase(c.Key(fmt.Sprintf("git-cm-row-%d-%s", tabID, commit.SHA))).Grow(1).MinWidth(0).
				Height(gitCommitRowHeight).Padding(0, 6).Radius(p.rBtn).Cursor(ui.CursorPointer).
				Expanded(expanded).Label(commit.Subject)
			bg := ui.Transparent
			if btn.Hovered() {
				bg = p.cardHover
			}
			p.hover(btn.Background(bg))

			rel := formatGitRelativeTime(commit.Date, now, m)
			meta := commit.Author
			if rel != "" {
				meta = commit.Author + " · " + rel
			}
			btn.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, commit.Subject).FontSize(13).TextColor(p.ink).SingleLine()
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, commit.ShortSHA).Font("monospace").FontSize(11.5).TextColor(p.inkFaint).SingleLine().Shrink(0)
							ui.Text(c, meta).FontSize(11.5).TextColor(p.inkFaint).SingleLine().Grow(1).MinWidth(0)
						})
					})
					if len(commit.Refs) > 0 {
						refBg := p.shell.MixOklab(p.card, 0.70)
						ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
							limit := min(2, len(commit.Refs))
							for i := range limit {
								ref := commit.Refs[i]
								ui.Box(c).MaxWidth(132).Padding(1, 5).Radius(p.rSM).
									Background(refBg).Border(1, p.line).Tooltip(ref).Children(func() {
									ui.Text(c, ref).FontSize(11.5).TextColor(p.inkMuted).SingleLine()
								})
							}
						})
					}
				})
			})
			btn.OnClick(func() { a.toggleGitHistoryCommit(st, commit.SHA) })
		})

		if expanded {
			ui.Row(c.Key(fmt.Sprintf("git-cm-exp-%d-%s", tabID, commit.SHA))).FillWidth().AlignItems(ui.Stretch).Children(func() {
				ui.Box(c).Width(graphW).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
					drawGitCommitThroughGraph(painter, r, row, p)
				})
				ui.Column(c).Grow(1).MinWidth(0).Margin(2, 4, 8, 6).Radius(p.rBtn).
					Border(1, p.lineSoft).Clip().Children(func() {
					switch {
					case st.commitFilesLoading:
						ui.Box(c).FillWidth().Padding(12).Center().Children(func() {
							ui.Text(c, m.CommonLoading()).FontSize(12).TextColor(p.inkFaint)
						})
					case len(st.commitFiles) == 0:
						ui.Box(c).FillWidth().Padding(16, 12).Center().Children(func() {
							ui.Text(c, m.GitHistoryNoFiles()).FontSize(12.5).TextColor(p.inkFaint)
						})
					default:
						for _, f := range st.commitFiles {
							fc := f
							item := gitutil.DiffItem{
								Key:     "c:" + commit.SHA + ":" + fc.Path,
								Path:    fc.Path,
								OldPath: fc.OldPath,
								Status:  fc.Status,
								Added:   fc.Added,
								Removed: fc.Removed,
								Binary:  fc.Binary,
							}
							a.buildGitDiffFileItem(c, tabID, st, item, st.commitOpenFiles[fc.Path], 10, true, canSplit, func() {
								a.toggleGitCommitFile(st, commit.SHA, fc)
							}, nil, p)
						}
					}
				})
			})
		}
	})
}

func gitGraphLaneColor(index int, p palette) ui.Color {
	cols := [6]ui.Color{p.accent, p.ok, p.violet, p.warning, p.danger, p.inkMuted}
	return cols[index%len(cols)]
}

func drawGitVerticalLine(painter *ui.Painter, x, y1, y2 float32, col ui.Color) {
	if y2 <= y1 {
		return
	}
	painter.Fill(ui.Rect{X: x - gitGraphStrokeW*0.5, Y: y1, W: gitGraphStrokeW, H: y2 - y1}, col, 0)
}

func drawGitGraphCurve(painter *ui.Painter, x1, y1, x2, y2 float32, col ui.Color) {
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

func drawGitCommitGraphRow(painter *ui.Painter, r ui.Rect, row gitutil.GraphRow, p palette) {
	laneX := func(lane int) float32 {
		return r.X + float32(lane)*gitGraphLaneWidth + gitGraphLaneWidth*0.5
	}
	midY := r.Y + r.H*0.5

	for _, line := range row.Through {
		x := laneX(line.Lane)
		col := gitGraphLaneColor(line.Colour, p).Alpha(gitGraphOpacity)
		drawGitVerticalLine(painter, x, r.Y, r.Y+r.H, col)
	}
	nodeX := laneX(row.Lane)
	nodeCol := gitGraphLaneColor(row.Colour, p)
	drawGitVerticalLine(painter, nodeX, r.Y, midY, nodeCol.Alpha(gitGraphOpacity))

	for _, mLine := range row.Merges {
		col := gitGraphLaneColor(mLine.Colour, p).Alpha(gitGraphOpacity)
		drawGitGraphCurve(painter, laneX(mLine.Lane), r.Y, nodeX, midY, col)
	}
	for _, oLine := range row.Out {
		col := gitGraphLaneColor(oLine.Colour, p).Alpha(gitGraphOpacity)
		drawGitGraphCurve(painter, nodeX, midY, laneX(oLine.Lane), r.Y+r.H, col)
	}

	// 合并提交画空心圆，普通提交画实心圆（painter.Stroke 为内描边，外扩半线宽以对齐原居中描边直径）。
	const dotR float32 = 3.5
	const outerR float32 = dotR + gitGraphStrokeW*0.5
	dotRect := ui.Rect{X: nodeX - dotR, Y: midY - dotR, W: dotR * 2, H: dotR * 2}
	strokeRect := ui.Rect{X: nodeX - outerR, Y: midY - outerR, W: outerR * 2, H: outerR * 2}
	fillCol := nodeCol
	if len(row.Commit.Parents) > 1 {
		fillCol = p.shell
	}
	painter.Fill(dotRect, fillCol, dotR)
	painter.Stroke(strokeRect, nodeCol, outerR, gitGraphStrokeW)
}

func drawGitCommitThroughGraph(painter *ui.Painter, r ui.Rect, row gitutil.GraphRow, p palette) {
	// 泳道数通常 <= 8，优先用栈数组去重，超 64 泳道极端仓库自动回退到 map。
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
		x := r.X + float32(lane)*gitGraphLaneWidth + gitGraphLaneWidth*0.5
		col := gitGraphLaneColor(colByLane[lane], p).Alpha(gitGraphOpacity)
		drawGitVerticalLine(painter, x, r.Y, r.Y+r.H, col)
	}
	for lane, colour := range overflow {
		x := r.X + float32(lane)*gitGraphLaneWidth + gitGraphLaneWidth*0.5
		col := gitGraphLaneColor(colour, p).Alpha(gitGraphOpacity)
		drawGitVerticalLine(painter, x, r.Y, r.Y+r.H, col)
	}
}
