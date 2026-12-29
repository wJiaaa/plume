// image_actions.go 承载对话流受控 media:// 图片灯箱打开及宿主共享媒体存储辅助。
package actions

import (
	"cmp"
	"strings"

	"plume/internal/app/shell/turnhost/sessionops"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext/media"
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
	h.deps.App.OpenImageLightboxFor(paneID, []stateoverlay.LightboxImage{{
		Title:      objectID,
		Path:       objectID,
		FromBubble: true,
	}}, 0)
	return true
}
