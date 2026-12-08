// compact.go 负责手动 /compact（及 @compact）命令校验与后台异步压缩执行，及时更新转录压缩行与上下文多色估算。
package turnhost

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/plugin/harness"
)

// IsCompactCommandInput 判断输入是否为 `/compact` 或 `@compact` 压缩命令。
func IsCompactCommandInput(trimmed string) bool {
	if inv, ok := commands.ParseInvocation(trimmed); ok && inv.Trigger == '/' && inv.Name == "compact" {
		return true
	}
	_, ok := ParseAtCompactCommand(trimmed)
	return ok
}

// ParseAtCompactCommand 解析 `@compact [说明]` 快捷别名（与主窗/独立窗按钮校验共享唯一事实源）。
func ParseAtCompactCommand(trimmed string) (string, bool) {
	return commands.ParseAtCompactCommand(trimmed)
}

// ManualCompactDeps 汇集手动压缩所需的宿主视图、模型、Toast 路由与异步刷新回调。
type ManualCompactDeps struct {
	App            *state.App
	View           *state.SessionView
	Agent          *agent.Kernel
	Model          agent.Model
	WindowTokens   int
	Note           string
	HasAttachments bool
	ClearDraft     func()
	PushToast      func(ui.Toast)
	Update         func(func())
	CompactEngine  func(ctx context.Context, note string) (session.CompactionRun, *session.ContextEstimate, error)
}

// IdleCompactDeps 汇集会话回归空闲后触发热缓存 L1 自动分叉压缩所需的依赖。
type IdleCompactDeps struct {
	App          *state.App
	View         *state.SessionView
	Agent        *agent.Kernel
	Model        agent.Model
	WindowTokens int
	UsedTokens   int
	Update       func(func())
}

func emitCompactToast(d ManualCompactDeps, t ui.Toast) {
	if d.PushToast != nil {
		d.PushToast(t)
		return
	}
	if d.App != nil {
		d.App.PushToast(t)
	}
}

func latestReplySeqAndFinishedAt(msgs []*state.ChatMessage) (int, time.Time) {
	afterSeq := -1
	var lastReqAt time.Time
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if afterSeq < 0 {
			afterSeq = msg.Seq
		}
		if !msg.Mine && !msg.FinishedAt.IsZero() {
			lastReqAt = msg.FinishedAt
			break
		}
	}
	return afterSeq, lastReqAt
}

// ExecuteCompactForSession 按目标 sessionID 解析会话视图、模型与专属草稿附件上下文并启动手动压缩。
func ExecuteCompactForSession(
	a *state.App,
	h *Host,
	sessionID string,
	note string,
	createModel func(state.ComposerModel) agent.Model,
	clearDraft func(),
	pushToast func(ui.Toast),
) {
	ExecuteCompactForSessionWithEngine(a, h, sessionID, note, createModel, nil, clearDraft, pushToast)
}

// ExecuteCompactForSessionWithEngine 按目标 sessionID 解析会话视图、模型与专属草稿附件上下文并启动手动压缩；
// 若 buildEngineCompact 为当前会话模型返回非 nil 执行器，则分流至外部引擎原生压缩并跳过本地模型构建。
func ExecuteCompactForSessionWithEngine(
	a *state.App,
	h *Host,
	sessionID string,
	note string,
	createModel func(state.ComposerModel) agent.Model,
	buildEngineCompact func(sid string, mdl state.ComposerModel) func(ctx context.Context, note string) (session.CompactionRun, *session.ContextEstimate, error),
	clearDraft func(),
	pushToast func(ui.Toast),
) {
	if a == nil {
		return
	}
	view := sessionops.ResolveSessionView(a, sessionID)
	var turnModel agent.Model
	var compactEngine func(ctx context.Context, note string) (session.CompactionRun, *session.ContextEstimate, error)
	windowTokens := 128_000
	if view != nil && view.Id != "" {
		if mdl, ok := chatmodelmenu.ModelForSession(a, h.orEmpty().ModelMenu, view.Id); ok {
			if mdl.ContextTokens > 0 {
				windowTokens = mdl.ContextTokens
			}
			if buildEngineCompact != nil {
				compactEngine = buildEngineCompact(view.Id, mdl)
			}
			if compactEngine == nil && createModel != nil {
				turnModel = createModel(mdl)
			}
		}
	}
	hasAtt := view != nil && sessionops.SessionHasDraftAttachments(a, view.Id)
	RunManualCompaction(ManualCompactDeps{
		App:            a,
		View:           view,
		Agent:          a.RT.Agent,
		Model:          turnModel,
		WindowTokens:   windowTokens,
		Note:           note,
		HasAttachments: hasAtt,
		ClearDraft:     clearDraft,
		PushToast:      pushToast,
		Update:         a.RT.DispatchFn(),
		CompactEngine:  compactEngine,
	})
}

