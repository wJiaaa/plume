// preview_actions.go 提供原生交互网页预览面板与对话卡片的直接宿主动作（激活、暂停、移入/切回面板、
// 重载、关闭、Tweak 单一事实源读写与重置、整页截图复制与静帧海报解码），零 UI RPC。
package panelctrl

import (
	"cmp"
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	statewf "plume/internal/app/state/workflow"
)

// PreviewList 返回指定会话的全部交互网页预览快照副本。
func (c *Controller) PreviewList(sessionID string) []webprev.PreviewSnapshot {
	svc := c.Service()
	if svc == nil || svc.PreviewStore() == nil {
		return nil
	}
	return svc.PreviewStore().ListForSession(cmp.Or(strings.TrimSpace(sessionID), c.activeSessionID()))
}

// PreviewGet 按快照 ID 读取单个交互网页预览快照副本。
func (c *Controller) PreviewGet(snapshotID string) (webprev.PreviewSnapshot, bool) {
	svc := c.Service()
	if svc == nil || svc.PreviewStore() == nil {
		return webprev.PreviewSnapshot{}, false
	}
	return svc.PreviewStore().Get(snapshotID)
}

// PreviewHasLiveHandle 报告指定快照当前是否存在活跃未销毁的沙箱 WebView 句柄。
func (c *Controller) PreviewHasLiveHandle(snapshotID string) bool {
	svc := c.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return false
	}
	live := svc.PreviewHost().LiveHandle(snapshotID)
	return live != nil && !live.IsDestroyed()
}

// PreviewPosterBitmap 解码并返回指定预览快照缓存的静帧海报位图。
func (c *Controller) PreviewPosterBitmap(snapshotID string) *ui.Bitmap {
	svc := c.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return nil
	}
	raw := svc.PreviewHost().PosterPNG(snapshotID)
	if len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil
	}
	return bmp
}

// PreviewMarkUserGesture 记录指定预览快照的原生用户手势，供 plume.send 2s 一次性防伪校验使用。
func (c *Controller) PreviewMarkUserGesture(snapshotID string) {
	if svc := c.Service(); svc != nil && svc.PreviewHost() != nil {
		svc.PreviewHost().MarkUserGesture(snapshotID)
	}
}

// PreviewActivateInChat 在对话流卡片中激活交互网页预览。
func (c *Controller) PreviewActivateInChat(ctx context.Context, sessionID, surfaceID, snapshotID string) error {
	svc := c.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return webpage.ErrDriverUnavailable
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), c.activeSessionID())
	if _, err := svc.PreviewHost().ActivateInChat(ctx, c.PreviewLease(), sid, strings.TrimSpace(surfaceID), snapshotID); err != nil {
		return err
	}
	c.NotifyPreview()
	return nil
}

// PreviewDeactivateChat 将对话流交互网页预览降级为静帧海报。
func (c *Controller) PreviewDeactivateChat(snapshotID string) {
	if svc := c.Service(); svc != nil && svc.PreviewHost() != nil {
		svc.PreviewHost().DeactivateChatToPoster(snapshotID, false)
		c.NotifyPreview()
	}
}

// PreviewMoveToPanel 将指定快照移入右侧交互网页预览面板并触发面板展开。
func (c *Controller) PreviewMoveToPanel(ctx context.Context, sessionID, surfaceID, snapshotID string) error {
	svc := c.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return webpage.ErrDriverUnavailable
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), c.activeSessionID())
	surf := cmp.Or(strings.TrimSpace(surfaceID), string(statewf.PanelWebPreview))
	if _, err := svc.PreviewHost().MoveToPanel(ctx, c.PreviewLease(), sid, surf, snapshotID); err != nil {
		return err
	}
	if c.deps.OpenPreviewPanel != nil {
		c.runUI(func() { c.deps.OpenPreviewPanel(sid, snapshotID) })
	}
	c.NotifyPreview()
	return nil
}

// PreviewReturnFromPanel 将右侧预览面板中的快照切回对话流静帧态。
func (c *Controller) PreviewReturnFromPanel(snapshotID string) {
	if svc := c.Service(); svc != nil && svc.PreviewHost() != nil {
		svc.PreviewHost().ReturnFromPanel(snapshotID)
		c.NotifyPreview()
	}
}

// PreviewReload 重载指定预览快照的活 WebView 或重新激活它。
func (c *Controller) PreviewReload(ctx context.Context, sessionID, surfaceID, snapshotID string) error {
	svc := c.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return webpage.ErrDriverUnavailable
	}
	snap, ok := svc.PreviewStore().Get(snapshotID)
	if !ok {
		return webprev.ErrSnapshotNotFound
	}
	if live := svc.PreviewHost().LiveHandle(snap.ID); live != nil && !live.IsDestroyed() {
		if err := live.LoadURL(webprev.SnapshotURL(snap.ID)); err != nil {
			return err
		}
	} else if _, err := svc.PreviewHost().ActivateInChat(
		ctx, c.PreviewLease(), cmp.Or(strings.TrimSpace(sessionID), snap.SessionID), strings.TrimSpace(surfaceID), snap.ID,
	); err != nil {
		return err
	}
	c.NotifyPreview()
	return nil
}

