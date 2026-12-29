// native_deps.go 提供协作宿主的跨会话跳转与外部执行引擎展示元信息查询。
package collab

import (
	"errors"
	"fmt"
	"strings"

	turnengine "plume/internal/plugin/engine"
)

// OpenSession 须在 UI 主线程调用：校验目标会话存在后原地切焦或在分屏窗格打开。
func (h *Host) OpenSession(targetSessionID string, split bool) error {
	sid := strings.TrimSpace(targetSessionID)
	if sid == "" {
		return errors.New("target sessionId is required")
	}
	if h == nil || h.app == nil {
		return errors.New("host unavailable")
	}
	if _, ok := h.app.FindSession(sid); !ok {
		return fmt.Errorf("session %q not found", sid)
	}
	if !split {
		if h.sessions == nil {
			return errors.New("session controller unavailable")
		}
		h.sessions.OpenSession(sid)
		return nil
	}
	if h.deps.OpenSplitSession == nil || !h.deps.OpenSplitSession(sid) {
		return errors.New("failed to open split session")
	}
	return nil
}

// EngineMeta 查询指定外部引擎提供方的展示名称与图标名。
func (h *Host) EngineMeta(provider string) (string, string, bool) {
	if rt := h.pluginRuntime(); rt != nil {
		meta, ok := turnengine.LookupEngineDisplayMeta(rt.AgentRegistry(), provider)
		return meta.DisplayName, meta.Icon, ok
	}
	return "", "", false
}
