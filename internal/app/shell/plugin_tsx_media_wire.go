// plugin_tsx_media_wire.go 负责外部 TSX 视图的受控媒体缩略图解析与原地批注桥接装配（bindTSXMedia），
// 统一执行 media.rw / screen.capture 插件能力门控与跨会话媒体授权核验，避免主壳跨层直引 tsxhost 子包。
package shell

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	chatcomposer "plume/internal/app/chat/composer"
	chattranscript "plume/internal/app/chat/transcript"
	chatcards "plume/internal/app/chat/transcript/cards"
	deskannotate "plume/internal/app/desktop/annotate"
	deskmedia "plume/internal/app/desktop/media"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/shell/pluginops/collab"
	"plume/internal/app/shell/pluginui"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
)

type pendingTSXAnnotate struct {
	sess           *deskannotate.Session
	savedTriggered atomic.Bool
	deliverOnce    func(pluginui.TSXMediaAnnotateResult)
}

func (a *app) hasTSXMediaRefCapability(pluginID, mediaRef string) bool {
	if a == nil {
		return false
	}
	pluginRT := a.pluginRT.Load()
	if pluginRT == nil {
		return true
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return false
	}
	screencapPrefix := "media://" + sessionops.ScreenCaptureMediaSessionID + "/"
	isScreencap := strings.HasPrefix(strings.TrimSpace(mediaRef), screencapPrefix)
	for _, entry := range pluginRT.CatalogSnapshot() {
		if entry.ID != pid {
			continue
		}
		if entry.Status != "enabled" {
			return false
		}
		if pluginDeclaresCapability(entry.Capabilities, string(pluginapi.CapMediaRW)) {
			return true
		}
		if isScreencap && pluginDeclaresCapability(entry.Capabilities, string(pluginapi.CapScreenCapture)) {
			return true
		}
		return false
	}
	return false
}

func (a *app) bindTSXMedia(extUI *pluginui.ExternalUIAdapter, store *session.Store, addCleanup func(func())) pluginui.TSXMediaHooks {
	if a == nil || extUI == nil {
		return pluginui.TSXMediaHooks{}
	}
	dataDir := a.DataDir
	mediaStore := sessionops.PluginMediaStore{DataDir: dataDir, Store: store}

	// 预先惰性初始化 MediaBitmaps.Version，确保首次异步缩略图解码完成时 MediaBitmaps.Bump() 能直接递进版本号。
	_ = a.Composer.MediaBitmaps.EnsureVersion()

	var pendingAnnotate atomic.Pointer[pendingTSXAnnotate]
	var annotateWatchDisposed atomic.Bool
	firstAnnotateSess := true
	ui.Watch(func() *deskannotate.Session {
		if annotateWatchDisposed.Load() {
			return nil
		}
		return deskannotate.WatchActive(&a.desktop.annotate)
	}, func(active, _ *deskannotate.Session) {
		// 因为 ui.Watch 首次挂载会同步执行 apply，所以跳过首帧并在后续批注会话关闭或切换时回报 canceled。
		if annotateWatchDisposed.Load() || firstAnnotateSess {
			firstAnnotateSess = false
			return
		}
		cur := pendingAnnotate.Load()
		if cur == nil || active == cur.sess {
			return
		}
		if pendingAnnotate.CompareAndSwap(cur, nil) && !cur.savedTriggered.Load() {
			cur.deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
		}
	})

	hooks := pluginui.TSXMediaHooks{
		ResolveImageRef: func(pluginID, ref string, maxSide int) (*ui.Bitmap, bool) {
			trimmed := strings.TrimSpace(ref)
			if !strings.HasPrefix(trimmed, "media://") {
				return appearancehost.ResolvePluginImageRef(&a.App, &a.appearanceHost, trimmed)
			}
			// 访问受管 media:// 位图前必须校验调用插件已获授 media.rw（或 _screencap 下的 screen.capture）。
			if !a.hasTSXMediaRefCapability(pluginID, trimmed) {
				return nil, false
			}
			objectID := a.resolveAuthorizedTSXMediaObject(mediaStore, trimmed)
			if objectID == "" {
				return nil, false
			}
			var bmp *ui.Bitmap
			if maxSide > 0 {
				bmp, _ = deskmedia.MediaThumbBitmapState(&a.App, objectID, maxSide)
			} else {
				bmp, _ = deskmedia.MediaBitmapState(&a.App, objectID)
			}
			return bmp, bmp != nil
		},
		ImageReadyRev: func() uint64 {
			rev := a.appearanceHost.ThumbReadyRev()
			// 合并 MediaBitmaps 版本号信号，使 deskmedia 后台解码完成后无需轮询即可实时驱动 PlumeImageRef / PlumeImageFlight 重绘。
			rev += a.Composer.MediaBitmaps.EnsureVersion().Get()
			return rev
		},
		ImportImage: func(owner, generation, surfaceID string, droppedPaths []string, deliver func(status, imageRef, fileName, errMsg string)) {
			appearancehost.StartAsyncPluginImageImport(&a.App, owner, generation, surfaceID, droppedPaths, extUI.IsAnyPluginSurfaceAlive, deliver)
		},
		AnnotateMedia: func(owner, generation, surfaceID, sessionID, mediaRef string, deliver func(pluginui.TSXMediaAnnotateResult)) {
			a.startTSXAnnotateMedia(extUI, mediaStore, &pendingAnnotate, owner, generation, surfaceID, sessionID, mediaRef, deliver)
		},
	}
	extUI.BindTSXMedia(hooks)
	if addCleanup != nil {
		addCleanup(func() {
			annotateWatchDisposed.Store(true)
			if cur := pendingAnnotate.Swap(nil); cur != nil && !cur.savedTriggered.Load() {
				cur.deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
			}
			extUI.BindTSXMedia(pluginui.TSXMediaHooks{})
		})
	}
	return hooks
}

