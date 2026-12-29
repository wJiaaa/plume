// module.go 定义原生侧边聊天模块 Module（plume.side-chat）的常量、声明式角色契约、
// 工具作用域过滤器、强类型请求/快照结构以及无锁注册与订阅入口（零 sync.Mutex）。
package sidechat

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/app/shell/turnctl"
	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/session"
)

const (
	// ModuleID 是原生侧边聊天协作模块的唯一归属与角色标识。
	ModuleID = "plume.side-chat"

	// ToolReadMainChat 分页只读检索父会话历史（单页上限 12,000 字）。
	ToolReadMainChat = "read_main_chat"
	// ToolControlMain 检查状态、暂停、继续或清空父会话侧聊队列项。
	ToolControlMain = "control_main"
	// ToolDispatchTask 将任务直接排入父会话队列或生成交互交办卡。
	ToolDispatchTask = "dispatch_task"
	// ToolSendToSession 借由父会话向可见顶层同伴会话发送单向来信。
	ToolSendToSession = "send_to_session"

	// DefaultPageChars 是 read_main_chat 单页最大 Unicode 字符预算。
	DefaultPageChars = 12000
	// MaxDeltaChars 是向侧聊注入 <main-chat-delta> 增量的最大 Unicode 字符预算。
	MaxDeltaChars = 12000
	// MaxQuoteRunes 是划选文本发侧聊时的最大引文字符预算。
	MaxQuoteRunes = 600

	maxDispatches      = 200
	recentDoneKeep     = 3
	maxContextBytes    = 8 * 1024
	hookName           = "plume.side-chat.runtime"
	hookOrder          = 30
	sectionDeltaKey    = "sidechat.main_delta"
	sectionReadOnlyKey = "sidechat.readonly_sync"
	sectionChangesKey  = "sidechat.changes"
	sectionCancelKey   = "sidechat.cancel_notice"
	cancelPlanNotice   = "[Side-chat cancelled previous dispatched plan/tasks. " +
		"Queued child-dispatched instructions were discarded; " +
		"await fresh instructions before continuing prior tasks.]"
	errSideChatOnlyMsg = "sidechat: tool is only available inside side-chat child sessions (owner must be plume.side-chat)"

	// RoleDuty 定义侧边聊天子会话在 S1 角色提示词中的核心职责。
	RoleDuty = "Side Chat Role:\n" +
		"You are a side-chat assistant attached alongside the user's main conversation " +
		"without polluting the main transcript or interrupting its flow.\n" +
		"- Main-chat updates since your last turn are automatically supplied in <main-chat-delta>; " +
		"call `read_main_chat` when you need older main-chat context.\n" +
		"- Call `control_main` only when the user asks to inspect, pause (optionally discarding side-chat queued tasks), " +
		"clear the side-chat parent queue, or resume the main session.\n" +
		"- Call `dispatch_task` to hand off work: pass `direct: true` only when the user explicitly asks to queue straight " +
		"to the main chat; otherwise omit `direct` so the user can choose enqueue, steer, send now, or dismiss.\n" +
		"- Call `send_to_session` to send a one-way peer letter to another visible top-level session."
)

// RoleSpec 返回供 RolePolicyHost 声明注册的侧边聊天默认角色契约。
func RoleSpec() rolepolicy.RoleSpec {
	return rolepolicy.RoleSpec{
		ID:            ModuleID,
		Owner:         ModuleID,
		Duty:          RoleDuty,
		PersonaPolicy: rolepolicy.PersonaPolicyInherit,
		MemoryAccess:  "read",
		Interactions:  []string{"ask_user"},
	}
}

// DeclaredRoles 返回侧边聊天模块声明的角色列表，供宿主写入原生隔离角色目录。
func DeclaredRoles() []rolepolicy.RoleSpec {
	return []rolepolicy.RoleSpec{RoleSpec()}
}

// IsTool 报告 toolName 是否属于侧边聊天模块注册的 4 个专属工具之一。
func IsTool(toolName string) bool {
	trimmed := strings.TrimSpace(toolName)
	if pid, local, ok := strings.Cut(trimmed, "/"); ok && local != "" && strings.EqualFold(pid, ModuleID) {
		trimmed = local
	}
	switch trimmed {
	case ToolReadMainChat, ToolControlMain, ToolDispatchTask, ToolSendToSession:
		return true
	default:
		return false
	}
}

// ToolFilter 严格限制侧聊 4 工具仅在归属 plume.side-chat 的真子会话内暴露。
func ToolFilter(store *session.Store) agent.SessionToolFilter {
	return func(sessionID string, t agent.Tool) bool {
		if t == nil || !IsTool(t.Definition().Name) {
			return true
		}
		sid := strings.TrimSpace(sessionID)
		if store == nil || sid == "" {
			return false
		}
		sum, err := store.Get(context.Background(), sid)
		return err == nil && isSideChatSummary(sum)
	}
}

// Config 汇集宿主向原生侧边聊天模块注入的存储、控制器与薄状态读取回调。
type Config struct {
	Store            *session.Store
	Turns            *turnctl.Controller
	App              *state.App
	Runtime          *state.Runtime
	Clock            func() time.Time
	IsEnabled        func() bool
	DefaultModel     func() string
	IsSideVisible    func(parentID, sideID string) bool
	IsParentPlanMode func(ctx context.Context, parentID string) bool
	PeerLiveStatuses collab.PeerLiveStatusesFunc
	OnSessionDeleted func(sessionID string)
}

// ReadMark 记录单个侧聊子会话上次确认送达的父会话消息水位与前缀摘要。
type ReadMark struct {
	ParentID   string `json:"parentId"`
	LastSeq    int    `json:"lastSeq"`
	LastCount  int    `json:"lastCount"`
	LastDigest string `json:"lastDigest,omitempty"`
}

