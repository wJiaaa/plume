// panel_git_branch_rows.go 渲染分支视图的分组标题、工作区检出行与分支操作行（对齐 Electron rows.tsx）。
package main

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
)

func buildGitPlainGroupHeader(c *ui.Context, label string, count int, p palette, actions func()) {
	ui.Row(c).FillWidth().Padding(8, 6, 4, 6).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.inkFaint).SingleLine().Shrink(0)
		ui.Text(c, fmt.Sprintf("%d", count)).FontSize(12).FontFeatures("tnum").TextColor(p.inkFaint).SingleLine().Shrink(0)
		ui.Spacer(c).MinWidth(4)
		if actions != nil {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(actions)
		}
	})
}

func (a *app) buildGitCheckoutRow(c *ui.Context, key string, st *gitPanelState, entry gitutil.WorktreeRef, p palette, m locales.Messages) {
	here := entry.Path == st.status.Root || entry.Path == st.cwd
	row := ui.ButtonBase(c.Key(key)).FillWidth().Padding(4, 6).Radius(p.rBtn).
		Cursor(ui.CursorPointer).Label(entry.Label).Tooltip(entry.Path)
	hovered := row.Hovered()
	bg := ui.Transparent
	textCol := p.inkMuted
	markCol := p.inkFaint
	branchCol := p.inkFaint
	if here {
		textCol = p.accent
		markCol = p.accent
		branchCol = p.accent
	} else if hovered {
		textCol = p.ink
	}
	if hovered {
		bg = p.cardHover
	}
	p.hover(row.Background(bg))
	ic := iconFolderGit2
	if entry.IsWorktree {
		ic = iconGitBranchPlus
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

func (a *app) buildGitBranchRow(c *ui.Context, tabID int, st *gitPanelState, name string, current, remote bool, headBranch string, p palette, m locales.Messages) {
	scope := "l"
	if remote {
		scope = "r"
	}
	rowKey := fmt.Sprintf("git-br-%d-%s-%s", tabID, scope, name)
	row := ui.Row(c.Key(rowKey)).FillWidth().Height(30).Padding(0, 6).Radius(p.rSM).
		AlignItems(ui.Center).Gap(6)
	hovered := row.Hovered()
	bg := ui.Transparent
	if hovered {
		bg = p.cardHover
	}
	p.hover(row.Background(bg))

	markCol := p.inkFaint
	nameCol := p.inkMuted
	if current {
		markCol = p.accent
		nameCol = p.ink
	} else if hovered {
		nameCol = p.ink
	}
	branchCopy := name
	row.Children(func() {
		ui.Icon(c, iconGitBranch).Size(12, 12).TextColor(markCol).Shrink(0)
		ui.Text(c, branchCopy).FontSize(13).TextColor(nameCol).SingleLine().Grow(1).MinWidth(0)

		if current {
			ui.Text(c, m.GitBranchesCurrent()).FontSize(12).TextColor(p.inkFaint).SingleLine().Shrink(0)
			return
		}
		if hovered {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
				if headBranch != "" && headBranch != branchCopy {
					iconButton(c, p, iconButtonSpec{
						key:        rowKey + "-cmp",
						icon:       iconGitCompare,
						label:      m.GitBranchesCompare(),
						tooltip:    m.GitBranchesCompare(),
						size:       22,
						iconSize:   12,
						radius:     p.rBtn,
						shrinkZero: true,
						onClick:    func() { a.startGitBranchCompare(st, branchCopy, headBranch) },
					})
				}
				if !remote {
					iconButton(c, p, iconButtonSpec{
						key:        rowKey + "-del",
						icon:       iconTrash2,
						label:      m.GitBranchesDelete(),
						tooltip:    m.GitBranchesDelete(),
						size:       22,
						iconSize:   12,
						radius:     p.rBtn,
						tone:       iconToneDangerHover,
						disabled:   st.busy,
						shrinkZero: true,
						onClick:    func() { st.deleteBranchConfirm = branchCopy },
					})
				}
				swIcon := iconArrowRightLeft
				swTip := m.GitBranchesSwitchTo()
				if remote {
					swIcon = iconGitPullRequestArrow
					swTip = m.GitBranchesCheckoutRemote()
				}
				iconButton(c, p, iconButtonSpec{
					key:        rowKey + "-sw",
					icon:       swIcon,
					label:      swTip,
					tooltip:    swTip,
					size:       22,
					iconSize:   13,
					radius:     p.rBtn,
					disabled:   st.busy,
					shrinkZero: true,
					onClick: func() {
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