func (a *app) resolveAuthorizedTSXMediaObject(mediaStore sessionops.PluginMediaStore, mediaRef string) string {
	ctx := a.lifecycleCtx()
	activeSID := strings.TrimSpace(a.ActiveSessionID())
	if activeSID == "" && a.RT != nil {
		activeSID = strings.TrimSpace(a.RT.CurrentSessionID())
	}
	if objID, err := mediaStore.ResolveAuthorizedObject(ctx, activeSID, mediaRef); err == nil && objID != "" {
		return objID
	}
	for _, sid := range a.VisibleStageSessionIDs() {
		clean := strings.TrimSpace(sid)
		if clean == "" || clean == activeSID {
			continue
		}
		if objID, err := mediaStore.ResolveAuthorizedObject(ctx, clean, mediaRef); err == nil && objID != "" {
			return objID
		}
	}
	for _, sid := range a.Composer.Panes.VisibleSessionIDs() {
		clean := strings.TrimSpace(sid)
		if clean == "" || clean == activeSID {
			continue
		}
		if objID, err := mediaStore.ResolveAuthorizedObject(ctx, clean, mediaRef); err == nil && objID != "" {
			return objID
		}
	}
	return ""
}

func (a *app) startTSXAnnotateMedia(
	extUI *pluginui.ExternalUIAdapter,
	mediaStore sessionops.PluginMediaStore,
	pendingAnnotate *atomic.Pointer[pendingTSXAnnotate],
	owner, generation, surfaceID, sessionID, mediaRef string,
	deliver func(pluginui.TSXMediaAnnotateResult),
) {
	if deliver == nil {
		return
	}
	var once sync.Once
	deliverOnce := func(res pluginui.TSXMediaAnnotateResult) {
		once.Do(func() { deliver(res) })
	}
	cleanRef := strings.TrimSpace(mediaRef)
	if !pluginapi.IsSafeMediaRef(cleanRef) {
		deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "invalid mediaRef"})
		return
	}
	// 批注会读取受控媒体并向共享 _imagegen CAS 与 media_assets 写入派生资产，必须核验调用插件权限。
	if !a.hasTSXMediaRefCapability(owner, cleanRef) {
		deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "media.rw capability required"})
		return
	}
	workCtx := a.lifecycleCtx()
	explicitSID := strings.TrimSpace(sessionID)
	surfaceSID := ""
	if a.pluginUIMgr != nil && strings.TrimSpace(surfaceID) != "" {
		surfaceSID = strings.TrimSpace(a.pluginUIMgr.SurfaceSessionID(surfaceID))
	}
	authSID := cmp.Or(explicitSID, surfaceSID)
	absPath, err := mediaStore.ResolveAuthorizedDeviceMediaFile(workCtx, authSID, cleanRef)
	if err != nil && authSID == "" && a.RT != nil {
		if currentSID := strings.TrimSpace(a.RT.CurrentSessionID()); currentSID != "" {
			if fallbackPath, ferr := mediaStore.ResolveAuthorizedDeviceMediaFile(workCtx, currentSID, cleanRef); ferr == nil {
				absPath = fallbackPath
				authSID = currentSID
				err = nil
			}
		}
	}
	if err != nil || absPath == "" {
		deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "media reference unauthorized or unavailable"})
		return
	}

	rt := a.RT
	openOnUI := func() {
		if a.closing.Load() || !extUI.IsAnyPluginSurfaceAlive(owner, generation, surfaceID) {
			deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
			return
		}
		if prevPending := pendingAnnotate.Swap(nil); prevPending != nil && !prevPending.savedTriggered.Load() {
			prevPending.deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
		}
		prevSess := deskannotate.Active(&a.desktop.annotate)
		entry := &pendingTSXAnnotate{deliverOnce: deliverOnce}
		onSaved := func(rawPNG []byte) {
			entry.savedTriggered.Store(true)
			pendingAnnotate.CompareAndSwap(entry, nil)
			if len(rawPNG) == 0 {
				deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "empty annotated image"})
				return
			}
			pngCopy := append([]byte(nil), rawPNG...)
			saveWork := func() {
				if workCtx.Err() != nil {
					deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
					return
				}
				derivedRef, saveErr := mediaStore.Save(workCtx, sessionops.ImageGenMediaSessionID, "image/png", pngCopy)
				if saveErr != nil {
					log.Printf("plume: tsx annotate save to CAS failed: %v", saveErr)
					deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "failed to save annotated image"})
					return
				}
				if authSID != "" && mediaStore.Store != nil {
					if objectID, rerr := mediaStore.ResolveAuthorizedObject(workCtx, authSID, derivedRef); rerr == nil {
						if recErr := mediaStore.Store.RecordMediaRef(workCtx, authSID, objectID, "image/png"); recErr != nil {
							log.Printf("plume: tsx annotate record media_ref for %s failed: %v", authSID, recErr)
						}
					}
				}
				if mediaStore.Store != nil {
					if uerr := mediaStore.UpsertAsset(workCtx, authSID, pluginapi.MediaAssetUpsertRequest{
						MediaRef:  derivedRef,
						Kind:      "annotated",
						Source:    "host.annotate",
						SessionID: authSID,
						Parents:   []pluginapi.MediaAssetParent{{MediaRef: cleanRef, Relation: "annotate"}},
					}); uerr != nil {
						log.Printf("plume: tsx annotate upsert asset %s failed: %v", derivedRef, uerr)
					}
				}
				deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "saved", MediaRef: derivedRef})
			}
			if rt != nil {
				rt.Spawn(saveWork)
				return
			}
			saveWork()
		}

		deskannotate.OpenWithCallback(&a.desktop.annotate, absPath, authSID, onSaved)
		openedSess := deskannotate.Active(&a.desktop.annotate)
		if openedSess == nil || openedSess == prevSess {
			deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "failed to open media for annotation"})
			return
		}
		entry.sess = openedSess
		pendingAnnotate.Store(entry)
	}
	if rt != nil && rt.HasDispatch() {
		rt.PostUI(openOnUI)
		return
	}
	openOnUI()
}

