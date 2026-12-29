// act_risk.go 实现 browser_act 单步与批量 steps 的执行前全量风险扫描与最高风险统一审批，
// 防止低风险前导步骤在被拒前产生副作用或借批处理绕过 eval / 高敏交互 / 云元数据审批。
package tools

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/agent"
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

func scanBrowserActRisk(steps []deskweb.ActRequest) browserActScan {
	isBatch := len(steps) > 1
	scan := browserActScan{stepActions: make([]string, 0, len(steps))}
	for i, st := range steps {
		action := strings.ToLower(strings.TrimSpace(st.Action))
		scan.stepActions = append(scan.stepActions, action)
		risk := classifyActStepRisk(action, st)
		if risk > scan.maxRisk || scan.highestAction == "" {
			scan.maxRisk = risk
			scan.highestAction = action
		}
		if action == "eval" {
			preview := browserdata.SanitizeSingleLine(st.Script, 160)
			if isBatch {
				preview = fmt.Sprintf("[#%d] %s", i+1, preview)
			}
			scan.evalPreviews = append(scan.evalPreviews, preview)
		}
		if risk == actRiskSensitive {
			scan.hasSensitive = true
			target := browserdata.SanitizeSingleLine(cmp.Or(st.Label, st.Selector, st.Ref, action), 80)
			if isBatch {
				scan.sensitiveDesc = append(scan.sensitiveDesc, fmt.Sprintf("[#%d] %s(%s)", i+1, action, target))
			} else {
				scan.sensitiveDesc = append(scan.sensitiveDesc, fmt.Sprintf("%s(%s)", action, target))
			}
		}
	}
	return scan
}

func classifyActStepRisk(action string, st deskweb.ActRequest) browserActRisk {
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

func isSensitiveActStep(action string, st deskweb.ActRequest) bool {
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

func (t *Toolkit) approveActRiskIfNeeded(
	ctx context.Context,
	tc *agent.ToolContext,
	poolSID, curURL string,
	scan browserActScan,
) (bool, agent.ToolOutput) {
	if scan.maxRisk == actRiskReadOnly {
		return true, agent.ToolOutput{}
	}
	siteLabel := cmp.Or(strings.TrimSpace(curURL), "current-tab")
	isMetadata := false
	if _, origin, host, ok := webpage.NormalizeOrigin(curURL); ok {
		siteLabel = origin
		isMetadata = browserdata.IsCloudMetadataHost(host)
	}
	if scan.maxRisk == actRiskEval {
		return t.requestActEvalApproval(ctx, tc, poolSID, curURL, siteLabel, isMetadata, scan)
	}
	permAsk := tc != nil && tc.Permission == agent.PermissionAsk
	if !isMetadata && !permAsk && scan.maxRisk < actRiskSensitive {
		return true, agent.ToolOutput{}
	}
	return t.requestActInteractionApproval(ctx, tc, poolSID, curURL, siteLabel, isMetadata, scan)
}

func (t *Toolkit) requestActEvalApproval(
	ctx context.Context,
	tc *agent.ToolContext,
	poolSID, curURL, siteLabel string,
	isMetadata bool,
	scan browserActScan,
) (bool, agent.ToolOutput) {
	preview := browserdata.SanitizeSingleLine(strings.Join(scan.evalPreviews, "; "), 320)
	reason := ""
	if isMetadata {
		reason = "Target matches cloud metadata / SSRF blocklist; page script execution requires fresh human confirmation."
	} else if scan.hasSensitive {
		reason = "Batch contains both page script (eval) and sensitive interaction; gated at highest risk before step 1."
	}
	title := fmt.Sprintf("Execute page script (eval) on %s", siteLabel)
	subject := "browser:eval:" + siteLabel
	detail := fmt.Sprintf("URL: %s\nScript: %s", cmp.Or(curURL, siteLabel), preview)
	if len(scan.stepActions) > 1 {
		detail = fmt.Sprintf("URL: %s\nSteps (%d): %s\nScript: %s",
			cmp.Or(curURL, siteLabel), len(scan.stepActions), strings.Join(scan.stepActions, " -> "), preview)
	}
	return t.runActApproval(ctx, tc, poolSID, "eval", title, preview, siteLabel, subject, ToolBrowserAct, detail, reason, isMetadata, true)
}

func (t *Toolkit) requestActInteractionApproval(
	ctx context.Context,
	tc *agent.ToolContext,
	poolSID, curURL, siteLabel string,
	isMetadata bool,
	scan browserActScan,
) (bool, agent.ToolOutput) {
	reason := ""
	if isMetadata {
		reason = "Target matches cloud metadata / SSRF blocklist; interaction requires fresh human confirmation."
	} else if scan.hasSensitive {
		// 严禁把密码或凭据输入文本写入审批摘要，仅展示动作与目标控件标识。
		reason = "Batch contains sensitive interaction (" + strings.Join(scan.sensitiveDesc, ", ") + "); gated before step 1."
	}
	title := fmt.Sprintf("Run browser interaction (%s) on %s", scan.highestAction, siteLabel)
	subject := "browser:act:" + siteLabel
	summary := strings.Join(scan.stepActions, " -> ")
	detail := fmt.Sprintf("URL: %s\nSteps (%d): %s", cmp.Or(curURL, siteLabel), len(scan.stepActions), summary)
	if scan.hasSensitive {
		detail += "\nSensitive steps: " + strings.Join(scan.sensitiveDesc, "; ")
	}
	return t.runActApproval(ctx, tc, poolSID, "navigation", title, summary, siteLabel, subject, ToolBrowserAct, detail, reason, isMetadata, scan.hasSensitive || isMetadata)
}

func (t *Toolkit) runActApproval(
	ctx context.Context,
	tc *agent.ToolContext,
	poolSID, kind, title, summary, siteLabel, subject, toolName, detail, reason string,
	isMetadata, mustAskHuman bool,
) (bool, agent.ToolOutput) {
	if tc == nil {
		msg := fmt.Sprintf("approval context unavailable for %s", title)
		t.recordShortCircuit(poolSID, msg)
		return false, agent.ToolOutput{Content: msg, IsError: true, Status: "denied"}
	}
	approvalID := t.recordPendingApproval(poolSID, kind, title, summary, siteLabel, subject, false)
	dec, err := tc.Approve(ctx, agent.ApprovalRequest{
		ID:              approvalID,
		ToolName:        toolName,
		Title:           title,
		Summary:         summary,
		Reason:          reason,
		Detail:          detail,
		Subject:         subject,
		Plugin:          webpage.BrowserPluginID,
		AllowAlways:     false,
		MustAskHuman:    mustAskHuman || isMetadata,
		BypassNonExempt: isMetadata,
	})
	t.removePendingApproval(poolSID, approvalID)
	if err != nil {
		t.recordShortCircuit(poolSID, err.Error())
		return false, agent.ToolOutput{Content: "approval error: " + err.Error(), IsError: true}
	}
	if !dec.Approved() {
		msg := fmt.Sprintf("user denied %s", title)
		t.recordShortCircuit(poolSID, msg)
		return false, agent.BuildDeniedToolOutput(ctx, dec, reason, msg, msg)
	}
	return true, agent.ToolOutput{}
}
