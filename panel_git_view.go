// panel_git_view.go 渲染虚拟化 Git 变更文件列表与内联 Diff 对比区。
package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/ui/form"
)

func (a *app) buildGitPane(c *ui.Context, tab *panelTab, p palette) {
	m := locales.In(c.Locale())
	st := tab.git
	if st == nil {
		return
	}
	if strings.TrimSpace(st.cwd) == "" {
		panelPlaceholder(c, p, placeholderSpec{
			key:      fmt.Sprintf("git-nocwd-%d", tab.id),
			icon:     iconGitBranch,
			title:    m.GitNoProjectTitle(),
			subtitle: m.GitNoProjectSubtitle(),
			actions: func() {
				a.panelActionButton(c, "git-add-proj", m.CmdKAddProject(), p, a.addProjectFromDialog)
			},
		})
		return
	}
	if !st.loading && !st.status.IsRepo && st.errText == "" {
		subTitle := shortenHomePath(st.cwd)
		if len(st.subRepos) > 0 {
			subTitle = m.GitSubReposHint()
		}
		panelPlaceholder(c, p, placeholderSpec{
			key:      fmt.Sprintf("git-notrepo-%d", tab.id),
			icon:     iconGitBranch,
			title:    m.GitNotRepoTitle(),
			subtitle: subTitle,
			subColor: p.inkFaint,
			subSize:  12,
			gap:      8,
			actions: func() {
				ui.Column(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					if len(st.subRepos) > 0 {
						ui.Text(c, m.GitSubReposTitle()).FontSize(11.5).FontWeight(500).TextColor(p.inkMuted)
						ui.Column(c).MaxWidth(280).FillWidth().Gap(4).Children(func() {
							for _, repoDir := range st.subRepos {
								targetDir := repoDir
								rel := targetDir
								if r, rerr := filepath.Rel(st.cwd, targetDir); rerr == nil && r != "" {
									rel = r
								}
								btn := ui.ButtonBase(c.Key("git-subrepo-"+targetDir)).FillWidth().Height(28).Padding(0, 8).
									Radius(p.rSM).Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center).
									Cursor(ui.CursorPointer).Label(rel).Tooltip(shortenHomePath(targetDir))
								if btn.Hovered() {
									btn.Background(p.cardHover)
								}
								p.hover(btn).Children(func() {
									ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Icon(c, iconGitBranch).Size(12.5, 12.5).TextColor(p.inkMuted).Shrink(0)
										ui.Text(c, rel).FontSize(12).TextColor(p.ink).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
									})
								})
								btn.OnClick(func() {
									st.cwd = targetDir
									a.refreshGitPanel(st)
								})
							}
						})
					}
					a.panelActionButton(c, fmt.Sprintf("git-recheck-%d", tab.id), m.GitRecheck(), p, func() { a.refreshGitPanel(st) })
				})
			},
		})
		return
	}

	var staged, unstaged []gitutil.FileChange
	for _, ch := range st.status.Changes {
		if ch.Staged {
			staged = append(staged, ch)
		}
		if ch.Unstaged {
			unstaged = append(unstaged, ch)
		}
	}

	ui.Column(c.Key(fmt.Sprintf("git-pane-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 顶部：分支名 + 全部暂存/取消暂存 + 刷新
		ui.Row(c.Key(fmt.Sprintf("git-hdr-%d", tab.id))).Shrink(0).FillWidth().Height(36).Padding(0, 10).Gap(6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			branch := st.status.Branch
			if branch == "" {
				branch = m.CommonLoading()
			}
			ui.Icon(c, iconGitBranch).Size(13.5, 13.5).TextColor(p.inkMuted).Shrink(0)
			ui.Text(c, branch).FontSize(13).FontWeight(500).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			if len(unstaged) > 0 {
				a.gitSmallPillButton(c, fmt.Sprintf("git-stage-all-%d", tab.id), m.GitStageAll(), p, st.busy, func() {
					a.runGitMutation(st, m.GitStageAll(), func(ctx context.Context, root string) error {
						return gitutil.Stage(ctx, root, "")
					}, nil)
				})
			}
			if len(staged) > 0 {
				a.gitSmallPillButton(c, fmt.Sprintf("git-unstage-all-%d", tab.id), m.GitUnstageAll(), p, st.busy, func() {
					a.runGitMutation(st, m.GitUnstage(), func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, "")
					}, nil)
				})
			}
			a.panelHeaderIconButton(c, fmt.Sprintf("git-refresh-%d", tab.id), m.GitRefreshLabel(), m.SettingsStorageRefresh(), iconRefreshCw, p, func() {
				a.refreshGitPanel(st)
			})
		})

		if st.errText != "" {
			ui.Row(c).Shrink(0).FillWidth().Padding(6, 10).Background(p.danger.Alpha(0.10)).Children(func() {
				ui.Text(c, st.errText).FontSize(12).TextColor(p.danger)
			})
		}

		// 提交输入条（统一复用 form.TextField，自动带平台右键编辑菜单）
		ui.Row(c.Key(fmt.Sprintf("git-commit-row-%d", tab.id))).Shrink(0).FillWidth().Padding(8, 10).Gap(6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			canCommit := !st.busy && len(staged) > 0 && strings.TrimSpace(st.commitMsg) != ""
			box, _ := form.TextField(c, p.core, form.TextFieldSpec{
				BoxKey:      fmt.Sprintf("git-commit-box-%d", tab.id),
				InputKey:    fmt.Sprintf("git-commit-in-%d", tab.id),
				Value:       &st.commitMsg,
				Handle:      &st.commitInput,
				Label:       m.GitCommitMsgLabel(),
				Placeholder: m.GitCommitMsgPlaceholder(),
				Height:      30,
				FontSize:    12.5,
				OnTextKey: func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == 0) && canCommit {
						a.submitGitCommit(st)
						return true
					}
					return false
				},
			})
			box.Grow(1).MinWidth(0)
			actionButton(c, p, actionButtonSpec{
				key:      fmt.Sprintf("git-commit-btn-%d", tab.id),
				label:    m.GitCommit(),
				icon:     iconGitCommit,
				iconSize: 13,
				tone:     actionTonePrimary,
				size:     actionSizeLG,
				disabled: !canCommit,
				onClick:  func() { a.submitGitCommit(st) },
			})
		})

		// 放弃改动内联确认条
		if st.discardConfirm != nil {
			dc := *st.discardConfirm
			ui.Row(c.Key(fmt.Sprintf("git-discard-bar-%d", tab.id))).Shrink(0).FillWidth().Padding(6, 10).Gap(8).
				AlignItems(ui.Center).Background(p.danger.Alpha(0.10)).BorderWidth(0, 0, 1, 0).BorderColor(p.danger.Alpha(0.25)).Children(func() {
				ui.Text(c, m.GitDiscardConfirm(filepath.Base(dc.Path))).
					FontSize(12).TextColor(p.danger).Grow(1).MinWidth(0).SingleLine()
				a.gitSmallPillButton(c, fmt.Sprintf("git-dc-cancel-%d", tab.id), m.CommonCancel(), p, false, func() {
					st.discardConfirm = nil
				})
				actionButton(c, p, actionButtonSpec{
					key:        fmt.Sprintf("git-dc-ok-%d", tab.id),
					label:      m.GitDiscardConfirmButton(),
					tone:       actionToneDanger,
					size:       actionSizeXS,
					fontWeight: 500,
					onClick: func() {
						st.discardConfirm = nil
						a.runGitMutation(st, m.GitDiscardChange(), func(ctx context.Context, root string) error {
							return gitutil.Discard(ctx, root, dc)
						}, nil)
					},
				})
			})
		}

		// 改动文件列表
		if len(st.status.Changes) == 0 && !st.loading {
			panelPlaceholder(c, p, placeholderSpec{
				key:       fmt.Sprintf("git-clean-%d", tab.id),
				icon:      iconCheckCircle,
				iconSize:  24,
				iconColor: p.ok,
				subtitle:  m.GitCleanWorkspace(),
				subSize:   13,
				gap:       8,
			})
			return
		}

		type gitListRow struct {
			key    string
			header bool
			staged bool
			topPad float32
			title  string
			change gitutil.FileChange
		}
		rows := make([]gitListRow, 0, len(staged)+len(unstaged)+2)
		if len(staged) > 0 {
			rows = append(rows, gitListRow{
				key:    "hdr-staged",
				header: true,
				staged: true,
				topPad: 2,
				title:  m.GitStagedSection(len(staged)),
			})
			for _, ch := range staged {
				rows = append(rows, gitListRow{key: "s:" + ch.Path, staged: true, change: ch})
			}
		}
		if len(unstaged) > 0 {
			topPad := float32(2)
			if len(staged) > 0 {
				topPad = 8
			}
			rows = append(rows, gitListRow{
				key:    "hdr-unstaged",
				header: true,
				staged: false,
				topPad: topPad,
				title:  m.GitUnstagedSection(len(unstaged)),
			})
			for _, ch := range unstaged {
				rows = append(rows, gitListRow{key: "u:" + ch.Path, staged: false, change: ch})
			}
		}

		st.listState.Key = func(i int) any {
			if i >= 0 && i < len(rows) {
				return rows[i].key
			}
			return i
		}
		ui.List(c.Key(fmt.Sprintf("git-list-%d", tab.id)), &st.listState, len(rows), func(i int) {
			r := rows[i]
			if r.header {
				col := p.inkMuted
				if r.staged {
					col = p.ok
				}
				ui.Text(c, r.title).FontSize(11.5).FontWeight(500).TextColor(col).Padding(r.topPad, 6, 2, 6)
				return
			}
			a.buildGitChangeRow(c, tab.id, st, r.change, r.staged, p)
		}).Shrink(0).MaxHeight(200).FillWidth().Padding(6, 8).Gap(2).
			TrackScroll(&st.listScroll).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft)

		// 底部 Diff 预览区（MyGo 原生 editor.DiffView）
		a.buildGitDiffArea(c, tab, st, p)
	})
}

