// host.go 实现 scheduled.Plugin 面向 domain.Scheduler 的 Host 宿主适配（运行态检测、会话启动与重绘回调）。
package scheduled

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	domain "plume/internal/plugin/builtin/scheduled"
)

type schedHost struct {
	p *Plugin
}

func (h schedHost) IsSessionRunning(ctx context.Context, sessionID string) bool {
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
	if ctx == nil {
		ctx = h.p.activeRunCtx()
	}
	var running bool
	done := make(chan struct{})
	h.p.dispatchUI(func() {
		running = h.p.isSessionBusyOnUI(a, sid)
		close(done)
	})
	select {
	case <-done:
		return running
	case <-ctx.Done():
		return false
	case <-h.p.activeRunCtx().Done():
		return false
	}
}

func (h schedHost) LaunchTask(ctx context.Context, task domain.Task) (string, error) {
	if h.p == nil || h.p.app == nil || h.p.app.Store == nil {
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
	prepDone := make(chan struct{})
	h.p.dispatchUI(func() {
		projectID, cwd = resolveTaskWorkspace(a, task.ProjectID, task.CWD)
		model, hasModel = resolveScheduledModel(a)
		hasTurnFn = a.Bus.StartTurn != nil
		close(prepDone)
	})
	select {
	case <-prepDone:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if hasTurnFn && !hasModel {
		return "", errors.New("no available model configured")
	}

	// 2. 通过 Store.CreateWithOptions 在绑定项目/目录下创建全新顶层会话。
	sum, err := a.Store.CreateWithOptions(ctx, session.CreateOptions{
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
	a.AgentRuntime.EnsureCollabRuntime()
	if a.AgentRuntime.TurnCauses != nil {
		a.AgentRuntime.TurnCauses.SetCause(sum.ID, delivery.TurnCause{
			By:       delivery.CauseRuntime,
			SourceID: task.ID,
			PluginID: domain.PluginID,
		})
	}

	// 4. 启动 Turn 前先落盘 RecordRunStarted（消除快失败竞态与落盘失败 15s 雪崩），失败则回收孤儿会话。
	if st := h.p.Store(); st != nil {
		if _, recErr := st.RecordRunStarted(task.ID, sum.ID, h.p.now()); recErr != nil {
			_ = a.Store.Delete(context.WithoutCancel(ctx), sum.ID)
			return "", fmt.Errorf("record scheduled run start: %w", recErr)
		}
	}
	startDone := make(chan error, 1)
	// launchState 原子状态机（0=pending, 1=committed, 2=aborted）彻底消除取消与 StartTurn 间的 TOCTOU。
	var launchState atomic.Int32
	rollbackRun := func() {
		bg := context.WithoutCancel(ctx)
		_ = a.Store.Delete(bg, sum.ID)
		if st := h.p.Store(); st != nil {
			_, _ = st.ClearSessionRef(sum.ID)
		}
	}
	h.p.dispatchUI(func() {
		if ctx.Err() != nil || !launchState.CompareAndSwap(0, 1) {
			startDone <- context.Canceled
			return
		}
		if a.Views == nil {
			a.Views = map[string]*state.SessionView{}
		}
		view := a.Views[sum.ID]
		if view == nil {
			view = &state.SessionView{Id: sum.ID, GroupExpanded: map[string]bool{}, QnavHovered: -1}
			a.Views[sum.ID] = view
		}
		upsertSessionSummary(a, sum)
		if a.Bus.StartTurn != nil {
			a.Bus.StartTurn(view, task.Prompt, nil, false, model)
		}
		startDone <- nil
	})
	select {
	case err := <-startDone:
		if err != nil {
			if launchState.CompareAndSwap(0, 2) || launchState.Load() != 1 {
				rollbackRun()
			}
			return "", err
		}
		return sum.ID, nil
	case <-ctx.Done():
		if launchState.CompareAndSwap(0, 2) {
			rollbackRun()
			return "", ctx.Err()
		}
		// UI 线程已原子提交（0->1），等待 StartTurn 完成返回会话 ID，绝不删除活跃 Turn 的会话。
		<-startDone
		return sum.ID, nil
	}
}

func (h schedHost) OnStateChanged() {
	if h.p != nil {
		h.p.requestRepaint()
	}
}
