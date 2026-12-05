// contracts_panel.go 定义右侧多标签面板扩展槽（PanelTabContributor）及其可用性、动态标签元数据与关闭确认扩展接口。
// 所有方法签名仅使用基础类型、纯值请求结构体与低层 UI 接口，绝不引用 *state.App。
package plugins

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// PanelAvailabilityContext 描述判定面板当前能否新开的上下文（对齐 Electron PanelAvailabilityContext）。
type PanelAvailabilityContext struct {
	// Session 表示当前是否已打开真实会话；新对话首条发送前为 false。
	Session bool
	// CWD 表示当前会话或新对话所在的工作目录；未关联项目时为空。
	CWD string
}

// PluginPanelSpec 声明内置插件向右侧多标签面板注册的一个面板类型。
type PluginPanelSpec struct {
	Kind         string
	Title        string
	Description  string
	Icon         *ui.SVG
	ShortcutHint string
	TailKey      ui.Key
	Multiple     bool
	Order        int
	// Available 判定当前上下文是否允许新开该面板；nil 表示始终可用。
	Available func(ctx PanelAvailabilityContext) bool
}

// IsAvailable 报告该面板类型在给定上下文下是否允许新开。
func (s PluginPanelSpec) IsAvailable(ctx PanelAvailabilityContext) bool {
	return s.Available == nil || s.Available(ctx)
}

// PanelBodyReq 描述右侧面板渲染单个插件标签页内容时的纯值上下文。
// 显式携带 SessionID、PanelW 与 Shown，使面板内容与单双屏布局解耦。
type PanelBodyReq struct {
	TabID          int
	Kind           string
	SessionID      string
	OwnerSessionID string
	CWD            string
	PanelW         float32
	PanelH         float32
	Popout         bool
	Shown          bool
	WindowID       string
	NewWebView     func(mygo.WebViewOptions) *mygo.WebView
}

// PanelTabMeta 描述插件为单个顶层面板标签页提供的动态标题与未读圆点（对齐 Electron setTitle/setUnread）。
type PanelTabMeta struct {
	Title  string
	Unread bool
}

// 5. PanelTabContributor 向右侧工具面板贡献自定义标签页。
type PanelTabContributor interface {
	PanelSpecs(m locales.Messages) []PluginPanelSpec
	BuildPanelBody(c *ui.Context, p theme.Palette, m locales.Messages, req PanelBodyReq)
	CleanupPanelTab(tabID int, kind string)
	PanelConsumesEscape(c *ui.Context, tabID int, kind string) bool
}

// PanelTabMetaProvider 可由 PanelTabContributor 按需实现，按顶层标签页 ID 提供动态标题与未读圆点状态。
type PanelTabMetaProvider interface {
	PanelTabMeta(tabID int, kind string, m locales.Messages) (PanelTabMeta, bool)
}

// PanelTabCloseGuard 可由 PanelTabContributor 按需实现，拦截顶层面板标签页关闭（对齐 Electron PanelProps.onClose）。
// InterceptClosePanelTab 返回 true 表示由插件接管（例如弹出关闭确认框并在确认后调用 confirmClose），返回 false 表示宿主立即关闭。
type PanelTabCloseGuard interface {
	InterceptClosePanelTab(c *ui.Context, tabID int, kind string, confirmClose func(c *ui.Context)) bool
	BuildPanelTabOverlay(c *ui.Context, p theme.Palette, m locales.Messages)
}
