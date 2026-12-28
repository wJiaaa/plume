// runtime_attach.go 负责将插件目录角色策略、过渡期插件截断通知与原生子智能体面板刷新叠加到 L3 Service.AttachRuntime 上，
// 以及侧边聊天插件过渡期 KV 设置读写。
package collab

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
	pluginruntime "plume/internal/plugin/runtime"
)

// AttachRuntime 同步插件目录策略并委托 L3 Service.AttachRuntime 挂载全部核心 Hook/级联清理，
// 同时叠加侧聊插件截断 RPC、活跃子智能体自动展板与外部原生子任务面板刷新。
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
	detachCore := h.Service.AttachRuntime(store, baseFilter, func(ctx context.Context, sid, parentID, childID string, isSideChat bool, removedToolCallIDs []string) {
		h.InvokeRunningPluginUIRPC(ctx, collabsidechat.PluginID, collabsidechat.PanelSlotID, parentID, collabsidechat.RPCSessionTruncated, map[string]any{
			"sessionId":          sid,
			"parentSessionId":    parentID,
			"childSessionId":     childID,
			"isSideChat":         isSideChat,
			"removedToolCallIds": removedToolCallIDs,
		})
	})

	unsubTasks := func() {}
	if h.deps.Panels.AttachSubagentAutoReveal != nil {
		unsubTasks = h.deps.Panels.AttachSubagentAutoReveal(
			func() bool { return h.isPluginEnabled(collabsubagents.PluginID) },
			h.OpenSubagentTask,
		)
	}
	unsubNativeRefresh := h.attachNativeSubagentRefresh(h.rt)

	var cleaned atomic.Bool
	var detachFn func()
	detachFn = func() {
		if !cleaned.CompareAndSwap(false, true) {
			return
		}
		h.detachPluginRuntime.CompareAndSwap(&detachFn, nil)
		unsubNativeRefresh()
		unsubTasks()
		detachCore()
	}
	h.detachPluginRuntime.Store(&detachFn)
	return detachFn
}

// attachNativeSubagentRefresh 订阅 TaskLedger，在存在外部引擎原生子任务（provider_native）更新时
// 以无锁合并方式通知运行中的 plume.subagents 刷新已挂载的右侧面板，避免高频 delta 产生 RPC 风暴。
func (h *Host) attachNativeSubagentRefresh(rt *state.Runtime) func() {
	if h == nil || rt == nil || rt.Collab == nil || rt.Collab.Tasks() == nil {
		return func() {}
	}
	ledger := rt.Collab.Tasks()
	var (
		dirtyParents sync.Map // parentSessionID(string) -> struct{}
		pumping      atomic.Bool
		stopped      atomic.Bool
	)
	var schedulePump func()
	schedulePump = func() {
		if stopped.Load() || !pumping.CompareAndSwap(false, true) {
			return
		}
		h.spawnOp(5*time.Second, func(ctx context.Context, _ *state.Runtime) {
			for !stopped.Load() {
				var batch []string
				dirtyParents.Range(func(k, _ any) bool {
					if pid, ok := k.(string); ok {
						dirtyParents.Delete(k)
						batch = append(batch, pid)
					}
					return true
				})
				for _, pid := range batch {
					if stopped.Load() || ctx.Err() != nil {
						break
					}
					h.InvokeRunningPluginUIRPC(ctx, collabsubagents.PluginID, collabsubagents.PanelSlotID, pid, "slot.invoke", map[string]any{
						"slotId":    collabsubagents.PanelSlotID,
						"slotKind":  string(pluginapi.UISlotPanel),
						"actionId":  "refresh_session",
						"sessionId": pid,
						"payload":   map[string]any{"parentSessionId": pid},
					})
				}
				pumping.Store(false)
				hasMore := false
				dirtyParents.Range(func(_, _ any) bool {
					hasMore = true
					return false
				})
				if !hasMore || stopped.Load() || ctx.Err() != nil {
					return
				}
				if !pumping.CompareAndSwap(false, true) {
					return
				}
			}
			pumping.Store(false)
		})
	}
	unsub := ledger.Subscribe(func(parentID string) {
		pid := strings.TrimSpace(parentID)
		if pid == "" || stopped.Load() || !h.isPluginEnabled(collabsubagents.PluginID) {
			return
		}
		hasNative := false
		for _, rec := range ledger.ListForParent(pid) {
			if rec.IsProviderNative() {
				hasNative = true
				break
			}
		}
		if !hasNative {
			return
		}
		dirtyParents.Store(pid, struct{}{})
		schedulePump()
	})
	return func() {
		stopped.Store(true)
		unsub()
	}
}

func readSideChatSettingsFromStore(rt *pluginruntime.Runtime) (collabsidechat.Settings, bool) {
	var cfg collabsidechat.Settings
	if rt != nil {
		if raw, ok, err := rt.ReadPluginStoreKey(collabsidechat.PluginID, "settings"); err == nil && ok {
			_ = json.Unmarshal(raw, &cfg)
			return cfg, true
		}
	}
	return cfg, false
}

// SideChatDefaultModel 返回侧边聊天插件默认模型与启用状态（运行期仅直读插件当前 KV Store）。
func (h *Host) SideChatDefaultModel() (string, bool) {
	if h == nil {
		return "", false
	}
	rt := h.pluginRuntime()
	if rt == nil {
		return "", false
	}
	cfg, _ := readSideChatSettingsFromStore(rt)
	return strings.TrimSpace(cfg.DefaultModelID), h.isPluginEnabled(collabsidechat.PluginID)
}

// SetSideChatDefaultModel 更新并持久化侧边聊天默认模型至插件 KV，同时按最新世代异步通知活跃插件实例刷新。
func (h *Host) SetSideChatDefaultModel(modelID string) error {
	if h == nil {
		return nil
	}
	rt := h.pluginRuntime()
	if rt == nil {
		return errors.New("plugin runtime unavailable")
	}
	cfg, _ := readSideChatSettingsFromStore(rt)
	cfg.DefaultModelID = strings.TrimSpace(modelID)
	raw, err := json.Marshal(cfg)
	if err == nil {
		err = rt.WritePluginStoreKey(collabsidechat.PluginID, "settings", raw)
	}
	if err == nil && h.isPluginEnabled(collabsidechat.PluginID) {
		h.scheduleSideChatDefaultModelSync(cfg.DefaultModelID)
	}
	return err
}
