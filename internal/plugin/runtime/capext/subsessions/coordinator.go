// coordinator.go 实现协作子会话网关核心接口、配置与 Launch/Start 生命周期事务（含 LIFO 逆序回滚）。
package subsessions

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	// DefaultWaitTimeout 是 sessions.subsession wait 未指定 timeoutMs 时的默认等待上限。
	DefaultWaitTimeout = 30 * time.Second
	// MaxWaitTimeout 是 sessions.subsession wait 允许的最大等待时长。
	MaxWaitTimeout = 10 * time.Minute
	// MaxWaitTimeoutMs 是 MaxWaitTimeout 对应的毫秒上限。
	MaxWaitTimeoutMs = int64(MaxWaitTimeout / time.Millisecond)

	maxReportChangedFiles = 100
)

// SessionRunner 抽象子会话协调器在未注入专用回调时回退使用的最小宿主会话控制接口（capext.SessionOps 自动满足）。
type SessionRunner interface {
	StartSession(ctx context.Context, sessionID, prompt string) (any, error)
	WaitSession(ctx context.Context, sessionID string, timeout time.Duration) (any, error)
	ReportSession(ctx context.Context, sessionID string) (any, error)
	StopSession(ctx context.Context, sessionID string) error
}

// CollabSubsessionOps 抽象宿主侧 sessions.subsession 能力网关的全部 10 个强类型协作子会话与任务账本动作。
type CollabSubsessionOps interface {
	Launch(ctx context.Context, req pluginapi.SubsessionLaunchRequest) (pluginapi.SubsessionLaunchResponse, error)
	Start(ctx context.Context, req pluginapi.SubsessionStartRequest) (pluginapi.SubsessionStartResponse, error)
	Wait(ctx context.Context, req pluginapi.SubsessionWaitRequest) (pluginapi.SubsessionWaitResponse, error)
	Report(ctx context.Context, req pluginapi.SubsessionReportRequest) (pluginapi.SubsessionReportResponse, error)
	RegisterTask(ctx context.Context, req pluginapi.SubsessionRegisterTaskRequest) (pluginapi.SubsessionRegisterTaskResponse, error)
	UpdateTask(ctx context.Context, req pluginapi.SubsessionUpdateTaskRequest) (pluginapi.SubsessionUpdateTaskResponse, error)
	GetTask(ctx context.Context, req pluginapi.SubsessionGetTaskRequest) (pluginapi.SubsessionGetTaskResponse, error)
	ListTasks(ctx context.Context, req pluginapi.SubsessionListTasksRequest) (pluginapi.SubsessionListTasksResponse, error)
	CancelTask(ctx context.Context, req pluginapi.SubsessionCancelTaskRequest) (pluginapi.SubsessionCancelTaskResponse, error)
	ListTools(ctx context.Context, req pluginapi.SubsessionListToolsRequest) (pluginapi.SubsessionListToolsResponse, error)
}

// WorktreeCreateRequest 描述原子派生会话事务创建隔离工作树所需的目录与分支参数。
type WorktreeCreateRequest struct {
	SessionID  string
	ProjectID  string
	SourceCWD  string
	BaseBranch string
	Branch     string
}

// WorktreeCreateResult 返回为新派生会话创建隔离工作树后的目录、仓库根与分支元信息。
type WorktreeCreateResult struct {
	CWD         string
	Root        string
	Branch      string
	Base        string
	ProjectRoot string
}

// RoleToolPolicy 描述子会话创建阶段向宿主登记的角色工具边界与附加系统提示词。
type RoleToolPolicy struct {
	SessionID          string
	Role               string
	ReadOnly           bool
	StrictAllowlist    bool
	ToolAllowlist      []string
	ToolDenylist       []string
	SystemPromptAppend string
}

// SubsessionTurnRequest 描述子会话启动或续跑单轮对话的参数。
type SubsessionTurnRequest struct {
	SessionID       string
	ParentSessionID string
	Prompt          string
	DisplayText     string // 界面上代替 Prompt 显示的文字，空值照 Prompt 显示
	Model           string
	ThinkingEffort  string
	IsContinue      bool
	TaskID          string
	// PermissionMode 是这一轮启动方新给的会话权限档位（已规整、已落库），非空时宿主开轮前同步到界面侧会话摘要。
	PermissionMode string
}