func (a *app) buildGitChangeRow(c *ui.Context, tabID int, st *gitPanelState, ch gitutil.FileChange, staged bool, p palette) {
	m := locales.In(c.Locale())
	selected := st.selectedPath == ch.Path && st.selectedStaged == staged
	kindKey := "u"
	if staged {
		kindKey = "s"
	}
	rowKey := fmt.Sprintf("git-row-%d-%s-%s", tabID, kindKey, ch.Path)
	shell := ui.Row(c.Key(rowKey)).FillWidth().Height(26).Padding(0, 6).Radius(p.rSM).
		AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)
	hovered := shell.Hovered()
	bg := ui.Transparent
	if selected {
		bg = p.cardHover
	} else if hovered {
		bg = p.cardHover.Alpha(0.65)
	}
	p.hover(shell.Background(bg))

	statusCode, statusCol := gitStatusBadge(ch, staged, p)
	changeCopy := ch
	shell.Children(func() {
		sel := ui.ButtonBase(c.Key(rowKey + "-sel")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(ch.Path)
		sel.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, statusCode).FontSize(11).FontWeight(600).TextColor(statusCol).Width(14).TextAlign(ui.Center).Shrink(0)
				ui.Text(c, filepath.Base(ch.Path)).FontSize(12.5).TextColor(p.ink).SingleLine().Shrink(0)
				if dir := filepath.Dir(ch.Path); dir != "." && dir != "" {
					ui.Text(c, dir).FontSize(11.5).TextColor(p.inkFaint).SingleLine().Grow(1).MinWidth(0)
				} else {
					ui.Spacer(c)
				}
			})
		})
		sel.OnClick(func() {
			a.loadGitFileDiff(st, changeCopy, staged)
		})

		if hovered || selected {
			if staged {
				a.miniActionButton(c, rowKey+"-unstage", iconMinus, m.GitUnstage(), p, func() {
					a.runGitMutation(st, m.GitUnstage(), func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, changeCopy.Path)
					}, nil)
				})
			} else {
				a.miniActionButton(c, rowKey+"-stage", iconPlus, m.GitStageChange(), p, func() {
					a.runGitMutation(st, m.GitStage(), func(ctx context.Context, root string) error {
						return gitutil.Stage(ctx, root, changeCopy.Path)
					}, nil)
				})
				a.miniActionButton(c, rowKey+"-discard", iconUndo, m.GitDiscardChange(), p, func() {
					cp := changeCopy
					st.discardConfirm = &cp
				})
			}
		}
	})
}

