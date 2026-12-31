// preview_actions.go 提供回答中网页的宿主动作：打开、移到侧栏、放回对话、重新加载、复制图片与取最近一次画面。
// 会等网页截图或加载的动作须在后台协程调用，在 UI 主线程里等会卡住整个窗口。
package panelctrl

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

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

// RunPageAction 在后台执行会等网页截图或加载的动作，结果确定后回到界面线程调用一次 done。
// 截图要等界面线程出画面，在界面线程里直接等会卡住整个窗口。
func (c *Controller) RunPageAction(work func(ctx context.Context) error, done func(error)) {
	ctx := context.Background()
	if c.deps.LifeCtx != nil {
		if lc := c.deps.LifeCtx(); lc != nil {
			ctx = lc
		}
	}
	run := func() {
		err := work(ctx)
		c.NotifyPreview()
		if done != nil {
			c.runUI(func() { done(err) })
		}
	}
	if c.deps.Spawn == nil {
		run()
		return
	}
	c.deps.Spawn(run)
}

// PreviewActivateInChat 在对话里打开网页。
func (c *Controller) PreviewActivateInChat(ctx context.Context, sessionID, surfaceID, snapshotID string) error {
	svc := c.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return webpage.ErrDriverUnavailable
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), c.activeSessionID())
	return waitWhileBusy(ctx, func() error {
		_, err := svc.PreviewHost().ActivateInChat(ctx, c.PreviewLease(), sid, strings.TrimSpace(surfaceID), snapshotID)
		return err
	})
}

const (
	pageBusyStep = 40 * time.Millisecond
	pageBusyWait = 10 * time.Second
)

// waitWhileBusy 在网页正由上一次打开创建时等它建完再试，不当成打不开。
// 工具跑完、分组收起时对话里的卡片会重新挂载一次，第二次打开就会撞上还没建完的第一次。
func waitWhileBusy(ctx context.Context, open func() error) error {
	tick := time.NewTicker(pageBusyStep)
	defer tick.Stop()
	limit := time.NewTimer(pageBusyWait)
	defer limit.Stop()
	for {
		err := open()
		if !errors.Is(err, webprev.ErrPreviewBusy) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-limit.C:
			return err
		case <-tick.C:
		}
	}
}

// PreviewMoveToPanel 把网页移到侧栏里打开；对话里的那一份先留下静态画面再关掉。
func (c *Controller) PreviewMoveToPanel(ctx context.Context, sessionID, surfaceID, snapshotID string) error {
	svc := c.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return webpage.ErrDriverUnavailable
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), c.activeSessionID())
	surf := cmp.Or(strings.TrimSpace(surfaceID), string(statewf.PanelWebPreview))
	_, err := svc.PreviewHost().MoveToPanel(ctx, c.PreviewLease(), sid, surf, snapshotID)
	return err
}

// PreviewReturnFromPanel 关掉侧栏里的网页并留下静态画面，由对话重新打开。
func (c *Controller) PreviewReturnFromPanel(snapshotID string) {
	if svc := c.Service(); svc != nil && svc.PreviewHost() != nil {
		svc.PreviewHost().ReturnFromPanel(snapshotID)
	}
}

// PreviewReload 重新加载网页；网页已经关掉时在它原来的位置重新打开。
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
		return live.LoadURL(webprev.SnapshotURL(snap.ID))
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), snap.SessionID)
	if svc.PreviewHost().IsMovedToPanel(snap.ID) {
		return c.PreviewMoveToPanel(ctx, sid, surfaceID, snap.ID)
	}
	return c.PreviewActivateInChat(ctx, sid, surfaceID, snap.ID)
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
