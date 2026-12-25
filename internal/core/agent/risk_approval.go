// risk_approval.go 统一命令风险评估、只读 Shell 判定、受保护审批识别与 tool.approve 洋葱审批执行链。
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

// ApprovalVerdict 表示审批卡或闸门返回的结构化裁决动词。
type ApprovalVerdict string

// VerdictDeny 等常量定义单次审批的四种裁决出口（含切档或联审触发的 VerdictRejudge）。
const (
	VerdictDeny        ApprovalVerdict = "deny"
	VerdictAllowOnce   ApprovalVerdict = "allow_once"
	VerdictAllowAlways ApprovalVerdict = "allow_always"
	VerdictRejudge     ApprovalVerdict = "rejudge"
)

// ApprovalSource 标识最终审批结论的产生来源，用于工具结果语义化与遥测脱敏记录。
type ApprovalSource string

// SourceHuman 等常量定义审批闸门的全部结论来源。
const (
	SourceHuman       ApprovalSource = "human"
	SourceAlwaysGrant ApprovalSource = "always_grant"
	SourceHook        ApprovalSource = "hook"
	SourceBypass      ApprovalSource = "bypass"
	SourceAutoBlocked ApprovalSource = "auto_blocked"
	SourceUnavailable ApprovalSource = "unavailable"
)

// ApprovalDecision 是全仓唯一的审批结果结构体。
type ApprovalDecision struct {
	Verdict  ApprovalVerdict `json:"verdict"`
	Feedback string          `json:"feedback,omitempty"` // 非空表示「拒绝并附引导」，同轮继续推演
	Source   ApprovalSource  `json:"source,omitempty"`
}

// Approved 报告裁决是否为放行（allow_once / allow_always）。
func (d ApprovalDecision) Approved() bool {
	return d.Verdict == VerdictAllowOnce || d.Verdict == VerdictAllowAlways
}

// HasFeedback 报告裁决是否为携带用户引导意见的拒绝，触发同轮续跑而非停轮。
func (d ApprovalDecision) HasFeedback() bool {
	return d.Verdict == VerdictDeny && strings.TrimSpace(d.Feedback) != ""
}

// GrantCommitFunc 在永久授权落盘成功且后置钩子通过后触发，通知 UI 重判同会话同类待审卡。
type GrantCommitFunc func(sessionID string, grant AlwaysAllowGrant)

// ErrPermissionChanged 表示审批卡挂着时用户切了档位或命中新授权：tc.Permission 已换成新档位，发起方从头再判一次（只回给标了 Rejudge 的请求）。
var ErrPermissionChanged = errors.New("agent: permission mode changed while waiting for approval")

// ApprovalRequest 描述一张需要人工确认的审批卡内容。
type ApprovalRequest struct {
	RecordAnswerer  func(string)    `json:"-"`
	ID              string          `json:"id,omitempty"`
	CallID          string          `json:"callId,omitempty"`
	SessionID       string          `json:"sessionId,omitempty"`
	ToolName        string          `json:"toolName,omitempty"`
	Title           string          `json:"title,omitempty"`
	Summary         string          `json:"summary,omitempty"`
	Reason          string          `json:"reason,omitempty"`
	Detail          string          `json:"detail,omitempty"`
	DiffPath        string          `json:"diffPath,omitempty"`
	DiffOld         string          `json:"diffOld,omitempty"`
	DiffNew         string          `json:"diffNew,omitempty"`
	Subject         string          `json:"subject,omitempty"`
	Plugin          string          `json:"plugin,omitempty"`    // 提出方命名空间：空表示核心，非空表示对应插件/内置工具集
	ToolInput       json.RawMessage `json:"toolInput,omitempty"` // 当前工具调用原始/改写后入参，供外层审批护栏与 PermissionRequest 钩子核验
	AllowAlways     bool            `json:"allowAlways,omitempty"`
	IsEscalation    bool            `json:"isEscalation,omitempty"`    // 显式标记提权审批，任何外层 tool.approve 钩子均不可改为放行
	MustAskHuman    bool            `json:"mustAskHuman,omitempty"`    // 显式标记 ask/auto 下强制人工确认红线，不可被钩子或持久授权绕过
	BypassNonExempt bool            `json:"bypassNonExempt,omitempty"` // 显式标记完全访问下唯一不豁免的自保护红线（写 DataDir 配置/核心库或 .plume/config.json）
	SkipPromptHooks bool            `json:"-"`                         // 为 true 表示本次审批由前置拦截层（如 PreToolUse ask）直接发起，跳过 tool.approve 外层/人审前钩子与预批准防递归
	Rejudge         bool            `json:"-"`                         // 发起方认 ErrPermissionChanged、会按新档位从头再判（命令要跟着换沙箱）；没标的由审批闸门按新档位兜底
}

