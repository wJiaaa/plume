// elicitation.go 实现 MCP Server 发起的 elicitation/create 三出口契约（accept/decline/cancel）：
// 严格校验 schema 与归属会话唯一性；无活跃调用或多会话共享导致归属不明时自动回复 decline，绝不弹错会话。
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/transport"
)

type elicitParams struct {
	Mode            string `json:"mode,omitempty"`
	Message         string `json:"message"`
	RequestedSchema any    `json:"requestedSchema"`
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

	// 检查当前连接槽上的活跃调用：无活跃调用、多个并发调用或归属会话不明（如多会话共享同一连接）一律回复 decline。
	sl.mu.Lock()
	var sole *activeCall
	ambiguous := len(sl.activeCalls) != 1
	if !ambiguous {
		for ac := range sl.activeCalls {
			sole = ac
		}
	}
	sl.mu.Unlock()

	if ambiguous || sole == nil || sole.sessionID == "" {
		return map[string]any{"action": string(ElicitDecline)}, nil
	}

	m.elicitMu.RLock()
	handler := m.elicitHandler
	m.elicitMu.RUnlock()
	if handler == nil {
		return map[string]any{"action": string(ElicitDecline)}, nil
	}

	// 同一台服务器的表单按序一张张弹出，防止同时面对多张交互卡。
	q := m.elicitQueueFor(server.ID)
	q.Lock()
	defer q.Unlock()

	if ctx != nil && ctx.Err() != nil {
		return map[string]any{"action": string(ElicitCancel)}, nil
	}

	ans, herr := handler(ctx, ElicitContext{
		ServerID:   server.ID,
		ServerName: server.Name,
		SessionID:  sole.sessionID,
		CallID:     sole.callID,
		Request: content.FormRequest{
			Message: params.Message,
			Fields:  fields,
		},
	})
	if herr != nil {
		return map[string]any{"action": string(ElicitCancel)}, nil
	}
	return finalizeElicitAnswer(fields, ans), nil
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

func (m *Manager) elicitQueueFor(serverID string) *sync.Mutex {
	m.elicitMu.Lock()
	defer m.elicitMu.Unlock()
	q, ok := m.elicitQueues[serverID]
	if !ok {
		q = &sync.Mutex{}
		m.elicitQueues[serverID] = q
	}
	return q
}
