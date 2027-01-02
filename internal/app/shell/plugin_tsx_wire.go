// plugin_tsx_wire.go 集中装配外部 TSX 宿主所需的跨层窄回调（剪贴板、文件/目录选择器、拖放核验、
// 受限专属会话聊天窗格与审批/工具/模型/附件/Markdown 通用宿主原语），避免污染 plugin_runtime_wire.go。
package shell

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chattranscript "plume/internal/app/chat/transcript"
	chatviewport "plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/shell/pluginui"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	plumeMD "plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

const tsxStoreLookupTimeout = 500 * time.Millisecond

func (a *app) bindTSXInteraction(extUI *pluginui.ExternalUIAdapter, addCleanup func(func())) {
	if a == nil || extUI == nil {
		return
	}
	extUI.BindTSXInteraction(pluginui.TSXInteractionHooks{
		CopyText: func(ctx context.Context, _ string, text string) error {
			return a.writeTSXClipboardText(ctx, text)
		},
		PickPaths: func(owner, generation, surfaceID string, opts pluginui.TSXPathPickOptions, deliver func(pluginui.TSXPathPickResult)) {
			a.pickTSXPaths(extUI, owner, generation, surfaceID, opts, deliver)
		},
		AuthorizeDroppedFiles: func(owner, generation, surfaceID string, paths []string, deliver func(pluginui.TSXPathPickResult)) {
			if deliver == nil || !extUI.IsAnyPluginSurfaceAlive(owner, generation, surfaceID) {
				return
			}
			verified, err := pluginui.ValidateTSXSelectedPaths(paths, false)
			if err != nil {
				deliver(pluginui.TSXPathPickResult{Status: "error", Error: err.Error()})
				return
			}
			deliver(pluginui.TSXPathPickResult{Status: "ok", Paths: verified})
		},
		CloseSidebarDrawer: a.closeCompactSidebarDrawer,
		SetPanelScope:      a.setTSXPanelScope,
	})
	if addCleanup != nil {
		addCleanup(func() { extUI.BindTSXInteraction(pluginui.TSXInteractionHooks{}) })
	}
}

