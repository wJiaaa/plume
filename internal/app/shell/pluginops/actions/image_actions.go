// image_actions.go 承载 plume.image 对话流生图工具卡受控媒体复制、草稿附加、另存为、文件定位、标签页预览与批注血缘落库。
package actions

import (
	"cmp"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/plugin/runtime/capext/media"
	"plume/internal/ui/engines/pluginsurface"
)

func (h *Host) sessionStoreSafe() *session.Store {
	if h != nil && h.rt != nil && h.rt.Data != nil {
		return h.rt.Data.Store
	}
	return nil
}

func (h *Host) sessionStoreOnUI() *session.Store {
	if st := h.sessionStoreSafe(); st != nil {
		return st
	}
	if h != nil && h.deps.App != nil && h.deps.App.RT != nil && h.deps.App.RT.Data != nil {
		return h.deps.App.RT.Data.Store
	}
	return nil
}

func (h *Host) mediaStoreOnUI() sessionops.PluginMediaStore {
	return sessionops.PluginMediaStore{DataDir: h.resolveDataDirOnUI(), Store: h.sessionStoreOnUI()}
}

// CopyAuthorizedCardMediaImage 在主线程校验跨会话媒体授权后，将目标图片编码为 PNG 写入系统剪贴板（须在 UI 主线程调用）。
func (h *Host) CopyAuthorizedCardMediaImage(v pluginsurface.View, mediaRef string) error {
	if h == nil || h.deps.App == nil {
		return errors.New("host app unavailable")
	}
	callerSID := cmp.Or(strings.TrimSpace(v.SessionID), h.activeSessionIDOnUI())
	return CopyAuthorizedDeviceMediaImageWithWriter(h.workCtx(), callerSID, h.mediaStoreOnUI(), mediaRef, h.deps.App.Host.WriteClipboardImage)
}

// AttachAuthorizedCardMediaImage 在主线程校验跨会话媒体授权后，将图片附加至目标会话输入框草稿（须在 UI 主线程调用）。
func (h *Host) AttachAuthorizedCardMediaImage(v pluginsurface.View, sessionID, mediaRef string) error {
	if h == nil || h.deps.App == nil {
		return errors.New("host app unavailable")
	}
	if h.deps.ApplyComposerDraft == nil {
		return errors.New("composer draft target unavailable")
	}
	callerSID := cmp.Or(strings.TrimSpace(v.SessionID), h.activeSessionIDOnUI())
	targetSID := cmp.Or(strings.TrimSpace(sessionID), callerSID)
	store := h.mediaStoreOnUI()
	workCtx := h.workCtx()
	attachPaths := media.ResolveAuthorizedAttachMediaPaths(callerSID, []string{mediaRef}, func(ref string) (string, string, error) {
		return store.ResolveMediaFile(workCtx, ref)
	})
	if len(attachPaths) == 0 {
		return errors.New("media reference unauthorized or unavailable")
	}
	h.deps.ApplyComposerDraft(h.deps.App.DraftTarget(targetSID), "", true, attachPaths)
	return nil
}

// OpenAuthorizedMediaLightbox 在主线程校验当前会话对 media:// 图片引用的权限与归属后，
// 于目标窗格所属窗口打开标准看图灯箱；跨会话越权、非图片扩展名或已失效引用静默拒绝并返回 false。
func (h *Host) OpenAuthorizedMediaLightbox(sessionID, paneID, mediaRef string) bool {
	if h == nil || h.deps.App == nil {
		return false
	}
	callerSID := cmp.Or(strings.TrimSpace(sessionID), h.activeSessionIDOnUI())
	canonicalRef, err := media.ValidateClipboardMediaRef(callerSID, mediaRef)
	if err != nil {
		return false
	}
	objectID, err := h.mediaStoreOnUI().ResolveAuthorizedObject(h.workCtx(), callerSID, canonicalRef)
	if err != nil || objectID == "" {
		return false
	}
	h.deps.App.OpenImageLightboxFor(paneID, []state.LightboxImage{{
		Title:      objectID,
		Path:       objectID,
		FromBubble: true,
	}}, 0)
	return true
}

