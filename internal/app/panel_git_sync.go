// panel_git_sync.go 实现 Git 同步计划计算、数字与相对时间格式化以及按语言着色的文件图标映射。
package app

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
)

type gitSyncButton struct {
	disabled bool
	tip      string
	emphasis bool
	count    int
	hasCount bool
}

type gitSyncPlan struct {
	branch         string
	detail         string
	pull           gitSyncButton
	push           gitSyncButton
	emptyBody      string
	neverPublished bool
	canPush        bool
}

// computeGitSyncPlan 按 Electron sync-plan.ts 规则计算同步行分支/上游说明、拉取与推送按钮状态及空态副标题。
func computeGitSyncPlan(st gitutil.Status, m locales.Messages) gitSyncPlan {
	branch := st.Branch
	if branch == "" {
		branch = "—"
	}
	blocked := func(reason string) (gitSyncButton, gitSyncButton) {
		b := gitSyncButton{disabled: true, tip: reason}
		return b, b
	}
	if !st.IsRepo {
		pull, push := blocked(m.GitNoRepoTitle())
		return gitSyncPlan{branch: branch, pull: pull, push: push, emptyBody: m.GitSyncClean()}
	}

	switch st.RemoteState {
	case gitutil.RemoteInProgress:
		what := gitOperationLabel(st.Operation, m)
		pull, push := blocked(m.GitSyncFinishFirst())
		return gitSyncPlan{
			branch:    branch,
			detail:    m.GitSyncInProgress(what),
			pull:      pull,
			push:      push,
			emptyBody: m.GitSyncFinishFirstOf(what),
		}
	case gitutil.RemoteDetached:
		pull, push := blocked(m.GitSyncNotOnBranch())
		return gitSyncPlan{
			branch:    m.GitSyncDetached(),
			detail:    st.Head,
			pull:      pull,
			push:      push,
			emptyBody: m.GitSyncNotOnBranch(),
		}
	case gitutil.RemoteNoCommits:
		pull, push := blocked(m.GitSyncNoCommits())
		return gitSyncPlan{
			branch:    branch,
			pull:      pull,
			push:      push,
			emptyBody: m.GitSyncNoCommitsDot(),
		}
	case gitutil.RemoteNone, "":
		pull, push := blocked(m.GitSyncNoRemoteDetail())
		return gitSyncPlan{
			branch:    branch,
			detail:    m.GitSyncNoRemote(),
			pull:      pull,
			push:      push,
			emptyBody: m.GitSyncClean(),
		}
	case gitutil.RemoteNoUpstream:
		noUp := gitSyncButton{disabled: true, tip: m.GitSyncNoUpstream()}
		if st.Remote == "" {
			return gitSyncPlan{
				branch:    branch,
				detail:    m.GitSyncUntracked(),
				pull:      noUp,
				push:      gitSyncButton{disabled: true, tip: m.GitSyncManyRemotes()},
				emptyBody: m.GitSyncManyRemotes(),
			}
		}
		if st.Unpushed == nil {
			return gitSyncPlan{
				branch:         branch,
				detail:         m.GitSyncUntracked(),
				pull:           noUp,
				push:           gitSyncButton{tip: m.GitSyncPublishTo(st.Remote), emphasis: true},
				emptyBody:      m.GitSyncNotPublished(st.Remote),
				neverPublished: true,
				canPush:        true,
			}
		}
		cnt := *st.Unpushed
		return gitSyncPlan{
			branch:    branch,
			detail:    m.GitSyncUntracked(),
			pull:      noUp,
			push:      gitSyncButton{tip: m.GitSyncPushTo(st.Remote, branch), emphasis: true, count: cnt, hasCount: cnt > 0},
			emptyBody: m.GitSyncUnpushed(cnt, st.Remote+"/"+branch),
			canPush:   true,
		}
	default: // gitutil.RemoteTracking
		ahead := st.Ahead
		if st.Unpushed != nil {
			ahead = *st.Unpushed
		}
		behind := st.Behind
		pull := gitSyncButton{
			tip:      m.GitSyncUpToDate(st.Upstream),
			emphasis: behind > 0,
			count:    behind,
			hasCount: behind > 0,
		}
		if behind > 0 {
			pull.tip = m.GitSyncPullFf(behind)
		}
		push := gitSyncButton{
			tip:      m.GitSyncUpToDate(st.Upstream),
			emphasis: ahead > 0,
			count:    ahead,
			hasCount: ahead > 0,
		}
		if ahead > 0 {
			push.tip = m.GitSyncPushToUpstream(st.Upstream)
		}
		body := m.GitSyncClean()
		switch {
		case ahead > 0 && behind > 0:
			body = m.GitSyncDiverged(ahead, behind)
		case ahead > 0:
			body = m.GitSyncUnpushed(ahead, st.Upstream)
		case behind > 0:
			body = m.GitSyncBehindBy(behind)
		}
		return gitSyncPlan{
			branch:    branch,
			detail:    st.Upstream,
			pull:      pull,
			push:      push,
			emptyBody: body,
			canPush:   true,
		}
	}
}

