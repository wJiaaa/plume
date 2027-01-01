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

// IsReadOnlyShellCommand 判断非空 Shell 命令串是否仅执行安全只读操作（空串返回 false，避免流式未到齐命令被误判为 explore）。
func IsReadOnlyShellCommand(cmd string) bool {
	if strings.TrimSpace(cmd) == "" {
		return false
	}
	return approval.IsReadOnlyCommand(cmd)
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

// IsAllowedInPlanReadOnly 计划与策略只读模式下采用严格显式白名单：仅允许只读工具调用、bash（内嵌只读沙箱）、
// 工作流编排工具及子智能体结构化交付工具 yield（由 plugin_owned 作用域与会话归属隔离），封杀一切写工具及第三方变更工具。
func IsAllowedInPlanReadOnly(name string, tool Tool, input json.RawMessage) bool {
	if ToolReadOnlyForCall(tool, input) {
		return true
	}
	switch name {
	case "bash", "bash_output", "todo_write", "ask_user", "submit_plan", "yield":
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

// ApprovedSecretPaths 返回沙箱可以对这条命令放行的密钥路径，供内置 bash 与插件执行能力共用。
//
// 只认刚刚有人看着这条命令、并且卡片说明了会读密钥的那一次同意：记住的授权、钩子和免审批放行的，
// 当时都没有人在看，命令里的通配这回展开成什么也没人知道，所以密钥照旧藏着。
func ApprovedSecretPaths(dec approval.BashDecision, res ApprovalDecision, command string, scope workspace.Scope) []string {
	if !dec.MustAskHuman || !res.Approved() || res.Source != SourceHuman {
		return nil
	}
	return approval.NamedSecretPaths(command, scope)
}

func clampApprovedDecision(dec ApprovalDecision, allowAlways, noStanding bool) ApprovalDecision {
	verdict := dec.Verdict
	if noStanding || !allowAlways {
		verdict = VerdictAllowOnce
	}
	return ApprovalDecision{Verdict: verdict, Source: SourceHuman}
}
