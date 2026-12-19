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
	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/bgjobs"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func (c *Controller) openSingletonDiagTab(kind state.PanelTabKind) {
	c.CloseAddMenu()
	_, _ = c.Open(OpenRequest{
		Kind:      kind,
		OpenPanel: true,
	})
}

func (c *Controller) openTasksPanel(locateJobID string) {
	if id := strings.TrimSpace(locateJobID); id != "" {
		c.app.AgentRuntime.JobsPanel.RequestLocate(id)
	}
	c.openSingletonDiagTab(state.PanelTasks)
}

func (c *Controller) openTracePanel(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = c.activeScope.SessionID
	}
	if sid == "" {
		sid = c.app.PanelSessionID()
	}
	if sid != "" {
		c.prepareRestoredTracePanel(sid)
	}
	c.openSingletonDiagTab(state.PanelTrace)
}

func (c *Controller) prepareRestoredTracePanel(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	c.app.AgentRuntime.TracePanel.SwitchSession(sid)
	c.refreshTraceEntriesAsync(sid)
}

func (c *Controller) copyDiagText(text string) {
	if uiCtx := currentUIContext(); uiCtx != nil {
		uiCtx.WriteClipboard(text)
	} else if c.app.Host.WriteClipboardText != nil {
		c.app.Host.WriteClipboardText(text)
	}
}

func (c *Controller) dispatchDiagUI(fn func()) {
	if c != nil && c.app.RT != nil {
		if dispatch := c.app.RT.DispatchFn(); dispatch != nil {
			dispatch(fn)
			return
		}
	}
	fn()
}

func (c *Controller) livePanelBoundsW() float32 {
	if c == nil {
		return 0
	}
	if c.panelHandle.Valid() {
		if w := c.panelHandle.Bounds().W; w > 0 {
			return w
		}
	}
	return c.panelLastBodyW
}

