// subsession_launch.go 实现 L3 原生协作子会话原子派生事务：
// 串联建会话、上下文 Fork、隔离工作树与初始化、ReportBack 登记、声明式角色收紧与 TaskLedger 入账及首轮启动，
// 任一步失败按 LIFO 逆序以 WithoutCancel 10s 预算回滚，删库失败触发权威对账并保留原主错误。
package collab

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	corescripts "plume/internal/core/workspace/project/scripts"
)

// WorktreeCreateRequest 描述原子派生会话事务创建隔离工作树所需的目录与分支参数。
type WorktreeCreateRequest struct {
	SessionID  string
	ProjectID  string
	SourceCWD  string
	BaseBranch string
	Branch     string
}

// WorktreeCreateResult 返回创建隔离工作树后的目录、仓库根与分支元信息。
type WorktreeCreateResult struct {
	CWD         string
	Root        string
	Branch      string
	Base        string
	ProjectRoot string
}

// ScopeFlags 描述受限派生上下文安全标记（由能力网关或原生调用方显式指定，不可由非受信任载荷伪造）。
type ScopeFlags struct {
	Restricted      bool
	ReadOnly        bool
	IsolatedContext bool
	RequireWorktree bool
}

// LaunchRequest 描述原生与外部插件共用的原子子会话/顶层派生启动请求。
type LaunchRequest struct {
	CallerOwner        string
	ParentSessionID    string
	ProjectID          string
	CWD                string
	Owner              string
	Kind               string
	TaskOrigin         delivery.TaskOrigin
	Title              string
	Name               string
	Prompt             string
	Model              string
	ThinkingEffort     string
	PinModel           bool
	StartTurn          bool
	ForkFromSessionID  string
	ForkUpToSeq        int
	UseWorktree        bool
	WorktreeBranch     string
	WorktreeBase       string
	RunWorktreeInit    bool
	ReportBack         bool
	OriginLabel        string
	CallIn             string
	Role               string
	ReadOnly           bool
	ToolAllowlist      *[]string
	ToolDenylist       []string
	DeliveryTools      []string
	SystemPromptAppend string
	TaskID             string
	ToolCallID         string
	Description        string
	Steward            string
	PermissionMode     string
	ApprovalScope      string
	PeerInbound        string
	ScopeFlags         ScopeFlags
}

// LaunchResult 返回原子派生完成后的会话、工作树、首轮 TurnID 与任务快照。
type LaunchResult struct {
	SessionID       string
	ParentSessionID string
	TaskID          string
	Title           string
	Name            string
	CWD             string
	Model           string
	WorktreePath    string
	WorktreeBranch  string
	WorktreeBase    string
	TurnID          string
	Task            *delivery.TaskRecord
}

