// session_load.go 负责 SQLite 会话历史异步水合、工作区索引预热与排队消息合并对账。
package sessionctl

import (
	"cmp"
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	chatfilelink "plume/internal/app/chat/filelink"
	chattools "plume/internal/app/chat/tools"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

// sessionWorkspaceIndexPrewarmBudget 限制冷打开会话时等待首份工作区文件索引的最长预算，
// 常规项目可在读库并发期间数毫秒内完成并实现首帧文件图标零抖动，超大仓库超时后直接上屏并由后台增量补齐。
const sessionWorkspaceIndexPrewarmBudget = 250 * time.Millisecond

func waitWorkspaceIndexPrewarm(done <-chan struct{}, budget time.Duration) {
	if done == nil {
		return
	}
	select {
	case <-done:
		return
	default:
	}
	if budget <= 0 {
		return
	}
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// ShowSession 准备好要显示的会话：新对话重播欢迎页，没打开过的会话去会话库里读记录与排队消息。
func (s *Controller) ShowSession(sessionID string) {
	a := s.App
	if sessionID == "" {
		a.Composer.WelcomeShown++
		a.Composer.WelcomeScroll = nil
		active := a.ActivePane().EnsureComposer()
		active.PendingFocus = true
		active.ComposerSignals().BumpDraft()
		a.BumpChatBanner()
		if draft := a.DraftView(); draft != nil {
			a.ViewSignal("", draft).BumpLifecycle()
		}
		return
	}
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		return
	}
	view, created := a.EnsureSessionView(sessionID)
	if !created || view == nil {
		return
	}
	view.Loading = true
	gate := &sessionLoadGate{view: view, done: make(chan struct{})}
	if prev, loaded := s.loadGates.Swap(sessionID, gate); loaded {
		prev.(*sessionLoadGate).finish(errors.New("session load superseded"))
	}
	a.AgentRuntime.Workflow.EnsureInit()
	startPlanRev := a.AgentRuntime.Workflow.PlanModeRev[sessionID]
	startPermEntry, _ := a.AgentRuntime.Workflow.SessionPerm(sessionID)
	startPermRev := startPermEntry.Rev
	startDeliveryRev := a.AgentRuntime.Workflow.Delivery.Revision
	cwd := a.SessionCWD(sessionID)
	fileChangesMgr := a.AgentRuntime.Workflow.FileChanges
	if fileChangesMgr == nil && a.RT.Data != nil {
		fileChangesMgr = a.RT.Data.FileChanges
	}
	rt, store := a.RT, a.RT.Data.Store
	rt.Spawn(func() {
		// 与 SQLite 读盘和交付摘要采集并行预热工作区路径索引，避免首帧缺文件图标与代码短链触发二次重排抖动。
		var indexDone <-chan struct{}
		if cwd != "" {
			indexDone = chatfilelink.MarkdownWorkspaceIndexes.StartRootPrewarm(cwd)
		}
		// 重开会话前先执行幂等对账：清理已落盘的残留队列项，并将引擎已受理但未落盘的插话按原锚点补存回 records。
		reconcileRes, recErr := store.ReconcileAcceptedQueue(context.Background(), sessionID)
		if recErr != nil {
			log.Printf("plume: 对账恢复会话 %s 已受理插话失败: %v", sessionID, recErr)
		}
		records, err := store.Records(context.Background(), sessionID)
		var queue []session.QueueItem
		var ctxRec session.ContextRecord
		permRead := false
		var prewarmed *statewf.PrewarmedDelivery
		if err == nil {
			var qErr, cErr error
			queue, qErr = store.ListQueue(context.Background(), sessionID)
			if qErr != nil {
				log.Printf("plume: 读取会话 %s 排队记录失败: %v", sessionID, qErr)
			}
			queue = filterPersistedQueueItems(records, queue)
			ctxRec, cErr = store.ContextStrict(context.Background(), sessionID)
			if cErr != nil {
				log.Printf("plume: 读取会话 %s 上下文记录失败: %v", sessionID, cErr)
			}
			permRead = cErr == nil
			// 在同一后台加载协程里顺带采集最末已结算回合的交付摘要，避免对话流挂载首帧才二次异步读盘引发 0→44px 迟到上顶。
			if fileChangesMgr != nil && len(records) > 0 {
				if refs := sessionops.LastSettledDeliveryRefsFromRecords(records); len(refs) > 0 {
					if contentKey, sig := statewf.DeliverySignature(sessionID, cwd, startDeliveryRev, refs); contentKey != "" {
						prewarmed = &statewf.PrewarmedDelivery{
							SessionID:  sessionID,
							ContentKey: contentKey,
							Signature:  sig,
							Summary:    fileChangesMgr.CollectTurnSummary(sessionID, cwd, refs),
						}
					}
				}
			}
			waitWorkspaceIndexPrewarm(indexDone, sessionWorkspaceIndexPrewarmBudget)
		}
		rt.Dispatch(func() {
			if view.Disposed || a.Views[sessionID] != view {
				s.finishLoadGate(sessionID, gate, errors.New("session view disposed during load"))
				return
			}
			if recErr != nil && reconcileRes.Pending > 0 {
				a.PushToast(ui.Toast{Title: locales.AppSteerPersistFailedToast(recErr.Error()), Type: "error"})
			}
			if err == nil && prewarmed != nil {
				a.AgentRuntime.Workflow.EnsureInit()
				a.AgentRuntime.Workflow.Delivery.StorePrewarmed(prewarmed.SessionID, prewarmed.ContentKey, prewarmed.Signature, prewarmed.Summary)
			}
			// 权限在后台读、在这里（主线程）才更新投影并求值；上下文读不出来时不更新，
			// 因为空记录不等于“没设过”，要留给求值侧按摘要或请求批准处理。
			permChanged := permRead && s.hydrateLoadedPermission(sessionID, view, startPermRev, ctxRec.PermissionMode)
			s.applyLoadedSession(sessionID, view, startPlanRev, records, queue, ctxRec, err)
			if permChanged && s.OnSessionPermissionLoaded != nil {
				s.OnSessionPermissionLoaded(sessionID)
			}
			s.finishLoadGate(sessionID, gate, err)
		})
	})
}

type sessionLoadGate struct {
	view *state.SessionView
	done chan struct{}
	once sync.Once
	err  error
}

func (g *sessionLoadGate) finish(err error) {
	if g == nil {
		return
	}
	g.once.Do(func() {
		g.err = err
		close(g.done)
	})
}

func (s *Controller) finishLoadGate(sessionID string, gate *sessionLoadGate, err error) {
	if gate == nil {
		return
	}
	gate.finish(err)
	if s != nil {
		s.loadGates.CompareAndDelete(sessionID, gate)
	}
}

// EnsureSessionLoaded 供后台协作/插件入口在向存量会话发轮或直投前，无锁触发并等待 SQLite 历史水合完成；
// 防止跳过 ShowSession 直接 EnsureSessionView 抢占空壳视图或在 Loading 期间塞入消息导致历史隐身或乱序。
func (s *Controller) EnsureSessionLoaded(ctx context.Context, sessionID string) error {
	if s == nil || s.App == nil || s.App.RT == nil || s.App.RT.Data == nil || s.App.RT.Data.Store == nil {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	ctx = cmp.Or(ctx, context.Background())
	var (
		waitGate     *sessionLoadGate
		immediateErr error
	)
	if !s.App.RT.CallUI(ctx, func() {
		a := s.App
		if a.SessionList.PendingDeletes[sid] {
			immediateErr = errors.New("session is pending deletion")
			return
		}
		v := a.Views[sid]
		if v == nil {
			// 即使持久化的 MessageCount 为 0，仍可能带有 SQLite 排队消息或上下文模式记录，须经 ShowSession 完成完整水合。
			s.ShowSession(sid)
			v = a.Views[sid]
		}
		if v == nil {
			immediateErr = errors.New("session view unavailable")
			return
		}
		if v.Disposed {
			immediateErr = errors.New("session view disposed")
			return
		}
		if !v.Loading {
			return
		}
		if raw, ok := s.loadGates.Load(sid); ok {
			if g := raw.(*sessionLoadGate); g != nil && g.view == v {
				waitGate = g
				return
			}
		}
		immediateErr = errors.New("target session is busy and cannot accept message")
	}) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("ui dispatch unavailable")
	}
	if immediateErr != nil || waitGate == nil {
		return immediateErr
	}
	select {
	case <-waitGate.done:
		return waitGate.err
	case <-ctx.Done():
		return ctx.Err()
	case <-s.App.RT.LifeCtx.Done():
		return errors.New("runtime closed")
	}
}

// hydrateLoadedPermission 在主线程用刚读到的会话权限更新内存投影，返回读到的值是否和加载前按摘要求值的不同。
// 不同说明正在跑的子会话此前跟随的是旧值，调用方要让它们同步一次。
func (s *Controller) hydrateLoadedPermission(sessionID string, view *state.SessionView, startRev uint64, stored string) bool {
	a := s.App
	if view == nil || view.Disposed || a.Views[sessionID] != view {
		return false
	}
	before, beforeKnown := sessionops.SessionOwnPermission(a, sessionID)
	entry, ok := a.AgentRuntime.Workflow.HydrateSessionPerm(sessionID, approval.PermissionMode(stored), startRev)
	return ok && (!beforeKnown || before != entry.Choice)
}

func (s *Controller) applyLoadedSession(
	sessionID string,
	view *state.SessionView,
	startPlanRev uint64,
	records []session.Record,
	queue []session.QueueItem,
	ctxRec session.ContextRecord,
	err error,
) {
	a := s.App
	// 先校验当前映射仍指向发起加载的同一视图指针，防止过期回包改动加载态、误弹错误或误摘新视图。
	if view == nil || a.Views[sessionID] != view {
		return
	}
	view.Loading = false
	if view.Disposed {
		return
	}
	if err != nil {
		view.Disposed = true
		a.DetachSessionView(sessionID, view)
		a.SetErrorText(err.Error())
		a.BumpChatBanner()
		a.ViewSignal(sessionID, view).BumpLifecycle()
		return
	}
	view.CompactionRuns = ctxRec.Runs
	view.ContextEstimate = ctxRec.Estimate
	a.AgentRuntime.Workflow.EnsureInit()
	if a.AgentRuntime.Workflow.PlanModeRev[sessionID] == startPlanRev {
		a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = ctxRec.PlanMode
		if a.RT != nil && a.RT.Agent != nil {
			a.RT.Agent.SetLivePlanMode(sessionID, ctxRec.PlanMode)
		}
		a.AgentRuntime.Workflow.BumpPlanModeRev()
	}
	if ctxRec.DismissedChoiceCard != "" {
		a.AgentRuntime.Workflow.ChoiceDismissed[sessionID] = ctxRec.DismissedChoiceCard
	}
	if ctxRec.Stop != nil && ctxRec.Stop.Reason != "" && ctxRec.Stop.Reason != session.StopReasonDone {
		cp := *ctxRec.Stop
		view.LastStop = &cp
	} else {
		view.LastStop = nil
	}
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if rec.Message.Synthetic && rec.Delivery == nil && rec.Peer == nil {
			continue
		}
		if rec.Message.IsToolResultOnly() {
			if n := len(view.Messages); n > 0 {
				for _, rb := range rec.Message.ToolResults() {
					if len(rb.Images) > 0 {
						view.Messages[n-1].ToolImages = append(view.Messages[n-1].ToolImages, rb.Images...)
					}
				}
			}
			continue
		}
		m := sessionops.StoredMessage(a, rec)
		if len(m.ToolCalls) > 0 && i+1 < len(records) && records[i+1].Message.IsToolResultOnly() {
			resByID := map[string]llm.Content{}
			for _, rb := range records[i+1].Message.ToolResults() {
				resByID[rb.ToolUseID] = rb
				if len(rb.Images) > 0 {
					m.ToolImages = append(m.ToolImages, rb.Images...)
				}
			}
			for _, tc := range m.ToolCalls {
				if rb, ok := resByID[tc.Id]; ok {
					tc.ApplyResolvedIdentity(rb.ResolvedName, rb.ResolvedInput)
					tc.Summary = rb.Summary
					tc.Result = rb.Result
					tc.IsError = rb.IsError
					tc.Status = rb.Status
					tc.DurationMs = rb.DurationMs
					tc.DiffPath = rb.DiffPath
					tc.DiffOld = rb.DiffOld
					tc.DiffNew = rb.DiffNew
					tc.Changes = rb.Changes
					tc.Details = rb.Details
					tc.AnsweredBy = rb.AnsweredBy
					if records[i+1].AnsweredBy != "" {
						tc.AnsweredBy = records[i+1].AnsweredBy
					}
					if rb.DiffPath != "" && (rb.DiffOld != "" || rb.DiffNew != "") {
						tc.DiffAdded, tc.DiffRemoved = chattools.ComputeDiffCounts(rb.DiffOld, rb.DiffNew)
					}
				}
				sessionops.RecordTouchedFile(view, a.SessionCWD(sessionID), tc.Name, tc.Input, tc.DiffPath)
			}
			i++
		}
		view.Messages = append(view.Messages, m)
	}
	view.RebuildEnvProjection()
	view.Queue = mergeLoadedQueue(queue, view.Queue)
	// 因为磁盘队列已合并覆盖到视图内存队列，所以递增 QueueOpGen 防止加载期间的旧写败回读覆写合并结果。
	view.QueueOpGen++
	if view.LastStop == nil && len(view.Messages) > 0 {
		last := view.Messages[len(view.Messages)-1]
		if !last.Mine && !last.Stopped && last.Failed == "" {
			for _, tc := range last.ToolCalls {
				if tc.Summary == "" && tc.Result == "" && !tc.IsError && tc.Status == "" {
					view.LastStop = &session.TurnStop{Reason: session.StopReasonInterrupted}
					break
				}
			}
		}
	}
	if len(a.SessionWindows) > 0 {
		deskwin.NotifyPopoutWindowsWithHost(a, s.DeskWin)
	}
	a.EvictColdSessionViews(state.MaxColdSessionViews)
	a.ViewSignal(sessionID, view).BumpLifecycle()
	notifySessionNavDomains(a)
	if s.OnSessionLoaded != nil {
		s.OnSessionLoaded(sessionID)
	}
}