// Approver 由宿主界面实现：阻塞等待人在审批卡上作答或 ctx 取消。
type Approver func(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error)

// CommandRisk 描述对一条 shell 命令的风险判定。
type CommandRisk = approval.CommandRisk

// AssessCommand 评估一条 shell 命令在默认受限模式下的风险（任何档位对密钥和 Plume 数据目录均强拦截）。
func AssessCommand(command string, scope workspace.Scope) CommandRisk {
	return AssessCommandFor(command, scope, PermissionAuto)
}

// AssessCommandFor 按权限档位评估 shell 命令风险（经 approval 双语法与包装器递归引擎统一判定）。
func AssessCommandFor(command string, scope workspace.Scope, perm PermissionMode) CommandRisk {
	return approval.AssessCommand(command, scope, approval.NormalizeMode(perm))
}

// IsCompoundCommand 判断命令是否包含管道、重定向、后台符或子 Shell 等复合语法。
func IsCompoundCommand(command string) bool {
	return approval.IsCompoundCommand(command)
}

// IsReadOnlyCommand 判定一条命令是否为纯只读（单一权威入口，与 IsReadOnlyShellCommand 同源）。
func IsReadOnlyCommand(command string) bool {
	return approval.IsReadOnlyCommand(command)
}

func expandShellHomePrefix(tok, homeDir string) string {
	return approval.ExpandShellHomePrefix(tok, homeDir)
}

// CommandWriteTargets 提取 shell 命令中明确声明的写目标绝对路径。
func CommandWriteTargets(command, cwd string) []string {
	return approval.CommandWriteTargets(command, cwd)
}

// CommandWritesDataDir 判断命令行是否明确向 Plume 数据目录执行写/改/删操作。
func CommandWritesDataDir(command string, scope workspace.Scope) bool {
	return approval.CommandWritesDataDir(command, scope)
}

// CommandWritesProjectPlumeConfig 判断命令行是否明确写入、删除或重命名任意 .plume/config.json 或 .plume 目录。
func CommandWritesProjectPlumeConfig(command string, scope workspace.Scope) bool {
	return approval.CommandWritesProjectPlumeConfig(command, scope)
}

// IsReadOnlyShellCommand 判断 Shell 命令串是否仅执行安全只读操作（与 IsReadOnlyCommand 共用同一引擎）。
func IsReadOnlyShellCommand(cmd string) bool {
	if strings.TrimSpace(cmd) == "" {
		return false
	}
	return approval.IsReadOnlyCommand(cmd)
}

