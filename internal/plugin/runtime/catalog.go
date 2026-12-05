// catalog.go 向应用壳层暴露不泄漏 internal/plugin/host 类型的外部插件只读目录快照与有界异步 Hook 转发入口。
package pluginruntime

import (
	"context"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host"
)

const hookForwardQueueSize = 64

// ExternalPluginEntry 是面向应用壳层与设置页暴露的外部插件只读目录摘要，仅包含基础类型。
type ExternalPluginEntry struct {
	ID        string
	Name      string
	Version   string
	Status    string // "enabled" | "disabled" | "unavailable"
	Reason    string
	ToolCount int
}

// CatalogSnapshot 读取宿主当前已校验的不可变外部插件目录快照（绝不触发磁盘扫描或拉起进程）。
func (rt *Runtime) CatalogSnapshot() []ExternalPluginEntry {
	if rt == nil || rt.host == nil {
		return nil
	}
	cat := rt.host.List()
	if len(cat.Plugins) == 0 {
		return nil
	}
	out := make([]ExternalPluginEntry, 0, len(cat.Plugins))
	for _, p := range cat.Plugins {
		if p.Builtin {
			continue
		}
		name := strings.TrimSpace(p.DisplayName)
		if name == "" {
			name = p.ID
		}
		status, reason := mapExternalStatus(p)
		out = append(out, ExternalPluginEntry{
			ID:        p.ID,
			Name:      name,
			Version:   p.Version,
			Status:    status,
			Reason:    reason,
			ToolCount: len(p.Tools),
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mapExternalStatus(p pluginhost.PluginEntry) (status, reason string) {
	if p.Status == pluginhost.StatusEnabled {
		return "enabled", ""
	}
	code := strings.TrimSpace(string(p.DisabledCode))
	detail := strings.TrimSpace(p.DisabledReason)
	switch {
	case code != "" && detail != "":
		if strings.HasPrefix(detail, code+":") {
			reason = detail
		} else {
			reason = code + ": " + detail
		}
	case code != "":
		reason = code
	default:
		reason = detail
	}
	if code != "" {
		return "unavailable", reason
	}
	return "disabled", reason
}

// EmitHook 将应用壳层事件异步、有界地转发至宿主 Host.Emit，绝不阻塞调用方且不冷启动未运行的外部插件。
func (rt *Runtime) EmitHook(ctx context.Context, eventName string, payload map[string]any) {
	if rt == nil || rt.host == nil {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	if rt.baseCtx != nil && rt.baseCtx.Err() != nil {
		return
	}
	ev, ok := rt.buildHookEvent(eventName, payload)
	if !ok {
		return
	}
	if rt.baseCtx == nil {
		rt.host.Emit(ev)
		return
	}
	rt.ensureHookWorker()
	select {
	case <-rt.baseCtx.Done():
		return
	case rt.hookCh <- ev:
	default:
		// 转发队列已满时按有界策略丢弃，绝不阻塞 UI 线程或事件广播者。
	}
}

func (rt *Runtime) ensureHookWorker() {
	rt.hookOnce.Do(func() {
		rt.hookCh = make(chan pluginapi.HookEvent, hookForwardQueueSize)
		go func() {
			for {
				select {
				case <-rt.baseCtx.Done():
					return
				case ev := <-rt.hookCh:
					if rt.baseCtx.Err() != nil {
						return
					}
					rt.host.Emit(ev)
				}
			}
		}()
	})
}

func (rt *Runtime) buildHookEvent(eventName string, payload map[string]any) (pluginapi.HookEvent, bool) {
	hook := pluginapi.Hook(strings.TrimSpace(eventName))
	if !pluginapi.ValidHook(hook) {
		return pluginapi.HookEvent{}, false
	}
	sessionRef := firstPayloadString(payload, "sessionRef", "sessionId", "sessionID")
	if sessionRef == "" {
		return pluginapi.HookEvent{}, false
	}
	eventID := firstPayloadString(payload, "eventId", "eventID")
	if eventID == "" {
		eventID = fmt.Sprintf("rt-%d", rt.hookSeq.Add(1))
	}
	ev := pluginapi.HookEvent{
		Name:       hook,
		EventID:    eventID,
		SessionRef: sessionRef,
	}
	if hook == pluginapi.HookTurnFinished {
		turnRef := firstPayloadString(payload, "turnRef", "turnId", "turnID")
		if turnRef == "" {
			turnRef = "turn-" + eventID
		}
		ev.TurnRef = turnRef
		ev.Outcome = normalizeHookOutcome(firstPayloadString(payload, "outcome"))
	}
	if err := ev.Validate(); err != nil {
		return pluginapi.HookEvent{}, false
	}
	return ev, true
}

func firstPayloadString(payload map[string]any, keys ...string) string {
	if len(payload) == 0 {
		return ""
	}
	for _, k := range keys {
		if raw, ok := payload[k]; ok {
			if s, ok := raw.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func normalizeHookOutcome(raw string) pluginapi.HookOutcome {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "cancelled", "canceled", "aborted":
		return pluginapi.OutcomeCancelled
	case "failed", "error":
		return pluginapi.OutcomeFailed
	default:
		return pluginapi.OutcomeCompleted
	}
}
