// session_manage.go 实现 capext.SessionManageOps 受控审批/问答决议以及隔离 HTML/原生视图的人工请求决议
// （严格守卫 must_ask_human、提权与数据目录红线）。
package capabilities

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/workspace"
	"plume/internal/plugin/runtime/capext"
)

// SessionManageDeps 汇集构造会话管理审批宿主所需的桌面状态、审批结算与工作区范围窄回调。
type SessionManageDeps struct {
	App             *state.App
	TurnHost        *turnhost.Host
	DataDir         string
	ResolveApproval func(approvalID string, decision agent.ApprovalDecision)
	ScopeForSession func(sessionID string) workspace.Scope
}

// SessionManageHost 统一承接已获 session.manage 授权插件的审批/问答决议（capext.SessionManageOps）
// 与隔离视图人工请求决议，强制执行自保护与提权安全红线。
type SessionManageHost struct {
	app      *state.App
	turnHost *turnhost.Host
	dataDir  string
	deps     SessionManageDeps
}

var _ capext.SessionManageOps = (*SessionManageHost)(nil)

var sessionManageApprovalDecisions = map[string]agent.ApprovalDecision{
	"once":         {Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman},
	"allow_once":   {Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman},
	"always":       {Verdict: agent.VerdictAllowAlways, Source: agent.SourceHuman},
	"always_allow": {Verdict: agent.VerdictAllowAlways, Source: agent.SourceHuman},
	"reject":       {Verdict: agent.VerdictDeny, Source: agent.SourceHuman},
	"deny":         {Verdict: agent.VerdictDeny, Source: agent.SourceHuman},
}

// NewSessionManageHost 构造会话管理审批与人工请求决议宿主实例。
func NewSessionManageHost(deps SessionManageDeps) *SessionManageHost {
	dataDir := strings.TrimSpace(deps.DataDir)
	if dataDir == "" && deps.App != nil {
		dataDir = ResolveAppDataDir(deps.App)
	}
	return &SessionManageHost{
		app:      deps.App,
		turnHost: deps.TurnHost,
		dataDir:  dataDir,
		deps:     deps,
	}
}

func (s *SessionManageHost) ui(ctx context.Context, fn func() error) (err error) {
	if s == nil || s.app == nil || s.app.RT == nil {
		return ErrUIControllerUnavailable
	}
	if !s.app.RT.CallUI(ctx, func() { err = fn() }) {
		return UIDispatchErr(ctx)
	}
	return err
}

func (s *SessionManageHost) resolvedDataDir() string {
	if s == nil {
		return ""
	}
	if s.dataDir != "" {
		return s.dataDir
	}
	return ResolveAppDataDir(s.app)
}

func (s *SessionManageHost) approvalScope(sessionID string) workspace.Scope {
	var scope workspace.Scope
	if s != nil && s.deps.ScopeForSession != nil {
		scope = s.deps.ScopeForSession(sessionID)
	} else if s != nil && s.app != nil {
		scope.CWD = strings.TrimSpace(s.app.SessionCWD(sessionID))
		if proj := s.app.ProjectForSession(sessionID); proj != nil {
			scope.ExtraRoots = proj.ExtraFolders()
		}
	}
	if s != nil && s.app != nil {
		if sum, ok := s.app.FindSession(sessionID); ok && sum.RequireWorktree {
			scope.ExtraRoots = nil
		}
	}
	scope.DataDir = cmp.Or(strings.TrimSpace(scope.DataDir), s.resolvedDataDir())
	return scope
}

