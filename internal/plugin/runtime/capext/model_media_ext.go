// model_media_ext.go 注册并实装模型补全、生图、会话媒体读写与受控废纸篓高阶能力处理器。
// 核心入口 registerModelMediaExtHandlers 由 RegisterAll 装配，并串联 resources_git.go 的资源/Git/变更能力。
package capext

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext/media"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	extMaxModelTokens = 16384
	// 补全仅接收短文本对话，系统提示与消息正文各自使用一份 64 KiB 提示预算。
	extMaxModelMessages        = 128
	extMaxPromptBytes          = 64 * 1024
	extMaxModelImageTotalBytes = 16 * 1024 * 1024
	extMaxMediaBytes           = 16 * 1024 * 1024
	extMaxMediaB64Bytes        = ((extMaxMediaBytes + 2) / 3) * 4
	extMediaReadChunkBytes     = pluginapi.MaxStdioChunkBytes
)

type extGateway struct {
	r    *capimpl.Router
	deps Deps
}

func registerModelMediaExtHandlers(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	gw := &extGateway{r: r, deps: deps}
	registerAudited(r, deps, pluginapi.CapModelComplete, gw.handleModelComplete)
	registerAudited(r, deps, pluginapi.CapModelImage, gw.handleModelImage)
	registerAudited(r, deps, pluginapi.CapMediaRW, gw.handleMediaRW)
	registerAudited(r, deps, pluginapi.CapSystemTrash, gw.handleSystemTrash)
	gw.registerResourceGitHandlers()
}

func (g *extGateway) handleModelComplete(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if g.deps.ModelOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "model capability is not configured")
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "complete" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown model.complete action %q", a))
	}
	in, mediaRefsByMsg, err := extDecodeModelComplete(req.Payload)
	if err != nil {
		return nil, err
	}
	if len(mediaRefsByMsg) > 0 {
		if err := g.attachCompleteMediaRefs(ctx, req, &in, mediaRefsByMsg); err != nil {
			return nil, err
		}
	}
	if in.ResponseFormat != nil {
		in.System = appendJSONFormatInstruction(in.System, in.ResponseFormat)
	}
	resp, err := g.deps.ModelOps.Complete(ctx, in)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	if in.ResponseFormat != nil {
		compact, vErr := validateStructuredModelJSON(resp.Text, in.ResponseFormat)
		if vErr != nil {
			return nil, vErr
		}
		resp.JSON = compact
	}
	return capimpl.MarshalResult(ctx, resp, "{}", nil)
}

func extDecodeModelComplete(raw json.RawMessage) (ModelCompleteRequest, map[int][]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	if len(trimmed) > pluginapi.MaxPayloadBytes {
		return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "capability payload exceeds maximum size")
	}
	if trimmed[0] != '{' {
		return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "capability payload must be a JSON object")
	}
	var wire struct {
		Model, System  string
		Messages       []json.RawMessage
		MaxTokens      int
		ResponseFormat *pluginapi.ModelResponseFormat
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid model.complete payload: "+err.Error())
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid model.complete payload: unexpected trailing data")
	}
	if len(wire.System) > extMaxPromptBytes {
		return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.complete system exceeds 64 KiB")
	}
	if len(wire.Messages) == 0 || len(wire.Messages) > extMaxModelMessages {
		return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.complete requires 1..128 messages")
	}
	if wire.ResponseFormat != nil {
		if err := wire.ResponseFormat.Validate(); err != nil {
			return ModelCompleteRequest{}, nil, err
		}
	}
	msgs := make([]llm.Message, len(wire.Messages))
	remaining := extMaxPromptBytes
	var mediaRefsByMsg map[int][]string
	totalImages := 0
	for i, rawMsg := range wire.Messages {
		msg, refs, ok := decodeCompletionMessage(rawMsg)
		if !ok {
			return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("message[%d] has invalid role, content, or mediaRefs", i))
		}
		for _, block := range msg.Content {
			remaining -= len(block.Text)
		}
		if remaining < 0 {
			return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.complete message text exceeds 64 KiB")
		}
		if len(refs) > 0 {
			totalImages += len(refs)
			if totalImages > pluginapi.MaxModelCompleteImagesPerRequest {
				return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.complete exceeds 8 mediaRefs limit")
			}
			if mediaRefsByMsg == nil {
				mediaRefsByMsg = make(map[int][]string)
			}
			mediaRefsByMsg[i] = refs
		}
		msgs[i] = msg
	}
	if wire.MaxTokens < 0 {
		return ModelCompleteRequest{}, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "maxTokens must be non-negative")
	}
	return ModelCompleteRequest{
		Model: strings.TrimSpace(wire.Model), System: wire.System, Messages: msgs,
		MaxTokens:      min(wire.MaxTokens, extMaxModelTokens),
		ResponseFormat: wire.ResponseFormat,
	}, mediaRefsByMsg, nil
}

