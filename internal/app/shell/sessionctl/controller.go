// Package sessionctl 管理会话导航、历史栈、双分屏焦点切换、草稿与引用存取、
// 归档与删除统一收尾、受管工作树异步编排以及异步导出与附件接入。
// controller.go 定义会话控制器入口，显式持有主线程状态指针与跨包窄回调，不反向依赖壳层根包或其他控制器。
package sessionctl

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	chatcomposer "plume/internal/app/chat/composer"
	deskwin "plume/internal/app/desktop/windows"
	panelfiles "plume/internal/app/panel/files"
	panelgit "plume/internal/app/panel/git"
	panelpreview "plume/internal/app/panel/preview"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	wt "plume/internal/core/workspace/gitutil/worktree"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
)

// Deps 封装 sessionctl 控制器所需的静态跨垂直域回调与宿主指针依赖，由主壳 wireHosts() 在全量构造完成后单点一次性赋值。
type Deps struct {
	IsPanelOpen                 func() bool
	PersistPanelScope           func(sessionID string)
	ActivatePanelScope          func(sessionID string)
	PreserveSplitPanelOpenState func(prevOpen, enteredSplit bool)
	SyncOpenPanels              func(force bool)
	SyncStageGeometry           func()
	OnSplitPaneFocusChanged     func(sessionID string)
	OnSplitSessionOpened        func(sessionID string)
	OpenHiddenSession           func(sessionID string) bool

	// 跨包与外部域协同窄回调（由组合根单向注入，禁止经组合根绕回 sessionctl）。
	OnWorkspaceMutated          func(cwd string, paths ...string)
	OnSessionDeletedUI          func(sessionID string)
	ForgetTurnSyncSession       func(sessionID string)
	ClearSubagentTabs           func(sessionID string)
	OnSessionArchivedRuntime    func(sessionID string)
	OnStageSessionDeleted       func(sessionID string)
	OnStageSessionArchived      func(sessionID string, archived bool)
	OnSessionPeerInboundChanged func(sessionID string)
	OnSessionPermissionLoaded   func(sessionID string)
	PublishLifecycleHook        func(ev pluginapi.HookEvent)
	PublishSessionDeletedHook   func(sessionID, owner, cwd string)
	OnSessionDeletedNotify      func(sessionID string)
	RunWorktreeInit             func(ctx context.Context, req corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)
	AppVersionString            func() string
	PluginCatalogSnapshot       func() []DiagnosticPluginInfo
	PageCopy                    func(sessionID string, details json.RawMessage) (text string, png []byte, ok bool)

	SidebarProj  *sidebarproj.Host
	SidebarSess  *sidebarsess.Host
	DeskWin      *deskwin.Host
	ChatComposer *chatcomposer.Host
	PanelFiles   *panelfiles.Host
	PanelGit     *panelgit.Host
	PanelPreview *panelpreview.Host
}

// Controller 封装主线程会话导航、草稿、归档/删除收尾、工作树异步协调与导出/附件编排。
// 所有可变字段均由 UI 主线程独占访问，零互斥锁。
type Controller struct {
	// 1. 构造期依赖：构造与 InitWorktree 阶段建立（含工作树后台协程所有权），严禁放进静态 Deps 防止被覆写清空。
	App      *state.App
	Worktree *wt.Coordinator

	// 2. 静态跨垂直域依赖：由主壳 wireHosts() 末尾单点赋值，绝不重建 Controller 实例。
	Deps

	// 3. 动态生命周期钩子：由主壳 wireCollabHub() 按世代对称挂载与卸载，不纳入静态 Deps。
	OnSessionLoaded func(sessionID string)

	// 4. 运行期内部状态（主线程独占）。
	selectionWrites         map[selectionKey]*selectionWrites
	selectionRevision       uint64
	reloadGeneration        uint64
	deletedSessionIDs       map[string]bool
	pendingDeletedSnapshots map[string]deletedSessionMeta

	lastTitleSID  map[string]string
	lastTitleSeen map[string]bool

	// 顶栏动态标题建议浮层开关态与按会话写库世代号（主线程独占，零互斥锁）。
	titleOfferOpen map[string]bool
	titleOfferGen  map[string]uint64

	// 主线程独占的按会话工作树归档/恢复世代号、在途取消句柄与串行化尾通道（零锁防竞态）。
	worktreeArchiveGen    map[string]uint64
	worktreeArchiveCancel map[string]context.CancelFunc
	worktreeSessionTail   map[string]chan struct{}

	// 跨协程历史水合完成门（string sessionID -> *sessionLoadGate），供后台协作入口无锁等待 ShowSession 读盘完成。
	loadGates sync.Map
}

// New 构造会话控制器。
func New(app *state.App) *Controller {
	return &Controller{App: app}
}

// SessionTitleByID 返回指定会话的展示标题，缺省回落到本地化新会话占位文案。
func (s *Controller) SessionTitleByID(id string) string {
	for _, item := range s.App.Sessions {
		if item.ID == id && item.Title != "" {
			return item.Title
		}
	}
	return locales.TrayNewSessionFallback()
}

// SessionTitleOrFallback 使用指定语言包返回会话标题或占位文案。
func (s *Controller) SessionTitleOrFallback(sessionID string, m locales.Messages) string {
	if t := s.SessionTitleByID(sessionID); t != "" {
		return t
	}
	return m.TrayNewSessionFallback()
}

// HasActiveChatTitle 说明顶行是否应显示对话标题或项目面包屑：无项目空白欢迎页不显示。
func (s *Controller) HasActiveChatTitle() bool {
	draft := s.App.DraftView()
	return s.App.CurrentID != "" ||
		(draft != nil && len(draft.Messages) > 0) ||
		s.App.CurrentProject() != nil
}

func notifySessionNavDomains(a *state.App) {
	a.PanelSignals().BumpFrame()
	a.SidebarSignals().BumpSessions()
	a.Workspace.BumpWorkspace()
	for _, cp := range a.DraftPanes() {
		if cp != nil {
			cp.EnsureComposer().ComposerSignals().BumpDraft()
		}
	}
	if cur := a.CurrentView(); cur != nil {
		sig := a.ViewSignal(a.CurrentID, cur)
		sig.BumpMessages()
		sig.BumpRunning()
		sig.BumpMeta()
	} else if a.CurrentID != "" {
		sig := a.SessionSignal(a.CurrentID)
		sig.BumpMessages()
		sig.BumpRunning()
		sig.BumpMeta()
	}
}