// RespondApproval 核验已授权插件对审批项的决定：遵循 Plume 原本的审批能力与自保护红线，
// 严格校验会话归属、请求类型与重复答复，受保护审批只允许拒绝，非 AllowAlways 项禁止常驻授权。
func (s *SessionManageHost) RespondApproval(ctx context.Context, pid, sid, approvalID, decision string) error {
	cleanID := strings.TrimSpace(approvalID)
	if cleanID == "" {
		return fmt.Errorf("approval id is required: %w", os.ErrInvalid)
	}
	dec, ok := sessionManageApprovalDecisions[strings.ToLower(strings.TrimSpace(decision))]
	if !ok {
		return fmt.Errorf("unsupported session.manage approval decision %q: %w", decision, os.ErrPermission)
	}
	return s.ui(ctx, func() error {
		if s.deps.ResolveApproval == nil {
			return ErrUIControllerUnavailable
		}
		pa := findPendingApproval(s.app.AgentRuntime.Approvals(), sid, cleanID)
		if pa == nil || pa.Answering {
			return fmt.Errorf("approval %q not found: %w", cleanID, os.ErrNotExist)
		}
		if pa.Kind != "" && pa.Kind != statewf.RequestKindApproval {
			return fmt.Errorf("request %q is not an approval request: %w", cleanID, os.ErrPermission)
		}
		if dec.Approved() && s.IsProtectedPluginApproval(pa) {
			return fmt.Errorf("plugin cannot approve escalation or protected data-dir request: %w", os.ErrPermission)
		}
		if dec.Verdict == agent.VerdictAllowAlways && !pa.Req.AllowAlways {
			return fmt.Errorf("always_allow is forbidden for this approval: %w", os.ErrPermission)
		}
		if pa.Req.RecordAnswerer != nil {
			pa.Req.RecordAnswerer(pid)
		}
		s.deps.ResolveApproval(cleanID, dec)
		return nil
	})
}

// AnswerHuman 核验会话归属与请求类型后，以已授权插件身份回复待处理的问答或计划审批请求。
func (s *SessionManageHost) AnswerHuman(ctx context.Context, pid, sid, reqID string, answer json.RawMessage) error {
	cleanID := strings.TrimSpace(reqID)
	if cleanID == "" {
		return fmt.Errorf("human request id is required: %w", os.ErrInvalid)
	}
	return s.ui(ctx, func() error {
		target := findPendingApproval(s.app.AgentRuntime.Approvals(), sid, cleanID)
		if target == nil || target.Answering {
			return fmt.Errorf("human request %q not found: %w", cleanID, os.ErrNotExist)
		}
		switch target.Kind {
		case statewf.RequestKindPlan:
			var r statewf.PlanReply
			if err := json.Unmarshal(answer, &r); err != nil {
				return err
			}
			target.AnsweredBy = pid
			turnhost.ResolvePlanApproval(s.app, s.turnHost, cleanID, r)
			return nil
		case statewf.RequestKindQuestion:
			r, err := decodeQuestionReplyPayload(target.AskPayload, answer, false)
			if err != nil {
				return err
			}
			target.AnsweredBy = pid
			turnhost.ResolveAskUser(s.app, s.turnHost, cleanID, r)
			return nil
		default:
			return fmt.Errorf("request %q is not a human question or plan request: %w", cleanID, os.ErrPermission)
		}
	})
}

