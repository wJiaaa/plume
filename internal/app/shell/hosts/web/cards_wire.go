// cards_wire.go 提供对话内交互网页预览卡片宿主、快照 DTO 转换、打开右侧预览面板及链接/命令薄入口。
package webbridge

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/tools/webcards"
	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	panelbrowser "plume/internal/app/panel/browser"
	panelframe "plume/internal/app/panel/frame"
	panelwebpreview "plume/internal/app/panel/webpreview"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/tweakbar"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/commands"
)

func convertDeskTweakSchema(src *webprev.TweakSchema) *tweakbar.Schema {
	if src == nil {
		return nil
	}
	groups := make([]tweakbar.Group, 0, len(src.Groups))
	for _, g := range src.Groups {
		ctrls := make([]tweakbar.Control, 0, len(g.Controls))
		for _, c := range g.Controls {
			opts := make([]tweakbar.Option, 0, len(c.Options))
			for _, o := range c.Options {
				opts = append(opts, tweakbar.Option{Label: o.Label, Value: o.Value})
			}
			ctrls = append(ctrls, tweakbar.Control{
				Key: c.Key, Label: c.Label, Type: tweakbar.ControlKind(c.Type),
				Value: c.Value, Min: c.Min, Max: c.Max, Step: c.Step, Options: opts,
			})
		}
		groups = append(groups, tweakbar.Group{ID: g.ID, Title: g.Title, Controls: ctrls})
	}
	return &tweakbar.Schema{Groups: groups}
}

// ConvertDeskPreviewSnapshot 将底层预览快照转换为调参栏/卡片共享的 tweakbar.PreviewSnapshot。
func (b *Bridge) ConvertDeskPreviewSnapshot(snap webprev.PreviewSnapshot, fallbackSID string) tweakbar.PreviewSnapshot {
	inPanel, dirty := false, false
	if b != nil && b.panelCtrl != nil {
		if svc := b.panelCtrl.Service(); svc != nil {
			inPanel = svc.PreviewHost().IsMovedToPanel(snap.ID)
			dirty = svc.PreviewHost().TweakDirty(snap.ID)
		}
	}
	var tweakVals map[string]any
	if len(snap.State) > 0 {
		// 非对象或损坏状态 JSON 按空调参映射降级，不影响预览快照渲染。
		_ = json.Unmarshal(snap.State, &tweakVals)
	}
	sid := cmp.Or(snap.SessionID, fallbackSID)
	return tweakbar.PreviewSnapshot{
		ID: snap.ID, SessionID: sid, Title: snap.Title,
		SourceKind: string(snap.SourceKind), Height: snap.Height,
		Checked: snap.Checked, CheckedOK: snap.CheckedOK, Published: snap.Published,
		InPanel: inPanel, ReadOnly: b.IsSessionReadOnly(sid),
		Tweak: convertDeskTweakSchema(snap.Tweak), TweakValues: tweakVals, TweakDirty: dirty,
	}
}

// OpenNativeWebPreviewPanel 打开或聚焦右侧交互网页预览面板并加载指定快照。
func (b *Bridge) OpenNativeWebPreviewPanel(sessionID, snapshotID string) {
	fc := b.frameCtrl()
	if b == nil || fc == nil {
		return
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), b.deps.App.ActiveSessionID())
	ref, ok := fc.Open(panelframe.OpenRequest{
		Kind:      state.PanelWebPreview,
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
		panelwebpreview.OpenSnapshot(b.previewHostRef, ref, snapshotID, title)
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
	surfaceKey := "webpreview-card:" + cmp.Or(strings.TrimSpace(req.PaneID), "main") + ":" + strings.TrimSpace(req.CallID)
	return webcards.Host{
		GetSnapshot: func(sessionID, snapshotID string) (webcards.Snapshot, bool) {
			if ctrl == nil {
				return webcards.Snapshot{}, false
			}
			snap, ok := ctrl.PreviewGet(snapshotID)
			if !ok {
				return webcards.Snapshot{}, false
			}
			return b.ConvertDeskPreviewSnapshot(snap, sessionID), true
		},
		WatchLocal: func(c *ui.Context, fn func()) func() {
			if ctrl == nil {
				return nil
			}
			return ctrl.WatchPreview(c, fn)
		},
		BuildViewport: func(snapshotID string) {
			if ctrl != nil {
				ctrl.BuildPreviewViewport(surfaceKey, snapshotID, 1, req.Popout)
			}
		},
		WebViewAvailable: func() bool {
			return b.EnsureService() != nil
		},
		Focused: b.hasWindowFocused,
		Poster: func(snapshotID string) *ui.Bitmap {
			if ctrl == nil {
				return nil
			}
			return ctrl.PreviewPosterBitmap(snapshotID)
		},
		MarkGesture: func(snapshotID string) {
			if ctrl != nil {
				ctrl.PreviewMarkUserGesture(snapshotID)
			}
		},
		SyncMount: func(info webcards.MountInfo) (bool, error) {
			if ctrl == nil {
				return false, panelctrl.ErrServiceClosed
			}
			ctrl.SyncSurfaceMount(info.SurfaceKey, 0, 1, info.WindowID, info.Popout, req.NewWebView, false)
			return false, nil
		},
		ActivateInChat: func(sessionID, snapshotID string) error {
			if ctrl == nil {
				return panelctrl.ErrServiceClosed
			}
			return ctrl.PreviewActivateInChat(b.lifeCtx(), sessionID, surfaceKey, snapshotID)
		},
		DeactivateInChat: func(_, snapshotID string) error {
			if ctrl != nil {
				ctrl.PreviewDeactivateChat(snapshotID)
			}
			return nil
		},
		MoveToPanel: func(sessionID, snapshotID string) error {
			if ctrl == nil {
				return panelctrl.ErrServiceClosed
			}
			return ctrl.PreviewMoveToPanel(b.lifeCtx(), sessionID, string(state.PanelWebPreview), snapshotID)
		},
		FocusPanel: func(sessionID, snapshotID string) error {
			b.OpenNativeWebPreviewPanel(sessionID, snapshotID)
			return nil
		},
		ReturnToChat: func(_, snapshotID string) error {
			if ctrl != nil {
				ctrl.PreviewReturnFromPanel(snapshotID)
			}
			return nil
		},
		CopyFullPage: func(_, snapshotID string) error {
			if ctrl == nil {
				return panelctrl.ErrServiceClosed
			}
			_, err := ctrl.PreviewCaptureFullPage(b.lifeCtx(), snapshotID, true)
			return err
		},
		ApplyTweaks: func(_, snapshotID string, values map[string]any) error {
			if ctrl == nil {
				return panelctrl.ErrServiceClosed
			}
			return ctrl.PreviewUpdateTweaks(snapshotID, values)
		},
		ResetTweaks: func(_, snapshotID string, _ map[string]any) error {
			if ctrl == nil {
				return panelctrl.ErrServiceClosed
			}
			return ctrl.PreviewResetTweaks(snapshotID)
		},
		SendTweaks: func(_, snapshotID string, values map[string]any) error {
			if ctrl == nil {
				return panelctrl.ErrServiceClosed
			}
			raw, _ := json.Marshal(values)
			return ctrl.PreviewSendTweaks(b.lifeCtx(), snapshotID, string(raw))
		},
		NotifyToast: func(level, title, body string) {
			b.deps.App.PushToast(ui.Toast{Title: title, Description: body, Type: level})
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
	if !isLocal && !deskweb.ShouldRouteExternalLinkInApp(rawURL, svc.BrowserSettings().Get(), forceExternal) {
		return false, nil
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), b.deps.App.ActiveSessionID())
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
