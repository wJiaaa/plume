// panel_git_history.go 渲染对齐 Electron HistoryView 与 CommitGraph 的提交历史列表、分支曲线图谱及展开提交 Diff。
package git

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	gitCommitRowHeight float32 = 46
	GitGraphLaneWidth  float32 = 13
	gitGraphStrokeW    float32 = 1.5
	gitGraphOpacity    float32 = 0.85
)

func (a *view) loadGitHistory(st *state.GitPanelState, force bool) {
	if st == nil || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	if !force && (st.HistoryLoaded || st.HistoryLoading) {
		return
	}
	st.HistoryLoading = true
	st.HistoryGen++
	gen := st.HistoryGen
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		commits, err := gitutil.Log(context.Background(), root, 80)
		update(func() {
			if st.HistoryGen != gen {
				return
			}
			st.HistoryLoading = false
			st.HistoryLoaded = true
			if err != nil {
				st.Commits = nil
				st.CommitsRev++
				return
			}
			st.Commits = commits
			st.CommitsRev++
			a.host.NotifyPopoutWindows()
		})
	}()
}

func (a *view) toggleGitHistoryCommit(st *state.GitPanelState, sha string) {
	if st == nil || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	st.EnsureMaps()
	if st.ExpandedCommit == sha {
		st.ExpandedCommit = ""
		st.CommitFiles = nil
		st.CommitFilesLoading = false
		return
	}
	st.ExpandedCommit = sha
	st.CommitFiles = nil
	st.CommitFilesLoading = true
	st.CommitOpenFiles = map[string]bool{}
	st.CommitFilesGen++
	gen := st.CommitFilesGen
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		files, err := gitutil.CommitFiles(context.Background(), root, sha)
		update(func() {
			if st.CommitFilesGen != gen || st.ExpandedCommit != sha {
				return
			}
			st.CommitFilesLoading = false
			if err != nil {
				st.CommitFiles = nil
				return
			}
			st.CommitFiles = files
			a.host.NotifyPopoutWindows()
		})
	}()
}

func (a *view) toggleGitCommitFile(st *state.GitPanelState, sha string, ch gitutil.RefFileChange) {
	st.EnsureMaps()
	key := "c:" + sha + ":" + ch.Path
	if st.CommitOpenFiles[ch.Path] {
		delete(st.CommitOpenFiles, ch.Path)
		return
	}
	st.CommitOpenFiles[ch.Path] = true
	fileCopy := ch
	a.loadGitDiffCacheEntry(st, key, ch.Path, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.CommitFileDiffDetail(ctx, root, sha, fileCopy)
	})
}

