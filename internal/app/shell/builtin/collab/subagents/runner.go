// runner.go 实现 L1 domain.Runner 与 *state.App 的宿主桥接（CreateWithOptions / StartTurn / StopSession）、
// 面板定位打开以及「仅写入父会话主输入框草稿、绝不自动发送」的续跑草稿辅助。
package subagents

import (
	"context"
	"errors"
	"strings"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/display"
)

type appRunner struct {
	plugin *Plugin
}

var _ domain.Runner = (*appRunner)(nil)

func (r *appRunner) CreateChildSession(ctx context.Context, req domain.CreateChildReq) (string, error) {
	a := r.plugin.app
	if a == nil {
		return "", errors.New("subagents: app state unavailable")
	}
	projectID, cwd := "", strings.TrimSpace(req.CWD)
	if a.RT != nil && a.RT.Store != nil {
		if parent, err := a.RT.Store.Get(ctx, req.ParentID); err == nil {
			projectID = parent.ProjectID
			if cwd == "" {
				cwd = parent.CWD
			}
		}
	} else if !a.RT.HasDispatch() {
		if parent, ok := a.FindSession(req.ParentID); ok {
			projectID = parent.ProjectID
			if cwd == "" {
				cwd = parent.CWD
			}
		}
	}
	if a.RT == nil || a.RT.Store == nil {
		return "", nil
	}
	summary, err := a.RT.Store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: projectID, CWD: cwd, ParentID: req.ParentID, Owner: domain.PluginID,
		Title: req.Title, TitleEdited: true, Model: req.Model, ThinkingEffort: req.Thinking,
		PinModel: true, Kind: "subagent",
	})
	if err != nil {
		return "", err
	}
	r.plugin.dispatchUI(func() {
		if a.Views == nil {
			a.Views = map[string]*state.SessionView{}
		}
		if a.Views[summary.ID] == nil {
			a.Views[summary.ID] = &state.SessionView{Id: summary.ID}
		}
		a.Sessions = append(a.Sessions, summary)
	})
	return summary.ID, nil
}

func (r *appRunner) StartChildTurn(_ context.Context, req domain.StartChildTurnReq) error {
	a := r.plugin.app
	if a == nil || r.plugin.shellHost.StartTurn == nil {
		return nil
	}
	async := a.RT != nil && a.RT.HasDispatch()
	var syncErr error
	r.plugin.dispatchUI(func() {
		model, ok := r.resolveChildModel(req.Model, req.ParentID)
		if !ok {
			err := errors.New("subagents: no model configured to run subagent")
			if async {
				if reg := r.plugin.Registry(); reg != nil {
					reg.OnChildTurnFinished(req.SessionID, "failed", err.Error())
				}
			} else {
				syncErr = err
			}
			return
		}
		if a.Views == nil {
			a.Views = map[string]*state.SessionView{}
		}
		view := a.Views[req.SessionID]
		if view == nil {
			view = &state.SessionView{Id: req.SessionID}
			a.Views[req.SessionID] = view
		}
		r.plugin.shellHost.StartTurn(view, req.Prompt, nil, req.IsContinue && strings.TrimSpace(req.Prompt) == "", model)
	})
	return syncErr
}

func (r *appRunner) StopChildSession(sessionID string) {
	a := r.plugin.app
	if a == nil || strings.TrimSpace(sessionID) == "" || r.plugin.shellHost.StopSession == nil {
		return
	}
	r.plugin.dispatchUI(func() { r.plugin.shellHost.StopSession(sessionID) })
}

func (r *appRunner) LatestChildOutput(sessionID string) (string, guard.TodoProgress) {
	a := r.plugin.app
	if a == nil || strings.TrimSpace(sessionID) == "" {
		return "", guard.TodoProgress{}
	}
	var msgs []llm.Message
	if a.RT.Store != nil {
		if stored, err := a.RT.Store.Messages(context.Background(), sessionID); err == nil {
			msgs = stored
		}
	}
	var replyText string
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == llm.RoleAssistant {
			if txt := strings.TrimSpace(msgs[i].Text()); txt != "" {
				replyText = txt
				break
			}
		}
	}
	if replyText == "" && a.RT.Store == nil {
		if v := a.Views[sessionID]; v != nil {
			for i := len(v.Messages) - 1; i >= 0; i-- {
				if v.Messages[i] != nil && !v.Messages[i].Mine {
					if txt := strings.TrimSpace(v.Messages[i].Text); txt != "" {
						replyText = txt
						break
					}
				}
			}
		}
	}
	todos := workflow.LatestTodoList(msgs)
	prog := guard.TodoProgress{HasList: len(todos) > 0, Total: len(todos)}
	for _, it := range todos {
		if it.Status == workflow.TodoCompleted {
			prog.Completed++
		}
	}
	return replyText, prog
}

