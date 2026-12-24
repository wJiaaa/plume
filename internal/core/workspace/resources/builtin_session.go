// builtin_session.go 实现内置 session:// 只读处理器：顶层非归档排除自读列表、转录脱敏与 1-based 单条索引。
package resources

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const maxListedSessions = 20

// TranscriptRole 表示会话转录中的消息角色。
type TranscriptRole string

const (
	// RoleUser 表示用户输入消息。
	RoleUser TranscriptRole = "user"
	// RoleAssistant 表示助手回复消息。
	RoleAssistant TranscriptRole = "assistant"
	// RoleToolResult 表示工具原始回传结果（在 session:// 转录中必须丢弃）。
	RoleToolResult TranscriptRole = "toolResult"
)

// SessionSummary 描述供 session:// 列表筛选所需的最小会话摘要。
type SessionSummary struct {
	ID        string
	Title     string
	ParentID  string
	Owner     string
	Archived  bool
	UpdatedAt int64
}

// TranscriptMessage 描述单条历史会话消息的脱敏视图。
type TranscriptMessage struct {
	Role      TranscriptRole
	Text      string
	Synthetic bool
	// ToolNames 仅保留助手调用过的工具名，严禁携带调用参数或工具结果。
	ToolNames []string
}

// SessionProvider 解耦 session:// 处理器与具体存储实现，避免直接依赖 internal/core/session。
type SessionProvider interface {
	ListSessions(ctx context.Context) ([]SessionSummary, error)
	LoadTranscript(ctx context.Context, sessionID string) ([]TranscriptMessage, error)
}

// SessionProviderFunc 以函数回调实现 SessionProvider，便于生产装配与单元测试轻量接线 session://。
type SessionProviderFunc struct {
	ListSessionsFn   func(ctx context.Context) ([]SessionSummary, error)
	LoadTranscriptFn func(ctx context.Context, sessionID string) ([]TranscriptMessage, error)
}

// ListSessions 调用 ListSessionsFn 列举会话摘要。
func (f *SessionProviderFunc) ListSessions(ctx context.Context) ([]SessionSummary, error) {
	if f == nil || f.ListSessionsFn == nil {
		return nil, nil
	}
	return f.ListSessionsFn(ctx)
}

// LoadTranscript 调用 LoadTranscriptFn 读取指定会话的脱敏消息列表。
func (f *SessionProviderFunc) LoadTranscript(ctx context.Context, sessionID string) ([]TranscriptMessage, error) {
	if f == nil || f.LoadTranscriptFn == nil {
		return nil, ErrNotFound
	}
	return f.LoadTranscriptFn(ctx, sessionID)
}

// RegisterSessionProvider 向现有资源路由器注册内置只读 session:// 处理器，供生产路径一行接线。
func RegisterSessionProvider(router *Router, provider SessionProvider) error {
	if router == nil {
		return fmt.Errorf("%w: nil router", ErrInvalidURL)
	}
	if provider == nil {
		return fmt.Errorf("%w: nil session provider", ErrNotFound)
	}
	return router.Register(NewSessionHandler(provider))
}

type sessionHandler struct {
	provider SessionProvider
}

// NewSessionHandler 创建内置 session:// 只读处理器。
func NewSessionHandler(provider SessionProvider) Handler {
	return &sessionHandler{provider: provider}
}

// Scheme 返回 session:// 协议名。
func (h *sessionHandler) Scheme() string { return SchemeSession }

// Description 返回跨会话只读转录协议的中文说明。
func (h *sessionHandler) Description() string { return "其它顶层会话的对话转录" }

// Writable 返回 false，session:// 转录资源严格只读。
func (h *sessionHandler) Writable() bool { return false }

// Locate 返回空路径，session:// 为逻辑转录视图不直接暴露底层数据库文件路径。
func (h *sessionHandler) Locate(context.Context, ParsedURL, Scope) (string, error) {
	return "", nil
}

// Write 拒绝写入并固定返回 ErrReadOnly。
func (h *sessionHandler) Write(context.Context, ParsedURL, string, Scope) error {
	return ErrReadOnly
}

