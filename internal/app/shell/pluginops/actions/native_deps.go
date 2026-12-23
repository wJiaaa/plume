// native_deps.go 构造并导出图像（V17/V18）与用量设置（V25）原生视图所需的受控 Deps 工厂。
package actions

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskmedia "plume/internal/app/desktop/media"
	viewsimage "plume/internal/app/pluginviews/ops/image"
	viewsusage "plume/internal/app/pluginviews/ops/usage"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/ui/engines/pluginsurface"
)

// ImageDeps 构造 plume.image 画廊页（V17，isGallery=true）与生图工具卡（V18，isGallery=false）所需的受控回调集合。
// 须在 UI 渲染期调用。
func (h *Host) ImageDeps(v pluginsurface.View, isGallery bool) viewsimage.Deps {
	c := currentUIContext()
	store := h.mediaStoreOnUI()
	workCtx := h.workCtx()
	callerSID := cmp.Or(strings.TrimSpace(v.SessionID), h.activeSessionIDOnUI())
	resolveObject := func(ref string) string {
		if objectID, err := store.ResolveAuthorizedObject(workCtx, callerSID, ref); err == nil {
			return objectID
		}
		return ""
	}
	resolveAbs := func(ref string) string {
		if absPath, _, err := store.ResolveAuthorizedMediaFile(workCtx, callerSID, ref); err == nil {
			return absPath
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
		Annotate: func(mediaRef string, saved func(string)) {
			if h == nil || h.deps.OpenAnnotate == nil {
				return
			}
			absPath := resolveAbs(mediaRef)
			if absPath == "" {
				return
			}
			sid := cmp.Or(strings.TrimSpace(v.SessionID), h.activeSessionIDOnUI())
			h.deps.OpenAnnotate(absPath, sid, func(rawPNG []byte) {
				if len(rawPNG) == 0 || saved == nil || h.closed.Load() || workCtx.Err() != nil {
					return
				}
				derivedRef, err := store.Save(workCtx, sessionops.ImageGenMediaSessionID, "image/png", rawPNG)
				if err != nil {
					return
				}
				if sid != "" && store.Store != nil {
					if objectID, rerr := store.ResolveAuthorizedObject(workCtx, sid, derivedRef); rerr == nil {
						// 同步登记来源会话归属，确保当前会话媒体列表可见；失败不阻断已写入 _imagegen 的批注返回。
						_ = store.Store.RecordMediaRef(workCtx, sid, objectID, "image/png")
					}
				}
				saved(derivedRef)
			})
		},
		ApplyResult: func(resp pluginapi.MediaGalleryActionResponse) (viewsimage.ActionOutcome, error) {
			return h.ApplyImageNativeActionOutcome(v, isGallery, resp)
		},
		LocateInSession: func(sessionID, callID, mediaRef string) {
			h.DispatchImageCardLocate(c, sessionID, callID, mediaRef)
		},
		SaveMedia: func(mediaRef string) error {
			return h.SaveAuthorizedDeviceMediaImage(v, mediaRef)
		},
		RevealMedia: func(mediaRef string) error {
			return h.RevealAuthorizedDeviceMediaImage(v, mediaRef)
		},
	}
}

// UsageDeps 构造 plume.usage 使用统计设置页（V25）所需的导出目录选择回调集合。
func (h *Host) UsageDeps() viewsusage.Deps {
	return viewsusage.Deps{
		PickExportDir: h.PickUsageExportDir,
	}
}
