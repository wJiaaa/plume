// state.go 定义环境卡片的聚合瞬态状态 State、Git 工作态 GitWorkState 与宿主注入契约 Host。
package environment

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/tokens/theme"
)

// GitActionKind 标识环境卡片 Git 快捷操作可执行的具体动作类型。
type GitActionKind string

const (
	GitActionCommit     GitActionKind = "commit"
	GitActionCommitPush GitActionKind = "commit_push"
	GitActionPush       GitActionKind = "push"
	GitActionPublish    GitActionKind = "publish"
	GitActionPull       GitActionKind = "pull"

	// DefaultWorktreeBranchPrefix 与 Electron 侧 SESSION_BRANCH_PREFIX 一致，用于识别会话工作树分支。
	DefaultWorktreeBranchPrefix = "plume/session-"
)

// PendingDefaultBranchConfirm 记录直接向默认分支推送或提交并推送前的二次确认上下文。
type PendingDefaultBranchConfirm struct {
	Action         GitActionKind
	Branch         string
	IncludesCommit bool
}

// GitWorkState 维护环境卡片 Git 分区的执行中状态、行内成功反馈、提交弹窗草稿与默认分支确认态。
type GitWorkState struct {
	Initializing   bool
	Switching      bool
	ProgressLabel  string
	InlineSuccess  string
	SuccessUntil   time.Time
	CommitOpen     bool
	CommitMessage  string
	CommitError    string
	GeneratingMsg  bool
	Committing     bool
	ConfirmDefault *PendingDefaultBranchConfirm
}

// Busy 报告当前是否有任一 Git 环境操作或提交说明生成正在执行。
func (g *GitWorkState) Busy() bool {
	if g == nil {
		return false
	}
	return g.Initializing || g.Switching || g.ProgressLabel != "" || g.GeneratingMsg || g.Committing
}

// ResetForCWD 清理工作目录变更后失效的行内反馈、提交弹窗与默认分支确认态。
func (g *GitWorkState) ResetForCWD() {
	if g == nil {
		return
	}
	g.InlineSuccess = ""
	g.SuccessUntil = time.Time{}
	g.CommitOpen = false
	g.CommitMessage = ""
	g.CommitError = ""
	g.ConfirmDefault = nil
}

// OpenTarget 表示「打开方式」下拉菜单中的单个目标应用或文件管理器入口。
type OpenTarget struct {
	ID    string
	Label string
	Icon  *ui.Bitmap
}

// ReferenceFile 表示从会话用户消息附件中去重提取的文件引用项。
type ReferenceFile struct {
	Name string
	Path string
}

// ReferenceImage 表示从会话消息中去重提取的图片缩略图引用项。
type ReferenceImage struct {
	Key    string
	Bitmap *ui.Bitmap
}

// ApprovedPlanRef 表示会话中已批准并落盘的计划文件引用（用于环境卡片 PlaceOutput 分区）。
type ApprovedPlanRef struct {
	Title    string
	FilePath string
	Markdown string
}

// State 维护环境卡片全部瞬态 UI 状态（开关动效轨迹、主体滚动、子浮层菜单、分支筛选与 Git 工作态）。
type State struct {
	Motion     theme.DialogMotionTrack
	BodyScroll ui.ScrollState

	ToggleBtn      ui.Handle
	SectionsMenu   bool
	SectionsAnchor ui.Handle
	SectionsPoint  ui.Point
	UsePointAnchor bool

	OpenInMenu   bool
	OpenInAnchor ui.Handle

	BranchMenu   bool
	BranchAnchor ui.Handle
	BranchSearch ui.Handle
	BranchQuery  string
	BranchScroll ui.ScrollState
	BranchFocus  bool

	GitActionsMenu   bool
	GitActionsAnchor ui.Handle

	GitWork GitWorkState

	AllReferences   bool
	ActiveSessionID string
	ActiveCWD       string
	LastCardHeight  float32
}

// HasOpenMenu 报告当前是否有任一环境卡片子浮层菜单处于打开状态。
func (s *State) HasOpenMenu() bool {
	if s == nil {
		return false
	}
	return s.SectionsMenu || s.OpenInMenu || s.BranchMenu || s.GitActionsMenu
}

// HasOpenOverlay 报告当前是否有环境卡片子菜单或默认分支确认弹窗处于打开状态。
func (s *State) HasOpenOverlay() bool {
	if s == nil {
		return false
	}
	return s.HasOpenMenu() || s.GitWork.ConfirmDefault != nil
}

// CloseMenus 关闭环境卡片内所有已展开的子浮层菜单。
func (s *State) CloseMenus() {
	if s == nil {
		return
	}
	s.SectionsMenu = false
	s.UsePointAnchor = false
	s.OpenInMenu = false
	s.BranchMenu = false
	s.BranchFocus = false
	s.GitActionsMenu = false
}

// ResetForSession 在切换会话或变更会话工作目录时幂等重置失效的浮层、滚动、引用展开与 Git 瞬态。
func (s *State) ResetForSession(sessionID, cwd string) {
	if s == nil {
		return
	}
	if s.ActiveSessionID == sessionID && s.ActiveCWD == cwd {
		return
	}
	if s.ActiveSessionID != sessionID {
		s.CloseMenus()
		s.BodyScroll.Y = 0
		s.AllReferences = false
		s.BranchQuery = ""
		s.BranchScroll.Y = 0
		s.LastCardHeight = 0
	}
	if s.ActiveCWD != cwd {
		s.OpenInMenu = false
		s.BranchMenu = false
		s.BranchFocus = false
		s.GitActionsMenu = false
		s.BranchQuery = ""
		s.BranchScroll.Y = 0
		s.GitWork.ResetForCWD()
	}
	s.ActiveSessionID = sessionID
	s.ActiveCWD = cwd
}

// Host 向环境卡片视图注入当前会话快照、持久化偏好与宿主动作回调，避免视图层反向依赖 internal/app。
type Host struct {
	SessionID  string
	CWD        string
	HasProject bool
	Running    bool
	Reduced    bool

	Prefs       Prefs
	OnSavePrefs func(Prefs)

	OpenTargets        []OpenTarget
	SelectedOpenID     string
	OnOpenProject      func(targetID, cwd string)
	OnSelectOpenTarget func(targetID string)

	GitStatus            *gitutil.Status
	GitBranches          *gitutil.BranchList
	GitRepoChecked       bool
	GitIsRepo            bool
	GitRepoProblem       string
	GitDefaultBranch     string
	GitSwitching         bool
	WorktreeBranchPrefix string
	OnRefreshGit         func(cwd string)
	OnLoadBranches       func(cwd string)
	OnInitGit            func(cwd string)
	OnSwitchBranch       func(cwd, branch string)
	OnCreateBranch       func(cwd, branch string)
	OnOpenCommitDialog   func(cwd string)
	OnGitAction          func(cwd string, action GitActionKind, message string)
	OnGenerateCommitMsg  func(cwd string)

	RefFiles      []ReferenceFile
	RefImages     []ReferenceImage
	ApprovedPlans []ApprovedPlanRef
	OnOpenFile    func(path string)
	OnOpenImage   func(index int)
	OnOpenPlan    func(plan ApprovedPlanRef)
}
