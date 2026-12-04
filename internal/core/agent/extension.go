package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
)

// PermissionMode 控制工具执行与命令沙箱的审批档位。
type PermissionMode string

const (
	PermissionAsk  PermissionMode = "ask"  // 请求批准：改文件与非只读命令均询问，命令跑只读沙箱
	PermissionAuto PermissionMode = "auto" // 帮我批准：风险操作与越界/提权询问，命令跑工作区写沙箱
	PermissionFull PermissionMode = "full" // 完全访问：不进沙箱，仅保护 Plume 数据目录与密钥
)

// NormalizePermissionMode 把未知取值回落到默认档「帮我批准」。
func NormalizePermissionMode(mode PermissionMode) PermissionMode {
	switch mode {
	case PermissionAsk, PermissionAuto, PermissionFull:
		return mode
	default:
		return PermissionAuto
	}
}

// ApprovalDecision 是人在审批卡上的回应。
type ApprovalDecision string

const (
	DecisionDeny        ApprovalDecision = "deny"
	DecisionAllowOnce   ApprovalDecision = "allow_once"
	DecisionAlwaysAllow ApprovalDecision = "always_allow"
)

// ApprovalRequest 描述一张需要人工确认的审批卡内容。
type ApprovalRequest struct {
	ID          string
	CallID      string
	SessionID   string
	ToolName    string
	Title       string
	Summary     string
	Reason      string
	Detail      string
	DiffPath    string
	DiffOld     string
	DiffNew     string
	Subject     string
	Plugin      string // 提出方命名空间：空表示核心，非空表示对应插件/内置工具集
	AllowAlways bool
}

// Approver 由宿主界面实现：阻塞等待人在审批卡上作答或 ctx 取消。
type Approver func(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error)

// ToolOutput 是单个工具执行完返回给循环的结果与展示元数据。
type ToolOutput struct {
	Content        string
	Images         []llm.Content
	IsError        bool
	Status         string // "stopped" | "denied" | ""
	Summary        string
	DiffPath       string
	DiffOld        string
	DiffNew        string
	Changes        *llm.FileChangeRef
	Details        json.RawMessage
	Terminate      string // "done" 表示工具要求立即静默结束本轮不再生成新正文
	SkipRepetition bool   // 参数缺失或 JSON 畸形导致跳过执行时置真，不计入重复死循环统计。
}

// ToolContext 为一次工具调用提供工作区边界、权限档、审批、资源路由与只读会话库访问。
type ToolContext struct {
	SessionID         string
	TurnID            string
	CallID            string
	IsTopLevel        bool
	Scope             workspace.Scope
	Permission        PermissionMode
	EffectiveReadOnly bool // 计划模式开启或继承自父会话时为 true，本体强拒写工具并锁死只读沙箱
	OnOutput          func(chunk string)
	Store             *session.Store
	Scratch           *scratch.Manager
	Artifacts         *scratch.ArtifactStore
	Resources         *resources.Router
	FileChanges       *filechanges.Manager
	BgJobs            *bgjobs.Manager
	Wakeups           *wakeups.Manager
	Diagnostics       *diagnostics.Store
	HasTool           func(name string) bool
	HumanRequester    workflow.HumanRequester
	LaunchPlanSession workflow.PlanSessionLauncher
	OnPlanApproved    func(enableAuto bool)
	SoloToolCall      bool
	UpdatedToolInput  json.RawMessage // PreToolUse 钩子改写后的工具入参（可选）
	approver          Approver
	alwaysStore       *AlwaysAllowStore
	alwaysMu          *sync.Mutex
	alwaysAllow       map[string]bool
	observer          diagnostics.Observer
}

// AskHuman 通过 30 分钟非审批通道向用户发问或提交计划，不经权限模式、alwaysAllow 与审批钩子。
func (tc *ToolContext) AskHuman(ctx context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
	if tc == nil || tc.HumanRequester == nil {
		return workflow.HumanResponse{}, fmt.Errorf("human request channel unavailable")
	}
	if req.ID == "" {
		req.ID = newApprovalID()
	}
	if req.SessionID == "" {
		req.SessionID = tc.SessionID
	}
	if req.CallID == "" {
		req.CallID = tc.CallID
	}
	return tc.HumanRequester(ctx, req)
}

// EmitOutput 向界面推送工具执行期间的增量输出。
func (tc *ToolContext) EmitOutput(chunk string) {
	if tc != nil && tc.OnOutput != nil && chunk != "" {
		tc.OnOutput(chunk)
	}
}