func decodeCompletionMessage(raw json.RawMessage) (llm.Message, []string, bool) {
	// SDK 发送字符串，宿主可发送文本块；仅 user 消息允许携带受控 mediaRefs 图片引用，严禁透传工具参数或本地路径。
	var in struct {
		Role      string
		Content   json.RawMessage
		MediaRefs []string
		Timestamp int64
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || (in.Role != llm.RoleUser && in.Role != llm.RoleAssistant) {
		return llm.Message{}, nil, false
	}
	refs, ok := normalizeCompleteMediaRefs(in.Role, in.MediaRefs)
	if !ok {
		return llm.Message{}, nil, false
	}
	blocks, ok := decodeCompletionTextBlocks(in.Content, len(refs) > 0)
	if !ok {
		return llm.Message{}, nil, false
	}
	return llm.Message{Role: in.Role, Content: blocks}, refs, true
}

func normalizeCompleteMediaRefs(role string, raw []string) ([]string, bool) {
	if len(raw) == 0 {
		return nil, true
	}
	if role != llm.RoleUser || len(raw) > pluginapi.MaxModelCompleteImagesPerMessage {
		return nil, false
	}
	refs := make([]string, 0, len(raw))
	for _, r := range raw {
		trimmed := strings.TrimSpace(r)
		if !pluginapi.IsSafeMediaRef(trimmed) {
			return nil, false
		}
		refs = append(refs, trimmed)
	}
	return refs, true
}

func decodeCompletionTextBlocks(raw json.RawMessage, allowEmpty bool) ([]llm.Content, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, allowEmpty
	}
	if trimmed[0] == '"' {
		var text string
		if json.Unmarshal(trimmed, &text) != nil {
			return nil, false
		}
		if strings.TrimSpace(text) == "" {
			return nil, allowEmpty
		}
		return []llm.Content{{Type: "text", Text: text}}, true
	}
	var blocks []struct{ Type, Text string }
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if dec.Decode(&blocks) != nil || len(blocks) == 0 {
		return nil, false
	}
	out := make([]llm.Content, 0, len(blocks))
	for _, block := range blocks {
		if block.Type != "text" || strings.TrimSpace(block.Text) == "" {
			return nil, false
		}
		out = append(out, llm.Content{Type: "text", Text: block.Text})
	}
	return out, true
}

func (g *extGateway) attachCompleteMediaRefs(
	ctx context.Context,
	req capgate.Request,
	in *ModelCompleteRequest,
	mediaRefsByMsg map[int][]string,
) error {
	if g.deps.MediaOps == nil {
		return pluginapi.NewError(pluginapi.CodeUnsupported, "media store is not configured for multimodal completion")
	}
	sid := g.boundSessionID(req, "")
	if sid != "" && !capimpl.IsSafeID(sid) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sessionId for multimodal completion")
	}
	totalBytes := 0
	for msgIdx := range in.Messages {
		refs := mediaRefsByMsg[msgIdx]
		if len(refs) == 0 {
			continue
		}
		for _, ref := range refs {
			if _, _, err := media.ValidateAuthorizedMediaRef(sid, ref); err != nil {
				return err
			}
			mt, data, err := g.deps.MediaOps.Read(ctx, sid, ref)
			if err != nil {
				return capimpl.MapErr(ctx, err)
			}
			normMIME, ok := normalizeAllowedVisionMIME(mt)
			if !ok {
				return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("model.complete mediaRef %q has unsupported image MIME %q", ref, mt))
			}
			if len(data) == 0 || !llm.IsImageDimensionsSafe(data) {
				return pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.complete image is empty or exceeds safe dimensions")
			}
			totalBytes += len(data)
			if totalBytes > extMaxModelImageTotalBytes {
				return pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.complete total image bytes exceed 16 MiB limit")
			}
			in.Messages[msgIdx].Content = append(in.Messages[msgIdx].Content, llm.Content{
				Type:      "image",
				MediaType: normMIME,
				Data:      base64.StdEncoding.EncodeToString(data),
			})
		}
	}
	return nil
}

func normalizeAllowedVisionMIME(raw string) (string, bool) {
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil {
		mt = strings.TrimSpace(raw)
	}
	mt = strings.ToLower(strings.TrimSpace(mt))
	if mt == "image/jpg" {
		mt = "image/jpeg"
	}
	switch mt {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return mt, true
	default:
		return "", false
	}
}

