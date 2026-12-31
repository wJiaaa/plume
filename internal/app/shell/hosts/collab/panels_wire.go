// panels_wire.go 装配侧聊与子智能体右侧面板宿主、可见性跟踪、子窗格引用回填及面板快照投影。
package collabbridge

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chattranscript "plume/internal/app/chat/transcript"
	chatcards "plume/internal/app/chat/transcript/cards"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
)

// HasModalOpen 报告任意主窗口侧聊标签是否打开了关闭确认弹窗。
func (b *Bridge) HasModalOpen() bool {
	if b == nil || b.deps.SideChatHost == nil {
		return false
	}
	fc := b.frameCtrl()
	if fc == nil {
		return false
	}
	for _, id := range fc.MainTabIDsByKind(statewf.PanelSideChat) {
		if panelsidechat.HasOpenCloseConfirm(b.deps.SideChatHost, id) {
			return true
		}
	}
	return false
}

// WirePanelHosts 装配侧聊与子智能体右侧面板宿主回调。
func (b *Bridge) WirePanelHosts() {
	b.wireSideChatPanelHost()
	b.wireSubagentsPanelHost()
}

// SyncVisibleSideChatTab 同步指定侧聊标签页当前是否处于主/副窗可见状态。
func (b *Bridge) SyncVisibleSideChatTab(tabID int, childSessionID string) {
	fc := b.frameCtrl()
	if b == nil || tabID <= 0 || fc == nil {
		return
	}
	vis := slices.Contains(fc.VisibleTabIDsByKind(statewf.PanelSideChat), tabID)
	b.setVisibleSideChatTab(tabID, childSessionID, vis)
}

func (b *Bridge) setVisibleSideChatTab(tabID int, childSessionID string, visible bool) {
	if b == nil || tabID <= 0 {
		return
	}
	cid := strings.TrimSpace(childSessionID)
	if !visible || cid == "" {
		b.visibleSideChatTabs.Delete(tabID)
		return
	}
	b.visibleSideChatTabs.Store(tabID, cid)
}

func (b *Bridge) isSideChatChildVisible(sideID string) bool {
	cid := strings.TrimSpace(sideID)
	if b == nil || cid == "" {
		return false
	}
	found := false
	b.visibleSideChatTabs.Range(func(_, v any) bool {
		if s, ok := v.(string); ok && s == cid {
			found = true
			return false
		}
		return true
	})
	return found
}

func (b *Bridge) wireSideChatPanelHost() {
	sh := b.deps.SideChatHost
	if sh == nil || b.deps.App == nil {
		return
	}
	app := b.deps.App
	sh.WatchLocal = func(c *ui.Context, fn func()) func() {
		if b.sideChat == nil || fn == nil {
			return func() {}
		}
		return b.sideChat.Subscribe(func(_ string) {
			if c != nil {
				c.Post(fn)
			}
		})
	}
	sh.Snapshot = func(tabID int, parentID, childID string) collabdata.SideChatPanelSnapshot {
		cid := strings.TrimSpace(childID)
		if b.sideChat == nil {
			return collabdata.SideChatPanelSnapshot{ParentSessionID: parentID, ChildSessionID: cid}
		}
		return b.sideChat.PanelSnapshot(b.lifeCtx(), parentID, cid, panelsidechat.HasOpenCloseConfirm(sh, tabID))
	}
	sh.BuildChild = b.buildSideChatChild
	sh.BuildPendingComposer = func() { chatcomposer.BuildPendingChildComposer(app) }
	sh.AddChildQuote = b.addSideChatChildQuote
	sh.RefillChildDraft = b.refillSideChatChildDraft
	sh.CreateSideChat = b.createSideChatSessionAsync
	sh.DeleteSideChat = b.deleteSideChatSessionAsync
	sh.SideSessionHasMessages = func(childSessionID string) bool {
		return b.sideChat != nil && b.sideChat.SideSessionHasMessages(b.lifeCtx(), childSessionID)
	}
	sh.ConfirmCloseEnabled = func() bool { return ui.Untrack(app.Prefs.SideChatConfirmCloseTab) }
	sh.SetConfirmCloseEnabled = func(enabled bool) error {
		app.Prefs.SetSideChatConfirmCloseTab(enabled)
		app.SavePreferences()
		return nil
	}
	sh.DispatchAction = b.dispatchSideChatActionAsync
	sh.OpenNewTab = func(parentID string) {
		_, _ = b.OpenSideChatTab(SideChatOpenTabRequest{ParentSessionID: parentID, NewTab: true})
	}
	sh.OnVisibilityChange = func(tabID int, childSessionID string, visible bool) {
		b.setVisibleSideChatTab(tabID, childSessionID, visible)
		if visible && strings.TrimSpace(childSessionID) != "" && b.sideChat != nil {
			b.sideChat.MarkSideRead(childSessionID)
			app.RT.PostUI(func() { app.PanelSignals().BumpTabMeta() })
		}
	}
	sh.NotifyOverlayOpen = func(_ int, _ bool) { app.PanelSignals().BumpFrame() }
}