// Approve 请求人工审批；命中本机永久授权或本次会话已记住的「以后不再问」且允许跳过时直接放行。
func (tc *ToolContext) Approve(ctx context.Context, req ApprovalRequest) (bool, error) {
	if req.ID == "" {
		req.ID = newApprovalID()
	}
	if req.SessionID == "" {
		req.SessionID = tc.SessionID
	}
	if req.CallID == "" {
		req.CallID = tc.CallID
	}
	if req.AllowAlways && req.Subject != "" {
		grant := AlwaysAllowGrant{Subject: req.Subject, Plugin: req.Plugin}
		memKey := req.Plugin + "\x00" + req.Subject
		if tc.alwaysStore != nil {
			if tc.alwaysStore.Has(grant) {
				return true, nil
			}
		} else if tc.alwaysMu != nil {
			tc.alwaysMu.Lock()
			ok := tc.alwaysAllow[memKey]
			tc.alwaysMu.Unlock()
			if ok {
				return true, nil
			}
		}
	}
	if tc.approver == nil {
		observeApproval(tc, req, false, nil)
		return false, nil
	}
	dec, err := tc.approver(ctx, req)
	if err != nil {
		observeApproval(tc, req, false, err)
		return false, err
	}
	switch dec {
	case DecisionAlwaysAllow:
		if req.AllowAlways && req.Subject != "" {
			grant := AlwaysAllowGrant{Subject: req.Subject, Plugin: req.Plugin}
			memKey := req.Plugin + "\x00" + req.Subject
			if tc.alwaysStore != nil {
				// 落盘失败不阻断本次已由人批准的执行；内存名单已更新。
				_ = tc.alwaysStore.Grant(grant)
			} else if tc.alwaysMu != nil {
				tc.alwaysMu.Lock()
				tc.alwaysAllow[memKey] = true
				tc.alwaysMu.Unlock()
			}
		}
		observeApproval(tc, req, true, nil)
		return true, nil
	case DecisionAllowOnce:
		observeApproval(tc, req, true, nil)
		return true, nil
	default:
		observeApproval(tc, req, false, nil)
		return false, nil
	}
}

// ToolMetadataProvider 由工具按需实现，声明所属插件、内置身份与行为类别，用于确定性工具排序与提示词点名。
type ToolMetadataProvider interface {
	Meta() prompt.ToolMeta
}

// TopLevelOnlyTool 由仅允许顶层会话（非子会话、非侧聊独立会话）暴露的工具实现。
type TopLevelOnlyTool interface {
	TopLevelOnly() bool
}

// Tool 是内置或未来扩展工具统一实现的 Go 接口。
type Tool interface {
	Definition() llm.ToolDefinition
	// ReadOnly 为真时，相邻的只读工具调用会在循环中自动并发执行。
	ReadOnly() bool
	Execute(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput
}

// Hook 是内置包与未来插件挂载到循环各阶段的内部钩子接口。
type Hook struct {
	Name         string
	SystemPrompt func(cwd string, extraRoots []string) string
	BeforeModel  func(ctx context.Context, history []llm.Message) []llm.Message
	BeforeTool   func(ctx context.Context, tc *ToolContext, call llm.Content) *ToolOutput
	AfterTool    func(ctx context.Context, tc *ToolContext, call llm.Content, out ToolOutput) ToolOutput
}

// Registry 保存已注册的工具与钩子，线程安全。
type Registry struct {
	mu    sync.RWMutex
	order []string
	tools map[string]Tool
	hooks []Hook
}

func NewRegistry() *Registry {
	return &Registry{tools: map[string]Tool{}}
}

func (r *Registry) RegisterTool(t Tool) {
	if t == nil {
		return
	}
	name := t.Definition().Name
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[name]; !exists {
		r.order = append(r.order, name)
	}
	r.tools[name] = t
}

func (r *Registry) RegisterHook(h Hook) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hooks = append(r.hooks, h)
}

// Definitions 返回经 4 组确定性规则排序后的工具定义列表，以保证多轮之间工具表顺序与前缀缓存稳定。
func (r *Registry) Definitions() []llm.ToolDefinition { return r.DefinitionsFor(true) }

