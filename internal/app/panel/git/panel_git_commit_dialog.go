// panel_git_commit_dialog.go 实现对齐 Electron CommitPushDialog 的提交与推送模态弹窗及目标分支选择器。
package git

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) openGitCommitDialog(st *state.GitPanelState, stagedCount, unstagedCount int) {
	if st == nil {
		return
	}
	st.CommitDialogOpen = true
	st.CommitBranchMenuOpen = false
	st.CommitLangMenuOpen = false
	st.CommitTargetNew = false
	st.CommitNewBranch = ""
	st.CommitIncludeUnstaged = stagedCount == 0 && unstagedCount > 0
	if !st.BranchesLoaded {
		a.loadGitBranches(st, false)
	}
}

func (a *view) submitGitCommitDialog(st *state.GitPanelState, pushAfter bool) {
	if st == nil || st.Busy || st.CommitAction != "" || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	createNew := st.CommitTargetNew
	newBranch := strings.TrimSpace(st.CommitNewBranch)
	if createNew && newBranch == "" {
		a.PushToast(ui.Toast{Title: locales.GitErrEmptyBranch(), Type: "error"})
		return
	}
	msg := strings.TrimSpace(st.CommitMsg)
	needGen := msg == ""
	var (
		turnModel  agent.Model
		pricing    *llm.ModelPricing
		providerID string
		modelID    string
	)
	if needGen {
		if modelCfg, ok := a.ActiveModel(); ok && a.RT != nil && a.RT.Agent != nil && a.host.CreateTurnModel != nil {
			turnModel = a.host.CreateTurnModel(modelCfg)
			if a.host.ResolveComposerModelPricing != nil {
				pricing = a.host.ResolveComposerModelPricing(modelCfg)
			}
			providerID, modelID = modelCfg.ProviderID, modelCfg.ModelID
		}
		if turnModel == nil || (a.RT == nil || a.RT.Agent == nil) {
			a.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Type: "error"})
			return
		}
	}
	includeUnstaged := st.CommitIncludeUnstaged
	actionKind, opLabel := "commit", locales.GitCommit()
	if pushAfter {
		actionKind, opLabel = "commitAndPush", locales.GitCommitAndPush()
	}
	if needGen {
		st.CommitAction = "generating"
	} else {
		st.CommitAction = actionKind
	}
	st.Busy = true
	root := st.Status.Root
	sessionID := a.CurrentID
	targetLocale := st.CommitLang
	if targetLocale == "" {
		targetLocale = i18n.Locale()
	}
	rt := a.RT
	ag := rt.Agent
	run := func(async bool) {
		runUI := func(fn func()) {
			if async {
				rt.Dispatch(fn)
				return
			}
			fn()
		}
		ctx := context.Background()
		var err error
		if createNew {
			err = gitutil.CreateBranch(ctx, root, newBranch)
		}
		if err == nil && includeUnstaged {
			err = gitutil.Stage(ctx, root, "")
		}
		if err == nil && needGen {
			patch, ok, perr := gitutil.CollectCommitPatch(ctx, root)
			if perr != nil {
				err = perr
			} else if !ok {
				err = errors.New(locales.EnvGitCleanReason())
			} else {
				generated, gerr := ag.GenerateCommitMessage(ctx, turnModel, sessionID, patch.Patch, string(patch.Source), targetLocale, providerID, modelID, pricing)
				if gerr != nil || strings.TrimSpace(generated) == "" {
					runUI(func() {
						st.Busy = false
						st.CommitAction = ""
						a.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Type: "error"})
						a.refreshGitPanel(st)
						if a.host.NotifyPopoutWindows != nil {
							a.host.NotifyPopoutWindows()
						}
					})
					return
				}
				msg = strings.TrimSpace(generated)
				runUI(func() {
					st.CommitMsg = msg
					st.CommitAction = actionKind
				})
			}
		}
		if err == nil {
			err = gitutil.Commit(ctx, root, msg)
		}
		runUI(func() {
			st.Busy = false
			st.CommitAction = ""
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opLabel, err.Error()), Type: "error"})
				a.refreshGitPanel(st)
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				return
			}
			st.CommitMsg = ""
			st.CommitTargetNew = false
			st.CommitNewBranch = ""
			st.CommitDialogOpen = false
			a.PushToast(ui.Toast{Title: locales.GitCommitSuccessToast(), Type: "success"})
			if pushAfter {
				a.syncAfterEnvOrPanelGitMutation(st.Cwd)
				a.runGitRemoteSync(st, "push", locales.GitPush(), gitutil.Push)
			} else {
				a.syncAfterEnvOrPanelGitMutation(st.Cwd)
			}
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}
	if !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}

