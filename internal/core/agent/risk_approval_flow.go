// risk_approval_flow.go 实现工具审批与多层拦截钩子的分阶段裁决管线，核心入口为 (*ToolContext).approveDecisionWithHooks。
package agent

import (
	"context"
	"encoding/json"
	"strings"

	"plume/internal/core/workspace/approval"
)

type approvalFlow struct {
	tc                  *ToolContext
	req                 ApprovalRequest
	origReason          string
	origDetail          string
	origAllowAlways     bool
	origIsEscalation    bool
	origMustAskHuman    bool
	origBypassNonExempt bool
	isInteraction       bool
	isProxy             bool
	evalOnceOnly        bool
	mode                PermissionMode
	attendance          approval.Attendance
	standingDisabled    bool
	check               ProtectedCheck
	protected           bool
	promptAllowBlocked  bool
	noStanding          bool
	preHooks            []Hook
	promptHooks         []Hook
	postHooks           []Hook
}

func (tc *ToolContext) approveDecisionWithHooks(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error) {
	if tc == nil {
		return ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	f := newApprovalFlow(tc, req)

	preDec := ToolApprovePass
	if !f.req.SkipPromptHooks {
		var denied bool
		preDec, denied = f.runHookChain(ctx, f.preHooks, func(h Hook, c context.Context, in ToolApproveInput) (ToolApproveResult, error) {
			return h.BeforeToolApprove(c, in)
		}, f.protected)
		if denied {
			return f.finish(ApprovalDecision{Verdict: VerdictDeny, Source: SourceHook}, nil)
		}
	}

	dec, appErr, earlyReturn := f.resolveGate(ctx, preDec)
	if earlyReturn {
		return f.finish(dec, appErr)
	}
	dec = f.applyPostHooks(ctx, dec)
	dec = f.persistAlwaysGrantIfEligible(dec)
	return f.finish(dec, appErr)
}

func newApprovalFlow(tc *ToolContext, req ApprovalRequest) *approvalFlow {
	if req.ID == "" {
		req.ID = newApprovalID()
	}
	if req.SessionID == "" {
		req.SessionID = tc.SessionID
	}
	if req.CallID == "" {
		req.CallID = tc.CallID
	}
	if len(req.ToolInput) == 0 && len(tc.CurrentToolInput) > 0 {
		req.ToolInput = append(json.RawMessage(nil), tc.CurrentToolInput...)
	}
	f := &approvalFlow{
		tc:                  tc,
		req:                 req,
		origReason:          req.Reason,
		origDetail:          req.Detail,
		origAllowAlways:     req.AllowAlways,
		origIsEscalation:    req.IsEscalation,
		origMustAskHuman:    req.MustAskHuman,
		origBypassNonExempt: req.BypassNonExempt,
		isInteraction:       req.ToolName == "ask_user" || req.ToolName == "submit_plan",
		isProxy:             strings.EqualFold(strings.TrimSpace(req.ToolName), ProxyToolCall),
		evalOnceOnly:        isEvalOnlyOnceSubject(req.Subject),
		mode:                approval.NormalizeMode(tc.Permission),
		attendance:          tc.Attendance,
		standingDisabled:    tc.DisableStandingGrants,
	}
	f.refreshGuard()
	f.preHooks, f.promptHooks, f.postHooks = splitApprovalHooks(tc.effectiveHooks())
	return f
}

func splitApprovalHooks(hooks []Hook) (preHooks, promptHooks, postHooks []Hook) {
	for _, h := range hooks {
		if h.BeforeHumanApprove != nil {
			promptHooks = append(promptHooks, h)
		}
		if h.BeforeToolApprove == nil {
			continue
		}
		if h.Order < DefaultApprovalHookOrder {
			preHooks = append(preHooks, h)
		} else {
			postHooks = append(postHooks, h)
		}
	}
	return preHooks, promptHooks, postHooks
}

func (f *approvalFlow) refreshGuard() {
	f.req.IsEscalation = f.origIsEscalation
	f.req.MustAskHuman = f.origMustAskHuman
	f.req.BypassNonExempt = f.origBypassNonExempt
	f.check = CheckProtectedToolInput(f.tc.Scope, f.mode, f.tc.EffectiveReadOnly, f.req.ToolName, f.req.ToolInput, &f.req)
	f.protected = f.check.Protected()
	f.promptAllowBlocked = f.protected || (!f.origAllowAlways && !f.isInteraction)
	f.noStanding = f.protected || f.standingDisabled || f.isProxy || f.evalOnceOnly || strings.TrimSpace(f.req.Subject) == ""
	f.req.IsEscalation = f.check.IsEscalation
	f.req.MustAskHuman = f.check.MustAskHuman
	f.req.BypassNonExempt = f.check.BypassNonExempt
	f.req.AllowAlways = f.origAllowAlways && !f.noStanding
}

func (f *approvalFlow) makeInput() ToolApproveInput {
	reqCopy := f.req
	if len(f.req.ToolInput) > 0 {
		reqCopy.ToolInput = append(json.RawMessage(nil), f.req.ToolInput...)
	}
	return ToolApproveInput{
		SessionID:      f.tc.SessionID,
		TurnID:         f.tc.TurnID,
		CallID:         f.req.CallID,
		CWD:            f.tc.Scope.CWD,
		PermissionMode: f.mode,
		ReadOnly:       f.tc.EffectiveReadOnly,
		Request:        reqCopy,
		IsEscalation:   f.check.IsEscalation,
		IsDataDirWrite: f.check.IsDataDirWrite,
		Protected:      f.protected,
	}
}

func (f *approvalFlow) finish(dec ApprovalDecision, retErr error) (ApprovalDecision, error) {
	if dec.Source != SourceAlwaysGrant {
		observeApproval(f.tc, f.req, dec.Approved(), retErr)
	}
	return dec, retErr
}

func (f *approvalFlow) runHookChain(
	ctx context.Context,
	hooks []Hook,
	invoke func(Hook, context.Context, ToolApproveInput) (ToolApproveResult, error),
	blockAllow bool,
) (ToolApproveDecision, bool) {
	decision := ToolApprovePass
	for _, h := range hooks {
		res, err := invoke(h, ctx, f.makeInput())
		if err != nil {
			continue
		}
		f.req.Reason = appendPreservingOriginal(f.origReason, f.req.Reason, res.AppendReason)
		f.req.Detail = appendPreservingOriginal(f.origDetail, f.req.Detail, res.AppendDetail)
		switch res.Decision {
		case ToolApproveDeny:
			return ToolApproveDeny, true
		case ToolApproveAsk:
			decision = ToolApproveAsk
		case ToolApproveAllow:
			if !blockAllow && decision != ToolApproveAsk {
				decision = ToolApproveAllow
			}
		}
	}
	return decision, false
}

func (f *approvalFlow) resolveGate(ctx context.Context, preDec ToolApproveDecision) (ApprovalDecision, error, bool) {
	for {
		if dec, ok := f.tryAutoDecision(preDec); ok {
			return dec, nil, false
		}
		if dec, early, ok := f.tryPromptHooks(ctx); ok {
			return dec, nil, early
		}
		dec, appErr, outcome := f.askHumanOrRejudge(ctx)
		switch outcome {
		case humanGateRejudgeLoop:
			continue
		case humanGateEarlyReturn:
			return dec, appErr, true
		default:
			return dec, appErr, false
		}
	}
}

func (f *approvalFlow) tryAutoDecision(preDec ToolApproveDecision) (ApprovalDecision, bool) {
	switch {
	case !f.req.SkipPromptHooks && !f.noStanding && preDec != ToolApproveAsk && f.tc.hasAlwaysGrant(f.req):
		return ApprovalDecision{Verdict: VerdictAllowAlways, Source: SourceAlwaysGrant}, true
	case !f.req.SkipPromptHooks && !f.protected && preDec == ToolApproveAllow:
		return ApprovalDecision{Verdict: VerdictAllowOnce, Source: SourceHook}, true
	case !f.req.SkipPromptHooks && !f.promptAllowBlocked && preDec != ToolApproveAsk && f.tc.consumePreApproval(f.req.CallID, f.req.ToolName, f.req.ToolInput):
		return ApprovalDecision{Verdict: VerdictAllowOnce, Source: SourceHook}, true
	case f.mode == PermissionBypass && !f.req.BypassNonExempt && !f.tc.EffectiveReadOnly:
		return ApprovalDecision{Verdict: VerdictAllowOnce, Source: SourceBypass}, true
	case f.attendance == approval.AttendanceUnattended:
		return ApprovalDecision{Verdict: VerdictDeny, Source: SourceAutoBlocked}, true
	case f.tc.approver == nil:
		return ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}, true
	default:
		return ApprovalDecision{}, false
	}
}

