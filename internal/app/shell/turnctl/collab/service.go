// service.go 定义 L3 原生协作核心服务 Service、依赖注入契约 Deps、哨兵错误、
// CollabHub 单调世代接线、会话自动唤醒与幂等关闭。
package collab

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/peer"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	wt "plume/internal/core/workspace/gitutil/worktree"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/redact"
)

// 协作核心服务哨兵错误，供上层原生工具与外部插件协议适配层按错误语义分类映射。
var (
	// ErrInvalidArgument 表示请求参数缺失、格式非法或状态不满足前置条件。
	ErrInvalidArgument = errors.New("collab: invalid argument")
	// ErrPermissionDenied 表示越权操作、跨归属访问、受限策略缺失或被治理/防双份守卫拒绝。
	ErrPermissionDenied = errors.New("collab: permission denied")
	// ErrNotFound 表示目标会话、任务或工作树不存在。
	ErrNotFound = errors.New("collab: not found")
	// ErrUnsupported 表示所需底层能力（存储、账本、工作树或引擎）未配置或不受支持。
	ErrUnsupported = errors.New("collab: unsupported")
	// ErrBusy 表示目标会话正在运行或主仓库忙碌，暂不可执行互斥变更。
	ErrBusy = errors.New("collab: busy")
	// ErrQuotaExceeded 表示命中去重或配额上限。
	ErrQuotaExceeded = errors.New("collab: quota exceeded")
	// ErrRetryableQuota 表示命中短时限频，调用方稍后可重试。
	ErrRetryableQuota = errors.New("collab: retryable quota exceeded")
)

// StartTurnFunc 描述在 UI 主线程带显式触发因果启动单轮对话的唯一发轮入口，通常直接绑定 turnctl.Controller.StartTurnAs。
type StartTurnFunc func(
	view *state.SessionView,
	text, displayText string,
	images []llm.Content,
	isContinue bool,
	model pane.ComposerModel,
	cause delivery.TurnCause,
	fileRefs ...llm.FileAttachment,
) bool

// HubControllerBinder 由组合根提供，在单代 CollabHub 接线确立后绑定外部控制器回调，并返回同代对称清理函数。
type HubControllerBinder func(isActive func() bool, hub *delivery.CollabHub) func()

// PeerLiveInfo 描述同伴会话在当前运行时的实时活跃状态与权限档位快照。
type PeerLiveInfo struct {
	Running         bool
	WaitingApproval bool
	WaitingReason   string
	ActiveTurnID    string
	Permission      string
	InboundPolicy   delivery.InboundPolicy
	WorktreeBranch  string
	CurrentTodo     string
}

// ToolMetaSummary 描述宿主当前可列出工具的最小元数据快照，供 ListTools 过滤使用。
type ToolMetaSummary struct {
	Name     string
	Kind     string
	Plugin   string
	Category string
}

// TruncateCallback 在父/侧聊会话截断级联完成后通知外部适配层。
type TruncateCallback func(ctx context.Context, sessionID, parentID, childID string, isSideChat bool, removedToolCallIDs []string)

// ListToolsFunc 描述按会话查询可用工具元数据列表的并发安全回调类型。
type ListToolsFunc func(ctx context.Context, sessionID string) ([]ToolMetaSummary, error)

// PeerLiveStatusesFunc 描述批量查询同伴会话实时态的并发安全回调类型。
type PeerLiveStatusesFunc func(ctx context.Context, sessionIDs []string) map[string]PeerLiveInfo

// PeerOnLetterSentFunc 描述跨会话来信入队后的通知回调类型。
type PeerOnLetterSentFunc func(letter delivery.PeerLetter, receipt delivery.LetterReceipt)