func (a *app) hasPluginOrCollabModalOpen() bool {
	if a == nil {
		return false
	}
	if a.extUI != nil && a.extUI.HasNativeModalOpen() {
		return true
	}
	if a.panelCtrl != nil {
		for _, id := range a.panelCtrl.MainTabIDsByKind(state.PanelSideChat) {
			if panelsidechat.HasOpenCloseConfirm(&a.panels.sidechat, id) {
				return true
			}
		}
	}
	return false
}

func (a *app) wireNativeCollabPanelHosts() {
	a.wireNativeSideChatPanelHost()
	a.wireNativeSubagentsPanelHost()
}

func (a *app) wireNativeSideChatPanelHost() {
	sh := &a.panels.sidechat
	sh.WatchLocal = func(c *ui.Context, fn func()) func() {
		if a.collabSideChat == nil || fn == nil {
			return func() {}
		}
		return a.collabSideChat.Subscribe(func(_ string) {
			if c != nil {
				c.Post(fn)
			}
		})
	}
	sh.Snapshot = func(tabID int, parentID, childID, tabKey string) collabdata.SideChatPanelSnapshot {
		cid := strings.TrimSpace(childID)
		if cid == "" {
			if suffix, ok := strings.CutPrefix(strings.TrimSpace(tabKey), string(state.PanelSideChat)+":"); ok {
				cid = strings.TrimSpace(suffix)
			}
		}
		if a.collabSideChat == nil {
			return collabdata.SideChatPanelSnapshot{ParentSessionID: parentID, ChildSessionID: cid, TabKey: tabKey}
		}
		return a.collabSideChat.PanelSnapshot(a.lifecycleCtx(), parentID, cid, tabKey, panelsidechat.HasOpenCloseConfirm(&a.panels.sidechat, tabID))
	}
	sh.BuildChild = func(ref statewf.PanelTabRef, childSessionID string, aboveComposer func()) {
		if !turnhost.VerifyChildSessionOwnership(&a.App, collabsidechat.ModuleID, ref.Owner.SessionID, ref.Owner.SessionID, childSessionID, false) {
			return
		}
		if a.sideChatChildPanes == nil {
			a.sideChatChildPanes = map[int]*chattranscript.ChildPane{}
		}
		cp := a.sideChatChildPanes[ref.ID]
		if cp == nil {
			cp = chattranscript.NewChildPane(&a.chat.transcript)
			a.sideChatChildPanes[ref.ID] = cp
		}
		paneID := fmt.Sprintf("sidechat-%d-%s", ref.ID, childSessionID)
		ui.OnCleanup(func() { cp.Release(paneID) })
		cp.Build(&a.App, chattranscript.ChildPaneOptions{
			PaneID:            paneID,
			SessionID:         childSessionID,
			Popout:            panelsidechat.IsPopoutTab(&a.panels.sidechat, ref.ID),
			Placeholder:       ui.Untrack(locales.SideChatComposerPlaceholder),
			EmptySlot:         func() { panelsidechat.BuildEmptyState("sidechat-empty-" + paneID) },
			AboveComposerSlot: aboveComposer,
			ClaimApprovals:    true,
		})
	}
	sh.BuildPendingComposer = func() { chatcomposer.BuildPendingChildComposer(&a.App) }
	sh.AddChildQuote = a.addSideChatChildQuote
	sh.RefillChildDraft = a.refillSideChatChildDraft
	sh.CreateSideChat = func(parentID, initialPrompt string, done func(string, error)) {
		if a.collabSideChat == nil {
			if done != nil {
				done("", fmt.Errorf("sidechat module unavailable"))
			}
			return
		}
		a.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
			defer cancel()
			sum, err := a.collabSideChat.CreateSideChatSession(ctx, parentID, initialPrompt)
			if done != nil {
				a.RT.PostUI(func() { done(sum.ID, err) })
			}
		})
	}
	sh.DeleteSideChat = func(childSessionID string, done func(error)) {
		if a.collabSideChat == nil {
			if done != nil {
				done(nil)
			}
			return
		}
		a.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
			defer cancel()
			err := a.collabSideChat.DeleteSideChatSession(ctx, childSessionID)
			if done != nil {
				a.RT.PostUI(func() { done(err) })
			}
		})
	}
	sh.SideSessionHasMessages = func(childSessionID string) bool {
		return a.collabSideChat != nil && a.collabSideChat.SideSessionHasMessages(a.lifecycleCtx(), childSessionID)
	}
	sh.ConfirmCloseEnabled = func() bool { return ui.Untrack(a.Prefs.SideChatConfirmCloseTab) }
	sh.SetConfirmCloseEnabled = func(enabled bool) error {
		a.Prefs.SetSideChatConfirmCloseTab(enabled)
		a.SavePreferences()
		return nil
	}
	sh.DispatchAction = func(req collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error)) {
		if a.collabSideChat == nil {
			if done != nil {
				done(collabdata.SideChatDispatchActionResult{}, fmt.Errorf("sidechat module unavailable"))
			}
			return
		}
		a.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
			defer cancel()
			res, err := a.collabSideChat.ExecuteDispatchAction(ctx, req)
			if done != nil {
				a.RT.PostUI(func() { done(res, err) })
			}
		})
	}
	sh.OpenNewTab = func(parentID string) {
		_, _ = a.collab.OpenSideChatTab(collab.SideChatOpenTabRequest{ParentSessionID: parentID, NewTab: true})
	}
	sh.OnVisibilityChange = func(tabID int, childSessionID string, visible bool) {
		a.setVisibleSideChatTab(tabID, childSessionID, visible)
		if visible && strings.TrimSpace(childSessionID) != "" && a.collabSideChat != nil {
			a.collabSideChat.MarkSideRead(childSessionID)
			a.RT.PostUI(func() { a.PanelSignals().BumpTabMeta() })
		}
	}
	sh.NotifyOverlayOpen = func(_ int, _ bool) { a.PanelSignals().BumpFrame() }
}