// ResolvePluginUIRequest 统一处理隔离 HTML 视图经 window.plume.resolveRequest 提交的人工审批、问答与计划决议。
// 全程经受控 UI 调度器执行，严格校验调用方 pluginID/surfaceID 归属，拦阻重复答复、跨插件越权与
// 受限/外部归属会话的外部 Bridge 裁决，并守卫受保护审批与常驻授权边界。
func (s *SessionManageHost) ResolvePluginUIRequest(
	ctx context.Context,
	pluginID, surfaceID, requestID, decision string,
	payload json.RawMessage,
) (json.RawMessage, error) {
	pid := strings.TrimSpace(pluginID)
	surfID := strings.TrimSpace(surfaceID)
	reqID := strings.TrimSpace(requestID)
	if s == nil || s.app == nil || s.app.RT == nil {
		return nil, errors.New("host runtime unavailable")
	}
	if reqID == "" {
		return nil, errors.New("requestId is required")
	}
	if err := s.ui(ctx, func() error {
		if pid == "" || surfID == "" {
			return fmt.Errorf("pluginId and surfaceId are required: %w", os.ErrPermission)
		}
		if strings.HasPrefix(surfID, "ext:") {
			suffix, owned := strings.CutPrefix(surfID, "ext:"+pid+":")
			if !owned || strings.TrimSpace(suffix) == "" {
				return fmt.Errorf("surface %q does not belong to plugin %q: %w", surfID, pid, os.ErrPermission)
			}
		}
		pa := findPendingApproval(s.app.AgentRuntime.Approvals(), "", reqID)
		if pa == nil || pa.Answering {
			return fmt.Errorf("request %q not found: %w", reqID, os.ErrNotExist)
		}
		if !s.canPluginResolvePendingRequest(pid, pa) {
			return fmt.Errorf("plugin %q is not authorized to resolve request %q: %w", pid, reqID, os.ErrPermission)
		}
		dec := strings.ToLower(strings.TrimSpace(decision))
		trimmed := bytes.TrimSpace(payload)
		switch pa.Kind {
		case "", statewf.RequestKindApproval:
			if s.deps.ResolveApproval == nil {
				return ErrUIControllerUnavailable
			}
			resolved, err := s.ResolvePluginApprovalDecision(pa, dec, trimmed)
			if err != nil {
				return err
			}
			s.deps.ResolveApproval(reqID, resolved)
			return nil
		case statewf.RequestKindQuestion:
			r, err := decodeQuestionReplyPayload(pa.AskPayload, trimmed, dec == "decline")
			if err != nil {
				return err
			}
			turnhost.ResolveAskUser(s.app, s.turnHost, reqID, r)
			return nil
		case statewf.RequestKindPlan:
			var r statewf.PlanReply
			if dec == "decline" {
				r.Action = workflow.PlanDecisionDecline
			} else {
				if len(trimmed) > 0 && json.Unmarshal(trimmed, &r) != nil {
					return errors.New("invalid plan reply payload")
				}
				switch {
				case dec == "allowauto":
					r.Action = workflow.PlanDecisionApprove
					r.EnableAuto = true
				case r.Action == "" && strings.TrimSpace(r.Feedback) == "":
					r.Action = workflow.PlanDecisionApprove
				}
			}
			turnhost.ResolvePlanApproval(s.app, s.turnHost, reqID, r)
			return nil
		default:
			return fmt.Errorf("unsupported request kind %q", pa.Kind)
		}
	}); err != nil {
		return nil, err
	}
	b, err := json.Marshal(map[string]any{
		"ok":        true,
		"requestId": reqID,
		"decision":  decision,
	})
	return json.RawMessage(b), err
}

// ResolvePluginApprovalDecision 须在主线程调用：解析插件视图提交的审批决定，
// 对受保护审批（must_ask_human/提权/数据目录）拦截放行，并在未允许常驻授权时阻断 always_allow。
func (s *SessionManageHost) ResolvePluginApprovalDecision(
	pa *state.PendingApproval,
	dec string,
	trimmed []byte,
) (agent.ApprovalDecision, error) {
	if len(trimmed) > 0 && (dec == "" || dec == "answer") {
		var body map[string]string
		if json.Unmarshal(trimmed, &body) == nil && strings.TrimSpace(body["decision"]) != "" {
			dec = strings.ToLower(strings.TrimSpace(body["decision"]))
		}
	}
	switch dec {
	case "decline", "deny", "reject":
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, nil
	case "answer", "allow_once", "once", "":
		if s.IsProtectedPluginApproval(pa) {
			return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, fmt.Errorf("protected approval cannot be approved by plugin: %w", os.ErrPermission)
		}
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
	case "allowauto", "always_allow", "always":
		if s.IsProtectedPluginApproval(pa) || pa == nil || !pa.Req.AllowAlways {
			return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, fmt.Errorf("always_allow is forbidden for this approval: %w", os.ErrPermission)
		}
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowAlways, Source: agent.SourceHuman}, nil
	default:
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, fmt.Errorf("unsupported approval decision %q", dec)
	}
}

// IsProtectedPluginApproval 须在主线程调用：判定目标审批是否触及提权、must_ask_human 或 Plume 自保护红线。
func (s *SessionManageHost) IsProtectedPluginApproval(pa *state.PendingApproval) bool {
	if pa == nil || pa.Req.IsEscalation || pa.Req.MustAskHuman || pa.Req.BypassNonExempt {
		return true
	}
	scope := s.approvalScope(pa.Req.SessionID)
	check := agent.CheckProtectedToolInput(scope, agent.PermissionAuto, false, pa.Req.ToolName, pa.Req.ToolInput, &pa.Req)
	return check.Protected()
}

