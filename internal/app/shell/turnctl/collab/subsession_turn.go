// subsession_turn.go 实现子会话启动/续跑（含 BeginResume）、受控非人类插话、事件驱动等待、汇报提取与严格模型解析。
package collab

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/app/shell/turnctl"
	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	// DefaultWaitTimeout 是等待子会话终态的默认超时。
	DefaultWaitTimeout = 30 * time.Second
	// MaxWaitTimeout 是等待子会话终态允许的最大超时。
	MaxWaitTimeout = 10 * time.Minute
	// MaxWaitTimeoutMs 是等待子会话终态的毫秒上限。
	MaxWaitTimeoutMs = int64(MaxWaitTimeout / time.Millisecond)

	maxReportChangedFiles = 100
	maxStopErrorBytes     = 600
)

// TurnRequest 描述子会话在 UI 主线程发轮所需的最小参数。
type TurnRequest struct {
	SessionID       string
	ParentSessionID string
	Prompt          string
	DisplayText     string
	Model           string
	ThinkingEffort  string
	IsContinue      bool
	TaskID          string
	PermissionMode  string
}

// SteerRequest 描述父会话 AI 向运行中子会话发起的受控非人类实时插话请求。
type SteerRequest struct {
	SessionID       string
	ParentSessionID string
	CallerOwner     string
	Prompt          string
	TaskID          string
}

// StartRequest 描述子会话启动、续跑或插话请求。
type StartRequest struct {
	CallerOwner    string
	SessionID      string
	Prompt         string
	DisplayText    string
	Model          string
	ThinkingEffort string
	IsContinue     bool
	Steer          bool
	TaskID         string
	PermissionMode string
	ApprovalScope  string
	PeerInbound    string
}

// StartResult 描述子会话启动、续跑或插话结果。
type StartResult struct {
	SessionID string
	TurnID    string
	Steered   bool
}

// WaitRequest 描述等待协作任务或子会话终态的请求参数。
type WaitRequest struct {
	SessionID string
	TaskID    string
	TimeoutMs int64
}

// WaitResult 描述等待协作任务或子会话的返回快照。
type WaitResult struct {
	SessionID     string
	TaskID        string
	State         delivery.TaskState
	TimedOut      bool
	Task          *delivery.TaskRecord
	SessionReport *SessionReportSnapshot
}

// ReportRequest 描述查询子会话或任务最新汇报的请求参数。
type ReportRequest struct {
	SessionID string
	TaskID    string
}

// ReportResult 描述子会话或任务的最新汇报快照与变更文件列表。
type ReportResult struct {
	SessionID     string
	TaskID        string
	State         delivery.TaskState
	Summary       string
	ResultText    string
	ChangedFiles  []string
	Task          *delivery.TaskRecord
	SessionReport *SessionReportSnapshot
}

// Start 向已创建的子会话发送首轮、续跑或受控非人类实时插话（Steer=true），
// 并在开轮前对终态任务原子执行 BeginResume 清空上一轮旧产物，失败时回滚账本状态。
func (s *Service) Start(ctx context.Context, req StartRequest) (StartResult, error) {
	sid, prompt, permMode, err := s.validateAndApplyStartPolicy(ctx, req)
	if err != nil {
		return StartResult{}, err
	}
	tid := strings.TrimSpace(req.TaskID)
	if req.Steer {
		res, handled, sErr := s.trySteerSubsession(ctx, sid, tid, strings.TrimSpace(req.CallerOwner), prompt)
		if sErr != nil || handled {
			return res, sErr
		}
	}
	return s.startOrResumeTurn(ctx, sid, tid, prompt, permMode, req)
}

