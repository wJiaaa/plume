// chat_pane.go 实现受限嵌入式聊天窗格 <PlumeChatPane>、命名插槽标记 <PlumeSlot> 与安全会话标识校验 IsValidSessionID。
package embedded

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
)

const maxChatPaneSessionIDLen = 128

// ChatPaneOptions 描述外部 TSX 视图嵌入受控专属会话聊天窗格（PlumeChatPane）的配置参数。
type ChatPaneOptions struct {
	PaneID             string
	SessionID          string
	Placeholder        string
	ReadOnly           bool
	HidePermission     bool
	Model              func() string
	ReadOnlyModelBadge bool
	ModelTip           string
	ClaimApprovals     bool
	WaitingText        func() string
	EmptySlot          func()
	AboveComposerSlot  func()
	Visible            func() bool
}

type plumeChatPaneProps struct {
	Key                string `json:"key,omitempty"`
	SessionID          string `json:"sessionId"`
	Placeholder        string `json:"placeholder,omitempty"`
	ReadOnly           bool   `json:"readOnly,omitempty"`
	HidePermission     bool   `json:"hidePermission,omitempty"`
	Model              string `json:"model,omitempty"`
	ModelTip           string `json:"modelTip,omitempty"`
	ReadOnlyModelBadge bool   `json:"readOnlyModelBadge,omitempty"`
	NoRequests         bool   `json:"noRequests,omitempty"`
	ClaimApprovals     bool   `json:"claimApprovals,omitempty"`
	WaitingText        string `json:"waitingText,omitempty"`
	EmptySlot          any    `json:"emptySlot,omitempty"`
	AboveComposer      bool   `json:"aboveComposer,omitempty"`
}

type plumeSlotProps struct {
	Name string `json:"name"`
}

type chatPaneRenderKey struct {
	sessionID   string
	placeholder string
	modelTip    string
	readOnly    bool
}

// slotRouter 在单个 TSX 表面内同步路由 <PlumeSlot name="empty"|"aboveComposer"> 的挂载目标，
// 实例归属单表面且仅在 UI 主线程访问，零全局可变状态。
type slotRouter struct {
	active string
}

func (sr *slotRouter) withTarget(target string, fn func()) {
	if sr == nil {
		fn()
		return
	}
	prev := sr.active
	sr.active = target
	defer func() { sr.active = prev }()
	fn()
}

func mountPlumeSlot(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	name := strings.ToLower(strings.TrimSpace(p.String("name")))
	if h.slots != nil && h.slots.active != "" {
		if name != h.slots.active {
			return
		}
	}
	p.MountChildren()
}

func resolveChatPaneSlots(p tsx.Props, h Hooks, baseKey string) (emptySlot, aboveComposer func()) {
	if p.Has("emptySlot") {
		raw, _ := p.Any("emptySlot")
		switch v := raw.(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				textFn := p.StringFunc("emptySlot")
				emptySlot = func() {
					feedback.EmptyState(feedback.EmptySpec{
						Key:   baseKey + "-empty",
						Icon:  icons.MessageSquare,
						Title: textFn,
					})
				}
			}
		case bool:
			if v {
				emptySlot = func() {
					h.slots.withTarget("empty", p.MountChildren)
				}
			}
		default:
			// 响应式 getter（如 emptySlot={() => label()}）在 Untrack 下为非 bool，按文案空态兜底渲染。
			textFn := p.StringFunc("emptySlot")
			emptySlot = func() {
				feedback.EmptyState(feedback.EmptySpec{
					Key:   baseKey + "-empty",
					Icon:  icons.MessageSquare,
					Title: textFn,
				})
			}
		}
	}
	if p.Bool("aboveComposer", false) {
		aboveComposer = func() {
			h.slots.withTarget("abovecomposer", p.MountChildren)
		}
	}
	return emptySlot, aboveComposer
}

func bindChatPaneVisibilityBlur(box ui.Element, surfaceVisible func() bool) {
	if surfaceVisible == nil {
		return
	}
	uiCtx := ui.Current()
	firstVis := true
	ui.Watch(surfaceVisible, func(vis, prev bool) {
		if firstVis {
			firstVis = false
			return
		}
		if !vis && prev && uiCtx != nil {
			uiCtx.Post(func() {
				if box.Valid() && box.FocusWithin() && !ui.Untrack(surfaceVisible) {
					uiCtx.Blur()
				}
			})
		}
	})
}

