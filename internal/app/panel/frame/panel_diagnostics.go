// panel_diagnostics.go 桥接右侧「后台任务（⌘J）」与「调用轨迹（⌘L）」单实例面板及其按需端口发现、轨迹读取与导出浮层。
package frame

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	diagpanel "plume/internal/app/panel/frame/diagnostics"
	"plume/internal/app/state"
	"plume/internal/core/agent/runtime/bgjobs"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/tokens/theme"
)

func (a *view) openSingletonDiagTab(c *ui.Context, kind state.PanelTabKind) {
	a.ClosePanelAddMenu()
	if existing := a.FindPanelTabByKind(kind); existing != nil {
		a.DropActiveStartTab()
		a.PanelOpen = true
		a.ActivePanelTabID = existing.Id
		a.Bus.SyncCurrentSessionPanelPersistence()
		if c != nil {
			c.Invalidate()
		}
		return
	}
	a.NextPanelTabID++
	tab := &state.PanelTab{Id: a.NextPanelTabID, Kind: kind}
	a.DropActiveStartTab()
	a.PanelOpen = true
	a.InsertPanelTab(tab)
	a.Bus.SyncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) openTasksPanel(c *ui.Context, locateJobID string) {
	if id := strings.TrimSpace(locateJobID); id != "" {
		a.AgentRuntime.JobsPanel.RequestLocate(id)
	}
	a.openSingletonDiagTab(c, state.PanelTasks)
}

func (a *view) openTracePanel(c *ui.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = a.CurrentID
	}
	if sid != "" {
		a.AgentRuntime.TracePanel.SwitchSession(sid)
		a.refreshTraceEntriesAsync(sid)
	}
	a.openSingletonDiagTab(c, state.PanelTrace)
}