// SubsessionSteerRequest 描述父会话 AI 经 sessions.subsession/start(steer=true) 向运行中子会话注入的非人类插话请求。
type SubsessionSteerRequest struct {
	SessionID       string
	ParentSessionID string
	CallerPluginID  string
	Prompt          string
	TaskID          string
}

// CollabSubsessionConfig 配置 DefaultCollabSubsessionCoordinator 所需的会话库、任务账本、工作树与执行回调。
type CollabSubsessionConfig struct {
	Store              *session.Store
	TaskLedger         *delivery.TaskLedger
	SpawnedReports     *delivery.SpawnedReportTracker
	CollabHub          *delivery.CollabHub
	CauseTracker       *delivery.CauseTracker
	LetterLedger       *delivery.LetterLedger
	WorktreeCoord      *wt.Coordinator
	SessionOps         SessionRunner
	ListTools          func(ctx context.Context, sessionID string) ([]pluginapi.SubsessionToolInfo, error)
	CreateWorktree     func(ctx context.Context, req WorktreeCreateRequest) (WorktreeCreateResult, error)
	RemoveWorktree     func(ctx context.Context, sessionID string) error
	RunWorktreeInit    func(ctx context.Context, sessionID, projectID, projectRoot, worktreePath string) error
	ApplyRolePolicy    func(ctx context.Context, policy RoleToolPolicy) error
	ClearRolePolicy    func(ctx context.Context, sessionID string) error
	HasRolePolicy      func(sessionID string) bool
	StartTurn          func(ctx context.Context, req SubsessionTurnRequest) (turnID string, err error)
	SteerTurn          func(ctx context.Context, req SubsessionSteerRequest) (steered bool, turnID string, err error)
	IsWaitingApproval  func(ctx context.Context, sessionID string) bool
	StopSession        func(ctx context.Context, sessionID string) error
	OnSessionCreated   func(ctx context.Context, sum session.Summary)
	OnSessionDeleted   func(ctx context.Context, sessionID string)
	OnSessionReconcile func(ctx context.Context, sessionID string, deleteErr error)
	OnOfferPending     func(ctx context.Context, req SubsessionOfferPendingRequest) error
	OnOfferResolved    func(ctx context.Context, req SubsessionOfferResolvedRequest) error
	Clock              func() time.Time
}

// DefaultCollabSubsessionCoordinator 是 CollabSubsessionOps 的宿主默认实现，提供原子派生事务、LIFO 回滚与账本/工具治理。
type DefaultCollabSubsessionCoordinator struct {
	cfg CollabSubsessionConfig
}

var _ CollabSubsessionOps = (*DefaultCollabSubsessionCoordinator)(nil)

// NewDefaultCollabSubsessionCoordinator 基于注入的存储、账本、工作树与执行回调构造默认协作子会话协调器。
func NewDefaultCollabSubsessionCoordinator(cfg CollabSubsessionConfig) *DefaultCollabSubsessionCoordinator {
	return &DefaultCollabSubsessionCoordinator{cfg: cfg}
}