func (s *Service) validateAndApplyStartPolicy(ctx context.Context, req StartRequest) (sid, prompt, permMode string, err error) {
	if s == nil {
		return "", "", "", fmt.Errorf("%w: collab service unavailable", ErrUnsupported)
	}
	sid = strings.TrimSpace(req.SessionID)
	if !isSafeCollabID(sid) {
		return "", "", "", fmt.Errorf("%w: subsession start requires valid sessionId", ErrInvalidArgument)
	}
	prompt = strings.TrimSpace(req.Prompt)
	if !req.IsContinue && prompt == "" {
		return "", "", "", fmt.Errorf("%w: subsession start requires non-empty prompt", ErrInvalidArgument)
	}
	inbound, err := normalizePeerInboundForLaunch(req.PeerInbound)
	if err != nil {
		return "", "", "", err
	}
	callerOwner := strings.TrimSpace(req.CallerOwner)
	if s.IsModuleDisabled(callerOwner) {
		return "", "", "", fmt.Errorf("%w: collab module %q is disabled", ErrPermissionDenied, callerOwner)
	}
	if err := s.ensureSessionStartAllowed(ctx, sid); err != nil {
		return "", "", "", err
	}
	permMode = normalizeLaunchPermission(req.PermissionMode)
	if err := applySessionLaunchPolicy(ctx, s.store(), sid, permMode, strings.TrimSpace(req.ApprovalScope), inbound); err != nil {
		return "", "", "", err
	}
	return sid, prompt, permMode, nil
}

func (s *Service) trySteerSubsession(ctx context.Context, sid, tid, callerOwner, prompt string) (StartResult, bool, error) {
	if prompt == "" {
		return StartResult{}, false, fmt.Errorf("%w: subsession start with steer=true requires non-empty prompt", ErrInvalidArgument)
	}
	if s.IsSessionWaitingApprovalSync(ctx, sid) {
		return StartResult{}, false, fmt.Errorf("%w: subagent is waiting for human approval; ask the user to respond instead of steering", ErrPermissionDenied)
	}
	parentSID := ""
	if st := s.store(); st != nil {
		if sum, sErr := st.Get(ctx, sid); sErr == nil {
			parentSID = strings.TrimSpace(sum.ParentID())
			if callerOwner != "" && strings.TrimSpace(sum.Owner) != "" && !strings.EqualFold(strings.TrimSpace(sum.Owner), callerOwner) {
				return StartResult{}, false, fmt.Errorf("%w: cannot steer a session owned by another plugin", ErrPermissionDenied)
			}
		}
	}
	steered, turnID, err := s.SteerSubsessionTurn(ctx, SteerRequest{
		SessionID: sid, ParentSessionID: parentSID, CallerOwner: callerOwner, Prompt: prompt, TaskID: tid,
	})
	if err != nil {
		return StartResult{}, false, err
	}
	if !steered {
		return StartResult{}, false, nil
	}
	return StartResult{SessionID: sid, TurnID: turnID, Steered: true}, true, nil
}

func (s *Service) startOrResumeTurn(ctx context.Context, sid, tid, prompt, permMode string, req StartRequest) (StartResult, error) {
	ledger := s.taskLedger()
	var (
		resumedFromTerminal bool
		prevTaskRec         delivery.TaskRecord
	)
	if tid != "" && ledger != nil {
		if rec, ok := ledger.Get(tid); ok && rec.State.IsTerminal() {
			prevTaskRec = rec
			if _, began := ledger.BeginResume(tid, prompt); began {
				resumedFromTerminal = true
			}
		}
	}
	turnID, err := s.StartSubsessionTurn(ctx, TurnRequest{
		SessionID: sid, Prompt: prompt, DisplayText: strings.TrimSpace(req.DisplayText), Model: strings.TrimSpace(req.Model),
		PermissionMode: permMode, ThinkingEffort: strings.TrimSpace(req.ThinkingEffort),
		IsContinue: req.IsContinue, TaskID: tid,
	})
	if err != nil {
		if resumedFromTerminal && ledger != nil {
			_ = ledger.Upsert(prevTaskRec)
		}
		return StartResult{}, err
	}
	if tid != "" && ledger != nil {
		if rec, ok := ledger.Get(tid); ok && rec.State == delivery.TaskQueued {
			rec.State = delivery.TaskRunning
			if rec.StartedAt == 0 {
				rec.StartedAt = s.now().UnixMilli()
			}
			_ = ledger.Upsert(rec)
		}
	}
	return StartResult{SessionID: sid, TurnID: turnID, Steered: false}, nil
}

