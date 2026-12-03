// panel_git.go 定义 Git 面板三视图状态结构，管理面板打开、仓库切换与状态刷新生命周期。
package app

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/gitutil"
)

type gitPanelView uint8

const (
	gitViewChanges gitPanelView = iota
	gitViewHistory
	gitViewBranches
)

type gitDiffEntry struct {
	loading   bool
	errText   string
	binary    bool
	sizeBytes int64
	isDir     bool
	oldEmpty  bool
	newEmpty  bool
	diffState *editor.DiffState
	fit       bool
	gen       int
}

type gitPanelState struct {
	cwd        string
	view       gitPanelView
	loading    bool
	busy       bool
	errText    string
	brokenRepo bool
	status     gitutil.Status
	gen        int

	worktrees      []gitutil.WorktreeRef
	subRepos       []string
	repoMenuOpen   bool
	repoMenuAnchor ui.Handle

	syncKind   string // "", "pull", "push", "fetch"
	syncCancel context.CancelFunc

	// 改动视图手风琴展开集、目录树折叠集与单文件 Diff 缓存。
	openStaged    map[string]bool
	openUnstaged  map[string]bool
	collapsedDirs map[string]bool
	diffCache     map[string]*gitDiffEntry
	changesScroll ui.ScrollState

	// 改动视图派生缓存（仅在 status 实际写入时递增 statusRev，避免异步刷新期间用新 gen 锁死旧缓存）。
	statusRev             int
	cachedChangesRev      int
	cachedChangesCount    int
	cachedStagedItems     []gitutil.DiffItem
	cachedStagedAdded     int
	cachedStagedRemoved   int
	cachedUnstagedItems   []gitutil.DiffItem
	cachedUnstagedAdded   int
	cachedUnstagedRemoved int
	cachedStagedTree      *gitutil.TreeNode
	cachedUnstagedTree    *gitutil.TreeNode

	// 提交与推送弹窗状态（对齐 Electron CommitPushDialog）。
	commitDialogOpen      bool
	commitMsg             string
	commitInput           ui.Handle
	commitIncludeUnstaged bool
	commitTargetNew       bool
	commitNewBranch       string
	commitNewBranchInput  ui.Handle
	commitBranchMenuOpen  bool
	commitBranchAnchor    ui.Handle
	commitAction          string // "", "commit", "commitAndPush", "push"

	// 危险操作确认弹窗状态。
	discardConfirm      *gitutil.FileChange
	deleteBranchConfirm string

	// 历史视图状态。
	historyLoaded      bool
	historyLoading     bool
	historyGen         int
	commits            []gitutil.CommitEntry
	commitsRev         int
	cachedGraphRev     int
	cachedGraphCount   int
	cachedGraphHeadSHA string
	cachedGraphRows    []gitutil.GraphRow
	cachedGraphWidths  []float32
	historyScroll      ui.ScrollState
	expandedCommit     string
	commitFilesLoading bool
	commitFilesGen     int
	commitFiles        []gitutil.RefFileChange
	commitOpenFiles    map[string]bool

	// 分支视图状态。
	branchesLoaded   bool
	branchesLoading  bool
	branchesGen      int
	branches         gitutil.BranchList
	branchesScroll   ui.ScrollState
	creatingBranch   bool
	newBranchName    string
	newBranchInput   ui.Handle
	compareBase      string
	compareHead      string
	compareLoading   bool
	compareGen       int
	compareFiles     []gitutil.RefFileChange
	compareOpenFiles map[string]bool
}

func (st *gitPanelState) ensureMaps() {
	if st.openStaged == nil {
		st.openStaged = map[string]bool{}
	}
	if st.openUnstaged == nil {
		st.openUnstaged = map[string]bool{}
	}
	if st.collapsedDirs == nil {
		st.collapsedDirs = map[string]bool{}
	}
	if st.diffCache == nil {
		st.diffCache = map[string]*gitDiffEntry{}
	}
	if st.commitOpenFiles == nil {
		st.commitOpenFiles = map[string]bool{}
	}
	if st.compareOpenFiles == nil {
		st.compareOpenFiles = map[string]bool{}
	}
}

