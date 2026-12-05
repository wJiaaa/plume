// event_bridge.go 桥接内置插件注册表与外部插件微内核（目录快照合并、外部只读 Hook 异步转发、启停态双向同步及主壳事件发布辅助）。
package builtin

import (
	"context"
	"strings"
	"sync/atomic"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	pluginruntime "plume/internal/plugin/runtime"
)

// AttachExternalRuntime 将外部插件运行时的只读目录快照与有界异步 Hook 转发通道接入内置插件注册表。
// 当 rt 为 nil 时清空外部目录提供者与转发钩子，确保重复调用幂等。
func AttachExternalRuntime(reg *stateplugins.Registry, rt *pluginruntime.Runtime) {
	if reg == nil {
		return
	}
	if rt == nil {
		reg.SetExternalProvider(nil)
		reg.SetExternalEventHook(nil)
		return
	}
	reg.SetExternalProvider(func() []stateplugins.PluginOverview {
		entries := rt.CatalogSnapshot()
		if len(entries) == 0 {
			return nil
		}
		out := make([]stateplugins.PluginOverview, 0, len(entries))
		for _, entry := range entries {
			out = append(out, mapExternalOverview(entry))
		}
		return out
	})
	reg.SetExternalEventHook(func(ev stateplugins.SessionEvent) {
		forwardEventToExternalRuntime(rt, ev)
	})
}

func mapExternalOverview(e pluginruntime.ExternalPluginEntry) stateplugins.PluginOverview {
	name := strings.TrimSpace(e.Name)
	if name == "" {
		name = e.ID
	}
	return stateplugins.PluginOverview{
		ID:          e.ID,
		Name:        name,
		Version:     e.Version,
		Source:      stateplugins.SourceExternal,
		Category:    stateplugins.CategoryExtension,
		Status:      mapExternalStatus(e.Status),
		Reason:      e.Reason,
		CanDisable:  false,
		HasSettings: false,
		ToolCount:   e.ToolCount,
	}
}

func mapExternalStatus(raw string) stateplugins.PluginStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "enabled":
		return stateplugins.StatusEnabled
	case "disabled":
		return stateplugins.StatusDisabled
	default:
		return stateplugins.StatusUnavailable
	}
}

func forwardEventToExternalRuntime(rt *pluginruntime.Runtime, ev stateplugins.SessionEvent) {
	if rt == nil {
		return
	}
	switch ev.Kind {
	case stateplugins.EventSessionOpened, stateplugins.EventSessionClosed, stateplugins.EventTurnFinished:
	default:
		return
	}
	sid := strings.TrimSpace(ev.SessionID)
	if sid == "" {
		return
	}
	payload := map[string]any{
		"sessionId": sid,
	}
	if ev.Kind == stateplugins.EventTurnFinished {
		if tid := strings.TrimSpace(ev.TurnID); tid != "" {
			payload["turnId"] = tid
		}
		if out := strings.TrimSpace(ev.Outcome); out != "" {
			payload["outcome"] = out
		}
	}
	if len(ev.Metadata) > 0 {
		if eid := strings.TrimSpace(ev.Metadata["eventId"]); eid != "" {
			payload["eventId"] = eid
		}
	}
	rt.EmitHook(context.Background(), string(ev.Kind), payload)
}

// attachStateSync 监听内置插件热启停状态变更：实时同步 agent.Registry，并在启动完成后持久化至 a.Prefs。
func attachStateSync(a *state.App, reg *stateplugins.Registry, persistReady *atomic.Bool, syncer *runtimeSync) {
	if reg == nil {
		return
	}
	reg.SetStateChangeHook(func(pluginID string, enabled bool) {
		if a == nil {
			return
		}
		if a.Agent != nil && a.Agent.Registry() != nil {
			a.Agent.Registry().SetPluginEnabled(pluginID, enabled)
		}
		if persistReady == nil || !persistReady.Load() {
			return
		}
		if syncer != nil {
			syncer.prefsMu.Lock()
			defer syncer.prefsMu.Unlock()
		}
		a.Prefs.SetPluginEnabled(pluginID, enabled)
		a.SavePreferences()
	})
}

