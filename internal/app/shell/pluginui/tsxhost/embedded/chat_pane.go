// chat_pane.go 实现受限嵌入式聊天窗格 <PlumeChatPane>、命名插槽标记 <PlumeChatSlot> 与安全会话标识校验 IsValidSessionID。
package embedded

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
)

const (
	maxChatPaneSessionIDLen = 128
	chatSlotEmpty           = "empty"
	chatSlotAboveComposer   = "abovecomposer"
)

// ChatPaneOptions 描述外部 TSX 视图嵌入受控专属会话聊天窗格（PlumeChatPane）的配置参数。
type ChatPaneOptions struct {
	PaneID             string
	SessionID          string
	Title              string
	Placeholder        string
	ReadOnly           bool
	HidePermission     bool
	Model              func() string
	ReadOnlyModelBadge bool
	ModelTip           string
	ClaimApprovals     bool
	WaitingText        func() string
	Popout             bool
	EmptySlot          func()
	AboveComposerSlot  func()
	Visible            func() bool
}

type plumeChatPaneProps struct {
	Key                string `json:"key,omitempty"`
	PaneID             string `json:"paneId,omitempty"`
	SessionID          string `json:"sessionId"`
	Title              string `json:"title,omitempty"`
	Placeholder        string `json:"placeholder,omitempty"`
	ReadOnly           bool   `json:"readOnly,omitempty"`
	HidePermission     bool   `json:"hidePermission,omitempty"`
	Model              string `json:"model,omitempty"`
	ModelTip           string `json:"modelTip,omitempty"`
	ReadOnlyModelBadge bool   `json:"readOnlyModelBadge,omitempty"`
	NoRequests         bool   `json:"noRequests,omitempty"`
	ClaimApprovals     bool   `json:"claimApprovals,omitempty"`
	WaitingText        string `json:"waitingText,omitempty"`
	Popout             bool   `json:"popout,omitempty"`
	EmptySlot          any    `json:"emptySlot,omitempty"`
	AboveComposer      bool   `json:"aboveComposer,omitempty"`
}

type plumeChatSlotProps struct {
	Name string `json:"name"`
}

type chatPaneRenderKey struct {
	paneID      string
	sessionID   string
	title       string
	placeholder string
	modelTip    string
	readOnly    bool
}

// slotRouter 在单个 TSX 表面内同步路由 <PlumeChatSlot name="empty"|"aboveComposer"> 的挂载目标，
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

func mountPlumeChatSlot(p tsx.Props, h Hooks) {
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
					ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
						h.slots.withTarget(chatSlotEmpty, p.MountChildren)
					})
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
			h.slots.withTarget(chatSlotAboveComposer, p.MountChildren)
		}
	}
	return emptySlot, aboveComposer
}

func resolveChatPaneID(pluginID, surfaceID, explicit, fallback string) string {
	clean := strings.TrimSpace(explicit)
	if clean == "" {
		return fallback
	}
	return "plugin-chat-" + strings.TrimSpace(pluginID) + "-" + strings.TrimSpace(surfaceID) + "-" + clean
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
	// 默认每个挂载实例分配单调唯一 paneID；显式传 paneId 时拼接插件与表面作用域，绝不误杀兄弟窗格。
	fallbackPaneID := nextKey("plume-chat-pane")
	paneIDFn := p.StringFunc("paneId")
	sessionIDFn := p.StringFunc("sessionId")
	titleFn := p.StringFunc("title")
	placeholderFn := p.StringFunc("placeholder")
	readOnlyFn := p.BoolFunc("readOnly", false)
	hidePermission := p.Bool("hidePermission", false)
	popout := p.Bool("popout", false)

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
		rawWaitFn := p.StringFunc("waitingText")
		waitingTextFn = func() string { return strings.TrimSpace(rawWaitFn()) }
	}
	emptySlot, aboveComposerSlot := resolveChatPaneSlots(p, h, baseKey)

	pluginID := h.PluginID
	surfaceID := h.SurfaceID
	activePaneID := resolveChatPaneID(pluginID, surfaceID, ui.Untrack(paneIDFn), fallbackPaneID)
	var bindSeq uint64
	// 清理回调挂在组件外层作用域，仅释放当前 paneID，绝不波及同表面其他兄弟窗格。
	ui.OnCleanup(func() {
		bindSeq++
		if h.ReleaseChatPane != nil && activePaneID != "" {
			h.ReleaseChatPane(pluginID, surfaceID, activePaneID)
		}
	})

	box := ui.Column().Key(baseKey).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip))
	p.ApplyStyle(box)

	// 常驻保活页切入后台隐藏态（visible=false）时，自动释放窗格内残留键盘焦点，避免隐藏输入框继续截获按键。
	bindChatPaneVisibilityBlur(box, h.SurfaceVisible)

	box.Children(func() {
		ui.DynamicOn(func() chatPaneRenderKey {
			return chatPaneRenderKey{
				paneID:      resolveChatPaneID(pluginID, surfaceID, paneIDFn(), fallbackPaneID),
				sessionID:   strings.TrimSpace(sessionIDFn()),
				title:       strings.TrimSpace(titleFn()),
				placeholder: strings.TrimSpace(placeholderFn()),
				modelTip:    strings.TrimSpace(modelTipFn()),
				readOnly:    readOnlyFn(),
			}
		}, func(k chatPaneRenderKey) {
			bindSeq++
			seq := bindSeq
			prevPaneID := activePaneID
			activePaneID = k.paneID
			if prevPaneID != "" && prevPaneID != k.paneID && h.ReleaseChatPane != nil {
				if uiCtx := ui.Current(); uiCtx != nil {
					oldID := prevPaneID
					uiCtx.Post(func() {
						if activePaneID != oldID {
							h.ReleaseChatPane(pluginID, surfaceID, oldID)
						}
					})
				}
			}
			if h.BuildChatPane == nil {
				return
			}
			if !IsValidSessionID(k.sessionID) {
				if h.ReleaseChatPane != nil {
					if uiCtx := ui.Current(); uiCtx != nil {
						curPane := k.paneID
						uiCtx.Post(func() {
							// 仅当未切入新代次且当前 sessionId 仍非法时释放，防止延迟 Post 误杀随后绑定的新会话。
							if seq != bindSeq || IsValidSessionID(strings.TrimSpace(ui.Untrack(sessionIDFn))) {
								return
							}
							h.ReleaseChatPane(pluginID, surfaceID, curPane)
						})
					}
				}
				return
			}
			h.BuildChatPane(pluginID, surfaceID, ChatPaneOptions{
				PaneID:             k.paneID,
				SessionID:          k.sessionID,
				Title:              k.title,
				Placeholder:        k.placeholder,
				ReadOnly:           k.readOnly,
				HidePermission:     hidePermission,
				Model:              modelFn,
				ReadOnlyModelBadge: readOnlyModelBadge,
				ModelTip:           k.modelTip,
				ClaimApprovals:     claimApprovals,
				WaitingText:        waitingTextFn,
				Popout:             popout,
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
