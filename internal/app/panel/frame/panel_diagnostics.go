// panel_diagnostics.go 桥接右侧「后台任务（⌘J）」与「调用轨迹（⌘L）」单实例面板及其按需端口发现、轨迹读取与导出浮层。
package frame

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	diagpanel "plume/internal/app/panel/frame/diagnostics"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/runtime/bgjobs"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/tokens/theme"
)

func (a *view) openSingletonDiagTab(kind state.PanelTabKind) {
	a.ClosePanelAddMenu()
	a.DropActiveStartTab()
	a.Panels.PanelOpen = true
	if existing := a.FindPanelTabByKind(kind); existing != nil {
		a.Panels.ActivePanelTabID = existing.Id
	} else {
		a.Panels.NextPanelTabID++
		a.InsertPanelTab(&state.PanelTab{Id: a.Panels.NextPanelTabID, Kind: kind})
	}
	a.syncPanelPersistence()
	a.Signals.Notify(kit.DomainPanel, kit.DomainLayout, kit.DomainOverlays)
}

func (a *view) openTasksPanel(locateJobID string) {
	if id := strings.TrimSpace(locateJobID); id != "" {
		a.AgentRuntime.JobsPanel.RequestLocate(id)
	}
	a.openSingletonDiagTab(state.PanelTasks)
}

func (a *view) openTracePanel(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = a.CurrentID
	}
	if sid != "" {
		a.AgentRuntime.TracePanel.SwitchSession(sid)
		a.refreshTraceEntriesAsync(sid)
	}
	a.openSingletonDiagTab(state.PanelTrace)
}

func (a *view) copyDiagText(text string) {
	if c := currentUIContext(); c != nil {
		c.WriteClipboard(text)
	} else if a.Host.WriteClipboardText != nil {
		a.Host.WriteClipboardText(text)
	}
}

func (a *view) dispatchDiagUI(fn func()) {
	if a != nil && a.RT != nil && a.RT.HasDispatch() {
		a.RT.Dispatch(fn)
		return
	}
	fn()
}

