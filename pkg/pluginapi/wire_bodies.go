// 线协议各操作体（hello / tool / hook / cancel / capability / ui.publish）的严格解码器。
package pluginapi

import (
	"encoding/json"
	"fmt"
)

// --- 线协议 Body 严格解码辅助函数，供宿主与 SDK 共享一致边界校验 ---

// DecodeEmptyObject 确认 raw 是严格空 JSON 对象 {}。
func DecodeEmptyObject(raw json.RawMessage) error {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return NewError(CodeProtocolError, "invalid empty object payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject || len(root.fields) != 0 {
		return NewError(CodeProtocolError, "expected empty JSON object {}")
	}
	return nil
}

// DecodeHelloRequest 严格解码并校验 hello 请求载荷。
func DecodeHelloRequest(raw json.RawMessage) (HelloRequest, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello request payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return HelloRequest{}, NewError(CodeProtocolError, "hello request must be a JSON object")
	}
	req := map[string]bool{
		"pluginId": false, "pluginVersion": false, "manifestSha256": false,
		"api": false, "nonce": false,
	}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return HelloRequest{}, NewError(CodeProtocolError, fmt.Sprintf("invalid hello request field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return HelloRequest{}, NewError(CodeProtocolError, fmt.Sprintf("missing hello request field %q", k))
		}
	}
	pid, err := root.get("pluginId").asString()
	if err != nil || !isValidPluginID(pid) {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello pluginId")
	}
	pver, err := root.get("pluginVersion").asString()
	if err != nil || !isValidSemverRelease(pver) {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello pluginVersion")
	}
	sha, err := root.get("manifestSha256").asString()
	if err != nil || !isLowerHex(sha, 64) {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello manifestSha256")
	}
	apiRange, err := decodeVersionRangeNode(root.get("api"))
	if err != nil {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello api: "+err.Error())
	}
	nonce, err := root.get("nonce").asString()
	if err != nil || !isLowerHex(nonce, 32) {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello nonce")
	}
	return HelloRequest{
		PluginID:       pid,
		PluginVersion:  pver,
		ManifestSHA256: sha,
		API:            apiRange,
		Nonce:          nonce,
	}, nil
}

// DecodeHelloResponse 严格解码并校验 hello 应答载荷。
func DecodeHelloResponse(raw json.RawMessage) (HelloResponse, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return HelloResponse{}, NewError(CodeProtocolError, "hello response must be a JSON object")
	}
	req := map[string]bool{
		"pluginId": false, "pluginVersion": false, "manifestSha256": false,
		"selected": false, "nonce": false,
	}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return HelloResponse{}, NewError(CodeProtocolError, fmt.Sprintf("invalid hello response field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return HelloResponse{}, NewError(CodeProtocolError, fmt.Sprintf("missing hello response field %q", k))
		}
	}
	pid, err := root.get("pluginId").asString()
	if err != nil || !isValidPluginID(pid) {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response pluginId")
	}
	pver, err := root.get("pluginVersion").asString()
	if err != nil || !isValidSemverRelease(pver) {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response pluginVersion")
	}
	sha, err := root.get("manifestSha256").asString()
	if err != nil || !isLowerHex(sha, 64) {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response manifestSha256")
	}
	sel, err := decodeVersionNode(root.get("selected"))
	if err != nil {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response selected: "+err.Error())
	}
	nonce, err := root.get("nonce").asString()
	if err != nil || !isLowerHex(nonce, 32) {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response nonce")
	}
	return HelloResponse{
		PluginID:       pid,
		PluginVersion:  pver,
		ManifestSHA256: sha,
		Selected:       sel,
		Nonce:          nonce,
	}, nil
}

// DecodeToolCall 严格解码 tool.call 请求载荷。
func DecodeToolCall(raw json.RawMessage) (ToolCall, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return ToolCall{}, NewError(CodeProtocolError, "invalid tool.call payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return ToolCall{}, NewError(CodeProtocolError, "tool.call body must be a JSON object")
	}
	req := map[string]bool{"callId": false, "tool": false, "input": false}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return ToolCall{}, NewError(CodeProtocolError, fmt.Sprintf("invalid tool.call field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return ToolCall{}, NewError(CodeProtocolError, fmt.Sprintf("missing tool.call field %q", k))
		}
	}
	callID, err := root.get("callId").asString()
	if err != nil {
		return ToolCall{}, NewError(CodeProtocolError, "tool.call callId must be a string")
	}
	if _, _, ok := ParseRequestID(callID); !ok {
		return ToolCall{}, NewError(CodeProtocolError, "invalid tool.call callId")
	}
	tool, err := root.get("tool").asString()
	if err != nil || !IsValidLocalName(tool) {
		return ToolCall{}, NewError(CodeInvalidArgument, "invalid tool local name")
	}
	inNode := root.get("input")
	if inNode.kind != jObject {
		return ToolCall{}, NewError(CodeInvalidArgument, "tool.call input must be a JSON object")
	}
	if len(inNode.raw) > MaxToolPayloadBytes {
		return ToolCall{}, NewError(CodeInvalidArgument, "tool.call input exceeds 64 KiB limit")
	}
	return ToolCall{
		CallID: callID,
		Tool:   tool,
		Input:  cloneBytes(inNode.raw),
	}, nil
}

