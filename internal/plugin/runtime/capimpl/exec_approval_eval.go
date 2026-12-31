// exec_approval_eval.go 实现统一审批契约的结构化裁决引擎（confirm/read/write/bash/network × Enforcement）与零信任 MCP 校验。
package capimpl

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/plugin/host/capgate"
)

// ApprovalReceiptKey 唯一标识单次经宿主核验批准调用的一次性消费凭证，
// 绑定 (sessionID, callID, canonicalTarget, sha256(finalArgs))，防止同轮重放与参数漂移绕过审批。
type ApprovalReceiptKey struct {
	SessionID       string
	CallID          string
	CanonicalTarget string
	ArgsSHA256      string
}

type receiptSlotKey struct {
	sessionID string
	callID    string
}

type approvalReceiptSlot struct {
	turnID          string
	canonicalTarget string
	argsSHA256      string
	hasExplicitArgs bool
	spent           bool
}

var emptyCanonicalArgsSHA256 = CanonicalArgsSHA256(nil)

// CanonicalArgsSHA256 计算工具最终入参 JSON 的规范化 SHA-256 十六进制摘要（键排序稳定、空/null 归一化为 "{}"）。
func CanonicalArgsSHA256(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		trimmed = []byte("{}")
	} else {
		var parsed any
		if err := json.Unmarshal(trimmed, &parsed); err == nil {
			if canon, mErr := json.Marshal(parsed); mErr == nil {
				trimmed = canon
			}
		}
	}
	sum := sha256.Sum256(trimmed)
	return hex.EncodeToString(sum[:])
}

func isValidNonEmptyJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return false
	}
	return CanonicalArgsSHA256(trimmed) != emptyCanonicalArgsSHA256
}

// MintApprovalReceipt 为单次已核验批准的调用签发或刷新一次性消费凭证；
// 同一 (sessionID, callID) 未消费前允许由流式增量刷新终态入参，一旦已核销则拒绝同轮二次签发以防晚到 tool_start 复活凭证。
func (r *Router) MintApprovalReceipt(turnID, sessionID, callID, canonicalTarget string, finalArgs json.RawMessage) (ApprovalReceiptKey, bool) {
	if r == nil {
		return ApprovalReceiptKey{}, false
	}
	sid := strings.TrimSpace(sessionID)
	cid := strings.TrimSpace(callID)
	target := strings.TrimSpace(canonicalTarget)
	if sid == "" || cid == "" || target == "" {
		return ApprovalReceiptKey{}, false
	}
	argsSHA := CanonicalArgsSHA256(finalArgs)
	slotKey := receiptSlotKey{sessionID: sid, callID: cid}
	r.receiptsMu.Lock()
	if r.receiptSlots == nil {
		r.receiptSlots = make(map[receiptSlotKey]approvalReceiptSlot)
	}
	if prev, exists := r.receiptSlots[slotKey]; exists && prev.spent {
		r.receiptsMu.Unlock()
		return ApprovalReceiptKey{}, false
	}
	r.receiptSlots[slotKey] = approvalReceiptSlot{
		turnID:          strings.TrimSpace(turnID),
		canonicalTarget: target,
		argsSHA256:      argsSHA,
		hasExplicitArgs: argsSHA != emptyCanonicalArgsSHA256,
	}
	r.receiptsMu.Unlock()
	return ApprovalReceiptKey{
		SessionID:       sid,
		CallID:          cid,
		CanonicalTarget: target,
		ArgsSHA256:      argsSHA,
	}, true
}

// SpendApprovalReceipt 原子核销与 (sessionID, callID, canonicalTarget, sha256(finalArgs)) 精确匹配的一次性凭证；
// 首次消费立即置 spent 墓碑（防后续流式事件重签复活），同轮重放或参数漂移一律返回 false。
func (r *Router) SpendApprovalReceipt(sessionID, callID, canonicalTarget string, finalArgs json.RawMessage) bool {
	if r == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	cid := strings.TrimSpace(callID)
	target := strings.TrimSpace(canonicalTarget)
	if sid == "" || cid == "" || target == "" {
		return false
	}
	wantSHA := CanonicalArgsSHA256(finalArgs)
	slotKey := receiptSlotKey{sessionID: sid, callID: cid}
	r.receiptsMu.Lock()
	defer r.receiptsMu.Unlock()
	slot, ok := r.receiptSlots[slotKey]
	if !ok || slot.spent || slot.canonicalTarget != target {
		return false
	}
	// 若引擎仅发了空参 tool_use_start（未推送 tool_use_delta）就携带合法非空 JSON 入参请求预审，允许单次绑定核销；
	// 一旦槽位已登记明确非空入参，则必须与 sha256(finalArgs) 严格一致（空 Details 或参数漂移均拒免）。
	if wantSHA != slot.argsSHA256 && !(!slot.hasExplicitArgs && isValidNonEmptyJSONObject(finalArgs)) {
		return false
	}
	slot.argsSHA256 = wantSHA
	slot.hasExplicitArgs = slot.hasExplicitArgs || wantSHA != emptyCanonicalArgsSHA256
	slot.spent = true
	r.receiptSlots[slotKey] = slot
	return true
}