func appendJSONFormatInstruction(system string, rf *pluginapi.ModelResponseFormat) string {
	var extra string
	if strings.TrimSpace(rf.Type) == pluginapi.ModelResponseFormatJSONSchema {
		var compact bytes.Buffer
		schemaStr := string(rf.Schema)
		if json.Compact(&compact, rf.Schema) == nil {
			schemaStr = compact.String()
		}
		extra = "Output ONLY a single valid JSON value strictly conforming to this JSON Schema (no markdown fences, no commentary):\n" + schemaStr
	} else {
		extra = "Output ONLY a single valid JSON object (no markdown fences, no commentary)."
	}
	if strings.TrimSpace(system) == "" {
		return extra
	}
	return strings.TrimRight(system, "\n") + "\n\n" + extra
}

func validateStructuredModelJSON(rawText string, rf *pluginapi.ModelResponseFormat) (json.RawMessage, error) {
	candidate := stripMarkdownJSONFence(rawText)
	if candidate == "" || !json.Valid([]byte(candidate)) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "model did not return valid JSON")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(candidate)); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "model returned invalid JSON")
	}
	raw := compact.Bytes()
	if strings.TrimSpace(rf.Type) == pluginapi.ModelResponseFormatJSONObject {
		if len(raw) == 0 || raw[0] != '{' {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "model response must be a JSON object")
		}
		return json.RawMessage(raw), nil
	}
	if err := pluginapi.ValidateJSONValue(rf.Schema, json.RawMessage(raw)); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "model JSON does not conform to schema: "+err.Error())
	}
	return json.RawMessage(raw), nil
}

func stripMarkdownJSONFence(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	nl := strings.IndexByte(s, '\n')
	if nl < 0 {
		return s
	}
	body := strings.TrimSpace(s[nl+1:])
	if end := strings.LastIndex(body, "```"); end >= 0 {
		return strings.TrimSpace(body[:end])
	}
	return s
}

func (g *extGateway) handleModelImage(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if g.deps.ModelOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "model image capability is not configured")
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "generate" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown model.image action %q", a))
	}
	var in media.ModelImageRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	in.Prompt = strings.TrimSpace(in.Prompt)
	in.Model = strings.TrimSpace(in.Model)
	in.AspectRatio = strings.TrimSpace(in.AspectRatio)
	in.Size = strings.TrimSpace(in.Size)
	in.Quality = strings.TrimSpace(in.Quality)
	in.Background = strings.TrimSpace(in.Background)
	if in.Prompt == "" || len(in.Prompt) > extMaxPromptBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.image requires valid prompt")
	}
	if in.Count < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.image count must be non-negative")
	}
	if in.Count > 4 {
		in.Count = 4
	}
	sid := g.boundSessionID(req, in.SessionID)
	if sid != "" && !capimpl.IsSafeID(sid) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid model.image sessionId")
	}
	in.SessionID = sid
	if len(in.ReferenceMediaRefs) > 10 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.image accepts at most 10 reference media refs")
	}
	if len(in.ReferenceMediaRefs) > 0 {
		cleanedRefs := make([]string, 0, len(in.ReferenceMediaRefs))
		for _, rawRef := range in.ReferenceMediaRefs {
			ref := strings.TrimSpace(rawRef)
			if ref == "" {
				continue
			}
			if _, _, err := media.ValidateAuthorizedMediaRef(sid, ref); err != nil {
				return nil, err
			}
			cleanedRefs = append(cleanedRefs, ref)
		}
		in.ReferenceMediaRefs = cleanedRefs
	}
	if tc, ok := g.r.LookupCall(req.CallID); ok && tc.OnOutput != nil {
		startedAtMs := time.Now().UnixMilli()
		in.OnRetry = func(attempt int, delayMs int64, reason string) {
			line, mErr := json.Marshal(map[string]any{
				"stage":       "retrying",
				"model":       in.Model,
				"modelName":   in.Model,
				"aspectRatio": in.AspectRatio,
				"quality":     in.Quality,
				"count":       max(1, in.Count),
				"edit":        len(in.ReferenceMediaRefs) > 0,
				"startedAt":   startedAtMs,
				"prompt":      in.Prompt,
				"retry": map[string]any{
					"attempt": attempt,
					"delayMs": delayMs,
					"reason":  strings.TrimSpace(reason),
				},
			})
			if mErr == nil {
				tc.OnOutput(string(line) + "\n")
			}
		}
	}
	resp, err := g.deps.ModelOps.GenerateImage(ctx, in)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return normalizeModelImageResponse(resp, sid)
}

