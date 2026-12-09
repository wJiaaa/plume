// model_media_ext.go 注册并实装模型补全、生图、用量统计、会话媒体读写与受控废纸篓高阶能力处理器。
// 核心入口 registerModelMediaExtHandlers 由 RegisterAll 装配，并串联 resources_git.go 的资源/Git/变更能力。
package capext

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"mime"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	extMaxModelTokens      = 16384
	extMaxPromptBytes      = 64 * 1024
	extMaxMediaBytes       = 16 * 1024 * 1024
	extMaxMediaB64Bytes    = ((extMaxMediaBytes + 2) / 3) * 4
	extMediaReadChunkBytes = pluginapi.MaxStdioChunkBytes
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
	registerAudited(r, deps, pluginapi.CapUsageScan, gw.handleUsageScan)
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
	in, err := extDecodeModelComplete(req.Payload)
	if err != nil {
		return nil, err
	}
	resp, err := g.deps.ModelOps.Complete(ctx, in)
	return marshalResult(ctx, resp, "{}", err)
}

func extDecodeModelComplete(raw json.RawMessage) (ModelCompleteRequest, error) {
	var wire struct {
		Model, System string
		Messages      []json.RawMessage
		MaxTokens     int
		Temperature   *float64
	}
	if err := DecodePayload(raw, &wire); err != nil {
		return ModelCompleteRequest{}, err
	}
	if len(wire.Messages) == 0 {
		return ModelCompleteRequest{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.complete requires non-empty messages")
	}
	msgs := make([]llm.Message, 0, len(wire.Messages))
	for i, rawMsg := range wire.Messages {
		var m llm.Message
		if err := json.Unmarshal(rawMsg, &m); err != nil {
			var simple struct{ Role, Content string }
			if json.Unmarshal(rawMsg, &simple) != nil {
				return ModelCompleteRequest{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid message[%d]", i))
			}
			m = llm.Message{Role: simple.Role}
			if simple.Content != "" {
				m.Content = []llm.Content{{Type: "text", Text: simple.Content}}
			}
		}
		if m.Role = strings.TrimSpace(m.Role); m.Role == "" || len(m.Content) == 0 {
			return ModelCompleteRequest{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("message[%d] requires role and content", i))
		}
		msgs = append(msgs, m)
	}
	if wire.MaxTokens < 0 {
		return ModelCompleteRequest{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "maxTokens must be non-negative")
	}
	if wire.Temperature != nil {
		if t := *wire.Temperature; math.IsNaN(t) || math.IsInf(t, 0) || t < 0 || t > 2 {
			return ModelCompleteRequest{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "temperature must be in [0, 2]")
		}
	}
	return ModelCompleteRequest{
		Model: strings.TrimSpace(wire.Model), System: wire.System, Messages: msgs,
		MaxTokens: min(wire.MaxTokens, extMaxModelTokens), Temperature: wire.Temperature,
	}, nil
}

func (g *extGateway) handleModelImage(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if g.deps.ModelOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "model image capability is not configured")
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "generate" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown model.image action %q", a))
	}
	var in ModelImageRequest
	if err := DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	in.Prompt, in.Model, in.Size = strings.TrimSpace(in.Prompt), strings.TrimSpace(in.Model), strings.TrimSpace(in.Size)
	if in.Prompt == "" || len(in.Prompt) > extMaxPromptBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "model.image requires valid prompt")
	}
	sid := g.boundSessionID(req, in.SessionID)
	if sid != "" && !IsSafeID(sid) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid model.image sessionId")
	}
	in.SessionID = sid
	resp, err := g.deps.ModelOps.GenerateImage(ctx, in)
	if err != nil {
		return nil, MapErr(ctx, err)
	}
	return normalizeModelImageResponse(resp, sid)
}

func normalizeModelImageResponse(resp ModelImageResponse, sessionID string) (json.RawMessage, error) {
	items := make([]ImageResult, 0, max(len(resp.Images), 1))
	if len(resp.Images) > 0 {
		for _, img := range resp.Images {
			ref := ensureSessionMediaRef(img.Ref, sessionID)
			if ref == "" {
				continue
			}
			img.Ref = ref
			img.MIME = strings.TrimSpace(img.MIME)
			img.Caption = strings.TrimSpace(img.Caption)
			items = append(items, img)
		}
	} else if ref := ensureSessionMediaRef(resp.MediaRef, sessionID); ref != "" {
		items = append(items, ImageResult{
			Ref:  ref,
			MIME: strings.TrimSpace(resp.MIME),
		})
	}
	return MarshalJSON(map[string]any{"images": items})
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

func (g *extGateway) handleUsageScan(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if g.deps.ModelOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "usage scan capability is not configured")
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != "scan" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown usage.scan action %q", a))
	}
	var in UsageScanRequest
	if err := DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	in.SessionID = strings.TrimSpace(in.SessionID)
	in.SinceRFC = strings.TrimSpace(in.SinceRFC)
	in.UntilRFC = strings.TrimSpace(in.UntilRFC)
	if in.SessionID != "" && !IsSafeID(in.SessionID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid usage.scan sessionId")
	}
	if in.SinceUnix < 0 || in.UntilUnix < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "usage.scan unix timestamp must be non-negative")
	}
	sinceT, err1 := resolveUsageTimestamp(&in.SinceRFC, &in.SinceUnix)
	untilT, err2 := resolveUsageTimestamp(&in.UntilRFC, &in.UntilUnix)
	if err1 != nil || err2 != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid RFC3339 usage.scan timestamp")
	}
	if !sinceT.IsZero() && !untilT.IsZero() && sinceT.After(untilT) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "usage.scan since must not be after until")
	}
	raw, err := g.deps.ModelOps.ScanUsage(ctx, in)
	if err != nil {
		return nil, MapErr(ctx, err)
	}
	return normalizeUsageScanResponse(raw)
}