// RunManualCompaction 校验运行态、加载/截断/并发压缩互斥与附件/引文限制，并执行手动上下文压缩。
func RunManualCompaction(d ManualCompactDeps) bool {
	if d.App == nil || (d.Agent == nil && d.CompactEngine == nil) {
		return false
	}
	if d.View == nil || d.View.Id == "" {
		emitCompactToast(d, ui.Toast{Title: locales.CompactNothingToCompact()})
		return false
	}
	if d.View.Disposed || d.View.Loading || d.View.Truncating || d.View.Cancel != nil || d.View.Compacting {
		emitCompactToast(d, ui.Toast{Title: locales.CompactBusyError(), Type: "error"})
		return false
	}
	hasAtt := d.HasAttachments || sessionops.SessionHasDraftAttachments(d.App, d.View.Id)
	if hasAtt {
		emitCompactToast(d, ui.Toast{Title: locales.CompactHasAttachmentError(), Type: "error"})
		return false
	}
	if d.ClearDraft != nil {
		d.ClearDraft()
	}
	windowTokens := d.WindowTokens
	if windowTokens <= 0 {
		windowTokens = 128_000
	}
	sid := d.View.Id
	if d.Agent != nil {
		// 手动压缩先抢占取消任何在途后台空闲压缩，防止竞态冲突弹错。
		d.Agent.DeliveryBus().CancelIdle(sid)
	}
	runID := fmt.Sprintf("cmp-manual-%d", time.Now().UnixNano())
	afterSeq, lastReqAt := latestReplySeqAndFinishedAt(d.View.Messages)
	trimmedNote := strings.TrimSpace(d.Note)
	d.View.Compacting = true
	d.View.CompactionRuns = append(d.View.CompactionRuns, session.CompactionRun{
		ID:       runID,
		At:       time.Now().UnixMilli(),
		AfterSeq: afterSeq,
		Manual:   true,
		Note:     trimmedNote,
		Status:   "running",
	})
	deskwin.NotifyPopoutWindows(d.App)
	notifyDomains(d.App, kit.DomainChat, kit.DomainComposer)
	var parentCtx context.Context
	var store *session.Store
	if d.App.RT != nil {
		parentCtx = d.App.RT.LifeCtx
		store = d.App.RT.Store
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	compactEngine, agentRef, modelRef, rawNote := d.CompactEngine, d.Agent, d.Model, d.Note
	runWork := func() (bool, session.CompactionRun, *session.ContextEstimate, error) {
		if compactEngine == nil {
			res, err := harness.NewDefaultHarness(agentRef).Compact(parentCtx, modelRef, harness.CompactOptions{
				SessionID: sid, WindowTokens: windowTokens, Manual: true, Note: rawNote, LastReqAt: lastReqAt,
			})
			return res.Compacted, res.Run, res.Record.Estimate, err
		}
		return runEngineManualCompaction(parentCtx, store, sid, runID, afterSeq, rawNote, trimmedNote, compactEngine)
	}
	apply := func(compacted bool, run session.CompactionRun, est *session.ContextEstimate, err error) {
		finishManualCompaction(d, sid, runID, compacted, run, est, err)
	}
	if d.Update == nil {
		compacted, run, est, err := runWork()
		apply(compacted, run, est, err)
		return true
	}
	doneTurn := d.App.RT.TrackTurn()
	go func() {
		defer doneTurn()
		compacted, run, est, err := runWork()
		d.Update(func() { apply(compacted, run, est, err) })
	}()
	return true
}

func runEngineManualCompaction(parentCtx context.Context, store *session.Store, sid, runID string, afterSeq int, rawNote, trimmedNote string, compactEngine func(ctx context.Context, note string) (session.CompactionRun, *session.ContextEstimate, error)) (bool, session.CompactionRun, *session.ContextEstimate, error) {
	run, est, err := compactEngine(parentCtx, rawNote)
	if err != nil {
		return false, session.CompactionRun{}, nil, err
	}
	run.ID = cmp.Or(run.ID, runID)
	run.At = cmp.Or(run.At, time.Now().UnixMilli())
	if run.AfterSeq < 0 || (run.AfterSeq == 0 && afterSeq > 0) {
		run.AfterSeq = afterSeq
	}
	run.Manual = true
	run.Note = cmp.Or(run.Note, trimmedNote)
	run.Status = cmp.Or(run.Status, "done")
	run.Via = cmp.Or(run.Via, "engine")
	if est != nil {
		cp := *est
		cp.Compacted = true
		cp.At = cmp.Or(cp.At, run.At)
		est = &cp
	} else {
		est = &session.ContextEstimate{Compacted: true, At: run.At}
	}
	if store != nil && sid != "" {
		if saveErr := store.UpdateContext(context.WithoutCancel(parentCtx), sid, func(cur *session.ContextRecord) {
			cur.Runs = append(cur.Runs, run)
			if est.WindowTokens == 0 && cur.Estimate != nil && cur.Estimate.WindowTokens > 0 {
				est.WindowTokens = cur.Estimate.WindowTokens
			}
			cp := *est
			cur.Estimate = &cp
		}); saveErr != nil {
			return false, session.CompactionRun{}, nil, saveErr
		}
	}
	return true, run, est, nil
}

func finishManualCompaction(d ManualCompactDeps, sid, runID string, compacted bool, run session.CompactionRun, est *session.ContextEstimate, err error) {
	d.View.Compacting = false
	if d.View.Disposed || d.App.Views[sid] != d.View {
		return
	}
	filtered := d.View.CompactionRuns[:0]
	for _, r := range d.View.CompactionRuns {
		if r.ID != runID {
			filtered = append(filtered, r)
		}
	}
	d.View.CompactionRuns = filtered
	if err != nil {
		emitCompactToast(d, ui.Toast{Title: locales.CompactFailed(err.Error()), Type: "error"})
	} else if compacted {
		d.View.CompactionRuns = append(d.View.CompactionRuns, run)
		if est != nil {
			cp := *est
			d.View.ContextEstimate = &cp
		}
	} else {
		emitCompactToast(d, ui.Toast{Title: locales.CompactNothingToCompact()})
	}
	deskwin.NotifyPopoutWindows(d.App)
	notifyDomains(d.App, kit.DomainChat, kit.DomainComposer)
}

// ShouldScheduleIdleCompaction 判断指定窗口与已用 token 是否达到空闲热缓存预压水位（≥75% 有效输入）。
func ShouldScheduleIdleCompaction(windowTokens, usedTokens int) bool {
	if windowTokens <= 0 {
		windowTokens = 128_000
	}
	reserve := min(8_192, windowTokens/5)
	if windowTokens >= 128_000 {
		reserve = min(16_384, windowTokens/8)
	}
	effInput := max(4096, windowTokens-reserve)
	return usedTokens >= (effInput*3)/4
}

// ScheduleIdleCompaction 在会话回归空闲且上下文达到热缓存预压水位（≥75% 有效输入）时，
// 经 DeliveryBus.OnIdleOrDefer + AcquireIdleJob 启动可抢占的 L1 热缓存后台分叉压缩；遇用户开口即让位，失败静默撤回。
func ScheduleIdleCompaction(d IdleCompactDeps) bool {
	if d.App == nil || d.View == nil || d.View.Id == "" || d.View.Disposed || d.Agent == nil || d.Model == nil {
		return false
	}
	if d.View.Cancel != nil || d.View.Compacting || len(d.View.Queue) > 0 || len(d.View.Messages) <= 6 {
		return false
	}
	windowTokens := d.WindowTokens
	if windowTokens <= 0 {
		windowTokens = 128_000
	}
	if !ShouldScheduleIdleCompaction(windowTokens, d.UsedTokens) {
		return false
	}
	_, lastReqAt := latestReplySeqAndFinishedAt(d.View.Messages)
	if lastReqAt.IsZero() {
		return false
	}
	sid := d.View.Id
	parentCtx := d.App.RT.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	startIdle := func() {
		// 再次校验视图未进入运行/压缩/弃置状态，防 OnIdle 滞后回调竞态。
		if d.View.Disposed || d.View.Cancel != nil || d.View.Compacting || d.View.Truncating || len(d.View.Queue) > 0 || d.App.Views[sid] != d.View {
			return
		}
		jobCtx, release, ok := d.Agent.DeliveryBus().AcquireIdleJob(parentCtx, sid)
		if !ok {
			return
		}
		applyResult := func(compacted bool, run session.CompactionRun, est *session.ContextEstimate) {
			// 此处在 UI 主线程异步执行，后台 goroutine 退出时 defer release() 会 cancel jobCtx；
			// 抢占取消已在落库前及投递 Update 前严格拦截，因此此处仅做视图归属校验。
			if !compacted || d.View.Disposed || d.App.Views[sid] != d.View {
				return
			}
			upsertCompactionRun(d.View, run)
			if est != nil {
				cp := *est
				d.View.ContextEstimate = &cp
			}
			deskwin.NotifyPopoutWindows(d.App)
			notifyDomains(d.App, kit.DomainChat, kit.DomainComposer)
		}
		if d.Update == nil {
			defer release()
			res, err := harness.NewDefaultHarness(d.Agent).Compact(jobCtx, d.Model, harness.CompactOptions{
				SessionID: sid, WindowTokens: windowTokens, IdleOnly: true, LastReqAt: lastReqAt,
			})
			if err == nil {
				applyResult(res.Compacted, res.Run, res.Record.Estimate)
			}
			return
		}
		doneTurn := d.App.RT.TrackTurn()
		go func() {
			defer doneTurn()
			defer release()
			res, err := harness.NewDefaultHarness(d.Agent).Compact(jobCtx, d.Model, harness.CompactOptions{
				SessionID: sid, WindowTokens: windowTokens, IdleOnly: true, LastReqAt: lastReqAt,
			})
			if err != nil || !res.Compacted || jobCtx.Err() != nil {
				return
			}
			d.Update(func() { applyResult(res.Compacted, res.Run, res.Record.Estimate) })
		}()
	}
	// 已空闲时在主线程同步启动；若尚在运行态，则经 OnIdleOrDefer 延后并通过 d.Update 切回主线程，零共享状态零竞态。
	deferred := startIdle
	if d.Update != nil {
		deferred = func() { d.Update(startIdle) }
	}
	d.Agent.DeliveryBus().OnIdleOrDefer(sid, startIdle, deferred)
	return true
}