// DeltaResult 描述一次主会话增量提取结果与待确认推进的新水位。
type DeltaResult struct {
	Text         string
	NextMark     ReadMark
	HasDelta     bool
	Rewound      bool
	Truncated    bool
	OmittedCount int
}

// ScanRequest 描述 read_main_chat 的分页只读扫描与子串过滤参数。
type ScanRequest struct {
	Start    string `json:"start,omitempty"`
	Offset   int    `json:"offset,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	MaxChars int    `json:"maxChars,omitempty"`
	Query    string `json:"query,omitempty"`
}

// DispatchDetails 序列化写入 dispatch_task 的 ToolOutput.Details，直接匿名嵌入 SideChatDispatchItem 消除字段重复手抄。
type DispatchDetails struct {
	collabdata.SideChatDispatchItem
	Mode  string                          `json:"mode,omitempty"`
	Peers []collabdata.SideChatPeerOption `json:"peers,omitempty"`
}

type cancelNote struct {
	text string
	gen  uint64
}

// Module 承载 plume.side-chat 的 4 个原生工具、三阶段循环钩子与无 KV 侧聊状态协调（零 sync.Mutex）。
type Module struct {
	svc               *collab.Service
	cfg               Config
	marks             sync.Map
	pendingMarks      sync.Map
	parentCancelNotes sync.Map
	pendingCancelGen  sync.Map
	cancelNoteSeq     atomic.Uint64
	changes           changeTracker
	dispatches        dispatchStore
	spawnedBySide     sync.Map
	unreadBySide      sync.Map
	listeners         sync.Map
	listenerSeq       atomic.Uint64
}

// New 创建绑定到唯一 L3 原生协作服务 *collab.Service 的侧边聊天模块。
func New(svc *collab.Service, cfg Config) *Module {
	return &Module{
		svc: svc,
		cfg: cfg,
	}
}

func (m *Module) store() *session.Store {
	if m == nil {
		return nil
	}
	if m.cfg.Store != nil {
		return m.cfg.Store
	}
	if m.cfg.Runtime != nil && m.cfg.Runtime.Data != nil {
		return m.cfg.Runtime.Data.Store
	}
	if m.cfg.App != nil && m.cfg.App.RT != nil && m.cfg.App.RT.Data != nil {
		return m.cfg.App.RT.Data.Store
	}
	return nil
}

func (m *Module) now() time.Time {
	if m != nil && m.cfg.Clock != nil {
		return m.cfg.Clock()
	}
	return time.Now()
}

func (m *Module) isEnabled() bool {
	if m == nil || m.svc == nil || m.svc.IsModuleDisabled(ModuleID) {
		return false
	}
	return m.cfg.IsEnabled == nil || m.cfg.IsEnabled()
}

// Register 向 RolePolicyHost 原生隔离目录注册侧聊角色并向 agent.Registry 注册 4 工具与钩子，返回幂等解绑函数。
func (m *Module) Register(reg *agent.Registry) func() {
	if m == nil {
		return func() {}
	}
	if m.svc != nil && m.svc.RolePolicies() != nil {
		m.svc.RolePolicies().SetNativeDeclaredRoles(ModuleID, DeclaredRoles())
	}
	if reg != nil {
		for _, t := range m.Tools() {
			reg.RegisterPluginTool(ModuleID, t)
		}
		reg.RegisterPluginHook(ModuleID, m.Hook())
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if reg != nil {
				reg.RemovePluginTools(ModuleID)
				reg.RemovePluginHook(ModuleID, hookName)
			}
			if m.svc != nil && m.svc.RolePolicies() != nil {
				m.svc.RolePolicies().SetNativeDeclaredRoles(ModuleID, nil)
			}
		})
	}
}

// MarkSideRead 清除指定侧聊子会话的未读圆点标记。
func (m *Module) MarkSideRead(sideID string) {
	if m == nil {
		return
	}
	m.unreadBySide.Delete(strings.TrimSpace(sideID))
}

// IsSideUnread 报告指定侧聊子会话是否存在未读新回复。
func (m *Module) IsSideUnread(sideID string) bool {
	if m == nil {
		return false
	}
	raw, ok := m.unreadBySide.Load(strings.TrimSpace(sideID))
	unread, _ := raw.(bool)
	return ok && unread
}

// FindDispatch 按 taskID 或 callID 查找最新派单纯值快照。
func (m *Module) FindDispatch(taskID, callID string) (collabdata.SideChatDispatchItem, bool) {
	if m == nil {
		return collabdata.SideChatDispatchItem{}, false
	}
	rec, ok := m.dispatches.find(taskID, callID)
	return rec.Item, ok
}

// Subscribe 注册侧聊状态变更监听回调，返回幂等取消函数。
func (m *Module) Subscribe(fn func(parentID string)) func() {
	if m == nil || fn == nil {
		return func() {}
	}
	id := m.listenerSeq.Add(1)
	m.listeners.Store(id, fn)
	return func() {
		m.listeners.Delete(id)
	}
}

func (m *Module) notifyListeners(parentID string) {
	pid := strings.TrimSpace(parentID)
	m.listeners.Range(func(_, v any) bool {
		v.(func(string))(pid)
		return true
	})
}

func mustParseSchema(raw string) map[string]any {
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		panic("sidechat schema: " + err.Error())
	}
	return out
}

func isSideChatSummary(sum session.Summary) bool {
	return sum.IsChild() && strings.EqualFold(strings.TrimSpace(sum.Owner), ModuleID)
}