// PurgeTurnApprovalReceipts 清理指定回合全部一次性审批凭证与已消费墓碑，返回被回收的未消费凭证数。
func (r *Router) PurgeTurnApprovalReceipts(turnID string) int {
	tid := strings.TrimSpace(turnID)
	if r == nil || tid == "" {
		return 0
	}
	removed := 0
	r.receiptsMu.Lock()
	for k, slot := range r.receiptSlots {
		if slot.turnID == tid || k.callID == tid {
			if !slot.spent {
				removed++
			}
			delete(r.receiptSlots, k)
		}
	}
	r.receiptsMu.Unlock()
	return removed
}

// PurgeSessionApprovalReceipts 清理指定会话全部一次性审批凭证与已消费墓碑，返回被回收的未消费凭证数。
func (r *Router) PurgeSessionApprovalReceipts(sessionID string) int {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" {
		return 0
	}
	removed := 0
	r.receiptsMu.Lock()
	for k, slot := range r.receiptSlots {
		if k.sessionID == sid {
			if !slot.spent {
				removed++
			}
			delete(r.receiptSlots, k)
		}
	}
	r.receiptsMu.Unlock()
	return removed
}

type approvalEval struct {
	denied          bool
	denyReason      string
	needAsk         bool
	mustAskHuman    bool
	bypassNonExempt bool
	maxGrant        approval.GrantScope
	subject         string
	reason          string
	isEscalation    bool
}

func (r *Router) isMCPVerifiedBypass(req capgate.Request, binding CallBinding, tc *agent.ToolContext, in pluginapi.ApproveRequest) bool {
	if !in.MCPVerified || strings.TrimSpace(in.MCPConnection) == "" || in.ForceHuman || in.Escalate {
		return false
	}
	if req.Capability == pluginapi.CapApprovalAskLayer {
		return false
	}
	// 仅非文件/非命令/非网络/非权限扩展的 confirm 审批允许经活跃 mcpbridge 路由与一次性已核验凭证免除重复外层弹窗。
	if in.Op != pluginapi.ApproveOpConfirm {
		return false
	}
	if strings.TrimSpace(binding.EngineID) == "" || req.Caller.InstanceGen == 0 {
		return false
	}
	if len(cleanApprovalPaths(in.Paths)) > 0 || strings.TrimSpace(in.Command) != "" || strings.TrimSpace(in.DiffPath) != "" {
		return false
	}
	if isPermissionExtensionRequest(in) {
		return false
	}
	sessionID := firstNonEmpty(binding.SessionID, req.SessionID)
	turnID := firstNonEmpty(tc.TurnID, req.CallID)
	if !r.hasActiveMCPTurnRoute(req.Caller.PluginID, req.Caller.InstanceGen, sessionID, turnID) {
		return false
	}
	receiptCallID := firstNonEmpty(in.RequestID, req.CallID, tc.CallID)
	canonicalTarget := strings.TrimSpace(firstNonEmpty(in.ToolName, in.Action))
	if resolved := r.resolveMCPToolName(sessionID, turnID, canonicalTarget); resolved != "" {
		canonicalTarget = resolved
	}
	return r.SpendApprovalReceipt(sessionID, receiptCallID, canonicalTarget, in.Details)
}

func isPermissionExtensionRequest(in pluginapi.ApproveRequest) bool {
	for _, raw := range []string{in.Action, in.ToolName} {
		low := strings.ToLower(strings.TrimSpace(raw))
		if low == "process.escalate" || low == "escalate" || strings.Contains(low, "permission") {
			return true
		}
	}
	return false
}