func (f *approvalFlow) tryPromptHooks(ctx context.Context) (ApprovalDecision, bool, bool) {
	if f.req.SkipPromptHooks || f.isInteraction || len(f.promptHooks) == 0 {
		return ApprovalDecision{}, false, false
	}
	promptDec, denied := f.runHookChain(ctx, f.promptHooks, func(h Hook, c context.Context, in ToolApproveInput) (ToolApproveResult, error) {
		return h.BeforeHumanApprove(c, in)
	}, f.promptAllowBlocked)
	if denied {
		return ApprovalDecision{Verdict: VerdictDeny, Source: SourceHook}, true, true
	}
	if !f.promptAllowBlocked && promptDec == ToolApproveAllow {
		return ApprovalDecision{Verdict: VerdictAllowOnce, Source: SourceHook}, false, true
	}
	return ApprovalDecision{}, false, false
}

type humanGateOutcome uint8

const (
	humanGateDone humanGateOutcome = iota
	humanGateRejudgeLoop
	humanGateEarlyReturn
)

func (f *approvalFlow) askHumanOrRejudge(ctx context.Context) (ApprovalDecision, error, humanGateOutcome) {
	humanDec, appErr := f.tc.approver(ctx, f.req)
	switch {
	case appErr == nil && humanDec.Verdict == VerdictRejudge && f.req.Rejudge:
		// 卡挂着时用户切了档或同会话刚签发新授权：清空旧预批准并交回发起方按最新状态从头重判。
		f.tc.ClearPreApproval()
		f.tc.SyncPermission()
		return ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}, ErrPermissionChanged, humanGateEarlyReturn
	case appErr == nil && humanDec.Verdict == VerdictRejudge:
		// 不自行重判的发起方在此按最新实时档位、值守态与已落盘授权重走闸门，不改写共享 tc.Permission。
		f.tc.ClearPreApproval()
		if liveRes, _, changed := f.tc.liveMode(); changed {
			f.mode = liveRes.Mode
			f.attendance = liveRes.Attendance
			f.standingDisabled = liveRes.MaxGrant == approval.GrantOnce
			f.refreshGuard()
		}
		return ApprovalDecision{}, nil, humanGateRejudgeLoop
	case appErr != nil:
		return ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}, appErr, humanGateDone
	case humanDec.Approved():
		return clampApprovedDecision(humanDec, f.req.AllowAlways, f.noStanding), nil, humanGateDone
	default:
		return ApprovalDecision{Verdict: VerdictDeny, Feedback: strings.TrimSpace(humanDec.Feedback), Source: SourceHuman}, nil, humanGateDone
	}
}

