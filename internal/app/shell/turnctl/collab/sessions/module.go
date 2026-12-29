// module.go 定义原生会话互通模块（plume.sessions）的注册、热开关过滤、6 个原生工具与状态检查命令。
package sessions

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
)

const (
	// ModuleID 是原生会话互通模块的唯一标识。
	ModuleID = "plume.sessions"

	// ToolListSessions 等常量定义 plume.sessions 的 6 个原生顶层会话工具名。
	ToolListSessions   = "list_sessions"
	ToolReadSession    = "read_session"
	ToolSendMessage    = "send_message"
	ToolSearchSessions = "search_sessions"
	ToolDetachSession  = "detach_session"
	ToolStopSession    = "stop_session"

	// CollabSectionID 等常量定义静态缓存安全上下文贡献键。
	CollabSectionID = "sessions.collab"
	OriginSectionID = "sessions.origin"
	RosterSectionID = "sessions.roster"

	// CmdInspectStatus 是 Cmd+K 检查会话互通状态的命令名。
	CmdInspectStatus = "sessions-inspect-status"

	// DefaultMaxChars 等常量对齐跨会话只读分页、回执保留与限流上限。
	DefaultMaxChars  = 12000
	MaxReadChars     = 100000
	FatesKept        = delivery.FatesKept
	PeerPairLRULimit = guard.PeerPairLRULimit

	contextHookOrder      = 30
	linkedRosterPageLimit = 200
	linkedRosterMaxPages  = 50
)

// Options 配置原生会话互通模块的热开关与语言读口。
type Options struct {
	Enabled func() bool
	Locale  func() string
}

// SendMessageDetails 序列化写入 send_message 的 ToolOutput.Details 供工具行与日志消费。
type SendMessageDetails struct {
	LetterID    string `json:"letterId"`
	FromSession string `json:"fromSession"`
	ToSession   string `json:"toSession"`
	ToLabel     string `json:"toLabel"`
	ToName      string `json:"toName,omitempty"`
	Preview     string `json:"preview,omitempty"`
	Body        string `json:"body,omitempty"`
	Fate        string `json:"fate"`
	Reason      string `json:"reason,omitempty"`
	StatusLabel string `json:"statusLabel,omitempty"`
	IsError     bool   `json:"isError,omitempty"`
	ErrorText   string `json:"errorText,omitempty"`
}

// Module 承载 plume.sessions 原生工具集、热开关过滤器与静态上下文钩子（零锁、直调 *collab.Service）。
type Module struct {
	svc     *collab.Service
	opts    Options
	enabled atomic.Bool
}

// New 构造原生会话互通模块；默认启用，热开关优先读取 opts.Enabled。
func New(svc *collab.Service, opts Options) *Module {
	m := &Module{svc: svc, opts: opts}
	m.enabled.Store(true)
	return m
}

// Enabled 报告会话互通模块当前是否处于热启用态且未被协作服务热停用。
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

// IsToolName 报告 toolName 是否属于 plume.sessions 提供的 6 个原生工具之一。
func IsToolName(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case ToolListSessions, ToolReadSession, ToolSendMessage,
		ToolSearchSessions, ToolDetachSession, ToolStopSession:
		return true
	default:
		return false
	}
}

// IsToolVisible 返回工具在当前热开关下是否对模型可见。
func (m *Module) IsToolVisible(toolName string) bool {
	if IsToolName(toolName) {
		return m.Enabled()
	}
	return true
}

// ToolFilter 返回接入 agent.Kernel 的会话工具过滤器，在关闭 plume.sessions 偏好后即刻隐藏 6 个工具。
func (m *Module) ToolFilter() agent.SessionToolFilter {
	return func(_ string, t agent.Tool) bool {
		if t == nil {
			return true
		}
		return m.IsToolVisible(t.Definition().Name)
	}
}

