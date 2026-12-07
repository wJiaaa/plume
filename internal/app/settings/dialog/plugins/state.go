// state.go 定义「设置 › 插件」页面的独立 UI 状态、MyGo 1.0 响应式信号与解耦 *state.App 的宿主契约。
package plugins

import (
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// State 维护「设置 › 插件」页当前展开的配置面板集合、最近一次切换错误提示及内部 1.0 细粒度响应式信号。
// 外部直接修改导出字段或目录源更新后可调用 Notify() 驱动界面增量刷新。
type State struct {
	Expanded map[string]bool
	Error    string

	// 内部 MyGo 1.0 响应式信号（惰性初始化，仅在主 UI 线程读写）。
	pageRev      *ui.Signal[uint64]
	errSig       *ui.Signal[string]
	expandedSigs map[string]*ui.Signal[bool]
}

// Host 由 settings/dialog 注入的宿主能力契约，使本包保持零 *state.App 依赖并支持纯无头测试。
type Host struct {
	Reduced           bool
	Catalog           func(m locales.Messages) []stateplugins.PluginOverview
	SetEnabled        func(pluginID string, enabled bool) error
	BuildSettingsBody func(pluginID string, p theme.Palette, m locales.Messages) bool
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

func (s *State) ensureSignals() {
	if s == nil {
		return
	}
	if s.Expanded == nil {
		s.Expanded = map[string]bool{}
	}
	if s.pageRev == nil {
		s.pageRev = ui.NewSignal(uint64(0))
		s.errSig = ui.NewSignal(s.Error)
		s.expandedSigs = map[string]*ui.Signal[bool]{}
	}
}

func (s *State) expandedSignal(id string) *ui.Signal[bool] {
	s.ensureSignals()
	if sig, ok := s.expandedSigs[id]; ok && sig != nil {
		return sig
	}
	sig := ui.NewSignal(s.IsExpanded(id))
	s.expandedSigs[id] = sig
	return sig
}

// Notify 将导出字段（Expanded/Error）与最新插件目录变更同步到内部响应式信号并触发页面增量刷新。
func (s *State) Notify() {
	if s == nil || s.pageRev == nil {
		return
	}
	if s.errSig.Peek() != s.Error {
		s.errSig.Set(s.Error)
	}
	for id, sig := range s.expandedSigs {
		want := s.IsExpanded(id)
		if sig.Peek() != want {
			sig.Set(want)
		}
	}
	s.pageRev.Set(s.pageRev.Peek() + 1)
}

func (s *State) notifyPage() {
	if s == nil || s.pageRev == nil {
		return
	}
	s.pageRev.Set(s.pageRev.Peek() + 1)
}

func (s *State) setError(msg string) {
	if s == nil {
		return
	}
	s.Error = msg
	if s.errSig != nil && s.errSig.Peek() != msg {
		s.errSig.Set(msg)
	}
}

// IsExpanded 报告指定插件的内联设置面板当前是否处于展开态。
func (s *State) IsExpanded(id string) bool {
	if s == nil || s.Expanded == nil {
		return false
	}
	return s.Expanded[id]
}

// SetExpanded 设置指定插件的内联设置面板展开状态并同步响应式信号。
func (s *State) SetExpanded(id string, expanded bool) {
	if s == nil || id == "" {
		return
	}
	if s.Expanded == nil {
		s.Expanded = map[string]bool{}
	}
	if expanded {
		s.Expanded[id] = true
	} else {
		delete(s.Expanded, id)
	}
	if sig := s.expandedSigs[id]; sig != nil && sig.Peek() != expanded {
		sig.Set(expanded)
	}
}

// ToggleExpanded 切换指定插件的内联设置面板展开状态并同步响应式信号。
func (s *State) ToggleExpanded(id string) {
	if s == nil || id == "" {
		return
	}
	s.SetExpanded(id, !s.IsExpanded(id))
}

// ResetTransient 在切离插件设置页或关闭设置弹窗时清理一次性错误提示。
func (s *State) ResetTransient() {
	if s == nil {
		return
	}
	s.setError("")
}
