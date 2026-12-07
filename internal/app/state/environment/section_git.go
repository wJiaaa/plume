// section_git.go 实现环境卡片 vcs 区块的「分支」（git/branch）与「Git 操作」（git/actions）两个内建分节。
package environment

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// inlineSuccessDuration 对齐 Electron INLINE_SUCCESS_MS，行内成功反馈保持 6 秒后自动回落为常规操作行。
const inlineSuccessDuration = 6 * time.Second

// BuildGitBranchSection 构建环境卡片「分支」分区快照（PlaceVCS, Order 10）：
// 非 Git 目录或仓库损坏时隐藏内容但保留菜单元数据；会话工作树分支显示只读 GitFork 行，常规分支支持搜索、切换与新建。
func BuildGitBranchSection(p theme.Palette, m locales.Messages, st *State, host Host) SectionSnapshot {
	_ = p
	snap := SectionSnapshot{
		ID:    SectionGitBranch,
		Place: PlaceVCS,
		Order: 10,
		Label: m.EnvSectionBranch(),
	}
	cwd := strings.TrimSpace(host.CWD)
	if st == nil || cwd == "" || !host.GitIsRepo || strings.TrimSpace(host.GitRepoProblem) != "" {
		return snap
	}

	var status gitutil.Status
	if host.GitStatus != nil {
		status = *host.GitStatus
	}
	branch := strings.TrimSpace(status.Branch)
	prefix := strings.TrimSpace(host.WorktreeBranchPrefix)
	if prefix == "" {
		prefix = DefaultWorktreeBranchPrefix
	}
	if branch != "" && strings.HasPrefix(branch, prefix) {
		snap.HasContent = true
		snap.Render = func(p theme.Palette) {
			table.EnvironmentRow(p, table.EnvironmentRowSpec{
				Key:   "env-git-branch",
				Icon:  icons.GitFork,
				Title: branch,
				Tip:   m.EnvGitWorktreeTip(branch),
			})
		}
		return snap
	}

	displayLabel := formatBranchDisplayLabel(status, branch, m)
	busy := st.GitWork.Switching || host.GitSwitching
	tip := formatBranchTooltip(status, branch, displayLabel, busy, m)

	snap.HasContent = true
	snap.Render = func(p theme.Palette) {
		table.EnvironmentSplitRow(p, table.EnvironmentSplitRowSpec{
			Key:       "env-git-branch",
			Icon:      icons.GitBranch,
			Title:     displayLabel,
			Tip:       tip,
			AriaLabel: m.EnvGitBranchLabel(displayLabel),
			Busy:      busy,
			Disabled:  busy,
			OpenFunc: func() bool {
				_ = st.Version()
				return st.BranchMenu
			},
			Anchor: &st.BranchAnchor,
			OnMenuClick: func() {
				wasOpen := st.BranchMenu
				st.CloseMenus()
				if !wasOpen {
					st.BranchMenu = true
					st.SetBranchQuery("")
					st.EnsureBranchScroll().ScrollTo(0, 0)
					st.BranchFocus = true
					st.Touch()
					if host.OnLoadBranches != nil {
						host.OnLoadBranches(cwd)
					}
				}
			},
		})
	}
	return snap
}