func (b *Bridge) buildSideChatChild(ref statewf.PanelTabRef, childSessionID string, aboveComposer func()) bool {
	app := b.deps.App
	sh := b.deps.SideChatHost
	if !turnhost.VerifyChildSessionOwnership(app, collabsidechat.ModuleID, ref.Owner.SessionID, ref.Owner.SessionID, childSessionID, false) {
		return false
	}
	if b.sideChatChildPanes == nil {
		b.sideChatChildPanes = map[int]*chattranscript.ChildPane{}
	}
	if b.sideChatPaneIDs == nil {
		b.sideChatPaneIDs = map[int]string{}
	}
	cp := b.sideChatChildPanes[ref.ID]
	if cp == nil {
		cp = chattranscript.NewChildPane(b.deps.TranscriptHost)
		b.sideChatChildPanes[ref.ID] = cp
	}
	winID, mountSeq := panelsidechat.MountGeneration(sh, ref.ID)
	winID = cmp.Or(winID, strings.TrimSpace(ref.Owner.WindowID), state.MainWindowID)
	paneID := formatSideChatPaneID(ref.ID, winID, mountSeq, childSessionID)
	b.sideChatPaneIDs[ref.ID] = paneID
	ui.OnCleanup(func() {
		// 仅释放匹配本窗口挂载代际的窗格，防止 Detach/Dock 切窗时旧窗晚到卸载误杀新窗活跃窗格。
		cp.Release(paneID)
		if b.sideChatPaneIDs[ref.ID] == paneID {
			delete(b.sideChatPaneIDs, ref.ID)
		}
		if cp.Empty() && b.sideChatChildPanes[ref.ID] == cp {
			delete(b.sideChatChildPanes, ref.ID)
		}
	})
	cp.Build(app, chattranscript.ChildPaneOptions{
		PaneID:            paneID,
		SessionID:         childSessionID,
		Popout:            panelsidechat.IsPopoutTab(sh, ref.ID),
		Placeholder:       ui.Untrack(locales.SideChatComposerPlaceholder),
		EmptySlot:         func() { panelsidechat.BuildEmptyState("sidechat-empty-" + paneID) },
		AboveComposerSlot: aboveComposer,
		ClaimApprovals:    true,
	})
	return true
}

func (b *Bridge) createSideChatSessionAsync(parentID, initialPrompt string, done func(string, error)) {
	if b.sideChat == nil {
		if done != nil {
			done("", fmt.Errorf("sidechat module unavailable"))
		}
		return
	}
	app := b.deps.App
	app.RT.Spawn(func() {
		ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
		defer cancel()
		sum, err := b.sideChat.CreateSideChatSession(ctx, parentID, initialPrompt)
		if done != nil {
			app.RT.PostUI(func() { done(sum.ID, err) })
		}
	})
}

func (b *Bridge) dispatchSideChatActionAsync(req collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error)) {
	if b.sideChat == nil {
		if done != nil {
			done(collabdata.SideChatDispatchActionResult{}, fmt.Errorf("sidechat module unavailable"))
		}
		return
	}
	app := b.deps.App
	app.RT.Spawn(func() {
		ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
		defer cancel()
		res, err := b.sideChat.ExecuteDispatchAction(ctx, req)
		if done != nil {
			app.RT.PostUI(func() { done(res, err) })
		}
	})
}

func (b *Bridge) deleteSideChatSessionAsync(childSessionID string, done func(error)) {
	if b.sideChat == nil {
		if done != nil {
			done(nil)
		}
		return
	}
	app := b.deps.App
	app.RT.Spawn(func() {
		ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
		defer cancel()
		err := b.sideChat.DeleteSideChatSession(ctx, childSessionID)
		app.RT.PostUI(func() {
			if err == nil {
				b.discardSideChatChildDrafts(childSessionID)
			}
			if done != nil {
				done(err)
			}
		})
	})
}

func (b *Bridge) discardSideChatChildDrafts(sessionID string) {
	for _, cp := range b.sideChatChildPanes {
		cp.DiscardSessionDraft(sessionID)
	}
}

