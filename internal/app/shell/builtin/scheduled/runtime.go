// runtime.go 托管定时任务插件与宿主间的通用桥接辅助方法（数据目录、调度时钟、UI 重绘、Toast、会话跳转与工作区解析）。
package scheduled

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	domain "plume/internal/plugin/builtin/scheduled"
)

func (p *Plugin) resolveDataDir(ctx stateplugins.HostContext) string {
	if ctx != nil {
		if dir := strings.TrimSpace(ctx.DataDir()); dir != "" {
			return dir
		}
	}
	if p.app != nil {
		return strings.TrimSpace(p.app.DataDir)
	}
	return ""
}

func (p *Plugin) activeRunCtx() context.Context {
	p.mu.RLock()
	ctx := p.schedCtx
	p.mu.RUnlock()
	if ctx != nil {
		return ctx
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	return canceled
}

func (p *Plugin) now() time.Time {
	if sched := p.Scheduler(); sched != nil {
		return sched.Now()
	}
	p.mu.RLock()
	clk := p.schedOpts.Clock
	p.mu.RUnlock()
	if clk != nil {
		return clk()
	}
	return time.Now()
}

func (p *Plugin) scheduleRepaintAfter(d time.Duration) {
	if p == nil || p.app == nil || !p.app.RT.HasDispatch() || d <= 0 {
		return
	}
	ctx := p.activeRunCtx()
	p.app.RT.Spawn(func() {
		tm := time.NewTimer(d)
		defer tm.Stop()
		select {
		case <-ctx.Done():
			return
		case <-tm.C:
			p.requestRepaint()
		}
	})
}

func (p *Plugin) setSessionTrackedRunning(sid string, running bool) {
	p.mu.Lock()
	if p.runningSessions == nil {
		p.runningSessions = map[string]bool{}
	}
	if running {
		p.runningSessions[sid] = true
	} else {
		delete(p.runningSessions, sid)
	}
	p.mu.Unlock()
}

func (p *Plugin) isSessionTrackedRunning(sid string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.runningSessions[sid]
}

func (p *Plugin) dispatchUI(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil {
		p.app.RT.PostUI(fn)
		return
	}
	fn()
}

func (p *Plugin) ensureUISignals() {
	if p == nil {
		return
	}
	if p.uiRev == nil {
		p.uiRev = ui.NewSignal[uint64](0)
	}
	if p.overlayRev == nil {
		p.overlayRev = ui.NewSignal[uint64](0)
	}
}

func (p *Plugin) watchUI() uint64 {
	p.ensureUISignals()
	v := p.uiRev.Get()
	if p.app != nil {
		v ^= p.app.Signals.Watch(kit.DomainPlugins) << 1
	}
	return v
}

func (p *Plugin) watchOverlay() uint64 {
	p.ensureUISignals()
	return p.overlayRev.Get()
}

func (p *Plugin) notifyUI() {
	if p == nil {
		return
	}
	if p.uiRev != nil {
		p.uiRev.Set(p.uiRev.Peek() + 1)
	}
	if p.app != nil {
		p.app.Signals.Notify(kit.DomainPlugins)
	}
}

func (p *Plugin) notifyOverlay() {
	if p == nil {
		return
	}
	if p.overlayRev != nil {
		p.overlayRev.Set(p.overlayRev.Peek() + 1)
	}
	if p.app != nil {
		p.app.Signals.Notify(kit.DomainOverlays)
	}
}

func (p *Plugin) notifyAllUI() {
	p.notifyUI()
	p.notifyOverlay()
}

func (p *Plugin) requestRepaint() {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.RequestRepaint()
	}
	if p.app != nil && p.app.RT.HasDispatch() {
		p.app.RT.PostUI(p.notifyUI)
		return
	}
	// 无头测试（未绑定 Dispatch）直接内联递增信号；仅在 UI 信号已初始化时更新。
	if p.uiRev != nil {
		p.notifyUI()
	}
}

func (p *Plugin) notifyToast(text string, isError bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.NotifyToast(text, isError)
		return
	}
	if p.app != nil {
		kind := ""
		if isError {
			kind = "error"
		}
		p.dispatchUI(func() {
			p.app.PushToast(ui.Toast{Title: text, Type: kind})
		})
	}
}

