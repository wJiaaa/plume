// panel_git_empty.go 渲染 Git 面板空态/仓库异常态、仓库切换弹层及放弃改动/删除分支确认弹窗。
package main

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/ui/overlay"
)

func (a *app) buildGitBrokenRepoEmpty(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	panelPlaceholder(c, p, placeholderSpec{
		key:       fmt.Sprintf("git-broken-%d", tabID),
		icon:      iconCircleAlert,
		iconSize:  30,
		iconColor: p.inkFaint,
		title:     m.GitBrokenRepoTitle(),
		gap:       10,
		actions: func() {
			ui.Column(c).Width(280).MaxWidthPercent(100).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Scroll(c.Key(fmt.Sprintf("git-problem-scroll-%d", tabID))).FillWidth().MaxHeight(144).
					Radius(p.rSM).Background(p.card).Border(1, p.line).Padding(10).Children(func() {
					ui.Text(c, st.errText).Font("monospace").FontSize(12).LineHeight(1.5).TextColor(p.inkMuted).Selectable()
				})
				actionButton(c, p, actionButtonSpec{
					key:      fmt.Sprintf("git-diagnose-%d", tabID),
					label:    m.GitDiagnose(),
					icon:     iconSparkles,
					iconSize: 13,
					tone:     actionTonePrimary,
					size:     actionSizeSM,
					disabled: st.busy,
					onClick: func() {
						a.draftGitPrompt(c, m.GitBrokenRepoPrompt(st.errText))
					},
				})
			})
		},
	})
}

func (a *app) buildGitNoRepoEmpty(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	panelPlaceholder(c, p, placeholderSpec{
		key:       fmt.Sprintf("git-notrepo-%d", tabID),
		icon:      iconGitBranch,
		iconSize:  30,
		iconColor: p.inkFaint,
		title:     m.GitNoRepoTitle(),
		gap:       10,
		actions: func() {
			ui.Row(c).Wrap().Center().Gap(8).Children(func() {
				actionButton(c, p, actionButtonSpec{
					key:      fmt.Sprintf("git-init-%d", tabID),
					label:    m.GitInitRepo(),
					icon:     iconGitBranch,
					iconSize: 13,
					tone:     actionTonePrimary,
					size:     actionSizeSM,
					disabled: st.busy,
					onClick:  func() { a.initGitRepoInPanel(st) },
				})
				actionButton(c, p, actionButtonSpec{
					key:      fmt.Sprintf("git-let-agent-%d", tabID),
					label:    m.GitLetAgent(),
					icon:     iconSparkles,
					iconSize: 13,
					tone:     actionToneOutline,
					size:     actionSizeSM,
					disabled: st.busy,
					onClick: func() {
						a.draftGitPrompt(c, m.GitNoRepoPrompt(st.cwd))
					},
				})
			})
		},
	})
}

func (a *app) buildGitRepoPickerPopover(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	if !st.repoMenuOpen || len(st.worktrees) <= 1 {
		return
	}
	overlay.Popover(c, p.core, overlay.PopoverSpec{
		Key:          fmt.Sprintf("git-repo-menu-%d", tabID),
		AnchorHandle: st.repoMenuAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        overlay.PopoverWidthWide,
		MaxHeight:    overlay.PopoverMaxHeight,
		Label:        m.GitRepoSwitch(),
		OnClose:      func() { st.repoMenuOpen = false },
		Body: func(ui.Element) {
			for i, wt := range st.worktrees {
				entry := wt
				ic := iconFolder
				if entry.IsWorktree {
					ic = iconGitBranchPlus
				}
				selected := entry.Path == st.status.Root || entry.Path == st.cwd
				sub := entry.Branch
				if sub == "" {
					sub = m.GitSyncDetached()
				}
				overlay.MenuItem(c, p.core, overlay.MenuItemSpec{
					Key:      fmt.Sprintf("git-wt-%d-%d", tabID, i),
					Title:    entry.Label,
					Subtitle: sub,
					Tooltip:  entry.Path,
					Icon:     ic,
					IconSize: 13,
					Selected: selected,
					OnClick: func() {
						st.repoMenuOpen = false
						if !selected {
							a.switchGitPanelCWD(st, entry.Path)
						}
					},
				})
			}
		},
	})
}

func (a *app) buildGitDiscardConfirmDialog(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	if st.discardConfirm == nil {
		return
	}
	dc := *st.discardConfirm
	overlay.ConfirmDialog(c, p.core, overlay.ConfirmDialogSpec{
		DialogKey:    fmt.Sprintf("git-discard-dlg-%d", tabID),
		Title:        m.GitDiscardConfirm(filepath.Base(dc.Path)),
		Detail:       m.GitDiscardDetail(),
		Icon:         iconTriangleAlert,
		IconColor:    p.danger,
		CancelKey:    fmt.Sprintf("git-dc-cancel-%d", tabID),
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   fmt.Sprintf("git-dc-ok-%d", tabID),
		ConfirmLabel: m.GitDiscardChange(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     func() { st.discardConfirm = nil },
		OnConfirm: func() {
			st.discardConfirm = nil
			a.runGitMutation(st, m.GitDiscardChange(), func(ctx context.Context, root string) error {
				return gitutil.Discard(ctx, root, dc)
			}, nil)
		},
	})
}

func (a *app) buildGitDeleteBranchConfirmDialog(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	if st.deleteBranchConfirm == "" {
		return
	}
	branch := st.deleteBranchConfirm
	overlay.ConfirmDialog(c, p.core, overlay.ConfirmDialogSpec{
		DialogKey:    fmt.Sprintf("git-del-branch-dlg-%d", tabID),
		Title:        m.GitBranchesDeleteConfirm(branch),
		Detail:       m.GitBranchesDeleteDetail(),
		Icon:         iconTriangleAlert,
		IconColor:    p.danger,
		CancelKey:    fmt.Sprintf("git-db-cancel-%d", tabID),
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   fmt.Sprintf("git-db-ok-%d", tabID),
		ConfirmLabel: m.CommonDelete(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     func() { st.deleteBranchConfirm = "" },
		OnConfirm: func() {
			st.deleteBranchConfirm = ""
			a.runGitMutation(st, m.GitBranchesDelete(), func(ctx context.Context, root string) error {
				return gitutil.DeleteBranch(ctx, root, branch)
			}, func() {
				a.loadGitBranches(st, true)
			})
		},
	})
}