func (a *app) addSideChatChildQuote(tabID int, childSessionID, quoteText, fromRole string) bool {
	if fromRole != "user" {
		fromRole = "assistant"
	}
	if cp := a.sideChatChildPanes[tabID]; cp != nil {
		paneID := fmt.Sprintf("sidechat-%d-%s", tabID, childSessionID)
		if p := cp.Lookup(paneID); p != nil {
			comp := p.EnsureComposer()
			comp.NextQuoteID++
			comp.Quotes = append(comp.Quotes, state.DraftQuote{
				Id:            fmt.Sprintf("sq-%d", comp.NextQuoteID),
				Text:          quoteText,
				From:          fromRole,
				PendingInsert: true,
			})
			a.SavePaneDraft(p)
			comp.ComposerSignals().BumpDraft()
			cp.FocusComposer(paneID)
			return true
		}
	}
	draft := a.SavedSessionDraft(childSessionID)
	draft.Quotes = append(draft.Quotes, state.DraftQuote{
		Id:            fmt.Sprintf("sq-%d", len(draft.Quotes)+1),
		Text:          quoteText,
		From:          fromRole,
		PendingInsert: true,
	})
	a.SaveSessionDraft(childSessionID, draft)
	return true
}

func (a *app) refillSideChatChildDraft(tabID int, childSessionID, draftText string) bool {
	cp := a.sideChatChildPanes[tabID]
	if cp == nil {
		return false
	}
	paneID := fmt.Sprintf("sidechat-%d-%s", tabID, childSessionID)
	p := cp.Lookup(paneID)
	if p == nil {
		return false
	}
	comp := p.EnsureComposer()
	comp.Input = draftText
	comp.PendingDraft = draftText
	comp.PendingFocusEnd = true
	comp.ComposerSignals().PushDraftSync(draftText, false, false, true)
	comp.ComposerSignals().BumpDraft()
	cp.FocusComposer(paneID)
	return true
}

