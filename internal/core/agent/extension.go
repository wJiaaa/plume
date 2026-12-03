package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"

	"plume/internal/core/llm"
	"plume/internal/core/workspace"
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
	AllowAlways bool
}

// Approver 由宿主界面实现：阻塞等待人在审批卡上作答或 ctx 取消。
type Approver func(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error)

// ToolOutput 是单个工具执行完返回给循环的结果与展示元数据。
type ToolOutput struct {
	Content  string
	Images   []llm.Content
	IsError  bool
	Status   string // "stopped" | "denied" | ""
	Summary  string
	DiffPath string
	DiffOld  string
	DiffNew  string
}

// ToolContext 为一次工具调用提供工作区边界、权限档、审批与实时输出回调。
type ToolContext struct {
	SessionID   string
	CallID      string
	Scope       workspace.Scope
	Permission  PermissionMode
	OnOutput    func(chunk string)
	approver    Approver
	alwaysStore *AlwaysAllowStore
	alwaysMu    *sync.Mutex
	alwaysAllow map[string]bool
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
		if tc.alwaysStore != nil {
			if tc.alwaysStore.Has(AlwaysAllowGrant{Subject: req.Subject}) {
				return true, nil
			}
		} else if tc.alwaysMu != nil {
			tc.alwaysMu.Lock()
			ok := tc.alwaysAllow[req.Subject]
			tc.alwaysMu.Unlock()
			if ok {
				return true, nil
			}
		}
	}
	if tc.approver == nil {
		return false, nil
	}
	dec, err := tc.approver(ctx, req)
	if err != nil {
		return false, err
	}
	switch dec {
	case DecisionAlwaysAllow:
		if req.AllowAlways && req.Subject != "" {
			if tc.alwaysStore != nil {
				// 落盘失败不阻断本次已由人批准的执行；内存名单已更新。
				_ = tc.alwaysStore.Grant(AlwaysAllowGrant{Subject: req.Subject})
			} else if tc.alwaysMu != nil {
				tc.alwaysMu.Lock()
				tc.alwaysAllow[req.Subject] = true
				tc.alwaysMu.Unlock()
			}
		}
		return true, nil
	case DecisionAllowOnce:
		return true, nil
	default:
		return false, nil
	}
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

func (r *Registry) Definitions() []llm.ToolDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	defs := make([]llm.ToolDefinition, 0, len(r.order))
	for _, name := range r.order {
		defs = append(defs, r.tools[name].Definition())
	}
	return defs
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
