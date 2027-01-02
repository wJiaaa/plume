// contracts_panel.go 定义右侧多标签面板扩展槽的纯值规格、可用性上下文、内容请求与动态标签元数据。
// 所有结构体仅使用基础类型与低层 UI 句柄，绝不引用 *state.App。
package plugins

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// PanelAvailabilityContext 描述判定面板当前能否新开的上下文（对齐 Electron PanelAvailabilityContext）。
type PanelAvailabilityContext struct {
	// Session 表示当前是否已打开真实会话；新对话首条发送前为 false。
	Session bool
	// CWD 表示当前会话或新对话所在的工作目录；未关联项目时为空。
	CWD string
	// PluginPage 表示面板此刻借给了插件独立页（作用域不是真实会话，Session 为假）：文件与 git 照常按 CWD 可用，
	// 依赖单个会话的面板（轨迹、侧边聊天等）不可用。
	PluginPage bool
	// ScopeSessions 表示借用面板的插件页在作用域里列了会话：「后台任务」汇总这些会话的任务。
	ScopeSessions bool
}

// PluginPanelSpec 声明插件向右侧多标签面板注册的一个面板类型。
type PluginPanelSpec struct {
	Kind         string
	Title        string
	Description  string
	Icon         *ui.SVG
	ShortcutHint string
	ShortcutMods ui.Modifiers
	ShortcutKey  ui.Key
	TailKey      ui.Key
	Multiple     bool
	Order        int
	// Available 判定当前上下文是否允许新开该面板；nil 表示始终可用。
	Available func(ctx PanelAvailabilityContext) bool
}

// PluginComposerShortcutSpec 声明插件向输入框工具栏注册的应用内快捷键绑定。
type PluginComposerShortcutSpec struct {
	PluginID     string
	SlotID       string
	ShortcutHint string
	ShortcutMods ui.Modifiers
	ShortcutKey  ui.Key
}

// PanelBodyReq 描述右侧面板渲染单个插件标签页内容时的纯值上下文。
// 显式携带 SessionID、PanelW 与 Shown，使面板内容与单双屏布局解耦。
type PanelBodyReq struct {
	TabID          int
	TabKey         string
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

// PanelInlineTab 描述多子标签插件（如内置浏览器）投影到顶层面板标签栏的单个平级子标签。
// 仅承载纯值、位图/图标与动作回调，确保外层顶栏与独立弹出窗零反向依赖地呈现单行一体化导航栏。
type PanelInlineTab struct {
	ID                string
	Title             string
	Tooltip           string
	Icon              *ui.SVG
	Favicon           *ui.Bitmap
	BadgeText         string
	BadgeColorIdx     int
	Active            bool
	Sleeping          bool
	Closable          bool
	Audible           bool
	AudioMuted        bool
	AgentColors       []int
	AgentQueued       []bool
	AgentCount        int
	OnSelect          func()
	OnClose           func()
	OnToggleMute      func()
	OnMoveToNewWindow func()
}

// PanelTabMeta 描述插件为单个顶层面板标签页提供的动态标题、悬停提示、未读圆点与可选内联展平子标签。
type PanelTabMeta struct {
	Title   string
	Tooltip string
	Unread  bool
	// InlineTabs 非空时，顶层面板标签栏与独立弹出窗顶栏将直接把子标签展平为平级顶栏标签，消除双重导航栏。
	InlineTabs []PanelInlineTab
	// OnNewInlineTab 在独立弹出窗等单插件顶栏中响应「+」按钮新建一个子标签。
	OnNewInlineTab func()
	// OnNewWindow 在独立弹出窗顶栏响应「新建独立窗口」按钮直接拉起同插件的新独立窗口。
	OnNewWindow func()
	// Watch 可选订阅插件局部高频状态变更（如多 Agent 指示点、音频与网页标题/Favicon 刷新），
	// 使顶栏内联标签微粒度自刷新而不触发全窗面板框架信号（FrameRev）重排。
	Watch func(c *ui.Context, fn func()) func()
}
