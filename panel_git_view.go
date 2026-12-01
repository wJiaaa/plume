// 右侧 Git 面板原生 UI 渲染：分支顶栏、提交输入区、暂存/未暂存文件行与 DiffView 视图。
package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/gitutil"
)

func (a *app) buildGitPane(c *ui.Context, tab *panelTab, p palette) {
	st := tab.git
	if st == nil {
		return
	}
	if strings.TrimSpace(st.cwd) == "" {
		panelPlaceholder(c, p, placeholderSpec{
			key:      fmt.Sprintf("git-nocwd-%d", tab.id),
			icon:     iconGitBranch,
			title:    "当前没有关联项目目录",
			subtitle: "选择一个 Git 项目后，可在这里查看分支、分栏 Diff 并暂存提交。",
			actions: func() {
				a.panelActionButton(c, "git-add-proj", "添加项目…", p, a.addProjectFromDialog)
			},
		})
		return
	}
	if !st.loading && !st.status.IsRepo && st.errText == "" {
		panelPlaceholder(c, p, placeholderSpec{
			key:      fmt.Sprintf("git-notrepo-%d", tab.id),
			icon:     iconGitBranch,
			title:    "当前目录不是 Git 仓库",
			subtitle: shortenHomePath(st.cwd),
			subColor: p.inkFaint,
			subSize:  12,
			gap:      8,
			actions: func() {
				a.panelActionButton(c, fmt.Sprintf("git-recheck-%d", tab.id), "重新检测", p, func() { a.refreshGitPanel(st) })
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
				branch = "加载中…"
			}
			ui.Icon(c, iconGitBranch).Size(13.5, 13.5).TextColor(p.inkMuted).Shrink(0)
			ui.Text(c, branch).FontSize(13).FontWeight(500).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			if len(unstaged) > 0 {
				a.gitSmallPillButton(c, fmt.Sprintf("git-stage-all-%d", tab.id), "全部暂存", p, st.busy, func() {
					a.runGitMutation(st, "全部暂存", func(ctx context.Context, root string) error {
						return gitutil.Stage(ctx, root, "")
					}, nil)
				})
			}
			if len(staged) > 0 {
				a.gitSmallPillButton(c, fmt.Sprintf("git-unstage-all-%d", tab.id), "全部取消", p, st.busy, func() {
					a.runGitMutation(st, "取消暂存", func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, "")
					}, nil)
				})
			}
			a.panelHeaderIconButton(c, fmt.Sprintf("git-refresh-%d", tab.id), "刷新 Git 状态", "刷新", iconRefreshCw, p, func() {
				a.refreshGitPanel(st)
			})
		})

		if st.errText != "" {
			ui.Row(c).Shrink(0).FillWidth().Padding(6, 10).Background(p.danger.Alpha(0.10)).Children(func() {
				ui.Text(c, st.errText).FontSize(12).TextColor(p.danger)
			})
		}

		// 提交输入条
		ui.Row(c.Key(fmt.Sprintf("git-commit-row-%d", tab.id))).Shrink(0).FillWidth().Padding(8, 10).Gap(6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			inBox := ui.Row(c.Key(fmt.Sprintf("git-commit-box-%d", tab.id))).Grow(1).MinWidth(0).Height(30).
				Padding(0, 8).Radius(p.rBtn).Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center)
			canCommit := !st.busy && len(staged) > 0 && strings.TrimSpace(st.commitMsg) != ""
			inBox.Children(func() {
				in := ui.TextInputBase(c.Key(fmt.Sprintf("git-commit-in-%d", tab.id)), &st.commitMsg).
					Label("提交信息").Placeholder("输入提交信息（先暂存改动）…").PlaceholderColor(p.inkFaint).
					FontSize(12.5).TextColor(p.ink).Grow(1).MinWidth(0).Bind(&st.commitInput)
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == 0) && canCommit {
						a.submitGitCommit(st)
						return true
					}
					return false
				})
			})
			actionButton(c, p, actionButtonSpec{
				key:      fmt.Sprintf("git-commit-btn-%d", tab.id),
				label:    "提交",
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
				ui.Text(c, fmt.Sprintf("确定放弃 %s 的未暂存改动？", filepath.Base(dc.Path))).
					FontSize(12).TextColor(p.danger).Grow(1).MinWidth(0).SingleLine()
				a.gitSmallPillButton(c, fmt.Sprintf("git-dc-cancel-%d", tab.id), "取消", p, false, func() {
					st.discardConfirm = nil
				})
				actionButton(c, p, actionButtonSpec{
					key:        fmt.Sprintf("git-dc-ok-%d", tab.id),
					label:      "确认放弃",
					tone:       actionToneDanger,
					size:       actionSizeXS,
					fontWeight: 500,
					onClick: func() {
						st.discardConfirm = nil
						a.runGitMutation(st, "放弃改动", func(ctx context.Context, root string) error {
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
				subtitle:  "工作区干净，没有未提交的改动。",
				subSize:   13,
				gap:       8,
			})
			return
		}

		ui.Scroll(c.Key(fmt.Sprintf("git-list-scroll-%d", tab.id))).Shrink(0).MaxHeight(200).FillWidth().
			TrackScroll(&st.listScroll).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			ui.Column(c).FillWidth().Padding(6, 8).Gap(2).Children(func() {
				if len(staged) > 0 {
					ui.Text(c, fmt.Sprintf("已暂存（%d）", len(staged))).FontSize(11.5).FontWeight(500).
						TextColor(p.ok).Padding(2, 6, 2, 6)
					for _, ch := range staged {
						a.buildGitChangeRow(c, tab.id, st, ch, true, p)
					}
				}
				if len(unstaged) > 0 {
					topPad := float32(2)
					if len(staged) > 0 {
						topPad = 8
					}
					ui.Text(c, fmt.Sprintf("未暂存（%d）", len(unstaged))).FontSize(11.5).FontWeight(500).
						TextColor(p.inkMuted).Padding(topPad, 6, 2, 6)
					for _, ch := range unstaged {
						a.buildGitChangeRow(c, tab.id, st, ch, false, p)
					}
				}
			})
		})

		// 底部 Diff 预览区（MyGo 原生 editor.DiffView）
		a.buildGitDiffArea(c, tab, st, p)
	})
}