func (a *view) tasksHost(shown bool) diagpanel.TasksHost {
	sid, scratchRoot := a.CurrentID, ""
	if a.RT != nil && a.RT.ScratchMgr != nil {
		scratchRoot = a.RT.ScratchMgr.Root()
	}
	listJobs := func() []bgjobs.JobSnapshot {
		if a.RT != nil && a.RT.BgJobs != nil && sid != "" {
			return a.RT.BgJobs.List(sid)
		}
		return nil
	}
	openFile := mygo.Shell.OpenPath
	if a.Host.OpenPathFn != nil {
		openFile = a.Host.OpenPathFn
	}
	return diagpanel.TasksHost{
		SessionID: sid, Shown: shown, Reduced: a.ReduceMotion(), ScratchRoot: scratchRoot,
		Jobs: listJobs(), Subagents: a.collectSubagentItems(sid),
		JobsFunc: listJobs, SubagentsFunc: func() []diagpanel.SubagentItem { return a.collectSubagentItems(sid) },
		Revision: a.Signals.Signal(kit.DomainPanel), OnDiscoverEndpoints: a.discoverJobEndpointsAsync,
		OnStopJob: func(_, jobID string, force bool) error {
			if a.RT == nil || a.RT.BgJobs == nil {
				return nil
			}
			err := a.RT.BgJobs.Kill(jobID, force)
			a.dispatchDiagUI(func() { a.Signals.Notify(kit.DomainPanel) })
			return err
		},
		OnOpenSubagent: a.openSubagentFromTasks, OnStopSubagent: a.stopSubagentFromTasks,
		OnOpenExternal: func(rawURL string) {
			if err := mygo.Shell.OpenExternal(rawURL); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
		OnOpenFile: openFile, OnCopyText: a.copyDiagText,
	}
}

func (a *view) collectSubagentItems(parentID string) []diagpanel.SubagentItem {
	sid := strings.TrimSpace(parentID)
	if sid == "" {
		return nil
	}
	var tasks []diagpanel.ChildTaskSnapshot
	if a.RT != nil && a.RT.ChildTasks != nil {
		for _, tk := range a.RT.ChildTasks.ListForParent(sid) {
			tasks = append(tasks, diagpanel.ChildTaskSnapshot{
				ID: tk.ID, ChildID: tk.ChildID, Title: tk.Title,
				Instruction: tk.Instruction, Status: string(tk.Status), UpdatedAt: tk.UpdatedAt,
			})
		}
	}
	var hist []diagpanel.SubagentSessionSnapshot
	for _, s := range a.Sessions {
		if s.ID == "" || (s.ParentSessionID != sid && s.ParentID() != sid) || (s.Kind != "subagent" && s.Owner != "plume.subagents") {
			continue
		}
		v := a.Views[s.ID]
		hist = append(hist, diagpanel.SubagentSessionSnapshot{
			ID: s.ID, Title: s.Title, Running: v != nil && v.Cancel != nil, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
		})
	}
	return diagpanel.BuildSubagentItems(tasks, hist)
}

func (a *view) openSubagentFromTasks(sessionID, taskID string) {
	if a.RT != nil && a.RT.Plugins != nil {
		if plug, ok := a.RT.Plugins.Plugin("plume.subagents"); ok {
			if opener, ok := plug.(interface{ OpenPanelForTask(string, string) }); ok {
				opener.OpenPanelForTask(sessionID, taskID)
				return
			}
			if opener, ok := plug.(interface {
				OpenPanelForTask(*ui.Context, string, string)
			}); ok {
				opener.OpenPanelForTask(currentUIContext(), sessionID, taskID)
				return
			}
		}
	}
	a.launchPluginPanelKind(state.PanelTabKind("subagents"))
}

func (a *view) stopSubagentFromTasks(taskID string) error {
	id := strings.TrimSpace(taskID)
	if id == "" {
		return nil
	}
	var childID string
	if a.RT != nil && a.RT.ChildTasks != nil {
		if tk, ok := a.RT.ChildTasks.Get(id); ok {
			childID = tk.ChildID
		}
		a.RT.ChildTasks.Cancel(id, "user_stop")
	}
	if a.host.StopSession != nil {
		if childID != "" {
			a.host.StopSession(childID)
		} else if a.Views != nil && a.Views[id] != nil {
			a.host.StopSession(id)
		}
	}
	a.dispatchDiagUI(func() { a.Signals.Notify(kit.DomainPanel) })
	return nil
}

// TriggerEndpointDiscoveryForSession 按需触发指定会话后台任务的端口发现（供环境卡片打开等外部入口一行调用）。
func TriggerEndpointDiscoveryForSession(a *state.App, sessionID string) {
	if a == nil || a.RT == nil || a.RT.BgJobs == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = a.CurrentID
	}
	if sid != "" {
		(&view{App: a}).discoverJobEndpointsAsync(sid, a.RT.BgJobs.List(sid))
	}
}

func (a *view) lifeCtx() context.Context {
	if a != nil && a.RT != nil && a.RT.LifeCtx != nil {
		return a.RT.LifeCtx
	}
	return context.Background()
}

func (a *view) discoverJobEndpointsAsync(sessionID string, jobs []bgjobs.JobSnapshot) {
	if len(jobs) == 0 {
		a.AgentRuntime.JobsPanel.SetEndpoints(sessionID, map[string][]bgjobs.ServiceEndpoint{}, "", time.Now())
		if c := currentUIContext(); c != nil {
			c.Post(func() { a.Signals.Notify(kit.DomainPanel) })
			return
		}
		a.Signals.Notify(kit.DomainPanel)
		return
	}
	baseCtx := a.lifeCtx()
	if baseCtx.Err() != nil {
		return
	}
	copied := append([]bgjobs.JobSnapshot(nil), jobs...)
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 5*time.Second)
		defer cancel()
		found := bgjobs.DiscoverEndpoints(ctx, copied)
		if baseCtx.Err() == nil {
			a.dispatchDiagUI(func() {
				a.AgentRuntime.JobsPanel.SetEndpoints(sessionID, found, "", time.Now())
				a.Signals.Notify(kit.DomainPanel)
			})
		}
	}()
}

