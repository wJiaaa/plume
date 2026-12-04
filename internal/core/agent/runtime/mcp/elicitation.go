// elicitation.go 实现 MCP Server 发起的 elicitation/create 三出口契约（accept/decline/cancel）：
// 按连接槽互斥避免 PerSession 跨会话互阻，拿锁后二次校验调用唯一性与多会话重叠标记防串弹与 TOCTOU，
// 并绑定单次调用 ctx 与会话 ctx 双取消。
package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/transport"
)

type elicitParams struct {
	Mode            string `json:"mode,omitempty"`
	Message         string `json:"message"`
	RequestedSchema any    `json:"requestedSchema"`
}

type elicitArrivalKey struct{}

type elicitArrivalSnapshot struct {
	sole *activeCall
	ok   bool
}

// SetElicitHandler 动态设置或替换 Elicitation 表单交互处理器。
func (m *Manager) SetElicitHandler(h ElicitHandler) {
	m.elicitMu.Lock()
	m.elicitHandler = h
	m.elicitMu.Unlock()
}

// captureElicitArrivalOwner 在 JSON-RPC 读流顺序点同步捕获到达时刻的唯一活跃调用，消除异步协程调度导致的流序翻转。
func captureElicitArrivalOwner(ctx context.Context, sl *slot) context.Context {
	sl.mu.Lock()
	sole, ok := soleUnambiguousCallLocked(sl)
	sl.mu.Unlock()
	return context.WithValue(ctx, elicitArrivalKey{}, elicitArrivalSnapshot{sole: sole, ok: ok})
}

func (m *Manager) handleElicitation(ctx context.Context, sl *slot, server ServerConfig, raw json.RawMessage) (any, error) {
	var params elicitParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &transport.RPCError{Code: transport.CodeInvalidParams, Message: "invalid elicitation params: " + err.Error()}
	}
	if params.Mode == "url" {
		return nil, &transport.RPCError{Code: transport.CodeInvalidParams, Message: "URL-mode elicitation is not supported"}
	}
	fields, err := content.ParseFormSchema(params.RequestedSchema)
	if err != nil {
		var uerr *content.UnsupportedFormError
		if errors.As(err, &uerr) {
			return nil, &transport.RPCError{Code: transport.CodeInvalidParams, Message: uerr.Error()}
		}
		return nil, err
	}

	// 快速预检：优先使用到达流序点同步捕获的唯一调用快照，避免异步调度慢于后续工具响应导致的跨调用串弹。
	var initialSole *activeCall
	var ok bool
	if snap, hasSnap := ctx.Value(elicitArrivalKey{}).(elicitArrivalSnapshot); hasSnap {
		initialSole, ok = snap.sole, snap.ok
	} else {
		sl.mu.Lock()
		initialSole, ok = soleUnambiguousCallLocked(sl)
		sl.mu.Unlock()
	}
	if !ok {
		return map[string]any{"action": string(ElicitDecline)}, nil
	}

	m.elicitMu.RLock()
	handler := m.elicitHandler
	m.elicitMu.RUnlock()
	if handler == nil {
		return map[string]any{"action": string(ElicitDecline)}, nil
	}

	// 按 slot 粒度串行化表单弹出：同一连接上的连续表单按序展示，不同 PerSession 会话槽完全并发互不阻塞。
	sl.elicitMu.Lock()
	defer sl.elicitMu.Unlock()

	// 拿锁后二次校验：确认 initialSole 仍在 activeCalls 中且唯一、且存活期间未与其它会话并发重叠（防 TOCTOU 与串弹）。
	sl.mu.Lock()
	curSole, stillOK := soleUnambiguousCallLocked(sl)
	sameOwner := stillOK && curSole == initialSole
	sl.mu.Unlock()
	if !sameOwner {
		return map[string]any{"action": string(ElicitDecline)}, nil
	}

	// 绑定会话级 ctx（s.sessionCtx）与单次工具调用 ctx（sole.ctx）双取消：任一取消立即中止表单等待。
	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	elicitCtx, cancelElicit := context.WithCancel(baseCtx)
	defer cancelElicit()
	if initialSole.ctx != nil {
		stop := context.AfterFunc(initialSole.ctx, cancelElicit)
		defer stop()
	}
	if elicitCtx.Err() != nil {
		return map[string]any{"action": string(ElicitCancel)}, nil
	}

	ans, herr := handler(elicitCtx, ElicitContext{
		ServerID:   server.ID,
		ServerName: server.Name,
		SessionID:  initialSole.sessionID,
		CallID:     initialSole.callID,
		Request: content.FormRequest{
			Message: params.Message,
			Fields:  fields,
		},
	})
	if herr != nil || elicitCtx.Err() != nil {
		return map[string]any{"action": string(ElicitCancel)}, nil
	}
	return finalizeElicitAnswer(fields, ans), nil
}

// soleUnambiguousCallLocked 须在持有 sl.mu 时调用；仅当无未结悬空调用、存在唯一活跃调用、会话 ID 非空且未与其他会话重叠时返回该调用。
func soleUnambiguousCallLocked(sl *slot) (*activeCall, bool) {
	if len(sl.danglingCalls) > 0 || len(sl.activeCalls) != 1 {
		return nil, false
	}
	for ac := range sl.activeCalls {
		if ac == nil || ac.sessionID == "" || ac.overlapped {
			return nil, false
		}
		return ac, true
	}
	return nil, false
}

func finalizeElicitAnswer(fields []content.FormField, ans ElicitAnswer) map[string]any {
	switch ans.Action {
	case ElicitDecline:
		return map[string]any{"action": string(ElicitDecline)}
	case ElicitAccept:
		validated, probs := content.ValidateFormValues(fields, ans.Content)
		if len(probs) > 0 {
			return map[string]any{"action": string(ElicitCancel)}
		}
		return map[string]any{
			"action":  string(ElicitAccept),
			"content": validated,
		}
	default:
		return map[string]any{"action": string(ElicitCancel)}
	}
}