// Deps 汇集构造 L3 原生协作核心服务所需的共享状态、控制器与薄回调依赖。
type Deps struct {
	App              *state.App
	Runtime          *state.Runtime
	Store            *session.Store
	DataDir          string
	Sessions         *sessionctl.Controller
	Turns            *turnctl.Controller
	SubagentTabs     *turnhost.SubagentTabBinder
	WorktreeCoord    *wt.Coordinator
	StartTurn        StartTurnFunc
	ReloadSessions   func()
	CommonDirFn      peer.CommonDirFunc
	Clock            func() time.Time
	ListTools        ListToolsFunc
	PeerLiveStatuses PeerLiveStatusesFunc
	PeerOnLetterSent PeerOnLetterSentFunc
	CreateWorktree   func(ctx context.Context, req WorktreeCreateRequest) (WorktreeCreateResult, error)
	RemoveWorktree   func(ctx context.Context, sessionID string) error
	RunWorktreeInit  func(ctx context.Context, req corescripts.WorktreeInitRequest) error
	// OnOfferDismiss 在用户手动关闭 Offer 审批卡时回调。
	OnOfferDismiss func(owner, sessionID, offerID string)
	// OnAutoWakeLimitHit 在 UI 主线程通知跨会话自动唤醒命中轮次上限；onJump 已绑定当前 Hub 接线世代守卫。
	OnAutoWakeLimitHit func(sessionID, title string, limit int, onJump func())
	// IsSideChatOwner 允许外部适配层显式标识属于侧聊子会话的归属模块，避免核心服务按字符串嗅探插件 ID。
	IsSideChatOwner func(owner string) bool
	// OnParentLifecycle 在父会话截断或删除级联前通知上层调度器递增代际并清空排队项，防止过期队列泄漏。
	OnParentLifecycle func(parentID, reason string)
}

// Service 是桌面壳 L3 唯一原生协作服务，统一承担子会话、任务账本、父队列、角色策略、同伴互通与热停用清理。
// 所有并发字段均使用 atomic 与纯 string 键 sync.Map，零 sync.Mutex。
type Service struct {
	deps             Deps
	app              *state.App
	rt               *state.Runtime
	storeOverride    atomic.Pointer[session.Store]
	listToolsFn      atomic.Pointer[ListToolsFunc]
	peerLiveFn       atomic.Pointer[PeerLiveStatusesFunc]
	peerOnLetterSent atomic.Pointer[PeerOnLetterSentFunc]
	sessions         *sessionctl.Controller
	reloadSessions   func()
	turns            *turnctl.Controller
	subagentTabs     *turnhost.SubagentTabBinder
	roles            *RolePolicyHost
	selectedTasks    sync.Map // parentSessionID(string) -> taskID(string)
	hubWireGen       atomic.Uint64
	detachHub        atomic.Pointer[func()]
	detachRuntime    atomic.Pointer[func()]
	peerCards        sync.Map // letterID(string) -> *peerInboxCard
	pendingOffers    sync.Map // offerID(string) -> pendingOfferRecord
	disabledModules  sync.Map // lower(moduleID)(string) -> *atomic.Int64（偶数启用、奇数停用，单调递增）
}

// New 构造 L3 原生协作核心服务并初始化持久化 RolePolicyHost。
func New(deps Deps) *Service {
	rt := deps.Runtime
	if rt == nil && deps.App != nil {
		rt = deps.App.RT
	}
	reloadSessions := deps.ReloadSessions
	if reloadSessions == nil && deps.Sessions != nil {
		reloadSessions = deps.Sessions.ReloadSessions
	}
	svc := &Service{
		deps:           deps,
		app:            deps.App,
		rt:             rt,
		sessions:       deps.Sessions,
		reloadSessions: reloadSessions,
		turns:          deps.Turns,
		subagentTabs:   deps.SubagentTabs,
		roles:          NewRolePolicyHost(rolePolicyPath(collabDataDir(deps.DataDir, deps.App, rt))),
	}
	if deps.Store != nil {
		svc.storeOverride.Store(deps.Store)
	}
	if deps.ListTools != nil {
		fn := deps.ListTools
		svc.listToolsFn.Store(&fn)
	}
	if deps.PeerLiveStatuses != nil {
		fn := deps.PeerLiveStatuses
		svc.peerLiveFn.Store(&fn)
	}
	if deps.PeerOnLetterSent != nil {
		fn := deps.PeerOnLetterSent
		svc.peerOnLetterSent.Store(&fn)
	}
	return svc
}

// RolePolicies 返回协作服务唯一持有的角色工具策略宿主。
func (s *Service) RolePolicies() *RolePolicyHost {
	if s == nil {
		return nil
	}
	return s.roles
}

// SetStoreOverride 原子更新绑定的会话库，供运行时或测试挂载会话库时同步。
func (s *Service) SetStoreOverride(store *session.Store) {
	if s == nil {
		return
	}
	s.storeOverride.Store(store)
}

// PeerLiveStatuses 批量查询同伴会话的实时运行、待审批、权限与工作树分支状态（优先使用构造期注入回调）。
func (s *Service) PeerLiveStatuses(ctx context.Context, ids []string) map[string]PeerLiveInfo {
	if s == nil {
		return nil
	}
	return s.peerLiveStatuses(ctx, ids)
}