func resolveUsageTimestamp(rfc *string, unixSec *int64) (time.Time, error) {
	if *rfc != "" {
		t, err := time.Parse(time.RFC3339Nano, *rfc)
		if err != nil {
			return time.Time{}, err
		}
		if *unixSec == 0 {
			*unixSec = t.Unix()
		}
		return t, nil
	}
	if *unixSec > 0 {
		t := time.Unix(*unixSec, 0).UTC()
		*rfc = t.Format(time.RFC3339)
		return t, nil
	}
	return time.Time{}, nil
}

func normalizeUsageScanResponse(raw json.RawMessage) (json.RawMessage, error) {
	obj := map[string]any{}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 {
		if !json.Valid(trimmed) || trimmed[0] != '{' {
			return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "usage.scan returned invalid JSON")
		}
		if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
			return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "usage.scan returned invalid JSON")
		}
	}
	if _, hasReq := obj["requests"]; !hasReq {
		if ent, hasEnt := obj["entries"]; hasEnt {
			obj["requests"] = ent
		}
	}
	if _, hasEnt := obj["entries"]; !hasEnt {
		if reqs, hasReq := obj["requests"]; hasReq {
			obj["entries"] = reqs
		}
	}
	for _, k := range []string{"inputTokens", "outputTokens", "cacheReadTokens", "cacheWriteTokens", "requests", "totalCost", "entries"} {
		if _, ok := obj[k]; !ok {
			obj[k] = 0
		}
	}
	if _, ok := obj["breakdown"]; !ok || obj["breakdown"] == nil {
		obj["breakdown"] = map[string]any{}
	}
	return MarshalJSON(obj)
}

func (g *extGateway) handleMediaRW(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if g.deps.MediaOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "media capability is not configured")
	}
	sessionID := g.boundSessionID(req, "")
	if !IsSafeID(sessionID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "media.rw requires valid sessionId")
	}
	switch action := strings.ToLower(strings.TrimSpace(req.Action)); action {
	case "save":
		return extMediaSave(ctx, g.deps.MediaOps, sessionID, req.Payload)
	case "read":
		return extMediaRead(ctx, g.deps.MediaOps, sessionID, req.Payload)
	case "list":
		items, err := g.deps.MediaOps.List(ctx, sessionID)
		if items == nil {
			items = []string{}
		}
		return marshalResult(ctx, map[string]any{"items": items, "mediaRefs": items}, "{}", err)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown media.rw action %q", action))
	}
}

func extMediaSave(ctx context.Context, ops MediaOps, sessionID string, payload json.RawMessage) (json.RawMessage, error) {
	var in struct{ MIME, MimeType, DataBase64, Data string }
	// 媒体写入最大允许 16 MiB 原始字节对应的 Base64 载荷，使用专属体积上限避免被常规 256 KiB 载荷限制误拒。
	if err := decodePayloadMax(payload, &in, extMaxMediaB64Bytes+4096); err != nil {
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
	return marshalResult(ctx, map[string]any{"mediaRef": ref, "uri": ref, "mime": mediaType, "mimeType": mediaType, "size": len(data)}, "{}", err)
}

type mediaRangeReader interface {
	ReadRange(ctx context.Context, sessionID, mediaRef string, offset, maxBytes int) (mimeType string, chunk []byte, totalSize int, err error)
}

func extMediaRead(ctx context.Context, ops MediaOps, sessionID string, payload json.RawMessage) (json.RawMessage, error) {
	var in struct {
		MediaRef, URI    string
		Offset, MaxBytes int
	}
	if err := DecodePayload(payload, &in); err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(pickFirst(in.MediaRef, in.URI))
	if !strings.HasPrefix(ref, "media://") || !pluginapi.IsSafeRelativePath(strings.TrimPrefix(ref, "media://")) || in.Offset < 0 || in.MaxBytes < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "media.read requires safe media:// ref and non-negative range")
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
		if rr, ok := ops.(mediaRangeReader); ok {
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
		return nil, MapErr(ctx, err)
	}
	if total > extMaxMediaBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "media object exceeds 16 MiB limit")
	}
	start := min(in.Offset, total)
	nextOffset := start + len(chunk)
	return marshalResult(ctx, map[string]any{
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
	if err := DecodePayload(req.Payload, &in); err != nil {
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
	return marshalResult(ctx, map[string]any{"trashed": true, "path": abs}, "{}", g.deps.TrashFn(ctx, abs))
}