// BuildGitActionsSection 构建环境卡片「Git 操作」分区快照（PlaceVCS, Order 20）：
// 非 Git 仓库项目目录显示一键「初始化 Git」；Git 仓库显示分体操作行（左半推荐动作，右半下拉菜单）。
func BuildGitActionsSection(p theme.Palette, m locales.Messages, st *State, host Host) SectionSnapshot {
	_ = p
	snap := SectionSnapshot{
		ID:    SectionGitActions,
		Place: PlaceVCS,
		Order: 20,
		Label: m.EnvSectionGitActions(),
	}
	cwd := strings.TrimSpace(host.CWD)
	if st == nil || cwd == "" || strings.TrimSpace(host.GitRepoProblem) != "" {
		return snap
	}

	if host.GitRepoChecked && !host.GitIsRepo {
		if !host.HasProject {
			return snap
		}
		snap.HasContent = true
		snap.Render = func(p theme.Palette) {
			ui.DynamicOn(func() bool {
				_ = st.Version()
				return st.GitWork.Initializing
			}, func(initializing bool) {
				title := m.EnvGitInit()
				var onClick func()
				if initializing {
					title = m.EnvGitInitializing()
				} else if host.OnInitGit != nil {
					onClick = func() { host.OnInitGit(cwd) }
				}
				table.EnvironmentRow(p, table.EnvironmentRowSpec{
					Key:     "env-git-init",
					Icon:    icons.GitBranchPlus,
					Title:   title,
					Tip:     title,
					OnClick: onClick,
				})
			})
		}
		return snap
	}

	if !host.GitIsRepo || host.GitStatus == nil {
		return snap
	}

	status := *host.GitStatus
	snap.HasContent = true
	snap.Render = func(p theme.Palette) {
		type workKey struct {
			busy     bool
			progress string
			success  string
		}
		ui.DynamicOn(func() workKey {
			_ = st.Version()
			return workKey{
				busy:     st.GitWork.Busy(),
				progress: st.GitWork.ProgressLabel,
				success:  st.GitWork.InlineSuccess,
			}
		}, func(wk workKey) {
			scheduleInlineSuccessExpiry(st)
			busy := wk.busy
			quick := ResolveGitQuickAction(status, m)
			menuItems := BuildGitMenuItems(status, busy, m)
			hasMenu := HasGitMenuContent(status, menuItems)

			working := wk.progress != ""
			feedback := !working && wk.success != ""

			icon := gitActionSVG(quick.Icon)
			title := quick.Label
			tip := quick.Tip
			if working {
				title = wk.progress
				tip = ""
			} else if feedback {
				icon = icons.Check
				title = wk.success
				tip = ""
			}

			var onHover func()
			if !hasMenu && host.OnRefreshGit != nil {
				onHover = func() { host.OnRefreshGit(cwd) }
			}

			table.EnvironmentSplitRow(p, table.EnvironmentSplitRowSpec{
				Key:       "env-git-actions",
				Icon:      icon,
				Title:     title,
				Tip:       tip,
				AriaLabel: m.EnvGitActionsLabel(),
				Disabled:  !working && !feedback && (busy || quick.Disabled),
				Working:   working,
				Feedback:  feedback,
				OpenFunc: func() bool {
					_ = st.Version()
					return st.GitActionsMenu
				},
				HideMenu:     working,
				MenuDisabled: busy || !hasMenu,
				MenuLabel:    m.EnvGitMoreActions(),
				Anchor:       &st.GitActionsAnchor,
				OnHover:      onHover,
				// 始终传入非空 OnClick，确保禁用态仍保持分体按钮布局而不退化为整行下拉态。
				OnClick: func() {
					if working || feedback || busy || quick.Disabled || quick.Action == "" {
						return
					}
					triggerEnvGitAction(st, host, cwd, quick.Action)
				},
				OnMenuClick: func() {
					wasOpen := st.GitActionsMenu
					st.CloseMenus()
					if !wasOpen {
						if host.OnRefreshGit != nil {
							host.OnRefreshGit(cwd)
						}
						st.GitActionsMenu = true
						st.Touch()
					}
				},
			})
		})
	}
	return snap
}

func scheduleInlineSuccessExpiry(st *State) {
	if st == nil || st.GitWork.InlineSuccess == "" {
		return
	}
	c := ui.Current()
	now := c.Now()
	if st.GitWork.SuccessUntil.IsZero() {
		st.GitWork.SuccessUntil = now.Add(inlineSuccessDuration)
	}
	rem := st.GitWork.SuccessUntil.Sub(now)
	if rem <= 0 {
		c.Post(func() {
			st.GitWork.InlineSuccess = ""
			st.GitWork.SuccessUntil = time.Time{}
			st.Touch()
		})
		return
	}
	cancel := c.After(rem, func() {
		st.GitWork.InlineSuccess = ""
		st.GitWork.SuccessUntil = time.Time{}
		st.Touch()
	})
	ui.OnCleanup(cancel)
}

func triggerEnvGitAction(st *State, host Host, cwd string, action GitActionKind) {
	branch := ""
	isDefault := false
	if host.GitStatus != nil {
		branch = strings.TrimSpace(host.GitStatus.Branch)
		isDefault = host.GitStatus.IsDefaultBranch
	}
	if !isDefault && branch != "" && strings.TrimSpace(host.GitDefaultBranch) != "" {
		isDefault = branch == strings.TrimSpace(host.GitDefaultBranch)
	}
	if RequiresDefaultBranchConfirm(action, isDefault) && branch != "" {
		st.GitWork.ConfirmDefault = &PendingDefaultBranchConfirm{
			Action:         action,
			Branch:         branch,
			IncludesCommit: action == GitActionCommitPush,
		}
		st.Touch()
		return
	}
	if host.OnGitAction != nil {
		host.OnGitAction(cwd, action, "")
	}
}

func gitActionSVG(kind GitActionIconKind) *ui.SVG {
	switch kind {
	case GitIconUpload:
		return icons.CloudUpload
	case GitIconDownload:
		return icons.CloudDownload
	case GitIconInfo:
		return icons.Info
	default:
		return icons.GitCommit
	}
}

func formatBranchDisplayLabel(st gitutil.Status, branch string, m locales.Messages) string {
	if st.RemoteState == gitutil.RemoteDetached || branch == "" {
		if sha := strings.TrimSpace(st.Head); sha != "" {
			return "HEAD (" + sha + ")"
		}
		if branch != "" && st.RemoteState != gitutil.RemoteDetached {
			return branch
		}
		return m.GitSyncDetached()
	}
	return branch
}

func formatBranchTooltip(st gitutil.Status, branch, displayLabel string, busy bool, m locales.Messages) string {
	if busy {
		return m.WorkspaceSwitchingBranch()
	}
	if branch != "" && st.Upstream != "" {
		if st.Ahead > 0 || st.Behind > 0 {
			return m.WorkspaceBranchAheadBehind(branch, st.Upstream, st.Ahead, st.Behind)
		}
		return m.WorkspaceBranchUpToDate(branch, st.Upstream)
	}
	return displayLabel
}
