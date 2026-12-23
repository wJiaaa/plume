// native_deps.go 构造并导出对话流生图工具卡（V18）与用量设置（V25）原生视图所需的受控 Deps 工厂。
package actions

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	viewsimage "plume/internal/app/pluginviews/ops/image"
	viewsusage "plume/internal/app/pluginviews/ops/usage"
	"plume/internal/ui/engines/pluginsurface"
)

// ImageCardDeps 构造 plume.image 对话流生图工具卡（V18）所需的受控窄回调集合。
// 须在 UI 渲染期调用。
func (h *Host) ImageCardDeps(v pluginsurface.View) viewsimage.Deps {
	store := h.mediaStoreOnUI()
	workCtx := h.workCtx()
	callerSID := cmp.Or(strings.TrimSpace(v.SessionID), h.activeSessionIDOnUI())
	resolveObject := func(ref string) string {
		if objectID, err := store.ResolveAuthorizedObject(workCtx, callerSID, ref); err == nil {
			return objectID
		}
		return ""
	}
	return viewsimage.Deps{
		Bitmap: func(mediaRef string, maxSide int) (*ui.Bitmap, bool) {
			if h == nil || h.deps.App == nil {
				return nil, false
			}
			objectID := resolveObject(mediaRef)
			if objectID == "" {
				return nil, false
			}
			if maxSide > 0 {
				return deskmedia.MediaThumbBitmapState(h.deps.App, objectID, maxSide)
			}
			return deskmedia.MediaBitmapState(h.deps.App, objectID)
		},
		CopyMedia: func(mediaRef string) error {
			return h.CopyAuthorizedCardMediaImage(v, mediaRef)
		},
		AttachMedia: func(sessionID, mediaRef string) error {
			return h.AttachAuthorizedCardMediaImage(v, sessionID, mediaRef)
		},
		SaveMedia: func(mediaRef string) error {
			return h.SaveAuthorizedDeviceMediaImage(v, mediaRef)
		},
		RevealMedia: func(mediaRef string) error {
			return h.RevealAuthorizedDeviceMediaImage(v, mediaRef)
		},
		OpenInTab: func(mediaRef string) bool {
			return h.OpenAuthorizedCardMediaInTab(v, mediaRef)
		},
		Annotate: func(mediaRef string, saved func(string)) {
			h.AnnotateAuthorizedCardMediaImage(v, mediaRef, saved)
		},
	}
}

// UsageDeps 构造 plume.usage 使用统计设置页（V25）所需的导出目录选择回调集合。
func (h *Host) UsageDeps() viewsusage.Deps {
	return viewsusage.Deps{
		PickExportDir: h.PickUsageExportDir,
	}
}