func (a *app) buildGitChangeRow(c *ui.Context, tabID int, st *gitPanelState, ch gitutil.FileChange, staged bool, p palette) {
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
				a.miniActionButton(c, rowKey+"-unstage", iconMinus, "取消暂存", p, func() {
					a.runGitMutation(st, "取消暂存", func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, changeCopy.Path)
					}, nil)
				})
			} else {
				a.miniActionButton(c, rowKey+"-stage", iconPlus, "暂存改动", p, func() {
					a.runGitMutation(st, "暂存", func(ctx context.Context, root string) error {
						return gitutil.Stage(ctx, root, changeCopy.Path)
					}, nil)
				})
				a.miniActionButton(c, rowKey+"-discard", iconUndo, "放弃改动", p, func() {
					cp := changeCopy
					st.discardConfirm = &cp
				})
			}
		}
	})
}

func (a *app) buildGitDiffArea(c *ui.Context, tab *panelTab, st *gitPanelState, p palette) {
	ui.Column(c.Key(fmt.Sprintf("git-diff-area-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if st.selectedPath == "" {
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
				ui.Text(c, "点击上方文件查看 Diff").FontSize(12.5).TextColor(p.inkFaint)
			})
			return
		}
		// Diff 工具条：文件名 + +N/-M + 统一/分栏 + 换行 + 打开预览
		ui.Row(c.Key(fmt.Sprintf("git-diff-hdr-%d", tab.id))).Shrink(0).FillWidth().Height(32).Padding(0, 10).Gap(6).
			AlignItems(ui.Center).Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			scopeTag := "未暂存"
			if st.selectedStaged {
				scopeTag = "已暂存"
			}
			ui.Text(c, scopeTag).FontSize(11).TextColor(p.inkMuted).Padding(1, 5).Radius(p.rXS).
				Background(p.cardHover).Shrink(0)
			ui.Text(c, st.selectedPath).FontSize(12).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			diffStat(c, p, st.diffAdded, st.diffDeleted, 11.5, 6, false, false)
			layoutLbl := "分栏"
			if a.prefs.DiffSplit {
				layoutLbl = "统一"
			}
			a.panelHeaderIconButton(c, fmt.Sprintf("git-diff-layout-%d", tab.id), "切换"+layoutLbl+"视图", "切换"+layoutLbl+"视图", iconColumns, p, func() {
				a.prefs.DiffSplit = !a.prefs.DiffSplit
				a.savePreferences()
			})
			a.panelHeaderIconButton(c, fmt.Sprintf("git-diff-wrap-%d", tab.id), "切换 Diff 换行", "自动换行", iconWrapText, p, func() {
				a.prefs.DiffWrap = !a.prefs.DiffWrap
				a.savePreferences()
			})
			if st.status.Root != "" {
				full := filepath.Join(st.status.Root, filepath.FromSlash(st.selectedPath))
				a.panelHeaderIconButton(c, fmt.Sprintf("git-diff-open-%d", tab.id), "预览该文件", "在文件预览中打开", iconFileCode, p, func() {
					a.openFilePreview(c, full)
				})
			}
		})

		switch {
		case st.diffLoading:
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
				ui.Text(c, "正在加载 Diff…").FontSize(12.5).TextColor(p.inkFaint)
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
			st.diffState.Wrap = a.prefs.DiffWrap
			st.diffState.Theme = a.plumeEditorTheme(p, p.shell)
			st.diffState.Font = ui.Font{Size: a.prefs.codeFontSizeValue()}
			editor.DiffView(c.Key(fmt.Sprintf("git-diff-view-%d-%d", tab.id, st.diffGen)), st.diffState).
				Grow(1).MinHeight(0).FillWidth().Bind(&tab.handle)
		}
	})
}

func (a *app) gitSmallPillButton(c *ui.Context, key, label string, p palette, disabled bool, onClick func()) {
	actionButton(c, p, actionButtonSpec{
		key:      key,
		label:    label,
		tone:     actionToneCard,
		size:     actionSizeXS,
		disabled: disabled,
		onClick:  onClick,
	})
}

func gitStatusBadge(ch gitutil.FileChange, staged bool, p palette) (string, ui.Color) {
	code := ch.WorkTree
	if staged {
		code = ch.Index
	} else if ch.Untracked {
		return "?", p.ok
	}
	switch code {
	case 'A':
		return "A", p.ok
	case 'D':
		return "D", p.danger
	case 'R':
		return "R", p.accent
	case 'M':
		return "M", p.warning
	default:
		return "M", p.inkMuted
	}
}
