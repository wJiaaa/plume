// panel_git_branch_rows.go 渲染分支视图的分组标题、工作区检出行、分支操作行、提交弹窗浮层及静默 fetch 取消控制。
package git

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildGitPlainGroupHeader(c *ui.Context, label string, count int, p theme.Palette, actions func()) {
	ui.Row(c).FillWidth().Padding(8, 6, 4, 6).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.InkFaint).SingleLine().Shrink(0)
		ui.Text(c, fmt.Sprintf("%d", count)).FontSize(12).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine().Shrink(0)
		ui.Spacer(c).MinWidth(4)
		if actions != nil {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(actions)
		}
	})
}

func (a *view) buildGitCheckoutRow(c *ui.Context, key string, st *state.GitPanelState, entry gitutil.WorktreeRef, p theme.Palette, m locales.Messages) {
	here := entry.Path == st.Status.Root || entry.Path == st.Cwd
	row := ui.ButtonBase(c.Key(key)).FillWidth().Padding(4, 6).Radius(p.RBtn).
		Cursor(ui.CursorPointer).Label(entry.Label).Tooltip(entry.Path)
	hovered := row.Hovered()
	bg := ui.Transparent
	textCol := p.InkMuted
	markCol := p.InkFaint
	branchCol := p.InkFaint
	if here {
		textCol = p.Accent
		markCol = p.Accent
		branchCol = p.Accent
	} else if hovered {
		textCol = p.Ink
	}
	if hovered {
		bg = p.CardHover
	}
	p.Hover(row.Background(bg))
	ic := icons.FolderGit2
	if entry.IsWorktree {
		ic = icons.GitBranchPlus
	}
	brText := entry.Branch
	if brText == "" {
		brText = m.GitSyncDetached()
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, ic).Size(12, 12).TextColor(markCol).Shrink(0)
			ui.Text(c, entry.Label).FontSize(13).TextColor(textCol).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, brText).FontSize(12).TextColor(branchCol).SingleLine().MaxWidth(150).Shrink(0)
		})
	})
	row.OnClick(func() {
		if !here {
			a.switchGitPanelCWD(st, entry.Path)
		}
	})
}

func (a *view) buildGitBranchRow(c *ui.Context, tabID int, st *state.GitPanelState, name string, current, remote bool, headBranch string, p theme.Palette, m locales.Messages) {
	scope := "l"
	if remote {
		scope = "r"
	}
	rowKey := fmt.Sprintf("git-br-%d-%s-%s", tabID, scope, name)
	row := ui.Row(c.Key(rowKey)).FillWidth().Height(30).Padding(0, 6).Radius(p.RSM).
		AlignItems(ui.Center).Gap(6)
	hovered := row.Hovered()
	bg := ui.Transparent
	if hovered {
		bg = p.CardHover
	}
	p.Hover(row.Background(bg))

	markCol := p.InkFaint
	nameCol := p.InkMuted
	if current {
		markCol = p.Accent
		nameCol = p.Ink
	} else if hovered {
		nameCol = p.Ink
	}
	branchCopy := name
	row.Children(func() {
		ui.Icon(c, icons.GitBranch).Size(12, 12).TextColor(markCol).Shrink(0)
		ui.Text(c, branchCopy).FontSize(13).TextColor(nameCol).SingleLine().Grow(1).MinWidth(0)

		if current {
			ui.Text(c, m.GitBranchesCurrent()).FontSize(12).TextColor(p.InkFaint).SingleLine().Shrink(0)
			return
		}
		if hovered {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
				if headBranch != "" && headBranch != branchCopy {
					kit.IconButton(c, p, kit.IconButtonSpec{
						Key:        rowKey + "-cmp",
						Icon:       icons.GitCompare,
						Label:      m.GitBranchesCompare(),
						Tooltip:    m.GitBranchesCompare(),
						Size:       22,
						IconSize:   12,
						Radius:     p.RBtn,
						ShrinkZero: true,
						OnClick:    func() { a.startGitBranchCompare(st, branchCopy, headBranch) },
					})
				}
				if !remote {
					kit.IconButton(c, p, kit.IconButtonSpec{
						Key:        rowKey + "-del",
						Icon:       icons.Trash2,
						Label:      m.GitBranchesDelete(),
						Tooltip:    m.GitBranchesDelete(),
						Size:       22,
						IconSize:   12,
						Radius:     p.RBtn,
						Tone:       kit.IconToneDangerHover,
						Disabled:   st.Busy,
						ShrinkZero: true,
						OnClick:    func() { st.DeleteBranchConfirm = branchCopy },
					})
				}
				swIcon := icons.ArrowRightLeft
				swTip := m.GitBranchesSwitchTo()
				if remote {
					swIcon = icons.GitPullRequestArrow
					swTip = m.GitBranchesCheckoutRemote()
				}
				kit.IconButton(c, p, kit.IconButtonSpec{
					Key:        rowKey + "-sw",
					Icon:       swIcon,
					Label:      swTip,
					Tooltip:    swTip,
					Size:       22,
					IconSize:   13,
					Radius:     p.RBtn,
					Disabled:   st.Busy,
					ShrinkZero: true,
					OnClick: func() {
						a.runGitMutation(st, swTip, func(ctx context.Context, root string) error {
							return gitutil.SwitchBranch(ctx, root, branchCopy)
						}, func() {
							a.loadGitBranches(st, true)
						})
					},
				})
			})
		}
	})
}