func (a *app) buildGitDiffArea(c *ui.Context, tab *panelTab, st *gitPanelState, p palette) {
	m := locales.In(c.Locale())
	ui.Column(c.Key(fmt.Sprintf("git-diff-area-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if st.selectedPath == "" {
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
				ui.Text(c, m.GitClickFileForDiff()).FontSize(12.5).TextColor(p.inkFaint)
			})
			return
		}
		// Diff 工具条：文件名 + +N/-M + 统一/分栏 + 换行 + 打开预览
		ui.Row(c.Key(fmt.Sprintf("git-diff-hdr-%d", tab.id))).Shrink(0).FillWidth().Height(32).Padding(0, 10).Gap(6).
			AlignItems(ui.Center).Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			scopeTag := m.GitScopeUnstaged()
			if st.selectedStaged {
				scopeTag = m.GitScopeStaged()
			}
			ui.Text(c, scopeTag).FontSize(11).TextColor(p.inkMuted).Padding(1, 5).Radius(p.rXS).
				Background(p.cardHover).Shrink(0)
			ui.Text(c, st.selectedPath).FontSize(12).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			diffStat(c, p, st.diffAdded, st.diffDeleted, 11.5, 6, false, false)
			layoutLabel := m.GitDiffSwitchToSplit()
			if a.prefs.DiffSplit {
				layoutLabel = m.GitDiffSwitchToUnified()
			}
			a.panelHeaderIconButton(c, fmt.Sprintf("git-diff-layout-%d", tab.id), layoutLabel, layoutLabel, iconColumns, p, func() {
				a.prefs.DiffSplit = !a.prefs.DiffSplit
				a.savePreferences()
			})
			a.panelHeaderIconButton(c, fmt.Sprintf("git-diff-wrap-%d", tab.id), m.GitDiffWrapLabel(), m.PreviewWrapTooltip(), iconWrapText, p, func() {
				a.prefs.DiffWrap = boolPtr(!a.prefs.diffWrapEnabled())
				a.savePreferences()
			})
			if st.status.Root != "" {
				full := filepath.Join(st.status.Root, filepath.FromSlash(st.selectedPath))
				a.panelHeaderIconButton(c, fmt.Sprintf("git-diff-open-%d", tab.id), m.GitDiffPreviewLabel(), m.GitDiffPreviewTooltip(), iconFileCode, p, func() {
					a.openFilePreview(c, full)
				})
			}
		})

		switch {
		case st.diffLoading:
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
				ui.Text(c, m.GitDiffLoading()).FontSize(12.5).TextColor(p.inkFaint)
			})
		case st.diffErr != "":
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Padding(0, 20).Children(func() {
				ui.Text(c, st.diffErr).FontSize(12.5).TextColor(p.danger)
			})
		case st.diffState != nil:
			if a.prefs.DiffSplit {
				st.diffState.Layout = editor.DiffSplit
			} else {
				st.diffState.Layout = editor.DiffUnified
			}
			st.diffState.Wrap = a.prefs.diffWrapEnabled()
			st.diffState.Theme = a.plumeEditorTheme(p, p.shell)
			st.diffState.Font = ui.Font{Size: a.prefs.codeFontSizeValue()}
			editor.DiffView(c.Key(fmt.Sprintf("git-diff-view-%d-%d", tab.id, st.diffGen)), st.diffState).
				Grow(1).MinHeight(0).FillWidth().Bind(&tab.handle)
		}
	})
}
