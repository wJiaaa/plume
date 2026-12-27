// panel_git_changes_tree.go 实现 Git 改动视图紧凑目录树的索引缓存与按稳定路径键驱动的递归树形渲染。
package git

import (
	"fmt"
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// gitChangeTreeNodeID 是目录树模式下目录行与文件行的稳定身份键。
type gitChangeTreeNodeID struct {
	repo    string
	section string
	path    string
	isFile  bool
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

func (a *view) buildGitChangeTreeLevel(tabID int, st *TabState, staged bool, dirPath string, depth int, canSplitFn func() bool) {
	scopeKey := "unstaged"
	if staged {
		scopeKey = "staged"
	}
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	indent := gitTreeIndentBase + float32(depth)*gitTreeIndentStep
	childrenMemo := ui.NewMemoFunc(func() []gitChangeTreeNodeID {
		_ = panelRev.Get()
		rootTree, byPath := a.ensureGitChangeTree(st, staged)
		parent := rootTree
		if dirPath != "" {
			parent = byPath[dirPath]
		}
		if parent == nil || len(parent.Children) == 0 {
			return nil
		}
		repo := st.Status.Root
		out := make([]gitChangeTreeNodeID, 0, len(parent.Children))
		for _, ch := range parent.Children {
			if ch == nil {
				continue
			}
			if ch.IsFile && ch.File != nil {
				out = append(out, gitChangeTreeNodeID{repo: repo, section: scopeKey, path: ch.File.Path, isFile: true})
				continue
			}
			out = append(out, gitChangeTreeNodeID{repo: repo, section: scopeKey, path: ch.Path, isFile: false})
		}
		return out
	}, slices.Equal)

	ui.For(childrenMemo, func(cid gitChangeTreeNodeID) gitChangeTreeNodeID { return cid }, func(cid gitChangeTreeNodeID) {
		if cid.isFile {
			a.buildGitChangeFileRow(tabID, st, gitChangeRowID{repo: cid.repo, section: cid.section, path: cid.path}, indent, false, canSplitFn)
			return
		}
		dirKey := scopeKey + ":" + cid.path
		expMemo := ui.NewMemo(watchRev(panelRev, func() bool {
			return !st.CollapsedDirs[dirKey]
		}))
		nameFn := watchRev(panelRev, func() string {
			_, byPath := a.ensureGitChangeTree(st, staged)
			if n := byPath[cid.path]; n != nil {
				return n.Name
			}
			return filepath.Base(cid.path)
		})
		statsFn := func() (int, int) {
			_ = panelRev.Get()
			_, byPath := a.ensureGitChangeTree(st, staged)
			if n := byPath[cid.path]; n != nil {
				return n.Added, n.Removed
			}
			return 0, 0
		}
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:       fmt.Sprintf("git-tree-dir-%d-%s|%s", tabID, cid.repo, dirKey),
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
		ui.Show(expMemo.Get, func() {
			a.buildGitChangeTreeLevel(tabID, st, staged, cid.path, depth+1, canSplitFn)
		})
	})
}
