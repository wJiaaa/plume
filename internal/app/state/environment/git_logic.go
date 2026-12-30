// git_logic.go 实现环境卡片 Git 快捷动作、下拉菜单项、禁用原因、操作二次确认与新建分支名规范化的纯函数状态机。
package environment

import (
	"strings"
	"unicode"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
)

// GitActionIconKind 标识环境卡片 Git 主按钮与菜单项所使用的语义图标类别。
type GitActionIconKind string

const (
	// GitIconCommit 表示本地提交动作图标。
	GitIconCommit GitActionIconKind = "commit"
	// GitIconUpload 表示推送、提交并推送或发布分支图标。
	GitIconUpload GitActionIconKind = "upload"
	// GitIconDownload 表示从上游拉取更新图标。
	GitIconDownload GitActionIconKind = "download"
	// GitIconInfo 表示分叉提示等非直接执行状态图标。
	GitIconInfo GitActionIconKind = "info"
)

// GitQuickAction 描述环境卡片第二行左侧 Git 快捷主按钮的展示文案、图标、可用性与触发动作。
type GitQuickAction struct {
	Label    string
	Icon     GitActionIconKind
	Disabled bool
	Action   GitActionKind
	Tip      string
}

// GitMenuItem 描述环境卡片第二行右侧下拉菜单中的单项操作及禁用原因。
type GitMenuItem struct {
	ID             string
	Label          string
	Icon           GitActionIconKind
	Disabled       bool
	DisabledReason string
	Action         GitActionKind
}

// GitActionConfirmCopy 描述环境卡片 Git 操作二次确认弹窗的标题、说明、确认按钮文案与默认分支警示标记。
type GitActionConfirmCopy struct {
	Title                  string
	Detail                 string
	ConfirmLabel           string
	IsDefaultBranchWarning bool
}

// SanitizeNewBranchName 规范化用户输入的新分支名并按 Git 引用规则校验合法性，不合法时返回空串。
func SanitizeNewBranchName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	prevSpace := false
	prevDot := false
	for _, r := range trimmed {
		switch {
		case unicode.IsSpace(r):
			if !prevSpace {
				b.WriteByte('-')
				prevSpace = true
			}
			prevDot = false
		case r == '.':
			if !prevDot {
				b.WriteByte('.')
				prevDot = true
			}
			prevSpace = false
		default:
			b.WriteRune(r)
			prevSpace = false
			prevDot = false
		}
	}
	cleaned := strings.Trim(b.String(), "-./")
	if !gitutil.IsValidBranchName(cleaned) {
		return ""
	}
	return cleaned
}

// HasWorkingChanges 报告仓库工作区或暂存区是否存在尚未提交的文件改动。
func HasWorkingChanges(st gitutil.Status) bool {
	return len(st.Changes) > 0
}

// ResolveGitQuickAction 按仓库分支、改动与远端同步状态计算环境卡片左侧快捷主按钮动作。
func ResolveGitQuickAction(st gitutil.Status, m locales.Messages) GitQuickAction {
	if !st.IsRepo {
		return disabledCommitAction(m, m.GitNoRepoTitle())
	}
	if st.RemoteState == gitutil.RemoteInProgress {
		return disabledCommitAction(m, m.GitSyncFinishFirst())
	}

	hasChanges := HasWorkingChanges(st)
	if !hasCheckedOutBranch(st) {
		if hasChanges {
			commit := m.GitCommit()
			return GitQuickAction{Label: commit, Icon: GitIconCommit, Action: GitActionCommit, Tip: commit}
		}
		return disabledCommitAction(m, m.EnvGitDetachedNotice())
	}

	isBehind := st.Behind > 0
	isAhead := effectiveAhead(st) > 0
	hasRemote := canPushWithRemote(st)
	neverPublished := st.RemoteState == gitutil.RemoteNoUpstream && st.Remote != "" && st.Unpushed == nil

	if hasChanges {
		if isBehind || !hasRemote {
			commit := m.GitCommit()
			return GitQuickAction{Label: commit, Icon: GitIconCommit, Action: GitActionCommit, Tip: commit}
		}
		commitPush := m.EnvGitCommitAndPush()
		return GitQuickAction{Label: commitPush, Icon: GitIconUpload, Action: GitActionCommitPush, Tip: commitPush}
	}

	switch st.RemoteState {
	case gitutil.RemoteNoCommits:
		return disabledCommitAction(m, m.GitSyncNoCommits())
	case gitutil.RemoteNone, "":
		return disabledCommitAction(m, m.EnvGitCleanReason())
	case gitutil.RemoteNoUpstream:
		return resolveNoUpstreamQuickAction(st, neverPublished, isAhead, m)
	default: // gitutil.RemoteTracking
		return resolveTrackingQuickAction(st, isAhead, isBehind, m)
	}
}