func (r *appRunner) resolveChildModel(pinnedID, parentID string) (state.ComposerModel, bool) {
	a := r.plugin.app
	if a == nil {
		return state.ComposerModel{}, false
	}
	if id := strings.TrimSpace(pinnedID); id != "" {
		if idx := a.ModelIndexByID(id); idx >= 0 {
			return a.Models[idx], true
		}
	}
	if r.plugin.shellHost.ModelForSession != nil && parentID != "" {
		if m, ok := r.plugin.shellHost.ModelForSession(parentID); ok {
			return m, true
		}
	}
	return a.ActiveModel()
}

// OpenPanelForTask 选中目标任务并打开/聚焦右侧「子 Agent」面板标签页。
func (p *Plugin) OpenPanelForTask(sessionID, taskID string) {
	p.openPanelForTask(sessionID, taskID, false)
}

func (p *Plugin) openPanelForTask(sessionID, taskID string, deferNotify bool) {
	if p == nil || !p.enabled.Load() {
		return
	}
	if sessionID != "" && taskID != "" {
		p.selectedTask[sessionID] = taskID
		delete(p.manualClosed, sessionID)
	}
	a := p.app
	if a == nil {
		return
	}
	notify := func() {
		if deferNotify {
			if c := currentUIContext(); c != nil {
				c.Post(func() { p.bumpUI(kit.DomainPanel, kit.DomainPlugins) })
				return
			}
			p.notifyMounts(false)
			return
		}
		p.bumpUI(kit.DomainPanel, kit.DomainPlugins)
	}
	kind := state.PanelTabKind(domain.PanelKind)
	if existing := a.FindPanelTabByKind(kind); existing != nil {
		a.DropActiveStartTab()
		a.Panels.PanelOpen, a.Panels.ActivePanelTabID = true, existing.Id
		if p.shellHost.SyncCurrentSessionPanelPersistence != nil {
			p.shellHost.SyncCurrentSessionPanelPersistence()
		}
		notify()
		return
	}
	if p.shellHost.TogglePanelKindShortcut != nil {
		p.shellHost.TogglePanelKindShortcut(kind)
		notify()
		return
	}
	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{Id: a.Panels.NextPanelTabID, Kind: kind}
	a.Panels.PanelOpen = true
	a.InsertPanelTab(tab)
	notify()
}

// TogglePanel 开关右侧「子 Agent」面板（供 ⌥⌘U 与 Cmd+K 调用）。
func (p *Plugin) TogglePanel() {
	if p == nil || !p.enabled.Load() || p.app == nil {
		return
	}
	kind := state.PanelTabKind(domain.PanelKind)
	if p.shellHost.TogglePanelKindShortcut != nil {
		p.shellHost.TogglePanelKindShortcut(kind)
		p.bumpUI(kit.DomainPanel, kit.DomainPlugins)
		return
	}
	if tab := p.app.FindPanelTabByKind(kind); tab != nil && p.app.Panels.PanelOpen && p.app.Panels.ActivePanelTabID == tab.Id {
		p.app.Panels.PanelOpen = false
		p.bumpUI(kit.DomainPanel, kit.DomainPlugins)
		return
	}
	p.OpenPanelForTask(p.app.ActiveSessionID(), "")
}

// DraftInParentComposer 将续跑或重新派发提示词严格写入父会话主输入框草稿，绝不自动发送。
func (p *Plugin) DraftInParentComposer(parentID, text, toast string) {
	if p == nil || p.app == nil || strings.TrimSpace(text) == "" {
		return
	}
	a := p.app
	targetID := strings.TrimSpace(parentID)
	if targetID == "" {
		targetID = a.ActiveSessionID()
	}
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	d := a.Drafts[targetID]
	d.Text = text
	a.Drafts[targetID] = d
	a.SessionUIEntryFor(targetID).Draft.Text = text

	if mgr := a.EnsurePanes(); mgr != nil {
		if pane := mgr.PaneForSession(targetID); pane != nil {
			pane.Composer.Input, pane.Composer.PendingDraft = text, text
			pane.Composer.PendingDraftSet, pane.Composer.PendingFocus, pane.Composer.PendingFocusEnd = true, true, true
		}
	}
	if a.CurrentID == targetID || targetID == "" {
		a.Composer.Input, a.Composer.PendingDraft = text, text
		a.Composer.PendingDraftSet, a.Composer.PendingFocus, a.Composer.PendingFocusEnd = true, true, true
	}
	if p.shellHost.PushDraftToSessionWindow != nil && targetID != "" {
		p.shellHost.PushDraftToSessionWindow(targetID, text)
	}
	if toast != "" {
		p.notifyToast(toast, false)
	}
	p.bumpUI(kit.DomainComposer, kit.DomainPanel)
}