func (a *view) buildGitCommitDialogPopovers(c *ui.Context, tabID int, st *state.GitPanelState, branch string, p theme.Palette, m locales.Messages) {
	if st.CommitBranchMenuOpen {
		locals := st.Branches.Local
		if len(locals) == 0 && branch != "" {
			locals = []string{branch}
		}
		overlay.Popover(c, p, overlay.PopoverSpec{
			Key:          fmt.Sprintf("git-cm-br-menu-%d", tabID),
			AnchorHandle: st.CommitBranchAnchor,
			Placement:    overlay.PlacementBottom,
			Align:        overlay.AlignStart,
			Width:        overlay.PopoverWidthDefault,
			MaxHeight:    260,
			Label:        m.GitCommitTo(),
			OnClose:      func() { st.CommitBranchMenuOpen = false },
			Body: func(ui.Element) {
				overlay.MenuSection(c, p, "", m.GitCommitTo(), 4)
				for _, name := range locals {
					bName := name
					overlay.MenuItem(c, p, overlay.MenuItemSpec{
						Key:      fmt.Sprintf("git-cm-br-%d-%s", tabID, bName),
						Title:    bName,
						Icon:     icons.GitBranch,
						IconSize: 12,
						Selected: bName == branch,
						OnClick: func() {
							st.CommitBranchMenuOpen = false
							st.CommitTargetNew = false
							if bName == branch {
								return
							}
							a.runGitMutation(st, m.GitBranchesSwitchTo(), func(ctx context.Context, root string) error {
								return gitutil.SwitchBranch(ctx, root, bName)
							}, nil)
						},
					})
				}
				overlay.MenuSeparator(c, p)
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      fmt.Sprintf("git-cm-br-new-%d", tabID),
					Title:    m.GitCommitNewBranch(),
					Icon:     icons.Plus,
					IconSize: 12,
					OnClick: func() {
						st.CommitBranchMenuOpen = false
						st.CommitTargetNew = true
						st.CommitNewBranch = ""
						st.CommitNewBranchInput.Focus(c)
					},
				})
			},
		})
	}
	if st.CommitLangMenuOpen {
		overlay.Popover(c, p, overlay.PopoverSpec{
			Key: fmt.Sprintf("git-cm-lang-menu-%d", tabID), AnchorHandle: st.CommitLangAnchor,
			Placement: overlay.PlacementBottom, Align: overlay.AlignEnd, Width: 150, MaxHeight: 180,
			Label:   m.GitP8CommitLangTitle(),
			OnClose: func() { st.CommitLangMenuOpen = false },
			Body: func(ui.Element) {
				for _, choice := range []commitLangChoice{commitLangAuto, commitLangZh, commitLangEn} {
					ch := choice
					overlay.MenuItem(c, p, overlay.MenuItemSpec{
						Key: fmt.Sprintf("git-cm-lang-%d-%s", tabID, string(ch)), Title: commitLangLabel(ch, m),
						Selected: commitLangChoice(st.CommitLang) == ch,
						OnClick:  func() { st.CommitLang = string(ch); st.CommitLangMenuOpen = false },
					})
				}
			},
		})
	}
}

func (a *view) cancelSilentGitFetch(st *state.GitPanelState) {
	if st == nil {
		return
	}
	if st.SilentFetchCancel != nil {
		st.SilentFetchCancel()
		st.SilentFetchCancel = nil
	}
	st.SilentFetching = false
}

// triggerSilentGitFetch 在面板打开或刷新后异步静默拉取远端跟踪计数，绑定独立取消句柄允许 UI 随时停止。
func (a *view) triggerSilentGitFetch(st *state.GitPanelState, root string) {
	if st == nil || strings.TrimSpace(root) == "" {
		return
	}
	rt := a.RT
	if !rt.HasDispatch() {
		return
	}
	baseCtx := rt.LifeCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	if baseCtx.Err() != nil {
		return
	}
	a.cancelSilentGitFetch(st)
	fetchCtx, cancel := context.WithCancel(baseCtx)
	st.SilentFetchCancel = cancel
	st.SilentFetching = true
	cleanRoot := filepath.Clean(root)
	rt.Spawn(func() {
		dist, ok := gitutil.SilentFetch(fetchCtx, cleanRoot)
		rt.Dispatch(func() {
			if fetchCtx.Err() == nil && st.SilentFetchCancel != nil {
				st.SilentFetchCancel = nil
				st.SilentFetching = false
			} else if fetchCtx.Err() != nil {
				st.SilentFetching = false
			}
			if !ok || fetchCtx.Err() != nil || !st.Status.IsRepo || filepath.Clean(st.Status.Root) != cleanRoot {
				return
			}
			if dist.Upstream != "" {
				st.Status.Upstream, st.Status.Ahead, st.Status.Behind = dist.Upstream, dist.Ahead, dist.Behind
				if st.Status.Unpushed != nil {
					v := dist.Ahead
					st.Status.Unpushed = &v
				}
				st.StatusRev++
				if a.Workspace.GitStatus != nil && filepath.Clean(a.Workspace.GitStatus.Root) == cleanRoot {
					cp := st.Status
					a.Workspace.GitStatus = &cp
				}
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
			}
		})
	})
}
