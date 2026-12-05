// runner.go 实现 L1 domain.Runner 与 *state.App 的宿主桥接（CreateWithOptions / StartTurn / StopSession）、
// 面板定位打开以及「仅写入父会话主输入框草稿、绝不自动发送」的续跑草稿辅助。
package subagents

import (
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	domain "plume/internal/plugin/builtin/collab/subagents"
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
	projectID := ""
	cwd := strings.TrimSpace(req.CWD)
	if a.Store != nil {
		if parent, err := a.Store.Get(ctx, req.ParentID); err == nil {
			projectID = parent.ProjectID
			if cwd == "" {
				cwd = parent.CWD
			}
		}
	} else if parent, ok := a.FindSession(req.ParentID); ok {
		projectID = parent.ProjectID
		if cwd == "" {
			cwd = parent.CWD
		}
	}
	if a.Store == nil {
		return "", nil
	}
	summary, err := a.Store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID:      projectID,
		CWD:            cwd,
		ParentID:       req.ParentID,
		Owner:          domain.PluginID,
		Title:          req.Title,
		TitleEdited:    true,
		Model:          req.Model,
		ThinkingEffort: req.Thinking,
		PinModel:       true,
		Kind:           "subagent",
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
	if a == nil || a.Bus.StartTurn == nil {
		return nil
	}
	syncMode := a.Update == nil
	var syncErr error
	r.plugin.dispatchUI(func() {
		model, ok := r.resolveChildModel(req.Model, req.ParentID)
		if !ok {
			err := errors.New("subagents: no model configured to run subagent")
			if syncMode {
				syncErr = err
				return
			}
			if reg := r.plugin.Registry(); reg != nil {
				reg.OnChildTurnFinished(req.SessionID, "failed", err.Error())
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
		a.Bus.StartTurn(view, req.Prompt, nil, req.IsContinue && strings.TrimSpace(req.Prompt) == "", model)
	})
	return syncErr
}

func (r *appRunner) StopChildSession(sessionID string) {
	a := r.plugin.app
	if a == nil || strings.TrimSpace(sessionID) == "" || a.Bus.StopSession == nil {
		return
	}
	r.plugin.dispatchUI(func() {
		a.Bus.StopSession(sessionID)
	})
}

func (r *appRunner) LatestChildOutput(sessionID string) (string, guard.TodoProgress) {
	a := r.plugin.app
	if a == nil || strings.TrimSpace(sessionID) == "" {
		return "", guard.TodoProgress{}
	}
	var msgs []llm.Message
	if a.Store != nil {
		if stored, err := a.Store.Messages(context.Background(), sessionID); err == nil {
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
	if replyText == "" && a.Store == nil {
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
	if a.Bus.ModelForSession != nil && parentID != "" {
		if m, ok := a.Bus.ModelForSession(parentID); ok {
			return m, true
		}
	}
	return a.ActiveModel()
}

// OpenPanelForTask 选中目标任务并打开/聚焦右侧「子 Agent」面板标签页。
func (p *Plugin) OpenPanelForTask(c *ui.Context, parentID, taskID string) {
	if p == nil || !p.enabled.Load() {
		return
	}
	if parentID != "" && taskID != "" {
		p.uiMu.Lock()
		p.selectedTask[parentID] = taskID
		delete(p.manualClosed, parentID)
		p.uiMu.Unlock()
	}
	a := p.app
	if a == nil {
		return
	}
	kind := state.PanelTabKind(domain.PanelKind)
	if existing := a.FindPanelTabByKind(kind); existing != nil {
		a.DropActiveStartTab()
		a.PanelOpen = true
		a.ActivePanelTabID = existing.Id
		if a.Bus.SyncCurrentSessionPanelPersistence != nil {
			a.Bus.SyncCurrentSessionPanelPersistence()
		}
		if c != nil {
			c.Invalidate()
		}
		return
	}
	if a.Bus.TogglePanelKindShortcut != nil {
		a.Bus.TogglePanelKindShortcut(c, kind)
		return
	}
	a.NextPanelTabID++
	tab := &state.PanelTab{Id: a.NextPanelTabID, Kind: kind}
	a.PanelOpen = true
	a.InsertPanelTab(tab)
	if c != nil {
		c.Invalidate()
	}
}

// TogglePanel 开关右侧「子 Agent」面板（供 ⌥⌘U 与 Cmd+K 调用）。
func (p *Plugin) TogglePanel(c *ui.Context) {
	if p == nil || !p.enabled.Load() || p.app == nil {
		return
	}
	kind := state.PanelTabKind(domain.PanelKind)
	if p.app.Bus.TogglePanelKindShortcut != nil {
		p.app.Bus.TogglePanelKindShortcut(c, kind)
		return
	}
	if tab := p.app.FindPanelTabByKind(kind); tab != nil && p.app.PanelOpen && p.app.ActivePanelTabID == tab.Id {
		p.app.PanelOpen = false
		if c != nil {
			c.Invalidate()
		}
		return
	}
	p.OpenPanelForTask(c, p.app.ActiveSessionID(), "")
}

// DraftInParentComposer 将续跑或重新派发提示词严格写入父会话主输入框草稿，绝不自动发送。
func (p *Plugin) DraftInParentComposer(c *ui.Context, parentID, text, toast string) {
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
			pane.Composer.Input = text
			pane.Composer.PendingDraft = text
			pane.Composer.PendingDraftSet = true
			pane.Composer.PendingFocus = true
			pane.Composer.PendingFocusEnd = true
		}
	}
	if a.CurrentID == targetID || targetID == "" {
		a.Input = text
		a.PendingDraft = text
		a.PendingDraftSet = true
		a.PendingFocus = true
		a.PendingFocusEnd = true
	}
	if a.Bus.PushDraftToSessionWindow != nil && targetID != "" {
		a.Bus.PushDraftToSessionWindow(targetID, text)
	}
	if toast != "" {
		p.notifyToast(toast, false)
	}
	if c != nil {
		c.Invalidate()
	}
}

func (p *Plugin) hookStoreTruncation() {
	if p == nil || p.app == nil || p.app.Store == nil {
		return
	}
	p.uiMu.Lock()
	if p.truncHooked {
		p.uiMu.Unlock()
		return
	}
	p.truncHooked = true
	p.uiMu.Unlock()

	store := p.app.Store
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