// DecodeToolResult 严格解码 tool.call 响应载荷。
func DecodeToolResult(raw json.RawMessage) (ToolResult, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return ToolResult{}, NewError(CodeInvalidResult, "invalid tool result payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return ToolResult{}, NewError(CodeInvalidResult, "tool result body must be a JSON object")
	}
	if len(root.fields) != 1 || root.fields[0].key != "output" || root.fields[0].val.kind != jObject {
		return ToolResult{}, NewError(CodeInvalidResult, "tool result must contain only object field \"output\"")
	}
	outRaw := root.fields[0].val.raw
	if len(outRaw) > MaxToolPayloadBytes {
		return ToolResult{}, NewError(CodeInvalidResult, "tool output exceeds 64 KiB limit")
	}
	return ToolResult{Output: cloneBytes(outRaw)}, nil
}

// DecodeHookEvent 严格解码并校验 hook.event 载荷。
func DecodeHookEvent(raw json.RawMessage) (HookEvent, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return HookEvent{}, NewError(CodeInvalidArgument, "invalid hook.event payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return HookEvent{}, NewError(CodeInvalidArgument, "hook.event body must be a JSON object")
	}
	allowed := map[string]bool{
		"name": false, "eventId": false, "sessionRef": false,
		"turnRef": false, "outcome": false,
	}
	for _, f := range root.fields {
		if _, ok := allowed[f.key]; !ok || f.val.kind == jNull {
			return HookEvent{}, NewError(CodeInvalidArgument, fmt.Sprintf("invalid hook.event field %q", f.key))
		}
		allowed[f.key] = true
	}
	for _, k := range []string{"name", "eventId", "sessionRef"} {
		if !allowed[k] {
			return HookEvent{}, NewError(CodeInvalidArgument, fmt.Sprintf("missing hook.event field %q", k))
		}
	}
	var ev HookEvent
	name, err := root.get("name").asString()
	if err != nil {
		return HookEvent{}, NewError(CodeInvalidArgument, "hook.event name must be a string")
	}
	ev.Name = Hook(name)
	ev.EventID, err = root.get("eventId").asString()
	if err != nil {
		return HookEvent{}, NewError(CodeInvalidArgument, "hook.event eventId must be a string")
	}
	ev.SessionRef, err = root.get("sessionRef").asString()
	if err != nil {
		return HookEvent{}, NewError(CodeInvalidArgument, "hook.event sessionRef must be a string")
	}
	if tn := root.get("turnRef"); tn != nil {
		ev.TurnRef, err = tn.asString()
		if err != nil {
			return HookEvent{}, NewError(CodeInvalidArgument, "hook.event turnRef must be a string")
		}
	}
	if on := root.get("outcome"); on != nil {
		oc, err := on.asString()
		if err != nil {
			return HookEvent{}, NewError(CodeInvalidArgument, "hook.event outcome must be a string")
		}
		ev.Outcome = HookOutcome(oc)
	}
	if err := ev.Validate(); err != nil {
		return HookEvent{}, err
	}
	return ev, nil
}

// DecodeCancelBody 严格解码 cancel 通知载荷。
func DecodeCancelBody(raw json.RawMessage) (CancelBody, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return CancelBody{}, NewError(CodeProtocolError, "invalid cancel payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return CancelBody{}, NewError(CodeProtocolError, "cancel body must be a JSON object")
	}
	if len(root.fields) != 1 || root.fields[0].key != "requestId" {
		return CancelBody{}, NewError(CodeProtocolError, "cancel body must contain only requestId")
	}
	reqID, err := root.fields[0].val.asString()
	if err != nil {
		return CancelBody{}, NewError(CodeProtocolError, "cancel requestId must be a string")
	}
	if _, _, ok := ParseRequestID(reqID); !ok {
		return CancelBody{}, NewError(CodeProtocolError, "invalid cancel requestId format")
	}
	return CancelBody{RequestID: reqID}, nil
}

