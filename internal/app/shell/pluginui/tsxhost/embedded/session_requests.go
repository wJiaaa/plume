// session_requests.go 实现 <PlumeSessionRequests>：把主对话输入框上方的请求卡（批准、提问、确认计划）放进外部 TSX 视图，
// 插件只说要承接哪些会话，看不到请求内容，也不能代替用户作答。
package embedded

import (
	"encoding/json"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const maxRequestSessions = 64

// SessionRequestsOptions 描述一组会话的请求卡；宿主只承接归本插件所有的会话。
type SessionRequestsOptions struct {
	Key string
	// SessionIDs 列出要承接的会话；响应式。
	SessionIDs func() []string
	// Source 返回卡片上「来自 X」里的 X，空串时不标来源；响应式。
	Source func(sessionID string) string
	// Prefer 返回优先显示的会话，空串时按请求到达的先后；响应式。
	Prefer func() string
	// Others 为真时，这组会话没有请求的时候在同一位置接着显示别处没人处理的请求。
	Others bool
}

type plumeSessionRequestsProps struct {
	Key string `json:"key,omitempty"`
	// Sessions 是 JSON 数组 [{"id":"会话 ID","label":"来源名"}]，写法与 PlumeSelect 的 options 一致。
	Sessions string `json:"sessions,omitempty"`
	Prefer   string `json:"prefer,omitempty"`
	Others   bool   `json:"others,omitempty"`
}

type requestSession struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func parseRequestSessions(raw string) []requestSession {
	var parsed []requestSession
	if json.Unmarshal([]byte(raw), &parsed) != nil {
		return nil
	}
	out := parsed[:0]
	for _, it := range parsed {
		if it.ID, it.Label = strings.TrimSpace(it.ID), strings.TrimSpace(it.Label); it.ID != "" && len(out) < maxRequestSessions {
			out = append(out, it)
		}
	}
	return out
}

func mountPlumeSessionRequests(p tsx.Props, h Hooks) {
	if h.isClosed() || h.BuildSessionRequests == nil {
		return
	}
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-requests")
	}
	sessionsFn, preferFn := p.StringFunc("sessions"), p.StringFunc("prefer")
	others := p.Bool("others", false)

	box := ui.Column().Key(key).Style(s.Width(s.Fill))
	p.ApplyStyle(box)
	box.Children(func() {
		h.BuildSessionRequests(h.PluginID, h.SurfaceID, SessionRequestsOptions{
			Key: key,
			SessionIDs: func() []string {
				list := parseRequestSessions(sessionsFn())
				ids := make([]string, len(list))
				for i, it := range list {
					ids[i] = it.ID
				}
				return ids
			},
			Source: func(sessionID string) string {
				for _, it := range parseRequestSessions(sessionsFn()) {
					if it.ID == sessionID {
						return it.Label
					}
				}
				return ""
			},
			Prefer: func() string { return strings.TrimSpace(preferFn()) },
			Others: others,
		})
	})
}
