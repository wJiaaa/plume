// panel_diagnostics.go 桥接右侧「后台任务（⌘J）」单实例面板及其按需端口发现与子代理状态汇总。
package frame

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	diagpanel "plume/internal/app/panel/frame/diagnostics"
	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
)

func (c *Controller) openSingletonDiagTab(kind statewf.PanelTabKind) {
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
	c.openSingletonDiagTab(statewf.PanelTasks)
}

func (c *Controller) copyDiagText(text string) {
	if uiCtx := c.activePanelUICtx(); uiCtx != nil {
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
	var dispatch func(func())
	var bgJobs *bgjobs.Manager
	if c.app.RT != nil {
		dispatch = c.app.RT.DispatchFn()
		if c.app.RT.Ext != nil {
			bgJobs = c.app.RT.Ext.BgJobs
		}
	}
	panelSig := c.app.PanelSignals()
	curSID := func() string { return c.app.PanelSessionID() }
	listJobs := func() []bgjobs.JobSnapshot { return panelJobs(c.app, curSID()) }
	var sources func() []diagpanel.JobSource
	var sessionLabel func(string) string
	var terms func() []diagpanel.TerminalItem
	var focusTerm func(string, int)
	if state.IsPanelScopeKey(curSID()) {
		sources = func() []diagpanel.JobSource { return scopeJobSources(c.app) }
		sessionLabel = func(sid string) string { return scopeSessionLabel(c.app, sid) }
		terms, focusTerm = c.scopeTerminals, c.focusScopeTerminal
	}
	openFile := c.app.Host.OpenLocalPathChecked
	return diagpanel.TasksHost{
		SessionID:           curSID,
		Shown:               shown,
		Reduced:             c.app.ReduceMotion(),
		ScratchRoot:         scratchRoot,
		Dispatch:            dispatch,
		Jobs:                listJobs,
		Subagents:           func() []diagpanel.SubagentItem { return c.collectSubagentItems(curSID()) },
		Sources:             sources,
		SessionLabel:        sessionLabel,
		Terminals:           terms,
		OnFocusTerminal:     focusTerm,
		RunningStyle:        c.app.Prefs.RunningIndicatorStyle,
		Revision:            panelSig.FrameRev,
		OnDiscoverEndpoints: c.discoverJobEndpointsAsync,
		OnStopJob: func(_, jobID string, force bool) error {
			if bgJobs == nil {
				return nil
			}
			err := bgJobs.Kill(jobID, force)
			if dispatch != nil {
				dispatch(func() { panelSig.BumpFrame() })
			} else {
				panelSig.BumpFrame()
			}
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
	for _, ss := range a.PanelScopeShownSessions() {
		jobs = append(jobs, a.RT.Ext.BgJobs.List(ss.ID)...)
	}
	return jobs
}

// scopeJobSources 列出借用作用域的「后台任务」能筛的来源：各成员。项目由面板顶部的项目切换决定，这里不再重复。
// 只算顶部选中项目里此刻属于声明插件的会话，和面板汇总的任务一致。
func scopeJobSources(a *state.App) []diagpanel.JobSource {
	if a.PanelScope() == nil {
		return nil
	}
	var members []string
	byMember := map[string][]string{}
	for _, ss := range a.PanelScopeShownSessions() {
		if ss.Member == "" {
			continue
		}
		if _, seen := byMember[ss.Member]; !seen {
			members = append(members, ss.Member)
		}
		byMember[ss.Member] = append(byMember[ss.Member], ss.ID)
	}
	out := make([]diagpanel.JobSource, 0, len(members))
	for _, name := range members {
		out = append(out, diagpanel.JobSource{Key: "member:" + name, Title: name, SessionIDs: byMember[name]})
	}
	return out
}

// scopeTerminals 列出借用作用域里顶部选中项目内、此刻属于声明插件的会话开着的终端，按会话、再按标签顺序；拆到独立窗口的不算，
// 那边自己显示。成员会话在后台跑，它的终端（例如工作树初始化脚本）不汇总到这里就没处看。
func (c *Controller) scopeTerminals() []diagpanel.TerminalItem {
	if c.host == nil || c.host.Terminal == nil {
		return nil
	}
	m := locales.In(locales.ActiveLocale())
	var out []diagpanel.TerminalItem
	for _, ss := range c.app.PanelScopeShownSessions() {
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

// focusScopeTerminal 跳转聚焦汇总卡片对应的既有终端标签，绝不在诊断面板内二次挂载活 terminal.View。
func (c *Controller) focusScopeTerminal(sessionID string, tabID int) {
	if c == nil || tabID <= 0 {
		return
	}
	if c.HasPopoutTab(tabID) {
		c.RevealOrFocusTab(tabID)
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid != "" && sid != c.activeScope.SessionID {
		if c.host != nil && c.host.OpenSession != nil {
			c.host.OpenSession(sid)
		} else if c.layouts[sid] != nil {
			c.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid})
		}
	}
	c.RevealOrFocusTab(tabID)
}

func (c *Controller) scopeTerminalRefs(sessionID string) []statewf.PanelTabRef {
	layout := c.layouts[sessionID]
	if layout == nil {
		return nil
	}
	var refs []statewf.PanelTabRef
	for _, ref := range layout.Tabs {
		if ref.Kind == string(statewf.PanelTerminal) {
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
	var tasks []delivery.TaskRecord
	if c.app.RT != nil && c.app.RT.Collab != nil {
		tasks = c.app.RT.Collab.Tasks().ListForParent(sid)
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
	c.launchPanelKind(statewf.PanelSubagents)
}

func (c *Controller) stopSubagentFromTasks(taskID string) error {
	id := strings.TrimSpace(taskID)
	if id == "" {
		return nil
	}
	var rec delivery.TaskRecord
	var cancelled bool
	if c.app.RT != nil && c.app.RT.Collab != nil {
		rec, cancelled = c.app.RT.Collab.Tasks().Cancel(id, delivery.TaskStopAborted)
	}
	if rec.ID != "" && !cancelled {
		return nil
	}
	childID := rec.ChildSessionID
	// 只有从历史补出的卡片才以会话 ID 为键，原生任务没有可停止的子会话。
	if rec.ID == "" && c.app.IsRunning(id) {
		childID = id
	}
	if childID != "" && c.host != nil && c.host.StopSession != nil {
		c.host.StopSession(childID)
	}
	c.dispatchDiagUI(func() { c.app.PanelSignals().BumpFrame() })
	return nil
}

func (c *Controller) discoverJobEndpointsAsync(sessionID string, jobs []bgjobs.JobSnapshot) {
	discoverJobEndpointsForApp(c.app.RT, c.app.PanelSignals(), &c.app.AgentRuntime, sessionID, jobs)
}

func discoverJobEndpointsForApp(
	rt *state.Runtime,
	panelSig *statewf.PanelReactiveSignals,
	agentRuntime *state.AgentRuntimeState,
	sessionID string,
	jobs []bgjobs.JobSnapshot,
) {
	if agentRuntime == nil {
		return
	}
	notifyPanel := func() {
		if panelSig != nil {
			panelSig.BumpFrame()
		}
	}
	if len(jobs) == 0 {
		agentRuntime.JobsPanel.SetEndpoints(sessionID, map[string][]bgjobs.ServiceEndpoint{}, "", time.Now())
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

func (c *Controller) buildTasksPane() {
	diagpanel.BuildTasksPanel(&c.app.AgentRuntime.JobsPanel, c.tasksHost(true))
}
