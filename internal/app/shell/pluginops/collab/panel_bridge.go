// panel_bridge.go 定义协作宿主与右侧面板之间的窄桥接类型（由组合根注入实现，隔离 panel/frame 与 desktop/windows 依赖），
// 以及把插件声明的面板作用域换成宿主状态的规整。
package collab

import (
	"path/filepath"
	"strings"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/engines/pluginsurface"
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
	// PluginID 与 Title 用于插件 panel 槽位的标签：打开后把 Title 记成这个标签的标题。
	PluginID string
	Title    string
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
	// DeclarePageScope 记录插件独立页 pageID 显示时右侧面板的作用域；scope.Key 为空表示取消借用。
	DeclarePageScope func(pageID string, scope state.PanelScope)
}

// panelScopeState 把插件声明的面板作用域换成宿主状态：项目与会话目录规整成干净的绝对路径，丢掉相对路径。
// 会话照声明全记下并标上 owner，用的时候再按此刻的会话列表只认 owner 自己的（state.App.PanelScopeSessions），
// 插件拿不到别人会话的后台任务，刚开的会话进了列表也不用等页面重新声明。
func panelScopeState(owner string, sc pluginsurface.PanelScope) state.PanelScope {
	out := state.PanelScope{Key: strings.TrimSpace(sc.Key), Owner: owner, Default: absDir(sc.Project), AddProject: sc.AddProject}
	for _, p := range sc.Projects {
		if dir := absDir(p.Path); dir != "" {
			out.Projects = append(out.Projects, state.PanelScopeProject{ID: strings.TrimSpace(p.ID), Name: strings.TrimSpace(p.Name), Dir: dir})
		}
	}
	for _, s := range sc.Sessions {
		if id := strings.TrimSpace(s.ID); id != "" {
			out.Sessions = append(out.Sessions, state.PanelScopeSession{
				ID: id, Label: strings.TrimSpace(s.Label), Member: strings.TrimSpace(s.Member), Dir: absDir(s.Dir),
			})
		}
	}
	return out
}

// absDir 返回规整后的绝对路径；空串或相对路径返回空串。
func absDir(dir string) string {
	if dir = strings.TrimSpace(dir); dir == "" || !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Clean(dir)
}
