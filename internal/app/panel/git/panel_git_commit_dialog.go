// panel_git_commit_dialog.go 实现对齐 Electron CommitPushDialog 的提交与推送模态弹窗及目标分支选择器。
package git

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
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
	st.CommitDialogOpen, st.CommitBranchMenuOpen, st.CommitLangMenuOpen = true, false, false
	st.CommitTargetNew, st.CommitNewBranch = false, ""
	st.CommitIncludeUnstaged = stagedCount == 0 && unstagedCount > 0
	if !st.BranchesLoaded {
		a.loadGitBranches(st, false)
	}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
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
	var genPlan commitGenPlan
	if needGen {
		genPlan = a.resolveCommitGenPlan(true)
		if !genPlan.canGenerate() {
			a.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Description: genPlan.reason, Type: "error"})
			return
		}
	}
	includeUnstaged := st.CommitIncludeUnstaged
	actionKind, opLabel := "commit", locales.GitCommit()
	if pushAfter {
		actionKind, opLabel = "commitAndPush", locales.GitCommitAndPush()
	}
	st.CommitAction = actionKind
	if needGen {
		st.CommitAction = "generating"
	}
	st.Busy = true
	a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
	root, sessionID, runOneshot := st.Status.Root, a.CurrentID, a.host.RunOneshotText
	targetLocale := st.CommitLang
	if targetLocale == "" {
		targetLocale = i18n.Locale()
	}
	rt := a.RT
	var ag *agent.Kernel
	if rt != nil {
		ag = rt.Agent
	}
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
				generated, gerr := generateCommitMessageThreeTier(ctx, ag, genPlan, runOneshot, sessionID, root, patch.Patch, string(patch.Source), targetLocale)
				if gerr != nil || strings.TrimSpace(generated) == "" {
					desc := ""
					if gerr != nil {
						desc = gerr.Error()
					}
					runUI(func() {
						st.Busy, st.CommitAction = false, ""
						a.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Description: desc, Type: "error"})
						a.refreshGitPanel(st)
						a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
						if a.host.NotifyPopoutWindows != nil {
							a.host.NotifyPopoutWindows()
						}
					})
					return
				}
				msg = strings.TrimSpace(generated)
				runUI(func() {
					st.CommitMsg, st.CommitAction = msg, actionKind
					a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
				})
			}
		}
		if err == nil {
			err = gitutil.Commit(ctx, root, msg)
		}
		runUI(func() {
			st.Busy, st.CommitAction = false, ""
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opLabel, err.Error()), Type: "error"})
				a.refreshGitPanel(st)
				a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				return
			}
			st.CommitMsg, st.CommitTargetNew, st.CommitNewBranch, st.CommitDialogOpen = "", false, "", false
			a.PushToast(ui.Toast{Title: locales.GitCommitSuccessToast(), Type: "success"})
			a.syncAfterEnvOrPanelGitMutation(st.Cwd)
			if pushAfter {
				a.runGitRemoteSync(st, "push", locales.GitPush(), gitutil.Push)
			}
			a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}
	if rt == nil || !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}

func (a *view) buildGitCommitDialog(tabID int, st *state.GitPanelState, staged, unstaged []gitutil.FileChange, plan GitSyncPlan, p theme.Palette) {
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainPanel)
		return st.CommitDialogOpen
	}, func() {
		a.buildGitCommitDialogBody(tabID, st, staged, unstaged, plan, p)
	})
}

