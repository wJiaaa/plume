// panel_git_changes_flat.go 负责将 Git 改动视图（平铺与树形）和分支对比统一拍平为稳定值行切片，供 ui.List 虚拟化渲染。
package git

import (
	"context"
	"fmt"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type gitFlatRowKind uint8

const (
	gitFlatRowSection gitFlatRowKind = iota
	gitFlatRowDivider
	gitFlatRowDir
	gitFlatRowFile
	gitFlatRowTruncated
)

// gitFlatRow 是改动列表（平铺/树形）与分支对比列表的稳定值行模型。
// 仅承载结构身份与缩进布局字段，严禁写入可变统计或展开态，确保 StatusRev 递增时 ui.List 零重建保留行实例。
type gitFlatRow struct {
	kind    gitFlatRowKind
	repo    string
	section string // "staged", "unstaged", "compare"
	path    string
	depth   int
	showDir bool
}

func indexGitTreeNodesByPath(root *gitutil.TreeNode) map[string]*gitutil.TreeNode {
	if root == nil {
		return nil
	}
	out := map[string]*gitutil.TreeNode{}
	var walk func(nodes []*gitutil.TreeNode)
	walk = func(nodes []*gitutil.TreeNode) {
		for _, n := range nodes {
			if n == nil || n.IsFile {
				continue
			}
			out[n.Path] = n
			walk(n.Children)
		}
	}
	walk(root.Children)
	return out
}

func (a *view) ensureGitChangeTree(st *TabState, staged bool) (*gitutil.TreeNode, map[string]*gitutil.TreeNode) {
	cache, _, _ := a.ensureGitChangesCache(st)
	if staged {
		if cache.stagedTree == nil {
			cache.stagedTree = gitutil.BuildCompactTree(cache.stagedItems)
			cache.stagedTreeByPath = indexGitTreeNodesByPath(cache.stagedTree)
		}
		return cache.stagedTree, cache.stagedTreeByPath
	}
	if cache.unstagedTree == nil {
		cache.unstagedTree = gitutil.BuildCompactTree(cache.unstagedItems)
		cache.unstagedTreeByPath = indexGitTreeNodesByPath(cache.unstagedTree)
	}
	return cache.unstagedTree, cache.unstagedTreeByPath
}

func appendFlattenedTreeRows(
	out []gitFlatRow,
	repo, scopeKey string,
	nodes []*gitutil.TreeNode,
	depth int,
	collapsed map[string]bool,
) []gitFlatRow {
	for _, node := range nodes {
		if node == nil {
			continue
		}
		if node.IsFile && node.File != nil {
			out = append(out, gitFlatRow{
				kind:    gitFlatRowFile,
				repo:    repo,
				section: scopeKey,
				path:    node.File.Path,
				depth:   depth,
				showDir: false,
			})
			continue
		}
		out = append(out, gitFlatRow{
			kind:    gitFlatRowDir,
			repo:    repo,
			section: scopeKey,
			path:    node.Path,
			depth:   depth,
		})
		if !collapsed[scopeKey+":"+node.Path] {
			out = appendFlattenedTreeRows(out, repo, scopeKey, node.Children, depth+1, collapsed)
		}
	}
	return out
}

func (a *view) flattenGitChangesRows(st *TabState, treeView bool) []gitFlatRow {
	cache, _, _ := a.ensureGitChangesCache(st)
	repo := st.Status.Root
	hasStaged := len(cache.stagedItems) > 0
	hasUnstaged := len(cache.unstagedItems) > 0
	if !hasStaged && !hasUnstaged {
		return nil
	}
	capHint := len(cache.stagedItems) + len(cache.unstagedItems) + 4
	out := make([]gitFlatRow, 0, capHint)

	appendSection := func(staged bool, scopeKey string, items []gitutil.DiffItem) {
		out = append(out, gitFlatRow{kind: gitFlatRowSection, repo: repo, section: scopeKey})
		if treeView {
			rootTree, _ := a.ensureGitChangeTree(st, staged)
			if rootTree != nil {
				out = appendFlattenedTreeRows(out, repo, scopeKey, rootTree.Children, 0, st.CollapsedDirs)
			}
			return
		}
		for _, it := range items {
			out = append(out, gitFlatRow{
				kind:    gitFlatRowFile,
				repo:    repo,
				section: scopeKey,
				path:    it.Path,
				depth:   0,
				showDir: true,
			})
		}
	}

	if hasStaged {
		appendSection(true, "staged", cache.stagedItems)
	}
	if hasStaged && hasUnstaged {
		out = append(out, gitFlatRow{kind: gitFlatRowDivider, repo: repo})
	}
	if hasUnstaged {
		appendSection(false, "unstaged", cache.unstagedItems)
	}
	if st.Status.TruncatedCount > 0 {
		out = append(out, gitFlatRow{kind: gitFlatRowTruncated, repo: repo})
	}
	return out
}

func (a *view) buildGitFlatDirRow(tabID int, st *TabState, row gitFlatRow) {
	staged := row.section == "staged"
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	indent := gitTreeIndentBase + float32(row.depth)*gitTreeIndentStep
	dirKey := row.section + ":" + row.path

	expMemo := ui.NewMemo(watchRev(panelRev, func() bool {
		return !st.CollapsedDirs[dirKey]
	}))
	nameFn := watchRev(panelRev, func() string {
		_, byPath := a.ensureGitChangeTree(st, staged)
		if n := byPath[row.path]; n != nil {
			return n.Name
		}
		return filepath.Base(row.path)
	})
	statsFn := func() (int, int) {
		_ = panelRev.Get()
		_, byPath := a.ensureGitChangeTree(st, staged)
		if n := byPath[row.path]; n != nil {
			return n.Added, n.Removed
		}
		return 0, 0
	}

	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:       fmt.Sprintf("git-tree-dir-%d-%s|%s", tabID, row.repo, dirKey),
		Label:     nameFn,
		Tone:      primitive.ToneGhost,
		Radius:    primitive.RadiusNone,
		FillWidth: true,
		Height:    30,
		Padding:   s.Padding(0, 12, 0, indent),
		Expanded:  expMemo.Get,
		ExtraStyle: []s.Attr{
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		},
		OnClick: func() {
			if st.CollapsedDirs[dirKey] {
				delete(st.CollapsedDirs, dirKey)
			} else {
				st.CollapsedDirs[dirKey] = true
			}
			a.app.PanelSignals().BumpGit()
		},
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				chevronColor := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
				anim.RotatingChevron(expMemo.Get, 11, chevronColor, 0, false).Style(
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.GroupHover(s.TextColor(cur.InkMuted))
					}),
				)
				ui.Icon(func() *ui.SVG {
					if expMemo.Get() {
						return icons.FolderOpen
					}
					return icons.Folder
				}).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(func() s.Color {
					if expMemo.Get() {
						return pal.Get().Accent.Alpha(0.80)
					}
					return pal.Get().InkFaint
				}))
				ui.Text(nameFn).Style(
					s.FontSize(12.5), s.FontWeight(500), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.TextColor(cur.InkMuted), s.GroupHover(s.TextColor(cur.Ink)))
					}),
				)
				ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(func() {
					buildGitReactiveStatRow(statsFn, true)
					ui.Box().Style(s.Width(18), s.NoShrink(true))
				})
			})
		},
	})
}

