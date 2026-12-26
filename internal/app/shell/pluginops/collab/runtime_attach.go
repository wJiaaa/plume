// runtime_attach.go 负责协作运行时 Hook 与存储级联订阅挂载，以及侧边聊天插件 KV 设置读写。
package collab

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/session"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
)

// AttachRuntime 恢复已落盘的角色策略，挂载角色策略过滤与 Hook、截断/删除级联订阅、活跃子智能体自动展板与定时调度器状态同步。
// 重复调用前会先执行上一次返回的反注册闭包，解除订阅时清空内存中的策略（落盘记录保留）、恢复先前工具过滤器并卸载 Hook。
func (h *Host) AttachRuntime(pluginRT *pluginruntime.Runtime, store *session.Store) func() {
	if h == nil || h.rt == nil {
		return func() {}
	}
	// 先解绑旧运行时挂载，避免重复装配导致多层工具过滤包装或重复存储订阅。
	if prev := h.detachRuntime.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}

	rt := h.rt
	if store == nil && rt.Data != nil {
		store = rt.Data.Store
	}
	h.roles.Restore(store)
	h.SyncAssistantPolicies(pluginRT)

	var detachAgent func()
	if rt.Agent != nil {
		detachAgent = h.roles.AttachAgent(rt.Agent, pluginRT, store)
	}

	parentQ := h.NewParentQueueOps(store, nil)
	runCascade := func(op, sid string, isDelete bool, fn func(context.Context) error) {
		// 因为 store 回调可能在主线程或后台触发，所以将含 CallUI 的级联停跑与清队交由受管后台任务执行，避免主线程自锁。
		h.spawnOp(10*time.Second, func(ctx context.Context, r *state.Runtime) {
			logCollabErr(op, sid, fn(ctx))
			r.Dispatch(func() {
				if h.app != nil {
					h.app.PanelSignals().BumpFrame()
					if isDelete {
						h.app.SidebarSignals().BumpSessions()
						h.app.ForgetSessionSignal(sid)
						h.app.BumpViewsRev()
					} else if sig := h.app.SessionSignal(sid); sig != nil {
						sig.BumpMessages()
						sig.BumpRunning()
						sig.BumpQueue()
					}
					h.app.SyncAnyRunning()
					for _, cp := range h.app.DraftPanes() {
						if cp != nil {
							cp.EnsureComposer().ComposerSignals().BumpDraft()
						}
					}
				}
			})
		})
	}

	unsubTrunc, unsubDel := func() {}, func() {}
	if store != nil {
		unsubTrunc = store.OnTruncated(func(sessionID string, removedToolCallIDs []string) {
			sid := strings.TrimSpace(sessionID)
			if sid == "" {
				return
			}
			copiedIDs := slices.Clone(removedToolCallIDs)
			runCascade("collab truncate cascade", sid, false, func(ctx context.Context) error {
				sum, sErr := store.Get(ctx, sid)
				isSide := sErr == nil && sum.IsChild() && strings.EqualFold(strings.TrimSpace(sum.Owner), collabsidechat.PluginID)
				var err error
				parentID, childID := sid, ""
				if isSide {
					parentID, childID = strings.TrimSpace(sum.ParentSessionID), sid
					_, err = parentQ.CascadeSideChatTruncated(ctx, parentID, childID, copiedIDs)
				} else {
					var truncRes capext.ParentCascadeResult
					truncRes, err = parentQ.CascadeParentTruncated(ctx, sid, copiedIDs)
					h.patchArchivedSessionsAsync(truncRes.ArchivedSessionIDs)
				}
				h.InvokeRunningPluginUIRPC(ctx, collabsidechat.PluginID, collabsidechat.PanelSlotID, parentID, collabsidechat.RPCSessionTruncated, map[string]any{
					"sessionId":          sid,
					"parentSessionId":    parentID,
					"childSessionId":     childID,
					"isSideChat":         isSide,
					"removedToolCallIds": copiedIDs,
				})
				return err
			})
		})
		unsubDel = store.OnDeleted(func(sessionID string) {
			sid := strings.TrimSpace(sessionID)
			if sid == "" {
				return
			}
			_ = h.roles.Clear(context.Background(), sid) // 内存 map 删除无外部错误
			if rt.Collab != nil && rt.Collab.SpawnedReports() != nil {
				rt.Collab.SpawnedReports().ForgetSession(sid)
			}
			runCascade("collab delete cascade", sid, true, func(ctx context.Context) error {
				_, err := parentQ.CascadeParentDeleted(ctx, sid)
				return err
			})
		})
	}

	unsubTasks := func() {}
	if h.deps.Panels.AttachSubagentAutoReveal != nil {
		unsubTasks = h.deps.Panels.AttachSubagentAutoReveal(
			func() bool { return h.isPluginEnabled(collabsubagents.PluginID) },
			h.OpenSubagentTask,
		)
	}
	unsubNativeRefresh := h.attachNativeSubagentRefresh(rt)

	var cleaned atomic.Bool
	var detachFn func()
	detachFn = func() {
		if !cleaned.CompareAndSwap(false, true) {
			return
		}
		h.detachRuntime.CompareAndSwap(&detachFn, nil)
		unsubNativeRefresh()
		unsubTasks()
		unsubTrunc()
		unsubDel()
		h.roles.ClearAll()
		if detachAgent != nil {
			detachAgent()
		}
	}
	h.detachRuntime.Store(&detachFn)
	return detachFn
}

func readSideChatSettingsFromStore(rt *pluginruntime.Runtime) (collabsidechat.Settings, bool) {
	var cfg collabsidechat.Settings
	if rt != nil {
		if raw, ok, err := rt.ReadPluginStoreKey(collabsidechat.PluginID, "settings"); err == nil && ok {
			_ = json.Unmarshal(raw, &cfg) // 空或损坏 JSON 保持零值，仍视为 KV 已有 settings 键
			return cfg, true
		}
	}
	return cfg, false
}

// SideChatDefaultModel 返回侧边聊天插件默认模型与启用状态。
// 运行期仅直读插件当前 KV Store，绝不回读历史 Prefs（K016 / G017）。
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
