package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent/compaction"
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
	Plugin      string          // 提出方命名空间：空表示核心，非空表示对应插件/内置工具集
	ToolInput   json.RawMessage // 当前工具调用原始/改写后入参，供外层审批护栏与 PermissionRequest 钩子核验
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
	CurrentToolInput  json.RawMessage // 当前正在执行的工具入参（含应用 UpdatedToolInput 后的最新值）
	UpdatedToolInput  json.RawMessage // PreToolUse 钩子改写后的工具入参（可选）
	approver          Approver
	alwaysStore       *AlwaysAllowStore
	alwaysMu          *sync.Mutex
	alwaysAllow       map[string]bool
	toolFilter        SessionToolFilter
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
	if len(req.ToolInput) == 0 && len(tc.CurrentToolInput) > 0 {
		req.ToolInput = append(json.RawMessage(nil), tc.CurrentToolInput...)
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

// InputAwareReadOnlyTool 由只读性取决于具体调用入参的工具按需实现（例如 lsp 区分查询与 rename、mcp_call 区分只读与写工具）。
type InputAwareReadOnlyTool interface {
	ReadOnlyForInput(input json.RawMessage) bool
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
	PromptHook   SessionPromptHook
	BeforeModel  func(ctx context.Context, history []llm.Message) []llm.Message
	BeforeTool   func(ctx context.Context, tc *ToolContext, call llm.Content) *ToolOutput
	AfterTool    func(ctx context.Context, tc *ToolContext, call llm.Content, out ToolOutput) ToolOutput
}

// Registry 保存已注册的工具与钩子，线程安全，支持按插件启停与按会话过滤。
type Registry struct {
	mu            sync.RWMutex
	order         []string
	tools         map[string]Tool
	toolPlugin    map[string]string
	hooks         []hookEntry
	pluginEnabled map[string]bool
}

func NewRegistry() *Registry {
	return &Registry{
		tools:         map[string]Tool{},
		toolPlugin:    map[string]string{},
		pluginEnabled: map[string]bool{},
	}
}

func (r *Registry) RegisterTool(t Tool) {
	r.RegisterPluginTool("", t)
}

// SyncPrefixedTools 原子替换所有指定前缀的已注册工具：先移除全部旧前缀工具，再按顺序注册新工具。
// prefix 为空时不执行删除，避免误清核心内置工具。
func (r *Registry) SyncPrefixedTools(prefix string, tools []Tool) {
	if r == nil || prefix == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tools == nil {
		r.tools = map[string]Tool{}
	}
	if r.toolPlugin == nil {
		r.toolPlugin = map[string]string{}
	}
	kept := make([]string, 0, len(r.order)+len(tools))
	for _, name := range r.order {
		if strings.HasPrefix(name, prefix) {
			delete(r.tools, name)
			delete(r.toolPlugin, name)
			continue
		}
		kept = append(kept, name)
	}
	r.order = kept
	for _, t := range tools {
		if t == nil {
			continue
		}
		name := t.Definition().Name
		if name == "" {
			continue
		}
		if _, exists := r.tools[name]; !exists {
			r.order = append(r.order, name)
		}
		r.tools[name] = t
		r.toolPlugin[name] = ""
	}
}

func (r *Registry) RegisterHook(h Hook) {
	r.RegisterPluginHook("", h)
}

// Definitions 返回经 4 组确定性规则排序后的工具定义列表，以保证多轮之间工具表顺序与前缀缓存稳定。
func (r *Registry) Definitions() []llm.ToolDefinition { return r.DefinitionsForSession("", true, nil) }

// DefinitionsFor 按顶层会话资格过滤并返回确定性排序后的工具定义列表（非顶层隐藏 TopLevelOnly 工具）。
func (r *Registry) DefinitionsFor(isTopLevel bool) []llm.ToolDefinition {
	return r.DefinitionsForSession("", isTopLevel, nil)
}

// ToolMetas 返回按当前确定性顺序排列的全部工具元数据，供系统提示词动态点名写文件与命令工具。
func (r *Registry) ToolMetas() []prompt.ToolMeta { return r.ToolMetasForSession("", true, nil) }

// ToolMetasFor 按顶层会话资格过滤并返回与 DefinitionsFor 顺序一致的工具元数据列表。
func (r *Registry) ToolMetasFor(isTopLevel bool) []prompt.ToolMeta {
	return r.ToolMetasForSession("", isTopLevel, nil)
}

func (r *Registry) Lookup(name string) (Tool, bool) {
	return r.LookupFor("", name, nil)
}

func (r *Registry) Hooks() []Hook {
	return r.enabledHooks()
}

func newApprovalID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "apr-" + hex.EncodeToString(b[:])
}

// buildContextBreakdownInput 按工具元数据与段落类别构造上下文多段估算输入，区分系统工具、MCP、子智能体与外部插件。
func buildContextBreakdownInput(prepared preparedStepContext, toolDefs []llm.ToolDefinition, measured int, now time.Time) compaction.BreakdownInput {
	secs := make([]compaction.SectionInput, 0, len(prepared.Sections))
	for _, s := range prepared.Sections {
		secs = append(secs, compaction.SectionInput{ID: s.ID, Category: s.Category, Text: s.Text})
	}
	metaByName := make(map[string]prompt.ToolMeta, len(prepared.ToolMetas))
	for _, m := range prepared.ToolMetas {
		metaByName[m.Name] = m
	}
	var builtinTools, mcpTools, subagentTools, pluginTools []llm.ToolDefinition
	for _, def := range toolDefs {
		m := metaByName[def.Name]
		switch {
		case m.Category == "mcp" || m.Plugin == "plume.mcp" || strings.HasPrefix(def.Name, "mcp__"):
			mcpTools = append(mcpTools, def)
		case m.Plugin == "plume.subagents":
			subagentTools = append(subagentTools, def)
		case !m.Builtin && m.Plugin != "" && !strings.HasPrefix(m.Plugin, "plume."):
			pluginTools = append(pluginTools, def)
		default:
			builtinTools = append(builtinTools, def)
		}
	}
	return compaction.BreakdownInput{
		Sections:      secs,
		MemoryFiles:   prepared.MemoryFiles,
		BuiltinTools:  builtinTools,
		MCPTools:      mcpTools,
		SubagentTools: subagentTools,
		PluginTools:   pluginTools,
		Messages:      prepared.Messages,
		MeasuredTot:   measured,
		Now:           now,
	}
}