func (a *view) buildGitCommitDialogBody(tabID int, st *state.GitPanelState, staged, unstaged []gitutil.FileChange, plan GitSyncPlan, p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	msgSig := ui.NewSignal(st.CommitMsg)
	newBrSig := ui.NewSignal(st.CommitNewBranch)
	ui.Watch(func() uint64 {
		return a.Signals.Watch(kit.DomainOverlays) + a.Signals.Watch(kit.DomainPanel)
	}, func(_, _ uint64) {
		if msgSig.Peek() != st.CommitMsg {
			msgSig.Set(st.CommitMsg)
		}
		if newBrSig.Peek() != st.CommitNewBranch {
			newBrSig.Set(st.CommitNewBranch)
		}
	})

	isDisabled := func() bool { return st.Busy || st.SyncKind != "" || st.CommitAction != "" }
	hasChangesFn := func() bool { return len(staged) > 0 || (st.CommitIncludeUnstaged && len(unstaged) > 0) }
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
	var unstagedAdded, unstagedRemoved int
	for _, ch := range unstaged {
		unstagedAdded += ch.UnstagedAdded
		unstagedRemoved += ch.UnstagedRemoved
	}
	branch := st.Status.Branch
	if branch == "" {
		branch = plan.Branch
	}
	initTitle := pushLabel
	if hasChangesFn() {
		initTitle = m.GitOpenCommitDialog()
	}

	overlay.ModalDialog(p, overlay.ModalDialogSpec{
		DialogKey:      fmt.Sprintf("git-commit-dlg-%d", tabID),
		Label:          fmt.Sprintf("%s (%s)", initTitle, branch),
		Width:          480,
		BlockCloseFunc: func() bool { return isDisabled() || st.CommitBranchMenuOpen || st.CommitLangMenuOpen },
		OnClose: func() {
			st.CommitBranchMenuOpen, st.CommitLangMenuOpen, st.CommitDialogOpen = false, false, false
			a.Signals.Notify(kit.DomainOverlays)
		},
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(20, 20, 0, 20), s.Gap(10)).Children(func() {
				watchDialog := func() { _ = a.Signals.Watch(kit.DomainOverlays); _ = a.Signals.Watch(kit.DomainPanel) }
				disabledReader := func() bool { watchDialog(); return isDisabled() }
				hasChangesReader := func() bool { watchDialog(); return hasChangesFn() }
				langOpenReader := func() bool { _ = a.Signals.Watch(kit.DomainOverlays); return st.CommitLangMenuOpen }
				langLabelReader := func() string {
					_ = a.Signals.Watch(kit.DomainOverlays)
					return commitLangLabel(commitLangChoice(st.CommitLang), m)
				}

				// 标题行 + AI 生成语言选择器（按钮常驻稳定挂载，避免展开子菜单时锚点失位）
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Icon(icons.GitCommit).Style(s.Width(16), s.Height(16), s.TextColor(p.InkMuted), s.NoShrink(true))
					ui.Text(func() string {
						if hasChangesReader() {
							return m.GitOpenCommitDialog()
						}
						return pushLabel
					}).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					ui.Show(hasChangesReader, func() {
						initGenCap := a.resolveCommitGenPlan(false)
						genDisabled := func() bool { watchDialog(); return isDisabled() || !a.resolveCommitGenPlan(false).canGenerate() }
						a.buildGitCommitGenButton(tabID, st, initGenCap, genDisabled, p)
						langBtn := ui.ButtonBase().Key(fmt.Sprintf("git-cm-lang-%d", tabID)).Style(
							s.Height(24), s.Padding(0, 8), s.Radius(p.RSM), s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if genDisabled() {
									return p.Shell
								}
								if langOpenReader() {
									return p.CardHover
								}
								return p.Card
							}),
							s.BorderWidth(1), s.BorderColor(p.LineSoft),
							s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
						).Disabled(genDisabled).Label(langLabelReader).Expanded(langOpenReader).Ref(&st.CommitLangAnchor)
						if !initGenCap.canGenerate() {
							langBtn.Tooltip(initGenCap.reason)
						}
						langBtn.Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
								ui.Text(langLabelReader).Style(s.FontSize(11.5), s.TextColor(func() s.Color {
									if genDisabled() {
										return p.InkFaint
									}
									return p.InkMuted
								}), s.SingleLine(true))
								ui.Icon(icons.ChevronDown).Style(s.Width(11), s.Height(11), s.TextColor(p.InkFaint), s.NoShrink(true))
							})
						})
						langBtn.OnClick(func() {
							st.CommitLangMenuOpen = !st.CommitLangMenuOpen
							a.Signals.Notify(kit.DomainOverlays)
						})
					})
				})

				// 「提交到」目标分支行（仅随 CommitTargetNew 切换分支按钮与新建输入框，保持锚点稳定）
				a.buildGitCommitTargetBranchRow(tabID, st, newBrSig, branch, disabledReader, p, m)

				// 多行提交说明输入框（保持稳定挂载不随下拉菜单重建失焦；Cmd+Enter 提交）
				ui.Column().Key(fmt.Sprintf("git-commit-msg-shell-%d", tabID)).Style(
					s.Width(s.Fill), s.MinHeight(86), s.Padding(8, 10), s.Radius(p.RBtn),
					s.BorderWidth(1), s.BorderColor(p.LineFloat), s.Background(p.Input),
				).Children(func() {
					ta := ui.TextAreaBase(msgSig).Lines(3, 6).
						Placeholder(m.GitCommitMessagePlaceholder()).
						OnChange(func() { st.CommitMsg = msgSig.Peek() }).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == ui.Ctrl) && hasChangesFn() && !isDisabled() {
								st.CommitMsg = k.Text()
								msgSig.Set(st.CommitMsg)
								if strings.TrimSpace(st.CommitMsg) == "" && !a.resolveCommitGenPlan(false).canGenerate() {
									return true
								}
								a.submitGitCommitDialog(st, false)
								return true
							}
							return false
						})
					ta.Key(fmt.Sprintf("git-commit-msg-in-%d", tabID)).Style(
						s.Grow(1), s.Width(s.Fill), s.MinHeight(68),
						s.FontSize(13), s.LineHeight(1.5), s.TextColor(p.Ink), s.PlaceholderColor(p.InkFaint),
					).Label(m.GitCommitMsgLabel()).Disabled(func() bool {
						_ = a.Signals.Watch(kit.DomainOverlays)
						_ = a.Signals.Watch(kit.DomainPanel)
						return isDisabled()
					}).Ref(&st.CommitInput)
				})

				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainOverlays)
					_ = a.Signals.Watch(kit.DomainPanel)
					disabled := isDisabled()
					genCap := a.resolveCommitGenPlan(false)
					if st.CommitAction == "generating" {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Icon(icons.Sparkles).Style(s.Width(12.5), s.Height(12.5), s.TextColor(p.Accent), s.NoShrink(true))
							ui.Text(m.GitP8CommitGenerating()).Style(s.FontSize(12), s.TextColor(p.InkMuted), s.SingleLine(true))
						})
					} else if hasChangesFn() && !genCap.canGenerate() && strings.TrimSpace(msgSig.Get()) == "" {
						ui.Text(genCap.reason).Style(s.Width(s.Fill), s.FontSize(11.5), s.LineHeight(1.4), s.TextColor(p.InkMuted))
					}
					if len(unstaged) > 0 {
						incRow := ui.ButtonBase().Key(fmt.Sprintf("git-inc-unstaged-%d", tabID)).Style(
							s.Width(s.Fill), s.Padding(6, 6), s.Radius(p.RSM), s.Cursor(s.CursorPointer),
							s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
						).Disabled(disabled).Label(m.GitCommitIncludeUnstaged())
						checkIcon, checkCol := icons.Square, p.InkFaint
						if st.CommitIncludeUnstaged {
							checkIcon, checkCol = icons.CheckSquare, p.Accent
						}
						incRow.Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.Icon(checkIcon).Style(s.Width(14), s.Height(14), s.TextColor(checkCol), s.NoShrink(true))
								ui.Text(m.GitCommitIncludeUnstaged()).Style(s.FontSize(12.5), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
								gitDiffStatRow(p, unstagedAdded, unstagedRemoved, false)
							})
						})
						incRow.OnClick(func() {
							st.CommitIncludeUnstaged = !st.CommitIncludeUnstaged
							a.Signals.Notify(kit.DomainOverlays)
						})
					}
				})
			})

			// 右对齐底部操作按钮栏
			ui.Dynamic(func() {
				_ = a.Signals.Watch(kit.DomainOverlays)
				_ = a.Signals.Watch(kit.DomainPanel)
				disabled := isDisabled()
				hasChanges := hasChangesFn()
				generating := st.CommitAction == "generating"
				commitDisabled := disabled || (hasChanges && !a.resolveCommitGenPlan(false).canGenerate() && strings.TrimSpace(msgSig.Get()) == "")
				ui.Row().Style(s.Width(s.Fill), s.Padding(20), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Spacer()
					overlay.DialogActionButton(p, fmt.Sprintf("git-cm-cancel-%d", tabID), m.CommonCancel(), overlay.DialogToneSecondary, disabled, func() {
						st.CommitBranchMenuOpen = false
						st.CommitLangMenuOpen = false
						st.CommitDialogOpen = false
						a.Signals.Notify(kit.DomainOverlays)
					})
					if hasChanges {
						commitLabel := m.GitCommit()
						if generating {
							commitLabel = m.GitP8CommitGeneratingShort()
						}
						if plan.CanPush {
							overlay.DialogActionButton(p, fmt.Sprintf("git-cm-push-%d", tabID), m.GitCommitAndPush(), overlay.DialogToneSecondary, commitDisabled, func() {
								a.submitGitCommitDialog(st, true)
							})
						}
						overlay.DialogActionButton(p, fmt.Sprintf("git-cm-ok-%d", tabID), commitLabel, overlay.DialogTonePrimary, commitDisabled, func() {
							a.submitGitCommitDialog(st, false)
						})
					} else {
						canPushNow := !disabled && (unpushed > 0 || publish)
						overlay.DialogActionButton(p, fmt.Sprintf("git-push-only-%d", tabID), pushLabel, overlay.DialogTonePrimary, !canPushNow, func() {
							st.CommitDialogOpen = false
							a.Signals.Notify(kit.DomainOverlays)
							a.runGitRemoteSync(st, "push", m.GitPush(), gitutil.Push)
						})
					}
				})
			})
		},
	})

	a.buildGitCommitDialogPopovers(tabID, st, branch, p, m)
}