func (a *app) writeTSXClipboardText(ctx context.Context, text string) error {
	if len(text) > pluginui.MaxTSXClipboardCopyBytes {
		return errors.New("clipboard text exceeds size limit")
	}
	if a.screenHost != nil {
		return a.screenHost.WriteClipboardText(ctx, text)
	}
	write := func() {
		if a.Host.WriteClipboardText != nil {
			a.Host.WriteClipboardText(text)
			return
		}
		mygo.Clipboard.WriteText(text)
	}
	if a.RT.CallUI(ctx, write) {
		return nil
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("clipboard unavailable")
}

func (a *app) pickTSXPaths(
	extUI *pluginui.ExternalUIAdapter,
	owner, generation, surfaceID string,
	opts pluginui.TSXPathPickOptions,
	deliver func(pluginui.TSXPathPickResult),
) {
	if deliver == nil {
		return
	}
	// 因为系统对话框与宿主服务句柄挂载在主线程 *app 上，所以先在调用线程捕获指针再把弹窗 I/O 放进后台协程。
	dlg := a.Host.OpenFileDialog
	if opts.Directory {
		dlg = a.Host.OpenDirDialog
	}
	if dlg == nil {
		deliver(pluginui.TSXPathPickResult{Status: "error", Error: "system file dialog unavailable"})
		return
	}
	dlgOpts := mygo.OpenDialogOptions{
		Title:     strings.TrimSpace(opts.Title),
		Directory: opts.Directory,
		Multiple:  !opts.Directory && opts.Multiple,
	}
	if !opts.Directory && len(opts.Extensions) > 0 {
		dlgOpts.Filters = []mygo.FileFilter{{Name: cmp.Or(strings.TrimSpace(opts.FilterName), "Files"), Extensions: opts.Extensions}}
	}
	rt, lifeCtx, screenHost := a.RT, a.lifecycleCtx(), a.screenHost
	a.spawnTSXTask(func() {
		paths, err := dlg(dlgOpts)
		res := buildTSXPathPickResult(paths, err, opts.Directory)
		// 因为 IsAnyPluginSurfaceAlive 需读取主线程独占的 nativeslots 状态，所以先经 CallUI 核验存活再写入导出目录白名单。
		if res.Status == "ok" && opts.Directory && screenHost != nil {
			alive := false
			if !rt.CallUI(lifeCtx, func() {
				alive = extUI.IsAnyPluginSurfaceAlive(owner, generation, surfaceID)
			}) || !alive {
				return
			}
			for _, dir := range res.Paths {
				if allowErr := screenHost.AllowExportDir(owner, dir); allowErr != nil {
					res = pluginui.TSXPathPickResult{Status: "error", Error: allowErr.Error()}
					break
				}
			}
		}
		// 回到 UI 主线程复核表面存活后再投递，同时保证文件拖放控件的 onResult 在主线程执行。
		rt.PostUI(func() {
			if extUI.IsAnyPluginSurfaceAlive(owner, generation, surfaceID) {
				deliver(res)
			}
		})
	})
}

type tsxChatSurfaceState struct {
	child        *chattranscript.ChildPane
	paneSessions map[string]string // 仅 UI 主线程读写：paneID -> sessionID
}

func tsxSurfaceKey(pluginID, surfaceID string) string {
	return strings.TrimSpace(pluginID) + "\x00" + strings.TrimSpace(surfaceID)
}

func (a *app) bindTSXChatPane(extUI *pluginui.ExternalUIAdapter, addCleanup func(func())) pluginui.TSXChatPaneHooks {
	if a == nil || extUI == nil {
		return pluginui.TSXChatPaneHooks{}
	}
	var panes sync.Map    // "pluginID\x00surfaceID" -> *tsxChatSurfaceState
	var inFlight sync.Map // "pluginID\x00sessionID" -> struct{}，纯在途去重（完成后立即释放，避免负缓存卡死或泄漏）

	getOrCreateSurface := func(pluginID, surfaceID string) *tsxChatSurfaceState {
		key := tsxSurfaceKey(pluginID, surfaceID)
		if existing, ok := panes.Load(key); ok {
			return existing.(*tsxChatSurfaceState)
		}
		st := &tsxChatSurfaceState{
			child:        chattranscript.NewChildPane(&a.chat.transcript),
			paneSessions: map[string]string{},
		}
		actual, _ := panes.LoadOrStore(key, st)
		return actual.(*tsxChatSurfaceState)
	}
	releasePaneScoped := func(pluginID, surfaceID, paneID, expectedSID string, matchSession bool) {
		val, ok := panes.Load(tsxSurfaceKey(pluginID, surfaceID))
		if !ok {
			return
		}
		st := val.(*tsxChatSurfaceState)
		if matchSession && st.paneSessions[paneID] != "" && st.paneSessions[paneID] != expectedSID {
			return
		}
		delete(st.paneSessions, paneID)
		st.child.Release(paneID)
	}
	releasePaneIfSession := func(pluginID, surfaceID, paneID, expectedSID string) {
		releasePaneScoped(pluginID, surfaceID, paneID, expectedSID, true)
	}

	hooks := pluginui.TSXChatPaneHooks{
		Build: func(pluginID, surfaceID string, opts pluginui.TSXChatPaneOptions) {
			a.buildTSXChatPane(getOrCreateSurface, releasePaneIfSession, &inFlight, pluginID, surfaceID, opts)
		},
		SendPrompt: func(pluginID, surfaceID, sessionID, text string) bool {
			return a.deliverTSXChatPrompt(&panes, pluginID, surfaceID, sessionID, text, true)
		},
		DraftPrompt: func(pluginID, surfaceID, sessionID, text string) bool {
			return a.deliverTSXChatPrompt(&panes, pluginID, surfaceID, sessionID, text, false)
		},
		ReleasePane: func(pluginID, surfaceID, paneID string) {
			releasePaneScoped(pluginID, surfaceID, paneID, "", false)
		},
		ReleaseSurface: func(pluginID, surfaceID string) {
			if val, ok := panes.LoadAndDelete(tsxSurfaceKey(pluginID, surfaceID)); ok {
				st := val.(*tsxChatSurfaceState)
				clear(st.paneSessions)
				st.child.ReleaseAll()
			}
		},
		BuildRequests: a.buildTSXRequests,
		BuildTurnTools: func(pluginID, _ string, opts pluginui.TSXTurnToolsOptions) {
			a.buildTSXTurnTools(&inFlight, pluginID, opts)
		},
		ModelCatalog: a.tsxModelCatalog,
		BuildAttachmentStrip: func(_, _, key string, paths func() []string, onRemove func(string)) {
			chatcomposer.BuildPathAttachmentStrip(&a.App, &a.chat.composer, key, paths, onRemove)
		},
		BuildSentAttachments: func(pluginID, _, key, sessionID string, paths []string) {
			sid := ""
			if a.tsxOwnsSession(pluginID, sessionID) {
				sid = strings.TrimSpace(sessionID)
			}
			chattranscript.BuildSentAttachments(&a.App, &a.chat.transcript, key, sid, paths)
		},
		BuildBackToBottom: func(key string, scroll *ui.ScrollState, unread func() bool, onReturn func()) {
			chatviewport.BuildBackToBottom(&a.App, key, scroll, unread, onReturn)
		},
		BuildMarkdown:   func(pluginID, _ string, opts pluginui.TSXMarkdownOptions) { a.buildTSXMarkdown(pluginID, opts) },
		BuildListRow:    a.buildTSXListRow,
		FontSize:        a.Prefs.FontSizeValue,
		PermissionMode:  func() string { return string(a.Prefs.ResolvedPermissionMode()) },
		Projects:        a.tsxHostProjects,
		OpenSessionLink: a.openTSXSessionLink,
		OpenMarkdownImage: func(imgURL, alt string) {
			if a.chat.markdown.OpenDocumentMarkdownImageLightbox != nil {
				a.chat.markdown.OpenDocumentMarkdownImageLightbox("", "", imgURL, alt)
			}
		},
	}
	extUI.BindTSXChatPane(hooks)
	if addCleanup != nil {
		addCleanup(func() {
			extUI.BindTSXChatPane(pluginui.TSXChatPaneHooks{})
			inFlight.Range(func(key, _ any) bool {
				inFlight.Delete(key)
				return true
			})
			panes.Range(func(key, val any) bool {
				st := val.(*tsxChatSurfaceState)
				clear(st.paneSessions)
				st.child.ReleaseAll()
				panes.Delete(key)
				return true
			})
		})
	}
	return hooks
}

// tsxOwnsSession 纯只读核验目标会话是否归属 pluginID 且未归档、未待删、未释放（零状态写操作，避免 OwnedWrites）。
func (a *app) tsxOwnsSession(pluginID, sessionID string) bool {
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(sessionID)
	if a == nil || pid == "" || sid == "" || a.SessionList.PendingDeletes[sid] {
		return false
	}
	if v := a.Views[sid]; v != nil && v.Disposed {
		return false
	}
	sum, ok := a.FindSession(sid)
	return ok && !sum.Archived && strings.EqualFold(strings.TrimSpace(sum.Owner), pid)
}

func (a *app) spawnTSXTask(fn func()) {
	if a != nil && a.RT != nil {
		a.RT.Spawn(fn)
		return
	}
	go fn()
}

func (a *app) ensureTSXSessionView(sid string) {
	if a.sessions != nil && a.hasPersistentSessionStore() {
		a.sessions.ShowSession(sid)
		return
	}
	_, _ = a.EnsureSessionView(sid)
}

func (a *app) buildTSXListRow(spec pluginsurface.ListRowSpec) {
	if a != nil {
		sidebarrail.ListRow(&a.App, &a.sidebar.sessions)(spec)
	}
}

func (a *app) applyHydratedTSXSession(sum session.Summary) {
	if a.closing.Load() || a.SessionList.PendingDeletes[sum.ID] {
		return
	}
	if _, exists := a.FindSession(sum.ID); !exists {
		a.InsertSessionSummary(sum, len(a.Sessions))
	}
	if a.Views[sum.ID] != nil {
		return
	}
	a.ensureTSXSessionView(sum.ID)
}

// scheduleTSXSessionHydrate 在构建体之外通过 ui.Current().Post 异步加载归属会话视图或从 SQLite 补载摘要，
// 彻底避免构建期写 a.Sessions / a.Views 触发 OwnedWrites。
func (a *app) scheduleTSXSessionHydrate(inFlight *sync.Map, pluginID, sessionID string) {
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(sessionID)
	uiCtx := theme.TryCurrentUI()
	if a == nil || uiCtx == nil || pid == "" || sid == "" || a.SessionList.PendingDeletes[sid] {
		return
	}
	if a.tsxOwnsSession(pid, sid) {
		if a.Views[sid] != nil {
			return
		}
		uiCtx.Post(func() {
			if a.closing.Load() || !a.tsxOwnsSession(pid, sid) || a.Views[sid] != nil {
				return
			}
			a.ensureTSXSessionView(sid)
		})
		return
	}
	a.lookupTSXSessionFromStore(inFlight, uiCtx, pid, sid)
}

func (a *app) lookupTSXSessionFromStore(inFlight *sync.Map, uiCtx *ui.Context, pid, sid string) {
	if !a.hasPersistentSessionStore() || inFlight == nil {
		return
	}
	key := pid + "\x00" + sid
	if _, loaded := inFlight.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	store := a.RT.Data.Store
	uiCtx.Post(func() {
		if a.closing.Load() || a.tsxOwnsSession(pid, sid) {
			inFlight.Delete(key)
			return
		}
		a.spawnTSXTask(func() {
			defer inFlight.Delete(key)
			ctx, cancel := context.WithTimeout(a.lifecycleCtx(), tsxStoreLookupTimeout)
			sum, err := store.Get(ctx, sid)
			cancel()
			if err != nil || sum.Archived || !strings.EqualFold(strings.TrimSpace(sum.Owner), pid) {
				return
			}
			if a.RT != nil && a.RT.HasDispatch() {
				a.RT.PostUI(func() { a.applyHydratedTSXSession(sum) })
				return
			}
			uiCtx.Post(func() { a.applyHydratedTSXSession(sum) })
		})
	})
}

func (a *app) pinTSXSessionModel(sessionID string, model func() string) {
	c := theme.TryCurrentUI()
	ui.Watch(func() string { return strings.TrimSpace(model()) }, func(want, _ string) {
		if want == "" || a.sessions == nil {
			return
		}
		apply := func() {
			if a.closing.Load() {
				return
			}
			if sum, ok := a.FindSession(sessionID); ok && strings.TrimSpace(sum.Model) != want && a.ModelIndexByID(want) >= 0 {
				a.sessions.SaveSelection(sessionID, session.ModelChange{Model: want})
			}
		}
		if c != nil {
			c.Post(apply)
			return
		}
		apply()
	})
}

func (a *app) buildTSXChatPane(
	getOrCreateSurface func(pluginID, surfaceID string) *tsxChatSurfaceState,
	releasePaneIfSession func(pluginID, surfaceID, paneID, expectedSID string),
	inFlight *sync.Map,
	pluginID, surfaceID string,
	opts pluginui.TSXChatPaneOptions,
) {
	sid := strings.TrimSpace(opts.SessionID)
	ui.DynamicOn(func() bool {
		_ = a.SidebarSignals().WatchSessions()
		return a.tsxOwnsSession(pluginID, sid)
	}, func(owned bool) {
		if !owned {
			a.scheduleTSXSessionHydrate(inFlight, pluginID, sid)
			if uiCtx := theme.TryCurrentUI(); uiCtx != nil {
				uiCtx.Post(func() {
					if !a.tsxOwnsSession(pluginID, sid) {
						releasePaneIfSession(pluginID, surfaceID, opts.PaneID, sid)
					}
				})
			}
			return
		}
		a.scheduleTSXSessionHydrate(inFlight, pluginID, sid)
		st := getOrCreateSurface(pluginID, surfaceID)
		st.paneSessions[opts.PaneID] = sid
		if !opts.ReadOnly && opts.Model != nil {
			a.pinTSXSessionModel(sid, opts.Model)
		}
		st.child.Build(&a.App, chattranscript.ChildPaneOptions{
			PaneID:             opts.PaneID,
			SessionID:          sid,
			Popout:             opts.Popout,
			Placeholder:        opts.Placeholder,
			ReadOnly:           opts.ReadOnly,
			HidePermission:     opts.HidePermission,
			ReadOnlyModelBadge: opts.ReadOnlyModelBadge || opts.Model != nil,
			ModelBadgeTip:      opts.ModelTip,
			ClaimApprovals:     opts.ClaimApprovals,
			WaitingText:        opts.WaitingText,
			EmptySlot:          opts.EmptySlot,
			AboveComposerSlot:  opts.AboveComposerSlot,
			Visible:            opts.Visible,
		})
	})
}

// lookupBoundTSXPane 优先查找同表面绑定的聊天窗格，未命中时回退至同插件其余配套槽位（如 page_header → page）。
func lookupBoundTSXPane(panes *sync.Map, pluginID, surfaceID, sid string) (*chattranscript.ChildPane, string) {
	exactKey := tsxSurfaceKey(pluginID, surfaceID)
	prefix := strings.TrimSpace(pluginID) + "\x00"
	var child *chattranscript.ChildPane
	var paneID string
	panes.Range(func(k, val any) bool {
		key, ok := k.(string)
		if !ok || prefix == "\x00" || !strings.HasPrefix(key, prefix) {
			return true
		}
		st := val.(*tsxChatSurfaceState)
		for pid, boundSID := range st.paneSessions {
			if boundSID == sid {
				child, paneID = st.child, pid
				return key != exactKey
			}
		}
		return true
	})
	return child, paneID
}

func (a *app) applyTSXChatDraft(targetPane *chattranscript.ChildPane, targetPaneID, sid, text string) {
	if targetPane != nil {
		if p := targetPane.Lookup(targetPaneID); p != nil && p.Composer != nil {
			next := mergeTSXDraftText(p.Composer.Input, text)
			p.Composer.Input, p.Composer.PendingDraft, p.Composer.PendingDraftSet = next, next, true
			cs := p.Composer.ComposerSignals()
			cs.PushDraftSync(next, false, false, false)
			cs.BumpDraft()
			return
		}
	}
	draft := a.SavedSessionDraft(sid)
	draft.Text = mergeTSXDraftText(draft.Text, text)
	a.SaveSessionDraft(sid, draft)
}

func (a *app) deliverTSXChatPrompt(panes *sync.Map, pluginID, surfaceID, sessionID, text string, autoSend bool) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	runOnUI := func() bool {
		if a.closing.Load() || !a.tsxOwnsSession(pluginID, sid) {
			return false
		}
		sent := false
		// 仅 autoSend 且会话非后台 Loading 期间直发，其余统一落入草稿框避免历史乱序或未确认误发。
		if autoSend {
			view := a.Views[sid]
			if view == nil && !a.hasPersistentSessionStore() {
				view, _ = a.EnsureSessionView(sid)
			}
			if view != nil && !view.Loading && !view.Disposed && a.turns != nil {
				sent = a.turns.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false)
			}
		}
		targetPane, targetPaneID := lookupBoundTSXPane(panes, pluginID, surfaceID, sid)
		if !sent {
			a.applyTSXChatDraft(targetPane, targetPaneID, sid, text)
		}
		if targetPane != nil && targetPaneID != "" {
			targetPane.FocusComposer(targetPaneID)
		}
		return true
	}
	if theme.TryCurrentUI() == nil && a.RT != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		ok := false
		if !a.RT.CallUI(ctx, func() {
			ok = runOnUI()
		}) {
			return false
		}
		return ok
	}
	return runOnUI()
}