// IsShellEnvAssign 判断词元是否为合法的前导环境变量赋值（如 KEY=val）。
func IsShellEnvAssign(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := tok[i]
		if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (i > 0 && c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// ToolReadOnlyForCall 判定单次工具调用是否只读：优先按 InputAwareReadOnlyTool 依据具体入参判定，否则回退 tool.ReadOnly()。
func ToolReadOnlyForCall(tool Tool, input json.RawMessage) bool {
	if tool == nil {
		return false
	}
	if aware, ok := tool.(InputAwareReadOnlyTool); ok {
		return aware.ReadOnlyForInput(input)
	}
	return tool.ReadOnly()
}

// IsAllowedInPlanReadOnly 计划只读模式下采用严格显式白名单：仅允许只读工具调用、bash（内嵌只读沙箱）与工作流编排工具，封杀一切写工具及第三方变更工具。
func IsAllowedInPlanReadOnly(name string, tool Tool, input json.RawMessage) bool {
	if ToolReadOnlyForCall(tool, input) {
		return true
	}
	switch name {
	case "bash", "bash_output", "todo_write", "ask_user", "submit_plan":
		return true
	default:
		return false
	}
}

// DefaultApprovalHookOrder 是本体人工审批卡（plume.approval）在 tool.approve 洋葱链中的默认排序位次。
const DefaultApprovalHookOrder = 1000

// ToolApproveDecision 描述 tool.approve before 钩子对当前审批请求的建议裁决。
type ToolApproveDecision string

// ToolApprovePass 等常量定义工具执行前风险拦截钩子返回的审批裁决。
const (
	ToolApprovePass  ToolApproveDecision = ""
	ToolApproveAllow ToolApproveDecision = "allow"
	ToolApproveDeny  ToolApproveDecision = "deny"
	ToolApproveAsk   ToolApproveDecision = "ask"
)

// ToolApproveInput 承载 tool.approve before 阶段的审批上下文与硬安全保护标记。
type ToolApproveInput struct {
	SessionID      string          `json:"sessionId,omitempty"`
	TurnID         string          `json:"turnId,omitempty"`
	CallID         string          `json:"callId,omitempty"`
	CWD            string          `json:"cwd,omitempty"`
	PermissionMode PermissionMode  `json:"permissionMode,omitempty"`
	ReadOnly       bool            `json:"readOnly,omitempty"`
	Request        ApprovalRequest `json:"request"`
	IsEscalation   bool            `json:"isEscalation,omitempty"`
	IsDataDirWrite bool            `json:"isDataDirWrite,omitempty"`
	Protected      bool            `json:"protected,omitempty"`
}

// ToolApproveResult 描述 tool.approve before 钩子的建议裁决与补充风险说明（只可追加，绝不覆盖原 Reason/Detail）。
type ToolApproveResult struct {
	Decision     ToolApproveDecision
	AppendReason string
	AppendDetail string
	DenyReason   string
}

// BuildDeniedToolOutput 将审批闸门返回的拒绝裁决映射为统一工具输出：
// - ctx 取消 -> Status="stopped"；
// - SourceAutoBlocked -> 无人值守自动拦截文案；
// - HasFeedback -> Status="denied" + SkipRepetition=true（同轮继续推演，不置 Terminate）；
// - 人工纯拒绝 -> Status="denied" + Terminate="denied"（跳过同批剩余调用并干净结束本轮）。
func BuildDeniedToolOutput(ctx context.Context, dec ApprovalDecision, reason, deniedContent, deniedSummary string) ToolOutput {
	if ctx != nil && ctx.Err() != nil {
		return ToolOutput{
			Content: deniedContent,
			IsError: true,
			Status:  "stopped",
			Summary: deniedSummary,
		}
	}
	if dec.Source == SourceAutoBlocked {
		return ToolOutput{
			Content: approval.BlockedMessage(reason),
			IsError: true,
			Status:  "denied",
			Summary: approval.BlockedSummary(reason),
		}
	}
	if dec.HasFeedback() {
		return ToolOutput{
			Content:        deniedContent + "\n用户说明：" + strings.TrimSpace(dec.Feedback),
			IsError:        true,
			Status:         "denied",
			Summary:        deniedSummary,
			SkipRepetition: true,
		}
	}
	term := ""
	if dec.Source == SourceHuman {
		term = "denied"
	}
	return ToolOutput{
		Content:   deniedContent,
		IsError:   true,
		Status:    "denied",
		Summary:   deniedSummary,
		Terminate: term,
	}
}

func isEvalOnlyOnceSubject(subject string) bool {
	return strings.HasPrefix(strings.TrimSpace(subject), "browser:eval:")
}

func isProtectedDataDirTarget(scope workspace.Scope, raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if strings.TrimSpace(scope.DataDir) == "" || trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "scratch://") {
		if len(scope.ScratchDirs) == 0 {
			return false
		}
		rel := strings.TrimLeft(strings.TrimPrefix(trimmed, "scratch://"), "/")
		base := scope.ScratchDirs[0]
		target := filepath.Clean(filepath.Join(base, filepath.FromSlash(rel)))
		return !workspace.WithinOrIs(base, target)
	}
	abs := workspace.ExpandAndAbs(scope.CWD, trimmed)
	if workspace.IsScratchPath(scope.ScratchDirs, abs) {
		return false
	}
	return workspace.IsDataDirPath(scope.DataDir, abs) || workspace.CheckWrite(scope, trimmed).IsDataDir
}

func approvalStrArg(input map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := input[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func approvalBoolArg(input map[string]any, keys ...string) bool {
	for _, k := range keys {
		switch v := input[k].(type) {
		case bool:
			if v {
				return true
			}
		case string:
			if s := strings.TrimSpace(v); strings.EqualFold(s, "true") || s == "1" {
				return true
			}
		case float64:
			if v != 0 {
				return true
			}
		}
	}
	return false
}

func appendPreservingOriginal(orig, cur, extra string) string {
	out := cur
	if orig != "" && !strings.Contains(out, orig) {
		if out == "" {
			out = orig
		} else {
			out = orig + "\n" + out
		}
	}
	if add := strings.TrimSpace(extra); add != "" {
		if out == "" {
			return add
		}
		return out + "\n" + add
	}
	return out
}

func (tc *ToolContext) approveDecisionWithHooks(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error) {
	if tc == nil {
		return ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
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

	origReason, origDetail := req.Reason, req.Detail
	origAllowAlways := req.AllowAlways
	origIsEscalation, origMustAskHuman, origBypassNonExempt := req.IsEscalation, req.MustAskHuman, req.BypassNonExempt
	isInteraction := req.ToolName == "ask_user" || req.ToolName == "submit_plan"
	isProxy := strings.EqualFold(strings.TrimSpace(req.ToolName), ProxyToolCall)
	evalOnceOnly := isEvalOnlyOnceSubject(req.Subject)

	mode := approval.NormalizeMode(tc.Permission)
	attendance := tc.Attendance
	standingDisabled := tc.DisableStandingGrants

	var (
		check              ProtectedCheck
		protected          bool
		promptAllowBlocked bool
		noStanding         bool
	)
	refreshGuard := func() {
		req.IsEscalation = origIsEscalation
		req.MustAskHuman = origMustAskHuman
		req.BypassNonExempt = origBypassNonExempt
		check = CheckProtectedToolInput(tc.Scope, mode, tc.EffectiveReadOnly, req.ToolName, req.ToolInput, &req)
		protected = check.Protected()
		promptAllowBlocked = protected || (!origAllowAlways && !isInteraction)
		noStanding = protected || standingDisabled || isProxy || evalOnceOnly || strings.TrimSpace(req.Subject) == ""
		req.IsEscalation = check.IsEscalation
		req.MustAskHuman = check.MustAskHuman
		req.BypassNonExempt = check.BypassNonExempt
		req.AllowAlways = origAllowAlways && !noStanding
	}
	refreshGuard()

	hooks := tc.effectiveHooks()
	var preHooks, promptHooks, postHooks []Hook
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
	makeIn := func() ToolApproveInput {
		reqCopy := req
		if len(req.ToolInput) > 0 {
			reqCopy.ToolInput = append(json.RawMessage(nil), req.ToolInput...)
		}
		return ToolApproveInput{
			SessionID: tc.SessionID, TurnID: tc.TurnID, CallID: req.CallID,
			CWD: tc.Scope.CWD, PermissionMode: mode, ReadOnly: tc.EffectiveReadOnly,
			Request: reqCopy, IsEscalation: check.IsEscalation, IsDataDirWrite: check.IsDataDirWrite, Protected: protected,
		}
	}
	finish := func(dec ApprovalDecision, retErr error) (ApprovalDecision, error) {
		if dec.Source != SourceAlwaysGrant {
			observeApproval(tc, req, dec.Approved(), retErr)
		}
		return dec, retErr
	}

	preDec := ToolApprovePass
	if !req.SkipPromptHooks {
		for _, h := range preHooks {
			res, err := h.BeforeToolApprove(ctx, makeIn())
			if err != nil {
				continue
			}
			req.Reason = appendPreservingOriginal(origReason, req.Reason, res.AppendReason)
			req.Detail = appendPreservingOriginal(origDetail, req.Detail, res.AppendDetail)
			switch res.Decision {
			case ToolApproveDeny:
				return finish(ApprovalDecision{Verdict: VerdictDeny, Source: SourceHook}, nil)
			case ToolApproveAsk:
				preDec = ToolApproveAsk
			case ToolApproveAllow:
				if !protected && preDec != ToolApproveAsk {
					preDec = ToolApproveAllow
				}
			}
		}
	}

	dec, appErr := ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}, error(nil)
	for rejudged := true; rejudged; {
		rejudged = false
		switch {
		case !req.SkipPromptHooks && !noStanding && preDec != ToolApproveAsk && tc.hasAlwaysGrant(req):
			dec = ApprovalDecision{Verdict: VerdictAllowAlways, Source: SourceAlwaysGrant}
		case !req.SkipPromptHooks && !protected && preDec == ToolApproveAllow:
			dec = ApprovalDecision{Verdict: VerdictAllowOnce, Source: SourceHook}
		case !req.SkipPromptHooks && !promptAllowBlocked && preDec != ToolApproveAsk && tc.consumePreApproval(req.CallID, req.ToolName, req.ToolInput):
			dec = ApprovalDecision{Verdict: VerdictAllowOnce, Source: SourceHook}
		case mode == PermissionBypass && !req.BypassNonExempt && !tc.EffectiveReadOnly:
			dec = ApprovalDecision{Verdict: VerdictAllowOnce, Source: SourceBypass}
		case attendance == approval.AttendanceUnattended:
			dec = ApprovalDecision{Verdict: VerdictDeny, Source: SourceAutoBlocked}
		case tc.approver == nil:
			dec = ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}
		default:
			if !req.SkipPromptHooks && !isInteraction && len(promptHooks) > 0 {
				promptDec := ToolApprovePass
				for _, h := range promptHooks {
					res, err := h.BeforeHumanApprove(ctx, makeIn())
					if err != nil {
						continue
					}
					req.Reason = appendPreservingOriginal(origReason, req.Reason, res.AppendReason)
					req.Detail = appendPreservingOriginal(origDetail, req.Detail, res.AppendDetail)
					switch res.Decision {
					case ToolApproveDeny:
						return finish(ApprovalDecision{Verdict: VerdictDeny, Source: SourceHook}, nil)
					case ToolApproveAsk:
						promptDec = ToolApproveAsk
					case ToolApproveAllow:
						if !promptAllowBlocked && promptDec != ToolApproveAsk {
							promptDec = ToolApproveAllow
						}
					}
				}
				if !promptAllowBlocked && promptDec == ToolApproveAllow {
					dec = ApprovalDecision{Verdict: VerdictAllowOnce, Source: SourceHook}
					break
				}
			}
			var humanDec ApprovalDecision
			humanDec, appErr = tc.approver(ctx, req)
			switch {
			case appErr == nil && humanDec.Verdict == VerdictRejudge && req.Rejudge:
				// 卡挂着时用户切了档或同会话刚签发新授权：清空旧预批准并交回发起方按最新状态从头重判。
				tc.ClearPreApproval()
				tc.SyncPermission()
				return finish(ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}, ErrPermissionChanged)
			case appErr == nil && humanDec.Verdict == VerdictRejudge:
				// 不自行重判的发起方在此按最新实时档位、值守态与已落盘授权重走闸门，不改写共享 tc.Permission。
				tc.ClearPreApproval()
				if liveRes, _, changed := tc.liveMode(); changed {
					mode = liveRes.Mode
					attendance = liveRes.Attendance
					standingDisabled = liveRes.MaxGrant == approval.GrantOnce
					refreshGuard()
				}
				dec, rejudged = ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}, true
			case appErr != nil:
				dec = ApprovalDecision{Verdict: VerdictDeny, Source: SourceUnavailable}
			case humanDec.Approved():
				dec = clampApprovedDecision(humanDec, req.AllowAlways, noStanding)
			default:
				dec = ApprovalDecision{Verdict: VerdictDeny, Feedback: strings.TrimSpace(humanDec.Feedback), Source: SourceHuman}
			}
		}
	}

	// Order >= 1000 的内层钩子在本体 plume.approval 之后执行：可补充记录或收紧为 deny，绝不可翻盘人工 deny 或放行受保护请求。
	for _, h := range postHooks {
		res, err := h.BeforeToolApprove(ctx, makeIn())
		if err != nil {
			continue
		}
		req.Reason = appendPreservingOriginal(origReason, req.Reason, res.AppendReason)
		req.Detail = appendPreservingOriginal(origDetail, req.Detail, res.AppendDetail)
		if res.Decision == ToolApproveDeny && dec.Approved() {
			dec = ApprovalDecision{Verdict: VerdictDeny, Source: SourceHook}
		}
	}

	// 仅在后置钩子通过、非受保护红线且人工明确选了永久授权时才落盘写入，写成功后再触发同会话同类待审卡联审。
	if dec.Approved() && dec.Source == SourceHuman && dec.Verdict == VerdictAllowAlways && !noStanding && !req.MustAskHuman && !req.IsEscalation && !req.BypassNonExempt {
		grant, saveErr := tc.saveAlwaysGrant(req)
		if saveErr != nil {
			dec.Verdict = VerdictAllowOnce
			if tc.onGrantSaveError != nil {
				tc.onGrantSaveError(saveErr)
			}
		} else if grant.Subject != "" && tc.onGrantCommitted != nil {
			tc.onGrantCommitted(tc.SessionID, grant)
		}
	}
	return finish(dec, appErr)
}

func clampApprovedDecision(dec ApprovalDecision, allowAlways, noStanding bool) ApprovalDecision {
	verdict := dec.Verdict
	if noStanding || !allowAlways {
		verdict = VerdictAllowOnce
	}
	return ApprovalDecision{Verdict: verdict, Source: SourceHuman}
}
