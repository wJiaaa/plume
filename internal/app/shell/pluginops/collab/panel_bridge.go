// panel_bridge.go 定义协作宿主与右侧面板之间的窄桥接类型，由组合根注入实现，隔离 panel/frame 与 desktop/windows 依赖。
package collab

import (
	"encoding/json"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)

// PanelLayoutSnapshot 描述指定会话右侧面板的只读标签布局摘要，避免 collab 依赖 panel/frame。
type PanelLayoutSnapshot struct {
	Open        bool
	ActiveTabID int
	Tabs        []statewf.PanelTabRef
}

// PanelOpenRequest 描述打开或聚焦右侧多实例插件面板标签的窄参数。
type PanelOpenRequest struct {
	Kind      state.PanelTabKind
	Scope     statewf.PanelOwnerKey
	Key       string
	Multiple  bool
	OpenPanel bool
	// Title 与 InitialBlob 用于插件面板标签：标签标题与交给插件视图的初始上下文。
	Title       string
	InitialBlob json.RawMessage
}

// PanelBridge 由组合根注入与右侧面板/弹出窗交互的窄回调，隔离 panel/frame 与 desktop/windows 依赖。
type PanelBridge struct {
	CurrentScope             func() statewf.PanelOwnerKey
	LayoutSnapshot           func(sessionID string) PanelLayoutSnapshot
	MainTabIDsByKind         func(kind state.PanelTabKind) []int
	RebindTabKey             func(tabID int, newKey string) bool
	OpenTab                  func(req PanelOpenRequest) (statewf.PanelTabRef, bool)
	TogglePanelKindShortcut  func(kind state.PanelTabKind)
	ForceCloseMainTab        func(tabID int)
	PopoutTabRefs            func() []statewf.PanelTabRef
	CloseTab                 func(tabID int, force bool)
	OpenSubagentTab          func(sessionID, taskID string) (statewf.PanelTabRef, string, bool)
	ToggleSubagentTab        func(openTask func(sessionID, taskID string))
	AttachSubagentAutoReveal func(isEnabled func() bool, openTask func(parentID, taskID string)) func()
	// DeclarePageSession 记录插件独立页 pageID 显示时右侧面板跟随的会话；sessionID 为空表示取消。
	DeclarePageSession func(pageID, sessionID string)
}