func (a *view) traceSessionID() string {
	if sid := strings.TrimSpace(a.AgentRuntime.TracePanel.ActiveSessionID); sid != "" {
		return sid
	}
	return a.CurrentID
}

func (a *view) traceCacheVersion(sessionID string) string {
	diagVer := "history"
	if a.RT != nil && a.RT.Diagnostics != nil {
		diagVer = a.RT.Diagnostics.Version()
	}
	if s, ok := a.FindSession(sessionID); ok {
		return fmt.Sprintf("%s|m:%d:%d", diagVer, s.MessageCount, s.UpdatedAt)
	}
	return diagVer
}

func (a *view) loadHistoryTraceObservations(ctx context.Context, sessionID string) ([]corediag.Observation, error) {
	if a.RT == nil || a.RT.Store == nil {
		return nil, nil
	}
	msgs, err := a.RT.Store.Messages(ctx, sessionID)
	if err != nil || len(msgs) == 0 {
		return nil, err
	}
	hist := make([]diagpanel.HistoryMessage, 0, len(msgs))
	for _, msg := range msgs {
		hm := diagpanel.HistoryMessage{
			Role: msg.Role, SpokenText: msg.SpokenText(), Text: msg.Text(), ThinkingText: msg.ThinkingText(),
			Synthetic: msg.Synthetic, ToolResultOnly: msg.IsToolResultOnly(),
			Timestamp: msg.Timestamp, StartedAt: msg.StartedAt, FinishedAt: msg.FinishedAt,
			Provider: msg.Provider, Model: msg.Model, StopReason: msg.StopReason, ErrorMessage: msg.ErrorMessage,
		}
		if msg.Usage != nil {
			hm.Usage = &diagpanel.HistoryUsage{
				Input: msg.Usage.Input, Output: msg.Usage.Output,
				CacheRead: msg.Usage.CacheRead, CacheWrite: msg.Usage.CacheWrite,
			}
		}
		for _, blk := range msg.Content {
			if blk.Type != "tool_use" && blk.Type != "tool_result" {
				continue
			}
			rawIn := string(blk.Input)
			if rawIn == "" {
				rawIn = blk.RawInput
			}
			hm.Blocks = append(hm.Blocks, diagpanel.HistoryBlock{
				Type: blk.Type, ID: blk.ID, Name: blk.Name, Input: rawIn,
				ToolUseID: blk.ToolUseID, Result: blk.Result, Summary: blk.Summary,
				Status: blk.Status, IsError: blk.IsError, DurationMs: blk.DurationMs,
			})
		}
		hist = append(hist, hm)
	}
	return diagpanel.BuildHistoryObservations(sessionID, hist), nil
}

func (a *view) refreshTraceEntriesAsync(sessionID string) {
	if a.RT == nil || (a.RT.Diagnostics == nil && a.RT.Store == nil) || strings.TrimSpace(sessionID) == "" {
		return
	}
	store := a.RT.Diagnostics
	baseCtx := a.lifeCtx()
	if baseCtx.Err() != nil {
		return
	}
	cache := a.AgentRuntime.TracePanel.SessionCache(sessionID)
	ver := a.traceCacheVersion(sessionID)
	if cache.Version == ver && !cache.Loading {
		return
	}
	cache.Loading = true
	go func() {
		if baseCtx.Err() != nil {
			return
		}
		var (
			obs []corediag.Observation
			err error
		)
		if store != nil {
			obs, err = store.List(sessionID)
		}
		if err == nil && len(obs) == 0 && a.RT != nil && a.RT.Store != nil {
			obs, err = a.loadHistoryTraceObservations(baseCtx, sessionID)
		}
		if baseCtx.Err() != nil {
			return
		}
		var entries []corediag.Entry
		errText := ""
		if err != nil {
			errText = err.Error()
		} else {
			entries = corediag.BuildEntries(obs)
		}
		a.dispatchDiagUI(func() {
			a.AgentRuntime.TracePanel.SetSessionEntries(sessionID, ver, entries, errText)
			a.Signals.Notify(kit.DomainPanel)
		})
	}()
}

