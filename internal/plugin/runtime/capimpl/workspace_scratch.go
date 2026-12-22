// workspace_scratch.go 实现会话临时区写入（scratch.write -> scratch://）与 30 份硬上限溢出产物落盘（artifact.spill -> artifact://）。
package capimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
	"plume/internal/plugin/host/capgate"
)

func (r *Router) handleScratchWrite(_ context.Context, req capgate.Request) (json.RawMessage, error) {
	tc, err := r.requireToolContext(req.CallID)
	if err != nil {
		return nil, err
	}
	if tc.Scratch == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "scratch manager unavailable")
	}
	sessionID := firstNonEmpty(tc.SessionID, req.SessionID)
	if !isSafeSessionID(sessionID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "scratch.write requires valid sessionId")
	}
	var in struct {
		Name    string `json:"name"`
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	// 因为合法 4 MiB 文本经 JSON 转义后可能膨胀超 4 MiB，所以解码入口放宽至数据面硬顶，由下方 len(in.Content) 精确把关。
	if err := DecodePayloadMax(req.Payload, &in, pluginapi.MaxCapabilityDataBytes); err != nil {
		return nil, err
	}
	if len(in.Content) > int(maxWorkspaceWriteBytes) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "scratch.write content exceeds 4 MiB limit")
	}
	rel := strings.TrimLeft(strings.TrimPrefix(firstNonEmpty(in.Name, in.Path), "scratch://"), "/")
	if rel == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "scratch.write requires name")
	}
	target, err := tc.Scratch.ResolveSafePath(sessionID, rel)
	if err != nil {
		if errors.Is(err, scratch.ErrPathEscape) {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, err.Error())
		}
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}
	sessionDir, err := tc.Scratch.EnsureSessionDir(sessionID)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, err.Error())
	}
	parent := filepath.Dir(target)
	if !workspace.WithinOrIs(sessionDir, parent) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "scratch path escapes session directory")
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "create scratch dir failed: "+err.Error())
	}
	if info, serr := os.Lstat(target); serr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "scratch target is a symlink")
		}
		if info.IsDir() {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "scratch target is a directory")
		}
	} else if !errors.Is(serr, os.ErrNotExist) {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, serr.Error())
	}
	if err := writeBytesAtomic(target, []byte(in.Content), 0o600); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "write scratch file failed: "+err.Error())
	}
	cleanRel := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(rel)), "./")
	return MarshalJSON(map[string]string{
		"uri":  "scratch://" + cleanRel,
		"path": target,
	})
}

func (r *Router) handleArtifactSpill(_ context.Context, req capgate.Request) (json.RawMessage, error) {
	tc, err := r.requireToolContext(req.CallID)
	if err != nil {
		return nil, err
	}
	store := tc.Artifacts
	if store == nil && tc.Scratch != nil {
		store = tc.Scratch.Artifacts()
	}
	if store == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "artifact store unavailable")
	}
	sessionID := firstNonEmpty(tc.SessionID, req.SessionID)
	if !isSafeSessionID(sessionID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "artifact.spill requires valid sessionId")
	}
	var in struct {
		Name     string `json:"name"`
		Tool     string `json:"tool"`
		Content  string `json:"content"`
		MimeType string `json:"mimeType"`
	}
	// 因为合法 4 MiB 文本经 JSON 转义后可能膨胀超 4 MiB，所以解码入口放宽至数据面硬顶，由下方 len(in.Content) 精确把关。
	if err := DecodePayloadMax(req.Payload, &in, pluginapi.MaxCapabilityDataBytes); err != nil {
		return nil, err
	}
	if len(in.Content) > int(maxWorkspaceWriteBytes) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "artifact.spill content exceeds 4 MiB limit")
	}
	toolLabel := firstNonEmpty(in.Tool, in.Name, req.Caller.PluginID)
	if toolLabel == "" && in.Content == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "artifact.spill requires name or content")
	}

	unlock := r.lockStore("artifact:" + sessionID)
	defer unlock()

	// 按每会话 30 份硬上限前置检查，防止 ArtifactStore.Keep 静默淘汰旧条目而绕过配额拒绝语义。
	existing, err := store.List(sessionID)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "list session artifacts failed: "+err.Error())
	}
	wantID := scratch.ArtifactID(toolLabel, in.Content)
	exists := false
	for _, item := range existing {
		if item.ID == wantID {
			exists = true
			break
		}
	}
	if !exists && len(existing) >= scratch.MaxArtifacts {
		return nil, pluginapi.NewError(pluginapi.CodeQuotaExceeded, fmt.Sprintf("session artifact spill limit (%d) reached", scratch.MaxArtifacts))
	}
	meta, err := store.Keep(sessionID, toolLabel, in.Content)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "spill artifact failed: "+err.Error())
	}
	return MarshalJSON(map[string]any{
		"uri":        "artifact://" + meta.ID,
		"id":         meta.ID,
		"characters": meta.Characters,
	})
}