func evaluateStructuredApproval(scope workspace.Scope, tc *agent.ToolContext, caller capgate.CallerIdentity, isAskLayer bool, in pluginapi.ApproveRequest) (approvalEval, error) {
	perm := approval.NormalizeMode(approval.PermissionMode(tc.Permission))
	switch in.Op {
	case pluginapi.ApproveOpConfirm:
		return evaluateConfirmApproval(scope, perm, tc.EffectiveReadOnly, isAskLayer, caller, in)
	case pluginapi.ApproveOpRead:
		return evaluateReadApproval(scope, perm, in), nil
	case pluginapi.ApproveOpWrite:
		return evaluateWriteApproval(scope, perm, tc.EffectiveReadOnly, in), nil
	case pluginapi.ApproveOpBash:
		return evaluateBashApproval(scope, perm, tc.EffectiveReadOnly, in), nil
	case pluginapi.ApproveOpNetwork:
		return evaluateNetworkApproval(scope, perm, in), nil
	default:
		return approvalEval{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "approval.request requires valid op")
	}
}

func evaluateConfirmApproval(
	scope workspace.Scope, perm approval.PermissionMode, readOnly, isAskLayer bool, caller capgate.CallerIdentity, in pluginapi.ApproveRequest,
) (approvalEval, error) {
	if firstNonEmpty(in.Title, in.Action, in.Description) == "" {
		return approvalEval{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "approval.request requires title or description")
	}
	// 只读模式下未经宿主只读 MCP 桥核验的外部未归类 confirm 请求一律 fail-closed 拒绝（ask_layer 钩子人工复审除外）。
	if readOnly && !isAskLayer {
		return approvalEval{denied: true, denyReason: approval.EvaluateWrite(scope, "", perm, true).DenyMessage}, nil
	}
	out := approvalEval{
		needAsk:      true,
		mustAskHuman: in.ForceHuman || in.Escalate,
		isEscalation: in.Escalate,
		reason:       firstNonEmpty(in.Reason, in.Description),
	}
	for _, raw := range cleanApprovalPaths(in.Paths) {
		resolved := resolveApprovalPath(scope.CWD, in.CWD, raw)
		if rDec := approval.EvaluateRead(scope, resolved, perm); rDec.MustAskHuman || rDec.Denied {
			out.mustAskHuman = true
			out.reason = firstNonEmpty(out.reason, rDec.Reason)
		}
		if wDec := approval.EvaluateWrite(scope, resolved, perm, false); wDec.BypassNonExempt {
			out.bypassNonExempt = true
			out.mustAskHuman = true
			out.reason = firstNonEmpty(out.reason, wDec.Reason)
		}
	}
	if cmd := strings.TrimSpace(in.Command); cmd != "" {
		if risk := approval.AssessCommand(cmd, scope, perm); risk.MustAskHuman || risk.BypassNonExempt {
			out.mustAskHuman = true
			if risk.BypassNonExempt {
				out.bypassNonExempt = true
			}
			out.reason = firstNonEmpty(out.reason, risk.Reason)
		}
	}
	subj := strings.TrimSpace(in.Subject)
	isBrowserSensitiveConfirm := strings.HasPrefix(subj, "browser:eval:") || strings.HasPrefix(subj, "browser:act:")
	if perm == approval.PermissionAuto && !out.mustAskHuman && !out.bypassNonExempt && !in.ForceHuman && !in.Escalate && !isBrowserSensitiveConfirm {
		out.needAsk = false
		return out, nil
	}
	if !out.mustAskHuman && in.AllowAlways && subj != "" && !caller.StewardActive && !strings.HasPrefix(subj, "browser:eval:") {
		out.maxGrant = approval.GrantAlways
		out.subject = subj
	}
	return out, nil
}