// filterPersistedQueueItems 过滤已落盘到 records 的残留队列项，防止删队列持续失败时在重开会话后复活重发。
func filterPersistedQueueItems(records []session.Record, queue []session.QueueItem) []session.QueueItem {
	if len(records) == 0 || len(queue) == 0 {
		return queue
	}
	persistedIDs := make(map[string]bool, len(records))
	for _, r := range records {
		if r.ClientID != "" {
			persistedIDs[r.ClientID] = true
		}
	}
	if len(persistedIDs) == 0 {
		return queue
	}
	out := make([]session.QueueItem, 0, len(queue))
	for _, it := range queue {
		if it.ID != "" && persistedIDs[it.ID] {
			continue
		}
		out = append(out, it)
	}
	return out
}

// mergeLoadedQueue 合并磁盘队列快照与加载期间主线程新追加的队列项（按 ID 去重保序），避免旧快照擦掉或重复并发入队项。
func mergeLoadedQueue(diskQueue, liveQueue []session.QueueItem) []session.QueueItem {
	if len(liveQueue) == 0 {
		return diskQueue
	}
	seen := make(map[string]bool, len(diskQueue)+len(liveQueue))
	merged := make([]session.QueueItem, 0, len(diskQueue)+len(liveQueue))
	for _, it := range diskQueue {
		if it.ID != "" {
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
		}
		merged = append(merged, it)
	}
	for _, it := range liveQueue {
		if it.ID != "" && seen[it.ID] {
			continue
		}
		if it.ID != "" {
			seen[it.ID] = true
		}
		merged = append(merged, it)
	}
	return merged
}
