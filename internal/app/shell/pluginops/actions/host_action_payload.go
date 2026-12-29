// host_action_payload.go 提供 HostAction 动作载荷解析、受权附件路径过滤与 JSON 响应编码辅助。
package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/plugin/runtime/capext/media"
)

func hasNonEmptyRefItems(rawRefs []any) bool {
	for _, item := range rawRefs {
		if ref, ok := item.(string); ok && strings.TrimSpace(ref) != "" {
			return true
		}
	}
	return false
}

// ResolveAuthorizedAttachMediaPaths 过滤并解析经跨会话权限与归属校验的 attachMediaRefs，返回受控本地文件绝对路径列表。
func ResolveAuthorizedAttachMediaPaths(ctx context.Context, store sessionops.PluginMediaStore, sessionID string, rawRefs []any) []string {
	refs := make([]string, 0, len(rawRefs))
	for _, item := range rawRefs {
		if ref, ok := item.(string); ok {
			refs = append(refs, ref)
		}
	}
	return media.ResolveAuthorizedAttachMediaPaths(sessionID, refs, func(ref string) (string, string, error) {
		return store.ResolveMediaFile(ctx, ref)
	})
}

// MarshalHostActionJSON 将 HostAction 执行结果编码为 JSON 原始字节。
func MarshalHostActionJSON(v any) (json.RawMessage, error) {
	b, err := json.Marshal(v)
	return json.RawMessage(b), err
}

// ParseHostBadgeCount 从 HostAction 载荷的 count/badge/value 字段解析非负整数角标值。
func ParseHostBadgeCount(payload map[string]any) int {
	for _, k := range []string{"count", "badge", "value"} {
		switch x := payload[k].(type) {
		case float64:
			if !math.IsNaN(x) && !math.IsInf(x, 0) {
				return max(0, int(x))
			}
		case int:
			return max(0, x)
		case int64:
			return max(0, int(x))
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				return max(0, n)
			}
		}
	}
	return 0
}

// ParseHostBool 检查 HostAction 载荷中指定键列表是否包含布尔真值。
func ParseHostBool(payload map[string]any, keys ...string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return payload[k] == true })
}

func parseHostPositiveInt(payload map[string]any, keys ...string) int {
	for _, k := range keys {
		switch x := payload[k].(type) {
		case float64:
			if !math.IsNaN(x) && !math.IsInf(x, 0) && x >= 1 {
				return int(x)
			}
		case int:
			if x >= 1 {
				return x
			}
		case int64:
			if x >= 1 {
				return int(x)
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil && n >= 1 {
				return n
			}
		}
	}
	return 0
}

func parseHostPanelTabID(kindStr, surfaceID string, payload map[string]any) int {
	if suffix, ok := strings.CutPrefix(surfaceID, kindStr+":"); ok {
		if id, err := strconv.Atoi(strings.TrimSpace(suffix)); err == nil && id > 0 {
			return id
		}
	}
	for _, k := range []string{"panelTabId", "tabId"} {
		if raw := payload[k]; raw != nil {
			if id, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(raw))); err == nil && id > 0 {
				return id
			}
		}
	}
	return 0
}
