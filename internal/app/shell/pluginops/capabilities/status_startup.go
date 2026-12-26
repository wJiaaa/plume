// status_startup.go 提供会话状态观察订阅（StartSessionStatusObserver / CollectSessionStatusSnaps）、
// 回合结果归一化（NormalizeHookOutcome）以及应用数据目录解析（ResolveAppDataDir）。
package capabilities

import (
	"cmp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	pluginruntime "plume/internal/plugin/runtime"
)

// StartSessionStatusObserver 须在 UI 主线程调用：基于 state.App 细粒度原生信号变化（零轮询、零锁）
// 追踪全部活跃/待审批/已完成/运行中会话状态摘要并推送至 SessionLiveHub；
// 当无任何已就绪 live 观察者时在扫描 state.App 前 O(1) 短路，实现零遍历开销。
// 返回 syncReady（目录变更后向新就绪 observe="all"/"owned" 插件定向补发初态）与幂等 stop 函数。
func StartSessionStatusObserver(a *state.App, pluginRT *pluginruntime.Runtime) (syncReady func(), stop func()) {
	if a == nil || pluginRT == nil {
		return func() {}, func() {}
	}
	hub := pluginRT.LiveHub()
	if hub == nil {
		return func() {}, func() {}
	}
	fallbackTimes := func(sid string) (int64, int64) {
		return turnhost.SessionViewTimestamps(a.Views[sid], false)
	}
	if pluginRT.HasReadyLiveObservers() {
		hub.SyncStatusBatch(CollectSessionStatusSnaps(a), fallbackTimes)
	}
	var disposed atomic.Bool
	firstSync := true
	type statusObsKey struct {
		sidebar, overlays, approvals, views, runningSum uint64
		anyRunning                                      bool
		stage                                           state.StageNavSnapshot
	}
	ui.Watch(func() statusObsKey {
		if disposed.Load() {
			return statusObsKey{}
		}
		var runningSum uint64
		for sid, v := range a.Views {
			if sid != "" && v != nil {
				runningSum += a.ViewSignal(sid, v).WatchRunning()
			}
		}
		return statusObsKey{
			sidebar:    a.SidebarSignals().WatchSessions(),
			overlays:   a.Signals.Watch(kit.DomainOverlays),
			approvals:  a.WatchApprovalsRev(),
			views:      a.WatchViewsRev(),
			runningSum: runningSum,
			anyRunning: a.WatchAnyRunning(),
			stage:      a.WatchStageNav(),
		}
	}, func(_, _ statusObsKey) {
		// 因为 ui.Watch 挂载时会同步跑一次 apply，初态已按需同步给 LiveHub，所以跳过首帧避免重复广播。
		if disposed.Load() || firstSync {
			firstSync = false
			return
		}
		// 无已就绪观察者时直接 O(1) 短路，严禁在热路径空扫 state.App 视图与审批集合。
		if !pluginRT.HasReadyLiveObservers() {
			return
		}
		hub.SyncStatusBatch(CollectSessionStatusSnaps(a), fallbackTimes)
	})
	syncReady = func() {
		if disposed.Load() || !pluginRT.HasReadyLiveObservers() {
			return
		}
		hub.SyncReadyObservers(func() map[string]pluginruntime.LiveStatusInput {
			return CollectSessionStatusSnaps(a)
		})
	}
	return syncReady, func() { disposed.Store(true) }
}

// CollectSessionStatusSnaps 须在 UI 主线程调用：汇总当前活动/可见窗格/分屏、待审批、已完成与运行中会话的状态快照。
func CollectSessionStatusSnaps(a *state.App) map[string]pluginruntime.LiveStatusInput {
	out := map[string]pluginruntime.LiveStatusInput{}
	if a == nil {
		return out
	}
	visibleIDs := slices.Concat(
		[]string{a.CurrentID},
		a.Composer.Panes.VisibleSessionIDs(),
		a.VisibleStageSessionIDs(),
	)
	for _, sid := range visibleIDs {
		if sid != "" {
			st := out[sid]
			st.Active = true
			out[sid] = st
		}
	}
	for _, pa := range a.AgentRuntime.Approvals {
		if pa != nil && pa.Req.SessionID != "" {
			st := out[pa.Req.SessionID]
			st.WaitingCount++
			out[pa.Req.SessionID] = st
		}
	}
	for sid, act := range a.SessionList.Activity {
		if sid != "" && act == state.ActivityDone {
			st := out[sid]
			st.Done = true
			out[sid] = st
		}
	}
	for sid, v := range a.Views {
		if sid != "" && v != nil {
			st, exists := out[sid]
			if v.Cancel != nil || exists {
				st.Running = v.Cancel != nil
				st.StartedAtMs, st.FinishedAtMs = turnhost.SessionViewTimestamps(v, st.Running)
				out[sid] = st
			}
		}
	}
	return out
}

// NormalizeHookOutcome 将内部回合结束原因归一化为公共插件协议定义的 HookOutcome 枚举值。
func NormalizeHookOutcome(raw string) pluginapi.HookOutcome {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(pluginapi.OutcomeCancelled), "canceled":
		return pluginapi.OutcomeCancelled
	case string(pluginapi.OutcomeFailed), "error", "max_turns", "stalled":
		return pluginapi.OutcomeFailed
	default:
		return pluginapi.OutcomeCompleted
	}
}

// ResolveAppDataDir 解析应用运行数据目录（优先取 App.DataDir，缺省回退 App.RT.Data.DataDir）。
func ResolveAppDataDir(a *state.App) string {
	if a == nil {
		return ""
	}
	if a.RT != nil && a.RT.Data != nil {
		return cmp.Or(strings.TrimSpace(a.DataDir), strings.TrimSpace(a.RT.Data.DataDir))
	}
	return strings.TrimSpace(a.DataDir)
}