func mergeTSXDraftText(existing, incoming string) string {
	trimmed := strings.TrimSpace(existing)
	if trimmed == "" {
		return incoming
	}
	if trimmed == strings.TrimSpace(incoming) {
		return existing
	}
	return strings.TrimRight(existing, "\n") + "\n\n" + incoming
}

func (a *app) buildTSXRequests(pluginID, surfaceID string, opts pluginui.TSXRequestsOptions) {
	pid := strings.TrimSpace(pluginID)
	if pid == "" || opts.SessionIDs == nil {
		return
	}
	chattranscript.BuildSessionRequests(&a.App, &a.chat.transcript, chattranscript.SessionRequestsSpec{
		Key: pid + "-tsx-req|" + strings.TrimSpace(surfaceID) + "|" + opts.Key,
		SessionIDs: func() []string {
			_ = a.SidebarSignals().WatchSessions()
			if opts.Visible != nil && !opts.Visible() {
				return nil
			}
			var out []string
			for _, id := range opts.SessionIDs() {
				if clean := strings.TrimSpace(id); a.tsxOwnsSession(pid, clean) {
					out = append(out, clean)
				}
			}
			return out
		},
		Source: opts.Source,
		Prefer: opts.Prefer,
		Focus:  opts.Focus,
		Others: opts.Others,
	})
}

