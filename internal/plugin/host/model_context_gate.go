// model_context_gate.go 实现宿主 RPC 转发层对 model.context 视图与补丁的双侧能力门控：
// 出站按 sessions.read 与 prompt.rewrite 交集权限剥离未授权字段，入站严格拦截未授 prompt.rewrite 的全段改写。
package pluginhost

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func normalizeModelContextRequest(req pluginapi.HookInterceptRequest) (pluginapi.HookInterceptRequest, error) {
	payload := bytes.TrimSpace(req.Payload)
	if len(payload) == 0 || bytes.Equal(payload, []byte("null")) {
		payload = json.RawMessage(`{}`)
	}
	if _, err := pluginapi.DecodeModelContextView(payload); err != nil {
		return pluginapi.HookInterceptRequest{}, err
	}
	req.Payload = payload
	return req, nil
}

func (h *Host) gateModelContextRequestForInst(
	ctx context.Context,
	pluginID string,
	inst *runningInstance,
	req pluginapi.HookInterceptRequest,
) (pluginapi.HookInterceptRequest, error) {
	view, err := pluginapi.DecodeModelContextView(req.Payload)
	if err != nil {
		return pluginapi.HookInterceptRequest{}, err
	}
	if len(view.Messages) == 0 && len(view.Sections) == 0 {
		return req, nil
	}
	ep, lookupErr := h.lookupExternal(pluginID)
	if lookupErr != nil {
		view.Messages = nil
		view.Sections = nil
		return reencodeModelContextView(req, view)
	}

	ep.mu.Lock()
	scope := sessionReadScopeLocked(ep, inst)
	canRewrite := externalHasCapOnInstLocked(ep, inst, pluginapi.CapPromptRewrite)
	ep.mu.Unlock()

	changed := false
	if len(view.Sections) > 0 && !canRewrite {
		view.Sections = nil
		changed = true
	}
	if len(view.Messages) > 0 {
		allowMsgs := false
		switch scope {
		case "all":
			allowMsgs = true
		case "owned":
			// 严禁在持有 ep.mu 期间调用外部归属查询回调，先查可信持久化 Owner 再复核当前清单与活跃实例交集权限。
			sid := cmp.Or(strings.TrimSpace(req.SessionID), strings.TrimSpace(view.SessionID))
			trustedOwner := ""
			if sid != "" {
				if lookup := loadCallback(&h.cbMu, &h.sessionOwnerLookup); lookup != nil {
					trustedOwner = strings.TrimSpace(lookup(ctx, sid))
				}
			}
			ep.mu.Lock()
			allowMsgs = hasSessionPathReadAccessLocked(ep, inst, trustedOwner)
			ep.mu.Unlock()
		}
		if !allowMsgs {
			view.Messages = nil
			changed = true
		}
	}
	if !changed {
		return req, nil
	}
	return reencodeModelContextView(req, view)
}

func (h *Host) gateModelContextResponseForInst(
	pluginID string,
	inst *runningInstance,
	resp pluginapi.HookInterceptResponse,
) error {
	trimmed := bytes.TrimSpace(resp.Patch)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	patch, err := pluginapi.DecodeModelContextPatch(trimmed)
	if err != nil {
		return err
	}
	if patch.Sections == nil {
		return nil
	}
	ep, lookupErr := h.lookupExternal(pluginID)
	if lookupErr != nil {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "model.context sections rewrite requires prompt.rewrite capability")
	}
	ep.mu.Lock()
	canRewrite := externalHasCapOnInstLocked(ep, inst, pluginapi.CapPromptRewrite)
	ep.mu.Unlock()
	if !canRewrite {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "model.context sections rewrite requires prompt.rewrite capability")
	}
	return nil
}

func reencodeModelContextView(req pluginapi.HookInterceptRequest, view pluginapi.ModelContextView) (pluginapi.HookInterceptRequest, error) {
	reencoded, err := json.Marshal(view)
	if err != nil {
		return pluginapi.HookInterceptRequest{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode gated model.context view")
	}
	req.Payload = reencoded
	return req, nil
}
