package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/gitutil"
)

// panel_git.go 实现右侧「Git」面板：
// 分支状态、暂存/未暂存改动清单、提交栏，以及基于 MyGo editor.DiffView 的原生分栏/统一代码 Diff。

type gitPanelState struct {
	cwd            string
	loading        bool
	busy           bool
	errText        string
	status         gitutil.Status
	gen            int
	commitMsg      string
	commitInput    ui.Handle
	selectedPath   string
	selectedStaged bool

	diffLoading bool
	diffErr     string
	diffGen     int
	diffState   *editor.DiffState
	diffAdded   int
	diffDeleted int

	discardConfirm *gitutil.FileChange
	listScroll     ui.ScrollState
}

func (a *app) openGitPanel(c *ui.Context) {
	a.openGitPanelFor(c, a.currentSessionCWD())
}

func (a *app) openGitPanelFor(c *ui.Context, cwd string) {
	a.panelOpen = true
	if existing := a.findPanelTabByKind(panelGit); existing != nil {
		a.activePanelTabID = existing.id
		if existing.git == nil {
			existing.git = &gitPanelState{}
		}
		if cwd != "" {
			existing.git.cwd = cwd
		}
		a.refreshGitPanel(existing.git)
		if c != nil {
			c.Invalidate()
		}
		return
	}
	a.nextPanelTabID++
	st := &gitPanelState{cwd: cwd}
	tab := &panelTab{
		id:   a.nextPanelTabID,
		kind: panelGit,
		git:  st,
	}
	a.panelTabs = append(a.panelTabs, tab)
	a.activePanelTabID = tab.id
	a.refreshGitPanel(st)
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) refreshGitPanel(st *gitPanelState) {
	if st == nil {
		return
	}
	cwd := strings.TrimSpace(st.cwd)
	if cwd == "" {
		st.loading = false
		st.status = gitutil.Status{}
		st.diffState = nil
		st.selectedPath = ""
		return
	}
	st.loading = true
	st.errText = ""
	st.gen++
	gen := st.gen
	update := a.update
	go func() {
		res, err := gitutil.Inspect(context.Background(), cwd)
		update(func() {
			if st.gen != gen {
				return
			}
			st.loading = false
			if err != nil {
				st.errText = err.Error()
				return
			}
			st.status = res
			// 同步底部工作区条里的分支签。
			if a.gitStatusPath == cwd {
				cp := res
				a.gitStatus = &cp
			}
			a.reconcileGitSelection(st)
		})
	}()
}

// reconcileGitSelection 保持当前选中的改动文件并刷新 Diff；如果文件已提交或消失则切到第一项改动。
func (a *app) reconcileGitSelection(st *gitPanelState) {
	if !st.status.IsRepo || len(st.status.Changes) == 0 {
		st.selectedPath = ""
		st.diffState = nil
		st.diffErr = ""
		st.diffAdded = 0
		st.diffDeleted = 0
		return
	}
	if st.selectedPath != "" {
		for _, ch := range st.status.Changes {
			if ch.Path == st.selectedPath {
				if (st.selectedStaged && ch.Staged) || (!st.selectedStaged && ch.Unstaged) {
					a.loadGitFileDiff(st, ch, st.selectedStaged)
					return
				}
				if ch.Unstaged {
					st.selectedStaged = false
					a.loadGitFileDiff(st, ch, false)
					return
				}
				if ch.Staged {
					st.selectedStaged = true
					a.loadGitFileDiff(st, ch, true)
					return
				}
			}
		}
	}
	// 默认选中第一条未暂存改动（无未暂存则选第一条已暂存）。
	for _, ch := range st.status.Changes {
		if ch.Unstaged {
			st.selectedPath = ch.Path
			st.selectedStaged = false
			a.loadGitFileDiff(st, ch, false)
			return
		}
	}
	first := st.status.Changes[0]
	st.selectedPath = first.Path
	st.selectedStaged = first.Staged
	a.loadGitFileDiff(st, first, first.Staged)
}

func (a *app) loadGitFileDiff(st *gitPanelState, change gitutil.FileChange, staged bool) {
	if st == nil || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	st.selectedPath = change.Path
	st.selectedStaged = staged
	st.diffLoading = true
	st.diffErr = ""
	st.diffGen++
	gen := st.diffGen
	root := st.status.Root
	update := a.update

	go func() {
		oldText, newText, err := gitutil.FileDiffTexts(context.Background(), root, change, staged)
		var ds *editor.DiffState
		var added, deleted int
		if err == nil {
			oldBuf := editor.NewBuffer(oldText)
			newBuf := editor.NewBuffer(newText)
			if lang := editor.LanguageFor(filepath.Base(change.Path)); lang != nil {
				oldBuf.SetLanguage(lang)
				newBuf.SetLanguage(lang)
			}
			ds = &editor.DiffState{
				Old:          oldBuf,
				New:          newBuf,
				Indicators:   editor.DiffClassic,
				ContextLines: 3,
			}
			added, deleted = ds.Stats()
		}
		update(func() {
			if st.diffGen != gen {
				return
			}
			st.diffLoading = false
			if err != nil {
				st.diffErr = err.Error()
				st.diffState = nil
				return
			}
			st.diffState = ds
			st.diffAdded = added
			st.diffDeleted = deleted
		})
	}()
}