func formatSideChatPaneID(tabID int, windowID string, mountSeq uint64, childSessionID string) string {
	return fmt.Sprintf("sidechat-%d-%s-%d-%s", tabID, collabdata.SanitizeKey(cmp.Or(strings.TrimSpace(windowID), state.MainWindowID)), mountSeq, childSessionID)
}

func (b *Bridge) activeSideChatPaneID(tabID int, childSessionID string) string {
	if paneID := b.sideChatPaneIDs[tabID]; paneID != "" {
		return paneID
	}
	winID, mountSeq := panelsidechat.MountGeneration(b.deps.SideChatHost, tabID)
	return formatSideChatPaneID(tabID, winID, mountSeq, childSessionID)
}

func (b *Bridge) addSideChatChildQuote(tabID int, childSessionID, quoteText, fromRole string) bool {
	app := b.deps.App
	if fromRole != "user" {
		fromRole = "assistant"
	}
	if cp := b.sideChatChildPanes[tabID]; cp != nil {
		paneID := b.activeSideChatPaneID(tabID, childSessionID)
		if p := cp.Lookup(paneID); p != nil {
			comp := p.EnsureComposer()
			comp.Quotes = append(comp.Quotes, pane.DraftQuote{
				Id:            comp.NextUniqueQuoteID("sq"),
				Text:          quoteText,
				From:          fromRole,
				PendingInsert: true,
			})
			app.SavePaneDraft(p)
			comp.ComposerSignals().BumpDraft()
			cp.FocusComposer(paneID)
			return true
		}
	}
	draft := app.SavedSessionDraft(childSessionID)
	draft.Quotes = append(draft.Quotes, pane.DraftQuote{
		Id:            pane.AllocateQuoteID("sq", draft.Quotes, nil, nil),
		Text:          quoteText,
		From:          fromRole,
		PendingInsert: true,
	})
	app.SaveSessionDraft(childSessionID, draft)
	return true
}

func (b *Bridge) refillSideChatChildDraft(tabID int, childSessionID, draftText string) bool {
	cp := b.sideChatChildPanes[tabID]
	if cp == nil {
		return false
	}
	paneID := b.activeSideChatPaneID(tabID, childSessionID)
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

func (b *Bridge) wireSubagentsPanelHost() {
	uh := b.deps.SubagentsHost
	if uh == nil || b.deps.App == nil {
		return
	}
	app := b.deps.App
	uh.LoadSnapshot = b.loadSubagentPanelSnapshot
	uh.WatchTasks = func(c *ui.Context, fn func()) func() {
		if app.RT == nil || app.RT.Collab == nil || app.RT.Collab.Tasks() == nil || fn == nil {
			return func() {}
		}
		return app.RT.Collab.Tasks().Subscribe(func(_ string) {
			if c != nil {
				c.Post(fn)
			}
		})
	}
	uh.StopTask = func(parentSessionID, taskID string) error {
		if b.subagents == nil {
			return nil
		}
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 5*time.Second)
			defer cancel()
			_, _ = b.subagents.StopTask(ctx, parentSessionID, taskID, "user_cancelled")
		})
		return nil
	}
	uh.ResumeTask = func(parentSessionID, taskID string, onDone func(error)) {
		if b.subagents == nil {
			if onDone != nil {
				onDone(nil)
			}
			return
		}
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
			defer cancel()
			_, err := b.subagents.ResumeTask(ctx, parentSessionID, taskID, "")
			if err != nil {
				app.RT.PostUI(func() {
					app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				})
			}
			if onDone != nil {
				onDone(err)
			}
		})
	}
	uh.BuildChild = func(childSessionID string, cfg panelsubagents.ChildPaneConfig) {
		cid := strings.TrimSpace(childSessionID)
		if cid == "" {
			if !cfg.ComposerDisabled || cfg.EmptySlot == nil {
				return
			}
		} else if !turnhost.VerifyChildSessionOwnership(app, subagent.ModuleID, "", "", cid, true) {
			return
		}
		cp := chattranscript.NewChildPane(b.deps.TranscriptHost)
		paneID := "subagent-" + cid
		if cid == "" {
			paneID = "subagent-empty"
		}
		ui.OnCleanup(func() { cp.ReleaseAll() })
		cp.Build(app, chattranscript.ChildPaneOptions{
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
	uh.ChildLiveMeta = b.subagentChildLiveMeta
	uh.EngineMeta = b.EngineMeta
	uh.RoleAvatars = b.subagentRoleAvatars
	uh.DraftInParent = func(parentSessionID, text, toast string) {
		b.deps.Sessions.ApplyComposerDraft(parentSessionID, text, false, nil)
		if msg := strings.TrimSpace(toast); msg != "" {
			app.PushToast(ui.Toast{Title: msg, Type: "info"})
		}
	}
	uh.OnSelectedTask = b.SetSelectedSubagentTaskID
}

func (b *Bridge) subagentRoleAvatars() map[string]display.Avatar {
	if b == nil || b.subagents == nil || b.subagents.Roles() == nil || b.deps.App == nil {
		return nil
	}
	roles := b.subagents.Roles().AllRoles(b.deps.App.CurrentSessionCWD())
	seeds := make([]display.AvatarSeed, len(roles))
	for i, r := range roles {
		seeds[i] = display.AvatarSeed{Name: r.Name, Avatar: r.Avatar}
	}
	return display.AssignAvatars(seeds, nil)
}

// deriveChildLiveMeta 从审批队列与会话消息切片纯函数推导子智能体会话实时状态，直接构造 collabdata.ChildLiveMeta。
func deriveChildLiveMeta(sessionID string, approvals []*state.PendingApproval, messages []*statetranscript.ChatMessage) collabdata.ChildLiveMeta {
	cid := strings.TrimSpace(sessionID)
	if cid == "" {
		return collabdata.ChildLiveMeta{}
	}
	meta := collabdata.ChildLiveMeta{
		WaitingApproval: state.HasPendingApproval(approvals, cid),
	}
	if len(messages) == 0 {
		return meta
	}
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m == nil {
			continue
		}
		meta.Reconnecting = meta.Reconnecting || m.Retry != nil
		for j := len(m.ToolCalls) - 1; meta.CurrentActivity == "" && j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc != nil && !tc.Done {
				// 因为纯函数投影不得产生副作用，所以先值拷贝再解析参数，避免改写调用方持有的 ToolCallEntry.ParsedArgs 缓存。
				tcCopy := *tc
				meta.CurrentActivity = cmp.Or(strings.TrimSpace(tcCopy.EnsureParsedArgs().Description), strings.TrimSpace(tc.Summary), tc.Name)
			}
		}
	}
	last := messages[len(messages)-1]
	meta.Writing = meta.CurrentActivity != "" || (last != nil && !last.Mine && (strings.TrimSpace(last.Text) != "" || len(last.ToolCalls) > 0))
	return meta
}