// BuildGitMenuItems 构造环境卡片右侧 Git 操作下拉菜单项，保留禁用项并给出明确禁用原因。
func BuildGitMenuItems(st gitutil.Status, busy bool, m locales.Messages) []GitMenuItem {
	if !st.IsRepo {
		return nil
	}
	hasChanges := HasWorkingChanges(st)
	hasBranch := hasCheckedOutBranch(st)
	inProgress := st.RemoteState == gitutil.RemoteInProgress
	isBehind := st.Behind > 0
	isAhead := effectiveAhead(st) > 0
	hasRemote := canPushWithRemote(st)
	neverPublished := st.RemoteState == gitutil.RemoteNoUpstream && st.Remote != "" && st.Unpushed == nil

	items := make([]GitMenuItem, 0, 3)

	canCommit := !busy && !inProgress && hasChanges
	commitReason := ""
	if !canCommit {
		switch {
		case busy:
			commitReason = m.EnvGitActionInProgress()
		case inProgress:
			commitReason = m.GitSyncFinishFirst()
		default:
			commitReason = m.EnvGitCleanReason()
		}
	}
	items = append(items, GitMenuItem{
		ID:             "commit",
		Label:          m.GitCommit(),
		Icon:           GitIconCommit,
		Disabled:       !canCommit,
		DisabledReason: commitReason,
		Action:         GitActionCommit,
	})

	if st.RemoteState != gitutil.RemoteNone && st.RemoteState != "" && st.RemoteState != gitutil.RemoteNoCommits {
		canPush := !busy && !inProgress && hasBranch && !isBehind && hasRemote && (isAhead || neverPublished)
		pushReason := ""
		if !canPush {
			switch {
			case busy:
				pushReason = m.EnvGitActionInProgress()
			case inProgress:
				pushReason = m.GitSyncFinishFirst()
			case !hasBranch:
				pushReason = m.EnvGitDetachedNotice()
			case isBehind:
				pushReason = m.EnvGitBehindNotice()
			case !hasRemote:
				pushReason = m.GitSyncManyRemotes()
			default:
				pushReason = m.EnvGitNoLocalCommits()
			}
		}
		label := m.GitPush()
		action := GitActionPush
		if neverPublished {
			label = m.GitPublishBranch()
			action = GitActionPublish
		}
		items = append(items, GitMenuItem{
			ID:             "push",
			Label:          label,
			Icon:           GitIconUpload,
			Disabled:       !canPush,
			DisabledReason: pushReason,
			Action:         action,
		})
	}

	if st.RemoteState == gitutil.RemoteTracking {
		canPull := !busy && !inProgress
		pullReason := ""
		if !canPull {
			if busy {
				pullReason = m.EnvGitActionInProgress()
			} else {
				pullReason = m.GitSyncFinishFirst()
			}
		}
		items = append(items, GitMenuItem{
			ID:             "pull",
			Label:          m.GitPull(),
			Icon:           GitIconDownload,
			Disabled:       !canPull,
			DisabledReason: pullReason,
			Action:         GitActionPull,
		})
	}

	return items
}

// HasGitMenuContent 判断菜单中是否至少包含一项可点操作或一条状态提醒，决定下拉按钮是否允许展开。
func HasGitMenuContent(st gitutil.Status, items []GitMenuItem) bool {
	if !st.IsRepo {
		return false
	}
	hasNotice := st.RemoteState == gitutil.RemoteDetached ||
		st.RemoteState == gitutil.RemoteInProgress ||
		(!HasWorkingChanges(st) && st.Behind > 0 && effectiveAhead(st) == 0)
	if hasNotice {
		return true
	}
	for _, item := range items {
		if !item.Disabled {
			return true
		}
	}
	return false
}

// RequiresGitActionConfirm 报告经环境卡片直接触发的 Git 动作在执行前是否需要弹出二次确认。
func RequiresGitActionConfirm(action GitActionKind) bool {
	switch action {
	case GitActionCommit, GitActionCommitPush, GitActionPush, GitActionPublish, GitActionPull:
		return true
	default:
		return false
	}
}

// RequiresDefaultBranchConfirm 报告向默认分支执行远端写入动作时是否需要展示更醒目的默认分支警示文案。
// 仅向远端写入的 commit_push、push、publish 命中默认分支警示，本地 commit 与 pull 走常规操作确认文案。
func RequiresDefaultBranchConfirm(action GitActionKind, isDefaultBranch bool) bool {
	if !isDefaultBranch {
		return false
	}
	switch action {
	case GitActionCommitPush, GitActionPush, GitActionPublish:
		return true
	default:
		return false
	}
}

