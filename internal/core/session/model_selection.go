// model_selection.go 负责会话模型、思考档位、速度档位与执行引擎绑定的原子更新契约。
package session

import (
	"context"
	"strings"
)

// SetModelAndThinking 持久化单个会话独立记忆的模型 ID 与思考档位（不改变 updatedAt）。
func (s *Store) SetModelAndThinking(ctx context.Context, sessionID, model, effort string) (Summary, error) {
	return s.SetModelThinkingAndHarness(ctx, sessionID, model, effort, "", false)
}

// ModelChange 描述一次模型、思考档位或响应速度档位选择；切回原生模型或标准速度时可显式清空。
type ModelChange struct {
	Model             string
	ThinkingEffort    string
	ServiceTier       string
	HarnessID         string
	UpdateServiceTier bool
	UpdateHarness     bool
}

// Apply 只修改这次选择涉及的字段，供内存预览与数据库事务共用。
func (change ModelChange) Apply(summary *Summary) {
	if change.Model != "" {
		summary.Model = change.Model
	}
	if change.ThinkingEffort != "" {
		summary.ThinkingEffort = change.ThinkingEffort
	}
	if change.UpdateServiceTier {
		summary.ServiceTier = strings.TrimSpace(change.ServiceTier)
	}
	if change.UpdateHarness {
		summary.HarnessID = strings.TrimSpace(change.HarnessID)
	}
}

// ApplyModelChange 原子持久化会话的模型、思考档位、速度档位或执行引擎绑定变更。
func (s *Store) ApplyModelChange(ctx context.Context, sessionID string, change ModelChange) (Summary, error) {
	return s.updateSummary(ctx, sessionID, change.Apply)
}

// SetModelThinkingAndHarness 原子持久化会话模型、思考档位和可选的执行引擎绑定。
func (s *Store) SetModelThinkingAndHarness(ctx context.Context, sessionID, model, effort, harnessID string, updateHarness bool) (Summary, error) {
	change := ModelChange{Model: model, ThinkingEffort: effort, HarnessID: harnessID, UpdateHarness: updateHarness}
	return s.ApplyModelChange(ctx, sessionID, change)
}

// SetHarnessID 持久化会话绑定的执行引擎插件 ID（不改变 updatedAt）。
func (s *Store) SetHarnessID(ctx context.Context, sessionID, harnessID string) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) { summary.HarnessID = strings.TrimSpace(harnessID) })
}

const (
	sessionLinkScheme   = "session://"
	sessionLinkMaxIDLen = 128
)

// ParseSessionLinkID 解析 session://<id> 深链目标，过滤路径穿越、空白与非安全标识符字符。
func ParseSessionLinkID(rawURL string) (string, bool) {
	clean := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(clean, sessionLinkScheme) {
		return "", false
	}
	id := strings.TrimPrefix(clean, sessionLinkScheme)
	if id == "" || len(id) > sessionLinkMaxIDLen || strings.Contains(id, "..") {
		return "", false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == ':'
		if !ok {
			return "", false
		}
	}
	return id, true
}