// Launch 原子串联建会话、上下文 Fork、工作树建树与初始化、ReportBack 登记、角色收紧、任务入账与可选首轮启动；
// 任一步失败均以 context.WithoutCancel(ctx) + 10s 独立预算按 LIFO 逆序回滚补偿。
func (s *Service) Launch(ctx context.Context, req LaunchRequest) (LaunchResult, error) {
	store := s.store()
	if s == nil || store == nil {
		return LaunchResult{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	req, err := normalizeLaunchRequest(req)
	if err != nil {
		return LaunchResult{}, err
	}
	ownerKey := cmp.Or(req.CallerOwner, req.Owner)
	if s.IsModuleDisabled(ownerKey) {
		return LaunchResult{}, fmt.Errorf("%w: collab module %q is disabled", ErrPermissionDenied, ownerKey)
	}
	createOpts := s.buildCreateOptions(ctx, store, req)

	var rollbacks []func(context.Context) error
	pushRollback := func(fn func(context.Context) error) { rollbacks = append(rollbacks, fn) }
	fail := func(cause error) (LaunchResult, error) {
		return LaunchResult{}, runLaunchRollbacks(ctx, cause, rollbacks)
	}

	// 1. 原子建会话并注册删库补偿（删库失败绝不误发删除 UI 通知，转触发权威对账并保留原主错误）。
	created, err := store.CreateWithOptions(ctx, createOpts)
	if err != nil {
		return LaunchResult{}, err
	}
	pushRollback(s.sessionDeleteRollback(store, created.ID))
	if req.PeerInbound != "" {
		updated, pErr := store.SetPeerInbound(ctx, created.ID, req.PeerInbound)
		if pErr != nil {
			return fail(pErr)
		}
		created = updated
	}

	// 2. 可选从来源会话复制历史并剥离末尾悬空 tool_use；复制后回读摘要同步真实 MessageCount。
	if req.ForkFromSessionID != "" {
		if err := forkRecordsIntoSession(ctx, store, req.ForkFromSessionID, created.ID, req.ForkUpToSeq, req.ToolCallID); err != nil {
			return fail(err)
		}
		if refreshed, gErr := store.Get(ctx, created.ID); gErr == nil {
			created = refreshed
		}
	}

	// 3. 可选创建隔离工作树并运行初始化脚本。
	created, wtRes, err := s.setupLaunchWorktree(ctx, store, created, createOpts, req, pushRollback)
	if err != nil {
		return fail(err)
	}

	// 4. 可选 ReportBack 同源兄弟登记。
	if req.ReportBack && req.ParentSessionID != "" {
		if rep := s.spawnedReports(); rep != nil {
			label := cmp.Or(req.OriginLabel, req.Name, req.Title, created.ID)
			rep.RegisterSibling(req.ParentSessionID, created.ID, label)
			pushRollback(func(_ context.Context) error {
				rep.ForgetSession(created.ID)
				return nil
			})
		}
	}

	// 5. 角色策略单向收紧（含非受限调用方声明默认角色收紧）与 TaskLedger 入账。
	taskRec, err := s.applyLaunchRoleAndTask(ctx, store, created, createOpts.Restricted, req, pushRollback)
	if err != nil {
		return fail(err)
	}

	// 6. 先向宿主 UI 注册会话快照，再启动首轮。
	s.notifySessionCreated(ctx, created)
	var turnID string
	if req.StartTurn {
		turnID, err = s.StartSubsessionTurn(ctx, TurnRequest{
			SessionID:       created.ID,
			ParentSessionID: req.ParentSessionID,
			Prompt:          req.Prompt,
			Model:           created.Model,
			ThinkingEffort:  created.ThinkingEffort,
			TaskID:          req.TaskID,
			PermissionMode:  created.PermissionMode,
		})
		if err != nil {
			return fail(err)
		}
	}
	return LaunchResult{
		SessionID: created.ID, ParentSessionID: req.ParentSessionID, TaskID: req.TaskID,
		Title: created.Title, Name: req.Name, CWD: created.CWD, Model: created.Model,
		WorktreePath: wtRes.Root, WorktreeBranch: wtRes.Branch, WorktreeBase: wtRes.Base,
		TurnID: turnID, Task: taskRec,
	}, nil
}

func runLaunchRollbacks(ctx context.Context, cause error, rollbacks []func(context.Context) error) error {
	// 原 ctx 可能已取消或临近超时，LIFO 补偿剥离取消信号并施加 10s 独立预算，避免遗留孤儿会话或工作树。
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var rbErrs []error
	for i := len(rollbacks) - 1; i >= 0; i-- {
		if rbErr := rollbacks[i](cleanCtx); rbErr != nil {
			rbErrs = append(rbErrs, rbErr)
		}
	}
	if len(rbErrs) == 0 {
		return cause
	}
	return errors.Join(cause, errors.Join(rbErrs...))
}

func (s *Service) sessionDeleteRollback(store *session.Store, sessionID string) func(context.Context) error {
	return func(cleanCtx context.Context) error {
		if delErr := store.Delete(cleanCtx, sessionID); delErr != nil {
			// 删库补偿失败时新建会话可能仍留在库中，不得误发删除通知，须触发权威对账并返回补偿错误。
			s.reconcileSubsessionDeleteFailure(sessionID, delErr)
			return fmt.Errorf("rollback delete session %s: %w", sessionID, delErr)
		}
		s.notifySessionDeleted(sessionID)
		return nil
	}
}

func (s *Service) setupLaunchWorktree(
	ctx context.Context,
	store *session.Store,
	created session.Summary,
	createOpts session.CreateOptions,
	req LaunchRequest,
	pushRollback func(func(context.Context) error),
) (session.Summary, WorktreeCreateResult, error) {
	if !req.UseWorktree {
		return created, WorktreeCreateResult{}, nil
	}
	wtRes, err := s.createLaunchWorktree(ctx, created, req)
	if err != nil {
		return created, WorktreeCreateResult{}, err
	}
	pushRollback(func(cleanCtx context.Context) error {
		if rmErr := s.removeLaunchWorktree(cleanCtx, created.ID); rmErr != nil {
			return fmt.Errorf("rollback remove worktree %s: %w", created.ID, rmErr)
		}
		return nil
	})
	if wtRes.CWD != "" {
		updated, sErr := store.SetCWD(ctx, created.ID, wtRes.CWD)
		if sErr != nil {
			return created, wtRes, sErr
		}
		created = updated
	}
	if req.RunWorktreeInit {
		if err := s.runLaunchWorktreeInit(ctx, created, createOpts, wtRes, req); err != nil {
			return created, wtRes, err
		}
	}
	return created, wtRes, nil
}

func (s *Service) createLaunchWorktree(ctx context.Context, created session.Summary, req LaunchRequest) (WorktreeCreateResult, error) {
	srcCWD := cmp.Or(strings.TrimSpace(created.CWD), strings.TrimSpace(req.CWD))
	if srcCWD == "" {
		return WorktreeCreateResult{}, fmt.Errorf("%w: useWorktree requires non-empty cwd", ErrInvalidArgument)
	}
	wtReq := WorktreeCreateRequest{
		SessionID: created.ID, ProjectID: created.ProjectID, SourceCWD: srcCWD,
		BaseBranch: req.WorktreeBase, Branch: req.WorktreeBranch,
	}
	if s.deps.CreateWorktree != nil {
		return s.deps.CreateWorktree(ctx, wtReq)
	}
	if s.deps.WorktreeCoord != nil && s.deps.WorktreeCoord.Engine() != nil {
		rec, err := s.deps.WorktreeCoord.Engine().Create(ctx, wt.CreateOptions{
			SessionID: wtReq.SessionID, ProjectID: wtReq.ProjectID,
			SourceCWD: wtReq.SourceCWD, BaseBranch: wtReq.BaseBranch, Branch: wtReq.Branch,
		})
		if err != nil {
			return WorktreeCreateResult{}, err
		}
		st := wt.ProbeSession(ctx, rec)
		s.deps.WorktreeCoord.SetRecordSnapshot(created.ID, rec, &st)
		return WorktreeCreateResult{
			CWD: rec.CWD, Root: rec.Root, Branch: rec.Branch, Base: rec.Base, ProjectRoot: rec.RepoRoot,
		}, nil
	}
	return WorktreeCreateResult{}, fmt.Errorf("%w: worktree creation handler is not configured", ErrUnsupported)
}

func (s *Service) removeLaunchWorktree(ctx context.Context, sessionID string) error {
	if s.deps.RemoveWorktree != nil {
		return s.deps.RemoveWorktree(ctx, sessionID)
	}
	if s.deps.WorktreeCoord != nil {
		return s.deps.WorktreeCoord.RemoveOnDelete(ctx, sessionID)
	}
	return nil
}

func (s *Service) runLaunchWorktreeInit(
	ctx context.Context,
	created session.Summary,
	createOpts session.CreateOptions,
	wtRes WorktreeCreateResult,
	req LaunchRequest,
) error {
	projRoot := cmp.Or(strings.TrimSpace(wtRes.ProjectRoot), strings.TrimSpace(req.CWD), strings.TrimSpace(createOpts.CWD))
	initReq := corescripts.WorktreeInitRequest{
		SessionID:    created.ID,
		ProjectID:    created.ProjectID,
		ProjectRoot:  projRoot,
		WorktreePath: cmp.Or(wtRes.CWD, wtRes.Root),
	}
	if s.deps.RunWorktreeInit != nil {
		return s.deps.RunWorktreeInit(ctx, initReq)
	}
	if s.turns != nil && s.turns.RunWorktreeInit != nil {
		_, err := s.turns.RunWorktreeInit(ctx, initReq)
		return err
	}
	return nil
}

func (s *Service) applyLaunchRoleAndTask(
	ctx context.Context,
	store *session.Store,
	created session.Summary,
	restricted bool,
	req LaunchRequest,
	pushRollback func(func(context.Context) error),
) (*delivery.TaskRecord, error) {
	if restricted && s.roles == nil {
		return nil, fmt.Errorf("%w: role policy handler is required for restricted session", ErrUnsupported)
	}
	callerOwner := cmp.Or(req.CallerOwner, req.Owner)
	hasExplicit := hasLaunchRoleSpec(req)
	hasDefault := false
	if s.roles != nil {
		_, hasDefault = s.roles.LookupDeclaredRole(callerOwner, callerOwner)
	}
	hasDeclaredDefault := !restricted && !hasExplicit && callerOwner != "" && hasDefault
	if (restricted || hasExplicit || hasDeclaredDefault) && s.roles != nil {
		spec := buildLaunchRoleSpec(req)
		if _, err := s.roles.ApplyForStore(ctx, store, callerOwner, created.ID, spec); err != nil {
			return nil, err
		}
		pushRollback(func(_ context.Context) error {
			if clrErr := s.roles.Delete(created.ID); clrErr != nil {
				return fmt.Errorf("rollback clear role policy %s: %w", created.ID, clrErr)
			}
			return nil
		})
	}
	ledger := s.taskLedger()
	if req.TaskID == "" || ledger == nil {
		return nil, nil
	}
	rec := buildLaunchTaskRecord(created, req)
	if err := ledger.Upsert(rec); err != nil {
		return nil, err
	}
	pushRollback(func(_ context.Context) error {
		_, _ = ledger.DeleteForSession(created.ID)
		return nil
	})
	if saved, ok := ledger.Get(rec.ID); ok {
		return &saved, nil
	}
	return nil, nil
}

func (s *Service) notifySessionCreated(ctx context.Context, sum session.Summary) {
	if s == nil || s.rt == nil {
		return
	}
	register := func() {
		s.onSubsessionCreatedUI(sum)
		if s.app != nil {
			s.app.PanelSignals().BumpFrame()
			s.app.SidebarSignals().BumpSessions()
			if sig := s.app.SessionSignal(sum.ParentSessionID); sig != nil {
				sig.BumpMeta()
			}
			s.app.SyncAnyRunning()
		}
	}
	if s.callUISync(ctx, register) != nil {
		s.rt.Dispatch(register)
	}
}

func (s *Service) notifySessionDeleted(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if s == nil || s.rt == nil || sid == "" {
		return
	}
	s.rt.Dispatch(func() {
		s.onSubsessionDeletedUI(sid)
		if s.app != nil {
			s.app.ForgetSessionSignal(sid)
			s.app.PanelSignals().BumpFrame()
			s.app.SidebarSignals().BumpSessions()
			s.app.SyncAnyRunning()
		}
	})
}

func (s *Service) buildCreateOptions(ctx context.Context, store *session.Store, req LaunchRequest) session.CreateOptions {
	projID := req.ProjectID
	cwd := req.CWD
	if (projID == "" || cwd == "") && store != nil {
		if srcID := cmp.Or(req.ParentSessionID, req.ForkFromSessionID); srcID != "" {
			if sum, err := store.Get(ctx, srcID); err == nil {
				projID = cmp.Or(projID, sum.ProjectID)
				cwd = cmp.Or(cwd, sum.CWD)
			}
		}
	}
	permMode := req.PermissionMode
	if permMode == "inherit" {
		permMode = ""
	}
	opts := session.CreateOptions{
		ProjectID:       projID,
		CWD:             cwd,
		ForkedFrom:      req.ForkFromSessionID,
		Title:           req.Title,
		TitleEdited:     req.Title != "",
		Model:           req.Model,
		ApprovalScope:   req.ApprovalScope,
		ThinkingEffort:  req.ThinkingEffort,
		PinModel:        req.PinModel,
		Steward:         req.Steward,
		PermissionMode:  permMode,
		Restricted:      req.ScopeFlags.Restricted,
		IsolatedContext: req.ScopeFlags.IsolatedContext,
		RequireWorktree: req.UseWorktree && req.ScopeFlags.RequireWorktree,
	}
	if req.ParentSessionID == "" {
		opts.Owner = req.Owner
		return opts
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	isChild := kind == "child" || kind == "subagent" || kind == "sidechat" ||
		(kind != "spawn" && kind != "top" && req.Owner != "")
	isSpawn := !isChild && (kind == "spawn" || kind == "top" ||
		req.Name != "" || req.ReportBack || req.CallIn != "" || req.Owner == "")
	if isSpawn {
		opts.SpawnedFrom = &session.SpawnedFromInfo{
			SessionID: req.ParentSessionID, ToolCallID: req.ToolCallID,
			CallIn: req.CallIn, Name: req.Name, ReportBack: req.ReportBack,
		}
		opts.AllowReportWithoutToolCall = req.ToolCallID == ""
		return opts
	}
	opts.ParentID = req.ParentSessionID
	opts.Owner = req.Owner
	return opts
}

func normalizeLaunchRequest(req LaunchRequest) (LaunchRequest, error) {
	for _, f := range []*string{
		&req.CallerOwner, &req.ParentSessionID, &req.ProjectID, &req.CWD, &req.Owner, &req.Kind,
		&req.Title, &req.Name, &req.Prompt, &req.Model, &req.ThinkingEffort, &req.ForkFromSessionID,
		&req.WorktreeBranch, &req.WorktreeBase, &req.OriginLabel, &req.CallIn, &req.Role,
		&req.SystemPromptAppend, &req.TaskID, &req.ToolCallID, &req.Description, &req.Steward,
		&req.ApprovalScope,
	} {
		*f = strings.TrimSpace(*f)
	}
	req.PermissionMode = normalizeLaunchPermission(req.PermissionMode)
	inbound, err := normalizePeerInboundForLaunch(req.PeerInbound)
	if err != nil {
		return req, err
	}
	req.PeerInbound = inbound
	for _, pair := range [][2]string{
		{"parentSessionId", req.ParentSessionID}, {"projectId", req.ProjectID},
		{"forkFromSessionId", req.ForkFromSessionID}, {"callIn", req.CallIn},
		{"taskId", req.TaskID}, {"toolCallId", req.ToolCallID},
	} {
		if pair[1] != "" && !isSafeCollabID(pair[1]) {
			return req, fmt.Errorf("%w: invalid %s", ErrInvalidArgument, pair[0])
		}
	}
	if req.ForkUpToSeq < 0 {
		return req, fmt.Errorf("%w: forkUpToSeq must be non-negative", ErrInvalidArgument)
	}
	if req.StartTurn && req.Prompt == "" {
		return req, fmt.Errorf("%w: launch with startTurn requires non-empty prompt", ErrInvalidArgument)
	}
	return req, nil
}

func normalizeLaunchPermission(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ask", "auto", "bypass", "inherit":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func normalizePeerInboundForLaunch(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", "mode_parity", "hold", "refuse":
		return v, nil
	case "accept":
		return "", fmt.Errorf("%w: peerInbound 'accept' requires user opt-in and cannot be self-assigned", ErrPermissionDenied)
	default:
		return "", fmt.Errorf("%w: invalid peerInbound %q", ErrInvalidArgument, raw)
	}
}

func hasLaunchRoleSpec(req LaunchRequest) bool {
	return req.Role != "" || req.ReadOnly || req.ScopeFlags.ReadOnly ||
		req.ToolAllowlist != nil || len(req.ToolDenylist) > 0 ||
		len(req.DeliveryTools) > 0 || req.SystemPromptAppend != ""
}

func buildLaunchRoleSpec(req LaunchRequest) rolepolicy.RoleSpec {
	readOnly := req.ReadOnly || req.ScopeFlags.ReadOnly
	allow := rolepolicy.CloneStringSlicePtr(req.ToolAllowlist)
	deliveryTools := slices.Clone(req.DeliveryTools)
	if len(deliveryTools) == 0 && allow != nil {
		deliveryTools = DeliveryToolsFromAllowlist(*allow)
	}
	return rolepolicy.RoleSpec{
		ID:            req.Role,
		Owner:         cmp.Or(req.CallerOwner, req.Owner),
		ReadOnly:      readOnly,
		AllowTools:    allow,
		DenyTools:     slices.Clone(req.ToolDenylist),
		DeliveryTools: deliveryTools,
		ExtraRules:    req.SystemPromptAppend,
	}
}

func buildLaunchTaskRecord(created session.Summary, req LaunchRequest) delivery.TaskRecord {
	origin := req.TaskOrigin
	if origin == "" {
		switch {
		case strings.EqualFold(req.Kind, "spawn") || created.SpawnedFromMeta != nil:
			origin = delivery.TaskOriginSpawn
		case strings.EqualFold(req.Kind, "sidechat"):
			origin = delivery.TaskOriginSidechat
		default:
			origin = delivery.TaskOriginLocal
		}
	}
	st := delivery.TaskQueued
	if req.StartTurn {
		st = delivery.TaskRunning
	}
	return delivery.TaskRecord{
		ID: req.TaskID, ParentSessionID: req.ParentSessionID, ChildSessionID: created.ID,
		ToolCallID: req.ToolCallID, Owner: cmp.Or(req.Owner, req.CallerOwner), Origin: origin,
		Agent: req.Role, Description: cmp.Or(req.Description, req.Title), Prompt: req.Prompt,
		CWD: created.CWD, Model: created.Model, Thinking: created.ThinkingEffort,
		PinModel: created.PinModel, State: st, Resumable: true,
	}
}

func forkRecordsIntoSession(ctx context.Context, store *session.Store, srcID, dstID string, upToSeq int, excludeToolCallID string) error {
	if _, err := store.Get(ctx, srcID); err != nil {
		return err
	}
	srcCtx, err := store.ContextStrict(ctx, srcID)
	if err != nil {
		return err
	}
	recs, err := store.Records(ctx, srcID)
	if err != nil {
		return err
	}
	copied := make([]session.Record, 0, len(recs))
	if upToSeq > 0 {
		for _, r := range recs {
			if r.Seq > upToSeq {
				break
			}
			copied = append(copied, r)
		}
	} else {
		limit := len(recs)
		if excludeToolCallID != "" {
			for i, r := range recs {
				if messageHasToolUseID(r.Message, excludeToolCallID) {
					limit = i
					break
				}
			}
		}
		copied = append(copied, recs[:limit]...)
	}
	// 剥离末尾悬空的 assistant tool_use，避免新会话缺少配对 tool_result 触发模型 API 校验失败。
	for len(copied) > 0 && hasUnmatchedToolUse(copied) {
		copied = copied[:len(copied)-1]
	}
	if len(copied) > 0 {
		if _, err := store.AppendRecords(ctx, dstID, copied); err != nil {
			return err
		}
	}
	if !srcCtx.IsEmpty() {
		kept := session.KeptContextRecordForRecords(srcCtx, copied, true)
		kept.Views = nil
		kept.ViewsAt = 0
		if !kept.IsEmpty() {
			if err := store.SaveContext(ctx, dstID, kept); err != nil {
				return err
			}
		}
	}
	return nil
}

func messageHasToolUseID(msg llm.Message, callID string) bool {
	if msg.Role != llm.RoleAssistant || callID == "" {
		return false
	}
	for _, c := range msg.Content {
		if c.Type == "tool_use" && c.ID == callID {
			return true
		}
	}
	return false
}

func hasUnmatchedToolUse(recs []session.Record) bool {
	if len(recs) == 0 {
		return false
	}
	last := recs[len(recs)-1].Message
	if last.Role != llm.RoleAssistant {
		return false
	}
	for _, c := range last.Content {
		if c.Type == "tool_use" {
			return true
		}
	}
	return false
}