// Tools 返回 6 个直调 *collab.Service 的原生顶层会话 agent.Tool。
func (m *Module) Tools() []agent.Tool {
	return []agent.Tool{
		newNativeTool(
			ToolListSessions, prompt.ToolKindList, true,
			"List visible peer top-level sessions (same project, same Git repository/worktree, or linked spawn group) with address `name [ref]`, status, and current todo step.",
			listSchema, m.execListSessions,
		),
		newNativeTool(
			ToolReadSession, prompt.ToolKindView, true,
			"Read another visible session's transcript without interrupting it (paginated, default 12000 chars/page, optional keyword query).",
			readSchema, m.execReadSession,
		),
		newNativeTool(
			ToolSendMessage, "", false,
			"Send a one-way message to another visible top-level session and immediately return a delivery receipt.",
			sendSchema, m.execSendMessage,
		),
		newNativeTool(
			ToolSearchSessions, prompt.ToolKindSearch, true,
			"Search recent history across visible peer sessions (up to 30 sessions, 20 sanitized hits) without interrupting them.",
			searchSchema, m.execSearchSessions,
		),
		newNativeTool(
			ToolDetachSession, "", false,
			"Detach an isolated-worktree AI-spawned session from its direct origin (clearing spawnedFrom while preserving forkedFrom).",
			detachSchema, m.execDetachSession,
		),
		newNativeTool(
			ToolStopSession, "", false,
			"Stop a running direct spawned session (refused if waiting for human approval or if the active turnId changed).",
			stopSchema, m.execStopSession,
		),
	}
}

// Hook 返回静态缓存安全的 model.context 钩子（按需注入 COLLAB / ORIGIN / ROSTER，严禁携带动态运行态）。
func (m *Module) Hook() agent.Hook {
	return agent.Hook{
		Name:                  ModuleID,
		PluginID:              ModuleID,
		Origin:                "builtin",
		Order:                 contextHookOrder,
		TransformModelContext: m.transformModelContext,
	}
}

// Register 将 6 个原生工具与静态上下文钩子注册至 agent.Registry，返回幂等解绑闭包。
func (m *Module) Register(reg *agent.Registry) func() {
	if m == nil || reg == nil {
		return func() {}
	}
	for _, t := range m.Tools() {
		reg.RegisterPluginTool(ModuleID, t)
	}
	reg.RegisterPluginHook(ModuleID, m.Hook())
	var detached atomic.Bool
	return func() {
		if !detached.CompareAndSwap(false, true) {
			return
		}
		reg.RemovePluginTools(ModuleID)
		reg.RemovePluginHook(ModuleID, ModuleID)
	}
}

// Commands 返回会话互通模块向 Cmd+K 暴露的本地化命令清单。
func (m *Module) Commands() []collab.CommandDecl {
	if !m.Enabled() {
		return nil
	}
	msg := locales.In(m.currentLocale())
	return []collab.CommandDecl{
		{
			Name:        CmdInspectStatus,
			Title:       msg.SessionsCmdInspectTitle(),
			Description: msg.SessionsCmdInspectDesc(),
		},
	}
}

// ExecuteCommand 执行 sessions-inspect-status 状态检查命令。
func (m *Module) ExecuteCommand(ctx context.Context, req collab.CommandRequest) (collab.CommandResult, error) {
	if !m.Enabled() || strings.TrimSpace(req.Command) != CmdInspectStatus {
		return collab.CommandResult{}, nil
	}
	stats := m.svc.PeerStats()
	visibleTotal := 0
	linkedTotal := 0
	if sid := strings.TrimSpace(req.SessionID); sid != "" {
		if listResp, err := m.svc.PeerList(ctx, sid, collab.PeerListRequest{Limit: linkedRosterPageLimit}); err == nil {
			visibleTotal = max(listResp.Total, len(listResp.Items))
		}
		if linkedResp, err := m.fetchAllLinkedPeers(ctx, sid); err == nil {
			linkedTotal = len(linkedResp.Items)
		}
	}
	maxPairs := stats.MaxPairs
	if maxPairs <= 0 {
		maxPairs = PeerPairLRULimit
	}
	output := locales.In(m.currentLocale()).SessionsInspectSummary(
		visibleTotal, linkedTotal,
		stats.Total, FatesKept,
		stats.Queued, stats.Awaiting, stats.Held,
		stats.Delivered, stats.Replied, stats.Refused, stats.Undelivered,
		stats.ActivePairs, maxPairs,
	)
	raw, _ := json.Marshal(map[string]any{
		"visiblePeers": visibleTotal,
		"linkedPeers":  linkedTotal,
		"stats":        stats,
	})
	return collab.CommandResult{Handled: true, Output: output, Data: raw}, nil
}