// DefinitionsFor 按顶层会话资格过滤并返回确定性排序后的工具定义列表（非顶层隐藏 TopLevelOnly 工具）。
func (r *Registry) DefinitionsFor(isTopLevel bool) []llm.ToolDefinition {
	sorted, _ := r.sortedFiltered(isTopLevel)
	return sorted
}

// ToolMetas 返回按当前确定性顺序排列的全部工具元数据，供系统提示词动态点名写文件与命令工具。
func (r *Registry) ToolMetas() []prompt.ToolMeta { return r.ToolMetasFor(true) }

// ToolMetasFor 按顶层会话资格过滤并返回与 DefinitionsFor 顺序一致的工具元数据列表。
func (r *Registry) ToolMetasFor(isTopLevel bool) []prompt.ToolMeta {
	sorted, metas := r.sortedFiltered(isTopLevel)
	out := make([]prompt.ToolMeta, 0, len(sorted))
	for _, d := range sorted {
		out = append(out, metas[d.Name])
	}
	return out
}

func (r *Registry) sortedFiltered(isTopLevel bool) ([]llm.ToolDefinition, map[string]prompt.ToolMeta) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	defs := make([]llm.ToolDefinition, 0, len(r.order))
	metas := make(map[string]prompt.ToolMeta, len(r.order))
	for _, name := range r.order {
		t := r.tools[name]
		if !isTopLevel {
			if tl, ok := t.(TopLevelOnlyTool); ok && tl.TopLevelOnly() {
				continue
			}
		}
		def := t.Definition()
		defs = append(defs, def)
		m := prompt.ToolMeta{Name: def.Name}
		if mp, ok := t.(ToolMetadataProvider); ok {
			m = mp.Meta()
			if m.Name == "" {
				m.Name = def.Name
			}
		}
		metas[def.Name] = m
	}
	return prompt.SortTools(defs, metas), metas
}

func (r *Registry) Lookup(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

func (r *Registry) Hooks() []Hook {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Hook, len(r.hooks))
	copy(out, r.hooks)
	return out
}

func newApprovalID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "apr-" + hex.EncodeToString(b[:])
}

// DeliveryBus 返回 Agent 内置的统一投递总线，供宿主协调插话、排队与可抢占后台空闲作业。
func (a *Agent) DeliveryBus() *delivery.Bus {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	if a.deliveryBus == nil {
		a.deliveryBus = delivery.NewBus()
	}
	return a.deliveryBus
}

// SetAlwaysAllowStore 注入本机持久化永久授权存储，供工具审批与设置页撤销实时共享。
func (a *Agent) SetAlwaysAllowStore(s *AlwaysAllowStore) {
	a.alwaysMu.Lock()
	a.alwaysStore = s
	a.alwaysMu.Unlock()
}

// SetPresetStore 注入本机身份与准则预设存储，供每轮对话首句锁定与子/分叉会话继承。
func (a *Agent) SetPresetStore(s *prompt.PresetStore) {
	a.alwaysMu.Lock()
	a.presets = s
	a.alwaysMu.Unlock()
}

// Registry 返回当前 Agent 挂载的工具与钩子注册表。
func (a *Agent) Registry() *Registry {
	return a.registry
}

// SetScratchManager 注入会话临时目录管理器，自动装配 artifact:// 与 scratch:// 只读资源路由供 read 与 FreshView 使用。
func (a *Agent) SetScratchManager(mgr *scratch.Manager) {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	a.scratchMgr = mgr
	if mgr == nil {
		a.resources = nil
		return
	}
	router := resources.NewRouter()
	// 内置 artifact:// 与 scratch:// scheme 固定合法且唯一，注册不会冲突。
	_ = router.Register(resources.NewArtifactHandler(mgr.Artifacts()))
	_ = router.Register(resources.NewScratchHandler(mgr))
	a.resources = router
}

func (a *Agent) artifactStore() *scratch.ArtifactStore {
	a.alwaysMu.Lock()
	mgr := a.scratchMgr
	a.alwaysMu.Unlock()
	if mgr == nil {
		return nil
	}
	return mgr.Artifacts()
}

func (a *Agent) resourceRouter() *resources.Router {
	a.alwaysMu.Lock()
	r := a.resources
	a.alwaysMu.Unlock()
	return r
}

// ResourceRouter 返回当前 Agent 持有的统一 scheme:// 资源路由器，供扩展包注册 skill:// 与 mcp:// 只读处理器。
func (a *Agent) ResourceRouter() *resources.Router {
	return a.resourceRouter()
}