func buildGitTruncatedFooterRow(key string, countFn func() int) {
	pal := theme.Reader()
	ui.Box().Key(key).Style(s.Width(s.Fill), s.Padding(10, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(func() string {
			return locales.GitDiffFilesTruncated(countFn(), gitutil.MaxDiffFilesLimit)
		}).Style(s.FontSize(12), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
	})
}

func (a *view) renderGitChangeFlatRow(tabID int, st *TabState, row gitFlatRow, canSplitFn func() bool) {
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	switch row.kind {
	case gitFlatRowSection:
		a.buildGitChangeSectionBar(tabID, st, row.section == "staged")
	case gitFlatRowDivider:
		ui.Column().Key(fmt.Sprintf("git-div-%d-%s", tabID, row.repo)).Style(s.Width(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(8), s.NoShrink(true))
			ui.Box().Style(
				s.Width(s.Fill), s.Height(1), s.NoShrink(true),
				s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
			)
		})
	case gitFlatRowDir:
		a.buildGitFlatDirRow(tabID, st, row)
	case gitFlatRowFile:
		indent := float32(10)
		if !row.showDir {
			indent = gitTreeIndentBase + float32(row.depth)*gitTreeIndentStep
		}
		a.buildGitChangeFileRow(tabID, st, gitChangeRowID{repo: row.repo, section: row.section, path: row.path}, indent, row.showDir, canSplitFn)
	case gitFlatRowTruncated:
		buildGitTruncatedFooterRow(
			fmt.Sprintf("git-ch-trunc-%d-%s", tabID, row.repo),
			watchRev(panelRev, func() int { return st.Status.TruncatedCount }),
		)
	}
}

func (a *view) buildGitChangeSectionBar(tabID int, st *TabState, staged bool) {
	scopeKey, titleFn := "unstaged", locales.GitScopeUnstaged
	if staged {
		scopeKey, titleFn = "staged", locales.GitScopeStaged
	}
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	busyFn := a.gitBusyReader(st)

	countFn := watchRev(panelRev, func() int {
		cache, _, _ := a.ensureGitChangesCache(st)
		if staged {
			return len(cache.stagedItems)
		}
		return len(cache.unstagedItems)
	})
	statsFn := func() (int, int) {
		_ = panelRev.Get()
		cache, _, _ := a.ensureGitChangesCache(st)
		if staged {
			return cache.stagedAdded, cache.stagedRemoved
		}
		return cache.unstagedAdded, cache.unstagedRemoved
	}

	buildGitSectionBar(fmt.Sprintf("git-sec-%s-%d", scopeKey, tabID), titleFn, countFn, statsFn, func() {
		if staged {
			action.IconButton(action.IconSpec{
				Key:        fmt.Sprintf("git-unstage-all-%d", tabID),
				Icon:       icons.Minus,
				Label:      locales.GitUnstageAll,
				Tooltip:    locales.GitUnstageAll,
				Size:       22,
				IconSize:   13,
				Radius:     pal.Peek().RBtn,
				Disabled:   busyFn,
				ShrinkZero: true,
				OnClick: func() {
					repoRoot := st.Status.Root
					a.runGitMutation(st, locales.GitUnstage(), func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, gitutil.FileChange{})
					}, func() {
						a.syncCommentsAfterUnstage(repoRoot, gitutil.FileChange{})
					})
				},
			})
			return
		}
		action.IconButton(action.IconSpec{
			Key:        fmt.Sprintf("git-stage-all-%d", tabID),
			Icon:       icons.Plus,
			Label:      locales.GitStageAll,
			Tooltip:    locales.GitStageAll,
			Size:       22,
			IconSize:   13,
			Radius:     pal.Peek().RBtn,
			Disabled:   busyFn,
			ShrinkZero: true,
			OnClick: func() {
				repoRoot := st.Status.Root
				a.runGitMutation(st, locales.GitStageAll(), func(ctx context.Context, root string) error {
					return gitutil.Stage(ctx, root, "")
				}, func() {
					a.syncCommentsAfterStage(repoRoot, "")
				})
			},
		})
	})
}