func (a *app) buildTSXTurnTools(inFlight *sync.Map, pluginID string, opts pluginui.TSXTurnToolsOptions) {
	sid := strings.TrimSpace(opts.SessionID)
	ui.DynamicOn(func() bool {
		_ = a.SidebarSignals().WatchSessions()
		return a.tsxOwnsSession(pluginID, sid)
	}, func(owned bool) {
		if !owned {
			a.scheduleTSXSessionHydrate(inFlight, pluginID, sid)
			return
		}
		a.scheduleTSXSessionHydrate(inFlight, pluginID, sid)
		chattranscript.BuildSessionTurnTools(&a.App, &a.chat.transcript, opts.Key, sid, opts.FromMs, opts.ToMs)
	})
}

func (a *app) tsxHostProjects() []pluginui.TSXHostProjectInfo {
	if a == nil {
		return nil
	}
	_ = a.SidebarSignals().WatchProjects()
	projects := a.Projects()
	out := make([]pluginui.TSXHostProjectInfo, 0, len(projects))
	for _, p := range projects {
		out = append(out, pluginui.TSXHostProjectInfo{ID: p.ID, Name: p.Name, Path: p.Path})
	}
	return out
}

func isTSXExternalOrForbiddenLinkScheme(dest string) bool {
	low := strings.ToLower(strings.TrimSpace(dest))
	return strings.HasPrefix(low, "http://") ||
		strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "mailto:") ||
		strings.HasPrefix(low, "file://") ||
		strings.HasPrefix(low, "javascript:")
}