// PreviewClose 关闭并释放指定预览快照的活 WebView（只读会话禁止销毁）。
func (c *Controller) PreviewClose(snapshotID string) error {
	svc := c.Service()
	if svc == nil || svc.PreviewStore() == nil || svc.PreviewHost() == nil {
		return webpage.ErrDriverUnavailable
	}
	snap, ok := svc.PreviewStore().Get(snapshotID)
	if !ok {
		return webprev.ErrSnapshotNotFound
	}
	if c.isSessionReadOnly(snap.SessionID) {
		return webprev.ErrSendReadOnly
	}
	svc.PreviewHost().DisposeSnapshots(snap.ID)
	c.NotifyPreview()
	return nil
}

// PreviewUpdateTweaks 更新预览旋钮参数并下发到活 WebView（只读会话严格阻断）。
func (c *Controller) PreviewUpdateTweaks(snapshotID string, values map[string]any) error {
	svc := c.Service()
	if svc == nil || svc.PreviewStore() == nil || svc.PreviewHost() == nil {
		return webpage.ErrDriverUnavailable
	}
	snap, ok := svc.PreviewStore().Get(snapshotID)
	if !ok {
		return webprev.ErrSnapshotNotFound
	}
	if c.isSessionReadOnly(snap.SessionID) {
		return webprev.ErrSendReadOnly
	}
	var merged map[string]any
	for k, v := range values {
		merged = svc.PreviewHost().UpdateTweakValue(snap.ID, k, v)
	}
	if len(values) > 0 {
		svc.PreviewHost().ApplyTweaksToLiveWebView(snap.ID, merged)
	}
	c.NotifyPreview()
	return nil
}

// PreviewResetTweaks 将预览旋钮参数重置为 Schema 默认值（只读会话严格阻断）。
func (c *Controller) PreviewResetTweaks(snapshotID string) error {
	svc := c.Service()
	if svc == nil || svc.PreviewStore() == nil || svc.PreviewHost() == nil {
		return webpage.ErrDriverUnavailable
	}
	snap, ok := svc.PreviewStore().Get(snapshotID)
	if !ok {
		return webprev.ErrSnapshotNotFound
	}
	if c.isSessionReadOnly(snap.SessionID) {
		return webprev.ErrSendReadOnly
	}
	defaults := map[string]any{}
	if snap.Tweak != nil {
		for _, g := range snap.Tweak.Groups {
			for _, ctrl := range g.Controls {
				defaults[ctrl.Key] = ctrl.Value
			}
		}
	}
	svc.PreviewHost().ResetTweaks(snap.ID, defaults)
	c.NotifyPreview()
	return nil
}

// PreviewSendTweaks 将用户调参摘要发送到对应会话并清除 Tweak 脏标记（只读会话严格阻断）。
func (c *Controller) PreviewSendTweaks(ctx context.Context, snapshotID, text string) error {
	svc := c.Service()
	if svc == nil || svc.PreviewStore() == nil || svc.PreviewHost() == nil {
		return webpage.ErrDriverUnavailable
	}
	snap, ok := svc.PreviewStore().Get(snapshotID)
	if !ok {
		return webprev.ErrSnapshotNotFound
	}
	if c.isSessionReadOnly(snap.SessionID) || c.deps.SendSessionMessage == nil {
		return webprev.ErrSendReadOnly
	}
	msg := strings.TrimSpace(text)
	if msg == "" {
		return nil
	}
	if err := c.deps.SendSessionMessage(ctx, snap.SessionID, msg); err != nil {
		return err
	}
	svc.PreviewHost().ClearTweakDirty(snap.ID)
	c.NotifyPreview()
	return nil
}

// PreviewCaptureFullPage 截取预览快照整页 PNG，并按需写入系统剪贴板。
func (c *Controller) PreviewCaptureFullPage(ctx context.Context, snapshotID string, copyClipboard bool) ([]byte, error) {
	svc := c.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return nil, webpage.ErrDriverUnavailable
	}
	pngBytes, err := svc.PreviewHost().CaptureFullPagePNG(ctx, c.PreviewLease(), snapshotID)
	if err != nil {
		return nil, err
	}
	if copyClipboard && c.deps.WriteClipboardPNG != nil {
		if err := c.deps.WriteClipboardPNG(pngBytes); err != nil {
			return pngBytes, err
		}
	}
	return pngBytes, nil
}

func (c *Controller) isSessionReadOnly(sessionID string) bool {
	if c == nil || c.deps.IsSessionReadOnly == nil {
		return false
	}
	return c.deps.IsSessionReadOnly(sessionID)
}
