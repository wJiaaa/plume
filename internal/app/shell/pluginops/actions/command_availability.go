// command_availability.go 统一判定外部插件命令在当前会话上下文下的可用性，
// 使 `/` 补全、Cmd+K 面板与命令执行守卫与右侧面板会话约束保持一致。
package actions

import (
	"strings"

	"plume/internal/infra/locales"
	"plume/internal/plugin/runtime/extproviders"
)

const (
	sideChatPluginID  = "plume.side-chat"
	subagentsPluginID = "plume.subagents"
)

func commandRequiresActiveSession(entry extproviders.CommandEntry) bool {
	switch strings.TrimSpace(entry.PluginID) {
	case sideChatPluginID, subagentsPluginID:
		return true
	default:
		return false
	}
}

func commandAvailableForSession(entry extproviders.CommandEntry, sessionID string) bool {
	return strings.TrimSpace(sessionID) != "" || !commandRequiresActiveSession(entry)
}

func commandUnavailableReason(entry extproviders.CommandEntry, sessionID string) string {
	if commandAvailableForSession(entry, sessionID) {
		return ""
	}
	switch strings.TrimSpace(entry.PluginID) {
	case sideChatPluginID:
		return locales.SideChatRequiresActiveSession()
	case subagentsPluginID:
		return locales.SubagentsRequiresActiveSession()
	default:
		return ""
	}
}