func (s *Service) ensureSessionStartAllowed(ctx context.Context, sid string) error {
	st := s.store()
	if st == nil {
		return nil
	}
	sum, err := st.Get(ctx, sid)
	if err != nil {
		return nil
	}
	if s.IsModuleDisabled(sum.Owner) {
		return fmt.Errorf("%w: collab module %q is disabled", ErrPermissionDenied, sum.Owner)
	}
	if sum.Restricted && (s.roles == nil || !s.roles.Has(sid)) {
		return fmt.Errorf("%w: restricted session role policy is missing or expired; create a new session", ErrPermissionDenied)
	}
	return nil
}

func applySessionLaunchPolicy(ctx context.Context, store *session.Store, sid, permMode, approvalScope, peerInbound string) error {
	if permMode == "" && approvalScope == "" && peerInbound == "" {
		return nil
	}
	if store == nil {
		return fmt.Errorf("%w: session store unavailable for launch policy", ErrUnsupported)
	}
	if permMode != "" || approvalScope != "" {
		if _, _, err := store.SetLaunchSettings(ctx, sid, permMode, approvalScope); err != nil {
			return err
		}
	}
	if peerInbound != "" {
		if _, err := store.SetPeerInbound(ctx, sid, peerInbound); err != nil {
			return err
		}
	}
	return nil
}