func evaluateReadApproval(scope workspace.Scope, perm approval.PermissionMode, in pluginapi.ApproveRequest) approvalEval {
	paths := cleanApprovalPaths(in.Paths)
	incomplete := len(paths) == 0 || in.PathsTruncated > 0 || (in.PathsComplete != nil && !*in.PathsComplete)
	var out approvalEval
	var grantRoot string
	mixedRoots := false
	askSubject := ""
	canAlways := true

	for _, raw := range paths {
		resolved := resolveApprovalPath(scope.CWD, in.CWD, raw)
		dec := approval.EvaluateRead(scope, resolved, perm)
		root := approval.ReadGrantRoot(dec.Path)
		if grantRoot == "" {
			grantRoot = root
		} else if root == "" || root != grantRoot {
			mixedRoots = true
		}
		if dec.Denied {
			out.denied = true
			out.denyReason = firstNonEmpty(out.denyReason, dec.DenyMessage)
		}
		if dec.NeedAsk {
			out.needAsk = true
			out.reason = firstNonEmpty(out.reason, dec.Reason)
			if dec.MustAskHuman {
				out.mustAskHuman = true
				canAlways = false
			} else if dec.MaxGrant < approval.GrantAlways || dec.Subject == "" {
				canAlways = false
			} else if askSubject == "" {
				askSubject = dec.Subject
			} else if askSubject != dec.Subject {
				canAlways = false
			}
		}
	}
	if incomplete && perm != approval.PermissionBypass {
		out.needAsk = true
		canAlways = false
		out.reason = firstNonEmpty(out.reason, in.Reason, in.Description, "无法完整确认待读取路径")
	}
	if out.needAsk && canAlways && !incomplete && (!mixedRoots || len(paths) == 1) && askSubject != "" {
		out.maxGrant = approval.GrantAlways
		out.subject = askSubject
	}
	if in.Enforcement == pluginapi.EnforcementNativeAutoEscalated && perm == approval.PermissionAuto {
		out.needAsk = true
		out.maxGrant = approval.GrantOnce
		out.subject = ""
		out.reason = firstNonEmpty(out.reason, in.Reason, in.Description, "外部执行引擎主动上报读审批回调，须人工确认")
	}
	if in.ForceHuman || in.Escalate {
		out.needAsk = true
		out.mustAskHuman = true
		out.isEscalation = in.Escalate
		out.maxGrant = approval.GrantOnce
		out.subject = ""
	}
	return out
}

func evaluateWriteApproval(scope workspace.Scope, perm approval.PermissionMode, readOnly bool, in pluginapi.ApproveRequest) approvalEval {
	if readOnly {
		return approvalEval{
			denied:     true,
			denyReason: approval.EvaluateWrite(scope, "", perm, true).DenyMessage,
		}
	}
	paths := cleanApprovalPaths(in.Paths)
	incomplete := len(paths) == 0 || in.PathsTruncated > 0 || (in.PathsComplete != nil && !*in.PathsComplete)
	var out approvalEval
	askSubject := ""
	canAlways := true

	for _, raw := range paths {
		resolved := resolveApprovalPath(scope.CWD, in.CWD, raw)
		dec := approval.EvaluateWrite(scope, resolved, perm, false)
		if dec.Denied {
			out.denied = true
			out.denyReason = firstNonEmpty(out.denyReason, dec.DenyMessage)
			continue
		}
		if dec.BypassNonExempt {
			out.bypassNonExempt = true
		}
		if dec.NeedAsk {
			out.needAsk = true
			out.reason = firstNonEmpty(out.reason, dec.Reason)
			if dec.MustAskHuman || dec.BypassNonExempt {
				out.mustAskHuman = true
				canAlways = false
			} else if dec.MaxGrant < approval.GrantAlways || dec.Subject == "" {
				canAlways = false
			} else if askSubject == "" {
				askSubject = dec.Subject
			} else if askSubject != dec.Subject {
				canAlways = false
			}
		}
	}
	if out.denied {
		return out
	}
	if incomplete {
		out.needAsk = true
		out.mustAskHuman = true
		out.isEscalation = in.Escalate
		out.maxGrant = approval.GrantOnce
		out.subject = ""
		out.reason = firstNonEmpty(out.reason, in.Reason, in.Description, "待写入路径列表为空或被截断，须人工确认")
		return out
	}
	if out.needAsk && canAlways && !out.mustAskHuman && !out.bypassNonExempt && askSubject != "" {
		out.maxGrant = approval.GrantAlways
		out.subject = askSubject
	}
	if in.Enforcement == pluginapi.EnforcementNativeAutoEscalated && perm == approval.PermissionAuto {
		out.needAsk = true
		out.maxGrant = approval.GrantOnce
		out.subject = ""
		out.reason = firstNonEmpty(out.reason, in.Reason, in.Description, "外部执行引擎主动上报写审批回调，须人工确认")
	}
	if in.ForceHuman || in.Escalate {
		out.needAsk = true
		out.mustAskHuman = true
		out.isEscalation = in.Escalate
		out.maxGrant = approval.GrantOnce
		out.subject = ""
	}
	return out
}

