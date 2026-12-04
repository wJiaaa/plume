// call.go 实现工具表重注册、单工具审批元信息评估、per-session 槽位路由与 MCP 工具调用全链路执行。
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
)

func (m *Manager) rebuildTools() {
	m.mu.Lock()
	order := append([]string(nil), m.order...)
	slotsCopy := make([]*slot, 0, len(order))
	for _, id := range order {
		if sl, ok := m.slots[id]; ok {
			slotsCopy = append(slotsCopy, sl)
		}
	}
	m.mu.Unlock()

	taken := make(map[string]bool)
	var registered []ToolEntry

	for _, sl := range slotsCopy {
		sl.mu.Lock()
		live := sl.state == StateConnected || (sl.state == StateReconnecting && sl.toolsPreserved)
		server := sl.server.Clone()
		rawTools := append([]transport.RawTool(nil), sl.tools...)
		sl.mu.Unlock()
		if !live {
			continue
		}
		for _, raw := range rawTools {
			qname := content.QualifiedToolName(server.Name, raw.Name, taken)
			taken[qname] = true
			meta := buildApprovalMeta(server, raw, qname)
			desc := raw.Description
			if desc == "" {
				desc = fmt.Sprintf("%s (from MCP server %s)", raw.Name, server.Name)
			}
			registered = append(registered, ToolEntry{
				Name:        qname,
				ServerID:    server.ID,
				ServerName:  server.Name,
				RawName:     raw.Name,
				Description: desc,
				Parameters:  content.NormalizeInputSchema(raw.InputSchema),
				ReadOnly:    meta.EffectiveReadOnly,
				Pinned:      server.Pinned,
				Approval:    meta,
			})
		}
	}

	m.mu.Lock()
	m.registered = registered
	cb := m.opts.OnToolsChanged
	m.mu.Unlock()

	if cb != nil {
		cp := append([]ToolEntry(nil), registered...)
		cb(cp)
	}
}

func buildApprovalMeta(server ServerConfig, raw transport.RawTool, qualifiedName string) ToolApprovalMeta {
	readOnlyHint := raw.Annotations != nil && raw.Annotations.ReadOnlyHint != nil && *raw.Annotations.ReadOnlyHint
	destructiveHint := raw.Annotations != nil && raw.Annotations.DestructiveHint != nil && *raw.Annotations.DestructiveHint
	return ToolApprovalMeta{
		ServerID:          server.ID,
		ServerName:        server.Name,
		RawToolName:       raw.Name,
		QualifiedName:     qualifiedName,
		ReadOnlyHint:      readOnlyHint,
		DestructiveHint:   destructiveHint,
		EffectiveReadOnly: readOnlyHint && !destructiveHint,
		TrustReadOnly:     server.TrustReadOnly,
		Subject:           qualifiedName,
		PluginNamespace:   "plume.mcp",
	}
}

// CallTool 执行指定限定名（mcp__<srv>__<tool>）的 MCP 工具：
// 先校验审批（结合只读注解、TrustReadOnly 与单工具持久化授权），再经共享或 per-session 连接调用并格式化多模态结果。
func (m *Manager) CallTool(ctx context.Context, qualifiedName string, args map[string]any, run ToolRunContext) ToolCallResult {
	entry, ok := m.lookupTool(qualifiedName)
	if !ok {
		return ToolCallResult{
			ProcessedResult: ProcessedResult{Output: fmt.Sprintf("MCP call failed: unknown tool %q", qualifiedName)},
			IsError:         true,
		}
	}
	return m.callEntry(ctx, entry, args, run)
}

func (m *Manager) lookupTool(qualifiedName string) (ToolEntry, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, t := range m.registered {
		if t.Name == qualifiedName {
			return t, true
		}
	}
	return ToolEntry{}, false
}