func (a *view) tasksHost(c *ui.Context, shown bool) diagpanel.TasksHost {
	sid := a.CurrentID
	var jobs []bgjobs.JobSnapshot
	if mgr := a.AgentRuntime.BgJobs; mgr != nil && sid != "" {
		jobs = mgr.List(sid)
	}
	scratchRoot := ""
	if a.AgentRuntime.ScratchMgr != nil {
		scratchRoot = a.AgentRuntime.ScratchMgr.Root()
	}
	return diagpanel.TasksHost{
		SessionID:   sid,
		Shown:       shown,
		Reduced:     a.ReduceMotion(c),
		ScratchRoot: scratchRoot,
		Jobs:        jobs,
		OnDiscoverEndpoints: func(sessionID string, snapJobs []bgjobs.JobSnapshot) {
			a.discoverJobEndpointsAsync(sessionID, snapJobs)
		},
		OnStopJob: func(_, jobID string, force bool) error {
			if a.AgentRuntime.BgJobs == nil {
				return nil
			}
			err := a.AgentRuntime.BgJobs.Kill(jobID, force)
			if a.Update != nil {
				a.Update(func() {})
			}
			return err
		},
		OnOpenURL: func(rawURL, _ string) {
			if err := mygo.Shell.OpenExternal(rawURL); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
		OnOpenExternal: func(rawURL string) {
			if err := mygo.Shell.OpenExternal(rawURL); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
		OnCopyText: func(text string) {
			if c != nil {
				c.WriteClipboard(text)
			} else if a.WriteClipboardText != nil {
				a.WriteClipboardText(text)
			}
		},
	}
}

func (a *view) lifeCtx() context.Context {
	if a != nil && a.LifeCtx != nil {
		return a.LifeCtx
	}
	return context.Background()
}

func (a *view) discoverJobEndpointsAsync(sessionID string, jobs []bgjobs.JobSnapshot) {
	if len(jobs) == 0 {
		a.AgentRuntime.JobsPanel.SetEndpoints(sessionID, map[string][]bgjobs.ServiceEndpoint{}, "", a.nowOrTime())
		return
	}
	baseCtx := a.lifeCtx()
	if baseCtx.Err() != nil {
		return
	}
	copied := append([]bgjobs.JobSnapshot(nil), jobs...)
	update := a.Update
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 5*time.Second)
		defer cancel()
		found := bgjobs.DiscoverEndpoints(ctx, copied)
		if baseCtx.Err() != nil {
			return
		}
		apply := func() {
			a.AgentRuntime.JobsPanel.SetEndpoints(sessionID, found, "", a.nowOrTime())
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
}

func (a *view) traceSessionID() string {
	if sid := strings.TrimSpace(a.AgentRuntime.TracePanel.ActiveSessionID); sid != "" {
		return sid
	}
	return a.CurrentID
}

func (a *view) refreshTraceEntriesAsync(sessionID string) {
	store := a.AgentRuntime.Diagnostics
	if store == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	baseCtx := a.lifeCtx()
	if baseCtx.Err() != nil {
		return
	}
	cache := a.AgentRuntime.TracePanel.SessionCache(sessionID)
	ver := store.Version()
	if cache.Version == ver && !cache.Loading && len(cache.Entries) > 0 {
		return
	}
	cache.Loading = true
	update := a.Update
	go func() {
		if baseCtx.Err() != nil {
			return
		}
		obs, err := store.List(sessionID)
		if baseCtx.Err() != nil {
			return
		}
		errText := ""
		var entries []corediag.Entry
		if err != nil {
			errText = err.Error()
		} else {
			entries = corediag.BuildEntries(obs)
		}
		apply := func() {
			a.AgentRuntime.TracePanel.SetSessionEntries(sessionID, ver, entries, errText)
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
}

func (a *view) traceHost(c *ui.Context, shown bool) diagpanel.TraceHost {
	sid := a.traceSessionID()
	if sid == "" {
		sid = a.CurrentID
	}
	if shown && sid != "" && a.AgentRuntime.Diagnostics != nil {
		ver := a.AgentRuntime.Diagnostics.Version()
		cache := a.AgentRuntime.TracePanel.SessionCache(sid)
		if !cache.Loading && cache.Version != ver {
			a.refreshTraceEntriesAsync(sid)
		}
	}
	title := ""
	if sid != "" && a.Bus.SessionTitleByID != nil {
		title = a.Bus.SessionTitleByID(sid)
	}
	cache := a.AgentRuntime.TracePanel.SessionCache(sid)
	return diagpanel.TraceHost{
		SessionID:    sid,
		SessionTitle: title,
		PanelWidth:   a.PanelRect.W,
		Shown:        shown,
		Reduced:      a.ReduceMotion(c),
		Entries:      cache.Entries,
		Version:      cache.Version,
		Loading:      cache.Loading,
		LoadError:    cache.Error,
		OnRefresh: func(targetSID string) {
			if targetSID == "" {
				return
			}
			a.AgentRuntime.TracePanel.SessionCache(targetSID).Version = ""
			a.refreshTraceEntriesAsync(targetSID)
		},
		OnReadRequest: func(targetSID, requestID string) (*corediag.RequestPayload, error) {
			if a.AgentRuntime.Diagnostics == nil {
				return nil, nil
			}
			return a.AgentRuntime.Diagnostics.ReadRequest(targetSID, requestID)
		},
		OnExport: func(format, filename string, data []byte) error {
			return a.saveTraceExport(format, filename, data)
		},
		OnCopyText: func(text string) {
			if c != nil {
				c.WriteClipboard(text)
			} else if a.WriteClipboardText != nil {
				a.WriteClipboardText(text)
			}
		},
	}
}

func (a *view) saveTraceExport(format, filename string, data []byte) error {
	if a.SaveFileDialog == nil {
		return fmt.Errorf("save dialog unavailable")
	}
	ext := "json"
	if format == "md" {
		ext = "md"
	}
	dst, err := a.SaveFileDialog(mygo.SaveDialogOptions{
		Title:       "导出调用轨迹",
		DefaultPath: filename,
		Filters:     []mygo.FileFilter{{Name: strings.ToUpper(ext), Extensions: []string{ext}}},
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(dst) == "" {
		return nil
	}
	return os.WriteFile(dst, data, 0o600)
}

func (a *view) buildTasksPane(c *ui.Context, p theme.Palette) {
	diagpanel.BuildTasksPanel(c, p, &a.AgentRuntime.JobsPanel, a.tasksHost(c, true))
}

func (a *view) buildTracePane(c *ui.Context, p theme.Palette) {
	diagpanel.BuildTracePanel(c, p, &a.AgentRuntime.TracePanel, a.traceHost(c, true))
}

// HasDiagnosticsModalOpen 报告右侧诊断面板（后台任务强杀二次确认弹窗或完整日志抽屉）当前是否打开全屏模态暗幕。
func HasDiagnosticsModalOpen(s *state.App) bool {
	if s == nil {
		return false
	}
	jp := &s.AgentRuntime.JobsPanel
	return jp.ConfirmForceKill != nil || jp.FullLogDrawerOpen
}

// HasDiagnosticsPopoverOpen 报告右侧诊断面板（调用轨迹筛选或导出下拉浮层）当前是否处于打开态。
func HasDiagnosticsPopoverOpen(s *state.App) bool {
	if s == nil {
		return false
	}
	tp := &s.AgentRuntime.TracePanel
	return tp.FilterMenuOpen || tp.Export.MenuOpen
}

func (a *view) buildDiagnosticsOverlays(c *ui.Context, p theme.Palette) {
	if HasDiagnosticsModalOpen(a.App) {
		diagpanel.BuildTasksOverlays(c, p, &a.AgentRuntime.JobsPanel, a.tasksHost(c, true))
	}
	if HasDiagnosticsPopoverOpen(a.App) {
		diagpanel.BuildTraceOverlays(c, p, &a.AgentRuntime.TracePanel, a.traceHost(c, true))
	}
	a.buildPluginPanelOverlays(c, p)
}

func (a *view) nowOrTime() time.Time {
	return time.Now()
}