func evaluateBashApproval(scope workspace.Scope, perm approval.PermissionMode, readOnly bool, in pluginapi.ApproveRequest) approvalEval {
	cmd := strings.TrimSpace(in.Command)
	if cmd == "" {
		if readOnly {
			return approvalEval{denied: true, denyReason: approval.EvaluateBash(scope, "", perm, true, in.Escalate, in.Reason).DenyMessage}
		}
		return approvalEval{
			needAsk:      true,
			mustAskHuman: true,
			isEscalation: in.Escalate,
			reason:       firstNonEmpty(in.Reason, in.Description, "命令内容为空，须人工确认"),
		}
	}

	evalCmd := cmd
	customCWD := false
	if rawCWD := strings.TrimSpace(in.CWD); rawCWD != "" {
		absCWD := workspace.ExpandAndAbs(scope.CWD, rawCWD)
		if absCWD != "" && !workspace.SameFilePath(scope.CWD, absCWD) {
			// 通过前置 cd -- 仅作命令内相对路径解析基准，防 "-" 开头目录名被当选项跳过，且绝不改写 scope.CWD 工作区根。
			evalCmd = "cd -- " + quoteShellToken(absCWD) + " && " + cmd
			customCWD = true
		}
	}
	dec := approval.EvaluateBash(scope, evalCmd, perm, readOnly, in.Escalate, in.Reason)
	if dec.Denied {
		return approvalEval{denied: true, denyReason: dec.DenyMessage}
	}
	if dec.NoOSSandbox && !in.Escalate {
		// 命令由外部引擎执行：它自带沙箱时不必因为本机没有系统沙箱再问，没有沙箱的由下面按 Enforcement 询问。
		dec.NeedAsk, dec.Reason, dec.Subject, dec.MaxGrant = false, "", "", approval.GrantOnce
	}
	maxGrant := dec.MaxGrant
	if dec.MustAskHuman || dec.BypassNonExempt || customCWD {
		maxGrant = approval.GrantOnce
	}
	out := approvalEval{
		needAsk:         dec.NeedAsk,
		mustAskHuman:    dec.MustAskHuman,
		bypassNonExempt: dec.BypassNonExempt,
		maxGrant:        maxGrant,
		subject:         dec.Subject,
		reason:          dec.Reason,
		isEscalation:    in.Escalate && (perm != approval.PermissionBypass || readOnly),
	}

	isRO := approval.IsReadOnlyCommand(cmd)
	pathsNeedAsk := false
	pathsDisallowAlways := false
	for _, raw := range cleanApprovalPaths(in.Paths) {
		resolved := resolveApprovalPath(scope.CWD, in.CWD, raw)
		rDec := approval.EvaluateRead(scope, resolved, perm)
		if rDec.Denied {
			return approvalEval{denied: true, denyReason: rDec.DenyMessage}
		}
		if rDec.NeedAsk {
			pathsNeedAsk = true
			if rDec.MustAskHuman || !out.needAsk {
				out.needAsk = true
				out.reason = firstNonEmpty(out.reason, rDec.Reason)
			}
			if rDec.MustAskHuman || rDec.MaxGrant < approval.GrantAlways {
				pathsDisallowAlways = true
			}
		}
		if rDec.MustAskHuman {
			out.mustAskHuman = true
		}
		if !isRO {
			wDec := approval.EvaluateWrite(scope, resolved, perm, readOnly)
			if wDec.Denied {
				return approvalEval{denied: true, denyReason: wDec.DenyMessage}
			}
			if wDec.BypassNonExempt {
				out.bypassNonExempt = true
			}
			if wDec.NeedAsk {
				pathsNeedAsk = true
				out.needAsk = true
				out.reason = firstNonEmpty(out.reason, wDec.Reason)
				if wDec.MustAskHuman || wDec.BypassNonExempt || wDec.MaxGrant < approval.GrantAlways {
					pathsDisallowAlways = true
				}
			}
			if wDec.MustAskHuman || wDec.BypassNonExempt {
				out.mustAskHuman = true
			}
		}
	}
	if in.PathsTruncated > 0 || (in.PathsComplete != nil && !*in.PathsComplete) {
		if !isRO || perm != approval.PermissionBypass {
			pathsNeedAsk = true
			pathsDisallowAlways = true
			out.needAsk = true
			if !isRO {
				out.mustAskHuman = true
			}
			out.reason = firstNonEmpty(out.reason, in.Reason, in.Description, "命令关联路径被截断或不完整，须人工确认")
		}
	}
	if out.mustAskHuman || out.bypassNonExempt || pathsDisallowAlways {
		out.maxGrant = approval.GrantOnce
		out.subject = ""
	}

	unsandboxedTightened := false
	switch in.Enforcement {
	case "", pluginapi.EnforcementUnsandboxed:
		if perm == approval.PermissionAuto && !isRO {
			if !out.needAsk {
				unsandboxedTightened = true
			}
			out.needAsk = true
			out.reason = firstNonEmpty(out.reason, in.Reason, in.Description, "外部执行引擎无工作区写沙箱，非只读命令须人工确认")
		}
	case pluginapi.EnforcementNativeAutoEscalated:
		if perm == approval.PermissionAuto {
			out.needAsk = true
			out.maxGrant = approval.GrantOnce
			out.subject = ""
			out.reason = firstNonEmpty(out.reason, in.Reason, in.Description, "外部执行引擎主动上报审批回调，须人工确认")
		}
	}
	canAutoBashAlways := unsandboxedTightened &&
		!out.mustAskHuman && !out.bypassNonExempt && !dec.Risk.Risky && !customCWD &&
		!pathsNeedAsk && !pathsDisallowAlways && out.subject == ""
	if canAutoBashAlways && approval.CanAllowAlwaysCommand(cmd) {
		if subj := approval.BashGrantSubject(scope.CWD, cmd); subj != "" {
			out.maxGrant = approval.GrantAlways
			out.subject = subj
		}
	}
	if in.ForceHuman {
		out.needAsk = true
		out.mustAskHuman = true
		out.maxGrant = approval.GrantOnce
		out.subject = ""
	}
	return out
}

