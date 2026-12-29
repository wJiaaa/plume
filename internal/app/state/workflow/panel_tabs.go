// panel_tabs.go 定义右侧多标签面板的类型标识 PanelTabKind 及全部内建面板类型常量。
package workflow

// PanelTabKind 标识右侧多标签面板的类型（含内建类型与外部插件 ext:<plugin>:<slot> 类型）。
type PanelTabKind string

// 右侧面板内建标签页类型常量集合。
const (
	PanelStart      PanelTabKind = "start"
	PanelTerminal   PanelTabKind = "terminal"
	PanelFiles      PanelTabKind = "files"
	PanelPreview    PanelTabKind = "preview"
	PanelGit        PanelTabKind = "git"
	PanelReview     PanelTabKind = "review"
	PanelPlan       PanelTabKind = "plan"
	PanelTasks      PanelTabKind = "tasks"
	PanelBrowser    PanelTabKind = "browser"
	PanelWebPreview PanelTabKind = "web-preview"
	PanelSideChat   PanelTabKind = "side-chat"
	PanelSubagents  PanelTabKind = "subagents"
)
