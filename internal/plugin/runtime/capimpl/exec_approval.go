// exec_approval.go 实现沙箱命令授权入口（process.exec / process.escalate）与强命名空间隔离审批（approval.request / approval.ask_layer）。
package capimpl

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/plugin/host/capgate"
)

type execRequest struct {
	Command       string            `json:"command"`
	Args          []string          `json:"args,omitempty"`
	CWD           string            `json:"cwd,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	TimeoutMs     int               `json:"timeoutMs,omitempty"`
	RecordChanges bool              `json:"recordChanges,omitempty"`
	Reason        string            `json:"reason,omitempty"`
	Description   string            `json:"description,omitempty"`
}

type execResult struct {
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	TimedOut bool   `json:"timedOut,omitempty"`
}

func (r *Router) handleProcessExec(ctx context.Context, req capgate.Request, isEscalate bool) (json.RawMessage, error) {
	binding, err := r.resolveCallBinding(req)
	if err != nil {
		return nil, err
	}
	tc := cloneToolContextForRequest(binding.ToolCtx, req.CallID, "")
	if !isSafePluginID(req.Caller.PluginID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid caller pluginId")
	}
	var in execRequest
	if err := DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	fullCmd := buildShellCommand(in.Command, in.Args)
	if fullCmd == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.exec requires command")
	}
	cwd, err := resolveExecCWD(tc.Scope, in.CWD, isEscalate)
	if err != nil {
		return nil, err
	}

	dec := approval.EvaluateBash(tc.Scope, fullCmd, approval.PermissionMode(tc.Permission), tc.EffectiveReadOnly, isEscalate, in.Reason)
	if dec.Denied {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, dec.DenyMessage)
	}
	dec, guard := agent.GuardReadOnlyCommand(ctx, dec, approval.PermissionMode(tc.Permission), fullCmd, tc.Scope.CWD, cwd)

	maxGrant := dec.MaxGrant
	if dec.MustAskHuman || dec.BypassNonExempt || isEscalate || req.Caller.StewardActive || tc.DisableStandingGrants {
		maxGrant = approval.GrantOnce
	}
	subject := strings.TrimSpace(dec.Subject)
	if maxGrant == approval.GrantOnce {
		subject = ""
	}
	var readableSecrets []string
	// 先完成审批闸门阻塞等待，再进入 runSandboxedCommand 启动命令超时计时，确保等待人工审批期间不扣减命令执行超时预算。
	if dec.NeedAsk {
		title := "确认执行插件命令"
		if isEscalate {
			title = "确认提权执行插件命令"
		}
		reason := firstNonEmpty(dec.Reason, in.Reason, "插件请求执行受控命令")
		appDec, aErr := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:        string(req.Capability),
			Title:           title,
			Summary:         firstNonEmpty(in.Description, fullCmd),
			Reason:          reason,
			Detail:          fullCmd,
			Subject:         subject,
			Plugin:          agent.FormatPluginGrantNamespace(req.Caller.PluginID, binding.EngineID),
			AllowAlways:     maxGrant == approval.GrantAlways && subject != "",
			IsEscalation:    isEscalate,
			MustAskHuman:    dec.MustAskHuman || isEscalate,
			BypassNonExempt: dec.BypassNonExempt,
		})
		if aErr != nil {
			return nil, mapApproveError(ctx, aErr)
		}
		if !appDec.Approved() {
			if appDec.Source == agent.SourceAutoBlocked {
				return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, approval.BlockedMessage(reason))
			}
			if appDec.HasFeedback() {
				return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "command execution denied by user: "+strings.TrimSpace(appDec.Feedback))
			}
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "command execution denied by user")
		}
		approvedScope := tc.Scope
		approvedScope.CWD = cwd
		readableSecrets = agent.ApprovedSecretPaths(dec, appDec, fullCmd, approvedScope)
	}

	effectiveDataDir := firstNonEmpty(tc.Scope.DataDir, r.dataDir)
	policy := sandbox.Policy{
		Mode:            sandbox.Mode(dec.Sandbox),
		WorkspaceRoot:   tc.Scope.CWD,
		ScratchDirs:     tc.Scope.ScratchDirs,
		DataDir:         effectiveDataDir,
		ReadOnlyGuard:   guard,
		ReadableSecrets: readableSecrets,
	}
	return r.runSandboxedCommand(ctx, tc, req.SessionID, policy, fullCmd, cwd, in)
}

func (r *Router) handleApprovalRequest(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	binding, err := r.resolveCallBinding(req)
	if err != nil {
		return nil, err
	}
	if !isSafePluginID(req.Caller.PluginID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid caller pluginId")
	}
	var in pluginapi.ApproveRequest
	if err := DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	if err := pluginapi.ValidateApproveRequest(in); err != nil {
		return nil, err
	}

	tcCopy := cloneToolContextForRequest(binding.ToolCtx, req.CallID, in.RequestID)
	if r.isMCPVerifiedBypass(req, binding, tcCopy, in) {
		return MarshalJSON(pluginapi.ApproveResult{Decision: pluginapi.ApproveDecisionAutoAllowed})
	}

	scope := tcCopy.Scope
	if strings.TrimSpace(scope.DataDir) == "" && r.dataDir != "" {
		scope.DataDir = r.dataDir
	}
	eval, err := evaluateStructuredApproval(scope, tcCopy, req.Caller, req.Capability == pluginapi.CapApprovalAskLayer, in)
	if err != nil {
		return nil, err
	}
	if eval.denied {
		return MarshalJSON(pluginapi.ApproveResult{
			Decision: pluginapi.ApproveDecisionPolicyDeny,
			Reason:   eval.denyReason,
		})
	}
	if !eval.needAsk {
		return MarshalJSON(pluginapi.ApproveResult{Decision: pluginapi.ApproveDecisionAutoAllowed})
	}

	title := firstNonEmpty(in.Title, in.Action, string(in.Op))
	summary := firstNonEmpty(in.Description, in.Command, firstNonEmpty(in.Paths...), title)
	reason := firstNonEmpty(eval.reason, in.Reason, in.Description)
	detail := firstNonEmpty(in.Command, strings.Join(cleanApprovalPaths(in.Paths), "\n"), strings.TrimSpace(string(in.Details)))
	mustAsk := eval.mustAskHuman || in.ForceHuman
	subject := strings.TrimSpace(eval.subject)
	maxGrant := eval.maxGrant
	if subject == "" || mustAsk || eval.isEscalation || eval.bypassNonExempt || req.Caller.StewardActive || tcCopy.DisableStandingGrants {
		maxGrant = approval.GrantOnce
		subject = ""
	}
	// 硬安全不变量：由宿主从权威绑定上下文构造 pluginID[/engineID] 命名空间，绝不采信插件伪造字段；
	// 全部审批统一汇入唯一闸门 tcCopy.Approve，不再在网关层做二次权限模式分支。
	grantNS := agent.FormatPluginGrantNamespace(req.Caller.PluginID, binding.EngineID)
	dec, aErr := tcCopy.Approve(ctx, agent.ApprovalRequest{
		ToolName:        firstNonEmpty(in.ToolName, in.Action, string(req.Capability)),
		Title:           title,
		Summary:         summary,
		Reason:          reason,
		Detail:          detail,
		DiffPath:        in.DiffPath,
		DiffOld:         in.DiffOld,
		DiffNew:         in.DiffNew,
		Subject:         subject,
		Plugin:          grantNS,
		AllowAlways:     maxGrant == approval.GrantAlways && subject != "",
		IsEscalation:    eval.isEscalation,
		MustAskHuman:    mustAsk,
		BypassNonExempt: eval.bypassNonExempt,
	})
	if aErr != nil {
		return nil, mapApproveError(ctx, aErr)
	}
	return MarshalJSON(mapApprovalDecisionToWire(dec, reason))
}

func mapApprovalDecisionToWire(dec agent.ApprovalDecision, reason string) pluginapi.ApproveResult {
	switch dec.Verdict {
	case agent.VerdictAllowAlways:
		return pluginapi.ApproveResult{Decision: pluginapi.ApproveDecisionAlwaysAllow}
	case agent.VerdictAllowOnce:
		if dec.Source == agent.SourceBypass {
			return pluginapi.ApproveResult{Decision: pluginapi.ApproveDecisionAutoAllowed}
		}
		return pluginapi.ApproveResult{Decision: pluginapi.ApproveDecisionAllowOnce}
	default:
		if dec.Source == agent.SourceAutoBlocked {
			return pluginapi.ApproveResult{
				Decision: pluginapi.ApproveDecisionPolicyDeny,
				Reason:   approval.BlockedMessage(approval.BlockedReason(reason)),
			}
		}
		return pluginapi.ApproveResult{
			Decision:  pluginapi.ApproveDecisionDenied,
			Feedback:  strings.TrimSpace(dec.Feedback),
			Interrupt: dec.Source == agent.SourceHuman && !dec.HasFeedback(),
		}
	}
}