func (p *Plugin) openSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.OpenSession(sid, stateplugins.OpenSessionOptions{
			Target:   stateplugins.OpenTargetActive,
			Focus:    true,
			MarkRead: true,
		})
		return
	}
	if p.app != nil && p.shellHost.OpenSession != nil {
		p.dispatchUI(func() {
			p.shellHost.OpenSession(sid)
		})
	}
}

func (p *Plugin) triggerRunNowFromUI(task domain.Task) {
	// 主线程提前拍齐本地化文案快照，禁止后台协程读取 a.Host.ChosenLocale。
	t := textForApp(p.app)
	exec := func() {
		_, err := p.RunNow(p.activeRunCtx(), task.ID)
		switch {
		case err == nil:
			// 成功启动后卡片顶部会立即出现呼吸点与「正在执行」，不再弹多余成功 Toast。
		case errors.Is(err, domain.ErrTaskAlreadyRunning):
			p.notifyToast(t.ToastAlreadyRunning, false)
		default:
			p.notifyToast(t.ToastRunFailed+err.Error(), true)
		}
		p.requestRepaint()
	}
	// 真窗口下避免在 UI 线程同步阻塞等待 Update 通道；无头单测（Update==nil）内联执行以保持确定性。
	if p.app != nil && p.app.RT.HasDispatch() {
		p.app.RT.Spawn(exec)
		return
	}
	exec()
}

func (p *Plugin) triggerCheckDueFromUI() {
	t := textForApp(p.app)
	exec := func() {
		n := p.CheckDueNow(p.activeRunCtx())
		p.notifyToast(formatCheckResultToast(t, n), false)
		p.requestRepaint()
	}
	if p.app != nil && p.app.RT.HasDispatch() {
		p.app.RT.Spawn(exec)
		return
	}
	exec()
}

func (p *Plugin) extractTurnError(ev stateplugins.SessionEvent) string {
	if len(ev.Metadata) > 0 {
		if msg := strings.TrimSpace(ev.Metadata["error"]); msg != "" {
			return msg
		}
	}
	if p.app != nil && p.app.Views != nil {
		if v := p.app.Views[ev.SessionID]; v != nil {
			for i := len(v.Messages) - 1; i >= 0; i-- {
				if v.Messages[i] != nil && strings.TrimSpace(v.Messages[i].Failed) != "" {
					return strings.TrimSpace(v.Messages[i].Failed)
				}
			}
		}
	}
	if out := strings.TrimSpace(ev.Outcome); out != "" {
		return out
	}
	return "failed"
}

// resolveNewTaskWorkspace 对齐旧版 ui.tsx：优先取当前会话或空白页选中项目的根路径（避免落到临时工作树），
// 不在任何项目里时回落到当前会话的工作目录。
func resolveNewTaskWorkspace(a *state.App) (projectID, cwd string) {
	if a == nil {
		return "", ""
	}
	sid := a.ActiveSessionID()
	if proj := a.ProjectForSession(sid); proj != nil {
		return proj.ID, proj.Path
	}
	if sid != "" {
		return "", strings.TrimSpace(a.SessionCWD(sid))
	}
	return "", ""
}

func resolveTaskWorkspace(a *state.App, projectID, cwd string) (string, string) {
	pid := strings.TrimSpace(projectID)
	dir := strings.TrimSpace(cwd)
	if a == nil {
		return pid, dir
	}
	if pid != "" {
		if proj, _ := a.FindProject(pid); proj != nil {
			if dir == "" {
				dir = proj.Path
			}
			return proj.ID, dir
		}
	}
	if dir != "" {
		if proj, _ := a.FindProjectByPath(dir); proj != nil {
			pid = proj.ID
		}
	}
	return pid, dir
}

func resolveScheduledModel(a *state.App) (state.ComposerModel, bool) {
	if a == nil {
		return state.ComposerModel{}, false
	}
	if m, ok := a.ActiveModel(); ok {
		return m, true
	}
	if len(a.Models) > 0 {
		return a.Models[0], true
	}
	return state.ComposerModel{}, false
}

func upsertSessionSummary(a *state.App, sum session.Summary) {
	if a == nil {
		return
	}
	for i := range a.Sessions {
		if a.Sessions[i].ID == sum.ID {
			a.Sessions[i] = sum
			return
		}
	}
	a.Sessions = append([]session.Summary{sum}, a.Sessions...)
}
