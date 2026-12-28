// chat_pane.go 实现受限嵌入式聊天窗格 <PlumeChatPane> 及其命名空间键校验函数 NormalizeChatPaneScopeKey。
package embedded

import (
	"fmt"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	defaultChatPaneScopeKey = "default"
	maxChatPaneScopeKeyLen  = 32
)

// ChatPaneOptions 描述外部 TSX 视图嵌入受控专属会话聊天窗格（PlumeChatPane）的配置参数。
type ChatPaneOptions struct {
	ScopeKey string
	// SessionID 非空时窗格显示这个会话而不是 ScopeKey 对应的专属会话；宿主只接受归本插件所有的会话。
	SessionID      string
	Title          string
	Placeholder    string
	ReadOnly       bool
	HidePermission bool
	ClaimApprovals bool
	Visible        func() bool
}

type plumeChatPaneProps struct {
	Key            string `json:"key,omitempty"`
	ScopeKey       string `json:"scopeKey,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	Title          string `json:"title,omitempty"`
	Placeholder    string `json:"placeholder,omitempty"`
	ReadOnly       bool   `json:"readOnly,omitempty"`
	HidePermission bool   `json:"hidePermission,omitempty"`
	ClaimApprovals bool   `json:"claimApprovals,omitempty"`
}

func mountPlumeChatPane(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-chat")
	}
	scopeKey, err := NormalizeChatPaneScopeKey(p.String("scopeKey"))
	if err != nil {
		scopeKey = defaultChatPaneScopeKey
	}
	claimApprovals := true
	if p.Has("claimApprovals") {
		claimApprovals = p.Bool("claimApprovals", true)
	}
	hasSession := p.Has("sessionId")
	sessionFn := p.StringFunc("sessionId")
	titleFn := p.StringFunc("title")
	placeholderFn := p.StringFunc("placeholder")
	readOnly := p.Bool("readOnly", false)
	hidePermission := p.Bool("hidePermission", false)
	pluginID := h.PluginID
	surfaceID := h.SurfaceID
	// 清理回调挂在组件外层作用域，避免语言切换触发动态文本更新时误释放子会话窗格。
	ui.OnCleanup(func() {
		if h.ReleaseChatPane != nil {
			h.ReleaseChatPane(pluginID, surfaceID)
		}
	})

	box := ui.Column().Key(baseKey).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(func() [3]string {
			return [3]string{strings.TrimSpace(titleFn()), strings.TrimSpace(placeholderFn()), strings.TrimSpace(sessionFn())}
		}, func(tp [3]string) {
			// 声明了 sessionId 但还没有值时留空：回退到专属会话会凭空多建一个对话。
			if hasSession && tp[2] == "" {
				return
			}
			if h.BuildChatPane != nil {
				h.BuildChatPane(pluginID, surfaceID, ChatPaneOptions{
					ScopeKey:       scopeKey,
					SessionID:      tp[2],
					Title:          tp[0],
					Placeholder:    tp[1],
					ReadOnly:       readOnly,
					HidePermission: hidePermission,
					ClaimApprovals: claimApprovals,
					Visible:        h.SurfaceVisible,
				})
			}
		})
	})
}

// NormalizeChatPaneScopeKey 校验并规范化插件内聊天窗格命名空间键，仅允许 [a-z0-9_-] 且最长 32 字节，
// 禁止传入任意外部 sessionId 或路径分隔符。
func NormalizeChatPaneScopeKey(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return defaultChatPaneScopeKey, nil
	}
	if len(s) > maxChatPaneScopeKeyLen {
		return "", fmt.Errorf("scopeKey exceeds %d bytes", maxChatPaneScopeKeyLen)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
			return "", fmt.Errorf("invalid scopeKey %q: only [a-z0-9_-] allowed", raw)
		}
	}
	return s, nil
}
