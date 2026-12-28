// register.go 定义 embedded 组件子包的宿主窄回调契约并向 tsx.App 注册嵌入式原生表面标签。
package embedded

import (
	"fmt"
	"sync/atomic"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/ui/tokens/theme"
)

var keySeq atomic.Uint64

// Hooks 封装嵌入式宿主原生表面组件所需的最小回调与身份上下文。
type Hooks struct {
	PluginID        string
	SurfaceID       string
	IsClosed        func() bool
	SurfaceVisible  func() bool
	BuildChatPane   func(pluginID, surfaceID string, opts ChatPaneOptions)
	ReleaseChatPane func(pluginID, surfaceID string)
	// NewModelSelect 在当前组件作用域里建一个模型菜单渲染器，打开状态随作用域回收。
	NewModelSelect func(pluginID, surfaceID string) func(ModelSelectOptions)
	// BuildSessionRequests 在当前容器里渲染一组会话的请求卡，随所在节点卸载回收。
	BuildSessionRequests func(pluginID, surfaceID string, opts SessionRequestsOptions)
	// DeclarePanelScope 记下独立页显示时右侧面板的作用域。
	DeclarePanelScope func(pluginID, surfaceID string, spec PanelScopeSpec)
	EnterOverlay      func()
	LeaveOverlay      func()
	BuildTerminal     func(pluginID, surfaceID, streamID string, fontSize float32)
	SetTerminalFont   func(pluginID, streamID string, fontSize float32)
	SetTerminalTheme  func(pluginID, streamID, themeJSON string)
	EditorTheme       func(theme.Palette) *editor.Theme
}

func (h Hooks) isClosed() bool {
	return h.IsClosed != nil && h.IsClosed()
}

func (h Hooks) enterOverlay() {
	if h.EnterOverlay != nil {
		h.EnterOverlay()
	}
}

func (h Hooks) leaveOverlay() {
	if h.LeaveOverlay != nil {
		h.LeaveOverlay()
	}
}

func nextKey(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, keySeq.Add(1))
}

// Register 向指定 tsx.App 注册 PlumeChatPane、PlumeModelSelect、PlumeSessionRequests、PlumePanelScope、PlumeTerminal 与 PlumeDiff 宿主嵌入式表面组件。
func Register(app *tsx.App, h Hooks) {
	tsx.TypedComponent[plumeChatPaneProps](app, "PlumeChatPane", func(p tsx.Props) { mountPlumeChatPane(p, h) })
	tsx.TypedComponent[plumeModelSelectProps](app, "PlumeModelSelect", func(p tsx.Props) { mountPlumeModelSelect(p, h) })
	tsx.TypedComponent[plumeSessionRequestsProps](app, "PlumeSessionRequests", func(p tsx.Props) { mountPlumeSessionRequests(p, h) })
	tsx.TypedComponent[plumePanelScopeProps](app, "PlumePanelScope", func(p tsx.Props) { mountPlumePanelScope(p, h) })
	tsx.TypedComponent[plumeTerminalProps](app, "PlumeTerminal", func(p tsx.Props) { mountPlumeTerminal(p, h) })
	tsx.TypedComponent[plumeDiffProps](app, "PlumeDiff", func(p tsx.Props) { mountPlumeDiff(p, h) })
}
