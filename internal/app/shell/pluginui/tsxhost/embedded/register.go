// register.go 定义 embedded 组件子包的宿主窄回调契约并向 tsx.App 注册嵌入式原生表面标签。
package embedded

import (
	"fmt"
	"sync/atomic"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

var keySeq atomic.Uint64

// Hooks 封装嵌入式宿主原生表面组件所需的最小回调与身份上下文。
type Hooks struct {
	PluginID         string
	SurfaceID        string
	IsClosed         func() bool
	SurfaceVisible   func() bool
	MarkTrustedInput func()
	BuildChatPane    func(pluginID, surfaceID string, opts ChatPaneOptions)
	ReleaseChatPane  func(pluginID, surfaceID, paneID string)
	BuildRequests    func(pluginID, surfaceID string, opts RequestsOptions)
	BuildTurnTools   func(pluginID, surfaceID string, opts TurnToolsOptions)
	BuildListRow     func(spec pluginsurface.ListRowSpec)
	BuildTerminal    func(pluginID, surfaceID, streamID string, fontSize float32)
	SetTerminalFont  func(pluginID, streamID string, fontSize float32)
	SetTerminalTheme func(pluginID, streamID, themeJSON string)
	EditorTheme      func(theme.Palette) *editor.Theme
	slots            *slotRouter
}

func (h Hooks) isClosed() bool {
	return h.IsClosed != nil && h.IsClosed()
}

func (h Hooks) markTrustedInput() {
	if h.MarkTrustedInput != nil {
		h.MarkTrustedInput()
	}
}

func nextKey(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, keySeq.Add(1))
}

// Register 向指定 tsx.App 注册 PlumeChatPane、PlumeChatSlot、PlumeRequests、PlumeTurnTools、PlumeListRow、PlumeTerminal 与 PlumeDiff 组件。
func Register(app *tsx.App, h Hooks) {
	if h.slots == nil {
		h.slots = &slotRouter{}
	}
	tsx.TypedComponent[plumeChatPaneProps](app, "PlumeChatPane", func(p tsx.Props) { mountPlumeChatPane(p, h) })
	tsx.TypedComponent[plumeChatSlotProps](app, "PlumeChatSlot", func(p tsx.Props) { mountPlumeChatSlot(p, h) })
	tsx.TypedComponent[plumeRequestsProps](app, "PlumeRequests", func(p tsx.Props) { mountPlumeRequests(p, h) })
	tsx.TypedComponent[plumeTurnToolsProps](app, "PlumeTurnTools", func(p tsx.Props) { mountPlumeTurnTools(p, h) })
	tsx.TypedComponent[plumeListRowProps](app, "PlumeListRow", func(p tsx.Props) { mountPlumeListRow(p, h) })
	tsx.TypedComponent[plumeTerminalProps](app, "PlumeTerminal", func(p tsx.Props) { mountPlumeTerminal(p, h) })
	tsx.TypedComponent[plumeDiffProps](app, "PlumeDiff", func(p tsx.Props) { mountPlumeDiff(p, h) })
}