func (a *view) buildGitCommitDialog(c *ui.Context, tabID int, st *state.GitPanelState, staged, unstaged []gitutil.FileChange, plan GitSyncPlan, p theme.Palette) {
	if !st.CommitDialogOpen {
		return
	}
	m := locales.In(c.Locale())
	hasChanges := len(staged) > 0 || (st.CommitIncludeUnstaged && len(unstaged) > 0)
	disabled := st.Busy || st.SyncKind != "" || st.CommitAction != ""
	unpushed := 0
	if plan.Push.HasCount {
		unpushed = plan.Push.Count
	}
	publish := plan.NeverPublished && !plan.Push.Disabled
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
	branch := st.Status.Branch
	if branch == "" {
		branch = plan.Branch
	}

	generating := st.CommitAction == "generating"
	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		DialogKey:  fmt.Sprintf("git-commit-dlg-%d", tabID),
		Label:      fmt.Sprintf("%s (%s)", title, branch),
		Width:      480,
		BlockClose: disabled || st.CommitBranchMenuOpen || st.CommitLangMenuOpen,
		OnClose: func() {
			st.CommitBranchMenuOpen = false
			st.CommitLangMenuOpen = false
			st.CommitDialogOpen = false
		},
		Body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Gap(10).Children(func() {
				// 标题行 + AI 生成语言选择器
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, icons.GitCommit).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, title).FontSize(15).FontWeight(600).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
					if hasChanges {
						langBtn := ui.ButtonBase(c.Key(fmt.Sprintf("git-cm-lang-%d", tabID))).Height(24).
							Padding(0, 8).Radius(p.RSM).Cursor(ui.CursorPointer).Disabled(disabled).
							Label(commitLangLabel(commitLangChoice(st.CommitLang), m)).Expanded(st.CommitLangMenuOpen).Bind(&st.CommitLangAnchor)
						lbg := p.Card
						if st.CommitLangMenuOpen || langBtn.Hovered() {
							lbg = p.CardHover
						}
						p.Hover(langBtn.Background(lbg).Border(1, p.LineSoft))
						langBtn.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
								ui.Icon(c, icons.Sparkles).Size(11.5, 11.5).TextColor(p.InkFaint).Shrink(0)
								ui.Text(c, commitLangLabel(commitLangChoice(st.CommitLang), m)).FontSize(11.5).TextColor(p.InkMuted).SingleLine()
								ui.Icon(c, icons.ChevronDown).Size(11, 11).TextColor(p.InkFaint).Shrink(0)
							})
						})
						langBtn.OnClick(func() { st.CommitLangMenuOpen = !st.CommitLangMenuOpen })
					}
				})

				// 「提交到」目标分支行
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, m.GitCommitTo()).FontSize(12.5).TextColor(p.InkMuted).SingleLine().Shrink(0)
					if st.CommitTargetNew {
						ui.Row(c).Grow(1).MinWidth(0).Height(28).Padding(0, 6, 0, 8).Gap(6).AlignItems(ui.Center).
							Radius(p.RBtn).Border(1, p.LineFloat).Children(func() {
							ui.Icon(c, icons.GitBranch).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
							in := ui.TextInputBase(c.Key(fmt.Sprintf("git-new-br-in-%d", tabID)), &st.CommitNewBranch).
								Label(m.GitCommitNewBranch()).Placeholder(m.GitCommitNewBranchPlaceholder()).
								PlaceholderColor(p.InkFaint).FontSize(13).TextColor(p.Ink).
								Disabled(disabled).Grow(1).MinWidth(0).Bind(&st.CommitNewBranchInput)
							in.OnTextKey(func(k ui.TextKey) bool {
								if k.Mods == 0 && k.Key == ui.KeyEscape {
									st.CommitTargetNew = false
									st.CommitNewBranch = ""
									return true
								}
								return false
							})
							kit.IconButton(c, p, kit.IconButtonSpec{
								Key:      fmt.Sprintf("git-new-br-cancel-%d", tabID),
								Icon:     icons.Close,
								Label:    m.CommonCancel(),
								Size:     20,
								IconSize: 12,
								Radius:   p.RSM,
								OnClick: func() {
									st.CommitTargetNew = false
									st.CommitNewBranch = ""
								},
							})
						})
					} else {
						brBtn := ui.ButtonBase(c.Key(fmt.Sprintf("git-target-br-%d", tabID))).Height(26).
							Padding(0, 8).Radius(p.RBtn).Cursor(ui.CursorPointer).Disabled(disabled).
							Label(branch).Expanded(st.CommitBranchMenuOpen).Bind(&st.CommitBranchAnchor)
						bg := ui.Transparent
						if st.CommitBranchMenuOpen || brBtn.Hovered() {
							bg = p.CardHover
						}
						p.Hover(brBtn.Background(bg))
						brBtn.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
								ui.Icon(c, icons.GitBranch).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
								ui.Text(c, branch).FontSize(13).FontWeight(500).TextColor(p.Ink).SingleLine().MaxWidth(260)
								ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(p.InkMuted).Shrink(0)
							})
						})
						brBtn.OnClick(func() { st.CommitBranchMenuOpen = !st.CommitBranchMenuOpen })
					}
				})

				// 多行提交说明输入框（Cmd+Enter 提交）
				msgBox := ui.Column(c.Key(fmt.Sprintf("git-commit-msg-shell-%d", tabID))).FillWidth().MinHeight(86).
					Padding(8, 10).Radius(p.RBtn).Border(1, p.LineFloat).Background(p.Input)
				msgBox.Children(func() {
					in := ui.TextInputBase(c.Key(fmt.Sprintf("git-commit-msg-in-%d", tabID)), &st.CommitMsg).
						Multiline(true).Grow(1).FillWidth().MinHeight(68).
						Label(m.GitCommitMsgLabel()).Placeholder(m.GitCommitMessagePlaceholder()).
						PlaceholderColor(p.InkFaint).FontSize(13).LineHeight(1.5).TextColor(p.Ink).
						Disabled(disabled).Bind(&st.CommitInput)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == ui.Ctrl) && hasChanges && !disabled {
							st.CommitMsg = k.Text()
							a.submitGitCommitDialog(st, false)
							return true
						}
						return false
					})
				})
				if generating {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Icon(c, icons.Sparkles).Size(12.5, 12.5).TextColor(p.Accent).Shrink(0)
						ui.Text(c, m.GitP8CommitGenerating()).FontSize(12).TextColor(p.InkMuted).SingleLine()
					})
				}

				// 包含未暂存更改勾选行（仅在存在未暂存改动时出现）
				if len(unstaged) > 0 {
					incRow := ui.ButtonBase(c.Key(fmt.Sprintf("git-inc-unstaged-%d", tabID))).FillWidth().
						Padding(6, 6).Radius(p.RSM).Cursor(ui.CursorPointer).Disabled(disabled).
						Label(m.GitCommitIncludeUnstaged())
					bg := ui.Transparent
					if incRow.Hovered() {
						bg = p.CardHover
					}
					p.Hover(incRow.Background(bg))
					checkIcon := icons.Square
					checkCol := p.InkFaint
					if st.CommitIncludeUnstaged {
						checkIcon = icons.CheckSquare
						checkCol = p.Accent
					}
					incRow.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Icon(c, checkIcon).Size(14, 14).TextColor(checkCol).Shrink(0)
							ui.Text(c, m.GitCommitIncludeUnstaged()).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
							gitDiffStatRow(c, p, unstagedAdded, unstagedRemoved, false)
						})
					})
					incRow.OnClick(func() { st.CommitIncludeUnstaged = !st.CommitIncludeUnstaged })
				}
			})

			// 右对齐底部操作按钮栏
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				overlay.DialogActionButton(c, p, fmt.Sprintf("git-cm-cancel-%d", tabID), m.CommonCancel(), overlay.DialogToneSecondary, disabled, func() {
					st.CommitBranchMenuOpen = false
					st.CommitLangMenuOpen = false
					st.CommitDialogOpen = false
				})
				if hasChanges {
					commitLabel := m.GitCommit()
					if generating {
						commitLabel = m.GitP8CommitGeneratingShort()
					}
					if plan.CanPush {
						overlay.DialogActionButton(c, p, fmt.Sprintf("git-cm-push-%d", tabID), m.GitCommitAndPush(), overlay.DialogToneSecondary, disabled, func() {
							a.submitGitCommitDialog(st, true)
						})
					}
					overlay.DialogActionButton(c, p, fmt.Sprintf("git-cm-ok-%d", tabID), commitLabel, overlay.DialogTonePrimary, disabled, func() {
						a.submitGitCommitDialog(st, false)
					})
				} else {
					canPushNow := !disabled && (unpushed > 0 || publish)
					overlay.DialogActionButton(c, p, fmt.Sprintf("git-push-only-%d", tabID), pushLabel, overlay.DialogTonePrimary, !canPushNow, func() {
						st.CommitDialogOpen = false
						a.runGitRemoteSync(st, "push", m.GitPush(), gitutil.Push)
					})
				}
			})
		},
	})

	a.buildGitCommitDialogPopovers(c, tabID, st, branch, p, m)
}
