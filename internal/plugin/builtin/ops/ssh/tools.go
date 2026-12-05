// tools.go 实现 ssh_sessions 与 ssh_run 原生 Agent 工具及强制人工审批状态机（严禁被权限模式或自动批准绕过）。
package sshops

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/infra/redact"
)

type pendingApproval struct {
	req ApprovalRequest
	ch  chan ApprovalDecision
}

// ApprovalGate 管理 ssh_run 的强制人工审批队列，与 Agent 权限档（full/auto/ask）及 alwaysAllow 完全隔离。
type ApprovalGate struct {
	mu       sync.Mutex
	order    []string
	pending  map[string]*pendingApproval
	onChange func()
}

// NewApprovalGate 构造 ssh_run 强制审批状态机。
func NewApprovalGate(onChange func()) *ApprovalGate {
	return &ApprovalGate{
		pending:  map[string]*pendingApproval{},
		onChange: onChange,
	}
}

// SetOnChange 更新审批队列变更通知回调（用于触发 UI 重绘与活动栏红点角标刷新）。
func (g *ApprovalGate) SetOnChange(fn func()) {
	g.mu.Lock()
	g.onChange = fn
	g.mu.Unlock()
}

// Pending 返回按入队顺序排列的全部待批 ssh_run 请求副本。
func (g *ApprovalGate) Pending() []ApprovalRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]ApprovalRequest, 0, len(g.order))
	for _, id := range g.order {
		if item := g.pending[id]; item != nil {
			out = append(out, item.req)
		}
	}
	return out
}

// PendingCount 返回当前等待人工审批的 ssh_run 数量。
func (g *ApprovalGate) PendingCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.order)
}

// Request 提交一条强制审批单并阻塞等待人工决策或 ctx 取消。
func (g *ApprovalGate) Request(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error) {
	if req.ID == "" {
		req.ID = "sshapr-" + randomShortHex()
	}
	if req.CreatedAt == 0 {
		req.CreatedAt = time.Now().UnixMilli()
	}
	entry := &pendingApproval{req: req, ch: make(chan ApprovalDecision, 1)}

	g.mu.Lock()
	g.pending[req.ID] = entry
	g.order = append(g.order, req.ID)
	notify := g.onChange
	g.mu.Unlock()
	if notify != nil {
		notify()
	}

	defer func() {
		g.mu.Lock()
		_, existed := g.pending[req.ID]
		delete(g.pending, req.ID)
		g.order = slices.DeleteFunc(g.order, func(id string) bool { return id == req.ID })
		cb := g.onChange
		g.mu.Unlock()
		if existed && cb != nil {
			cb()
		}
	}()

	select {
	case dec := <-entry.ch:
		return dec, nil
	case <-ctx.Done():
		return ApprovalDecision{Approved: false, RejectReason: ctx.Err().Error()}, ctx.Err()
	}
}

// Resolve 由界面审批卡调用，提交人工批准（含可能修改后的命令）或拒绝决策。
func (g *ApprovalGate) Resolve(id string, dec ApprovalDecision) bool {
	g.mu.Lock()
	entry := g.pending[id]
	if entry == nil {
		g.mu.Unlock()
		return false
	}
	delete(g.pending, id)
	g.order = slices.DeleteFunc(g.order, func(cur string) bool { return cur == id })
	notify := g.onChange
	g.mu.Unlock()

	select {
	case entry.ch <- dec:
	default:
	}
	if notify != nil {
		notify()
	}
	return true
}

// DenyAll 在插件停用或重激活时拒绝所有滞留的审批请求，避免后台工具协程泄漏。
func (g *ApprovalGate) DenyAll(reason string) {
	g.denyMatching(func(*pendingApproval) bool { return true }, reason)
}

// DenyForTargetSession 在指定目标 SSH 会话断开或关闭标签时拒绝指向该会话的所有滞留审批单。
func (g *ApprovalGate) DenyForTargetSession(targetSessionID, reason string) int {
	sid := strings.TrimSpace(targetSessionID)
	if sid == "" {
		return 0
	}
	return g.denyMatching(func(e *pendingApproval) bool { return e.req.TargetSessionID == sid }, reason)
}

func (g *ApprovalGate) denyMatching(match func(*pendingApproval) bool, reason string) int {
	g.mu.Lock()
	var entries []*pendingApproval
	kept := make([]string, 0, len(g.order))
	for _, id := range g.order {
		e := g.pending[id]
		if e != nil && match(e) {
			entries = append(entries, e)
			delete(g.pending, id)
		} else if e != nil {
			kept = append(kept, id)
		}
	}
	g.order = kept
	notify := g.onChange
	g.mu.Unlock()

	for _, e := range entries {
		select {
		case e.ch <- ApprovalDecision{Approved: false, RejectReason: reason}:
		default:
		}
	}
	if len(entries) > 0 && notify != nil {
		notify()
	}
	return len(entries)
}

