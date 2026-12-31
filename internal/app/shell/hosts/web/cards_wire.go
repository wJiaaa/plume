// cards_wire.go 提供对话内交互网页预览卡片宿主、快照 DTO 转换、打开右侧预览面板及链接/命令薄入口。
package webbridge

import (
	"cmp"
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/tools/webcards"
	webpage "plume/internal/app/desktop/bridge/web/page"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	panelbrowser "plume/internal/app/panel/browser"
	panelframe "plume/internal/app/panel/frame"
	panelwebpreview "plume/internal/app/panel/webpreview"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	webpagekit "plume/internal/app/state/kit/webpage"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/commands"
)

// ConvertDeskPreviewSnapshot 将底层预览快照转换为对话卡片与侧栏共享的 webpage.Snapshot。
func (b *Bridge) ConvertDeskPreviewSnapshot(snap webprev.PreviewSnapshot, fallbackSID string) webpagekit.Snapshot {
	out := webpagekit.Snapshot{
		ID: snap.ID, SessionID: cmp.Or(snap.SessionID, fallbackSID), Title: snap.Title,
		SourceKind: string(snap.SourceKind), Height: snap.Height, Published: snap.Published,
	}
	if b != nil && b.panelCtrl != nil {
		if svc := b.panelCtrl.Service(); svc != nil {
			out.InPanel = svc.PreviewHost().IsMovedToPanel(snap.ID)
			out.Height = cmp.Or(svc.PreviewHost().PageHeight(snap.ID), snap.Height)
		}
	}
	return out
}

// OpenNativeWebPreviewPanel 打开或聚焦右侧交互网页预览面板并加载指定快照。
func (b *Bridge) OpenNativeWebPreviewPanel(sessionID, snapshotID string) {
	fc := b.frameCtrl()
	if b == nil || fc == nil {
		return
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), b.deps.App.ActiveSessionID())
	ref, ok := fc.Open(panelframe.OpenRequest{
		Kind:      statewf.PanelWebPreview,
		Scope:     statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid},
		OpenPanel: true,
	})
	if ok && strings.TrimSpace(snapshotID) != "" && b.previewHostRef != nil {
		title := ""
		if b.panelCtrl != nil {
			if snap, found := b.panelCtrl.PreviewGet(snapshotID); found {
				title = snap.Title
			}
		}
		if prev := panelwebpreview.OpenSnapshot(b.previewHostRef, ref, snapshotID, title); prev != "" {
			b.returnWebPageToChat(prev)
		}
		if b.panelCtrl != nil {
			b.panelCtrl.NotifyPreview()
		}
	}
}

// OpenChatBrowserPanel 为聊天工具卡片打开右侧浏览器面板。
func (b *Bridge) OpenChatBrowserPanel(sid string) {
	if b != nil && b.panelCtrl != nil {
		b.panelCtrl.OpenBrowserPanel(sid)
	}
}

// BuildWebPreviewCardHost 构造对话内嵌交互网页预览卡片的宿主回调集。
func (b *Bridge) BuildWebPreviewCardHost(req stateplugins.ToolCardReq) webcards.Host {
	ctrl := b.panelCtrl
	if ctrl == nil {
		return webcards.Host{}
	}
	surfaceKey := "webpreview-card:" + cmp.Or(strings.TrimSpace(req.PaneID), "main") + ":" + strings.TrimSpace(req.CallID)
	return webcards.Host{
		GetSnapshot: func(sessionID, snapshotID string) (webcards.Snapshot, bool) {
			snap, ok := ctrl.PreviewGet(snapshotID)
			out := b.ConvertDeskPreviewSnapshot(snap, sessionID)
			// 侧栏标签一打开就算移过去了，不等它在后台把网页开好，否则对话会把网页抢回来。
			out.InPanel = out.InPanel || (b.previewHostRef != nil && b.previewHostRef.TabShowing(snapshotID) > 0)
			return out, ok
		},
		WatchLocal: ctrl.WatchPreview,
		WatchTheme: ctrl.WatchPageTheme,
		BuildViewport: func(snapshotID string) {
			ctrl.BuildPreviewViewport(surfaceKey, snapshotID, 0, req.Popout)
		},
		WebViewAvailable: func() bool { return b.EnsureService() != nil },
		IsLive:           ctrl.PreviewHasLiveHandle,
		IsHovered:        ctrl.PreviewHovered,
		Poster:           ctrl.PreviewPosterBitmap,
		MarkGesture:      ctrl.PreviewMarkUserGesture,
		SetFitHeight:     ctrl.PreviewSetFitHeight,
		SyncMount: func(info webcards.MountInfo) {
			ctrl.SyncSurfaceMount(surfaceKey, 0, 1, info.WindowID, info.Popout, req.NewWebView, false)
		},
		Activate: func(sessionID, snapshotID string, done func(error)) {
			ctrl.RunPageAction(func(ctx context.Context) error {
				return ctrl.PreviewActivateInChat(ctx, sessionID, surfaceKey, snapshotID)
			}, done)
		},
		// 先打开侧栏标签，由它在自己的窗口里打开网页；对话这边等网页真的移过去才收起。
		MoveToPanel: func(sessionID, snapshotID string, done func(error)) {
			b.OpenNativeWebPreviewPanel(sessionID, snapshotID)
			done(nil)
		},
		ReturnToChat: func(_, snapshotID string, done func(error)) {
			if b.previewHostRef != nil {
				if tabID := b.previewHostRef.TabShowing(snapshotID); tabID > 0 {
					if fc := b.frameCtrl(); fc != nil {
						fc.Close(tabID, true)
					}
				}
			}
			ctrl.RunPageAction(func(context.Context) error {
				ctrl.PreviewReturnFromPanel(snapshotID)
				return nil
			}, done)
		},
		Reload: func(sessionID, snapshotID string, done func(error)) {
			ctrl.RunPageAction(func(ctx context.Context) error {
				return ctrl.PreviewReload(ctx, sessionID, surfaceKey, snapshotID)
			}, done)
		},
		CopyPicture: func(_, snapshotID string, done func(error)) {
			ctrl.RunPageAction(func(ctx context.Context) error {
				_, err := ctrl.PreviewCaptureFullPage(ctx, snapshotID, true)
				return err
			}, done)
		},
	}
}