func (c *Controller) tasksHost(shown bool) diagpanel.TasksHost {
	scratchRoot := ""
	if c.app.RT != nil && c.app.RT.Data != nil && c.app.RT.Data.ScratchMgr != nil {
		scratchRoot = c.app.RT.Data.ScratchMgr.Root()
	}
	curSID := func() string { return c.app.PanelSessionID() }
	listJobs := func() []bgjobs.JobSnapshot { return panelJobs(c.app, curSID()) }
	var sources func() []diagpanel.JobSource
	var sessionLabel func(string) string
	var terms func() []diagpanel.TerminalItem
	var buildTerm func(int)
	if state.IsPanelScopeKey(curSID()) {
		sources = func() []diagpanel.JobSource { return scopeJobSources(c.app) }
		sessionLabel = func(sid string) string { return scopeSessionLabel(c.app, sid) }
		terms, buildTerm = c.scopeTerminals, c.buildScopeTerminal
	}
	openFile := c.app.Host.OpenLocalPathChecked
	return diagpanel.TasksHost{
		SessionID:           curSID,
		Shown:               shown,
		Reduced:             c.app.ReduceMotion(),
		ScratchRoot:         scratchRoot,
		Jobs:                listJobs,
		Subagents:           func() []diagpanel.SubagentItem { return c.collectSubagentItems(curSID()) },
		Sources:             sources,
		SessionLabel:        sessionLabel,
		Terminals:           terms,
		BuildTerminal:       buildTerm,
		Revision:            c.app.Signals.Signal(kit.DomainPanel),
		OnDiscoverEndpoints: c.discoverJobEndpointsAsync,
		OnStopJob: func(_, jobID string, force bool) error {
			if c.app.RT == nil || c.app.RT.Ext == nil || c.app.RT.Ext.BgJobs == nil {
				return nil
			}
			err := c.app.RT.Ext.BgJobs.Kill(jobID, force)
			c.dispatchDiagUI(func() { c.app.Signals.Notify(kit.DomainPanel) })
			return err
		},
		OnOpenSubagent: c.openSubagentFromTasks,
		OnStopSubagent: c.stopSubagentFromTasks,
		OnOpenExternal: func(rawURL string) {
			if err := mygo.Shell.OpenExternal(rawURL); err != nil {
				c.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
		OnOpenFile: openFile,
		OnCopyText: c.copyDiagText,
	}
}

// panelJobs 返回面板 sid 的后台任务：真实会话就是它自己的；借用作用域时汇总作用域里此刻属于声明插件的会话。
func panelJobs(a *state.App, sid string) []bgjobs.JobSnapshot {
	if a == nil || a.RT == nil || a.RT.Ext == nil || a.RT.Ext.BgJobs == nil || sid == "" {
		return nil
	}
	if !state.IsPanelScopeKey(sid) {
		return a.RT.Ext.BgJobs.List(sid)
	}
	if sc := a.PanelScope(); sc == nil || sc.Key != sid {
		return nil
	}
	var jobs []bgjobs.JobSnapshot
	for _, ss := range a.PanelScopeSessions() {
		jobs = append(jobs, a.RT.Ext.BgJobs.List(ss.ID)...)
	}
	return jobs
}

// scopeJobSources 列出借用作用域的「后台任务」能筛的来源：先是各成员，再是有会话在里面的项目。
// 只算此刻属于声明插件的会话，和面板汇总的任务一致。
func scopeJobSources(a *state.App) []diagpanel.JobSource {
	sc := a.PanelScope()
	if sc == nil {
		return nil
	}
	owned := a.PanelScopeSessions()
	var members []string
	byMember := map[string][]string{}
	for _, ss := range owned {
		if ss.Member == "" {
			continue
		}
		if _, seen := byMember[ss.Member]; !seen {
			members = append(members, ss.Member)
		}
		byMember[ss.Member] = append(byMember[ss.Member], ss.ID)
	}
	out := make([]diagpanel.JobSource, 0, len(members)+len(sc.Projects))
	for _, name := range members {
		out = append(out, diagpanel.JobSource{Key: "member:" + name, Title: name, SessionIDs: byMember[name]})
	}
	for _, p := range sc.Projects {
		var ids []string
		for _, ss := range owned {
			if ss.Dir == p.Dir {
				ids = append(ids, ss.ID)
			}
		}
		if len(ids) > 0 {
			out = append(out, diagpanel.JobSource{Key: "project:" + p.Dir, Title: scopeProjectName(p), Project: true, SessionIDs: ids})
		}
	}
	return out
}

// scopeTerminals 列出借用作用域里此刻属于声明插件的会话开着的终端，按会话、再按标签顺序；拆到独立窗口的不算，
// 那边自己显示。成员会话在后台跑，它的终端（例如工作树初始化脚本）不汇总到这里就没处看。
func (c *Controller) scopeTerminals() []diagpanel.TerminalItem {
	if c.host == nil || c.host.Terminal == nil {
		return nil
	}
	m := locales.In(locales.ActiveLocale())
	var out []diagpanel.TerminalItem
	for _, ss := range c.app.PanelScopeSessions() {
		for _, ref := range c.scopeTerminalRefs(ss.ID) {
			out = append(out, diagpanel.TerminalItem{
				TabID:     ref.ID,
				SessionID: ss.ID,
				Title:     c.TabLabelFor(ref, m),
				Running:   terminal.NeedsCloseConfirm(c.app, c.host.Terminal, ref.ID),
			})
		}
	}
	return out
}

// buildScopeTerminal 在汇总的终端卡片里内嵌面板标签 tabID 的终端；这个终端已经关掉或不在作用域里时不画。
func (c *Controller) buildScopeTerminal(tabID int) {
	if c.host == nil || c.host.Terminal == nil {
		return
	}
	for _, ss := range c.app.PanelScopeSessions() {
		for _, ref := range c.scopeTerminalRefs(ss.ID) {
			if ref.ID == tabID {
				terminal.BuildTerminalPaneLive(c.app, c.host.Terminal, ref, nil)
				return
			}
		}
	}
}

func (c *Controller) scopeTerminalRefs(sessionID string) []statewf.PanelTabRef {
	layout := c.layouts[sessionID]
	if layout == nil {
		return nil
	}
	var refs []statewf.PanelTabRef
	for _, ref := range layout.Tabs {
		if ref.Kind == string(state.PanelTerminal) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// scopeSessionLabel 返回借用作用域里会话 sessionID 给用户看的来源（例如「拍档 · 项目」）；不在作用域里时为空。
func scopeSessionLabel(a *state.App, sessionID string) string {
	for _, ss := range a.PanelScopeSessions() {
		if ss.ID == sessionID {
			return ss.Label
		}
	}
	return ""
}

func (c *Controller) collectSubagentItems(parentID string) []diagpanel.SubagentItem {
	sid := strings.TrimSpace(parentID)
	if sid == "" {
		return nil
	}
	var tasks []diagpanel.ChildTaskSnapshot
	if c.app.RT != nil && c.app.RT.Collab != nil && c.app.RT.Collab.ChildTasks() != nil {
		for _, tk := range c.app.RT.Collab.ChildTasks().ListForParent(sid) {
			tasks = append(tasks, diagpanel.ChildTaskSnapshot{
				ID:          tk.ID,
				ChildID:     tk.ChildID,
				Title:       tk.Title,
				Instruction: tk.Instruction,
				Status:      string(tk.Status),
				UpdatedAt:   tk.UpdatedAt,
			})
		}
	}
	var hist []diagpanel.SubagentSessionSnapshot
	views := c.app.Views
	for _, s := range c.app.Sessions {
		if s.ID == "" || (s.ParentSessionID != sid && s.ParentID() != sid) || strings.TrimSpace(s.Owner) != "plume.subagents" {
			continue
		}
		v := views[s.ID]
		hist = append(hist, diagpanel.SubagentSessionSnapshot{
			ID:        s.ID,
			Title:     s.Title,
			Running:   v != nil && v.Cancel != nil,
			CreatedAt: s.CreatedAt,
			UpdatedAt: s.UpdatedAt,
		})
	}
	return diagpanel.BuildSubagentItems(tasks, hist)
}

func (c *Controller) openSubagentFromTasks(sessionID, taskID string) {
	if c.host != nil && c.host.OpenSubagentTask != nil {
		c.host.OpenSubagentTask(sessionID, taskID)
		return
	}
	c.launchPluginPanelKind(state.PanelTabKind(stateprefs.CanonicalPanelKindSubagents))
}

func (c *Controller) stopSubagentFromTasks(taskID string) error {
	id := strings.TrimSpace(taskID)
	if id == "" {
		return nil
	}
	var childID string
	if c.app.RT != nil && c.app.RT.Collab != nil && c.app.RT.Collab.ChildTasks() != nil {
		if tk, ok := c.app.RT.Collab.ChildTasks().Get(id); ok {
			childID = tk.ChildID
		}
		c.app.RT.Collab.ChildTasks().Cancel(id, "user_stop")
	}
	if c.host != nil && c.host.StopSession != nil {
		if childID != "" {
			c.host.StopSession(childID)
		} else if views := c.app.Views; views != nil && views[id] != nil {
			c.host.StopSession(id)
		}
	}
	c.dispatchDiagUI(func() { c.app.Signals.Notify(kit.DomainPanel) })
	return nil
}

func (c *Controller) lifeCtx() context.Context {
	if c != nil && c.app.RT != nil && c.app.RT.LifeCtx != nil {
		return c.app.RT.LifeCtx
	}
	return context.Background()
}

func (c *Controller) discoverJobEndpointsAsync(sessionID string, jobs []bgjobs.JobSnapshot) {
	discoverJobEndpointsForApp(c.app.RT, &c.app.Signals, &c.app.AgentRuntime, sessionID, jobs)
}

func discoverJobEndpointsForApp(
	rt *state.Runtime,
	signals *kit.UISignals,
	agentRuntime *state.AgentRuntimeState,
	sessionID string,
	jobs []bgjobs.JobSnapshot,
) {
	if agentRuntime == nil {
		return
	}
	notifyPanel := func() {
		if signals != nil {
			signals.Notify(kit.DomainPanel)
		}
	}
	if len(jobs) == 0 {
		agentRuntime.JobsPanel.SetEndpoints(sessionID, map[string][]bgjobs.ServiceEndpoint{}, "", time.Now())
		if uiCtx := currentUIContext(); uiCtx != nil {
			uiCtx.Post(notifyPanel)
			return
		}
		notifyPanel()
		return
	}
	baseCtx := context.Background()
	if rt != nil && rt.LifeCtx != nil {
		baseCtx = rt.LifeCtx
	}
	if baseCtx.Err() != nil {
		return
	}
	var dispatch func(func())
	if rt != nil {
		dispatch = rt.DispatchFn()
	}
	if dispatch == nil {
		return
	}
	copied := append([]bgjobs.JobSnapshot(nil), jobs...)
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 5*time.Second)
		defer cancel()
		found := bgjobs.DiscoverEndpoints(ctx, copied)
		if baseCtx.Err() == nil {
			dispatch(func() {
				agentRuntime.JobsPanel.SetEndpoints(sessionID, found, "", time.Now())
				notifyPanel()
			})
		}
	}()
}

func (c *Controller) traceSessionID() string {
	if sid := strings.TrimSpace(c.app.AgentRuntime.TracePanel.ActiveSessionID); sid != "" {
		return sid
	}
	return c.app.PanelSessionID()
}

func (c *Controller) traceCacheVersion(sessionID string) string {
	diagVer := "history"
	if c.app.RT != nil && c.app.RT.Data != nil && c.app.RT.Data.Diagnostics != nil {
		diagVer = c.app.RT.Data.Diagnostics.SessionVersion(sessionID)
	}
	if s, ok := c.app.FindSession(sessionID); ok {
		return fmt.Sprintf("%s|m:%d:%d", diagVer, s.MessageCount, s.UpdatedAt)
	}
	return diagVer
}

func loadHistoryTraceObservations(ctx context.Context, sessStore *session.Store, sessionID string) ([]corediag.Observation, error) {
	if sessStore == nil {
		return nil, nil
	}
	msgs, err := sessStore.Messages(ctx, sessionID)
	if err != nil || len(msgs) == 0 {
		return nil, err
	}
	hist := make([]diagpanel.HistoryMessage, 0, len(msgs))
	for _, msg := range msgs {
		hm := diagpanel.HistoryMessage{
			Role:           msg.Role,
			SpokenText:     msg.SpokenText(),
			Text:           msg.Text(),
			ThinkingText:   msg.ThinkingText(),
			Synthetic:      msg.Synthetic,
			ToolResultOnly: msg.IsToolResultOnly(),
			Timestamp:      msg.Timestamp,
			StartedAt:      msg.StartedAt,
			FinishedAt:     msg.FinishedAt,
			Provider:       msg.Provider,
			Model:          msg.Model,
			StopReason:     msg.StopReason,
			ErrorMessage:   msg.ErrorMessage,
		}
		if msg.Usage != nil {
			hm.Usage = &diagpanel.HistoryUsage{
				Input:      msg.Usage.Input,
				Output:     msg.Usage.Output,
				CacheRead:  msg.Usage.CacheRead,
				CacheWrite: msg.Usage.CacheWrite,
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
				Type:       blk.Type,
				ID:         blk.ID,
				Name:       blk.Name,
				Input:      rawIn,
				ToolUseID:  blk.ToolUseID,
				Result:     blk.Result,
				Summary:    blk.Summary,
				Status:     blk.Status,
				IsError:    blk.IsError,
				DurationMs: blk.DurationMs,
			})
		}
		hist = append(hist, hm)
	}
	return diagpanel.BuildHistoryObservations(sessionID, hist), nil
}

func (c *Controller) refreshTraceEntriesAsync(sessionID string) {
	if c.app.RT == nil || c.app.RT.Data == nil || (c.app.RT.Data.Diagnostics == nil && c.app.RT.Data.Store == nil) || strings.TrimSpace(sessionID) == "" {
		return
	}
	diagStore := c.app.RT.Data.Diagnostics
	sessStore := c.app.RT.Data.Store
	baseCtx := c.lifeCtx()
	if baseCtx.Err() != nil {
		return
	}
	dispatch := c.app.RT.DispatchFn()
	if dispatch == nil {
		return
	}
	cache := c.app.AgentRuntime.TracePanel.SessionCache(sessionID)
	ver := c.traceCacheVersion(sessionID)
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
		if diagStore != nil {
			obs, err = diagStore.List(sessionID)
		}
		if err == nil && len(obs) == 0 && sessStore != nil {
			obs, err = loadHistoryTraceObservations(baseCtx, sessStore, sessionID)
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
		dispatch(func() {
			c.app.AgentRuntime.TracePanel.SetSessionEntries(sessionID, ver, entries, errText)
			if c.traceSessionID() == sessionID {
				c.app.Signals.Notify(kit.DomainPanel)
				if c.traceCacheVersion(sessionID) != ver {
					c.refreshTraceEntriesAsync(sessionID)
				}
			}
		})
	}()
}

func (c *Controller) traceHost(shown bool, panelW float32) diagpanel.TraceHost {
	curSID := func() string { return c.traceSessionID() }
	sid := curSID()
	if shown && sid != "" && c.app.RT != nil && c.app.RT.Data != nil && (c.app.RT.Data.Diagnostics != nil || c.app.RT.Data.Store != nil) {
		if cache := c.app.AgentRuntime.TracePanel.SessionCache(sid); !cache.Loading && cache.Version != c.traceCacheVersion(sid) {
			c.refreshTraceEntriesAsync(sid)
		}
	}
	titleFor := func(id string) string {
		if id != "" && c.host != nil && c.host.SessionTitleByID != nil {
			return c.host.SessionTitleByID(id)
		}
		return ""
	}
	cache := c.app.AgentRuntime.TracePanel.SessionCache(sid)
	panelWidthFn := func() float32 {
		if panelW > 0 {
			return panelW
		}
		return c.livePanelBoundsW()
	}
	return diagpanel.TraceHost{
		SessionID:    curSID,
		SessionTitle: func() string { return titleFor(curSID()) },
		Shown:        shown,
		Reduced:      c.app.ReduceMotion(),
		Version:      cache.Version,
		Entries:      func() []corediag.Entry { return c.app.AgentRuntime.TracePanel.SessionCache(curSID()).Entries },
		Loading:      func() bool { return c.app.AgentRuntime.TracePanel.SessionCache(curSID()).Loading },
		LoadError:    func() string { return c.app.AgentRuntime.TracePanel.SessionCache(curSID()).Error },
		PanelWidth:   panelWidthFn,
		Revision:     c.app.Signals.Signal(kit.DomainPanel),
		OnRefresh: func(targetSID string) {
			if targetSID == "" {
				targetSID = curSID()
			}
			if targetSID != "" {
				c.app.AgentRuntime.TracePanel.SessionCache(targetSID).Version = ""
				c.refreshTraceEntriesAsync(targetSID)
			}
		},
		OnReadRequest: func(targetSID, requestID string) (*corediag.RequestPayload, error) {
			if c.app.RT == nil || c.app.RT.Data == nil || c.app.RT.Data.Diagnostics == nil {
				return nil, nil
			}
			if targetSID == "" {
				targetSID = curSID()
			}
			return c.app.RT.Data.Diagnostics.ReadRequest(targetSID, requestID)
		},
		OnExport: func(format, filename string, data []byte) error {
			return diagpanel.SaveTraceExport(c.app.Host.SaveFileDialog, format, filename, data)
		},
		OnCopyText: c.copyDiagText,
	}
}

func (c *Controller) buildTasksPane() {
	diagpanel.BuildTasksPanel(&c.app.AgentRuntime.JobsPanel, c.tasksHost(true))
}

func (c *Controller) buildTracePane(bodyW func() float32) {
	w := float32(0)
	if bodyW != nil {
		w = ui.Untrack(bodyW)
	}
	host := c.traceHost(true, w)
	if bodyW != nil {
		host.PanelWidth = func() float32 { return max(bodyW(), c.livePanelBoundsW()) }
	}
	diagpanel.BuildTracePanel(&c.app.AgentRuntime.TracePanel, host)
}
