// state.go 定义 plume.spawn-session 的常量、值类型、无锁状态机、角色声明注册与会话校验辅助函数。
package spawnsession

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery/peer"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

const (
	// ModuleID 是原生开新会话与移交模块的唯一标识。
	ModuleID = "plume.spawn-session"

	// ToolSpawnSession 等常量定义 plume.spawn-session 的 4 个原生顶层会话工具名。
	ToolSpawnSession     = "spawn_session"
	ToolHandOffToSession = "hand_off_to_session"
	ToolDismissTask      = "dismiss_task"
	ToolArchiveSession   = "archive_session"

	// RoleSpawnedID 是派生顶层协作会话的声明式角色标识。
	RoleSpawnedID = "spawned"

	// GuideSectionID 等常量定义静态缓存安全的提示词贡献键。
	GuideSectionID  = "spawnsession.guide"
	ChildSectionID  = "spawnsession.child"
	OriginSectionID = "spawnsession.origin"

	// CmdViewLinked 等常量定义 Cmd+K 关联会话快捷命令名与前缀。
	CmdViewLinked  = "spawnsession-view-linked"
	CmdOpenSession = "spawnsession-open"
	CmdOpenPrefix  = "spawnsession-open-"

	// MaxProposalsPerTurn 等常量约束单轮提案数、有效期、FIFO 上限与默认 Offer 超时（10 分钟）。
	MaxProposalsPerTurn = 3
	ProposalTTL         = collabdata.ProposalTTL
	MaxDismissedIDs     = 200
	DefaultOfferTimeout = 10 * time.Minute

	// TitleMax 等常量约束工具参数最大/最小字符长度。
	TitleMax      = 60
	SummaryMax    = 400
	PromptMax     = 20_000
	BackgroundMin = 80
	ReasonMax     = 200
	ModelMax      = 160

	promptSubmitOrder = 10
	modelContextOrder = 35
	maxDynamicCmds    = 8
	spawnRoleDuty     = "You are a linked top-level session spawned from an origin conversation. Complete the delegated scope, state conclusions and key artifacts up front for automatic report-back, and end with one concrete question when blocked."
)

// Initiation 标识 spawn_session 的三种发起方式。
type Initiation string

const (
	InitiationOffer         Initiation = "offer"
	InitiationUserAsked     Initiation = "user_asked"
	InitiationOwnInitiative Initiation = "own_initiative"
)

// ContextMode 标识新顶层会话的上下文初始化方式。
type ContextMode string

const (
	ContextFresh ContextMode = "fresh"
	ContextFork  ContextMode = "fork"
)

// Link 描述已启动派生顶层会话与其源会话之间的关联、工作树与回传/自动归档绑定关系。
type Link struct {
	ChildSessionID  string
	OriginSessionID string
	CallIn          string
	ProposalID      string
	ToolCallID      string
	Name            string
	Title           string
	ReportBack      bool
	AutoArchive     bool
	UseWorktree     bool
	WorktreePath    string
	WorktreeBranch  string
	Model           string
	ThinkingEffort  string
	CreatedAt       int64
	Status          string
	WaitingApproval bool
}

// Options 配置原生开新会话模块的热开关、偏好回调、会话库与工作树/时钟探测接口。
type Options struct {
	Store               func() *session.Store
	Enabled             func() bool
	OffersEnabled       func() bool
	SetOffersEnabled    func(bool)
	DismissedIDs        func() []string
	SaveDismissedIDs    func([]string)
	CanAutoSpawn        func(sessionID string) bool
	WorktreeAvailable   func() bool
	CommonDirFn         peer.CommonDirFunc
	OnSessionArchivedUI func(sessionID string)
	Locale              func() string
	Clock               func() time.Time
	OfferTimeout        time.Duration
	OnOfferPending      func(collabdata.OfferView)
}

var (
	errProposalAlreadyStarted = errors.New("spawnsession: proposal has already started")
	errProposalStarting       = errors.New("spawnsession: proposal is already starting")
	errOfferExpired           = errors.New("spawnsession: offer expired")
	errOfferDismissed         = errors.New("spawnsession: offer dismissed")
)