// Wait 阻塞等待目标协作任务或子会话收敛至终态或超时；有 TaskLedger 时基于订阅事件零轮询等待。
func (s *Service) Wait(ctx context.Context, req WaitRequest) (WaitResult, error) {
	sid := strings.TrimSpace(req.SessionID)
	tid := strings.TrimSpace(req.TaskID)
	if sid == "" && tid == "" {
		return WaitResult{}, fmt.Errorf("%w: wait requires sessionId or taskId", ErrInvalidArgument)
	}
	if (sid != "" && !isSafeCollabID(sid)) || (tid != "" && !isSafeCollabID(tid)) {
		return WaitResult{}, fmt.Errorf("%w: invalid sessionId or taskId", ErrInvalidArgument)
	}
	if req.TimeoutMs < 0 || req.TimeoutMs > MaxWaitTimeoutMs {
		return WaitResult{}, fmt.Errorf("%w: timeoutMs must be in [0, %d]", ErrInvalidArgument, MaxWaitTimeoutMs)
	}
	timeout := DefaultWaitTimeout
	if req.TimeoutMs > 0 {
		timeout = time.Duration(req.TimeoutMs) * time.Millisecond
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if ledger := s.taskLedger(); ledger != nil {
		if rec, found := s.lookupTask(tid, sid); found {
			return s.waitOnLedger(ctx, waitCtx, ledger, rec.ID)
		}
		if tid != "" {
			return WaitResult{}, fmt.Errorf("%w: task not found", ErrNotFound)
		}
	}
	if sid != "" && (s.store() != nil || (s.rt != nil && s.rt.Agent != nil)) {
		return s.waitOnSessionIdle(ctx, waitCtx, sid)
	}
	return WaitResult{}, fmt.Errorf("%w: subsession wait handler is not configured", ErrUnsupported)
}

func (s *Service) waitOnSessionIdle(outerCtx, waitCtx context.Context, sid string) (WaitResult, error) {
	if s.rt != nil && s.rt.Agent != nil {
		done := make(chan struct{})
		s.rt.Agent.DeliveryBus().OnIdle(sid, func() { close(done) })
		select {
		case <-done:
		case <-waitCtx.Done():
			if outerCtx.Err() != nil {
				return WaitResult{}, outerCtx.Err()
			}
			return WaitResult{SessionID: sid, TimedOut: true}, nil
		}
	}
	snap, _, err := s.readSessionReportSnapshot(outerCtx, sid)
	if err != nil {
		return WaitResult{}, err
	}
	return WaitResult{SessionID: sid, SessionReport: snap}, nil
}

func (s *Service) waitOnLedger(
	outerCtx, waitCtx context.Context,
	ledger *delivery.TaskLedger,
	taskID string,
) (WaitResult, error) {
	notifyCh := make(chan struct{}, 1)
	unsub := ledger.Subscribe(func(_ string) {
		select {
		case notifyCh <- struct{}{}:
		default:
		}
	})
	defer unsub()

	for {
		rec, ok := ledger.Get(taskID)
		if !ok {
			return WaitResult{}, fmt.Errorf("%w: task not found", ErrNotFound)
		}
		if rec.State.IsTerminal() {
			cp := rec.Clone()
			return WaitResult{
				SessionID: cp.ChildSessionID, TaskID: cp.ID, State: cp.State, Task: &cp,
			}, nil
		}
		select {
		case <-notifyCh:
		case <-waitCtx.Done():
			if outerCtx.Err() != nil {
				return WaitResult{}, outerCtx.Err()
			}
			latest, _ := ledger.Get(taskID)
			cp := latest.Clone()
			return WaitResult{
				SessionID: cp.ChildSessionID, TaskID: cp.ID, State: cp.State, TimedOut: true, Task: &cp,
			}, nil
		}
	}
}

// Report 读取目标子会话或协作任务的最新汇报摘要、结果文本、变更文件列表与任务快照。
func (s *Service) Report(ctx context.Context, req ReportRequest) (ReportResult, error) {
	sid, tid := strings.TrimSpace(req.SessionID), strings.TrimSpace(req.TaskID)
	if sid == "" && tid == "" {
		return ReportResult{}, fmt.Errorf("%w: report requires sessionId or taskId", ErrInvalidArgument)
	}
	if (sid != "" && !isSafeCollabID(sid)) || (tid != "" && !isSafeCollabID(tid)) {
		return ReportResult{}, fmt.Errorf("%w: invalid sessionId or taskId", ErrInvalidArgument)
	}
	resp := ReportResult{SessionID: sid, TaskID: tid}
	if rec, ok := s.lookupTask(tid, sid); ok {
		cp := rec.Clone()
		resp.Task = &cp
		resp.TaskID = cp.ID
		resp.State = cp.State
		resp.ResultText = cp.ResultText
		if sid == "" {
			sid = cp.ChildSessionID
			resp.SessionID = sid
		}
	}
	if err := s.populateReportSessionData(ctx, sid, &resp); err != nil {
		return ReportResult{}, err
	}
	if resp.Summary == "" && resp.ResultText != "" {
		title := ""
		if resp.Task != nil {
			title = cmp.Or(resp.Task.Description, resp.Task.Agent)
		}
		resp.Summary = delivery.FormatReport(title, resp.ResultText)
	}
	if resp.Task == nil && resp.SessionReport == nil && resp.ResultText == "" && s.store() == nil {
		return ReportResult{}, fmt.Errorf("%w: subsession report handler is not configured", ErrUnsupported)
	}
	return resp, nil
}

func (s *Service) populateReportSessionData(ctx context.Context, sid string, resp *ReportResult) error {
	if sid == "" {
		return nil
	}
	snap, msgs, err := s.readSessionReportSnapshot(ctx, sid)
	if err != nil {
		if resp.Task == nil {
			return err
		}
		return nil
	}
	resp.SessionReport = snap
	resp.ResultText = cmp.Or(resp.ResultText, latestAssistantText(msgs))
	resp.ChangedFiles = lastTurnChangedFiles(msgs)
	return nil
}

type subsessionLaunchMeta struct {
	parentID        string
	parentHarness   string
	launchCause     delivery.TurnCause
	isTopLevelSpawn bool
	childHasHistory bool
}

func (s *Service) resolveSubsessionTurnMeta(ctx context.Context, sid, reqParentID string) subsessionLaunchMeta {
	meta := subsessionLaunchMeta{parentID: strings.TrimSpace(reqParentID)}
	pluginID := ""
	if st := s.store(); st != nil {
		if childSum, err := st.Get(ctx, sid); err == nil {
			meta.isTopLevelSpawn = !childSum.IsChild() && childSum.SessionKind() == session.SessionKindTop
			meta.parentID = cmp.Or(meta.parentID, strings.TrimSpace(childSum.ParentID()), strings.TrimSpace(childSum.SpawnOriginID()))
			pluginID = strings.TrimSpace(childSum.Owner)
			meta.childHasHistory = childSum.MessageCount > 0
		}
		if meta.parentID != "" && !meta.isTopLevelSpawn {
			if parentSum, err := st.Get(ctx, meta.parentID); err == nil {
				meta.parentHarness = strings.TrimSpace(parentSum.HarnessID)
			}
		}
	}
	meta.launchCause = delivery.TurnCause{By: delivery.CauseLaunch, SourceID: meta.parentID, PluginID: pluginID}
	if meta.parentID != "" {
		if causes := s.causeTracker(); causes != nil {
			if cur, ok := causes.Current(meta.parentID); ok {
				meta.launchCause.Chain = cur.Chain
			}
		}
	}
	return meta
}

// StartSubsessionTurn 解析子会话归属与模型并在 UI 主线程启动首轮或续跑对话。
func (s *Service) StartSubsessionTurn(ctx context.Context, req TurnRequest) (string, error) {
	sid := strings.TrimSpace(req.SessionID)
	if s == nil || s.rt == nil || sid == "" {
		return "", fmt.Errorf("%w: collab subsession start requires active service and sessionId", ErrInvalidArgument)
	}
	if s.deps.StartTurn == nil {
		return "", fmt.Errorf("%w: collab turn starter unavailable", ErrUnsupported)
	}
	meta := s.resolveSubsessionTurnMeta(ctx, sid, req.ParentSessionID)
	if meta.childHasHistory {
		if err := s.ensureHydratedSession(ctx, sid); err != nil {
			return "", err
		}
	}
	var (
		turnID string
		runErr error
	)
	if err := s.callUISync(ctx, func() {
		turnID, runErr = s.launchSubsessionTurnOnUI(sid, req, meta)
	}); err != nil || runErr != nil {
		return "", cmp.Or(err, runErr)
	}
	return turnID, nil
}

func (s *Service) launchSubsessionTurnOnUI(sid string, req TurnRequest, meta subsessionLaunchMeta) (string, error) {
	if s.app == nil {
		return "", fmt.Errorf("%w: host app unavailable", ErrUnsupported)
	}
	mdl, err := s.ResolveTurnModelOnUI(req.Model, sid, meta.parentID, meta.parentHarness, meta.isTopLevelSpawn)
	if err != nil {
		return "", err
	}
	view, created, viewErr := s.acquireSessionViewForTurnOnUI(sid)
	if viewErr != nil {
		return "", viewErr
	}
	if perm := req.PermissionMode; perm != "" {
		s.app.PatchSessionSummary(sid, func(sum *session.Summary) { sum.PermissionMode = perm })
	}
	isContinue := req.IsContinue && strings.TrimSpace(req.Prompt) == ""
	if !s.deps.StartTurn(view, req.Prompt, req.DisplayText, nil, isContinue, mdl, meta.launchCause) {
		if created {
			s.app.DiscardNewSessionView(sid, view)
		}
		return "", errors.New("collab: failed to start subsession turn")
	}
	var turnID string
	if s.turns != nil {
		turnID = s.turns.ActiveTurnID(sid)
	}
	return cmp.Or(turnID, fmt.Sprintf("turn-%s-%d", sid, s.now().UnixNano())), nil
}

// SteerSubsessionTurn 经受控非人类插话通道向运行中子会话注入补充指令；目标已空闲时返回 steered=false, err=nil。
func (s *Service) SteerSubsessionTurn(ctx context.Context, req SteerRequest) (bool, string, error) {
	sid := strings.TrimSpace(req.SessionID)
	promptText := strings.TrimSpace(req.Prompt)
	if s == nil || s.rt == nil || s.turns == nil || sid == "" || promptText == "" {
		return false, "", fmt.Errorf("%w: subsession steer requires active service, sessionId and prompt", ErrInvalidArgument)
	}
	callerOwner := strings.TrimSpace(req.CallerOwner)
	wantParent := strings.TrimSpace(req.ParentSessionID)
	if st := s.store(); st != nil {
		if sum, err := st.Get(ctx, sid); err == nil {
			if callerOwner != "" && strings.TrimSpace(sum.Owner) != "" && !strings.EqualFold(strings.TrimSpace(sum.Owner), callerOwner) {
				return false, "", fmt.Errorf("%w: cannot steer a subsession owned by another plugin", ErrPermissionDenied)
			}
			if wantParent != "" {
				actualParent := cmp.Or(strings.TrimSpace(sum.ParentID()), strings.TrimSpace(sum.SpawnOriginID()))
				if actualParent != "" && actualParent != wantParent {
					return false, "", fmt.Errorf("%w: subsession does not belong to caller parent session", ErrPermissionDenied)
				}
			}
		}
	}
	var (
		plan    turnctl.SubsessionSteerPlan
		prepErr error
	)
	if err := s.callUISync(ctx, func() {
		plan, prepErr = s.turns.PrepareNonHumanSubsessionSteerOnUI(sid, callerOwner, promptText)
	}); err != nil || prepErr != nil {
		return false, "", cmp.Or(err, prepErr)
	}
	if plan.Idle {
		return false, "", nil
	}
	if plan.Steered {
		return true, plan.TurnID, nil
	}
	if plan.ExtActive {
		steered, steerErr := s.turns.SteerExternalSubsessionNonHuman(ctx, plan, callerOwner, promptText)
		if steered {
			return true, plan.TurnID, nil
		}
		nowIdle := false
		if s.callUISync(ctx, func() {
			if s.app == nil {
				nowIdle = true
				return
			}
			v := s.app.Views[sid]
			nowIdle = v == nil || v.Disposed || v.Cancel == nil
		}) == nil && nowIdle {
			return false, "", nil
		}
		return false, "", cmp.Or(steerErr, errors.New("collab: external engine rejected subsession steer"))
	}
	return false, "", nil
}

// IsSessionWaitingApprovalSync 在主线程同步查询目标会话是否存在待处理人工审批（主线程不可达时 fail-closed 返回 true）。
func (s *Service) IsSessionWaitingApprovalSync(ctx context.Context, sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || s == nil || s.app == nil {
		return false
	}
	waiting := true
	if err := s.callUISync(ctx, func() {
		waiting = state.HasPendingApproval(s.app.AgentRuntime.Approvals, sid)
	}); err != nil {
		return true
	}
	return waiting
}

// StopSessionSync 经受控 UI 同步停止目标会话当前运行中的轮次。
func (s *Service) StopSessionSync(ctx context.Context, sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if s == nil || sid == "" {
		return nil
	}
	if s.turns != nil {
		return s.callUISync(ctx, func() { s.turns.StopSession(sid) })
	}
	if s.app != nil && s.rt != nil {
		return s.callUISync(ctx, func() {
			if v := s.app.Views[sid]; v != nil && v.Cancel != nil {
				cancel := v.Cancel
				v.Cancel = nil
				cancel()
			}
		})
	}
	return nil
}

// StopSessionExpectedTurnSync 在主线程原子校验目标会话未卡审批且活跃轮次匹配 expectedTurnID 后中止运行。
func (s *Service) StopSessionExpectedTurnSync(ctx context.Context, sessionID, expectedTurnID string) (bool, error) {
	if s == nil || s.turns == nil {
		return false, fmt.Errorf("%w: turn controller unavailable", ErrUnsupported)
	}
	var (
		stopped bool
		stopErr error
	)
	if err := s.callUISync(ctx, func() {
		stopped, stopErr = s.turns.StopSessionExpectedTurnOnUI(sessionID, expectedTurnID)
	}); err != nil {
		return false, err
	}
	return stopped, stopErr
}

func latestAssistantText(msgs []llm.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == llm.RoleAssistant {
			if txt := strings.TrimSpace(msgs[i].Text()); txt != "" {
				return txt
			}
		}
	}
	return ""
}

func lastTurnChangedFiles(msgs []llm.Message) []string {
	start := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if m := msgs[i]; m.Role == llm.RoleUser && !m.IsToolResultOnly() && !m.Synthetic && !m.MidTurn && !m.Steered {
			start = i
			break
		}
	}
	var out []string
	add := func(ref *llm.FileChangeRef) {
		if ref == nil {
			return
		}
		for _, path := range ref.Paths {
			if path = strings.TrimSpace(path); path != "" && len(out) < maxReportChangedFiles && !slices.Contains(out, path) {
				out = append(out, path)
			}
		}
	}
	for _, m := range msgs[start:] {
		for _, res := range m.ToolResults() {
			add(res.Changes)
		}
		add(m.FileChanges)
	}
	return out
}