func (f *approvalFlow) applyPostHooks(ctx context.Context, dec ApprovalDecision) ApprovalDecision {
	// Order >= 1000 的内层钩子在本体 plume.approval 之后执行：可补充记录或收紧为 deny，绝不可翻盘人工 deny 或放行受保护请求。
	for _, h := range f.postHooks {
		res, err := h.BeforeToolApprove(ctx, f.makeInput())
		if err != nil {
			continue
		}
		f.req.Reason = appendPreservingOriginal(f.origReason, f.req.Reason, res.AppendReason)
		f.req.Detail = appendPreservingOriginal(f.origDetail, f.req.Detail, res.AppendDetail)
		if res.Decision == ToolApproveDeny && dec.Approved() {
			dec = ApprovalDecision{Verdict: VerdictDeny, Source: SourceHook}
		}
	}
	return dec
}

func (f *approvalFlow) persistAlwaysGrantIfEligible(dec ApprovalDecision) ApprovalDecision {
	// 仅在后置钩子通过、非受保护红线且人工明确选了永久授权时才落盘写入，写成功后再触发同会话同类待审卡联审。
	eligible := dec.Approved() &&
		dec.Source == SourceHuman &&
		dec.Verdict == VerdictAllowAlways &&
		!f.noStanding &&
		!f.req.MustAskHuman &&
		!f.req.IsEscalation &&
		!f.req.BypassNonExempt
	if !eligible {
		return dec
	}
	grant, saveErr := f.tc.saveAlwaysGrant(f.req)
	if saveErr != nil {
		dec.Verdict = VerdictAllowOnce
		if f.tc.onGrantSaveError != nil {
			f.tc.onGrantSaveError(saveErr)
		}
		return dec
	}
	if grant.Subject != "" && f.tc.onGrantCommitted != nil {
		f.tc.onGrantCommitted(f.tc.SessionID, grant)
	}
	return dec
}