func normalizeModelImageResponse(resp media.ModelImageResponse, sessionID string) (json.RawMessage, error) {
	items := make([]media.ImageResult, 0, max(len(resp.Images), 1))
	if len(resp.Images) > 0 {
		for _, img := range resp.Images {
			ref := ensureSessionMediaRef(img.Ref, sessionID)
			if ref == "" {
				continue
			}
			img.Ref = ref
			img.MIME = strings.TrimSpace(img.MIME)
			img.RevisedPrompt = strings.TrimSpace(img.RevisedPrompt)
			img.Caption = strings.TrimSpace(img.Caption)
			items = append(items, img)
		}
	} else if ref := ensureSessionMediaRef(resp.MediaRef, sessionID); ref != "" {
		items = append(items, media.ImageResult{
			Ref:  ref,
			MIME: strings.TrimSpace(resp.MIME),
		})
	}
	out := map[string]any{"images": items}
	if m := strings.TrimSpace(resp.Model); m != "" {
		out["model"] = m
	}
	if p := strings.TrimSpace(resp.Protocol); p != "" {
		out["protocol"] = p
	}
	return capimpl.MarshalJSON(out)
}

// NewMediaRefResolver 基于当前能力网关的 MediaOps 构造插件工具结果媒体核验器，
// 在入宿主边界统一校验跨会话授权与归属，并将 media:// 引用收敛为单段受管对象 ID。
func NewMediaRefResolver(ops media.MediaOps) func(ctx context.Context, sessionID, mediaRef string) (string, error) {
	return func(ctx context.Context, sessionID, mediaRef string) (string, error) {
		return media.ResolveAuthorizedMediaObject(ctx, ops, sessionID, mediaRef)
	}
}

func ensureSessionMediaRef(rawRef, sessionID string) string {
	ref := strings.TrimSpace(rawRef)
	if ref == "" || !strings.HasPrefix(ref, "media://") {
		return ref
	}
	rest := strings.TrimPrefix(ref, "media://")
	if rest == "" || strings.Contains(rest, "/") {
		return ref
	}
	sid := pickFirst(sessionID, "_imagegen")
	return "media://" + sid + "/" + rest
}

func (g *extGateway) handleMediaRW(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if g.deps.MediaOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "media capability is not configured")
	}
	sessionID := g.boundSessionID(req, "")
	// 因为独立画廊等无活跃会话界面仍需只读访问受控共享命名空间，所以仅在非空且非法时前置拒绝；
	// 写操作 save 强制要求非空会话，其余动作交由 media.AuthorizeMediaSession / ValidateAuthorizedMediaRef 统一裁决。
	if sessionID != "" && !capimpl.IsSafeID(sessionID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "media.rw requires valid sessionId")
	}
	switch action := strings.ToLower(strings.TrimSpace(req.Action)); action {
	case "save":
		if sessionID == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "media.save requires valid sessionId")
		}
		return extMediaSave(ctx, g.deps.MediaOps, sessionID, req.Payload)
	case "read":
		return extMediaRead(ctx, g.deps.MediaOps, sessionID, req.Payload)
	case "list":
		return media.HandleList(ctx, g.deps.MediaOps, sessionID, req.Payload)
	case "list_meta":
		return media.HandleListMeta(ctx, g.deps.MediaOps, sessionID, req.Payload)
	case "validate_attach":
		return media.HandleValidateAttach(sessionID, req.Payload)
	case "validate_clipboard":
		return media.HandleValidateClipboard(sessionID, req.Payload)
	case pluginapi.MediaAssetActionUpsert:
		return media.HandleUpsertAsset(ctx, g.deps.MediaOps, sessionID, req.Caller.PluginID, req.Payload)
	case pluginapi.MediaAssetActionQuery:
		return media.HandleQueryAssets(ctx, g.deps.MediaOps, sessionID, req.Payload)
	case pluginapi.MediaAssetActionLineage:
		return media.HandleLineage(ctx, g.deps.MediaOps, sessionID, req.Payload)
	case pluginapi.MediaAssetActionDelete:
		return media.HandleDeleteAsset(ctx, g.deps.MediaOps, sessionID, req.Payload)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown media.rw action %q", action))
	}
}

