// state.go 定义环境卡片的聚合瞬态状态 State、Git 工作态 GitWorkState 与宿主注入契约 Host。
package environment

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/tokens/theme"
)

// CardMode 定义环境卡片当前的展示与交互形态。
type CardMode uint8

const (
	// ModeFloating 表示非响应式的默认悬浮模式（用于独立组件测试或未启用响应式布局时，直接按 Prefs.Open 悬浮渲染）。
	ModeFloating CardMode = iota
	// ModeDocked 表示宽屏并排停靠态：在对话窗格右侧独立栏位流式排布，不遮挡消息流，点击外部不关闭，开关持久化 Prefs.Open。
	ModeDocked
	// ModeOverlay 表示窄屏按需悬浮态：不占布局宽度，仅在 OverlayOpen 为真时以浮层弹出，点击外部或按 Esc 自动收起。
	ModeOverlay
)

const (
	// DockMinStageWidth 是对话窗格允许环境卡片并排停靠在右侧独立栏位的最小净宽。
	// 小于该宽度时环境卡片切换为按需悬浮浮层，避免挤压消息流或遮挡正文。
	DockMinStageWidth float32 = 1000
	// DockLaneWidth 是宽屏并排停靠态下右侧环境卡片栏占用的净宽（280px 卡宽 + 12px 右侧外距）。
	DockLaneWidth float32 = cardLaneMaxWidth + cardLaneInset
)

// CanDock 报告对话窗格净宽是否足以容纳右侧独立并排环境卡片栏。
func CanDock(stageWidth float32) bool {
	return stageWidth >= DockMinStageWidth
}

// DockLaneWidth 返回宽屏并排停靠态下右侧环境卡片栏占用的净宽，供跨包经 State 直接读取而无需额外导入。
func (s *State) DockLaneWidth() float32 {
	return DockLaneWidth
}

// ResolveCardMode 根据对话窗格净宽返回响应式的环境卡片形态（宽屏并排 / 窄屏按需悬浮）。
func ResolveCardMode(stageWidth float32) CardMode {
	if CanDock(stageWidth) {
		return ModeDocked
	}
	return ModeOverlay
}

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

	AllReferences       bool
	ActiveSessionID     string
	ActiveCWD           string
	LastCardHeight      float32
	OverlayOpen         bool
	DockedActive        bool
	OverlayVisible      bool
	TogglePressedInside bool
	LastStageWidth      float32
	lastCanDockKnown    bool
	lastCanDock         bool
}

// CloseTransient 同时关闭环境卡片内全部子菜单与窄屏瞬态悬浮展开态（不影响宽屏持久化偏好）。
func (s *State) CloseTransient() {
	if s == nil {
		return
	}
	s.CloseMenus()
	s.OverlayOpen = false
}

// IsEffectiveOpen 返回当前展示形态下环境卡片是否应处于展开态。
func (s *State) IsEffectiveOpen(mode CardMode, prefs Prefs) bool {
	if mode == ModeOverlay {
		return s != nil && s.OverlayOpen
	}
	return prefs.Open
}

// SyncStageWidth 记录当前帧对话窗格原始净宽，并在跨越宽/窄屏并排阈值时清理瞬态浮层与退场残影。
func (s *State) SyncStageWidth(stageWidth float32) bool {
	if s == nil {
		return false
	}
	if stageWidth > 0 {
		s.LastStageWidth = stageWidth
	}
	canDock := CanDock(s.LastStageWidth)
	if s.lastCanDockKnown && s.lastCanDock != canDock {
		s.OverlayOpen = false
		s.CloseMenus()
		if !canDock {
			// 宽屏切窄屏时清零悬浮开合动效轨迹，让右栏经由平滑弹簧收起而非跳出悬浮残影。
			s.Motion = theme.DialogMotionTrack{}
			s.OverlayVisible = false
		}
	}
	s.lastCanDockKnown = true
	s.lastCanDock = canDock
	return canDock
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
		s.OverlayOpen = false
		s.DockedActive = false
		s.OverlayVisible = false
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

	Mode            CardMode
	HasOpenSubMenu  bool
	OnCloseSubMenus func()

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