// OpenAuthorizedCardMediaInTab 在主线程校验跨会话授权后，尝试于右侧文件预览标签页打开目标图片；不可用时返回 false 供卡片回退灯箱。
func (h *Host) OpenAuthorizedCardMediaInTab(v pluginsurface.View, mediaRef string) bool {
	if h == nil || h.deps.App == nil || h.deps.OpenFilePreview == nil {
		return false
	}
	callerSID := cmp.Or(strings.TrimSpace(v.SessionID), h.activeSessionIDOnUI())
	absPath, err := h.mediaStoreOnUI().ResolveAuthorizedDeviceMediaFile(h.workCtx(), callerSID, mediaRef)
	if err != nil || absPath == "" {
		return false
	}
	h.deps.OpenFilePreview(absPath, 0)
	return true
}

// AnnotateAuthorizedCardMediaImage 校验跨会话授权后拉起宿主批注编辑器；
// 用户确认保存后将派生 PNG 写入 _imagegen CAS、同步登记 media_assets 与 media_lineage 血缘边，再回调 saved(derivedRef)。
func (h *Host) AnnotateAuthorizedCardMediaImage(v pluginsurface.View, mediaRef string, saved func(derivedRef string)) {
	if h == nil || h.deps.App == nil || h.deps.OpenAnnotate == nil {
		return
	}
	callerSID := cmp.Or(strings.TrimSpace(v.SessionID), h.activeSessionIDOnUI())
	store := h.mediaStoreOnUI()
	workCtx := h.workCtx()
	parentRef := strings.TrimSpace(mediaRef)
	absPath, err := store.ResolveAuthorizedDeviceMediaFile(workCtx, callerSID, parentRef)
	if err != nil || absPath == "" {
		return
	}
	sid := callerSID
	h.deps.OpenAnnotate(absPath, sid, func(rawPNG []byte) {
		if len(rawPNG) == 0 || saved == nil || h.closed.Load() || workCtx.Err() != nil {
			return
		}
		derivedRef, saveErr := store.Save(workCtx, sessionops.ImageGenMediaSessionID, "image/png", rawPNG)
		if saveErr != nil {
			log.Printf("plume: save annotated image to CAS failed: %v", saveErr)
			return
		}
		if sid != "" && store.Store != nil {
			if objectID, rerr := store.ResolveAuthorizedObject(workCtx, sid, derivedRef); rerr == nil {
				// 同步登记来源会话归属，确保当前会话参考图序号可见；失败不阻断已写入 _imagegen 的批注返回。
				if recErr := store.Store.RecordMediaRef(workCtx, sid, objectID, "image/png"); recErr != nil {
					log.Printf("plume: record annotated media_ref for session %s failed: %v", sid, recErr)
				}
			}
		}
		if store.Store != nil {
			// 通过 PluginMediaStore.UpsertAsset 原子写入资产与血缘，并自动将非共享父参考图提升至 _imagegen。
			if uerr := store.UpsertAsset(workCtx, callerSID, pluginapi.MediaAssetUpsertRequest{
				MediaRef:  derivedRef,
				Kind:      "annotated",
				Source:    "host.annotate",
				SessionID: sid,
				Parents:   []pluginapi.MediaAssetParent{{MediaRef: parentRef, Relation: "annotate"}},
			}); uerr != nil {
				log.Printf("plume: upsert annotated image asset %s failed: %v", derivedRef, uerr)
			}
		}
		saved(derivedRef)
	})
}

