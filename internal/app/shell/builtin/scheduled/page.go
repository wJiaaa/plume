// page.go 实现 RailPageContributor（ID="scheduled"），渲染「定时任务」独立主舞台页顶栏、空态与任务卡片列表，
// 并托管插件与宿主间的通用桥接辅助方法。
package scheduled

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const scheduledRailOrder = 30

// RailPages 向左侧活动栏注册「定时任务 / Scheduled」独立页入口，并上报未查看失败角标计数。
func (p *Plugin) RailPages(m locales.Messages) []stateplugins.RailPageSpec {
	if !p.enabled.Load() {
		return nil
	}
	t := textForMessages(m)
	return []stateplugins.RailPageSpec{{
		ID:         domain.RailPageID,
		Title:      t.PageTitle,
		Tooltip:    t.PageTitle,
		Icon:       icons.Clock,
		BadgeCount: p.UnseenFailureCount(),
		Order:      scheduledRailOrder,
	}}
}

// BuildRailPage 渲染左侧活动栏「定时任务」主舞台页面（顶栏 + 新建按钮 + 空态 / 卡片式内联编辑列表）。
// 进入页面时自动将当前未查看失败标为已查看（卡片上仍保留最近失败状态与错误原文供排查）。
func (p *Plugin) BuildRailPage(c *ui.Context, pal theme.Palette, m locales.Messages, pageID string, _, _ float32) {
	if c == nil || !p.enabled.Load() || pageID != domain.RailPageID {
		return
	}
	st := p.Store()
	if st == nil {
		return
	}
	if st.UnseenFailureCount() > 0 {
		_, _ = st.MarkAllSeen()
	}

	t := textForUI(c, m)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	tasks := st.List()
	enabledCount := 0
	for _, item := range tasks {
		if item.Enabled {
			enabledCount++
		}
	}

	creating := p.creatingNew

	ui.Column(c.Key("scheduled-page")).Fill().MinWidth(0).MinHeight(0).Background(pal.Shell).Children(func() {
		// 1. 页面顶栏：时钟图标 + 标题/数量摘要 + 「新建定时任务」主动作按钮。
		ui.Row(c.Key("scheduled-page-header")).FillWidth().Shrink(0).
			Padding(theme.Space12, theme.Space20, theme.Space12, theme.Space20).
			AlignItems(ui.Center).Gap(theme.Space10).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Icon(c, icons.Clock).Size(18, 18).TextColor(pal.InkMuted).Shrink(0)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Text(c, t.PageTitle).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).
						TextColor(pal.Ink).SingleLine()
					ui.Text(c, formatPageSummary(t, len(tasks), enabledCount)).
						FontSize(theme.FontCaption).TextColor(pal.InkMuted).SingleLine()
				})
			})
			action.Button(c, pal, action.ButtonSpec{
				Key:      "scheduled-new-task-btn",
				Label:    t.NewTaskBtn,
				Icon:     icons.Plus,
				Tone:     action.TonePrimary,
				Size:     action.SizeMD,
				Disabled: creating,
				OnClick: func() {
					p.beginNewTaskDraft()
					c.Invalidate()
				},
			})
		})

		// 2. 空态（无任务且未展开新建草稿）。
		if len(tasks) == 0 && !creating {
			feedback.EmptyState(c, pal, feedback.EmptySpec{
				Key:      "scheduled-empty-state",
				Icon:     icons.Clock,
				Title:    t.EmptyTitle,
				Subtitle: t.EmptySubtitle,
				Actions: func() {
					action.Button(c, pal, action.ButtonSpec{
						Key:   "scheduled-empty-new-btn",
						Label: t.NewTaskBtn,
						Icon:  icons.Plus,
						Tone:  action.TonePrimary,
						Size:  action.SizeMD,
						OnClick: func() {
							p.beginNewTaskDraft()
							c.Invalidate()
						},
					})
				},
			})
			return
		}

		// 3. 可滚动任务卡片列表（接入全站统一 macOS 原生滚动物理与 Overlay 滚动块）。
		layout.NativeScroll(c, pal, "scheduled-page-scroll", &p.pageScroll, layout.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    6,
			BottomInset: 6,
		}, func() {
			ui.Column(c.Key("scheduled-page-body")).FillWidth().MaxWidth(860).
				Padding(theme.Space16, theme.Space20, theme.Space24, theme.Space20).
				Gap(theme.Space12).Children(func() {
				if creating {
					p.buildNewTaskCard(c, pal, t, reduced)
				}
				now := p.now()
				for _, item := range tasks {
					p.buildTaskCard(c, pal, t, item, now, reduced)
				}
			})
		})
	})
}

// --- 内部运行态与宿主交互辅助 ---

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

func (p *Plugin) requestRepaint() {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.RequestRepaint()
		return
	}
	if p.app != nil && p.app.RT.HasDispatch() {
		p.app.RT.Dispatch(func() {})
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
			p.notifyToast(t.ToastRunStarted+task.Name, false)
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