func extMediaSave(ctx context.Context, ops media.MediaOps, sessionID string, payload json.RawMessage) (json.RawMessage, error) {
	var in struct{ MIME, MimeType, DataBase64, Data string }
	// 媒体写入最大允许 16 MiB 原始字节对应的 Base64 载荷，使用专属体积上限避免被常规 256 KiB 载荷限制误拒。
	if err := capimpl.DecodePayloadMax(payload, &in, extMaxMediaB64Bytes+4096); err != nil {
		return nil, err
	}
	mediaType, err := extValidateMediaMIME(pickFirst(in.MIME, in.MimeType))
	if err != nil {
		return nil, err
	}
	rawB64 := strings.TrimSpace(pickFirst(in.DataBase64, in.Data))
	if rawB64 == "" || len(rawB64) > extMaxMediaB64Bytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "media payload must be non-empty and <= 16 MiB")
	}
	data, err := base64.StdEncoding.DecodeString(rawB64)
	if err != nil || len(data) == 0 || len(data) > extMaxMediaBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid or oversized base64 media payload")
	}
	ref, err := ops.Save(ctx, sessionID, mediaType, data)
	return capimpl.MarshalResult(ctx, map[string]any{"mediaRef": ref, "uri": ref, "mime": mediaType, "mimeType": mediaType, "size": len(data)}, "{}", err)
}

func extMediaRead(ctx context.Context, ops media.MediaOps, sessionID string, payload json.RawMessage) (json.RawMessage, error) {
	var in struct {
		MediaRef, URI    string
		Offset, MaxBytes int
	}
	if err := capimpl.DecodePayload(payload, &in); err != nil {
		return nil, err
	}
	if in.Offset < 0 || in.MaxBytes < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "media.read requires non-negative range")
	}
	ref := strings.TrimSpace(pickFirst(in.MediaRef, in.URI))
	// 因为底层 MediaOps 实现可能是自定义存储或测试替身，所以在网关层强制执行跨会话授权校验，杜绝越权读盘。
	if _, _, err := media.ValidateAuthorizedMediaRef(sessionID, ref); err != nil {
		return nil, err
	}
	var (
		mediaType string
		chunk     []byte
		total     int
		err       error
	)
	if in.Offset > 0 || in.MaxBytes > 0 {
		limit := in.MaxBytes
		if limit <= 0 || limit > extMediaReadChunkBytes {
			limit = extMediaReadChunkBytes
		}
		if rr, ok := ops.(media.RangeReader); ok {
			mediaType, chunk, total, err = rr.ReadRange(ctx, sessionID, ref, in.Offset, limit)
		} else {
			mediaType, chunk, err = ops.Read(ctx, sessionID, ref)
			if err == nil {
				total = len(chunk)
				start := min(in.Offset, total)
				chunk = chunk[start:min(start+limit, total)]
			}
		}
	} else {
		mediaType, chunk, err = ops.Read(ctx, sessionID, ref)
		total = len(chunk)
	}
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	if total > extMaxMediaBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "media object exceeds 16 MiB limit")
	}
	start := min(in.Offset, total)
	nextOffset := start + len(chunk)
	return capimpl.MarshalResult(ctx, map[string]any{
		"mediaRef": ref, "uri": ref, "mime": mediaType, "mimeType": mediaType,
		"dataBase64": base64.StdEncoding.EncodeToString(chunk), "size": total,
		"offset": start, "chunkBytes": len(chunk), "nextOffset": nextOffset, "eof": nextOffset >= total,
	}, "{}", nil)
}

func extValidateMediaMIME(raw string) (string, error) {
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid media MIME type")
	}
	mt = strings.ToLower(strings.TrimSpace(mt))
	major, sub, ok := strings.Cut(mt, "/")
	if !ok || len(sub) == 0 || len(sub) > 64 || !isLowerAlnum(sub[0]) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid media MIME subtype")
	}
	for i := 1; i < len(sub); i++ {
		if c := sub[i]; !isLowerAlnum(c) && c != '.' && c != '+' && c != '-' {
			return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid media MIME subtype")
		}
	}
	if major == "image" || major == "audio" || mt == "application/pdf" || mt == "text/plain" {
		return mt, nil
	}
	return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("disallowed media MIME type %q", mt))
}

func (g *extGateway) handleSystemTrash(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if g.deps.TrashFn == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "system.trash is not configured")
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "trash" && a != "move" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown system.trash action %q", a))
	}
	var in struct{ Path string }
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	rawPath := strings.TrimSpace(in.Path)
	if rawPath == "" || strings.ContainsRune(rawPath, '\x00') {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "system.trash requires valid path")
	}
	scope, readOnly := g.resolveWorkspaceScope(ctx, req)
	abs, err := extValidateWorkspaceMutationPath(scope, g.deps.DataDir, readOnly, rawPath)
	if err != nil {
		return nil, err
	}
	return capimpl.MarshalResult(ctx, map[string]any{"trashed": true, "path": abs}, "{}", g.deps.TrashFn(ctx, abs))
}