func (a *view) traceHost(shown bool, panelW float32) diagpanel.TraceHost {
	sid := a.traceSessionID()
	if shown && sid != "" && a.RT != nil && (a.RT.Diagnostics != nil || a.RT.Store != nil) {
		if cache := a.AgentRuntime.TracePanel.SessionCache(sid); !cache.Loading && cache.Version != a.traceCacheVersion(sid) {
			a.refreshTraceEntriesAsync(sid)
		}
	}
	title := ""
	if sid != "" && a.host.SessionTitleByID != nil {
		title = a.host.SessionTitleByID(sid)
	}
	effectiveW := panelW
	if effectiveW <= 0 {
		effectiveW = a.Panels.PanelRect.W
	}
	cache := a.AgentRuntime.TracePanel.SessionCache(sid)
	panelWidthFn := func() float32 {
		if panelW > 0 {
			return panelW
		}
		return a.Panels.PanelRect.W
	}
	return diagpanel.TraceHost{
		SessionID: sid, SessionTitle: title, PanelWidth: effectiveW, Shown: shown, Reduced: a.ReduceMotion(),
		Entries: cache.Entries, Version: cache.Version, Loading: cache.Loading, LoadError: cache.Error,
		EntriesFunc:    func() []corediag.Entry { return a.AgentRuntime.TracePanel.SessionCache(sid).Entries },
		LoadingFunc:    func() bool { return a.AgentRuntime.TracePanel.SessionCache(sid).Loading },
		LoadErrorFunc:  func() string { return a.AgentRuntime.TracePanel.SessionCache(sid).Error },
		PanelWidthFunc: panelWidthFn, Revision: a.Signals.Signal(kit.DomainPanel),
		OnRefresh: func(targetSID string) {
			if targetSID != "" {
				a.AgentRuntime.TracePanel.SessionCache(targetSID).Version = ""
				a.refreshTraceEntriesAsync(targetSID)
			}
		},
		OnReadRequest: func(targetSID, requestID string) (*corediag.RequestPayload, error) {
			if a.RT == nil || a.RT.Diagnostics == nil {
				return nil, nil
			}
			return a.RT.Diagnostics.ReadRequest(targetSID, requestID)
		},
		OnExport: func(format, filename string, data []byte) error {
			return diagpanel.SaveTraceExport(a.Host.SaveFileDialog, format, filename, data)
		},
		OnCopyText: a.copyDiagText,
	}
}

func (a *view) buildTasksPane(p theme.Palette) {
	diagpanel.BuildTasksPanel(p, &a.AgentRuntime.JobsPanel, a.tasksHost(true))
}
func (a *view) buildTracePane(p theme.Palette, bodyW float32) {
	diagpanel.BuildTracePanel(p, &a.AgentRuntime.TracePanel, a.traceHost(true, bodyW))
}

// HasDiagnosticsModalOpen 报告右侧诊断面板（后台任务强杀二次确认弹窗或完整日志抽屉）当前是否打开全屏模态暗幕。
func HasDiagnosticsModalOpen(s *state.App) bool {
	return s != nil && (s.AgentRuntime.JobsPanel.ConfirmForceKill != nil || s.AgentRuntime.JobsPanel.FullLogDrawerOpen)
}

// HasDiagnosticsPopoverOpen 报告右侧诊断面板（调用轨迹筛选或导出下拉浮层）当前是否处于打开态。
func HasDiagnosticsPopoverOpen(s *state.App) bool {
	return s != nil && (s.AgentRuntime.TracePanel.FilterMenuOpen || s.AgentRuntime.TracePanel.Export.MenuOpen)
}

func (a *view) buildDiagnosticsOverlays(p theme.Palette) {
	diagpanel.BuildTasksOverlays(p, &a.AgentRuntime.JobsPanel, a.tasksHost(true))
	diagpanel.BuildTraceOverlays(p, &a.AgentRuntime.TracePanel, a.traceHost(true, 0))
	a.buildPluginPanelOverlays(p)
}