// NewSessionsTool 构造 ssh_sessions 只读工具：向 AI 运维助手暴露已连接会话与脱敏主机列表（绝不含密码）。
func NewSessionsTool(store *Store, pool *Pool) agent.Tool {
	return &sshSessionsTool{store: store, pool: pool}
}

type sshSessionsTool struct {
	store *Store
	pool  *Pool
}

func (t *sshSessionsTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolNameSessions,
		Description: "List active SSH terminal sessions and saved hosts (sanitized without passwords) so you can identify session_id before calling ssh_run.",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *sshSessionsTool) ReadOnly() bool { return true }

func (t *sshSessionsTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolNameSessions, Kind: prompt.ToolKindView, Plugin: PluginID, Builtin: true}
}

func (t *sshSessionsTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	payload := struct {
		ActiveSessions []SessionSnapshot `json:"activeSessions"`
		SavedHosts     []PublicHost      `json:"savedHosts"`
	}{}
	if t.pool != nil {
		payload.ActiveSessions = t.pool.ListSnapshots()
	}
	if t.store != nil {
		payload.SavedHosts = t.store.ListPublic("", "")
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	return agent.ToolOutput{
		Content: string(raw),
		Summary: fmt.Sprintf("%d active SSH sessions, %d hosts", len(payload.ActiveSessions), len(payload.SavedHosts)),
	}
}

// NewRunTool 构造 ssh_run 强制审批远端执行工具。
func NewRunTool(store *Store, pool *Pool, gate *ApprovalGate) agent.Tool {
	return &sshRunTool{store: store, pool: pool, gate: gate, outputLimit: DefaultExecOutputLimit}
}

type sshRunTool struct {
	store       *Store
	pool        *Pool
	gate        *ApprovalGate
	outputLimit int
}

type sshRunArgs struct {
	SessionID  string `json:"session_id"`
	Command    string `json:"command"`
	TimeoutSec int    `json:"timeout_sec"`
}

func (t *sshRunTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolNameRun,
		Description: "Run a single shell command on an active SSH session. Every invocation ALWAYS requires explicit human approval regardless of permission mode; the operator may edit the command before approving. Never automatically retry if outcome is unknown (timeout, disconnect, or truncated output).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":  map[string]any{"type": "string", "description": "Active SSH session ID returned by ssh_sessions"},
				"command":     map[string]any{"type": "string", "description": "Shell command to propose for remote execution"},
				"timeout_sec": map[string]any{"type": "integer", "description": "Optional timeout in seconds (1-300, default 60)"},
			},
			"required": []string{"session_id", "command"},
		},
	}
}

func (t *sshRunTool) ReadOnly() bool { return false }

func (t *sshRunTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolNameRun, Kind: prompt.ToolKindCommand, Plugin: PluginID, Builtin: true}
}

