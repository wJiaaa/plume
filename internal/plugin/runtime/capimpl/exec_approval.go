// exec_approval.go 实现沙箱命令授权入口（process.exec / process.escalate）、强命名空间隔离审批（approval.request）与 30 分钟非审批提问（human.request）。
package capimpl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/plugin/host/capgate"
)

const humanRequestMaxBudget = 30 * time.Minute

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

type approvalReqPayload struct {
	Title       string          `json:"title"`
	Summary     string          `json:"summary,omitempty"`
	Description string          `json:"description,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	Detail      string          `json:"detail,omitempty"`
	Action      string          `json:"action,omitempty"`
	Risk        string          `json:"risk,omitempty"`
	ToolName    string          `json:"toolName,omitempty"`
	Subject     string          `json:"subject,omitempty"`
	AllowAlways bool            `json:"allowAlways,omitempty"`
	DiffPath    string          `json:"diffPath,omitempty"`
	DiffOld     string          `json:"diffOld,omitempty"`
	DiffNew     string          `json:"diffNew,omitempty"`
	Details     json.RawMessage `json:"details,omitempty"`
	// Plugin 故意解析但永不采信，防止外部插件伪造核心命名空间绕过「以后不再问」。
	Plugin string `json:"plugin,omitempty"`
}

type approveResult struct {
	Approved bool   `json:"approved"`
	Always   bool   `json:"always,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type humanReqPayload struct {
	Kind        string          `json:"kind,omitempty"`
	Title       string          `json:"title,omitempty"`
	Question    string          `json:"question,omitempty"`
	Placeholder string          `json:"placeholder,omitempty"`
	Options     json.RawMessage `json:"options,omitempty"`
	Multiline   bool            `json:"multiline,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

type humanRespResult struct {
	Answered bool            `json:"answered"`
	Answer   string          `json:"answer,omitempty"`
	Declined bool            `json:"declined,omitempty"`
	Expired  bool            `json:"expired,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
}

func (r *Router) handleProcessExec(ctx context.Context, req capgate.Request, isEscalate bool) (json.RawMessage, error) {
	tc, err := r.requireToolContext(req.CallID)
	if err != nil {
		return nil, err
	}
	if !isSafePluginID(req.Caller.PluginID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid caller pluginId")
	}
	var in execRequest
	if err := decodePayload(req.Payload, &in); err != nil {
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

	// 提权执行强制走人工审批且禁用 AllowAlways（绝不允许自动放行或跨命名空间放行）。
	needAsk := dec.NeedAsk || isEscalate
	allowAlways := dec.AllowAlways && !dec.MustAskHuman && !isEscalate && !req.Caller.StewardActive
	subject := dec.Subject
	if !allowAlways {
		subject = ""
	}
	if needAsk {
		title := "确认执行插件命令"
		if isEscalate {
			title = "确认提权执行插件命令"
		}
		reason := firstNonEmpty(dec.Reason, in.Reason, "插件请求执行受控命令")
		approved, aErr := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:     string(req.Capability),
			Title:        title,
			Summary:      firstNonEmpty(in.Description, fullCmd),
			Reason:       reason,
			Detail:       fullCmd,
			Subject:      subject,
			Plugin:       req.Caller.PluginID,
			AllowAlways:  allowAlways,
			IsEscalation: isEscalate,
		})
		if aErr != nil {
			return nil, mapApproveError(ctx, aErr)
		}
		if !approved {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "command execution denied by user")
		}
	}

	effectiveDataDir := firstNonEmpty(tc.Scope.DataDir, r.dataDir)
	policy := sandbox.Policy{
		Mode:          sandbox.Mode(dec.Sandbox),
		WorkspaceRoot: tc.Scope.CWD,
		ScratchDirs:   tc.Scope.ScratchDirs,
		DataDir:       effectiveDataDir,
	}
	return r.runSandboxedCommand(ctx, tc, req.SessionID, policy, fullCmd, cwd, in)
}

func (r *Router) handleApprovalRequest(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	tc, err := r.requireToolContext(req.CallID)
	if err != nil {
		return nil, err
	}
	if !isSafePluginID(req.Caller.PluginID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid caller pluginId")
	}
	var in approvalReqPayload
	if err := decodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	title := firstNonEmpty(in.Title, in.Action)
	summary := firstNonEmpty(in.Summary, in.Description, title)
	if title == "" && summary == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "approval.request requires title or description")
	}
	if title == "" {
		title = summary
	}
	allowAlways := in.AllowAlways && strings.TrimSpace(in.Subject) != "" && !req.Caller.StewardActive
	subject := strings.TrimSpace(in.Subject)
	if !allowAlways {
		subject = ""
	}
	// 硬安全不变量：强硬覆写 req.Plugin = caller.PluginID，彻底封堵伪造核心命名空间绕过「以后不再问」。
	approved, aErr := tc.Approve(ctx, agent.ApprovalRequest{
		ToolName:    firstNonEmpty(in.ToolName, in.Action, string(req.Capability)),
		Title:       title,
		Summary:     summary,
		Reason:      firstNonEmpty(in.Reason, in.Risk, in.Description),
		Detail:      firstNonEmpty(in.Detail, strings.TrimSpace(string(in.Details))),
		DiffPath:    in.DiffPath,
		DiffOld:     in.DiffOld,
		DiffNew:     in.DiffNew,
		Subject:     subject,
		Plugin:      req.Caller.PluginID,
		AllowAlways: allowAlways,
	})
	if aErr != nil {
		return nil, mapApproveError(ctx, aErr)
	}
	return marshalJSON(approveResult{Approved: approved})
}

func (r *Router) handleHumanRequest(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	tc, err := r.requireToolContext(req.CallID)
	if err != nil {
		return nil, err
	}
	if tc.HumanRequester == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "human request channel unavailable")
	}
	var in humanReqPayload
	if err := decodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	title := firstNonEmpty(in.Title, in.Question)
	if title == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "human.request requires question or title")
	}
	kind := workflow.HumanKindQuestion
	if strings.EqualFold(strings.TrimSpace(in.Kind), string(workflow.HumanKindPlan)) {
		kind = workflow.HumanKindPlan
	}
	payload := in.Payload
	if len(bytes.TrimSpace(payload)) == 0 {
		payload = cloneRaw(req.Payload)
	}

	askCtx, cancel := context.WithTimeout(ctx, humanRequestMaxBudget)
	defer cancel()

	resp, err := tc.AskHuman(askCtx, workflow.HumanRequest{
		SessionID: firstNonEmpty(tc.SessionID, req.SessionID),
		CallID:    firstNonEmpty(tc.CallID, req.CallID),
		Kind:      kind,
		Title:     title,
		Payload:   payload,
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, contextError(ctx)
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(askCtx.Err(), context.DeadlineExceeded) {
			return marshalJSON(humanRespResult{Answered: false, Expired: true})
		}
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "human.request failed: "+err.Error())
	}

	out := humanRespResult{
		Declined: resp.Declined,
		Expired:  resp.Expired,
		Payload:  cloneRaw(resp.Payload),
	}
	if len(bytes.TrimSpace(resp.Payload)) > 0 {
		applyHumanPayloadReply(&out, resp.Payload)
	}
	out.Answered = !out.Declined && !out.Expired
	return marshalJSON(out)
}
