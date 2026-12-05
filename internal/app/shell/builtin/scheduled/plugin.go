// Package scheduled 实现 plume.scheduled 定时任务内置插件的 L3 原生 MyGo UI、调度宿主适配与扩展槽贡献。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
//
// plugin.go 定义 Plugin 结构体、Manifest/Activate/Deactivate 生命周期、SessionEventSubscriber 与调度宿主桥接。
package scheduled

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/tokens/icons"
)

const scheduledPluginPriority = 50

var (
	_ stateplugins.BuiltinPlugin            = (*Plugin)(nil)
	_ stateplugins.Prioritized              = (*Plugin)(nil)
	_ stateplugins.RailPageContributor      = (*Plugin)(nil)
	_ stateplugins.ComposerAboveContributor = (*Plugin)(nil)
	_ stateplugins.NotificationContributor  = (*Plugin)(nil)
	_ stateplugins.CommandContributor       = (*Plugin)(nil)
	_ stateplugins.SettingsContributor      = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber   = (*Plugin)(nil)
)

// Plugin 是 plume.scheduled 定时任务内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app       *state.App
	shellHost *Host

	mu              sync.RWMutex
	host            stateplugins.HostContext
	store           *domain.Store
	scheduler       *domain.Scheduler
	schedCtx        context.Context
	schedCancel     context.CancelFunc
	schedOpts       domain.Options
	runningSessions map[string]bool
	onOpenRailPage  func(pageID string)
	enabled         atomic.Bool

	pageScroll  ui.ScrollState
	creatingNew bool
	newDraft    *taskCardDraft
	drafts      map[string]*taskCardDraft
}

// New 构造绑定指定应用状态内核的定时任务内置插件实例。
func New(a *state.App, h *Host) *Plugin {
	return &Plugin{
		app:             a,
		shellHost:       h.orEmpty(),
		runningSessions: map[string]bool{},
		drafts:          map[string]*taskCardDraft{},
	}
}

// Manifest 声明 plume.scheduled 的保留 ID、双语展示文案、工作流分类、时钟图标与热停用元数据。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return textForMessages(m).PluginName },
		Desc:           func(m locales.Messages) string { return textForMessages(m).PluginDesc },
		Category:       stateplugins.CategoryWorkflow,
		Icon:           icons.Clock,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"rail.page", "composer.above", "notifications", "commands.cmdk", "settings"},
	}
}

// Priority 返回定时任务插件的确定性贡献派发优先级。
func (p *Plugin) Priority() int {
	return scheduledPluginPriority
}

// Activate 激活定时任务插件：加载原子存储并启动绑定宿主生命周期子 context 的后台调度器。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	dataDir := p.resolveDataDir(ctx)
	p.mu.RLock()
	opts := p.schedOpts
	p.mu.RUnlock()

	st, err := domain.NewStoreWithClock(dataDir, opts.Clock)
	if err != nil {
		return err
	}

	baseCtx := context.Background()
	if ctx != nil && ctx.Context() != nil {
		baseCtx = ctx.Context()
	} else if p.app != nil && p.app.RT.LifeCtx != nil {
		baseCtx = p.app.RT.LifeCtx
	}
	runCtx, cancel := context.WithCancel(baseCtx)
	sched := domain.NewScheduler(st, schedHost{p: p, runCtx: runCtx}, opts)

	p.mu.Lock()
	oldSched := p.scheduler
	oldCancel := p.schedCancel
	p.host = ctx
	p.store = st
	p.scheduler = sched
	p.schedCtx = runCtx
	p.schedCancel = cancel
	clear(p.runningSessions)
	p.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if oldSched != nil {
		oldSched.Stop()
	}

	p.enabled.Store(true)
	sched.Start(runCtx)
	if ctx != nil {
		ctx.RequestRepaint()
	}
	return nil
}

// Deactivate 热停用定时任务插件：取消调度器子 context、等待后台协程完全退出并清理临时编辑草稿。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)

	p.mu.Lock()
	sched := p.scheduler
	cancel := p.schedCancel
	host := p.host
	p.scheduler = nil
	p.schedCtx = nil
	p.schedCancel = nil
	p.host = nil
	clear(p.runningSessions)
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if sched != nil {
		sched.Stop()
	}

	p.creatingNew = false
	p.newDraft = nil
	clear(p.drafts)

	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// Store 返回当前插件持有的定时任务存储句柄（尚未 Activate 时惰性按 DataDir 加载）。
func (p *Plugin) Store() *domain.Store {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	st := p.store
	opts := p.schedOpts
	p.mu.RUnlock()
	if st != nil {
		return st
	}
	loaded, err := domain.NewStoreWithClock(p.resolveDataDir(nil), opts.Clock)
	if err != nil {
		return nil
	}
	p.mu.Lock()
	if p.store == nil {
		p.store = loaded
	}
	st = p.store
	p.mu.Unlock()
	return st
}

// Scheduler 返回当前活跃的后台调度器实例（未激活或已热停用时返回 nil）。
func (p *Plugin) Scheduler() *domain.Scheduler {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.scheduler
}

// UnseenFailureCount 返回当前未查看失败的定时任务数（插件停用时为 0）。
func (p *Plugin) UnseenFailureCount() int {
	if p == nil || !p.enabled.Load() {
		return 0
	}
	return p.Store().UnseenFailureCount()
}