func (a *app) buildTSXMarkdown(pluginID string, opts pluginui.TSXMarkdownOptions) {
	sid, cwd := "", ""
	if target := strings.TrimSpace(opts.SessionID); target != "" && a.tsxOwnsSession(pluginID, target) {
		sid = target
		cwd = ui.Untrack(func() string { return a.SessionCWD(sid) })
	}
	if opts.Streaming != nil {
		chattranscript.BuildSessionMarkdown(&a.App, &a.chat.transcript, opts.Key, sid, cwd, "", opts.Source, func() bool {
			return !opts.Streaming()
		}, nil, opts.Bubble)
		return
	}
	mdOpts := chattranscript.SessionMarkdownOptions(&a.App, &a.chat.transcript, sid, cwd, opts.Bubble, opts.Source)
	prevOnLink := mdOpts.OnLink
	mdOpts.OnLink = func(dest string) {
		trimmed := strings.TrimSpace(dest)
		if isTSXExternalOrForbiddenLinkScheme(trimmed) {
			if opts.OnLink != nil {
				opts.OnLink(dest)
			}
			return
		}
		if strings.HasPrefix(trimmed, "session://") || strings.HasPrefix(trimmed, "media://") {
			if prevOnLink != nil {
				prevOnLink(dest)
			}
			return
		}
		if sid != "" && mdOpts.FileLink != nil {
			if fl, ok := mdOpts.FileLink(dest, ""); ok && !fl.Inert && prevOnLink != nil {
				prevOnLink(dest)
				return
			}
		}
		if opts.OnLink != nil {
			opts.OnLink(dest)
		}
	}
	ui.Untrack(func() ui.Element {
		return plumeMD.View(opts.Source, mdOpts).Key(opts.Key)
	})
}

func (a *app) openTSXSessionLink(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" || a.SessionList.PendingDeletes[sid] {
		return
	}
	sum, ok := a.FindSession(sid)
	if !ok || sum.Archived || strings.TrimSpace(sum.ParentID()) != "" {
		return
	}
	switch sum.SessionKind() {
	case session.SessionKindTop:
		if a.sessions != nil {
			a.sessions.OpenSession(sid)
		}
	case session.SessionKindStandalone:
		a.openHiddenStandaloneSession(sid)
	}
}

func (a *app) hasPersistentSessionStore() bool {
	return a != nil && a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil
}