func (t *sshRunTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args sshRunArgs
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "invalid ssh_run arguments: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	sid := strings.TrimSpace(args.SessionID)
	proposedCmd := strings.TrimSpace(args.Command)
	if sid == "" || proposedCmd == "" {
		return agent.ToolOutput{Content: "session_id and command are required", IsError: true, SkipRepetition: true}
	}
	if t.pool == nil || t.gate == nil {
		return agent.ToolOutput{Content: ErrApprovalUnavailable.Error(), IsError: true, Status: "denied"}
	}

	ls, ok := t.pool.Get(sid)
	if !ok {
		return agent.ToolOutput{Content: fmt.Sprintf("SSH session %q is not connected", sid), IsError: true}
	}
	beforeSnap := ls.Snapshot()
	if !beforeSnap.Connected {
		return agent.ToolOutput{Content: fmt.Sprintf("SSH session %q is disconnected", sid), IsError: true}
	}

	chatSID := ""
	if tc != nil {
		chatSID = tc.SessionID
	}

	// 强制人工审批：彻底无视 tc.Permission（含 PermissionFull/PermissionAuto）与 alwaysAllow，每条必经 ApprovalGate。
	dec, err := t.gate.Request(ctx, ApprovalRequest{
		SessionID:       chatSID,
		TargetSessionID: beforeSnap.SessionID,
		HostID:          beforeSnap.HostID,
		HostName:        beforeSnap.Name,
		User:            beforeSnap.User,
		Addr:            beforeSnap.Addr,
		Fingerprint:     beforeSnap.Fingerprint,
		Command:         proposedCmd,
	})
	if err != nil {
		return agent.ToolOutput{Content: "ssh_run approval canceled: " + err.Error(), IsError: true, Status: "stopped"}
	}
	if !dec.Approved {
		reason := strings.TrimSpace(dec.RejectReason)
		if reason == "" {
			reason = "操作员已拒绝执行该远程命令"
		}
		return agent.ToolOutput{Content: reason, IsError: true, Status: "denied", Summary: "ssh_run denied"}
	}

	actualCmd := strings.TrimSpace(dec.EditedCommand)
	if actualCmd == "" {
		actualCmd = proposedCmd
	}

	// 批准后、发往远端前再次核验目标会话与主机身份及指纹，防止审批期间目标被偷换或配置变更。
	if vErr := verifyApprovedTarget(t.store, t.pool, beforeSnap); vErr != nil {
		return agent.ToolOutput{
			Content: fmt.Sprintf("发前二次核验失败，已中止执行：%v", vErr),
			IsError: true,
			Status:  "denied",
			Summary: "ssh_run identity mismatch",
		}
	}

	timeout := DefaultExecTimeout
	if args.TimeoutSec > 0 {
		timeout = time.Duration(min(300, args.TimeoutSec)) * time.Second
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	outcome := ls.Exec(execCtx, actualCmd, t.outputLimit)
	return formatRunToolOutput(beforeSnap, proposedCmd, actualCmd, outcome)
}

func verifyApprovedTarget(store *Store, pool *Pool, snap SessionSnapshot) error {
	ls, ok := pool.Get(snap.SessionID)
	if !ok {
		return fmt.Errorf("%w: session %s gone", ErrIdentityChanged, snap.SessionID)
	}
	cur := ls.Snapshot()
	if !cur.Connected || cur.HostID != snap.HostID || cur.User != snap.User || cur.Addr != snap.Addr || cur.Fingerprint != snap.Fingerprint {
		return fmt.Errorf("%w: session identity or fingerprint changed", ErrIdentityChanged)
	}
	if store != nil {
		pub, exists := store.GetPublic(snap.HostID)
		if !exists {
			return fmt.Errorf("%w: host removed from store", ErrIdentityChanged)
		}
		storeAddr := pub.Endpoint()
		if pub.User != snap.User || storeAddr != snap.Addr {
			return fmt.Errorf("%w: host credentials target changed", ErrIdentityChanged)
		}
		if snap.Fingerprint != "" && pub.Fingerprint != snap.Fingerprint {
			return fmt.Errorf("%w: known host fingerprint changed", ErrIdentityChanged)
		}
	}
	return nil
}

func formatRunToolOutput(snap SessionSnapshot, proposedCmd, actualCmd string, out ExecOutcome) agent.ToolOutput {
	var b strings.Builder
	fmt.Fprintf(&b, "Host: %s (%s@%s)\n", snap.Name, snap.User, snap.Addr)
	if actualCmd != proposedCmd {
		fmt.Fprintf(&b, "Original proposed command: %s\n", redact.Text(proposedCmd))
		fmt.Fprintf(&b, "Actual executed command (edited by operator): %s\n", redact.Text(actualCmd))
	} else {
		fmt.Fprintf(&b, "Executed command: %s\n", redact.Text(actualCmd))
	}

	if out.Unknown {
		fmt.Fprintf(&b, "Status: UNKNOWN (%s) — 远端执行结果未知（命令可能仍在运行或已部分生效），严禁自动重试，请先向操作员确认或检查远端状态。\n", out.UnknownWhy)
		if out.Err != nil {
			fmt.Fprintf(&b, "Error: %s\n", redact.Text(out.Err.Error()))
		}
		if out.Output != "" {
			fmt.Fprintf(&b, "Captured output (may be incomplete):\n%s\n", out.Output)
		}
		return agent.ToolOutput{
			Content: b.String(),
			IsError: true,
			Status:  "unknown",
			Summary: fmt.Sprintf("ssh_run unknown (%s)", out.UnknownWhy),
		}
	}

	fmt.Fprintf(&b, "Exit code: %d (duration: %dms)\n", out.ExitCode, out.DurationMS)
	if out.Output != "" {
		fmt.Fprintf(&b, "Output:\n%s\n", out.Output)
	}
	isErr := out.ExitCode != 0 || out.Err != nil
	return agent.ToolOutput{
		Content: b.String(),
		IsError: isErr,
		Summary: fmt.Sprintf("%s: exit %d", snap.Name, out.ExitCode),
	}
}