type proposalRecord struct {
	collabdata.SpawnProposalView
	ModelExplicit    bool
	EffortExplicit   bool
	WorktreeExplicit bool
	LaunchedByCallID string
}

type offerWaiter struct {
	offer  collabdata.OfferView
	respCh chan collabdata.SpawnOfferDecision
	done   atomic.Bool
}

type sessionTrack struct {
	activeTurnID       string
	lastFinishedTurnID string
	lastLiveSeq        uint64
	pendingArchive     bool
	turnProposalCount  int
}

type runtimeState struct {
	proposals         map[string]proposalRecord
	links             map[string]Link
	startedByProposal map[string]string
	startingProposals map[string]bool
	withdrawnIDs      map[string]bool
	dismissed         []string
	pendingOffers     map[string]*offerWaiter
	sessions          map[string]sessionTrack
	cmdTargets        map[string]string
}

func newRuntimeState(initialDismissed []string) *runtimeState {
	st := &runtimeState{
		proposals:         map[string]proposalRecord{},
		links:             map[string]Link{},
		startedByProposal: map[string]string{},
		startingProposals: map[string]bool{},
		withdrawnIDs:      map[string]bool{},
		pendingOffers:     map[string]*offerWaiter{},
		sessions:          map[string]sessionTrack{},
		cmdTargets:        map[string]string{},
	}
	for _, raw := range initialDismissed {
		st.addDismissed(raw)
	}
	return st
}

func (s *runtimeState) clone() *runtimeState {
	return &runtimeState{
		proposals:         maps.Clone(s.proposals),
		links:             maps.Clone(s.links),
		startedByProposal: maps.Clone(s.startedByProposal),
		startingProposals: maps.Clone(s.startingProposals),
		withdrawnIDs:      maps.Clone(s.withdrawnIDs),
		dismissed:         slices.Clone(s.dismissed),
		pendingOffers:     maps.Clone(s.pendingOffers),
		sessions:          maps.Clone(s.sessions),
		cmdTargets:        maps.Clone(s.cmdTargets),
	}
}

func (s *runtimeState) addDismissed(raw string) bool {
	id := strings.TrimSpace(raw)
	if id == "" || slices.Contains(s.dismissed, id) {
		return false
	}
	s.dismissed = append(s.dismissed, id)
	if len(s.dismissed) > MaxDismissedIDs {
		s.dismissed = slices.Clone(s.dismissed[len(s.dismissed)-MaxDismissedIDs:])
	}
	return true
}

func (s *runtimeState) offerForSession(sid string) (string, *offerWaiter) {
	for id, w := range s.pendingOffers {
		if w != nil && w.offer.SessionID == sid && !w.done.Load() {
			return id, w
		}
	}
	return "", nil
}

// Module 承载 plume.spawn-session 原生工具、Offer 审批、提示词钩子与 UI 直调动作（零 sync.Mutex）。
type Module struct {
	svc           *collab.Service
	opts          Options
	enabled       atomic.Bool
	offersEnabled atomic.Bool
	st            atomic.Pointer[runtimeState]
	subSeq        atomic.Uint64
	subs          sync.Map // string(id) -> func()
}

// New 构造原生开新会话与移交模块，默认启用且开启另开会话询问。
func New(svc *collab.Service, opts Options) *Module {
	m := &Module{svc: svc, opts: opts}
	m.enabled.Store(true)
	m.offersEnabled.Store(true)
	var initial []string
	if opts.DismissedIDs != nil {
		initial = opts.DismissedIDs()
	}
	m.st.Store(newRuntimeState(initial))
	return m
}