// PublishEvent 在插件注册表已就绪时安全广播只读会话生命周期事件（a 或 Plugins 为 nil 时为空操作）。
func PublishEvent(a *state.App, ev stateplugins.SessionEvent) {
	if a == nil || a.AgentRuntime.Plugins == nil {
		return
	}
	a.AgentRuntime.Plugins.PublishEvent(ev)
}

func buildSessionMetaEvent(a *state.App, kind stateplugins.SessionEventKind, sessionID string) stateplugins.SessionEvent {
	ev := stateplugins.SessionEvent{
		Kind:      kind,
		SessionID: sessionID,
	}
	if a == nil || sessionID == "" {
		return ev
	}
	ev.CWD = a.SessionCWD(sessionID)
	if s, ok := a.FindSession(sessionID); ok {
		ev.ParentID = s.ParentID()
		ev.ProjectID = s.ProjectID
	}
	return ev
}

// PublishSessionSwitch 在主窗切换当前会话时依次发出旧会话关闭与新会话打开事件。
func PublishSessionSwitch(a *state.App, prevID, nextID string) {
	if a == nil || a.AgentRuntime.Plugins == nil || prevID == nextID {
		return
	}
	if prevID != "" {
		PublishSessionClosed(a, prevID)
	}
	if nextID != "" {
		PublishSessionOpened(a, nextID)
	}
}

// PublishSessionOpened 广播指定非空会话已被打开或创建的事件。
func PublishSessionOpened(a *state.App, sessionID string) {
	if a == nil || a.AgentRuntime.Plugins == nil || sessionID == "" {
		return
	}
	a.AgentRuntime.Plugins.PublishEvent(buildSessionMetaEvent(a, stateplugins.EventSessionOpened, sessionID))
}

// PublishSessionClosed 广播指定非空会话已关闭或视图被释放的事件。
func PublishSessionClosed(a *state.App, sessionID string) {
	if a == nil || a.AgentRuntime.Plugins == nil || sessionID == "" {
		return
	}
	a.AgentRuntime.Plugins.PublishEvent(buildSessionMetaEvent(a, stateplugins.EventSessionClosed, sessionID))
}

// PublishSessionArchiveOrDelete 广播会话删除或归档事件。
func PublishSessionArchiveOrDelete(a *state.App, sessionID string, deleted, wasArchived bool) {
	if a == nil || a.AgentRuntime.Plugins == nil || sessionID == "" {
		return
	}
	if deleted {
		ev := buildSessionMetaEvent(a, stateplugins.EventSessionDeleted, sessionID)
		ev.Deleted = true
		a.AgentRuntime.Plugins.PublishEvent(ev)
		return
	}
	if !wasArchived {
		ev := buildSessionMetaEvent(a, stateplugins.EventSessionArchived, sessionID)
		ev.Archived = true
		a.AgentRuntime.Plugins.PublishEvent(ev)
	}
}

// PublishSessionUnarchived 广播已归档会话被恢复的事件。
func PublishSessionUnarchived(a *state.App, sessionID string) {
	if a == nil || a.AgentRuntime.Plugins == nil || sessionID == "" {
		return
	}
	ev := buildSessionMetaEvent(a, stateplugins.EventSessionArchived, sessionID)
	ev.Archived = false
	a.AgentRuntime.Plugins.PublishEvent(ev)
}

// PublishTurnStarted 广播会话新一轮推理开始的事件。
func PublishTurnStarted(a *state.App, sessionID, parentID, cwd string) {
	if a == nil || a.AgentRuntime.Plugins == nil || sessionID == "" {
		return
	}
	ev := stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnStarted,
		SessionID: sessionID,
		ParentID:  parentID,
		CWD:       cwd,
	}
	a.AgentRuntime.Plugins.PublishEvent(ev)
}

// PublishTurnFinished 广播会话单轮推理收尾的事件，并触发外部只读 Hook 转发。
func PublishTurnFinished(a *state.App, sessionID, outcome string) {
	if a == nil || a.AgentRuntime.Plugins == nil || sessionID == "" {
		return
	}
	ev := buildSessionMetaEvent(a, stateplugins.EventTurnFinished, sessionID)
	ev.Outcome = outcome
	a.AgentRuntime.Plugins.PublishEvent(ev)
}
