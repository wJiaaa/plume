// runtime_attach.go 负责将外部插件目录角色策略、原生侧聊截断回调与活跃子智能体自动展板叠加到 L3 Service.AttachRuntime 上。
package collab

import (
	"sync/atomic"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	pluginruntime "plume/internal/plugin/runtime"
)

// AttachRuntime 同步外部插件目录策略并委托 L3 Service.AttachRuntime 挂载全部核心 Hook/级联清理，
// 同时叠加原生侧聊截断回调与活跃子智能体自动展板监听。
func (h *Host) AttachRuntime(pluginRT *pluginruntime.Runtime, store *session.Store) func() {
	if h == nil || h.Service == nil || h.rt == nil {
		return func() {}
	}
	if prev := h.detachPluginRuntime.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
	h.SyncAssistantPolicies(pluginRT)

	var baseFilter agent.SessionToolFilter
	if pluginRT != nil {
		baseFilter = pluginRT.ToolFilter()
	}
	detachCore := h.Service.AttachRuntime(store, baseFilter, h.deps.OnSessionTruncated)

	unsubTasks := func() {}
	if h.deps.Panels.AttachSubagentAutoReveal != nil {
		unsubTasks = h.deps.Panels.AttachSubagentAutoReveal(
			func() bool { return h.isPluginEnabled(subagentsModuleID) },
			h.OpenSubagentTask,
		)
	}

	var cleaned atomic.Bool
	var detachFn func()
	detachFn = func() {
		if !cleaned.CompareAndSwap(false, true) {
			return
		}
		h.detachPluginRuntime.CompareAndSwap(&detachFn, nil)
		unsubTasks()
		detachCore()
	}
	h.detachPluginRuntime.Store(&detachFn)
	return detachFn
}