func (a *app) runGitMutation(st *gitPanelState, opName string, fn func(ctx context.Context, root string) error, afterOK func()) {
	if st == nil || st.busy || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	st.busy = true
	root := st.status.Root
	cwd := st.cwd
	update := a.update
	go func() {
		err := fn(context.Background(), root)
		update(func() {
			st.busy = false
			if err != nil {
				a.pushToast(ui.Toast{Title: opName + "失败：" + err.Error(), Type: "error"})
				return
			}
			if afterOK != nil {
				afterOK()
			}
			a.refreshGitPanel(st)
			a.refreshGitStatusFor(cwd, true)
			a.syncOpenPanelsWorkspace(true)
		})
	}()
}

func (a *app) submitGitCommit(st *gitPanelState) {
	if st == nil {
		return
	}
	msg := strings.TrimSpace(st.commitMsg)
	if msg == "" {
		return
	}
	a.runGitMutation(st, "提交", func(ctx context.Context, root string) error {
		return gitutil.Commit(ctx, root, msg)
	}, func() {
		st.commitMsg = ""
		a.pushToast(ui.Toast{Title: "提交成功", Type: "success"})
	})
}

func (a *app) buildGitPane(c *ui.Context, tab *panelTab, p palette) {
	st := tab.git
	if st == nil {
		return
	}
	if strings.TrimSpace(st.cwd) == "" {
		ui.Column(c.Key(fmt.Sprintf("git-nocwd-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Center().Gap(10).Padding(0, 24).Children(func() {
			ui.Icon(c, iconGitBranch).Size(28, 28).TextColor(p.inkFaint)
			ui.Text(c, "当前没有关联项目目录").FontSize(14).FontWeight(500).TextColor(p.ink)
			ui.Text(c, "选择一个 Git 项目后，可在这里查看分支、分栏 Diff 并暂存提交。").FontSize(12.5).TextColor(p.inkMuted).TextAlign(ui.Center)
			a.panelActionButton(c, "git-add-proj", "添加项目…", p, a.addProjectFromDialog)
		})
		return
	}
	if !st.loading && !st.status.IsRepo && st.errText == "" {
		ui.Column(c.Key(fmt.Sprintf("git-notrepo-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Center().Gap(8).Padding(0, 24).Children(func() {
			ui.Icon(c, iconGitBranch).Size(28, 28).TextColor(p.inkFaint)
			ui.Text(c, "当前目录不是 Git 仓库").FontSize(14).FontWeight(500).TextColor(p.ink)
			ui.Text(c, shortenHomePath(st.cwd)).FontSize(12).TextColor(p.inkFaint)
			a.panelActionButton(c, fmt.Sprintf("git-recheck-%d", tab.id), "重新检测", p, func() { a.refreshGitPanel(st) })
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
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("git-commit-btn-%d", tab.id))).Height(30).Padding(0, 12).Radius(p.rBtn).
				Center().Label("提交").Disabled(!canCommit).Transition(motion.HoverColors())
			bg, fg := p.ink, p.shell
			if !canCommit {
				bg = p.card
				fg = p.inkFaint
			} else if btn.Hovered() {
				bg = p.ink.Alpha(0.84)
			}
			if canCommit {
				btn.Cursor(ui.CursorPointer)
			}
			btn.Background(bg).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
					ui.Icon(c, iconGitCommit).Size(13, 13).TextColor(fg)
					ui.Text(c, "提交").FontSize(12.5).FontWeight(500).TextColor(fg).SingleLine()
				})
			})
			btn.OnClick(func() { a.submitGitCommit(st) })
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
				okBtn := ui.ButtonBase(c.Key(fmt.Sprintf("git-dc-ok-%d", tab.id))).Height(22).Padding(0, 8).Radius(p.rSM).
					Center().Cursor(ui.CursorPointer).Background(p.danger).Label("确认放弃")
				okBtn.Children(func() {
					ui.Text(c, "确认放弃").FontSize(11.5).FontWeight(500).TextColor(ui.Hex("#ffffff")).SingleLine()
				})
				okBtn.OnClick(func() {
					st.discardConfirm = nil
					a.runGitMutation(st, "放弃改动", func(ctx context.Context, root string) error {
						return gitutil.Discard(ctx, root, dc)
					}, nil)
				})
			})
		}

		// 改动文件列表
		if len(st.status.Changes) == 0 && !st.loading {
			ui.Column(c.Key(fmt.Sprintf("git-clean-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Center().Gap(8).Padding(0, 24).Children(func() {
				ui.Icon(c, iconCheckCircle).Size(24, 24).TextColor(p.ok)
				ui.Text(c, "工作区干净，没有未提交的改动。").FontSize(13).TextColor(p.inkMuted)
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
	shell.Background(bg).Transition(motion.HoverColors())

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
			if st.diffAdded > 0 {
				ui.Text(c, fmt.Sprintf("+%d", st.diffAdded)).FontSize(11.5).FontWeight(500).TextColor(p.ok).FontFeatures("tnum").Shrink(0)
			}
			if st.diffDeleted > 0 {
				ui.Text(c, fmt.Sprintf("-%d", st.diffDeleted)).FontSize(11.5).FontWeight(500).TextColor(p.danger).FontFeatures("tnum").Shrink(0)
			}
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
	btn := ui.ButtonBase(c.Key(key)).Height(22).Padding(0, 8).Radius(p.rSM).Center().
		Border(1, p.lineSoft).Label(label).Disabled(disabled).Transition(motion.HoverColors())
	bg := p.card
	fg := p.inkMuted
	if disabled {
		fg = p.inkFaint
	} else {
		btn.Cursor(ui.CursorPointer)
		if btn.Hovered() {
			bg = p.cardHover
			fg = p.ink
		}
	}
	btn.Background(bg).Children(func() {
		ui.Text(c, label).FontSize(11.5).TextColor(fg).SingleLine()
	})
	btn.OnClick(onClick)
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
