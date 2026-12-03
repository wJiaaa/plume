// panel_git_commit_dialog.go 实现对齐 Electron CommitPushDialog 的提交与推送模态弹窗及目标分支选择器。
package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/ui/overlay"
)

func (a *app) openGitCommitDialog(st *gitPanelState, stagedCount, unstagedCount int) {
	if st == nil {
		return
	}
	st.commitDialogOpen = true
	st.commitBranchMenuOpen = false
	st.commitTargetNew = false
	st.commitNewBranch = ""
	st.commitIncludeUnstaged = stagedCount == 0 && unstagedCount > 0
	if !st.branchesLoaded {
		a.loadGitBranches(st, false)
	}
}

func (a *app) submitGitCommitDialog(st *gitPanelState, pushAfter bool) {
	if st == nil || st.busy || st.commitAction != "" || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	msg := strings.TrimSpace(st.commitMsg)
	if msg == "" {
		a.pushToast(ui.Toast{Title: locales.GitErrEmptyCommitMessage(), Type: "error"})
		return
	}
	createNew := st.commitTargetNew
	newBranch := strings.TrimSpace(st.commitNewBranch)
	if createNew && newBranch == "" {
		a.pushToast(ui.Toast{Title: locales.GitErrEmptyBranch(), Type: "error"})
		return
	}
	includeUnstaged := st.commitIncludeUnstaged
	actionKind := "commit"
	opLabel := locales.GitCommit()
	if pushAfter {
		actionKind = "commitAndPush"
		opLabel = locales.GitCommitAndPush()
	}
	st.commitAction = actionKind
	st.busy = true
	root := st.status.Root
	update := a.update
	go func() {
		ctx := context.Background()
		var err error
		if createNew {
			err = gitutil.CreateBranch(ctx, root, newBranch)
		}
		if err == nil && includeUnstaged {
			err = gitutil.Stage(ctx, root, "")
		}
		if err == nil {
			err = gitutil.Commit(ctx, root, msg)
		}
		update(func() {
			st.busy = false
			st.commitAction = ""
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.GitMutationFailedToast(opLabel, err.Error()), Type: "error"})
				a.refreshGitPanel(st)
				a.notifyPopoutWindows()
				return
			}
			st.commitMsg = ""
			st.commitTargetNew = false
			st.commitNewBranch = ""
			st.commitDialogOpen = false
			a.pushToast(ui.Toast{Title: locales.GitCommitSuccessToast(), Type: "success"})
			if pushAfter {
				a.syncAfterEnvOrPanelGitMutation(st.cwd)
				a.runGitRemoteSync(st, "push", locales.GitPush(), gitutil.Push)
			} else {
				a.syncAfterEnvOrPanelGitMutation(st.cwd)
			}
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) buildGitCommitDialog(c *ui.Context, tabID int, st *gitPanelState, staged, unstaged []gitutil.FileChange, plan gitSyncPlan, p palette) {
	if !st.commitDialogOpen {
		return
	}
	m := locales.In(c.Locale())
	hasChanges := len(staged) > 0 || (st.commitIncludeUnstaged && len(unstaged) > 0)
	disabled := st.busy || st.syncKind != "" || st.commitAction != ""
	unpushed := 0
	if plan.push.hasCount {
		unpushed = plan.push.count
	}
	publish := plan.neverPublished && !plan.push.disabled
	pushLabel := m.GitPush()
	if publish {
		pushLabel = m.GitPublishBranch()
	} else if unpushed > 0 {
		pushLabel = m.GitPushCount(unpushed)
	}
	title := pushLabel
	if hasChanges {
		title = m.GitOpenCommitDialog()
	}

	var unstagedAdded, unstagedRemoved int
	for _, ch := range unstaged {
		unstagedAdded += ch.UnstagedAdded
		unstagedRemoved += ch.UnstagedRemoved
	}
	branch := st.status.Branch
	if branch == "" {
		branch = plan.branch
	}

	overlay.ModalDialog(c, p.core, overlay.ModalDialogSpec{
		DialogKey:  fmt.Sprintf("git-commit-dlg-%d", tabID),
		Label:      fmt.Sprintf("%s (%s)", title, branch),
		Width:      480,
		BlockClose: disabled || st.commitBranchMenuOpen,
		OnClose: func() {
			st.commitBranchMenuOpen = false
			st.commitDialogOpen = false
		},
		Body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Gap(10).Children(func() {
				// 标题行
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, iconGitCommit).Size(16, 16).TextColor(p.inkMuted).Shrink(0)
					ui.Text(c, title).FontSize(15).FontWeight(600).TextColor(p.ink).SingleLine()
				})

				// 「提交到」目标分支行
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, m.GitCommitTo()).FontSize(12.5).TextColor(p.inkMuted).SingleLine().Shrink(0)
					if st.commitTargetNew {
						ui.Row(c).Grow(1).MinWidth(0).Height(28).Padding(0, 6, 0, 8).Gap(6).AlignItems(ui.Center).
							Radius(p.rBtn).Border(1, p.lineFloat).Children(func() {
							ui.Icon(c, iconGitBranch).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
							in := ui.TextInputBase(c.Key(fmt.Sprintf("git-new-br-in-%d", tabID)), &st.commitNewBranch).
								Label(m.GitCommitNewBranch()).Placeholder(m.GitCommitNewBranchPlaceholder()).
								PlaceholderColor(p.inkFaint).FontSize(13).TextColor(p.ink).
								Disabled(disabled).Grow(1).MinWidth(0).Bind(&st.commitNewBranchInput)
							in.OnTextKey(func(k ui.TextKey) bool {
								if k.Mods == 0 && k.Key == ui.KeyEscape {
									st.commitTargetNew = false
									st.commitNewBranch = ""
									return true
								}
								return false
							})
							iconButton(c, p, iconButtonSpec{
								key:      fmt.Sprintf("git-new-br-cancel-%d", tabID),
								icon:     iconClose,
								label:    m.CommonCancel(),
								size:     20,
								iconSize: 12,
								radius:   p.rSM,
								onClick: func() {
									st.commitTargetNew = false
									st.commitNewBranch = ""
								},
							})
						})
					} else {
						brBtn := ui.ButtonBase(c.Key(fmt.Sprintf("git-target-br-%d", tabID))).Height(26).
							Padding(0, 8).Radius(p.rBtn).Cursor(ui.CursorPointer).Disabled(disabled).
							Label(branch).Expanded(st.commitBranchMenuOpen).Bind(&st.commitBranchAnchor)
						bg := ui.Transparent
						if st.commitBranchMenuOpen || brBtn.Hovered() {
							bg = p.cardHover
						}
						p.hover(brBtn.Background(bg))
						brBtn.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
								ui.Icon(c, iconGitBranch).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
								ui.Text(c, branch).FontSize(13).FontWeight(500).TextColor(p.ink).SingleLine().MaxWidth(260)
								ui.Icon(c, iconChevronDown).Size(12, 12).TextColor(p.inkMuted).Shrink(0)
							})
						})
						brBtn.OnClick(func() { st.commitBranchMenuOpen = !st.commitBranchMenuOpen })
					}
				})

				// 多行提交说明输入框（Cmd+Enter 提交）
				msgBox := ui.Column(c.Key(fmt.Sprintf("git-commit-msg-shell-%d", tabID))).FillWidth().MinHeight(86).
					Padding(8, 10).Radius(p.rBtn).Border(1, p.lineFloat).Background(p.input)
				msgBox.Children(func() {
					in := ui.TextInputBase(c.Key(fmt.Sprintf("git-commit-msg-in-%d", tabID)), &st.commitMsg).
						Multiline(true).Grow(1).FillWidth().MinHeight(68).
						Label(m.GitCommitMsgLabel()).Placeholder(m.GitCommitMessagePlaceholder()).
						PlaceholderColor(p.inkFaint).FontSize(13).LineHeight(1.5).TextColor(p.ink).
						Disabled(disabled).Bind(&st.commitInput)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == ui.Ctrl) && hasChanges && !disabled {
							msg := k.Text()
							if strings.TrimSpace(msg) != "" {
								st.commitMsg = msg
								a.submitGitCommitDialog(st, false)
								return true
							}
						}
						return false
					})
				})

				// 包含未暂存更改勾选行（仅在存在未暂存改动时出现）
				if len(unstaged) > 0 {
					incRow := ui.ButtonBase(c.Key(fmt.Sprintf("git-inc-unstaged-%d", tabID))).FillWidth().
						Padding(6, 6).Radius(p.rSM).Cursor(ui.CursorPointer).Disabled(disabled).
						Label(m.GitCommitIncludeUnstaged())
					bg := ui.Transparent
					if incRow.Hovered() {
						bg = p.cardHover
					}
					p.hover(incRow.Background(bg))
					checkIcon := iconSquare
					checkCol := p.inkFaint
					if st.commitIncludeUnstaged {
						checkIcon = iconCheckSquare
						checkCol = p.accent
					}
					incRow.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Icon(c, checkIcon).Size(14, 14).TextColor(checkCol).Shrink(0)
							ui.Text(c, m.GitCommitIncludeUnstaged()).FontSize(12.5).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
							gitDiffStatRow(c, p, unstagedAdded, unstagedRemoved, false)
						})
					})
					incRow.OnClick(func() { st.commitIncludeUnstaged = !st.commitIncludeUnstaged })
				}
			})

			// 右对齐底部操作按钮栏
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				overlay.DialogActionButton(c, p.core, fmt.Sprintf("git-cm-cancel-%d", tabID), m.CommonCancel(), overlay.DialogToneSecondary, disabled, func() {
					st.commitBranchMenuOpen = false
					st.commitDialogOpen = false
				})
				if hasChanges {
					canSubmit := !disabled && strings.TrimSpace(st.commitMsg) != ""
					if plan.canPush {
						overlay.DialogActionButton(c, p.core, fmt.Sprintf("git-cm-push-%d", tabID), m.GitCommitAndPush(), overlay.DialogToneSecondary, !canSubmit, func() {
							a.submitGitCommitDialog(st, true)
						})
					}
					overlay.DialogActionButton(c, p.core, fmt.Sprintf("git-cm-ok-%d", tabID), m.GitCommit(), overlay.DialogTonePrimary, !canSubmit, func() {
						a.submitGitCommitDialog(st, false)
					})
				} else {
					canPushNow := !disabled && (unpushed > 0 || publish)
					overlay.DialogActionButton(c, p.core, fmt.Sprintf("git-push-only-%d", tabID), pushLabel, overlay.DialogTonePrimary, !canPushNow, func() {
						st.commitDialogOpen = false
						a.runGitRemoteSync(st, "push", m.GitPush(), gitutil.Push)
					})
				}
			})
		},
	})

	if st.commitBranchMenuOpen {
		locals := st.branches.Local
		if len(locals) == 0 && branch != "" {
			locals = []string{branch}
		}
		overlay.Popover(c, p.core, overlay.PopoverSpec{
			Key:          fmt.Sprintf("git-cm-br-menu-%d", tabID),
			AnchorHandle: st.commitBranchAnchor,
			Placement:    overlay.PlacementBottom,
			Align:        overlay.AlignStart,
			Width:        overlay.PopoverWidthDefault,
			MaxHeight:    260,
			Label:        m.GitCommitTo(),
			OnClose:      func() { st.commitBranchMenuOpen = false },
			Body: func(ui.Element) {
				overlay.MenuSection(c, p.core, "", m.GitCommitTo(), 4)
				for _, name := range locals {
					bName := name
					overlay.MenuItem(c, p.core, overlay.MenuItemSpec{
						Key:      fmt.Sprintf("git-cm-br-%d-%s", tabID, bName),
						Title:    bName,
						Icon:     iconGitBranch,
						IconSize: 12,
						Selected: bName == branch,
						OnClick: func() {
							st.commitBranchMenuOpen = false
							st.commitTargetNew = false
							if bName == branch {
								return
							}
							a.runGitMutation(st, m.GitBranchesSwitchTo(), func(ctx context.Context, root string) error {
								return gitutil.SwitchBranch(ctx, root, bName)
							}, nil)
						},
					})
				}
				overlay.MenuSeparator(c, p.core)
				overlay.MenuItem(c, p.core, overlay.MenuItemSpec{
					Key:      fmt.Sprintf("git-cm-br-new-%d", tabID),
					Title:    m.GitCommitNewBranch(),
					Icon:     iconPlus,
					IconSize: 12,
					OnClick: func() {
						st.commitBranchMenuOpen = false
						st.commitTargetNew = true
						st.commitNewBranch = ""
						st.commitNewBranchInput.Focus(c)
					},
				})
			},
		})
	}
}