func (s *Service) listToolsCallback() ListToolsFunc {
	if s == nil {
		return nil
	}
	if ptr := s.listToolsFn.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (s *Service) peerLiveCallback() PeerLiveStatusesFunc {
	if s == nil {
		return nil
	}
	if ptr := s.peerLiveFn.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (s *Service) peerOnLetterSentCallback() PeerOnLetterSentFunc {
	if s == nil {
		return nil
	}
	if ptr := s.peerOnLetterSent.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (s *Service) store() *session.Store {
	if s == nil {
		return nil
	}
	if st := s.storeOverride.Load(); st != nil {
		return st
	}
	if s.rt != nil && s.rt.Data != nil {
		return s.rt.Data.Store
	}
	return nil
}

func (s *Service) taskLedger() *delivery.TaskLedger {
	if s == nil || s.rt == nil || s.rt.Collab == nil {
		return nil
	}
	return s.rt.Collab.Tasks()
}

func (s *Service) collabHub() *delivery.CollabHub {
	if s == nil || s.rt == nil || s.rt.Collab == nil {
		return nil
	}
	return s.rt.Collab.Hub()
}

func (s *Service) letterLedger() *delivery.LetterLedger {
	if s == nil || s.rt == nil || s.rt.Collab == nil {
		return nil
	}
	return s.rt.Collab.Ledger()
}

func (s *Service) causeTracker() *delivery.CauseTracker {
	if s == nil || s.rt == nil || s.rt.Collab == nil {
		return nil
	}
	return s.rt.Collab.Causes()
}

func (s *Service) spawnedReports() *delivery.SpawnedReportTracker {
	if s == nil || s.rt == nil || s.rt.Collab == nil {
		return nil
	}
	return s.rt.Collab.SpawnedReports()
}

func (s *Service) now() time.Time {
	if s != nil && s.deps.Clock != nil {
		return s.deps.Clock()
	}
	return time.Now()
}

func (s *Service) commonDirFn() peer.CommonDirFunc {
	if s != nil && s.deps.CommonDirFn != nil {
		return s.deps.CommonDirFn
	}
	return gitutil.CommonDir
}

// WireCollabHub 将 L1 delivery.CollabHub 与 LetterLedger 接入主线程唤醒、Agent 步骤边界与会话截断监听，
// 并以严格单调世代号统一管理本代回调与组合根控制器绑定（bind）的对称清理。
func (s *Service) WireCollabHub(bind HubControllerBinder) func() {
	if s == nil || s.rt == nil {
		return func() {}
	}
	s.releaseHubWiring()

	gen := s.hubWireGen.Add(1)
	genPtr := &s.hubWireGen
	isActive := func() bool { return genPtr.Load() == gen }

	rt := s.rt
	hub := s.collabHub()
	ledger := s.letterLedger()
	if rt.Agent != nil && hub != nil {
		rt.Agent.SetCollabHub(hub)
	}
	var releaseControllers func()
	if bind != nil {
		releaseControllers = bind(isActive, hub)
	}
	if hub != nil {
		hub.SetCallbacks(s.buildHubCallbacks(isActive))
	}
	if ledger != nil {
		ledger.SetOnChange(s.buildLedgerOnChange(isActive))
		s.SyncAwaitingLetters()
	}
	unsubTrunc := s.subscribeHubTruncated(isActive)

	var unregisterClose atomic.Pointer[func()]
	var cleaned atomic.Bool
	var detachFn func()
	detachFn = func() {
		if !cleaned.CompareAndSwap(false, true) {
			return
		}
		stillOwner := genPtr.CompareAndSwap(gen, gen+1)
		s.detachHub.CompareAndSwap(&detachFn, nil)
		runAndClearPtr(&unregisterClose)
		unsubTrunc()
		if stillOwner {
			s.clearHubBindings(hub, ledger, releaseControllers)
		}
	}
	s.detachHub.Store(&detachFn)
	unreg := rt.OnClose(detachFn)
	unregisterClose.Store(&unreg)
	if cleaned.Load() {
		s.detachHub.CompareAndSwap(&detachFn, nil)
		runAndClearPtr(&unregisterClose)
	}
	return detachFn
}

func (s *Service) releaseHubWiring() {
	if s == nil {
		return
	}
	if prev := s.detachHub.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
}

// WakeCollabSessionOnUI 仅在 UI 主线程调用：若目标会话空闲且所属模块未被热停用，
// 则消费协作就绪批次并启动后台跟进；运行中会话交由外部引擎实时插话或步骤边界消费。
func (s *Service) WakeCollabSessionOnUI(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	hub := s.collabHub()
	if !s.canWakeSessionOnUI(sid, hub) {
		return
	}
	v := s.app.Views[sid]
	if v != nil && v.Cancel != nil {
		s.turns.TrySteerActiveEngineCollab(v, hub)
		return
	}
	if _, ok := s.app.ModelForSession(sid); !ok || s.pumpQueueForPersonOnUI(sid, v, hub) || isSessionViewBusyForWake(v) {
		return
	}
	v, created, ready := s.ensureWakeSessionViewOnUI(sid, v, hub)
	if !ready {
		return
	}
	effPerm, _, _ := s.turns.EffectivePermissionForSession(sid)
	effPolicy := s.turns.EffectiveInboundPolicyForSession(sid)
	batch, ok := hub.Claim(sid, delivery.ClaimWake, effPolicy, string(effPerm))
	if !ok || batch.Empty() {
		if created {
			s.app.DiscardNewSessionView(sid, v)
		}
		return
	}
	if !s.turns.StartCollabTurn(v, batch) {
		hub.Restore(batch, true, "wake_rejected")
		if created {
			s.app.DiscardNewSessionView(sid, v)
		}
	}
}

func (s *Service) canWakeSessionOnUI(sid string, hub *delivery.CollabHub) bool {
	if sid == "" || s == nil || s.app == nil || s.rt == nil || hub == nil || s.turns == nil {
		return false
	}
	summary, found := s.app.FindSession(sid)
	if !found || summary.Archived {
		return false
	}
	return !s.IsModuleDisabled(summary.Owner)
}

func isSessionViewBusyForWake(v *state.SessionView) bool {
	return v != nil && (v.Disposed || v.Loading || v.Truncating || v.Compacting || len(v.Queue) > 0)
}

func (s *Service) ensureWakeSessionViewOnUI(sid string, v *state.SessionView, hub *delivery.CollabHub) (*state.SessionView, bool, bool) {
	if v != nil {
		return v, false, true
	}
	if hub.ReadyCount(sid) == 0 {
		return nil, false, false
	}
	if s.store() != nil && s.sessions != nil {
		s.sessions.ShowSession(sid)
		return nil, false, false
	}
	view, created := s.app.EnsureSessionView(sid)
	return view, created, view != nil
}

// Close 幂等撤销运行时挂载、Hub 回调与待审卡片，并清空角色策略内存态。
func (s *Service) Close() {
	if s == nil {
		return
	}
	if detach := s.detachRuntime.Swap(nil); detach != nil && *detach != nil {
		(*detach)()
	}
	s.releaseHubWiring()
	s.closePeerInboxCards()
	if s.rt != nil && s.rt.Collab != nil {
		s.rt.Collab.SetApprovalProbe(nil)
	}
	if s.roles != nil {
		s.roles.ClearAll()
	}
}

func (s *Service) ensureHydratedSession(ctx context.Context, sessionID string) error {
	if s == nil || s.sessions == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	return s.sessions.EnsureSessionLoaded(ctx, sessionID)
}

func (s *Service) acquireSessionViewForTurnOnUI(sid string) (*state.SessionView, bool, error) {
	view := s.app.Views[sid]
	if view != nil && (view.Disposed || view.Loading || view.Truncating || view.Compacting) {
		return nil, false, fmt.Errorf("%w: session view busy for %q", ErrBusy, sid)
	}
	if view != nil {
		return view, false, nil
	}
	view, created := s.app.EnsureSessionView(sid)
	if view == nil {
		return nil, false, fmt.Errorf("%w: session view unavailable for %q", ErrUnsupported, sid)
	}
	return view, created, nil
}

func (s *Service) patchArchivedSessionsAsync(ids []string) {
	if s == nil || s.app == nil || s.rt == nil || len(ids) == 0 {
		return
	}
	copied := slices.Clone(ids)
	s.rt.Dispatch(func() {
		for _, cid := range copied {
			s.app.PatchSessionSummary(cid, func(sum *session.Summary) { sum.Archived = true })
		}
	})
}

func (s *Service) onSubsessionCreatedUI(sum session.Summary) {
	if s == nil || s.app == nil {
		return
	}
	if existing := s.app.Views[sum.ID]; existing != nil && existing.Disposed {
		return
	}
	s.app.InsertSessionSummary(sum, 0)
	// 带 Fork 历史或已有消息的会话禁止预建空壳 SessionView，留给 EnsureSessionLoaded/ShowSession 完整水合 SQLite 历史。
	if sum.MessageCount > 0 || strings.TrimSpace(sum.ForkedFrom) != "" {
		return
	}
	_, _ = s.app.EnsureSessionView(sum.ID)
}

func (s *Service) onSubsessionDeletedUI(sid string) {
	if s == nil || s.app == nil {
		return
	}
	if v := s.app.Views[sid]; v != nil && v.Cancel == nil {
		v.Disposed = true
		s.app.DetachSessionView(sid, v)
	}
	s.app.RemoveSessionSummaries(map[string]bool{sid: true})
	s.reloadSessionsOnUI()
}

func (s *Service) reloadSessionsOnUI() {
	if s != nil && s.reloadSessions != nil {
		s.reloadSessions()
	}
}

func (s *Service) reconcileSubsessionDeleteFailure(sessionID string, deleteErr error) {
	logCollabErr("collab subsession rollback delete reconcile", sessionID, deleteErr)
	if s == nil || s.rt == nil {
		return
	}
	s.rt.Dispatch(s.reloadSessionsOnUI)
}

func (s *Service) callUISync(ctx context.Context, fn func()) error {
	if s == nil || s.rt == nil {
		return fmt.Errorf("%w: host runtime unavailable", ErrUnsupported)
	}
	if !s.rt.CallUI(ctx, fn) {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: ui dispatch unavailable", ErrUnsupported)
	}
	return nil
}

func (s *Service) spawnOp(timeout time.Duration, fn func(ctx context.Context, rt *state.Runtime)) {
	if s == nil || s.rt == nil || fn == nil {
		return
	}
	rt := s.rt
	rt.Spawn(func() {
		ctx, cancel := context.WithTimeout(cmp.Or(rt.LifeCtx, context.Background()), timeout)
		defer cancel()
		fn(ctx, rt)
	})
}

func logCollabErr(op, id string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("%s %s warning: %v", op, id, err)
	}
}

func isSafeCollabID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':' {
			continue
		}
		return false
	}
	return true
}

