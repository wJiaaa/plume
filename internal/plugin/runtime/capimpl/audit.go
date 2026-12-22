// audit.go 提供受控能力网关通用的脱敏审计日志结构体、单行格式化器与 Audited 处理器注册包装。
// 通过窄 AuditConfig 解耦上层 capext.Deps，保障 capimpl 与各能力子包零环路复用。
package capimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/infra/redact"
	"plume/internal/plugin/host/capgate"
)

// AuditEntry 描述受控能力网关单次调用的脱敏审计日志记录（带脱敏 turnId / rootSessionID，绝不记录明文载荷）。
type AuditEntry struct {
	PluginID      string `json:"pluginId"`
	Capability    string `json:"capability"`
	Action        string `json:"action,omitempty"`
	TurnID        string `json:"turnId,omitempty"`
	SessionID     string `json:"sessionId,omitempty"`
	RootSessionID string `json:"rootSessionId,omitempty"`
	OK            bool   `json:"ok"`
	ErrorCode     string `json:"errorCode,omitempty"`
	ErrorSummary  string `json:"errorSummary,omitempty"`
}

// AuditConfig 配置能力网关审计记录回调及可选的根会话 ID 归约函数。
type AuditConfig struct {
	Log           func(AuditEntry)
	RootSessionID func(ctx context.Context, sessionID string) (string, error)
}

func sanitizeAuditField(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	return pluginapi.SanitizeMessage(redact.Text(s))
}

// FormatAuditEntry 将脱敏后的能力审计记录格式化为单行日志字符串（仅含元数据与脱敏标识，不含明文载荷）。
func FormatAuditEntry(e AuditEntry) string {
	return fmt.Sprintf("capext plugin=%s cap=%s action=%s turnId=%s rootSessionId=%s ok=%t errCode=%s err=%s",
		sanitizeAuditField(e.PluginID),
		sanitizeAuditField(e.Capability),
		sanitizeAuditField(e.Action),
		sanitizeAuditField(e.TurnID),
		sanitizeAuditField(e.RootSessionID),
		e.OK,
		sanitizeAuditField(e.ErrorCode),
		sanitizeAuditField(e.ErrorSummary),
	)
}

// RegisterAudited 向 Router 注册扩展能力处理器；若配置了 AuditConfig.Log 则自动包覆脱敏审计记录。
func RegisterAudited(r *Router, cfg AuditConfig, cap pluginapi.Capability, h capgate.Handler) {
	if r == nil {
		return
	}
	if cfg.Log == nil {
		r.RegisterExtra(cap, h)
		return
	}
	r.RegisterExtra(cap, wrapAudit(r, cfg, cap, h))
}

func wrapAudit(r *Router, cfg AuditConfig, cap pluginapi.Capability, h capgate.Handler) capgate.Handler {
	return func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		res, err := h(ctx, req)
		turnID := strings.TrimSpace(req.CallID)
		sessionID := strings.TrimSpace(req.SessionID)
		if tc, ok := r.LookupCall(req.CallID); ok && tc != nil {
			if strings.TrimSpace(tc.TurnID) != "" {
				turnID = strings.TrimSpace(tc.TurnID)
			}
			if strings.TrimSpace(tc.SessionID) != "" {
				sessionID = strings.TrimSpace(tc.SessionID)
			}
		}
		rootSessionID := sessionID
		if sessionID != "" && cfg.RootSessionID != nil {
			if resolved, rerr := cfg.RootSessionID(ctx, sessionID); rerr == nil && strings.TrimSpace(resolved) != "" {
				rootSessionID = strings.TrimSpace(resolved)
			}
		}
		entry := AuditEntry{
			PluginID:      sanitizeAuditField(req.Caller.PluginID),
			Capability:    string(cap),
			Action:        sanitizeAuditField(req.Action),
			TurnID:        sanitizeAuditField(turnID),
			SessionID:     sanitizeAuditField(sessionID),
			RootSessionID: sanitizeAuditField(rootSessionID),
			OK:            err == nil,
		}
		if err != nil {
			var perr *pluginapi.Error
			if errors.As(err, &perr) && perr != nil {
				entry.ErrorCode = string(perr.Code)
				entry.ErrorSummary = SanitizeEngineText(perr.Message)
			} else {
				entry.ErrorSummary = SanitizeEngineText(err.Error())
			}
		}
		cfg.Log(entry)
		return res, err
	}
}