func (b *Bridge) subagentChildLiveMeta(childSessionID string) collabdata.ChildLiveMeta {
	sid := strings.TrimSpace(childSessionID)
	if b == nil || b.deps.App == nil || sid == "" {
		return collabdata.ChildLiveMeta{}
	}
	app := b.deps.App
	var msgs []*statetranscript.ChatMessage
	if v := app.Views[sid]; v != nil {
		msgs = v.Messages
	}
	meta := deriveChildLiveMeta(sid, app.AgentRuntime.Approvals(), msgs)
	meta.CurrentActivity = cmp.Or(chattranscript.SessionToolActivity(app, sid), meta.CurrentActivity)
	return meta
}

func (b *Bridge) loadSubagentPanelSnapshot(parentSessionID, boundTaskID string) collabdata.SubagentPanelSnapshot {
	if b == nil || b.deps.App == nil {
		return collabdata.SubagentPanelSnapshot{ParentSessionID: strings.TrimSpace(parentSessionID), SelectedTaskID: strings.TrimSpace(boundTaskID)}
	}
	app := b.deps.App
	pid := cmp.Or(strings.TrimSpace(parentSessionID), strings.TrimSpace(app.PanelSessionID()), strings.TrimSpace(app.ActiveSessionID()))
	if pid == "" || app.RT == nil || app.RT.Collab == nil || app.RT.Collab.Tasks() == nil {
		return collabdata.SubagentPanelSnapshot{ParentSessionID: pid, SelectedTaskID: strings.TrimSpace(boundTaskID)}
	}
	all := app.RT.Collab.Tasks().ListForParent(pid)
	var recs []delivery.TaskRecord
	for _, r := range all {
		if collabdata.IsSubagentTaskRecord(r) {
			recs = append(recs, r)
		}
	}
	tasks := collabdata.TaskSnapshotsFromRecords(recs)
	for i := range tasks {
		if cid := strings.TrimSpace(tasks[i].ChildSessionID); cid != "" {
			tasks[i].ApplyLiveMeta(b.subagentChildLiveMeta(cid))
		}
	}
	var rounds []delivery.TaskRoundWindow
	if v := app.Views[pid]; v != nil && len(v.Messages) > 0 {
		refs := chatcards.CollectTranscriptRoundRefs(v.Messages)
		rounds = make([]delivery.TaskRoundWindow, len(refs))
		for i, r := range refs {
			rounds[i] = delivery.TaskRoundWindow{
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