// RunNow 立即手动触发指定定时任务一次（遵守上次会话未闲不叠跑守卫）。
func (p *Plugin) RunNow(ctx context.Context, taskID string) (domain.Task, error) {
	sched := p.Scheduler()
	if sched == nil || !p.enabled.Load() {
		return domain.Task{}, domain.ErrHostUnavailable
	}
	return sched.RunNow(ctx, taskID)
}

// CheckDueNow 立即扫描并触发全部已到期的启用定时任务。
func (p *Plugin) CheckDueNow(ctx context.Context) int {
	sched := p.Scheduler()
	if sched == nil || !p.enabled.Load() {
		return 0
	}
	return sched.CheckDue(ctx)
}

// --- SessionEventSubscriber ---

// OnSessionEvent 订阅会话轮次开始/结束与会话删除事件，驱动任务状态与失效会话引用清理。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() || strings.TrimSpace(ev.SessionID) == "" {
		return
	}
	sid := strings.TrimSpace(ev.SessionID)
	switch ev.Kind {
	case stateplugins.EventTurnStarted:
		p.setSessionTrackedRunning(sid, true)
	case stateplugins.EventTurnFinished:
		p.setSessionTrackedRunning(sid, false)
		sched := p.Scheduler()
		if sched == nil {
			return
		}
		failed := strings.EqualFold(strings.TrimSpace(ev.Outcome), "failed")
		errMsg := ""
		if failed {
			errMsg = p.extractTurnError(ev)
		}
		_, _, _ = sched.OnTurnFinished(sid, failed, errMsg)
	case stateplugins.EventSessionDeleted:
		p.setSessionTrackedRunning(sid, false)
		if sched := p.Scheduler(); sched != nil {
			_, _ = sched.OnSessionDeleted(sid)
		}
	}
}

// --- domain.Host 适配 ---

type schedHost struct {
	p      *Plugin
	runCtx context.Context
}

func (h schedHost) IsSessionRunning(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || h.p == nil {
		return false
	}
	if h.p.isSessionTrackedRunning(sid) {
		return true
	}
	a := h.p.app
	if a == nil {
		return false
	}
	// 必须使用创建该调度器时绑定的 runCtx，避免 Deactivate 先清 p.schedCtx 再等 Stop 引发互等死锁。
	ctx := h.runCtx
	if ctx == nil {
		ctx = h.p.activeRunCtx()
	}
	var running bool
	if !a.RT.CallUI(ctx, func() {
		running = h.p.isSessionBusyOnUI(a, sid)
	}) {
		return false
	}
	return running
}

func (h schedHost) LaunchTask(ctx context.Context, task domain.Task) (string, error) {
	if h.p == nil || h.p.app == nil || h.p.app.RT.Store == nil {
		return "", domain.ErrHostUnavailable
	}
	a := h.p.app
	if ctx == nil {
		ctx = context.Background()
	}

	// 1. 在 UI 线程读取项目路径与可用模型（避免跨 goroutine 竞态读取 App 字段）。
	var (
		projectID string
		cwd       string
		model     state.ComposerModel
		hasModel  bool
		hasTurnFn bool
	)
	if !a.RT.CallUI(ctx, func() {
		projectID, cwd = resolveTaskWorkspace(a, task.ProjectID, task.CWD)
		model, hasModel = resolveScheduledModel(a)
		hasTurnFn = h.p.shellHost.StartTurn != nil
	}) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "", domain.ErrHostUnavailable
	}
	if hasTurnFn && !hasModel {
		return "", errors.New("no available model configured")
	}

	// 2. 通过 Store.CreateWithOptions 在绑定项目/目录下创建全新顶层会话。
	sum, err := a.RT.Store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID:   projectID,
		CWD:         cwd,
		Title:       task.Name,
		TitleEdited: true,
		Model:       model.Id,
	})
	if err != nil {
		return "", fmt.Errorf("create scheduled session: %w", err)
	}

	// 3. 记录本轮来源为 CauseRuntime，防止定时任务自发链式开会话提权。
	if a.RT.TurnCauses != nil {
		a.RT.TurnCauses.SetCause(sum.ID, delivery.TurnCause{
			By:       delivery.CauseRuntime,
			SourceID: task.ID,
			PluginID: domain.PluginID,
		})
	}

	// 4. 在 UI 线程挂载视图并经 Host.StartTurn 发出任务提示词。
	var startErr error
	if !a.RT.CallUI(ctx, func() {
		if ctx.Err() != nil {
			startErr = ctx.Err()
			return
		}
		if a.Views == nil {
			a.Views = map[string]*state.SessionView{}
		}
		view := a.Views[sum.ID]
		if view == nil {
			view = &state.SessionView{
				Id:            sum.ID,
				GroupExpanded: map[string]bool{},
				QnavHovered:   -1,
			}
			a.Views[sum.ID] = view
		}
		upsertSessionSummary(a, sum)
		if h.p.shellHost.StartTurn != nil {
			h.p.shellHost.StartTurn(view, task.Prompt, nil, false, model)
		}
	}) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "", domain.ErrHostUnavailable
	}
	if startErr != nil {
		return "", startErr
	}
	return sum.ID, nil
}

func (h schedHost) OnStateChanged() {
	if h.p != nil {
		h.p.requestRepaint()
	}
}