func (m *Module) currentLocale() string {
	if m != nil && m.opts.Locale != nil {
		if loc := strings.TrimSpace(m.opts.Locale()); loc != "" {
			return loc
		}
	}
	return locales.ActiveLocale()
}

func (m *Module) execListSessions(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !m.Enabled() {
		return toolErr("session messaging module is disabled")
	}
	var args struct {
		Linked bool   `json:"linked"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
		Query  string `json:"query"`
	}
	if raw := bytes.TrimSpace(input); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &args); err != nil {
			return toolErr(fmt.Sprintf("invalid arguments: %v", err))
		}
	}
	req := collab.PeerListRequest{
		Linked: args.Linked,
		Offset: max(0, args.Offset),
		Limit:  args.Limit,
		Query:  strings.TrimSpace(args.Query),
	}
	resp, err := m.svc.PeerList(ctx, resolveSessionID(ctx, tc), req)
	if err != nil {
		return toolErr(err.Error())
	}
	content, summary := formatPeerListResult(req, resp)
	details, _ := json.Marshal(map[string]any{
		"linked":  req.Linked,
		"query":   req.Query,
		"total":   max(resp.Total, len(resp.Items)),
		"offset":  resp.Offset,
		"limit":   resp.Limit,
		"hasMore": resp.HasMore,
		"items":   resp.Items,
	})
	return agent.ToolOutput{Content: content, Summary: summary, Details: details}
}

func (m *Module) execReadSession(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !m.Enabled() {
		return toolErr("session messaging module is disabled")
	}
	var args struct {
		To       string `json:"to"`
		Start    string `json:"start"`
		Offset   int    `json:"offset"`
		Limit    int    `json:"limit"`
		MaxChars int    `json:"maxChars"`
		Query    string `json:"query"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.To) == "" {
		return toolErr("read_session requires a non-empty `to` target")
	}
	req := collab.PeerReadRequest{
		To:       strings.TrimSpace(args.To),
		Start:    strings.TrimSpace(args.Start),
		Offset:   max(0, args.Offset),
		Limit:    args.Limit,
		MaxChars: min(args.MaxChars, MaxReadChars),
		Query:    strings.TrimSpace(args.Query),
	}
	page, err := m.svc.PeerRead(ctx, resolveSessionID(ctx, tc), req)
	if err != nil {
		return toolErr(err.Error())
	}
	label := cmp.Or(strings.TrimSpace(page.Label), strings.TrimSpace(page.Title), strings.TrimSpace(page.SessionID), req.To)
	content := strings.TrimSpace(page.Formatted)
	if content == "" {
		content = fmt.Sprintf("Session: %s [%s] (%d/%d)", label, cmp.Or(page.SessionID, req.To), page.Returned, page.TotalMatched)
	}
	details, _ := json.Marshal(page)
	return agent.ToolOutput{
		Content: content,
		Summary: fmt.Sprintf("read_session %s (%d/%d)", label, page.Returned, page.TotalMatched),
		Details: details,
	}
}