func splitGitChanges(changes []gitutil.FileChange) (staged, unstaged []gitutil.FileChange) {
	for _, ch := range changes {
		if ch.Staged {
			staged = append(staged, ch)
		}
		if ch.Unstaged {
			unstaged = append(unstaged, ch)
		}
	}
	return staged, unstaged
}

// openEnvCommitDialog 从环境卡片唤起提交弹窗：若右侧已展示同仓库 Git 面板则直接复用，否则启用独立 envCommitState。
func (a *app) openEnvCommitDialog(cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	if panelSt := a.findVisibleGitPanelForCWD(cwd); panelSt != nil {
		if !panelSt.status.IsRepo {
			if cached, ok := a.cachedGitStatusFor(cwd); ok && cached != nil && cached.IsRepo {
				panelSt.status = *cached
				panelSt.statusRev++
			}
		}
		staged, unstaged := splitGitChanges(panelSt.status.Changes)
		a.openGitCommitDialog(panelSt, len(staged), len(unstaged))
		return
	}

	if a.envCommitState == nil {
		a.envCommitState = &gitPanelState{}
	}
	st := a.envCommitState
	if st.cwd != cwd {
		st.cwd = cwd
		st.branchesLoaded = false
		st.branches = gitutil.BranchList{}
		st.commitMsg = ""
		st.commitTargetNew = false
		st.commitNewBranch = ""
	}
	if cached, ok := a.cachedGitStatusFor(cwd); ok && cached != nil {
		st.status = *cached
		st.statusRev++
	}
	if list, ok := a.branchCache[cwd]; ok {
		st.branches = list
		st.branchesLoaded = true
	}
	staged, unstaged := splitGitChanges(st.status.Changes)
	a.openGitCommitDialog(st, len(staged), len(unstaged))
}

// buildEnvCommitDialogOverlay 在未打开右侧 Git 面板时，经主窗口全局浮层独立挂载提交与推送弹窗。
func (a *app) buildEnvCommitDialogOverlay(c *ui.Context, p palette) {
	st := a.envCommitState
	if st == nil || !st.commitDialogOpen {
		return
	}
	if cached, ok := a.cachedGitStatusFor(st.cwd); ok && cached != nil && cached.IsRepo {
		st.status = *cached
	}
	m := locales.In(c.Locale())
	staged, unstaged := splitGitChanges(st.status.Changes)
	plan := computeGitSyncPlan(st.status, m)
	a.buildGitCommitDialog(c, -1, st, staged, unstaged, plan, p)
}