func (p *Plugin) hookStoreTruncation() {
	if p == nil || p.app == nil || p.app.RT.Store == nil || p.truncHooked {
		return
	}
	p.truncHooked = true
	store := p.app.RT.Store
	store.OnTruncated(func(sessionID string, removedToolCallIDs []string) {
		if !p.enabled.Load() || strings.TrimSpace(sessionID) == "" {
			return
		}
		reg := p.Registry()
		if reg == nil {
			return
		}
		keptCount := 0
		var cutoffMs int64
		if recs, err := store.Records(context.Background(), sessionID); err == nil {
			keptCount = len(recs)
			if keptCount > 0 {
				cutoffMs = recs[keptCount-1].Message.Timestamp
			}
		}
		if stopped := reg.StopTruncatedTasks(sessionID, removedToolCallIDs, keptCount, cutoffMs); len(stopped) > 0 {
			p.requestRepaint()
		}
	})
}

func (p *Plugin) lookupTaskForCard(parentID, callID, taskID string) (domain.TaskRecord, bool) {
	st := p.Registry().Store()
	if taskID != "" {
		if t, ok := st.GetTask(taskID); ok {
			return t, true
		}
	}
	if callID != "" {
		for _, t := range st.ListTasks(parentID) {
			if t.ToolCallID == callID {
				return t, true
			}
		}
	}
	return domain.TaskRecord{}, false
}

func (p *Plugin) lookupTaskForDelivery(req stateplugins.DeliveryRowReq, taskID string) (domain.TaskRecord, bool) {
	st := p.Registry().Store()
	if taskID != "" {
		if t, ok := st.GetTask(taskID); ok {
			return t, true
		}
	}
	if req.SourceSession != "" {
		if t, ok := st.FindBySession(req.SourceSession); ok {
			return t, true
		}
	}
	if req.ToolCallID != "" {
		for _, t := range st.ListTasks(req.SessionID) {
			if t.ToolCallID == req.ToolCallID {
				return t, true
			}
		}
	}
	return domain.TaskRecord{}, false
}

func (p *Plugin) sessionCWD(sessionID string) string {
	if p.app == nil {
		return ""
	}
	return p.app.SessionCWD(sessionID)
}

func (p *Plugin) resolveDeliveryEntries(req stateplugins.DeliveryRowReq) []domain.SubagentDeliveryEntry {
	entries := domain.ParseSubagentDeliveryEntries(req.Details)
	if len(entries) > 0 {
		for i := range entries {
			if t, ok := p.lookupTaskForDelivery(req, entries[i].TaskID); ok {
				e := &entries[i]
				e.TaskID, e.Agent = chooseStr(e.TaskID != "", e.TaskID, t.ID), chooseStr(e.Agent != "", e.Agent, t.Agent)
				e.Description, e.Status = chooseStr(e.Description != "", e.Description, t.Description), chooseStr(e.Status != "", e.Status, string(t.State))
				e.StopReason = chooseStr(e.StopReason != "", e.StopReason, string(t.StopReason))
			}
			entries[i].Agent = chooseStr(entries[i].Agent != "", entries[i].Agent, "general")
		}
		return entries
	}
	if t, ok := p.lookupTaskForDelivery(req, ""); ok {
		return []domain.SubagentDeliveryEntry{{TaskID: t.ID, SessionID: t.SessionID, Agent: t.Agent, Description: t.Description, Status: string(t.State), StopReason: string(t.StopReason)}}
	}
	return []domain.SubagentDeliveryEntry{{SessionID: req.SourceSession, Agent: "general", Description: strings.TrimSpace(req.Summary), Status: req.Status}}
}

func taskAvatarMood(st domain.TaskState, waiting bool) display.AvatarMood {
	if waiting || st == domain.TaskQueued {
		return display.AvatarMoodWaiting
	}
	switch st {
	case domain.TaskRunning:
		return display.AvatarMoodWorking
	case domain.TaskDone:
		return display.AvatarMoodDone
	case domain.TaskFailed:
		return display.AvatarMoodFailed
	case domain.TaskStopped:
		return display.AvatarMoodStopped
	default:
		return display.AvatarMoodIdle
	}
}

func (p *Plugin) taskAvatar(parentID, taskID, agent string, avatars map[string]display.Avatar) display.Avatar {
	base := avatarFor(avatars, agent)
	if taskID == "" || parentID == "" || p.Registry() == nil {
		return base
	}
	return display.DistinctAvatarVariant(base, domain.TaskAgentSlot(p.Registry().Store().ListTasks(parentID), taskID, agent))
}