// DeclaredRole 返回派生顶层协作会话的声明式角色契约。
func DeclaredRole() rolepolicy.RoleSpec {
	return rolepolicy.RoleSpec{
		ID:            RoleSpawnedID,
		Owner:         ModuleID,
		Origin:        "builtin",
		Duty:          spawnRoleDuty,
		PersonaPolicy: rolepolicy.PersonaPolicyInherit,
		MemoryAccess:  rolepolicy.MemoryAccessReadWrite,
		Interactions:  []string{"ask_user"},
	}
}

// Enabled 报告开新会话模块当前是否热启用且未被协作服务热停用。
func (m *Module) Enabled() bool {
	if m == nil || m.svc == nil || m.svc.IsModuleDisabled(ModuleID) {
		return false
	}
	if m.opts.Enabled != nil {
		return m.opts.Enabled()
	}
	return m.enabled.Load()
}

// SetEnabled 更新未注入外部 Enabled 回调时的本地热开关。
func (m *Module) SetEnabled(enabled bool) {
	if m != nil {
		m.enabled.Store(enabled)
	}
}

// OffersEnabled 返回当前是否启用「另开会话前先问我」。
func (m *Module) OffersEnabled() bool {
	if m == nil {
		return false
	}
	if m.opts.OffersEnabled != nil {
		return m.opts.OffersEnabled()
	}
	return m.offersEnabled.Load()
}

// SetOffersEnabled 切换「另开会话前先问我」开关并通知订阅者。
func (m *Module) SetOffersEnabled(enabled bool) {
	if m == nil {
		return
	}
	m.offersEnabled.Store(enabled)
	if m.opts.SetOffersEnabled != nil {
		m.opts.SetOffersEnabled(enabled)
	}
	m.notifySubscribers()
}

// IsToolName 报告 toolName 是否属于 plume.spawn-session 提供的 4 个原生工具之一。
func IsToolName(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case ToolSpawnSession, ToolHandOffToSession, ToolDismissTask, ToolArchiveSession:
		return true
	default:
		return false
	}
}

// IsToolVisible 返回指定工具在当前热开关下是否对模型可见。
func (m *Module) IsToolVisible(toolName string) bool {
	if IsToolName(toolName) {
		return m.Enabled()
	}
	return true
}

// ToolFilter 返回接入 agent.Kernel 的工具过滤器，在关闭 plume.spawn-session 偏好后即刻隐藏 4 个工具。
func (m *Module) ToolFilter() agent.SessionToolFilter {
	return func(_ string, t agent.Tool) bool {
		if t == nil {
			return true
		}
		return m.IsToolVisible(t.Definition().Name)
	}
}

// Register 注册 4 个原生工具、prompt.submit / model.context 钩子及隔离式原生角色契约，返回幂等解绑闭包。
func (m *Module) Register(reg *agent.Registry) func() {
	if m == nil {
		return func() {}
	}
	if m.svc != nil && m.svc.RolePolicies() != nil {
		m.svc.RolePolicies().SetNativeDeclaredRoles(ModuleID, []rolepolicy.RoleSpec{DeclaredRole()})
	}
	if reg != nil {
		for _, t := range m.Tools() {
			reg.RegisterPluginTool(ModuleID, t)
		}
		reg.RegisterPluginHook(ModuleID, m.PromptSubmitHook())
		reg.RegisterPluginHook(ModuleID, m.ModelContextHook())
	}
	var detached atomic.Bool
	return func() {
		if !detached.CompareAndSwap(false, true) {
			return
		}
		if reg != nil {
			reg.RemovePluginTools(ModuleID)
			reg.RemovePluginHook(ModuleID, ModuleID+".prompt-submit")
			reg.RemovePluginHook(ModuleID, ModuleID+".model-context")
		}
	}
}

// Subscribe 订阅提案、Offer、关联会话或开关变更事件，返回幂等取消函数。
func (m *Module) Subscribe(fn func()) func() {
	if m == nil || fn == nil {
		return func() {}
	}
	key := strconv.FormatUint(m.subSeq.Add(1), 10)
	m.subs.Store(key, fn)
	return func() { m.subs.Delete(key) }
}

