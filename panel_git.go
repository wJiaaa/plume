// panel_git.go 管理 Git 面板状态、仓库刷新、Diff 加载、暂存提交操作与徽章辅助。
package main

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/gitutil"
	"plume/internal/locales"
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
	subRepos       []string
	listState      ui.ListState
	listScroll     ui.ScrollState
}

func (a *app) openGitPanel(c *ui.Context) {
	a.openGitPanelFor(c, a.currentSessionCWD())
}

func (a *app) openGitPanelFor(c *ui.Context, cwd string) {
	a.closePanelAddMenu()
	a.panelOpen = true
	if existing := a.findPanelTabByKind(panelGit); existing != nil {
		a.dropActiveStartTab()
		a.activePanelTabID = existing.id
		if existing.git == nil {
			existing.git = &gitPanelState{}
		}
		if cwd != "" {
			existing.git.cwd = cwd
		}
		a.refreshGitPanel(existing.git)
		a.syncCurrentSessionPanelPersistence()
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
	a.insertPanelTab(tab)
	a.refreshGitPanel(st)
	a.syncCurrentSessionPanelPersistence()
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
		var subRepos []string
		if err == nil && !res.IsRepo {
			subRepos = gitutil.DiscoverSubRepos(cwd)
		}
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
			st.subRepos = subRepos
			// 同步底部工作区条里的分支签。
			if a.gitStatusPath == cwd {
				cp := res
				a.gitStatus = &cp
			}
			a.reconcileGitSelection(st)
			a.notifyPopoutWindows()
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
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) runGitMutation(st *gitPanelState, opName string, fn func(ctx context.Context, root string) error, afterOK func()) {
	if st == nil || st.busy || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	st.busy = true
	root := st.status.Root
	update := a.update
	go func() {
		err := fn(context.Background(), root)
		update(func() {
			st.busy = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, err.Error()), Type: "error"})
				return
			}
			if afterOK != nil {
				afterOK()
			}
			// refreshGitPanel 成功后会自动同步底部工作区条 a.gitStatus，无需重复调用 refreshGitStatusFor。
			a.refreshGitPanel(st)
			a.notifyPopoutWindows()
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
	a.runGitMutation(st, locales.GitCommit(), func(ctx context.Context, root string) error {
		return gitutil.Commit(ctx, root, msg)
	}, func() {
		st.commitMsg = ""
		a.pushToast(ui.Toast{Title: locales.GitCommitSuccessToast(), Type: "success"})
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
		return "U", p.ok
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
