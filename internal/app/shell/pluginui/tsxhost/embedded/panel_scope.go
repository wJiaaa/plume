// panel_scope.go 实现 <PlumePanelScope>：插件独立页声明右侧面板该看哪些项目和会话，本身不画任何东西。
package embedded

import (
	"encoding/json"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"
)

const (
	maxPanelScopeBytes    = 64 << 10
	maxPanelScopeProjects = 64
	maxPanelScopeSessions = 256
)

// PanelScopeSpec 是插件独立页显示时右侧面板的作用域；Key 为空表示不借用面板。
type PanelScopeSpec struct {
	// Key 区分页面里各自借用面板的对象（例如群 ID），面板按它分开记住标签布局。
	Key string `json:"key"`
	// Project 是默认选中的项目目录，用户手动切换过就不再跟着变。
	Project  string              `json:"project,omitempty"`
	Projects []PanelScopeProject `json:"projects,omitempty"`
	Sessions []PanelScopeSession `json:"sessions,omitempty"`
	// AddProject 非 nil 时项目菜单末尾多一项「添加工作项目」。
	AddProject func() `json:"-"`
}

// PanelScopeProject 是面板顶部能切换的一个项目，Path 须是绝对路径。
type PanelScopeProject struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Path string `json:"path"`
}

// PanelScopeSession 是作用域里的一个会话，「后台任务」汇总它们；不归本插件的会话由宿主略过。
type PanelScopeSession struct {
	ID     string `json:"id"`
	Label  string `json:"label,omitempty"`
	Member string `json:"member,omitempty"`
	Dir    string `json:"dir,omitempty"`
}

type plumePanelScopeProps struct {
	Key string `json:"key,omitempty"`
	// Scope 是 PanelScopeSpec 的 JSON，空串表示不借用面板。
	Scope string `json:"scope,omitempty"`
}

// parsePanelScope 解析作用域；为空、超限或写错都按不借用处理。
func parsePanelScope(raw string) PanelScopeSpec {
	raw = strings.TrimSpace(raw)
	var out PanelScopeSpec
	if raw == "" || len(raw) > maxPanelScopeBytes || json.Unmarshal([]byte(raw), &out) != nil {
		return PanelScopeSpec{}
	}
	if out.Key = strings.TrimSpace(out.Key); out.Key == "" {
		return PanelScopeSpec{}
	}
	out.Projects = out.Projects[:min(len(out.Projects), maxPanelScopeProjects)]
	out.Sessions = out.Sessions[:min(len(out.Sessions), maxPanelScopeSessions)]
	return out
}

func mountPlumePanelScope(p tsx.Props, h Hooks) {
	if h.isClosed() || h.DeclarePanelScope == nil {
		return
	}
	scopeFn, add := p.StringFunc("scope"), p.Callback("onAddProject")
	c, gone := ui.Current(), false
	// 离开页面不取消声明：切回来的首帧就要有面板开关，否则顶栏会闪一下。
	ui.OnCleanup(func() { gone = true })
	ui.Watch(scopeFn, func(raw, _ string) {
		spec := parsePanelScope(raw)
		if add != nil {
			spec.AddProject = func() { add() }
		}
		// 声明会改宿主的布局状态，放到下一拍，避免在构建体里同步写信号。
		c.Post(func() {
			if !gone {
				h.DeclarePanelScope(h.PluginID, h.SurfaceID, spec)
			}
		})
	})
}
