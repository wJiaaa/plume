// fake_files_export.go 实现 plugintest 纯内存假宿主的 files.export（reveal/save/save_as）受控导出与定位处理。
package plugintest

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

// RevealedMediaCall 记录插件通过 files.export/reveal 发起的单次文件管理器定位请求。
type RevealedMediaCall struct {
	MediaRef     string
	GestureToken string
}

func (b *fakeBackend) handleFilesExport(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case pluginapi.FilesExportActionReveal:
		return b.handleFilesExportReveal(ctx, req)
	case "save":
		return b.handleFilesExportSave(req)
	case "save_as":
		return b.handleFilesExportSaveAs(req)
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported files.export action")
	}
}

func (b *fakeBackend) handleFilesExportReveal(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in struct {
		MediaRef     string `json:"mediaRef"`
		GestureToken string `json:"gestureToken"`
	}
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid files.export reveal payload")
	}
	tok := strings.TrimSpace(in.GestureToken)
	if tok == "" {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "files.export reveal requires gestureToken")
	}
	scope, _, canonical, err := parseFakeMediaRef(in.MediaRef, req.SessionID)
	if err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	if !isAllowedFakeMediaScope(req.SessionID, scope) {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cross-session media reveal is forbidden")
	}
	b.mu.Lock()
	fn := b.filesExportRevealFn
	b.mu.Unlock()
	if fn != nil {
		if err := fn(ctx, canonical, tok); err != nil {
			return pluginapi.CapabilityResult{}, err
		}
	}
	b.mu.Lock()
	b.revealedMedia = append(b.revealedMedia, RevealedMediaCall{MediaRef: canonical, GestureToken: tok})
	b.mu.Unlock()
	return marshalCapData(map[string]bool{"ok": true})
}

func (b *fakeBackend) handleFilesExportSave(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in pluginsdk.FileExportRequest
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid files.export save payload")
	}
	ref := strings.TrimSpace(in.MediaRef)
	b64 := strings.TrimSpace(in.ContentBase64)
	if (ref == "") == (b64 == "") {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save requires exactly one of mediaRef or contentBase64")
	}
	var size int64
	name := strings.TrimSpace(in.Filename)
	if ref != "" {
		scope, objID, _, err := parseFakeMediaRef(ref, req.SessionID)
		if err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		if !isAllowedFakeMediaScope(req.SessionID, scope) {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cross-session media export is forbidden")
		}
		if name == "" {
			name = objID
		}
		size = 64
	} else {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil || len(raw) == 0 {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid contentBase64")
		}
		size = int64(len(raw))
	}
	if name == "" {
		name = "export.bin"
	}
	dir := strings.TrimSpace(in.Dir)
	if dir == "" {
		dir = "/exports"
	}
	return marshalCapData(pluginsdk.FileExportResult{Path: strings.TrimRight(dir, "/") + "/" + name, Size: size})
}

func (b *fakeBackend) handleFilesExportSaveAs(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	var in pluginsdk.FileSaveAsRequest
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid files.export save_as payload")
	}
	if strings.TrimSpace(in.GestureToken) == "" {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "files.export save_as requires gestureToken")
	}
	sources := 0
	if strings.TrimSpace(in.MediaRef) != "" {
		sources++
	}
	if strings.TrimSpace(in.ContentBase64) != "" {
		sources++
	}
	if strings.TrimSpace(in.SourcePath) != "" {
		sources++
	}
	if sources != 1 {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save_as requires exactly one source")
	}
	if ref := strings.TrimSpace(in.MediaRef); ref != "" {
		scope, _, _, err := parseFakeMediaRef(ref, req.SessionID)
		if err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		if !isAllowedFakeMediaScope(req.SessionID, scope) {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cross-session media export is forbidden")
		}
	}
	name := cmp.Or(strings.TrimSpace(in.Filename), "export.bin")
	return marshalCapData(pluginsdk.FileSaveAsResult{Path: "/exports/" + name, Size: 64})
}
