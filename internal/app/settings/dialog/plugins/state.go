// state.go 定义「设置 › 插件」页面的独立 UI 状态与解耦 *state.App 的宿主契约。
package plugins

import (
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// State 维护「设置 › 插件」页当前打开的插件二级详情标识与最近一次切换错误提示。
type State struct {
	SelectedPluginID string
	Error            string
}

// Host 由 settings/dialog 注入的宿主能力契约，使本包保持零 *state.App 依赖并支持纯无头测试。
type Host struct {
	Reduced           bool
	Catalog           func(m locales.Messages) []stateplugins.PluginOverview
	SetEnabled        func(pluginID string, enabled bool) error
	BuildSettingsBody func(pluginID string, c *ui.Context, p theme.Palette, m locales.Messages) bool
	OnOpenDetail      func(pluginID string)
	OnCloseDetail     func()
}

// StateFor 惰性初始化并从 *any 槽位取回强类型 *State，避免 state 包反向依赖本包。
func StateFor(slot *any) *State {
	if slot == nil {
		return &State{}
	}
	if existing, ok := (*slot).(*State); ok && existing != nil {
		return existing
	}
	st := &State{}
	*slot = st
	return st
}

// SelectedID 返回当前进入二级配置详情页的插件 ID；处于列表页时返回空串。
func (s *State) SelectedID() string {
	if s == nil {
		return ""
	}
	return s.SelectedPluginID
}

// InDetail 报告当前是否处于单个插件的二级配置详情页。
func (s *State) InDetail() bool {
	return s.SelectedID() != ""
}

// OpenDetail 进入指定插件的二级配置详情页，并清理上一视图遗留的一次性错误提示。
func (s *State) OpenDetail(id string) {
	if s == nil {
		return
	}
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return
	}
	s.SelectedPluginID = trimmed
	s.Error = ""
}

// CloseDetail 退出插件二级配置详情页返回列表，并清理一次性错误提示。
func (s *State) CloseDetail() {
	if s == nil {
		return
	}
	s.SelectedPluginID = ""
	s.Error = ""
}

// ResetTransient 在切离插件设置页或关闭设置弹窗时清理详情选中态与一次性错误提示。
func (s *State) ResetTransient() {
	if s == nil {
		return
	}
	s.SelectedPluginID = ""
	s.Error = ""
}