// CommandDecl 描述原生协作模块向命令面板（Cmd+K）暴露的快捷命令元数据（跨协作子包单一真源）。
type CommandDecl struct {
	Name        string
	Title       string
	Description string
}

// CommandRequest 描述原生协作快捷命令的执行入参。
type CommandRequest struct {
	Command   string
	Args      string
	SessionID string
}

// CommandResult 描述原生协作快捷命令的执行输出与可选结构化动作载荷。
type CommandResult struct {
	Handled bool
	Output  string
	Data    []byte
}

// SessionReportSnapshot 描述目标会话的持久化摘要、DeliveryBus 运行态与最近一轮结束原因快照。
type SessionReportSnapshot struct {
	SessionID    string `json:"sessionId"`
	Title        string `json:"title"`
	Status       string `json:"status"`
	PlanMode     bool   `json:"planMode"`
	Running      bool   `json:"running"`
	MessageCount int    `json:"messageCount"`
	LastReply    string `json:"lastReply"`
	StopReason   string `json:"stopReason,omitempty"`
	StopError    string `json:"stopError,omitempty"`
}

func (s *Service) readSessionReportSnapshot(ctx context.Context, sid string) (*SessionReportSnapshot, []llm.Message, error) {
	st := s.store()
	if st == nil {
		return nil, nil, nil
	}
	sum, err := st.Get(ctx, sid)
	if errors.Is(err, session.ErrSessionNotFound) {
		return nil, nil, fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, nil, err
	}
	msgs, err := st.Messages(ctx, sid)
	if err != nil {
		return nil, nil, err
	}
	status := delivery.StateIdle
	if s.rt != nil && s.rt.Agent != nil {
		status = cmp.Or(s.rt.Agent.DeliveryBus().State(sid), delivery.StateIdle)
	}
	ctxRec, _ := st.Context(ctx, sid)
	snap := &SessionReportSnapshot{
		SessionID:    sum.ID,
		Title:        sum.Title,
		Status:       string(status),
		PlanMode:     ctxRec.PlanMode,
		Running:      status == delivery.StateRunning || status == delivery.StateBackground,
		MessageCount: len(msgs),
		LastReply:    latestAssistantText(msgs),
	}
	if stop := ctxRec.Stop; stop != nil {
		snap.StopReason = string(stop.Reason)
		if msg := strings.TrimSpace(stop.Error); msg != "" {
			snap.StopError, _ = redact.ClipUTF8Bytes(redact.Text(msg), maxStopErrorBytes)
		}
	}
	return snap, msgs, nil
}