func evaluateNetworkApproval(scope workspace.Scope, perm approval.PermissionMode, in pluginapi.ApproveRequest) approvalEval {
	var out approvalEval
	for _, raw := range cleanApprovalPaths(in.Paths) {
		resolved := resolveApprovalPath(scope.CWD, in.CWD, raw)
		if rDec := approval.EvaluateRead(scope, resolved, perm); rDec.MustAskHuman || rDec.Denied {
			out.needAsk = true
			out.mustAskHuman = true
			out.reason = firstNonEmpty(out.reason, rDec.Reason)
		}
		if wDec := approval.EvaluateWrite(scope, resolved, perm, false); wDec.BypassNonExempt {
			out.needAsk = true
			out.mustAskHuman = true
			out.bypassNonExempt = true
			out.reason = firstNonEmpty(out.reason, wDec.Reason)
		}
	}
	if cmd := strings.TrimSpace(in.Command); cmd != "" {
		if risk := approval.AssessCommand(cmd, scope, perm); risk.MustAskHuman || risk.BypassNonExempt {
			out.needAsk = true
			out.mustAskHuman = true
			out.bypassNonExempt = risk.BypassNonExempt
			out.reason = firstNonEmpty(out.reason, risk.Reason)
		}
	}
	if in.ForceHuman || in.Escalate {
		out.needAsk = true
		out.mustAskHuman = true
		out.isEscalation = in.Escalate
		return out
	}
	if out.mustAskHuman || out.bypassNonExempt {
		return out
	}
	if perm == approval.PermissionBypass || perm == approval.PermissionAuto {
		return out
	}
	out.needAsk = true
	out.reason = firstNonEmpty(in.Reason, in.Description)
	if in.AllowAlways && strings.TrimSpace(in.Subject) != "" {
		out.maxGrant = approval.GrantAlways
		out.subject = strings.TrimSpace(in.Subject)
	}
	return out
}

func cleanApprovalPaths(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// resolveApprovalPath 以独立 inCWD 解析相对路径且绝不改写 scope.CWD；
// 保持原始相对段不提前消去 ".."，确保下游软链逃逸与工作区 .env 判定与内置 Agent 完全同源。
func resolveApprovalPath(scopeCWD, inCWD, rawPath string) string {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || strings.TrimSpace(inCWD) == "" {
		return trimmed
	}
	if filepath.IsAbs(trimmed) || trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		return trimmed
	}
	if len(trimmed) >= 3 && trimmed[1] == ':' && (trimmed[2] == '\\' || trimmed[2] == '/') {
		return trimmed
	}
	base := workspace.ExpandAndAbs(scopeCWD, inCWD)
	if base == "" {
		return trimmed
	}
	return strings.TrimRight(base, `/\`) + string(filepath.Separator) + strings.TrimLeft(trimmed, `/\`)
}