func gitChangeDiffKey(path string, staged bool) string {
	if staged {
		return "s:" + path
	}
	return "u:" + path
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
		if cwd != "" && existing.git.cwd != cwd {
			a.switchGitPanelCWD(existing.git, cwd)
		} else {
			if cwd != "" {
				existing.git.cwd = cwd
			}
			a.refreshGitPanel(existing.git)
		}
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

func (a *app) switchGitPanelCWD(st *gitPanelState, cwd string) {
	if st == nil {
		return
	}
	a.cancelGitRemoteSync(st)
	st.cwd = cwd
	st.repoMenuOpen = false
	st.openStaged = map[string]bool{}
	st.openUnstaged = map[string]bool{}
	st.collapsedDirs = map[string]bool{}
	st.diffCache = map[string]*gitDiffEntry{}
	st.historyLoaded = false
	st.commits = nil
	st.expandedCommit = ""
	st.commitFiles = nil
	st.commitOpenFiles = map[string]bool{}
	st.branchesLoaded = false
	st.branches = gitutil.BranchList{}
	st.compareBase = ""
	st.compareHead = ""
	st.compareFiles = nil
	st.compareOpenFiles = map[string]bool{}
	st.discardConfirm = nil
	st.deleteBranchConfirm = ""
	a.refreshGitPanel(st)
}

func (a *app) refreshGitPanel(st *gitPanelState) {
	if st == nil {
		return
	}
	st.ensureMaps()
	cwd := strings.TrimSpace(st.cwd)
	if cwd == "" {
		st.loading = false
		st.brokenRepo = false
		st.errText = ""
		st.status = gitutil.Status{}
		st.statusRev++
		st.worktrees = nil
		st.subRepos = nil
		return
	}
	st.loading = true
	st.errText = ""
	st.brokenRepo = false
	st.gen++
	gen := st.gen
	update := a.update
	go func() {
		res, err := gitutil.Inspect(context.Background(), cwd)
		var worktrees []gitutil.WorktreeRef
		var subRepos []string
		if err == nil && res.IsRepo && res.Root != "" {
			worktrees, _ = gitutil.ListWorktrees(context.Background(), res.Root)
		} else if err == nil && !res.IsRepo {
			subRepos = gitutil.DiscoverSubRepos(cwd)
		}
		update(func() {
			if st.gen != gen {
				return
			}
			st.loading = false
			if err != nil {
				st.errText = err.Error()
				st.brokenRepo = !res.IsRepo
				if res.IsRepo {
					st.status = res
					st.statusRev++
				}
				a.notifyPopoutWindows()
				return
			}
			st.status = res
			st.statusRev++
			st.worktrees = worktrees
			st.subRepos = subRepos
			if a.gitStatusPath == cwd {
				cp := res
				a.gitStatus = &cp
			}
			a.reconcileGitOpenDiffs(st)
			if st.view == gitViewHistory {
				a.loadGitHistory(st, true)
			} else if st.view == gitViewBranches {
				a.loadGitBranches(st, true)
			}
			a.notifyPopoutWindows()
		})
	}()
}

// reconcileGitOpenDiffs 清理已消失文件的展开态，并对仍展开的改动文件重新拉取最新 Diff。
func (a *app) reconcileGitOpenDiffs(st *gitPanelState) {
	st.ensureMaps()
	if !st.status.IsRepo || len(st.status.Changes) == 0 {
		st.openStaged = map[string]bool{}
		st.openUnstaged = map[string]bool{}
		return
	}
	stagedSet := map[string]gitutil.FileChange{}
	unstagedSet := map[string]gitutil.FileChange{}
	for _, ch := range st.status.Changes {
		if ch.Staged {
			stagedSet[ch.Path] = ch
		}
		if ch.Unstaged {
			unstagedSet[ch.Path] = ch
		}
	}
	for path := range st.openStaged {
		if ch, ok := stagedSet[path]; ok {
			a.loadGitChangeDiff(st, ch, true)
		} else {
			delete(st.openStaged, path)
			delete(st.diffCache, gitChangeDiffKey(path, true))
		}
	}
	for path := range st.openUnstaged {
		if ch, ok := unstagedSet[path]; ok {
			a.loadGitChangeDiff(st, ch, false)
		} else {
			delete(st.openUnstaged, path)
			delete(st.diffCache, gitChangeDiffKey(path, false))
		}
	}
}

func panelTabHasGitDialog(tab *panelTab) bool {
	if tab == nil || tab.git == nil {
		return false
	}
	st := tab.git
	return st.commitDialogOpen || st.discardConfirm != nil || st.deleteBranchConfirm != ""
}

// hasMainGitDialog 仅检查主窗口面板及环境卡片独立提交弹窗，避免独立面板窗中的 Git 弹窗误锁主窗口。
func (a *app) hasMainGitDialog() bool {
	if a.envCommitState != nil && a.envCommitState.commitDialogOpen {
		return true
	}
	for _, tab := range a.panelTabs {
		if panelTabHasGitDialog(tab) {
			return true
		}
	}
	return false
}

func (a *app) hasGitDialog() bool {
	if a.hasMainGitDialog() {
		return true
	}
	for _, pw := range a.panelWindows {
		if pw != nil && panelTabHasGitDialog(pw.tab) {
			return true
		}
	}
	return false
}

// gitSmallPillButton 保留给审批条等已有调用方复用的紧凑卡片按钮。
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