func mountPlumeChatPane(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-chat")
	}
	// 每个挂载实例分配单调唯一 paneID，确保卸载或同表面多窗格切换时仅精准释放当前窗格而不误杀兄弟窗格。
	paneID := nextKey("plume-chat-pane")
	sessionIDFn := p.StringFunc("sessionId")
	placeholderFn := p.StringFunc("placeholder")
	readOnlyFn := p.BoolFunc("readOnly", false)
	hidePermission := p.Bool("hidePermission", false)

	var modelFn func() string
	if p.Has("model") {
		modelFn = p.StringFunc("model")
	}
	modelTipFn := p.StringFunc("modelTip")
	readOnlyModelBadge := p.Bool("readOnlyModelBadge", false) || modelFn != nil

	claimApprovals := true
	if p.Bool("noRequests", false) {
		claimApprovals = false
	} else if p.Has("claimApprovals") {
		claimApprovals = p.Bool("claimApprovals", true)
	}

	var waitingTextFn func() string
	if p.Has("waitingText") {
		waitingTextFn = p.StringFunc("waitingText")
	}
	emptySlot, aboveComposerSlot := resolveChatPaneSlots(p, h, baseKey)

	pluginID := h.PluginID
	surfaceID := h.SurfaceID
	var bindSeq uint64
	// 清理回调挂在组件外层作用域，仅释放当前 paneID，绝不波及同表面其他兄弟窗格。
	ui.OnCleanup(func() {
		bindSeq++
		if h.ReleaseChatPane != nil {
			h.ReleaseChatPane(pluginID, surfaceID, paneID)
		}
	})

	box := ui.Column().Key(baseKey).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip))
	p.ApplyStyle(box)

	// 常驻保活页切入后台隐藏态（visible=false）时，自动释放窗格内残留键盘焦点，避免隐藏输入框继续截获按键。
	bindChatPaneVisibilityBlur(box, h.SurfaceVisible)

	box.Children(func() {
		ui.DynamicOn(func() chatPaneRenderKey {
			return chatPaneRenderKey{
				sessionID:   strings.TrimSpace(sessionIDFn()),
				placeholder: strings.TrimSpace(placeholderFn()),
				modelTip:    strings.TrimSpace(modelTipFn()),
				readOnly:    readOnlyFn(),
			}
		}, func(k chatPaneRenderKey) {
			bindSeq++
			seq := bindSeq
			if h.BuildChatPane == nil {
				return
			}
			if !IsValidSessionID(k.sessionID) {
				if h.ReleaseChatPane != nil {
					if uiCtx := ui.Current(); uiCtx != nil {
						uiCtx.Post(func() {
							// 仅当未切入新代次且当前 sessionId 仍非法时释放，防止延迟 Post 误杀随后绑定的新会话。
							if seq != bindSeq || IsValidSessionID(strings.TrimSpace(ui.Untrack(sessionIDFn))) {
								return
							}
							h.ReleaseChatPane(pluginID, surfaceID, paneID)
						})
					}
				}
				return
			}
			h.BuildChatPane(pluginID, surfaceID, ChatPaneOptions{
				PaneID:             paneID,
				SessionID:          k.sessionID,
				Placeholder:        k.placeholder,
				ReadOnly:           k.readOnly,
				HidePermission:     hidePermission,
				Model:              modelFn,
				ReadOnlyModelBadge: readOnlyModelBadge,
				ModelTip:           k.modelTip,
				ClaimApprovals:     claimApprovals,
				WaitingText:        waitingTextFn,
				EmptySlot:          emptySlot,
				AboveComposerSlot:  aboveComposerSlot,
				Visible:            h.SurfaceVisible,
			})
		})
	})
}

// IsValidSessionID 校验外部 TSX 传入的会话 ID 格式：非空、长度不超 128 字节、无路径分隔符与控制字符。
func IsValidSessionID(raw string) bool {
	sid := strings.TrimSpace(raw)
	if sid == "" || len(sid) > maxChatPaneSessionIDLen || strings.Contains(sid, "..") {
		return false
	}
	for i := 0; i < len(sid); i++ {
		c := sid[i]
		if c < 0x20 || c == 0x7f || c == '/' || c == '\\' || c == ' ' || c == '\t' {
			return false
		}
	}
	return true
}
