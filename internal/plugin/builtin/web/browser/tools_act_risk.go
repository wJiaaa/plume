// tools_act_risk.go 实现 browser_act 单步与批量 steps 的执行前全量风险扫描与最高风险统一审批，
// 防止良性前导步骤在被拒前先产生副作用或借批处理绕过 eval / 高敏页面交互审批。
package browser

import (
	"context"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

type browserActRisk uint8

const (
	actRiskReadOnly  browserActRisk = iota // read / scroll / wait / wait_for / hover / move
	actRiskInteract                        // click / type / press / drag / back / forward / reload
	actRiskSensitive                       // 命中凭据、支付、删除或授权等高敏目标的交互步骤
	actRiskEval                            // eval 页面脚本执行（最高风险）
)

type browserActScan struct {
	maxRisk       browserActRisk
	highestAction string
	stepActions   []string
	evalPreviews  []string
	sensitiveDesc []string
	hasSensitive  bool
}

var sensitiveInteractionTokens = []string{
	"password", "passwd", "secret", "token", "apikey", "api_key", "api-key",
	"cvv", "otp", "totp", "2fa", "mfa", "credit_card", "credit-card", "creditcard",
	"payment", "checkout", "purchase", "transfer", "delete_account", "delete-account",
	"destroy", "revoke", "authorize",
}

func scanBrowserActRisk(req pluginapi.WebBrowserActRequest) browserActScan {
	steps := req.Steps
	isBatch := len(steps) > 0
	if !isBatch {
		steps = []pluginapi.WebBrowserActRequest{req}
	}
	scan := browserActScan{
		stepActions: make([]string, 0, len(steps)),
	}
	for i, st := range steps {
		action := strings.ToLower(strings.TrimSpace(st.Action))
		scan.stepActions = append(scan.stepActions, action)
		risk := classifyActStepRisk(action, st)
		if risk > scan.maxRisk || scan.highestAction == "" {
			scan.maxRisk = risk
			scan.highestAction = action
		}
		if action == "eval" {
			preview := sanitizeSingleLine(st.Script, 160)
			if isBatch {
				preview = fmt.Sprintf("[#%d] %s", i+1, preview)
			}
			scan.evalPreviews = append(scan.evalPreviews, preview)
		}
		if risk == actRiskSensitive {
			scan.hasSensitive = true
			target := sanitizeSingleLine(firstNonEmpty(st.Label, st.Selector, st.Ref, action), 80)
			if isBatch {
				scan.sensitiveDesc = append(scan.sensitiveDesc, fmt.Sprintf("[#%d] %s(%s)", i+1, action, target))
			} else {
				scan.sensitiveDesc = append(scan.sensitiveDesc, fmt.Sprintf("%s(%s)", action, target))
			}
		}
	}
	return scan
}

func classifyActStepRisk(action string, st pluginapi.WebBrowserActRequest) browserActRisk {
	switch action {
	case "eval":
		return actRiskEval
	case "read", "scroll", "wait", "wait_for", "hover", "move":
		return actRiskReadOnly
	default:
		if isSensitiveActStep(action, st) {
			return actRiskSensitive
		}
		return actRiskInteract
	}
}

func isSensitiveActStep(action string, st pluginapi.WebBrowserActRequest) bool {
	if action != "type" && action != "click" && action != "press" {
		return false
	}
	haystack := strings.ToLower(strings.TrimSpace(st.Selector + " " + st.Label))
	if haystack == "" {
		return false
	}
	for _, tok := range sensitiveInteractionTokens {
		if strings.Contains(haystack, tok) {
			return true
		}
	}
	return false
}

func (p *browserPlugin) approveActRiskIfNeeded(
	ctx context.Context,
	run pluginsdk.ToolRun,
	sessionID string,
	actReq pluginapi.WebBrowserActRequest,
	scan browserActScan,
) (bool, pluginapi.ToolResult) {
	if scan.maxRisk == actRiskReadOnly {
		return true, pluginapi.ToolResult{}
	}
	curURL := p.resolveTabURL(ctx, run.Host, sessionID, actReq.TabID)
	siteLabel := firstNonEmpty(curURL, "current-tab")
	if _, origin, _, ok := normalizeOrigin(curURL); ok {
		siteLabel = origin
	}
	isMetadata := isCloudMetadataURL(curURL)
	perm := strings.ToLower(strings.TrimSpace(run.Call.PermissionMode))

	if scan.maxRisk == actRiskEval {
		return p.requestActEvalApproval(ctx, run, sessionID, curURL, siteLabel, isMetadata, scan)
	}

	if !isMetadata && perm != "ask" && scan.maxRisk < actRiskSensitive {
		return true, pluginapi.ToolResult{}
	}
	return p.requestActInteractionApproval(ctx, run, sessionID, curURL, siteLabel, isMetadata, scan)
}

func (p *browserPlugin) requestActEvalApproval(
	ctx context.Context,
	run pluginsdk.ToolRun,
	sessionID, curURL, siteLabel string,
	isMetadata bool,
	scan browserActScan,
) (bool, pluginapi.ToolResult) {
	preview := sanitizeSingleLine(strings.Join(scan.evalPreviews, "; "), 320)
	reason := ""
	// 页面脚本执行（browser:eval:<origin>）统一按 GrantOnce 每次确认，绝不写入永久或会话免审白名单。
	const allowAlways = false
	if isMetadata {
		reason = "目标页面命中云元数据/SSRF 黑名单，禁止自动放行或永久授权，必须人工显式确认。"
	} else if scan.hasSensitive {
		reason = "批处理同时包含页面脚本 (eval) 与高敏页面交互，已按最高风险在执行第 1 步前统一拦截确认。"
	}
	title := fmt.Sprintf("在 %s 执行页面脚本 (eval)", siteLabel)
	subject := "browser:eval:" + siteLabel
	desc := fmt.Sprintf("目标页面：%s\n\n脚本预览：%s", firstNonEmpty(curURL, siteLabel), preview)
	if len(scan.stepActions) > 1 {
		desc = fmt.Sprintf("目标页面：%s\n批处理步骤（共 %d 步）：%s\n\n脚本预览：%s",
			firstNonEmpty(curURL, siteLabel), len(scan.stepActions), strings.Join(scan.stepActions, " -> "), preview)
	}
	res, err := p.runActApprovalCard(ctx, run, sessionID, "eval", title, preview, siteLabel, subject, "browser_eval", desc, reason, isMetadata, allowAlways)
	if err != nil {
		p.recordShortCircuit(sessionID, err.Error())
		return false, pluginapi.ToolResult{Content: "approval error: " + err.Error(), IsError: true}
	}
	if !res.IsApproved() {
		msg := fmt.Sprintf("用户拒绝在 %s 执行页面脚本 (eval)", siteLabel)
		p.recordShortCircuit(sessionID, msg)
		return false, pluginapi.ToolResult{Content: msg, IsError: true, Summary: msg}
	}
	return true, pluginapi.ToolResult{}
}

func (p *browserPlugin) requestActInteractionApproval(
	ctx context.Context,
	run pluginsdk.ToolRun,
	sessionID, curURL, siteLabel string,
	isMetadata bool,
	scan browserActScan,
) (bool, pluginapi.ToolResult) {
	reason := ""
	if isMetadata {
		reason = "目标页面命中云元数据/SSRF 黑名单，禁止自动放行，必须人工显式确认。"
	} else if scan.hasSensitive {
		// 严禁把密码或凭据字段的输入文本写入审批摘要，仅展示动作与目标控件标识。
		reason = "批处理包含高敏页面交互（" + strings.Join(scan.sensitiveDesc, ", ") + "），已在执行第 1 步前统一拦截确认。"
	}
	title := fmt.Sprintf("在 %s 执行页面交互 (%s)", siteLabel, scan.highestAction)
	subject := "browser:act:" + siteLabel
	summary := strings.Join(scan.stepActions, " -> ")
	desc := fmt.Sprintf("目标页面：%s\n执行步骤（共 %d 步）：%s", firstNonEmpty(curURL, siteLabel), len(scan.stepActions), summary)
	if scan.hasSensitive {
		desc += "\n高敏步骤：" + strings.Join(scan.sensitiveDesc, "; ")
	}
	res, err := p.runActApprovalCard(ctx, run, sessionID, "navigation", title, summary, siteLabel, subject, ToolAct, desc, reason, isMetadata, false)
	if err != nil {
		p.recordShortCircuit(sessionID, err.Error())
		return false, pluginapi.ToolResult{Content: "approval error: " + err.Error(), IsError: true}
	}
	if !res.IsApproved() {
		msg := fmt.Sprintf("用户拒绝在 %s 执行页面交互 (%s)", siteLabel, scan.highestAction)
		p.recordShortCircuit(sessionID, msg)
		return false, pluginapi.ToolResult{Content: msg, IsError: true, Summary: msg}
	}
	return true, pluginapi.ToolResult{}
}

func (p *browserPlugin) runActApprovalCard(
	ctx context.Context,
	run pluginsdk.ToolRun,
	sessionID, kind, title, summary, siteLabel, subject, action, desc, reason string,
	forceHuman, allowAlways bool,
) (pluginsdk.ApproveResult, error) {
	approvalID := p.recordBlockedApproval(ctx, sessionID, kind, title, summary, siteLabel, subject, allowAlways)
	res, err := run.Approve(ctx, pluginsdk.ApproveRequest{
		Op:          pluginsdk.ApproveOpConfirm,
		ForceHuman:  forceHuman,
		Title:       title,
		Description: desc,
		Reason:      reason,
		Action:      action,
		AllowAlways: allowAlways,
		Subject:     subject,
	})
	if approvalID != "" {
		p.removePendingApproval(sessionID, approvalID)
		_ = p.publishPanelEvent(ctx, run.Host, eventSurfaceApprovalResolved, map[string]any{
			"sessionId":  sessionID,
			"approvalId": approvalID,
			"approved":   err == nil && res.IsApproved(),
			"fromTool":   true,
			"refresh":    true,
		})
	}
	return res, err
}