// List 枚举除当前会话外可跨会话只读查阅的顶层会话条目，强制要求有效非隔离会话鉴权。
func (h *sessionHandler) List(ctx context.Context, scope Scope) ([]Entry, error) {
	scope, err := authorizeHandlerSessionScope(ctx, SchemeSession, scope)
	if err != nil {
		return nil, err
	}
	if h.provider == nil {
		return nil, nil
	}
	all, err := h.provider.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	filtered := make([]SessionSummary, 0, len(all))
	for _, s := range all {
		if s.ID == "" || s.Archived || s.ParentID != "" || s.ID == scope.SessionID {
			continue
		}
		// 对称归属隔离：用户顶层会话（Owner==""）与各插件归属会话互不可见。
		if !strings.EqualFold(strings.TrimSpace(s.Owner), strings.TrimSpace(scope.Owner)) {
			continue
		}
		filtered = append(filtered, s)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].UpdatedAt != filtered[j].UpdatedAt {
			return filtered[i].UpdatedAt > filtered[j].UpdatedAt
		}
		return filtered[i].ID < filtered[j].ID
	})
	if len(filtered) > maxListedSessions {
		filtered = filtered[:maxListedSessions]
	}
	out := make([]Entry, 0, len(filtered))
	for _, s := range filtered {
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = "未命名会话"
		}
		out = append(out, Entry{
			Value:       SchemeSession + "://" + s.ID,
			Description: title,
		})
	}
	return out, nil
}

// Resolve 按 session://<id> 或 session://<id>/<n> 读取目标会话的全文或指定轮次转录，强制校验会话鉴权与隔离态。
func (h *sessionHandler) Resolve(ctx context.Context, parsed ParsedURL, scope Scope) (Resource, error) {
	scope, err := authorizeHandlerSessionScope(ctx, SchemeSession, scope)
	if err != nil {
		return Resource{}, err
	}
	if h.provider == nil {
		return Resource{}, ErrNotFound
	}
	if len(parsed.Segments) == 0 || len(parsed.Segments) > 2 {
		return Resource{}, fmt.Errorf("%w: expected session://<id> or session://<id>/<n>", ErrInvalidURL)
	}
	targetID := parsed.Segments[0]
	if targetID == scope.SessionID {
		return Resource{}, fmt.Errorf("%w: cannot read current session %s", ErrInvalidURL, targetID)
	}
	// fail-closed 目标鉴权：必须先在 ListSessions 权威清单中定位目标，
	// 拦截被生产 listFn 隐藏的子会话/专属会话，并校验非归档、顶层且 Owner 对称一致。
	all, err := h.provider.ListSessions(ctx)
	if err != nil {
		return Resource{}, err
	}
	var (
		targetSummary SessionSummary
		found         bool
	)
	for _, s := range all {
		if s.ID == targetID {
			targetSummary = s
			found = true
			break
		}
	}
	if !found {
		return Resource{}, fmt.Errorf("%w: session %s", ErrNotFound, targetID)
	}
	if targetSummary.Archived || targetSummary.ParentID != "" || !strings.EqualFold(strings.TrimSpace(targetSummary.Owner), strings.TrimSpace(scope.Owner)) {
		return Resource{}, fmt.Errorf("%w: session %s is not accessible for caller scope", ErrUnauthorized, targetID)
	}
	rawMsgs, err := h.provider.LoadTranscript(ctx, targetID)
	if err != nil {
		return Resource{}, err
	}
	rendered := renderVisibleTranscript(rawMsgs)

	if len(parsed.Segments) == 2 {
		if len(rendered) == 0 {
			return Resource{}, fmt.Errorf("%w: session %s has no visible messages", ErrInvalidRange, targetID)
		}
		idx, err := strconv.Atoi(parsed.Segments[1])
		if err != nil || idx < 1 || idx > len(rendered) {
			return Resource{}, fmt.Errorf("%w: message index %q out of range (1..%d)", ErrInvalidRange, parsed.Segments[1], len(rendered))
		}
		return Resource{
			URL:         fmt.Sprintf("%s://%s/%d", SchemeSession, targetID, idx),
			Content:     rendered[idx-1],
			ContentType: "text/plain",
			Origin:      OriginSession,
		}, nil
	}

	var b strings.Builder
	for i, item := range rendered {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "[%d] %s", i+1, item)
	}
	return Resource{
		URL:         SchemeSession + "://" + targetID,
		Content:     b.String(),
		ContentType: "text/plain",
		Origin:      OriginSession,
	}, nil
}

func renderVisibleTranscript(msgs []TranscriptMessage) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case RoleUser:
			if m.Synthetic {
				continue
			}
			if text := strings.TrimSpace(m.Text); text != "" {
				out = append(out, "用户: "+text)
			}
		case RoleAssistant:
			text := strings.TrimSpace(m.Text)
			cleanTools := filterToolNames(m.ToolNames)
			if len(cleanTools) > 0 {
				suffix := "（调用了 " + strings.Join(cleanTools, "、") + "）"
				if text != "" {
					text += "\n" + suffix
				} else {
					text = suffix
				}
			}
			if text != "" {
				out = append(out, "助手: "+text)
			}
		default:
			// 显式白名单：丢弃 toolResult 及一切未知/内部角色（如 system）。
			continue
		}
	}
	return out
}

func filterToolNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if trimmed := strings.TrimSpace(n); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