func (a *view) buildGitHistoryView(c *ui.Context, tab *state.PanelTab, st *state.GitPanelState, p theme.Palette) {
	m := locales.In(c.Locale())
	if !st.HistoryLoaded && !st.HistoryLoading {
		a.loadGitHistory(st, false)
	}
	if st.HistoryLoading && len(st.Commits) == 0 {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
			ui.Text(c, m.CommonLoading()).FontSize(12.5).TextColor(p.InkFaint)
		})
		return
	}
	if len(st.Commits) == 0 {
		kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
			Key:       fmt.Sprintf("git-hist-empty-%d", tab.Id),
			Icon:      icons.GitCommit,
			IconSize:  30,
			IconColor: p.InkFaint,
			Title:     m.GitHistoryNoCommits(),
			Subtitle:  m.GitHistoryAfterCommit(),
			SubColor:  p.InkMuted,
			SubSize:   13,
			Gap:       8,
		})
		return
	}

	headSHA := ""
	if len(st.Commits) > 0 {
		headSHA = st.Commits[0].SHA
	}
	if st.CachedGraphRev != st.CommitsRev || st.CachedGraphCount != len(st.Commits) || st.CachedGraphHeadSHA != headSHA || len(st.CachedGraphRows) != len(st.Commits) {
		st.CachedGraphRows = gitutil.BuildCommitGraph(st.Commits)
		st.CachedGraphWidths = gitutil.CommitGraphWidths(st.CachedGraphRows, GitGraphLaneWidth)
		st.CachedGraphRev = st.CommitsRev
		st.CachedGraphCount = len(st.Commits)
		st.CachedGraphHeadSHA = headSHA
	}
	rows := st.CachedGraphRows
	widths := st.CachedGraphWidths
	now := c.Now()

	host := ui.Box(c.Key(fmt.Sprintf("git-hist-wrap-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth()
	canSplit := host.Bounds().W == 0 || host.Bounds().W >= gitSplitMinWidth

	host.Children(func() {
		layout.NativeScroll(c, p, fmt.Sprintf("git-hist-scroll-%d", tab.Id), &st.HistoryScroll, layout.NativeScrollOptions{
			Reduced:     a.ReduceMotion(c),
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column(c.Key(fmt.Sprintf("git-hist-list-%d", tab.Id))).FillWidth().Padding(4, 6, 10, 6).Children(func() {
				for idx, row := range rows {
					r := row
					w := widths[idx]
					expanded := st.ExpandedCommit == r.Commit.SHA
					a.buildGitCommitRow(c, tab.Id, st, r, w, expanded, canSplit, now, p, m)
				}
			})
		}).Fill()
		buildGitScrollFades(c, fmt.Sprintf("git-hist-fade-%d", tab.Id), &st.HistoryScroll, host.Bounds().H, p.Shell, len(st.CommitOpenFiles) == 0)
	})
}

func (a *view) buildGitCommitRow(c *ui.Context, tabID int, st *state.GitPanelState, row gitutil.GraphRow, graphW float32, expanded, canSplit bool, now time.Time, p theme.Palette, m locales.Messages) {
	commit := row.Commit
	ui.Column(c.Key(fmt.Sprintf("git-cm-wrap-%d-%s", tabID, commit.SHA))).FillWidth().Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Stretch).Children(func() {
			ui.Box(c).Width(graphW).Height(gitCommitRowHeight).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
				drawGitCommitGraphRow(painter, r, row, p)
			})

			btn := ui.ButtonBase(c.Key(fmt.Sprintf("git-cm-row-%d-%s", tabID, commit.SHA))).Grow(1).MinWidth(0).
				Height(gitCommitRowHeight).Padding(0, 6).Radius(p.RBtn).Cursor(ui.CursorPointer).
				Expanded(expanded).Label(commit.Subject)
			bg := ui.Transparent
			if btn.Hovered() {
				bg = p.CardHover
			}
			p.Hover(btn.Background(bg))

			rel := formatGitRelativeTime(commit.Date, now, m)
			meta := commit.Author
			if rel != "" {
				meta = commit.Author + " · " + rel
			}
			btn.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, commit.Subject).FontSize(13).TextColor(p.Ink).SingleLine()
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, commit.ShortSHA).Font("monospace").FontSize(11.5).TextColor(p.InkFaint).SingleLine().Shrink(0)
							ui.Text(c, meta).FontSize(11.5).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
						})
					})
					if len(commit.Refs) > 0 {
						refBg := p.Shell.MixOklab(p.Card, 0.70)
						ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
							limit := min(2, len(commit.Refs))
							for i := range limit {
								ref := commit.Refs[i]
								ui.Box(c).MaxWidth(132).Padding(1, 5).Radius(p.RSM).
									Background(refBg).Border(1, p.Line).Tooltip(ref).Children(func() {
									ui.Text(c, ref).FontSize(11.5).TextColor(p.InkMuted).SingleLine()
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
				ui.Column(c).Grow(1).MinWidth(0).Margin(2, 4, 8, 6).Radius(p.RBtn).
					Border(1, p.LineSoft).Clip().Children(func() {
					switch {
					case st.CommitFilesLoading:
						ui.Box(c).FillWidth().Padding(12).Center().Children(func() {
							ui.Text(c, m.CommonLoading()).FontSize(12).TextColor(p.InkFaint)
						})
					case len(st.CommitFiles) == 0:
						ui.Box(c).FillWidth().Padding(16, 12).Center().Children(func() {
							ui.Text(c, m.GitHistoryNoFiles()).FontSize(12.5).TextColor(p.InkFaint)
						})
					default:
						for _, f := range st.CommitFiles {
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
							a.buildGitDiffFileItem(c, tabID, st, item, st.CommitOpenFiles[fc.Path], 10, true, canSplit, false, func() {
								a.toggleGitCommitFile(st, commit.SHA, fc)
							}, nil, p)
						}
					}
				})
			})
		}
	})
}

func gitGraphLaneColor(index int, p theme.Palette) ui.Color {
	cols := [6]ui.Color{p.Accent, p.Ok, p.Violet, p.Warning, p.Danger, p.InkMuted}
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

func drawGitCommitGraphRow(painter *ui.Painter, r ui.Rect, row gitutil.GraphRow, p theme.Palette) {
	laneX := func(lane int) float32 {
		return r.X + float32(lane)*GitGraphLaneWidth + GitGraphLaneWidth*0.5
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
		fillCol = p.Shell
	}
	painter.Fill(dotRect, fillCol, dotR)
	painter.Stroke(strokeRect, nodeCol, outerR, gitGraphStrokeW)
}

func drawGitCommitThroughGraph(painter *ui.Painter, r ui.Rect, row gitutil.GraphRow, p theme.Palette) {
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
		x := r.X + float32(lane)*GitGraphLaneWidth + GitGraphLaneWidth*0.5
		col := gitGraphLaneColor(colByLane[lane], p).Alpha(gitGraphOpacity)
		drawGitVerticalLine(painter, x, r.Y, r.Y+r.H, col)
	}
	for lane, colour := range overflow {
		x := r.X + float32(lane)*GitGraphLaneWidth + GitGraphLaneWidth*0.5
		col := gitGraphLaneColor(colour, p).Alpha(gitGraphOpacity)
		drawGitVerticalLine(painter, x, r.Y, r.Y+r.H, col)
	}
}