func (a *app) wireNativeSubagentsPanelHost() {
	uh := &a.panels.subagents
	uh.LoadSnapshot = a.loadSubagentPanelSnapshot
	uh.WatchTasks = func(c *ui.Context, fn func()) func() {
		if a.RT == nil || a.RT.Collab == nil || a.RT.Collab.Tasks() == nil || fn == nil {
			return func() {}
		}
		return a.RT.Collab.Tasks().Subscribe(func(_ string) {
			if c != nil {
				c.Post(fn)
			}
		})
	}
	uh.StopTask = func(parentSessionID, taskID string) error {
		if a.collabSubagents == nil {
			return nil
		}
		a.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 5*time.Second)
			defer cancel()
			_, _ = a.collabSubagents.StopTask(ctx, parentSessionID, taskID, "user_cancelled")
		})
		return nil
	}
	uh.BuildChild = func(childSessionID string, cfg panelsubagents.ChildPaneConfig) {
		cid := strings.TrimSpace(childSessionID)
		if cid == "" {
			if !cfg.ComposerDisabled || cfg.EmptySlot == nil {
				return
			}
		} else if !turnhost.VerifyChildSessionOwnership(&a.App, subagent.ModuleID, "", "", cid, true) {
			return
		}
		cp := chattranscript.NewChildPane(&a.chat.transcript)
		paneID := "subagent-" + cid
		if cid == "" {
			paneID = "subagent-empty"
		}
		ui.OnCleanup(func() { cp.ReleaseAll() })
		cp.Build(&a.App, chattranscript.ChildPaneOptions{
			PaneID:             paneID,
			SessionID:          cid,
			SteerMode:          true,
			ComposerDisabled:   cfg.ComposerDisabled,
			ReadOnlyModelBadge: cfg.ReadOnlyModelBadge,
			ModelBadgeTip:      cfg.ModelBadgeTip,
			Placeholder:        cfg.Placeholder,
			EmptySlot:          cfg.EmptySlot,
			RenderFirstUserMsg: cfg.RenderFirstUserMsg,
			RenderTurnFooter:   cfg.RenderTurnFooter,
			FilterReplyText:    cfg.FilterReplyText,
			ClaimApprovals:     false,
		})
	}
	uh.ChildLiveMeta = a.subagentChildLiveMeta
	uh.EngineMeta = a.collab.EngineMeta
	uh.RoleAvatars = a.subagentRoleAvatars
	uh.DraftInParent = func(parentSessionID, text, toast string) {
		a.sessions.ApplyComposerDraft(parentSessionID, text, false, nil)
		if msg := strings.TrimSpace(toast); msg != "" {
			a.PushToast(ui.Toast{Title: msg, Type: "info"})
		}
	}
	uh.OnSelectedTask = a.collab.SetSelectedSubagentTaskID
}