// ResolveGitActionConfirmCopy 按待确认动作、目标分支与默认分支标记生成二次确认弹窗文案。
func ResolveGitActionConfirmCopy(confirm PendingGitActionConfirm, m locales.Messages) GitActionConfirmCopy {
	branch := strings.TrimSpace(confirm.Branch)
	if RequiresDefaultBranchConfirm(confirm.Action, confirm.IsDefaultBranch) && branch != "" {
		detail := m.EnvGitDefaultBranchPushBody(branch)
		if confirm.Action == GitActionCommitPush {
			detail = m.EnvGitDefaultBranchCommitPushBody(branch)
		}
		return GitActionConfirmCopy{
			Title:                  m.EnvGitDefaultBranchTitle(),
			Detail:                 detail,
			ConfirmLabel:           m.EnvGitDefaultBranchConfirm(),
			IsDefaultBranchWarning: true,
		}
	}

	if confirm.Action == GitActionCommit {
		detail := m.EnvGitConfirmCommitDetachedBody()
		if branch != "" {
			detail = m.EnvGitConfirmCommitBody(branch)
		}
		return GitActionConfirmCopy{
			Title:        m.EnvGitConfirmCommitTitle(),
			Detail:       detail,
			ConfirmLabel: m.EnvGitConfirmCommitOk(),
		}
	}

	if branch == "" {
		branch = "HEAD"
	}
	switch confirm.Action {
	case GitActionCommitPush:
		return GitActionConfirmCopy{
			Title:        m.EnvGitConfirmCommitPushTitle(),
			Detail:       m.EnvGitConfirmCommitPushBody(branch),
			ConfirmLabel: m.EnvGitConfirmCommitPushOk(),
		}
	case GitActionPublish:
		return GitActionConfirmCopy{
			Title:        m.EnvGitConfirmPublishTitle(),
			Detail:       m.EnvGitConfirmPublishBody(branch),
			ConfirmLabel: m.EnvGitConfirmPublishOk(),
		}
	case GitActionPull:
		return GitActionConfirmCopy{
			Title:        m.EnvGitConfirmPullTitle(),
			Detail:       m.EnvGitConfirmPullBody(branch),
			ConfirmLabel: m.EnvGitConfirmPullOk(),
		}
	default:
		return GitActionConfirmCopy{
			Title:        m.EnvGitConfirmPushTitle(),
			Detail:       m.EnvGitConfirmPushBody(branch),
			ConfirmLabel: m.EnvGitConfirmPushOk(),
		}
	}
}

func disabledCommitAction(m locales.Messages, tip string) GitQuickAction {
	return GitQuickAction{
		Label:    m.GitCommit(),
		Icon:     GitIconCommit,
		Disabled: true,
		Tip:      tip,
	}
}

func resolveNoUpstreamQuickAction(st gitutil.Status, neverPublished, isAhead bool, m locales.Messages) GitQuickAction {
	if st.Remote == "" {
		return GitQuickAction{
			Label:    m.GitPush(),
			Icon:     GitIconUpload,
			Disabled: true,
			Tip:      m.GitSyncManyRemotes(),
		}
	}
	if neverPublished {
		return GitQuickAction{
			Label:  m.GitPublishBranch(),
			Icon:   GitIconUpload,
			Action: GitActionPublish,
			Tip:    m.GitSyncPublishTo(st.Remote),
		}
	}
	if isAhead {
		return GitQuickAction{
			Label:  m.GitPush(),
			Icon:   GitIconUpload,
			Action: GitActionPush,
			Tip:    m.GitSyncPushTo(st.Remote, st.Branch),
		}
	}
	return GitQuickAction{
		Label:    m.GitPush(),
		Icon:     GitIconUpload,
		Disabled: true,
		Tip:      m.EnvGitNoLocalCommits(),
	}
}

func resolveTrackingQuickAction(st gitutil.Status, isAhead, isBehind bool, m locales.Messages) GitQuickAction {
	if isAhead && isBehind {
		return GitQuickAction{
			Label:    m.EnvGitSyncBranch(),
			Icon:     GitIconInfo,
			Disabled: true,
			Tip:      m.EnvGitDivergedReason(),
		}
	}
	if isBehind {
		return GitQuickAction{
			Label:  m.GitPull(),
			Icon:   GitIconDownload,
			Action: GitActionPull,
			Tip:    m.GitSyncPullFf(st.Behind),
		}
	}
	if isAhead {
		return GitQuickAction{
			Label:  m.GitPush(),
			Icon:   GitIconUpload,
			Action: GitActionPush,
			Tip:    m.GitSyncPushToUpstream(st.Upstream),
		}
	}
	return disabledCommitAction(m, m.EnvGitUpToDateReason())
}

func hasCheckedOutBranch(st gitutil.Status) bool {
	return st.RemoteState != gitutil.RemoteDetached && strings.TrimSpace(st.Branch) != ""
}

func effectiveAhead(st gitutil.Status) int {
	if st.Unpushed != nil {
		return *st.Unpushed
	}
	return st.Ahead
}

func canPushWithRemote(st gitutil.Status) bool {
	switch st.RemoteState {
	case gitutil.RemoteTracking:
		return true
	case gitutil.RemoteNoUpstream:
		return st.Remote != ""
	default:
		return false
	}
}