func gitOperationLabel(op string, m locales.Messages) string {
	switch op {
	case "rebase":
		return m.GitSyncOpRebase()
	case "cherry-pick":
		return m.GitSyncOpCherryPick()
	case "revert":
		return m.GitSyncOpRevert()
	case "bisect":
		return m.GitSyncOpBisect()
	default:
		return m.GitSyncOpMerge()
	}
}

// splitGitDisplayPath 将相对路径拆分为目录与末尾文件名（保留目录尾部斜杠）。
func splitGitDisplayPath(p string) (dir, name string) {
	p = strings.TrimPrefix(p, "./")
	if strings.HasSuffix(p, "/") {
		trimmed := strings.TrimSuffix(p, "/")
		d, b := path.Split(trimmed)
		return strings.TrimSuffix(d, "/"), b + "/"
	}
	d, b := path.Split(p)
	return strings.TrimSuffix(d, "/"), b
}

func formatGitStatCount(n int) string {
	if n >= 10000 {
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprintf("%d", n)
}

func formatGitRelativeTime(t, now time.Time, m locales.Messages) string {
	if t.IsZero() {
		return ""
	}
	diff := now.Sub(t)
	switch {
	case diff < time.Minute:
		return m.GitRelJustNow()
	case diff < time.Hour:
		return m.GitRelMinutesAgo(int(diff / time.Minute))
	case diff < 24*time.Hour:
		return m.GitRelHoursAgo(int(diff / time.Hour))
	case diff < 30*24*time.Hour:
		return m.GitRelDaysAgo(int(diff / (24 * time.Hour)))
	default:
		return t.Format("2006-01-02")
	}
}

// gitFileLookFor 按 Electron fileIcon.tsx 色表返回文件图标与按 p.darkMix 平滑插值的语义色。
func gitFileLookFor(name string, isDir bool, p palette) (*ui.SVG, ui.Color) {
	mix := func(lightHex, darkHex string) ui.Color {
		return ui.Hex(lightHex).MixOklab(ui.Hex(darkHex), p.darkMix)
	}
	if isDir {
		return iconFolder, mix("#6f8ab0", "#93aed6")
	}
	lower := strings.ToLower(strings.TrimSuffix(name, "/"))
	switch lower {
	case ".gitignore", ".gitattributes":
		return iconGitBranch, mix("#d1533a", "#e8836b")
	case "makefile":
		return iconTerminal, mix("#7d6b3f", "#bda878")
	case "dockerfile":
		return iconFileCode, mix("#1d63ed", "#6f9bf0")
	case "package.json":
		return iconFileJson, mix("#8b5a2b", "#cb9a63")
	case "readme.md":
		return iconFileText, mix("#3d7cc9", "#7fb1e8")
	case "tsconfig.json", "tsconfig.base.json":
		return iconSettings, mix("#2f74c0", "#63a6e8")
	}
	ext := strings.ToLower(filepath.Ext(lower))
	switch ext {
	case ".ts", ".tsx", ".mts", ".cts", ".cpp", ".hpp":
		return iconFileCode, mix("#2f74c0", "#63a6e8")
	case ".js", ".jsx", ".mjs", ".cjs":
		return iconFileCode, mix("#b8951a", "#e6c85a")
	case ".go":
		return iconFileCode, mix("#1c7d8e", "#5ec4d6")
	case ".rs":
		return iconFileCode, mix("#a3562a", "#dd9160")
	case ".py":
		return iconFileCode, mix("#2f6fa8", "#6fa8dc")
	case ".json", ".jsonc":
		return iconFileJson, mix("#b0761c", "#e2ab55")
	case ".yaml", ".yml", ".kt":
		return iconFileCode, mix("#7b52ab", "#b48ede")
	case ".toml":
		return iconFileCode, mix("#7d6b3f", "#bda878")
	case ".css":
		return iconPalette, mix("#2f74c0", "#63a6e8")
	case ".scss", ".sass":
		return iconPalette, mix("#c04277", "#ec84b0")
	case ".html", ".htm", ".svelte", ".swift":
		return iconFileCode, mix("#c1502a", "#ec8a63")
	case ".sh", ".bash", ".zsh":
		return iconTerminal, mix("#4a7d4a", "#8cc48c")
	case ".md", ".mdx":
		return iconFileText, mix("#3d7cc9", "#7fb1e8")
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico":
		return iconImage, mix("#2f9268", "#6fce9f")
	case ".svg":
		return iconImage, mix("#b0761c", "#e2ab55")
	default:
		return iconFileText, mix("#8a8d90", "#7e8184")
	}
}

func (a *app) syncGitPanelAndWorkspace(st *gitPanelState) {
	if st == nil {
		return
	}
	if strings.TrimSpace(st.cwd) != "" {
		a.syncAfterEnvOrPanelGitMutation(st.cwd)
		if !a.isTrackedGitPanelState(st) {
			a.refreshGitPanel(st)
		}
		return
	}
	a.refreshGitPanel(st)
	a.notifyPopoutWindows()
}

func (a *app) isTrackedGitPanelState(target *gitPanelState) bool {
	if target == a.envCommitState {
		return true
	}
	for _, tab := range a.panelTabs {
		if tab != nil && tab.git == target {
			return true
		}
	}
	for _, pw := range a.panelWindows {
		if pw != nil && pw.tab != nil && pw.tab.git == target {
			return true
		}
	}
	return false
}

// syncAfterEnvOrPanelGitMutation 在环境卡片或 Git 面板发生仓库写操作后统一刷新单一数据源与同仓库面板。
func (a *app) syncAfterEnvOrPanelGitMutation(cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	root := ""
	if st, ok := a.cachedGitStatusFor(cwd); ok && st != nil {
		root = st.Root
	}
	a.refreshGitStatusFor(cwd, true)
	a.loadBranchesFor(cwd)
	for _, tab := range a.panelTabs {
		if tab != nil && tab.kind == panelGit && tab.git != nil && sameGitScope(tab.git.cwd, tab.git.status.Root, cwd, root) {
			a.refreshGitPanel(tab.git)
		}
	}
	for _, pw := range a.panelWindows {
		if pw != nil && pw.tab != nil && pw.tab.kind == panelGit && pw.tab.git != nil &&
			sameGitScope(pw.tab.git.cwd, pw.tab.git.status.Root, cwd, root) {
			a.refreshGitPanel(pw.tab.git)
		}
	}
	if a.envCommitState != nil && a.envCommitState.commitDialogOpen &&
		sameGitScope(a.envCommitState.cwd, a.envCommitState.status.Root, cwd, root) {
		a.refreshGitPanel(a.envCommitState)
	}
	a.notifyPopoutWindows()
}
