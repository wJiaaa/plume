// state.go 定义「设置 › 插件」页面的独立 UI 状态与解耦 *state.App 的宿主契约。
package plugins

import (
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// State 维护「设置 › 插件」页当前展开的配置面板集合与最近一次切换错误提示。
type State struct {
	Expanded map[string]bool
	Error    string
}

// Host 由 settings/dialog 注入的宿主能力契约，使本包保持零 *state.App 依赖并支持纯无头测试。
type Host struct {
	Reduced           bool
	Catalog           func(m locales.Messages) []stateplugins.PluginOverview
	SetEnabled        func(pluginID string, enabled bool) error
	BuildSettingsBody func(pluginID string, c *ui.Context, p theme.Palette, m locales.Messages) bool
}

// StateFor 惰性初始化并从 *any 槽位取回强类型 *State，避免 state 包反向依赖本包。
func StateFor(slot *any) *State {
	if slot == nil {
		return &State{Expanded: map[string]bool{}}
	}
	if existing, ok := (*slot).(*State); ok && existing != nil {
		if existing.Expanded == nil {
			existing.Expanded = map[string]bool{}
		}
		return existing
	}
	st := &State{Expanded: map[string]bool{}}
	*slot = st
	return st
}

// IsExpanded 报告指定插件的内联设置面板当前是否处于展开态。
func (s *State) IsExpanded(id string) bool {
	if s == nil || s.Expanded == nil {
		return false
	}
	return s.Expanded[id]
}

// ToggleExpanded 切换指定插件的内联设置面板展开状态。
func (s *State) ToggleExpanded(id string) {
	if s == nil || id == "" {
		return
	}
	if s.Expanded == nil {
		s.Expanded = map[string]bool{}
	}
	if s.Expanded[id] {
		delete(s.Expanded, id)
		return
	}
	s.Expanded[id] = true
}

// ResetTransient 在切离插件设置页或关闭设置弹窗时清理一次性错误提示。
func (s *State) ResetTransient() {
	if s == nil {
		return
	}
	s.Error = ""
}