func (m *Module) notifySubscribers() {
	if m == nil {
		return
	}
	m.subs.Range(func(_, v any) bool {
		if fn, ok := v.(func()); ok && fn != nil {
			fn()
		}
		return true
	})
}

func (m *Module) loadState() *runtimeState {
	if cur := m.st.Load(); cur != nil {
		return cur
	}
	return newRuntimeState(nil)
}

func (m *Module) mutate(fn func(st *runtimeState) bool) {
	for {
		cur := m.st.Load()
		base := newRuntimeState(nil)
		if cur != nil {
			base = cur.clone()
		}
		if !fn(base) {
			return
		}
		if m.st.CompareAndSwap(cur, base) {
			return
		}
	}
}

func (m *Module) sessionStore() *session.Store {
	if m != nil && m.opts.Store != nil {
		return m.opts.Store()
	}
	return nil
}

func (m *Module) now() time.Time {
	if m != nil && m.opts.Clock != nil {
		if t := m.opts.Clock(); !t.IsZero() {
			return t
		}
	}
	return time.Now()
}

func (m *Module) currentLocale() string {
	if m != nil && m.opts.Locale != nil {
		if loc := strings.TrimSpace(m.opts.Locale()); loc != "" {
			return loc
		}
	}
	return locales.ActiveLocale()
}

func (m *Module) canAutoSpawn(sid string) bool {
	if m != nil && m.opts.CanAutoSpawn != nil {
		return m.opts.CanAutoSpawn(sid)
	}
	return false
}

func (m *Module) verifyTopLevelSession(ctx context.Context, sid string, forArchive bool) (session.Summary, *agent.ToolOutput) {
	denyMsg := "Only a main conversation can start sessions; a sub-agent, side chat or plugin-owned session cannot."
	if forArchive {
		denyMsg = "Only the conversation itself can archive itself; a sub-agent or plugin-owned session cannot."
	}
	if strings.TrimSpace(sid) == "" {
		out := toolErr(denyMsg)
		return session.Summary{}, &out
	}
	store := m.sessionStore()
	if store == nil {
		return session.Summary{ID: sid}, nil
	}
	sum, err := store.Get(ctx, sid)
	if err != nil {
		if errors.Is(err, session.ErrSessionNotFound) {
			return session.Summary{ID: sid}, nil
		}
		out := toolErr(denyMsg)
		return session.Summary{}, &out
	}
	if !isTopLevelSummary(sum) {
		out := toolErr(denyMsg)
		return session.Summary{}, &out
	}
	return sum, nil
}

func isTopLevelSummary(sum session.Summary) bool {
	return !sum.IsChild() && strings.TrimSpace(sum.ParentSessionID) == "" && strings.TrimSpace(sum.Owner) == ""
}

func putProposalLocked(st *runtimeState, prop proposalRecord) {
	if prop.ProposalID != "" {
		st.proposals[prop.ProposalID] = prop
	}
	if prop.CallID != "" && prop.CallID != prop.ProposalID {
		st.proposals[prop.CallID] = prop
	}
}

func (m *Module) storeProposal(prop proposalRecord) {
	m.mutate(func(st *runtimeState) bool {
		putProposalLocked(st, prop)
		return true
	})
	m.notifySubscribers()
}

func (m *Module) markProposalWithdrawn(pid string, prop proposalRecord) {
	var snap []string
	m.mutate(func(st *runtimeState) bool {
		for _, k := range []string{pid, prop.ProposalID, prop.CallID} {
			if k != "" {
				st.withdrawnIDs[k] = true
			}
		}
		prop.Status = collabdata.ProposalWithdrawn
		putProposalLocked(st, prop)
		st.addDismissed(prop.ProposalID)
		st.addDismissed(prop.CallID)
		snap = slices.Clone(st.dismissed)
		return true
	})
	if m.opts.SaveDismissedIDs != nil {
		m.opts.SaveDismissedIDs(snap)
	}
	m.notifySubscribers()
}

func newShortID(prefix string) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s-%x", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + hex.EncodeToString(b[:])
}
