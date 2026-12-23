// hook_adapter_guard.go 提供 HookAdapter 的清单超时解析、256 KiB 分级载荷构建、审批详情摘要与裁决后 HookPass 遥测上报辅助。
package agentbridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/runtime/telemetry"
)

const (
	maxFallbackInputBytes  = 64 * 1024
	maxFallbackOutputBytes = 96 * 1024
)

var errPayloadTooLarge = errors.New("plugin hook payload exceeds 256 KiB limit")

func resolveDeclTimeout(decl pluginapi.InterceptorDecl) time.Duration {
	if decl.TimeoutMs > 0 {
		ms := min(decl.TimeoutMs, pluginapi.MaxInterceptorTimeoutMs)
		if ms < pluginapi.MinInterceptorTimeoutMs {
			ms = pluginapi.MinInterceptorTimeoutMs
		}
		return time.Duration(ms) * time.Millisecond
	}
	return InterceptTimeout(decl.Hook)
}

func isPluginBusyErr(err error) bool {
	var perr *pluginapi.Error
	return errors.As(err, &perr) && perr.Code == pluginapi.CodeBusy
}

func marshalWithinPayloadLimit(primary any, buildFallback func() any) ([]byte, bool, error) {
	raw, err := json.Marshal(primary)
	if err == nil && len(raw) > 0 && len(raw) <= pluginapi.MaxPayloadBytes {
		return raw, false, nil
	}
	if buildFallback != nil {
		fb, fbErr := json.Marshal(buildFallback())
		if fbErr == nil && len(fb) > 0 && len(fb) <= pluginapi.MaxPayloadBytes {
			return fb, true, nil
		}
	}
	if err != nil {
		return nil, false, err
	}
	return nil, false, errPayloadTooLarge
}

func truncateUTF8Bytes(s string, maxBytes int) (string, bool) {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func summarizeToolApprovalDetail(toolName string, raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return toolName
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		for _, k := range []string{"command", "cmd", "path", "file", "filePath", "file_path", "url", "query"} {
			if s, ok := obj[k].(string); ok && strings.TrimSpace(s) != "" {
				s, _ = truncateUTF8Bytes(strings.TrimSpace(s), 240)
				return s
			}
		}
	}
	s, _ := truncateUTF8Bytes(string(trimmed), 240)
	return s
}

func isEmptyInterceptResponse(resp pluginapi.HookInterceptResponse) bool {
	if strings.TrimSpace(resp.Action) != "" || resp.Block || strings.TrimSpace(resp.Reason) != "" {
		return false
	}
	rawPatch := bytes.TrimSpace(resp.Patch)
	if len(rawPatch) > 0 && string(rawPatch) != "null" && string(rawPatch) != "{}" {
		return false
	}
	rawSC := bytes.TrimSpace(resp.ShortCircuit)
	if len(rawSC) > 0 && string(rawSC) != "null" {
		return false
	}
	return true
}

func (a *HookAdapter) recordHookPass(
	sessionID, callID string,
	hook pluginapi.InterceptorHook,
	pid string,
	order int,
	outcome string,
	changedIn, changedOut bool,
) {
	if a == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(outcome) == "" {
		return
	}
	a.mu.Lock()
	obs := a.telemetryObs
	a.mu.Unlock()
	if obs == nil || !obs.Enabled() {
		return
	}
	obs.RecordHookTrace(sessionID, callID, "", telemetry.HookTrace{
		Hook: string(hook),
		Layers: []telemetry.HookPass{{
			Plugin:        pid,
			Order:         order,
			Outcome:       outcome,
			ChangedInput:  changedIn,
			ChangedOutput: changedOut,
		}},
	})
}
