// Package capimpl 实装外部插件第一档受控宿主能力网关（设置/KV/会话 KV、隔离密钥、工作区 CAS、临时区/产物、沙箱命令、审批与抗 SSRF 网络代理）。
// router.go 定义 Config、Router 装配入口、活跃 ToolContext 调用表、扩展处理器注册与能力分发路由。
package capimpl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/infra/storage/vault"
	"plume/internal/plugin/host/capgate"
)

const defaultMaxFetchBytes int64 = 4 * 1024 * 1024

// Config 配置第一档宿主能力网关的数据目录、隔离密钥库、可选 HTTP 客户端与单次响应体体积上限。
type Config struct {
	// DataDir 为 Plume 应用数据根目录（用于 plugin-data/<pluginID> 原子落盘与 DataDir 写保护判定）。
	DataDir string
	// Vault 为可选的插件隔离密钥库；为 nil 时调用 secrets.* 返回 CodeUnsupported。
	Vault *vault.Vault
	// HTTPClient 为可选的受控 HTTP 客户端（供测试注入）；为 nil 时使用内置抗 SSRF / 抗 DNS 重绑定客户端。
	HTTPClient *http.Client
	// MaxFetchBytes 为 net.fetch 单次响应体最大字节数；<= 0 时默认为 4 MiB。
	MaxFetchBytes int64
	// OnStateChanged 在 settings / store / session_store 写入或删除成功落盘后触发，供外层同步 state.sync。
	OnStateChanged func(pluginID, scope, sessionID, key string)
}

// Router 实现 capgate.Router，把经宿主鉴权后的插件 capability.request 分发至本体安全原语。
type Router struct {
	dataDir        string
	vault          *vault.Vault
	httpClient     *http.Client
	maxFetchBytes  int64
	onStateChanged func(pluginID, scope, sessionID, key string)

	callsMu sync.RWMutex
	calls   map[string]*agent.ToolContext

	extraMu sync.RWMutex
	extras  map[pluginapi.Capability]capgate.Handler

	storeLocksMu sync.Mutex
	storeLocks   map[string]*sync.Mutex

	fileLocksMu sync.Mutex
	fileLocks   map[string]*sync.Mutex
}

var _ capgate.Router = (*Router)(nil)

// New 构造第一档宿主能力网关路由器。
func New(cfg Config) *Router {
	maxBytes := cfg.MaxFetchBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxFetchBytes
	}
	return &Router{
		dataDir:        strings.TrimSpace(cfg.DataDir),
		vault:          cfg.Vault,
		httpClient:     cfg.HTTPClient,
		maxFetchBytes:  maxBytes,
		onStateChanged: cfg.OnStateChanged,
		calls:          make(map[string]*agent.ToolContext),
		extras:         make(map[pluginapi.Capability]capgate.Handler),
		storeLocks:     make(map[string]*sync.Mutex),
		fileLocks:      make(map[string]*sync.Mutex),
	}
}

// BindCall 将活跃工具调用的 *agent.ToolContext 绑定到指定 callID（并发安全，供 agentbridge 在工具执行期登记）。
func (r *Router) BindCall(callID string, tc *agent.ToolContext) {
	if r == nil || strings.TrimSpace(callID) == "" {
		return
	}
	r.callsMu.Lock()
	if tc == nil {
		delete(r.calls, callID)
	} else {
		r.calls[callID] = tc
	}
	r.callsMu.Unlock()
}

// UnbindCall 解除指定 callID 的工具调用上下文绑定（并发安全）。
func (r *Router) UnbindCall(callID string) {
	if r == nil || strings.TrimSpace(callID) == "" {
		return
	}
	r.callsMu.Lock()
	delete(r.calls, callID)
	r.callsMu.Unlock()
}

// LookupCall 按 callID 查询当前活跃的 *agent.ToolContext（并发安全）。
func (r *Router) LookupCall(callID string) (*agent.ToolContext, bool) {
	if r == nil || strings.TrimSpace(callID) == "" {
		return nil, false
	}
	r.callsMu.RLock()
	tc, ok := r.calls[callID]
	r.callsMu.RUnlock()
	return tc, ok && tc != nil
}

// RegisterExtra 注册扩展能力处理器（预留给后续阶段挂载 sessions.*、model.*、media.* 等能力，无需改动本包文件）。
func (r *Router) RegisterExtra(cap pluginapi.Capability, h capgate.Handler) {
	if r == nil || cap == "" {
		return
	}
	r.extraMu.Lock()
	if h == nil {
		delete(r.extras, cap)
	} else {
		r.extras[cap] = h
	}
	r.extraMu.Unlock()
}

// Invoke 将单次能力调用分发给已注册扩展处理器或第一档内置能力实装。
func (r *Router) Invoke(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if r == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "capability router is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := contextError(ctx); err != nil {
		return nil, err
	}

	r.extraMu.RLock()
	extra := r.extras[req.Capability]
	r.extraMu.RUnlock()
	if extra != nil {
		return extra(ctx, req)
	}

	switch req.Capability {
	case pluginapi.CapSettingsRead, pluginapi.CapSettingsWrite:
		return r.handleSettings(ctx, req)
	case pluginapi.CapStoreRead, pluginapi.CapStoreWrite:
		return r.handleStore(ctx, req)
	case pluginapi.CapSessionStoreRead, pluginapi.CapSessionStoreWrite:
		return r.handleSessionStore(ctx, req)
	case pluginapi.CapSecretsSeal:
		return r.handleSecretsSeal(ctx, req)
	case pluginapi.CapSecretsUnseal:
		return r.handleSecretsUnseal(ctx, req)
	case pluginapi.CapWorkspaceRead:
		return r.handleWorkspaceRead(ctx, req)
	case pluginapi.CapWorkspaceFileLock:
		return r.handleWorkspaceFileReadLock(ctx, req)
	case pluginapi.CapWorkspaceFileWrite, pluginapi.CapWorkspaceWrite:
		return r.handleWorkspaceFileCommit(ctx, req)
	case pluginapi.CapScratchWrite:
		return r.handleScratchWrite(ctx, req)
	case pluginapi.CapArtifactSpill:
		return r.handleArtifactSpill(ctx, req)
	case pluginapi.CapProcessExec:
		return r.handleProcessExec(ctx, req, false)
	case pluginapi.CapProcessEscalate:
		return r.handleProcessExec(ctx, req, true)
	case pluginapi.CapApprovalRequest, pluginapi.CapApprovalAskLayer:
		return r.handleApprovalRequest(ctx, req)
	case pluginapi.CapHumanRequest:
		return r.handleHumanRequest(ctx, req)
	case pluginapi.CapNetFetch:
		return r.handleNetFetch(ctx, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, fmt.Sprintf("unsupported capability %q", req.Capability))
	}
}

func (r *Router) lockStore(key string) func() {
	return lockByKey(&r.storeLocksMu, r.storeLocks, key)
}

func (r *Router) lockFile(key string) func() {
	return lockByKey(&r.fileLocksMu, r.fileLocks, key)
}

func lockByKey(mu *sync.Mutex, table map[string]*sync.Mutex, key string) func() {
	mu.Lock()
	entry, ok := table[key]
	if !ok {
		entry = &sync.Mutex{}
		table[key] = entry
	}
	mu.Unlock()
	entry.Lock()
	return entry.Unlock
}

func marshalJSON(v any) (json.RawMessage, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode capability response")
	}
	return json.RawMessage(b), nil
}

func decodePayload(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid capability payload: "+err.Error())
	}
	return nil
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability call deadline exceeded")
	}
	return pluginapi.NewError(pluginapi.CodeCancelled, "capability call cancelled")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
