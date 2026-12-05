// hooks.go 实现交互网页预览的 Agent 循环钩子：在下轮用户发消息时自动把变更过的 plume.state 注入上下文，
// 并提供简洁静态的系统提示词说明。
package preview

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

type sessionCtxKey struct{}

// WithSessionID 把 sessionID 写入上下文，供独立单测直接触发 BeforeModel 钩子。
func WithSessionID(ctx context.Context, sessionID string) context.Context {
	return context.WithValue(ctx, sessionCtxKey{}, strings.TrimSpace(sessionID))
}

func sessionIDFromCtx(ctx context.Context, resolver func(context.Context) string) string {
	if resolver != nil {
		if sid := strings.TrimSpace(resolver(ctx)); sid != "" {
			return sid
		}
	}
	if ctx != nil {
		if sid, ok := ctx.Value(sessionCtxKey{}).(string); ok && strings.TrimSpace(sid) != "" {
			return strings.TrimSpace(sid)
		}
	}
	return ""
}

// NewStateInjectHook 创建在下一轮人发消息时自动注入 plume.state 变更的 Agent Hook。
func NewStateInjectHook(store *Store, sessionResolver func(context.Context) string) agent.Hook {
	return agent.Hook{
		Name: "plume.preview.state-sync",
		SystemPrompt: func(_ string, _ []string) string {
			return "Interactive HTML previews via `preview` support `window.plume.state` (<=16KB JSON, persisted & auto-injected on the user's next message), `window.plume.tweak(schema, onChange)` (<=12 groups x <=12 controls x <=12 options), and `window.plume.send(text)` (<=2000 chars, real click/submit only). Always test complex widgets with `check: true` before publishing by `id`."
		},
		BeforeModel: func(ctx context.Context, history []llm.Message) []llm.Message {
			if store == nil || len(history) == 0 {
				return history
			}
			// 仅在最新一条消息是人发消息（下轮开始）时消费并注入 plume.state 变更，避免同轮多步反复触发破坏前缀缓存。
			last := history[len(history)-1]
			if last.Role != llm.RoleUser || isPureToolResultMessage(last) {
				return history
			}
			sid := sessionIDFromCtx(ctx, sessionResolver)
			if sid == "" {
				return history
			}
			changes := store.DrainDirtyStates(sid)
			if len(changes) == 0 {
				return history
			}
			block := FormatStateChangesBlock(changes)
			out := make([]llm.Message, len(history))
			copy(out, history)
			updatedLast := out[len(out)-1]
			updatedLast.Content = append(append([]llm.Content(nil), updatedLast.Content...), llm.Content{
				Type: "text",
				Text: block,
			})
			out[len(out)-1] = updatedLast
			return out
		},
	}
}

// FormatStateChangesBlock 把多条 plume.state 变更编码为紧凑的 <preview-state-changes> 上下文段。
func FormatStateChangesBlock(changes []StateChangeSummary) string {
	var b strings.Builder
	b.WriteString("<preview-state-changes>\n")
	for _, ch := range changes {
		rawState := strings.TrimSpace(string(ch.State))
		if rawState == "" || !json.Valid([]byte(rawState)) {
			rawState = "{}"
		}
		fmt.Fprintf(&b, "- preview %s (%s) v%d state: %s\n", ch.SnapshotID, ch.Title, ch.Version, rawState)
	}
	b.WriteString("</preview-state-changes>")
	return b.String()
}

func isPureToolResultMessage(m llm.Message) bool {
	if len(m.Content) == 0 {
		return false
	}
	for _, c := range m.Content {
		if c.Type != "tool_result" {
			return false
		}
	}
	return true
}