func (s *SessionManageHost) canPluginResolvePendingRequest(pluginID string, pa *state.PendingApproval) bool {
	if s == nil || s.app == nil || pa == nil || pluginID == "" {
		return false
	}
	reqSID := strings.TrimSpace(pa.Req.SessionID)
	// 无法确认归属时不得将请求视为普通无主会话。
	sum, ok := s.app.FindSession(reqSID)
	if reqSID == "" || !ok {
		return false
	}
	owner := strings.TrimSpace(sum.Owner)
	if sum.Restricted {
		// 受限会话的审批、问答与计划严禁经外部插件 Bridge 裁决，必须由宿主原生待办卡由用户亲自完成。
		return false
	}
	if owner == "" {
		return true
	}
	// 非空 Owner 会话（含 plume.* 内置与 com.plumeai.* 官方市场插件）仅允许其自身裁决对应非受限请求。
	return strings.EqualFold(owner, pluginID)
}

func findPendingApproval(list []*state.PendingApproval, sid, id string) *state.PendingApproval {
	for _, pa := range list {
		if pa != nil && pa.Req.ID == id && (sid == "" || pa.Req.SessionID == sid) {
			return pa
		}
	}
	return nil
}

func decodeQuestionReplyPayload(askPayload *workflow.AskUserInput, raw json.RawMessage, declined bool) (workflow.AskUserReply, error) {
	if declined {
		return workflow.AskUserReply{Outcome: workflow.AskOutcomeDismissed}, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return workflow.AskUserReply{Outcome: workflow.AskOutcomeAnswered}, nil
	}
	var reply workflow.AskUserReply
	if err := json.Unmarshal(trimmed, &reply); err == nil && reply.Outcome != "" {
		if reply.Outcome == workflow.AskOutcomeRepliedInChat && strings.TrimSpace(reply.ChatMessage) == "" {
			return workflow.AskUserReply{}, errors.New("question chatMessage cannot be empty")
		}
		return reply, nil
	}
	var scalar string
	if err := json.Unmarshal(trimmed, &scalar); err == nil {
		if askPayload != nil && len(askPayload.Questions) > 0 {
			text := strings.TrimSpace(scalar)
			if text == "" {
				return workflow.AskUserReply{}, errors.New("question answer cannot be empty")
			}
			// 因为非 q1 题号的单题自由文本需要对齐原 QuestionID，而多题或禁自定义输入的选项/数字题
			// 无法直接映射到单条 CustomText，所以前者对齐真实 ID，后者统一走 replied_in_chat。
			if len(askPayload.Questions) == 1 && askPayload.Questions[0].EffectiveKind() == workflow.AskKindText {
				qid := cmp.Or(strings.TrimSpace(askPayload.Questions[0].ID), "q1")
				return workflow.AskUserReply{
					Outcome: workflow.AskOutcomeAnswered,
					Answers: []workflow.AskAnswer{{QuestionID: qid, CustomText: text}},
				}, nil
			}
			return workflow.AskUserReply{
				Outcome:     workflow.AskOutcomeRepliedInChat,
				ChatMessage: text,
			}, nil
		}
		return workflow.AskUserReply{
			Outcome: workflow.AskOutcomeAnswered,
			Answers: []workflow.AskAnswer{{QuestionID: "q1", CustomText: scalar}},
		}, nil
	}
	// 自定义插件 request_card（如远程命令编辑卡）可直接回传结构化载荷，校验合法 JSON 后原样装入单轨 CustomText。
	if !json.Valid(trimmed) {
		return workflow.AskUserReply{}, errors.New("invalid question reply payload")
	}
	return workflow.AskUserReply{
		Outcome: workflow.AskOutcomeAnswered,
		Answers: []workflow.AskAnswer{{QuestionID: "q1", CustomText: string(trimmed)}},
	}, nil
}