func (m *Module) execSendMessage(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !m.Enabled() {
		return toolErr("session messaging module is disabled")
	}
	var args struct {
		To      string `json:"to"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return toolErr(fmt.Sprintf("invalid arguments: %v", err))
	}
	to := strings.TrimSpace(args.To)
	if to == "" || strings.TrimSpace(args.Message) == "" {
		return toolErr("send_message requires non-empty `to` and `message`")
	}
	callerSID := resolveSessionID(ctx, tc)
	loc := m.currentLocale()
	resp, err := m.svc.PeerSend(ctx, callerSID, ModuleID, collab.PeerSendRequest{To: to, Message: args.Message})
	if err != nil {
		det := buildSendMessageDetails(loc, SendMessageDetails{
			FromSession: callerSID,
			ToLabel:     to,
			Body:        args.Message,
			Fate:        "undelivered",
			IsError:     true,
			ErrorText:   err.Error(),
			Reason:      err.Error(),
		})
		raw, _ := json.Marshal(det)
		return agent.ToolOutput{Content: err.Error(), Summary: "send_message failed", Details: raw, IsError: true}
	}
	toLabel := cmp.Or(strings.TrimSpace(resp.ToLabel), strings.TrimSpace(resp.ToName), strings.TrimSpace(resp.ToSession), to)
	toAddr := cmp.Or(strings.TrimSpace(resp.ToAddress), formatPeerAddress(toLabel, resp.ToSession))
	det := buildSendMessageDetails(loc, SendMessageDetails{
		LetterID:    resp.LetterID,
		FromSession: cmp.Or(resp.FromSession, callerSID),
		ToSession:   resp.ToSession,
		ToLabel:     toLabel,
		ToName:      resp.ToName,
		Preview:     resp.Preview,
		Body:        args.Message,
		Fate:        string(resp.Fate),
		Reason:      resp.Reason,
	})
	raw, _ := json.Marshal(det)
	content, summary := formatPeerSendResult(toAddr, det)
	return agent.ToolOutput{Content: content, Summary: summary, Details: raw}
}

func (m *Module) execSearchSessions(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !m.Enabled() {
		return toolErr("session messaging module is disabled")
	}
	var args struct {
		Query  string `json:"query"`
		Limit  int    `json:"limit"`
		Linked bool   `json:"linked"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return toolErr("search_sessions requires a non-empty `query`")
	}
	resp, err := m.svc.PeerSearch(ctx, resolveSessionID(ctx, tc), collab.PeerSearchRequest{
		Query:  strings.TrimSpace(args.Query),
		Limit:  args.Limit,
		Linked: args.Linked,
	})
	if err != nil {
		return toolErr(err.Error())
	}
	details, _ := json.Marshal(resp)
	content := formatPeerSearchResult(resp)
	return agent.ToolOutput{
		Content: content,
		Summary: fmt.Sprintf("search_sessions (%d hits)", len(resp.Hits)),
		Details: details,
	}
}

func (m *Module) execDetachSession(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !m.Enabled() {
		return toolErr("session messaging module is disabled")
	}
	var args struct {
		To string `json:"to"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.To) == "" {
		return toolErr(`detach_session requires a non-empty ` + "`to`" + ` target (or "self")`)
	}
	resp, err := m.svc.PeerDetach(ctx, resolveSessionID(ctx, tc), collab.PeerDetachRequest{To: strings.TrimSpace(args.To)})
	if err != nil {
		return toolErr(err.Error())
	}
	details, _ := json.Marshal(resp)
	targetAddr := cmp.Or(resp.Address, resp.SessionID, strings.TrimSpace(args.To))
	return agent.ToolOutput{
		Content: fmt.Sprintf("Detached %s from origin %s (forkedFrom preserved: %v).", targetAddr, resp.DetachedFrom, resp.ForkedFromPreserved),
		Summary: fmt.Sprintf("detached %s", targetAddr),
		Details: details,
	}
}

func (m *Module) execStopSession(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !m.Enabled() {
		return toolErr("session messaging module is disabled")
	}
	var args struct {
		To     string `json:"to"`
		TurnID string `json:"turnId"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.To) == "" {
		return toolErr("stop_session requires a non-empty `to` target")
	}
	resp, err := m.svc.PeerStop(ctx, resolveSessionID(ctx, tc), collab.PeerStopRequest{
		To:     strings.TrimSpace(args.To),
		TurnID: strings.TrimSpace(args.TurnID),
		Reason: strings.TrimSpace(args.Reason),
	})
	if err != nil {
		return toolErr(err.Error())
	}
	details, _ := json.Marshal(resp)
	targetAddr := cmp.Or(resp.Address, resp.SessionID, strings.TrimSpace(args.To))
	if resp.AlreadyIdle || !resp.Stopped {
		return agent.ToolOutput{
			Content: fmt.Sprintf("Session %s is already idle.", targetAddr),
			Summary: fmt.Sprintf("stop_session %s (idle)", targetAddr),
			Details: details,
		}
	}
	content := fmt.Sprintf("Stopped session %s.", targetAddr)
	if resp.TurnID != "" {
		content = fmt.Sprintf("Stopped session %s (turn %s).", targetAddr, resp.TurnID)
	}
	return agent.ToolOutput{Content: content, Summary: fmt.Sprintf("stopped %s", targetAddr), Details: details}
}