func (a *app) subagentRoleAvatars() map[string]display.Avatar {
	if a == nil || a.collabSubagents == nil || a.collabSubagents.Roles() == nil {
		return nil
	}
	roles := a.collabSubagents.Roles().AllRoles(a.CurrentSessionCWD())
	seeds := make([]display.AvatarSeed, len(roles))
	for i, r := range roles {
		seeds[i] = display.AvatarSeed{Name: r.Name, Avatar: r.Avatar}
	}
	return display.AssignAvatars(seeds, nil)
}

func (a *app) subagentChildLiveMeta(childSessionID string) collabdata.ChildLiveMeta {
	sid := strings.TrimSpace(childSessionID)
	if a == nil || sid == "" {
		return collabdata.ChildLiveMeta{}
	}
	var msgs []*state.ChatMessage
	if v := a.Views[sid]; v != nil {
		msgs = v.Messages
	}
	m := state.DeriveChildSessionLiveMeta(sid, a.AgentRuntime.Approvals, msgs)
	return collabdata.ChildLiveMeta{
		WaitingApproval: m.WaitingApproval,
		Reconnecting:    m.Reconnecting,
		Writing:         m.Writing,
		CurrentActivity: cmp.Or(chattranscript.SessionToolActivity(&a.App, sid), m.CurrentActivity),
	}
}

func (a *app) loadSubagentPanelSnapshot(parentSessionID, boundTaskID string) collabdata.SubagentPanelSnapshot {
	if a == nil {
		return collabdata.SubagentPanelSnapshot{ParentSessionID: strings.TrimSpace(parentSessionID), SelectedTaskID: strings.TrimSpace(boundTaskID)}
	}
	pid := cmp.Or(strings.TrimSpace(parentSessionID), strings.TrimSpace(a.PanelSessionID()), strings.TrimSpace(a.ActiveSessionID()))
	if pid == "" || a.RT == nil || a.RT.Collab == nil || a.RT.Collab.Tasks() == nil {
		return collabdata.SubagentPanelSnapshot{ParentSessionID: pid, SelectedTaskID: strings.TrimSpace(boundTaskID)}
	}
	all := a.RT.Collab.Tasks().ListForParent(pid)
	var recs []delivery.TaskRecord
	for _, r := range all {
		if r.Origin == "" || r.Origin == delivery.TaskOriginLocal || r.Origin == delivery.TaskOriginProviderNative {
			recs = append(recs, r)
		}
	}
	tasks := collabdata.TaskSnapshotsFromRecords(recs)
	for i := range tasks {
		if cid := strings.TrimSpace(tasks[i].ChildSessionID); cid != "" {
			lm := a.subagentChildLiveMeta(cid)
			tasks[i].WaitingApproval = lm.WaitingApproval
			tasks[i].Reconnecting = lm.Reconnecting
			tasks[i].Writing = lm.Writing
			tasks[i].CurrentActivity = cmp.Or(lm.CurrentActivity, tasks[i].CurrentActivity)
		}
	}
	var rounds []collabdata.RoundWindow
	if v := a.Views[pid]; v != nil && len(v.Messages) > 0 {
		refs := chatcards.CollectTranscriptRoundRefs(v.Messages)
		rounds = make([]collabdata.RoundWindow, len(refs))
		for i, r := range refs {
			rounds[i] = collabdata.RoundWindow{
				RoundIdx:    r.RoundIdx,
				ToolCallIDs: r.ToolCallIDs,
				StartMs:     r.StartMs,
				EndMs:       r.EndMs,
			}
		}
	}
	return collabdata.SubagentPanelSnapshot{
		ParentSessionID: pid,
		SelectedTaskID:  strings.TrimSpace(boundTaskID),
		Tasks:           tasks,
		Rounds:          rounds,
	}
}
