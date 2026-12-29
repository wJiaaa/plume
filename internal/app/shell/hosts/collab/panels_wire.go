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
	"plume/internal/app/shell/pluginops/collab"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	statewf "plume/internal/app/state/workflow"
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
	for _, id := range fc.MainTabIDsByKind(state.PanelSideChat) {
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
	vis := slices.Contains(fc.VisibleTabIDsByKind(state.PanelSideChat), tabID)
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
	sh.Snapshot = func(tabID int, parentID, childID, tabKey string) collabdata.SideChatPanelSnapshot {
		cid := strings.TrimSpace(childID)
		if cid == "" {
			if suffix, ok := strings.CutPrefix(strings.TrimSpace(tabKey), string(state.PanelSideChat)+":"); ok {
				cid = strings.TrimSpace(suffix)
			}
		}
		if b.sideChat == nil {
			return collabdata.SideChatPanelSnapshot{ParentSessionID: parentID, ChildSessionID: cid, TabKey: tabKey}
		}
		return b.sideChat.PanelSnapshot(b.lifeCtx(), parentID, cid, tabKey, panelsidechat.HasOpenCloseConfirm(sh, tabID))
	}
	sh.BuildChild = func(ref statewf.PanelTabRef, childSessionID string, aboveComposer func()) {
		if !turnhost.VerifyChildSessionOwnership(app, collabSideChatModuleID(), ref.Owner.SessionID, ref.Owner.SessionID, childSessionID, false) {
			return
		}
		if b.sideChatChildPanes == nil {
			b.sideChatChildPanes = map[int]*chattranscript.ChildPane{}
		}
		cp := b.sideChatChildPanes[ref.ID]
		if cp == nil {
			cp = chattranscript.NewChildPane(b.deps.TranscriptHost)
			b.sideChatChildPanes[ref.ID] = cp
		}
		paneID := fmt.Sprintf("sidechat-%d-%s", ref.ID, childSessionID)
		ui.OnCleanup(func() { cp.Release(paneID) })
		cp.Build(app, chattranscript.ChildPaneOptions{
			PaneID:            paneID,
			SessionID:         childSessionID,
			Popout:            panelsidechat.IsPopoutTab(sh, ref.ID),
			Placeholder:       ui.Untrack(locales.SideChatComposerPlaceholder),
			EmptySlot:         func() { panelsidechat.BuildEmptyState("sidechat-empty-" + paneID) },
			AboveComposerSlot: aboveComposer,
			ClaimApprovals:    true,
		})
	}
	sh.BuildPendingComposer = func() { chatcomposer.BuildPendingChildComposer(app) }
	sh.AddChildQuote = b.addSideChatChildQuote
	sh.RefillChildDraft = b.refillSideChatChildDraft
	sh.CreateSideChat = func(parentID, initialPrompt string, done func(string, error)) {
		if b.sideChat == nil {
			if done != nil {
				done("", fmt.Errorf("sidechat module unavailable"))
			}
			return
		}
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
			defer cancel()
			sum, err := b.sideChat.CreateSideChatSession(ctx, parentID, initialPrompt)
			if done != nil {
				app.RT.PostUI(func() { done(sum.ID, err) })
			}
		})
	}
	sh.DeleteSideChat = func(childSessionID string, done func(error)) {
		if b.sideChat == nil {
			if done != nil {
				done(nil)
			}
			return
		}
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
			defer cancel()
			err := b.sideChat.DeleteSideChatSession(ctx, childSessionID)
			if done != nil {
				app.RT.PostUI(func() { done(err) })
			}
		})
	}
	sh.SideSessionHasMessages = func(childSessionID string) bool {
		return b.sideChat != nil && b.sideChat.SideSessionHasMessages(b.lifeCtx(), childSessionID)
	}
	sh.ConfirmCloseEnabled = func() bool { return ui.Untrack(app.Prefs.SideChatConfirmCloseTab) }
	sh.SetConfirmCloseEnabled = func(enabled bool) error {
		app.Prefs.SetSideChatConfirmCloseTab(enabled)
		app.SavePreferences()
		return nil
	}
	sh.DispatchAction = func(req collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error)) {
		if b.sideChat == nil {
			if done != nil {
				done(collabdata.SideChatDispatchActionResult{}, fmt.Errorf("sidechat module unavailable"))
			}
			return
		}
		app.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
			defer cancel()
			res, err := b.sideChat.ExecuteDispatchAction(ctx, req)
			if done != nil {
				app.RT.PostUI(func() { done(res, err) })
			}
		})
	}
	sh.OpenNewTab = func(parentID string) {
		_, _ = b.deps.Collab.OpenSideChatTab(collab.SideChatOpenTabRequest{ParentSessionID: parentID, NewTab: true})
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

func (b *Bridge) addSideChatChildQuote(tabID int, childSessionID, quoteText, fromRole string) bool {
	app := b.deps.App
	if fromRole != "user" {
		fromRole = "assistant"
	}
	if cp := b.sideChatChildPanes[tabID]; cp != nil {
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
			app.SavePaneDraft(p)
			comp.ComposerSignals().BumpDraft()
			cp.FocusComposer(paneID)
			return true
		}
	}
	draft := app.SavedSessionDraft(childSessionID)
	draft.Quotes = append(draft.Quotes, state.DraftQuote{
		Id:            fmt.Sprintf("sq-%d", len(draft.Quotes)+1),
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
	uh.EngineMeta = b.deps.Collab.EngineMeta
	uh.RoleAvatars = b.subagentRoleAvatars
	uh.DraftInParent = func(parentSessionID, text, toast string) {
		b.deps.Sessions.ApplyComposerDraft(parentSessionID, text, false, nil)
		if msg := strings.TrimSpace(toast); msg != "" {
			app.PushToast(ui.Toast{Title: msg, Type: "info"})
		}
	}
	uh.OnSelectedTask = b.deps.Collab.SetSelectedSubagentTaskID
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

func (b *Bridge) subagentChildLiveMeta(childSessionID string) collabdata.ChildLiveMeta {
	sid := strings.TrimSpace(childSessionID)
	if b == nil || b.deps.App == nil || sid == "" {
		return collabdata.ChildLiveMeta{}
	}
	app := b.deps.App
	var msgs []*state.ChatMessage
	if v := app.Views[sid]; v != nil {
		msgs = v.Messages
	}
	m := state.DeriveChildSessionLiveMeta(sid, app.AgentRuntime.Approvals, msgs)
	return collabdata.ChildLiveMeta{
		WaitingApproval: m.WaitingApproval,
		Reconnecting:    m.Reconnecting,
		Writing:         m.Writing,
		CurrentActivity: cmp.Or(chattranscript.SessionToolActivity(app, sid), m.CurrentActivity),
	}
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
	var rounds []collabdata.RoundWindow
	if v := app.Views[pid]; v != nil && len(v.Messages) > 0 {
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