// SaveAuthorizedDeviceMediaImage 在主线程校验跨会话媒体授权并捕获保存对话框句柄，
// 再在后台协程读取有界媒体字节、弹出保存框并原子写盘；宿主关闭时取消保存（须在 UI 主线程调用）。
func (h *Host) SaveAuthorizedDeviceMediaImage(v pluginsurface.View, mediaRef string) error {
	if h == nil || h.deps.App == nil {
		return errors.New("host app unavailable")
	}
	if h.closed.Load() {
		return context.Canceled
	}
	app := h.deps.App
	callerSID := cmp.Or(strings.TrimSpace(v.SessionID), h.activeSessionIDOnUI())
	store := h.mediaStoreOnUI()
	absPath, err := store.ResolveAuthorizedDeviceMediaFile(h.workCtx(), callerSID, mediaRef)
	if err != nil {
		return err
	}
	saveDlg := app.Host.SaveFileDialog
	if saveDlg == nil {
		return errors.New("save file dialog unavailable")
	}
	rt := h.rt
	workCtx := h.workCtx()
	title := locales.LightboxSaveDialogTitle()
	postToast := func(msg, kind string) {
		if rt != nil && rt.HasDispatch() && !h.closed.Load() {
			rt.Dispatch(func() {
				if !h.closed.Load() {
					app.PushToast(ui.Toast{Title: msg, Type: kind})
				}
			})
		}
	}
	runSave := func() {
		if h.closed.Load() || workCtx.Err() != nil {
			return
		}
		raw, readErr := sessionops.ReadBoundedDeviceMediaBytes(absPath)
		if readErr != nil {
			postToast(locales.LightboxReadSourceFailedToast(readErr.Error()), "error")
			return
		}
		if h.closed.Load() || workCtx.Err() != nil {
			return
		}
		dst, saveErr := saveDlg(mygo.SaveDialogOptions{Title: title, DefaultPath: filepath.Base(absPath)})
		if h.closed.Load() || workCtx.Err() != nil {
			return
		}
		if saveErr == nil {
			dst = strings.TrimSpace(dst)
			if dst == "" {
				return
			}
			saveErr = deskmedia.WriteFileAtomic(dst, raw, 0o644)
		}
		if saveErr != nil {
			postToast(locales.LightboxSaveFailedToast(saveErr.Error()), "error")
			return
		}
		postToast(locales.LightboxSavedToast(filepath.Base(dst)), "success")
	}
	if rt != nil {
		rt.Spawn(runSave)
		return nil
	}
	go runSave()
	return nil
}

// RevealAuthorizedDeviceMediaImage 在前置跨会话媒体授权校验通过后，于系统文件管理器中定位显示该媒体文件（须在 UI 主线程调用）。
func (h *Host) RevealAuthorizedDeviceMediaImage(v pluginsurface.View, mediaRef string) error {
	if h == nil || h.deps.App == nil {
		return errors.New("host app unavailable")
	}
	callerSID := cmp.Or(strings.TrimSpace(v.SessionID), h.activeSessionIDOnUI())
	store := h.mediaStoreOnUI()
	absPath, err := store.ResolveAuthorizedDeviceMediaFile(h.workCtx(), callerSID, mediaRef)
	if err == nil {
		_, err = os.Stat(absPath)
	}
	if err != nil {
		return err
	}
	if h.showItemInFolder != nil {
		h.showItemInFolder(absPath)
	}
	return nil
}

// CopyAuthorizedDeviceMediaImageWithWriter 复用 sessionops 授权媒体解析与 16 MiB 有界读盘，
// 将受权媒体转码为 PNG 后通过 writeImg 写入系统剪贴板。
func CopyAuthorizedDeviceMediaImageWithWriter(
	ctx context.Context,
	callerSID string,
	store sessionops.PluginMediaStore,
	mediaRef string,
	writeImg func([]byte) error,
) error {
	if writeImg == nil {
		return errors.New("clipboard image writer unavailable")
	}
	absPath, err := store.ResolveAuthorizedDeviceMediaFile(ctx, callerSID, mediaRef)
	if err != nil {
		return err
	}
	raw, err := sessionops.ReadBoundedDeviceMediaBytes(absPath)
	if err == nil {
		raw, err = media.EncodeImageToPNG(raw)
	}
	if err != nil {
		return err
	}
	return writeImg(raw)
}