// OpenLink 按浏览器设置将链接分流至内置浏览器面板或交回外部浏览器。
func (b *Bridge) OpenLink(rawURL, sessionID string, forceExternal bool) (bool, error) {
	if b == nil || b.panelCtrl == nil || !b.panelCtrl.BrowserEnabled() {
		return false, nil
	}
	svc := b.EnsureService()
	if svc == nil {
		return false, nil
	}
	_, isLocal, err := webpage.ValidateOpenURLScheme(rawURL)
	if err != nil {
		return true, err
	}
	if !isLocal && !webpage.ShouldRouteExternalLinkInApp(rawURL, svc.BrowserSettings().Get(), forceExternal) {
		return false, nil
	}
	// 因为 OpenLink 可由 pluginops/actions.Host.spawnOpenURL 在后台协程调用，所以必须经无锁 activeSessionID 读取当前会话，
	// 严禁调用会写入主线程 Composer.Panes 的 App.ActiveSessionID()。
	sid := cmp.Or(strings.TrimSpace(sessionID), b.activeSessionID())
	_, err = b.panelCtrl.OpenURL(b.lifeCtx(), sid, "", rawURL, b.resolveSessionCWDSafe(b.lifeCtx(), sid), true)
	if err == nil && b.deps.App.RT != nil {
		b.deps.App.RT.PostUI(func() { b.panelCtrl.OpenBrowserPanel(sid) })
	}
	return true, err
}

// StartPaneBrowserLinks 返回指定会话当前打开的浏览器标签列表，供新标签起始页展示。
func (b *Bridge) StartPaneBrowserLinks(sid string) []statewf.StartPaneLinkItem {
	if b == nil || b.panelCtrl == nil || !b.panelCtrl.BrowserEnabled() {
		return nil
	}
	svc := b.svc.Load()
	if svc == nil || svc.BrowserManager() == nil {
		return nil
	}
	poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(b.deps.App.RT.Data.Store, sid)
	tabs := svc.BrowserManager().ListTabs(poolSID)
	out := make([]statewf.StartPaneLinkItem, 0, len(tabs))
	for _, t := range tabs {
		out = append(out, statewf.StartPaneLinkItem{
			TabID:     t.ID,
			SurfaceID: t.SurfaceID,
			Title:     cmp.Or(strings.TrimSpace(t.Title), strings.TrimSpace(t.URL)),
			URL:       t.URL,
		})
	}
	return out
}

// SlashCommands 返回当前启用的原生浏览器斜杠命令列表。
func (b *Bridge) SlashCommands() []commands.Entry {
	if b == nil || b.tools == nil || !b.tools.BrowserEnabled() {
		return nil
	}
	var out []commands.Entry
	for _, sc := range b.tools.BrowserSlashCommands() {
		out = append(out, commands.Entry{
			Name:         sc.Name,
			Description:  sc.Description,
			ArgumentHint: sc.Usage,
			Source:       panelbrowser.PluginID,
		})
	}
	return out
}

// HasSlashCommand 报告给定名称是否命中当前启用的浏览器斜杠命令。
func (b *Bridge) HasSlashCommand(name string) bool {
	if b == nil || b.tools == nil || !b.tools.BrowserEnabled() {
		return false
	}
	trimmed := strings.TrimPrefix(strings.TrimSpace(name), "/")
	for _, sc := range b.tools.BrowserSlashCommands() {
		if strings.EqualFold(sc.Name, trimmed) {
			return true
		}
	}
	return false
}

// ExecuteSlashCommand 异步派发浏览器斜杠命令并把结果以 Toast 反馈回主线程。
func (b *Bridge) ExecuteSlashCommand(sessionID, name, args string) stateplugins.CommandExecOutcome {
	if !b.HasSlashCommand(name) {
		return stateplugins.CommandExecNotFound
	}
	trimmed := strings.TrimPrefix(strings.TrimSpace(name), "/")
	app := b.deps.App
	sid := cmp.Or(strings.TrimSpace(sessionID), app.ActiveSessionID())
	cwd := app.SessionCWD(sid)
	app.RT.Spawn(func() {
		res, err := b.tools.ExecuteBrowserCommand(b.lifeCtx(), webtools.CommandRequest{
			Name: trimmed, Args: args, SessionID: sid, CWD: cwd,
		})
		if err != nil {
			app.RT.PostUI(func() { app.PushToast(ui.Toast{Title: err.Error(), Type: "error"}) })
		} else if msg := strings.TrimSpace(res.Output); msg != "" {
			app.RT.PostUI(func() { app.PushToast(ui.Toast{Title: msg, Type: "info"}) })
		}
	})
	return stateplugins.CommandExecDispatched
}