// DecodeCapabilityRequest 严格解码 capability.request 载荷。
func DecodeCapabilityRequest(raw json.RawMessage) (CapabilityRequest, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return CapabilityRequest{}, NewError(CodeProtocolError, "invalid capability.request payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return CapabilityRequest{}, NewError(CodeProtocolError, "capability.request body must be a JSON object")
	}
	req := map[string]bool{"parentId": false, "capability": false, "arguments": false}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return CapabilityRequest{}, NewError(CodeProtocolError, fmt.Sprintf("invalid capability.request field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return CapabilityRequest{}, NewError(CodeProtocolError, fmt.Sprintf("missing capability.request field %q", k))
		}
	}
	parentID, err := root.get("parentId").asString()
	if err != nil {
		return CapabilityRequest{}, NewError(CodeProtocolError, "capability.request parentId must be a string")
	}
	if _, _, ok := ParseRequestID(parentID); !ok {
		return CapabilityRequest{}, NewError(CodeProtocolError, "invalid capability.request parentId")
	}
	capStr, err := root.get("capability").asString()
	if err != nil {
		return CapabilityRequest{}, NewError(CodeInvalidArgument, "capability must be a string")
	}
	argsNode := root.get("arguments")
	if argsNode.kind != jObject {
		return CapabilityRequest{}, NewError(CodeInvalidArgument, "capability arguments must be a JSON object")
	}
	if len(argsNode.raw) > MaxToolPayloadBytes {
		return CapabilityRequest{}, NewError(CodeInvalidArgument, "capability arguments exceeds 64 KiB limit")
	}
	return CapabilityRequest{
		ParentID:   parentID,
		Capability: Capability(capStr),
		Arguments:  cloneBytes(argsNode.raw),
	}, nil
}

// DecodeCapabilityResult 严格解码 capability.request 响应载荷。
func DecodeCapabilityResult(raw json.RawMessage) (CapabilityResult, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return CapabilityResult{}, NewError(CodeProtocolError, "invalid capability result payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return CapabilityResult{}, NewError(CodeProtocolError, "capability result body must be a JSON object")
	}
	if len(root.fields) != 1 || root.fields[0].key != "value" || root.fields[0].val.kind != jObject {
		return CapabilityResult{}, NewError(CodeProtocolError, "capability result must contain only object field \"value\"")
	}
	valRaw := root.fields[0].val.raw
	if len(valRaw) > MaxToolPayloadBytes {
		return CapabilityResult{}, NewError(CodeProtocolError, "capability result value exceeds 64 KiB limit")
	}
	return CapabilityResult{Value: cloneBytes(valRaw)}, nil
}

// DecodeUIPublishBody 严格解码 ui.publish 通知载荷。
func DecodeUIPublishBody(raw json.RawMessage) (UIPublishBody, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return UIPublishBody{}, NewError(CodeProtocolError, "invalid ui.publish payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return UIPublishBody{}, NewError(CodeProtocolError, "ui.publish body must be a JSON object")
	}
	req := map[string]bool{"parentId": false, "revision": false, "document": false}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return UIPublishBody{}, NewError(CodeProtocolError, fmt.Sprintf("invalid ui.publish field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return UIPublishBody{}, NewError(CodeProtocolError, fmt.Sprintf("missing ui.publish field %q", k))
		}
	}
	parentID, err := root.get("parentId").asString()
	if err != nil {
		return UIPublishBody{}, NewError(CodeProtocolError, "ui.publish parentId must be a string")
	}
	if _, _, ok := ParseRequestID(parentID); !ok {
		return UIPublishBody{}, NewError(CodeProtocolError, "invalid ui.publish parentId")
	}
	rev, err := root.get("revision").asExactUint64()
	if err != nil || rev < 1 || rev > uint64(MaxSafeInt) {
		return UIPublishBody{}, NewError(CodeInvalidArgument, "ui.publish revision must be integer 1..2^53-1")
	}
	docNode := root.get("document")
	if docNode.kind != jObject {
		return UIPublishBody{}, NewError(CodeInvalidArgument, "ui.publish document must be a JSON object")
	}
	if len(docNode.raw) > MaxManifestBytes {
		return UIPublishBody{}, NewError(CodeInvalidArgument, "ui.publish document exceeds 64 KiB limit")
	}
	return UIPublishBody{
		ParentID: parentID,
		Revision: rev,
		Document: cloneBytes(docNode.raw),
	}, nil
}