func (m *Manager) callEntry(ctx context.Context, entry ToolEntry, args map[string]any, run ToolRunContext) ToolCallResult {
	if args == nil {
		args = map[string]any{}
	}
	alwaysAllowed := run.IsAlwaysAllowed != nil && run.IsAlwaysAllowed(entry.Approval.Subject)
	if !entry.Approval.ShouldSkipApproval(run.PermissionMode, alwaysAllowed) {
		if run.Approve != nil {
			detail := formatApprovalArgs(args)
			dec, err := run.Approve(ctx, ApprovalPrompt{
				Meta:         entry.Approval,
				Title:        fmt.Sprintf("%s → %s", entry.ServerName, entry.RawName),
				DetailJSON:   detail,
				Subject:      entry.Approval.Subject,
				AllowAlways:  true,
				ArgumentsMap: args,
			})
			if err != nil || dec == ApprovalDenied {
				return ToolCallResult{
					ProcessedResult: ProcessedResult{Output: fmt.Sprintf("MCP call rejected by user: %s → %s", entry.ServerName, entry.RawName)},
					IsError:         true,
					Denied:          true,
					ServerName:      entry.ServerName,
					ToolName:        entry.RawName,
				}
			}
			if dec == ApprovalAllowedAlways && run.GrantAlways != nil {
				if gerr := run.GrantAlways(entry.Approval.Subject); gerr != nil {
					m.warnf(fmt.Sprintf("保存工具 %s 永久批准状态失败：%s", entry.Approval.Subject, transport.RedactText(gerr.Error())))
				}
			}
		}
	}

	targetSlot, ok := m.slotForCall(entry.ServerID, run.SessionID)
	if !ok {
		return ToolCallResult{
			ProcessedResult: ProcessedResult{Output: fmt.Sprintf("MCP call failed: %q is not connected.", entry.ServerName)},
			IsError:         true,
			ServerName:      entry.ServerName,
			ToolName:        entry.RawName,
		}
	}

	if err := m.waitSlotReady(ctx, targetSlot, 0); err != nil {
		return ToolCallResult{
			ProcessedResult: ProcessedResult{Output: fmt.Sprintf("MCP call cancelled: %s", sanitizeSlotText(targetSlot, err.Error()))},
			IsError:         true,
			ServerName:      entry.ServerName,
			ToolName:        entry.RawName,
		}
	}

	targetSlot.mu.Lock()
	client := targetSlot.client
	state := targetSlot.state
	targetSlot.mu.Unlock()
	if state != StateConnected || client == nil {
		why := "is not connected"
		switch state {
		case StateConnecting, StateReconnecting:
			why = "is still reconnecting"
		case StateNeedsLogin:
			why = "needs the user to sign in"
		}
		return ToolCallResult{
			ProcessedResult: ProcessedResult{Output: fmt.Sprintf("MCP call failed: %q %s.%s", entry.ServerName, why, explainSlotStderr(targetSlot))},
			IsError:         true,
			ServerName:      entry.ServerName,
			ToolName:        entry.RawName,
		}
	}

	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	callCtx, callCancel := context.WithCancel(baseCtx)
	defer callCancel()

	callToken := &activeCall{
		sessionID: run.SessionID,
		callID:    run.CallID,
		ctx:       callCtx,
	}
	targetSlot.mu.Lock()
	for other := range targetSlot.activeCalls {
		if other.sessionID != callToken.sessionID {
			other.overlapped = true
			callToken.overlapped = true
		}
	}
	targetSlot.activeCalls[callToken] = struct{}{}
	targetSlot.mu.Unlock()
	defer func() {
		targetSlot.mu.Lock()
		delete(targetSlot.activeCalls, callToken)
		targetSlot.mu.Unlock()
	}()

	var progMu sync.Mutex
	var lastProg time.Time
	onProgress := func(p transport.Progress) {
		if run.OnProgress == nil {
			return
		}
		progMu.Lock()
		now := m.clock.Now()
		if !lastProg.IsZero() && now.Sub(lastProg) < progressThrottleInterval {
			progMu.Unlock()
			return
		}
		lastProg = now
		progMu.Unlock()
		amount := fmt.Sprintf("%g", p.Value)
		if p.Total != nil {
			amount = fmt.Sprintf("%g/%g", p.Value, *p.Total)
		}
		if strings.TrimSpace(p.Message) != "" {
			run.OnProgress(fmt.Sprintf("%s · %s\n", amount, p.Message))
		} else {
			run.OnProgress(amount + "\n")
		}
	}

	resp, err := client.CallTool(callCtx, entry.RawName, args, transport.CallOptions{
		Timeout:              m.callTimeout,
		ResetTimeoutOnUpdate: true,
		OnProgress:           onProgress,
	})
	if err != nil {
		if errors.Is(err, transport.ErrRequestTimeout) && baseCtx.Err() == nil {
			mins := int(m.callTimeout.Minutes())
			if mins <= 0 {
				mins = 5
			}
			return ToolCallResult{
				ProcessedResult: ProcessedResult{
					Output: fmt.Sprintf("MCP call timed out: %q sent neither a result nor progress for %d minutes, so the call was cancelled.%s", entry.ServerName, mins, explainSlotStderr(targetSlot)),
				},
				IsError:    true,
				ServerName: entry.ServerName,
				ToolName:   entry.RawName,
			}
		}
		return ToolCallResult{
			ProcessedResult: ProcessedResult{Output: fmt.Sprintf("MCP call failed: %s%s", sanitizeSlotText(targetSlot, err.Error()), explainSlotStderr(targetSlot))},
			IsError:         true,
			ServerName:      entry.ServerName,
			ToolName:        entry.RawName,
		}
	}

	sc := run.Scratch
	if sc == nil {
		sc = m.scratchMgr
	}
	processed := content.ProcessToolResult(content.ResultInput{
		Content:           resp.Content,
		StructuredContent: resp.StructuredContent,
		ToolResult:        resp.ToolResult,
	}, content.ResultDeps{
		SessionID:  run.SessionID,
		Scratch:    sc,
		Documents:  m.documents,
		ReaderTool: run.ReaderTool,
	})

	return ToolCallResult{
		ProcessedResult: processed,
		IsError:         resp.IsError,
		ServerName:      entry.ServerName,
		ToolName:        entry.RawName,
	}
}

