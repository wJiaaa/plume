// scheduled_lifecycle_test.go 回归验证定时任务插件停机防 AB-BA 死锁、activeRunCtx 已取消语义与快失败状态不回滚。
package scheduled

import (
	"context"
	"sync"
	"testing"
	"time"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	domain "plume/internal/plugin/builtin/scheduled"
)

func TestScheduledDeactivateDoesNotDeadlockWhenUIDispatchBlocks(t *testing.T) {
	h := newUIHarness(t)

	// 模拟 UI 主线程正被 Deactivate 占用：a.Update 异步入队，但主线程在 Deactivate 返回前无法执行回调。
	uiBlocked := make(chan struct{})
	h.app.RT.BindDispatch(func(fn func()) {
		go func() {
			<-uiBlocked
			fn()
		}()
	})
	defer close(uiBlocked)

	created, err := h.plugin.Store().Create(domain.Task{
		Name:            "Blocked check",
		Prompt:          "ping",
		ProjectID:       "proj-alpha",
		CWD:             h.alphaDir,
		Kind:            domain.ScheduleInterval,
		IntervalMinutes: 15,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := h.plugin.Store().RecordRunStarted(created.ID, "sess-blocked", h.clock.Now()); err != nil {
		t.Fatalf("record run started: %v", err)
	}

	// 启动 IsSessionRunning（阻塞在 Dispatch），随后立刻从模拟 UI 线程调用 Deactivate。
	host := schedHost{p: h.plugin, runCtx: h.plugin.activeRunCtx()}
	checkDone := make(chan bool, 1)
	go func() {
		checkDone <- host.IsSessionRunning(nil, "sess-blocked")
	}()

	deactCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := h.plugin.Deactivate(deactCtx); err != nil {
		t.Fatalf("deactivate failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Fatalf("Deactivate took too long (%v), suspected deadlock", elapsed)
	}
	select {
	case running := <-checkDone:
		if running {
			t.Fatalf("expected IsSessionRunning to return false on shutdown")
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatalf("IsSessionRunning did not unblock after Deactivate")
	}
	if h.plugin.activeRunCtx().Err() == nil {
		t.Fatalf("expected activeRunCtx to be already canceled after Deactivate")
	}
}

func TestScheduledFastFailPreservesFailedStatus(t *testing.T) {
	h := newUIHarness(t)
	var (
		mu              sync.Mutex
		sawRunningAtRun bool
	)
	// StartTurn 同步立刻派发 EventTurnFinished(failed)，模拟同步快失败。
	h.plugin.shellHost.StartTurn = func(view *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ ...llm.FileAttachment) {
		if got, ok := h.plugin.Store().Get(h.plugin.Store().List()[0].ID); ok {
			mu.Lock()
			sawRunningAtRun = got.LastSessionID == view.Id && got.LastStatus == domain.StatusRunning
			mu.Unlock()
		}
		h.reg.PublishEvent(stateplugins.SessionEvent{
			Kind:      stateplugins.EventTurnFinished,
			SessionID: view.Id,
			Outcome:   "failed",
			Metadata:  map[string]string{"error": "fast fail boom"},
		})
	}

	created, err := h.plugin.Store().Create(domain.Task{
		Name:            "Fast fail task",
		Prompt:          "fail immediately",
		ProjectID:       "proj-alpha",
		CWD:             h.alphaDir,
		Kind:            domain.ScheduleInterval,
		IntervalMinutes: 30,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	got, err := h.plugin.RunNow(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("RunNow failed: %v", err)
	}
	mu.Lock()
	wasRunning := sawRunningAtRun
	mu.Unlock()
	if !wasRunning {
		t.Fatalf("expected RecordRunStarted to persist before StartTurn fires")
	}
	if got.LastStatus != domain.StatusFailed {
		t.Fatalf("expected fast-failed task to stay StatusFailed, got %q", got.LastStatus)
	}
	if got.LastError != "fast fail boom" {
		t.Fatalf("expected fast-fail error preserved, got %q", got.LastError)
	}
}

func TestScheduledRequestRepaintRespectsAsyncUIAndShutdown(t *testing.T) {
	h := newUIHarness(t)
	h.plugin.ensureUISignals()
	pluginsSig := h.app.Signals.Signal(kit.DomainPlugins)
	baseUI := h.plugin.uiRev.Peek()
	baseDomain := pluginsSig.Peek()

	// 1. 生产异步启动期（未 BindDispatch，HasDispatch()==false）：后台 requestRepaint 必须进入 PostUI 启动缓冲，绝不越界直写 UI 信号。
	h.app.RT.ExpectAsyncDispatch()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.plugin.requestRepaint()
	}()
	<-done
	if got := h.plugin.uiRev.Peek(); got != baseUI {
		t.Fatalf("expected startup async requestRepaint buffered instead of mutating uiRev inline: got=%d want=%d", got, baseUI)
	}
	if got := pluginsSig.Peek(); got != baseDomain {
		t.Fatalf("expected startup async requestRepaint buffered instead of mutating DomainPlugins inline: got=%d want=%d", got, baseDomain)
	}

	// 2. 窗口就绪绑定主线程调度器后，启动期缓冲的 notifyUI 按 FIFO 安全回放。
	h.app.RT.BindDispatch(func(fn func()) { fn() })
	if got := h.plugin.uiRev.Peek(); got != baseUI+1 {
		t.Fatalf("expected buffered requestRepaint flushed on BindDispatch: uiRev got=%d want=%d", got, baseUI+1)
	}
	if got := pluginsSig.Peek(); got != baseDomain+1 {
		t.Fatalf("expected buffered requestRepaint flushed on BindDispatch: DomainPlugins got=%d want=%d", got, baseDomain+1)
	}

	// 3. Runtime 关停后，后台 requestRepaint 必须安全丢弃，绝不回退为后台同步直调 notifyUI。
	h.app.RT.Close(time.Second, nil, nil)
	doneAfterClose := make(chan struct{})
	go func() {
		defer close(doneAfterClose)
		h.plugin.requestRepaint()
	}()
	<-doneAfterClose
	if got := h.plugin.uiRev.Peek(); got != baseUI+1 {
		t.Fatalf("expected post-close requestRepaint dropped: uiRev got=%d want=%d", got, baseUI+1)
	}
	if got := pluginsSig.Peek(); got != baseDomain+1 {
		t.Fatalf("expected post-close requestRepaint dropped: DomainPlugins got=%d want=%d", got, baseDomain+1)
	}
}