// Launch 原子串联建会话、上下文 Fork、可选工作树建树与初始化脚本、ReportBack 登记、角色边界/任务入账与可选 StartTurn；
// 任一步失败均立即按 LIFO 逆序回滚补偿，确保零孤儿会话与零孤儿工作树。
func (c *DefaultCollabSubsessionCoordinator) Launch(
	ctx context.Context,
	req pluginapi.SubsessionLaunchRequest,
) (pluginapi.SubsessionLaunchResponse, error) {
	if c == nil || c.cfg.Store == nil {
		return pluginapi.SubsessionLaunchResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "session store is not configured")
	}
	req, err := normalizeLaunchRequest(req)
	if err != nil {
		return pluginapi.SubsessionLaunchResponse{}, err
	}
	inbound, err := NormalizePluginPeerInbound(req.PeerInbound)
	if err != nil {
		return pluginapi.SubsessionLaunchResponse{}, err
	}
	req.PeerInbound = inbound
	createOpts := c.buildCreateOptions(ctx, req)

	var rollbacks []func(context.Context) error
	pushRollback := func(fn func(context.Context) error) { rollbacks = append(rollbacks, fn) }
	fail := func(cause error) (pluginapi.SubsessionLaunchResponse, error) {
		// 因为原 ctx 可能已取消或临近超时，所以 LIFO 补偿必须剥离取消信号并施加独立有界超时，避免残留孤儿资源。
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		var rollbackErrs []error
		for i := len(rollbacks) - 1; i >= 0; i-- {
			if rbErr := rollbacks[i](cleanCtx); rbErr != nil {
				rollbackErrs = append(rollbackErrs, rbErr)
			}
		}
		return pluginapi.SubsessionLaunchResponse{}, combineLaunchRollbackErr(ctx, cause, rollbackErrs)
	}

	// 1. 原子建会话。
	created, err := c.cfg.Store.CreateWithOptions(ctx, createOpts)
	if err != nil {
		return pluginapi.SubsessionLaunchResponse{}, capimpl.MapErr(ctx, err)
	}
	pushRollback(func(cleanCtx context.Context) error {
		if delErr := c.cfg.Store.Delete(cleanCtx, created.ID); delErr != nil {
			// 因为删库补偿失败时新建会话可能仍留在库中，不得误发 OnSessionDeleted，
			// 须触发权威对账并将补偿错误连同原主错误码一起返回。
			if c.cfg.OnSessionReconcile != nil {
				c.cfg.OnSessionReconcile(cleanCtx, created.ID, delErr)
			}
			return fmt.Errorf("rollback delete session %s: %w", created.ID, delErr)
		}
		if c.cfg.OnSessionDeleted != nil {
			c.cfg.OnSessionDeleted(cleanCtx, created.ID)
		}
		return nil
	})
	if req.PeerInbound != "" {
		updated, pErr := c.cfg.Store.SetPeerInbound(ctx, created.ID, req.PeerInbound)
		if pErr != nil {
			return fail(pErr)
		}
		created = updated
	}

	// 2. 可选从来源会话复制截至 ForkUpToSeq（或 ToolCallID 之前）的历史记录与上下文快照，并剥离末尾未配对 tool_use。
	if req.ForkFromSessionID != "" {
		if err := forkRecordsIntoSession(ctx, c.cfg.Store, req.ForkFromSessionID, created.ID, req.ForkUpToSeq, req.ToolCallID); err != nil {
			return fail(err)
		}
	}

	// 3. 可选创建隔离工作树并运行初始化脚本（建树成功后立即压入移除工作树回滚，覆盖 SetCWD 与 init 脚本失败）。
	var wtRes WorktreeCreateResult
	if req.UseWorktree {
		wtRes, err = c.createLaunchWorktree(ctx, created, req)
		if err != nil {
			return fail(err)
		}
		pushRollback(func(cleanCtx context.Context) error {
			if rmErr := c.removeLaunchWorktree(cleanCtx, created.ID); rmErr != nil {
				return fmt.Errorf("rollback remove worktree %s: %w", created.ID, rmErr)
			}
			return nil
		})
		if wtRes.CWD != "" {
			if updated, sErr := c.cfg.Store.SetCWD(ctx, created.ID, wtRes.CWD); sErr != nil {
				return fail(sErr)
			} else {
				created = updated
			}
		}
		if req.RunWorktreeInit && c.cfg.RunWorktreeInit != nil {
			projRoot := cmp.Or(strings.TrimSpace(wtRes.ProjectRoot), strings.TrimSpace(req.CWD), strings.TrimSpace(createOpts.CWD))
			if initErr := c.cfg.RunWorktreeInit(ctx, created.ID, created.ProjectID, projRoot, cmp.Or(wtRes.CWD, wtRes.Root)); initErr != nil {
				return fail(initErr)
			}
		}
	}

	// 4. 可选 ReportBack 同源兄弟登记。
	if req.ReportBack && c.cfg.SpawnedReports != nil && req.ParentSessionID != "" {
		label := cmp.Or(req.OriginLabel, req.Name, req.Title, created.ID)
		c.cfg.SpawnedReports.RegisterSibling(req.ParentSessionID, created.ID, label)
		pushRollback(func(_ context.Context) error {
			c.cfg.SpawnedReports.ForgetSession(created.ID)
			return nil
		})
	}

	// 5. 可选角色工具边界与 TaskLedger 入账；受限会话强制登记策略，缺失处理器时拒绝启动。
	restricted := createOpts.Restricted
	if restricted && c.cfg.ApplyRolePolicy == nil {
		return fail(pluginapi.NewError(pluginapi.CodeUnsupported, "role policy handler is required for restricted session"))
	}
	if (restricted || hasRoleToolPolicy(req)) && c.cfg.ApplyRolePolicy != nil {
		if err := c.cfg.ApplyRolePolicy(ctx, buildRoleToolPolicy(ctx, created.ID, req)); err != nil {
			return fail(err)
		}
		if c.cfg.ClearRolePolicy != nil {
			pushRollback(func(cleanCtx context.Context) error {
				if clrErr := c.cfg.ClearRolePolicy(cleanCtx, created.ID); clrErr != nil {
					return fmt.Errorf("rollback clear role policy %s: %w", created.ID, clrErr)
				}
				return nil
			})
		}
	}
	var taskSnap *pluginapi.CollabTaskSnapshot
	if req.TaskID != "" && c.cfg.TaskLedger != nil {
		rec := buildLaunchTaskRecord(created, req)
		if err := c.cfg.TaskLedger.Upsert(rec); err != nil {
			return fail(err)
		}
		pushRollback(func(_ context.Context) error {
			_, _ = c.cfg.TaskLedger.DeleteForSession(created.ID) // TaskLedger 删除为内存操作，无持久失败分支
			return nil
		})
		if saved, ok := c.cfg.TaskLedger.Get(rec.ID); ok {
			snap := taskRecordToSnapshot(saved)
			taskSnap = &snap
		}
	}

	// 6. 先完成宿主会话登记与快照就位，再允许启动首轮，避免首轮读取到缺失的 CWD/模型/权限。
	if c.cfg.OnSessionCreated != nil {
		c.cfg.OnSessionCreated(ctx, created)
	}
	var turnID string
	if req.StartTurn {
		turnID, err = c.runStartTurn(ctx, SubsessionTurnRequest{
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
	return pluginapi.SubsessionLaunchResponse{
		OK: true, SessionID: created.ID, ParentSessionID: req.ParentSessionID, TaskID: req.TaskID,
		Title: created.Title, Name: req.Name, CWD: created.CWD, Model: created.Model,
		WorktreePath: wtRes.Root, WorktreeBranch: wtRes.Branch, WorktreeBase: wtRes.Base,
		TurnID: turnID, Task: taskSnap,
	}, nil
}

// Start 向已创建的子会话发送首轮、续跑或受控非人类实时插话（Steer=true），
// 并在开轮前对终态任务原子执行 BeginResume 清空上一轮旧产物，消除极快结束轮回传旧结果的竞态。
func (c *DefaultCollabSubsessionCoordinator) Start(
	ctx context.Context,
	req pluginapi.SubsessionStartRequest,
) (pluginapi.SubsessionStartResponse, error) {
	sid := strings.TrimSpace(req.SessionID)
	if !capimpl.IsSafeID(sid) {
		return pluginapi.SubsessionStartResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.subsession start requires valid sessionId")
	}
	prompt := strings.TrimSpace(req.Prompt)
	if !req.IsContinue && prompt == "" {
		return pluginapi.SubsessionStartResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.subsession start requires non-empty prompt")
	}
	inbound, err := NormalizePluginPeerInbound(req.PeerInbound)
	if err != nil {
		return pluginapi.SubsessionStartResponse{}, err
	}
	if err := c.ensureRestrictedPolicyReady(ctx, sid); err != nil {
		return pluginapi.SubsessionStartResponse{}, err
	}
	// 与 Launch 共享唯一权威启动策略规整与持久化语义：先落库再开轮/插话，落库失败则阻断执行。
	pol := LaunchPolicy{
		PermissionMode: NormalizePermissionMode(req.PermissionMode),
		ApprovalScope:  strings.TrimSpace(req.ApprovalScope),
		PeerInbound:    inbound,
	}
	if err := ApplyLaunchPolicy(ctx, c.cfg.Store, sid, pol); err != nil {
		return pluginapi.SubsessionStartResponse{}, err
	}
	tid := strings.TrimSpace(req.TaskID)
	if req.Steer {
		if prompt == "" {
			return pluginapi.SubsessionStartResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.subsession start with steer=true requires non-empty prompt")
		}
		if c.cfg.IsWaitingApproval != nil && c.cfg.IsWaitingApproval(ctx, sid) {
			return pluginapi.SubsessionStartResponse{}, pluginapi.NewError(
				pluginapi.CodePermissionDenied,
				"subagent is waiting for human approval; ask the user to respond in the approval panel instead of steering it",
			)
		}
		callerPlugin := CollabCallerPluginFromContext(ctx)
		parentSID := ""
		if c.cfg.Store != nil {
			if sum, sErr := c.cfg.Store.Get(ctx, sid); sErr == nil {
				parentSID = strings.TrimSpace(sum.ParentID())
				if callerPlugin != "" && strings.TrimSpace(sum.Owner) != "" && !strings.EqualFold(strings.TrimSpace(sum.Owner), callerPlugin) {
					return pluginapi.SubsessionStartResponse{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cannot steer a session owned by another plugin")
				}
			}
		}
		if c.cfg.SteerTurn != nil {
			steered, turnID, sErr := c.cfg.SteerTurn(ctx, SubsessionSteerRequest{
				SessionID:       sid,
				ParentSessionID: parentSID,
				CallerPluginID:  callerPlugin,
				Prompt:          prompt,
				TaskID:          tid,
			})
			if sErr != nil {
				return pluginapi.SubsessionStartResponse{}, capimpl.MapErr(ctx, sErr)
			}
			if steered {
				return pluginapi.SubsessionStartResponse{OK: true, SessionID: sid, TurnID: turnID, Steered: true}, nil
			}
			// 送达瞬间目标恰好刚跑完回到空闲：无缝退化为普通续跑开轮并返回 Steered=false。
		}
	}

	var (
		resumedFromTerminal bool
		prevTaskRec         delivery.TaskRecord
	)
	if tid != "" && c.cfg.TaskLedger != nil {
		if rec, ok := c.cfg.TaskLedger.Get(tid); ok && rec.State.IsTerminal() {
			prevTaskRec = rec
			if _, began := c.cfg.TaskLedger.BeginResume(tid, prompt); began {
				resumedFromTerminal = true
			}
		}
	}

	turnID, rawRes, err := c.startTurnWithRaw(ctx, SubsessionTurnRequest{
		SessionID:      sid,
		Prompt:         prompt,
		DisplayText:    strings.TrimSpace(req.DisplayText),
		Model:          strings.TrimSpace(req.Model),
		PermissionMode: pol.PermissionMode,
		ThinkingEffort: strings.TrimSpace(req.ThinkingEffort),
		IsContinue:     req.IsContinue,
		TaskID:         tid,
	})
	if err != nil {
		if resumedFromTerminal && c.cfg.TaskLedger != nil {
			_ = c.cfg.TaskLedger.Upsert(prevTaskRec)
		}
		return pluginapi.SubsessionStartResponse{}, capimpl.MapErr(ctx, err)
	}
	if tid != "" && c.cfg.TaskLedger != nil {
		if rec, ok := c.cfg.TaskLedger.Get(tid); ok && rec.State == delivery.TaskQueued {
			rec.State = delivery.TaskRunning
			if rec.StartedAt == 0 {
				rec.StartedAt = c.now().UnixMilli()
			}
			_ = c.cfg.TaskLedger.Upsert(rec) // 启动成功后最佳努力同步任务运行态
		}
	}
	return pluginapi.SubsessionStartResponse{OK: true, SessionID: sid, TurnID: turnID, Steered: false, Result: rawRes}, nil
}

func (c *DefaultCollabSubsessionCoordinator) now() time.Time {
	if c != nil && c.cfg.Clock != nil {
		return c.cfg.Clock()
	}
	return time.Now()
}

func (c *DefaultCollabSubsessionCoordinator) buildCreateOptions(ctx context.Context, req pluginapi.SubsessionLaunchRequest) session.CreateOptions {
	projID := req.ProjectID
	cwd := req.CWD
	if (projID == "" || cwd == "") && c.cfg.Store != nil {
		if srcID := cmp.Or(req.ParentSessionID, req.ForkFromSessionID); srcID != "" {
			if sum, err := c.cfg.Store.Get(ctx, srcID); err == nil {
				projID = cmp.Or(projID, sum.ProjectID)
				cwd = cmp.Or(cwd, sum.CWD)
			}
		}
	}
	permMode := req.PermissionMode
	if permMode == PermissionInherit {
		permMode = ""
	}
	scopeFlags := ScopeFlagsFromContext(ctx)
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
		Restricted:      scopeFlags.Restricted,
		IsolatedContext: scopeFlags.IsolatedContext,
		RequireWorktree: req.UseWorktree && scopeFlags.RequireWorktree,
	}
	if req.ParentSessionID == "" {
		opts.Owner = req.Owner
		return opts
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	// subagent/sidechat/child 以及非显式 spawn/top 且声明了 Owner 的有父会话请求均归属子会话，避免误落顶层 SpawnedFrom。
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

func (c *DefaultCollabSubsessionCoordinator) createLaunchWorktree(
	ctx context.Context,
	created session.Summary,
	req pluginapi.SubsessionLaunchRequest,
) (WorktreeCreateResult, error) {
	srcCWD := cmp.Or(strings.TrimSpace(created.CWD), strings.TrimSpace(req.CWD))
	if srcCWD == "" {
		return WorktreeCreateResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "useWorktree requires non-empty cwd")
	}
	wtReq := WorktreeCreateRequest{
		SessionID: created.ID, ProjectID: created.ProjectID, SourceCWD: srcCWD,
		BaseBranch: req.WorktreeBase, Branch: req.WorktreeBranch,
	}
	if c.cfg.CreateWorktree != nil {
		return c.cfg.CreateWorktree(ctx, wtReq)
	}
	if c.cfg.WorktreeCoord != nil && c.cfg.WorktreeCoord.Engine() != nil {
		rec, err := c.cfg.WorktreeCoord.Engine().Create(ctx, wt.CreateOptions{
			SessionID: wtReq.SessionID, ProjectID: wtReq.ProjectID,
			SourceCWD: wtReq.SourceCWD, BaseBranch: wtReq.BaseBranch,
		})
		if err != nil {
			return WorktreeCreateResult{}, err
		}
		st := wt.ProbeSession(ctx, rec)
		c.cfg.WorktreeCoord.SetRecordSnapshot(created.ID, rec, &st)
		return WorktreeCreateResult{
			CWD: rec.CWD, Root: rec.Root, Branch: rec.Branch, Base: rec.Base, ProjectRoot: rec.RepoRoot,
		}, nil
	}
	return WorktreeCreateResult{}, pluginapi.NewError(pluginapi.CodeUnsupported, "worktree creation handler is not configured")
}

func (c *DefaultCollabSubsessionCoordinator) removeLaunchWorktree(ctx context.Context, sessionID string) error {
	if c.cfg.RemoveWorktree != nil {
		return c.cfg.RemoveWorktree(ctx, sessionID)
	}
	if c.cfg.WorktreeCoord != nil {
		return c.cfg.WorktreeCoord.RemoveOnDelete(ctx, sessionID)
	}
	return nil
}

func (c *DefaultCollabSubsessionCoordinator) runStartTurn(ctx context.Context, req SubsessionTurnRequest) (string, error) {
	turnID, _, err := c.startTurnWithRaw(ctx, req)
	return turnID, err
}

func (c *DefaultCollabSubsessionCoordinator) startTurnWithRaw(ctx context.Context, req SubsessionTurnRequest) (string, json.RawMessage, error) {
	if c.cfg.StartTurn != nil {
		turnID, err := c.cfg.StartTurn(ctx, req)
		return turnID, nil, err
	}
	if c.cfg.SessionOps != nil {
		res, err := c.cfg.SessionOps.StartSession(ctx, req.SessionID, req.Prompt)
		if err != nil {
			return "", nil, err
		}
		raw, _ := capimpl.MarshalJSON(res)
		return "", raw, nil
	}
	return "", nil, pluginapi.NewError(pluginapi.CodeUnsupported, "subsession start handler is not configured")
}

func (c *DefaultCollabSubsessionCoordinator) ensureRestrictedPolicyReady(ctx context.Context, sid string) error {
	if c == nil || c.cfg.Store == nil || c.cfg.HasRolePolicy == nil {
		return nil
	}
	sum, err := c.cfg.Store.Get(ctx, sid)
	if err != nil || !sum.Restricted {
		return nil
	}
	if !c.cfg.HasRolePolicy(sid) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "restricted session role policy is missing or expired; create a new session")
	}
	return nil
}