func (m *Manager) slotForCall(serverID, sessionID string) (*slot, bool) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, false
	}
	shared, ok := m.slots[serverID]
	if !ok {
		m.mu.Unlock()
		return nil, false
	}
	shared.mu.Lock()
	srv := shared.server.Clone()
	shared.mu.Unlock()
	if !srv.PerSession || sessionID == "" {
		m.mu.Unlock()
		return shared, true
	}

	sessMap := m.perSession[serverID]
	if sessMap == nil {
		sessMap = make(map[string]*slot)
		m.perSession[serverID] = sessMap
	}
	sl, exists := sessMap[sessionID]
	if !exists {
		sl = newSlot(srv, store.LaunchKey(srv), false)
		sessMap[sessionID] = sl
		m.mu.Unlock()
		if !m.goBackground(func() { m.startSlot(sl) }) {
			return nil, false
		}
		return sl, true
	}
	m.mu.Unlock()

	// 在持锁内同步将 StateFailed 改置为 StateConnecting，防止并发双重重启及 waitSlotReady 穿透。
	sl.mu.Lock()
	needRestart := sl.state == StateFailed
	if needRestart {
		sl.server = srv
		sl.errMsg = ""
		sl.attempt = 0
		sl.setStateLocked(StateConnecting)
	}
	sl.mu.Unlock()
	if needRestart {
		if !m.goBackground(func() { m.restartSlot(sl) }) {
			return nil, false
		}
	}
	return sl, true
}

func explainSlotStderr(sl *slot) string {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if sl.state == StateConnected || len(sl.stderr) == 0 {
		return ""
	}
	tail := sl.stderr
	if len(tail) > 5 {
		tail = tail[len(tail)-5:]
	}
	return "\n\nThe server's last stderr output:\n" + strings.Join(tail, "\n")
}

func formatApprovalArgs(args map[string]any) string {
	raw, err := json.MarshalIndent(args, "", "  ")
	if err != nil {
		return "{}"
	}
	return truncateUTF8Bytes(string(raw), 2000)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		cut = i
	}
	if cut == 0 {
		// 单个多字节字符即超过 maxBytes 时退回空串，保持结果合法 UTF-8 且不越界。
		if _, size := utf8.DecodeRuneInString(s); size > maxBytes {
			return ""
		}
	}
	return s[:cut]
}
