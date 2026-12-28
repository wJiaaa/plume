// browser_act.go 实现原生 browser_act 工具，支持单步与最多 20 步批量动作流水线、
// 全量步骤执行前最高风险统一审批、同标签原子串行门控、崩溃恢复与导航后 CheckAgentNavigation 复核。
package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

var allowedBrowserActions = []string{
	"read", "click", "type", "hover", "move", "drag", "scroll",
	"press", "eval", "wait", "wait_for", "back", "forward", "reload",
}

type actStepInput struct {
	Action     string `json:"action"`
	Ref        string `json:"ref,omitempty"`
	Selector   string `json:"selector,omitempty"`
	Text       string `json:"text,omitempty"`
	X          int    `json:"x,omitempty"`
	Y          int    `json:"y,omitempty"`
	ToX        int    `json:"toX,omitempty"`
	ToY        int    `json:"toY,omitempty"`
	ToRef      string `json:"toRef,omitempty"`
	ToSelector string `json:"toSelector,omitempty"`
	DX         int    `json:"dx,omitempty"`
	DY         int    `json:"dy,omitempty"`
	Key        string `json:"key,omitempty"`
	Script     string `json:"script,omitempty"`
	WaitMs     int    `json:"waitMs,omitempty"`
	TimeoutMs  int    `json:"timeoutMs,omitempty"`
	State      string `json:"state,omitempty"`
	Label      string `json:"label,omitempty"`
}

type actToolInput struct {
	TabID      string         `json:"tabId,omitempty"`
	AgentID    string         `json:"agentId,omitempty"`
	AgentLabel string         `json:"agentLabel,omitempty"`
	Action     string         `json:"action,omitempty"`
	Ref        string         `json:"ref,omitempty"`
	Selector   string         `json:"selector,omitempty"`
	Text       string         `json:"text,omitempty"`
	X          int            `json:"x,omitempty"`
	Y          int            `json:"y,omitempty"`
	ToX        int            `json:"toX,omitempty"`
	ToY        int            `json:"toY,omitempty"`
	ToRef      string         `json:"toRef,omitempty"`
	ToSelector string         `json:"toSelector,omitempty"`
	DX         int            `json:"dx,omitempty"`
	DY         int            `json:"dy,omitempty"`
	Key        string         `json:"key,omitempty"`
	Script     string         `json:"script,omitempty"`
	WaitMs     int            `json:"waitMs,omitempty"`
	TimeoutMs  int            `json:"timeoutMs,omitempty"`
	State      string         `json:"state,omitempty"`
	Label      string         `json:"label,omitempty"`
	Steps      []actStepInput `json:"steps,omitempty"`
	Read       bool           `json:"read,omitempty"`
	Offset     int            `json:"offset,omitempty"`
	MaxChars   int            `json:"maxChars,omitempty"`
}

type browserActTool struct{ tk *Toolkit }

var _ agent.InputAwareReadOnlyTool = (*browserActTool)(nil)

func (t *browserActTool) ReadOnly() bool { return false }

// ReadOnlyForInput 仅当单步动作是纯读取 read 时允许在只读计划模式与并行只读批次中执行。
func (t *browserActTool) ReadOnlyForInput(input json.RawMessage) bool {
	var in actToolInput
	if json.Unmarshal(input, &in) != nil {
		return false
	}
	steps, err := buildActSteps(in)
	return err == nil && len(steps) == 1 && steps[0].Action == "read"
}

func (t *browserActTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolBrowserAct, Kind: prompt.ToolKindCommand, Plugin: deskweb.BrowserPluginID, Builtin: true}
}

func (t *browserActTool) Definition() llm.ToolDefinition {
	stepProps := map[string]any{
		"action":     map[string]any{"type": "string", "enum": allowedBrowserActions},
		"ref":        map[string]any{"type": "string", "description": "Short element ref ID from latest snapshot (e.g. 'e1')."},
		"selector":   map[string]any{"type": "string"},
		"text":       map[string]any{"type": "string"},
		"x":          map[string]any{"type": "integer"},
		"y":          map[string]any{"type": "integer"},
		"toX":        map[string]any{"type": "integer"},
		"toY":        map[string]any{"type": "integer"},
		"toRef":      map[string]any{"type": "string"},
		"toSelector": map[string]any{"type": "string"},
		"dx":         map[string]any{"type": "integer"},
		"dy":         map[string]any{"type": "integer"},
		"key":        map[string]any{"type": "string"},
		"script":     map[string]any{"type": "string"},
		"waitMs":     map[string]any{"type": "integer"},
		"timeoutMs":  map[string]any{"type": "integer"},
		"state":      map[string]any{"type": "string", "enum": []string{"visible", "hidden", "attached", "detached"}},
		"label":      map[string]any{"type": "string"},
	}
	rootProps := map[string]any{
		"tabId":      map[string]any{"type": "string"},
		"agentId":    map[string]any{"type": "string"},
		"agentLabel": map[string]any{"type": "string"},
		"read":       map[string]any{"type": "boolean"},
		"offset":     map[string]any{"type": "integer"},
		"maxChars":   map[string]any{"type": "integer"},
		"steps": map[string]any{
			"type":        "array",
			"description": "Optional ordered list of up to 20 actions executed consecutively. Stops on first failure.",
			"items":       map[string]any{"type": "object", "properties": stepProps, "required": []string{"action"}},
		},
	}
	for k, v := range stepProps {
		rootProps[k] = v
	}
	return llm.ToolDefinition{
		Name:        ToolBrowserAct,
		Description: "Interact with or read a built-in browser tab. Supports single action or batched steps pipeline: read, click, type, hover, move, drag, scroll, press, eval, wait, wait_for, back, forward, and reload.",
		InputSchema: map[string]any{"type": "object", "properties": rootProps},
	}
}

func (t *browserActTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !t.tk.BrowserEnabled() {
		return agent.ToolOutput{Content: "built-in browser module is disabled", IsError: true}
	}
	svc := t.tk.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return agent.ToolOutput{Content: "browser service unavailable", IsError: true}
	}
	var in actToolInput
	if err := json.Unmarshal(input, &in); err != nil {
		return agent.ToolOutput{Content: "invalid browser_act input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	steps, err := buildActSteps(in)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, SkipRepetition: true}
	}
	isSingleRead := len(steps) == 1 && steps[0].Action == "read"
	scan := scanBrowserActRisk(steps)

	mgr := svc.BrowserManager()
	sid := mgr.ResolveSessionForTab(t.tk.resolveSessionID(ctx, tc), in.TabID)
	poolSID, actor := t.tk.resolveActor(sid, in.AgentID, in.AgentLabel)

	if !isSingleRead {
		if tc != nil && tc.EffectiveReadOnly {
			msg := fmt.Sprintf("browser_act(%s) is disabled in read-only plan mode", cmp.Or(scan.highestAction, steps[0].Action))
			t.tk.recordShortCircuit(poolSID, msg)
			return agent.ToolOutput{Content: msg, IsError: true, Status: "denied", Summary: msg}
		}
		if reason, tripped := t.tk.checkShortCircuit(poolSID); tripped {
			return shortCircuitOutput(ToolBrowserAct+":"+cmp.Or(scan.highestAction, steps[0].Action), reason)
		}
	}

	targetInfo, ok := mgr.ResolveTargetTabForActor(poolSID, actor, in.TabID, !isSingleRead)
	if !ok {
		return agent.ToolOutput{Content: deskweb.ErrTabNotFound.Error(), IsError: true}
	}
	// 休眠标签唤醒前先按持久化目标核验审批与云元数据拦截，绝不在审批前发起网络请求。
	approvedMetaOrigin, pageOK, deniedOut := t.tk.ensureTabPageApproved(ctx, tc, poolSID, targetInfo.URL, targetInfo.LocalPath, !isSingleRead)
	if !pageOK {
		return deniedOut
	}
	if !isSingleRead {
		// 批处理执行前扫描全量步骤并按批次最高风险统一审批，避免前序低风险步骤先产生副作用。
		if riskOK, riskOut := t.tk.approveActRiskIfNeeded(ctx, tc, poolSID, targetInfo.URL, scan); !riskOK {
			return riskOut
		}
	}
	lease := t.tk.browserLease()
	svc.RegisterLease(lease)
	if err := mgr.BindDormantTabLease(poolSID, targetInfo.ID, lease, t.tk.resolveSurfaceID(poolSID)); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	info, handle, err := mgr.ResolveHandleForActor(ctx, poolSID, actor, targetInfo.ID, !isSingleRead)
	if err != nil {
		if !isSingleRead {
			t.tk.recordShortCircuit(poolSID, err.Error())
		}
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}

	liveURL := cmp.Or(strings.TrimSpace(handle.URL()), info.URL)
	if liveURL != targetInfo.URL {
		approvedMetaOrigin, pageOK, deniedOut = t.tk.ensureTabPageApproved(ctx, tc, poolSID, liveURL, info.LocalPath, !isSingleRead)
		if !pageOK {
			return deniedOut
		}
	}
	if isSingleRead {
		return t.tk.executeSingleActRead(ctx, mgr, poolSID, actor, info, handle, in)
	}
	return t.tk.executeActPipeline(ctx, mgr, poolSID, actor, info, handle, in, steps, approvedMetaOrigin)
}

func (t *Toolkit) executeSingleActRead(
	ctx context.Context,
	mgr *deskweb.BrowserManager,
	poolSID string,
	actor deskweb.AgentActor,
	info deskweb.TabInfo,
	handle deskweb.BrowserPageHandle,
	in actToolInput,
) agent.ToolOutput {
	releaseGate, err := mgr.AcquireTabOp(ctx, poolSID, info.ID, actor, "read page", 1, 1, false)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	defer releaseGate()
	offset, maxChars := clampReadParams(in.Offset, in.MaxChars)
	snap, err := handle.ReadSnapshot(ctx, deskweb.PageReadRequest{
		Selector: strings.TrimSpace(in.Selector),
		Offset:   offset,
		MaxChars: maxChars,
	})
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	if info.LastPopupLogin != nil {
		mgr.ClearPopupLoginResult(poolSID, info.ID)
	}
	return formatPageSnapshotOutput(info, handle, snap, browserdata.DetectWall(snap.WallSignals), "read page content")
}

func (t *Toolkit) executeActPipeline(
	ctx context.Context,
	mgr *deskweb.BrowserManager,
	poolSID string,
	actor deskweb.AgentActor,
	info deskweb.TabInfo,
	handle deskweb.BrowserPageHandle,
	in actToolInput,
	steps []deskweb.ActRequest,
	approvedMetaOrigin string,
) agent.ToolOutput {
	if t.opts.OnStopInspectForAgent != nil {
		t.opts.OnStopInspectForAgent(poolSID)
	}
	mgr.MarkTurnUsingBrowser(poolSID)
	firstLbl := browserdata.DescribeActLabel(steps[0])
	releaseGate, err := mgr.AcquireTabOp(ctx, poolSID, info.ID, actor, firstLbl, 1, len(steps), true)
	if err != nil {
		t.recordShortCircuit(poolSID, err.Error())
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	keepThinking := false
	defer func() {
		releaseGate()
		if keepThinking {
			mgr.SetTabAgentThinking(poolSID, info.ID, actor)
		} else {
			mgr.ReleaseTabAgentLock(poolSID, info.ID, actor.ID, "act_done")
		}
	}()
	if t.opts.OnRevealBrowserPanel != nil {
		t.opts.OnRevealBrowserPanel(poolSID)
	}

	out, lastOutcome, dialogs, completedAll := t.runActSteps(ctx, mgr, poolSID, actor, info, handle, steps, approvedMetaOrigin)
	if !completedAll {
		return out
	}
	if t.opts.OnBrowserMutated != nil {
		t.opts.OnBrowserMutated(poolSID, info.ID)
	}
	if in.Read {
		offset, maxChars := clampReadParams(in.Offset, in.MaxChars)
		if snap, rErr := handle.ReadSnapshot(ctx, deskweb.PageReadRequest{
			Selector: strings.TrimSpace(in.Selector),
			Offset:   offset,
			MaxChars: maxChars,
		}); rErr == nil {
			snap.Dialogs = browserdata.MergeDialogs(dialogs, snap.Dialogs)
			if info.LastPopupLogin != nil {
				mgr.ClearPopupLoginResult(poolSID, info.ID)
			}
			wall := browserdata.DetectWall(snap.WallSignals)
			keepThinking = wall.Wall == browserdata.WallNone
			summary := fmt.Sprintf("executed %s and read page", steps[0].Action)
			if len(steps) > 1 {
				summary = fmt.Sprintf("completed %d browser steps and read page", len(steps))
			}
			return formatPageSnapshotOutput(info, handle, snap, wall, summary)
		}
	}
	keepThinking = true
	payload := map[string]any{
		"tabId":          info.ID,
		"url":            cmp.Or(handle.URL(), info.URL),
		"title":          cmp.Or(handle.Title(), info.Title),
		"action":         steps[len(steps)-1].Action,
		"ok":             true,
		"message":        lastOutcome.Message,
		"targetText":     lastOutcome.TargetText,
		"completedSteps": len(steps),
		"totalSteps":     len(steps),
	}
	if lastOutcome.Value != nil {
		payload["value"] = lastOutcome.Value
	}
	if len(dialogs) > 0 {
		payload["dialogs"] = dialogs
	}
	raw, _ := json.Marshal(payload)
	summary := fmt.Sprintf("browser_act(%s)", steps[0].Action)
	if len(steps) > 1 {
		summary = fmt.Sprintf("completed %d browser steps", len(steps))
	}
	return agent.ToolOutput{Content: string(raw), Details: raw, Summary: summary}
}

func (t *Toolkit) runActSteps(
	ctx context.Context,
	mgr *deskweb.BrowserManager,
	poolSID string,
	actor deskweb.AgentActor,
	info deskweb.TabInfo,
	handle deskweb.BrowserPageHandle,
	steps []deskweb.ActRequest,
	approvedMetaOrigin string,
) (agent.ToolOutput, deskweb.ActOutcome, []deskweb.DialogRecord, bool) {
	var dialogs []deskweb.DialogRecord
	var lastOut deskweb.ActOutcome
	for i, step := range steps {
		mgr.SetTabAgentLock(poolSID, info.ID, actor, browserdata.DescribeActLabel(step), i+1, len(steps))
		beforeURL := cmp.Or(strings.TrimSpace(handle.URL()), info.URL)
		out, err := executeSingleActStep(ctx, handle, step)
		if err != nil {
			t.recordShortCircuit(poolSID, err.Error())
			return agent.ToolOutput{Content: err.Error(), IsError: true}, lastOut, dialogs, false
		}
		dialogs = browserdata.MergeDialogs(dialogs, out.Dialogs)
		lastOut = out
		if !out.OK {
			failOut := buildFailedActOutput(info.ID, step.Action, out, i, len(steps), dialogs)
			t.recordShortCircuit(poolSID, failOut.Summary)
			return failOut, lastOut, dialogs, false
		}
		if deniedOut, blocked := t.settleAndCheckStepNav(ctx, mgr, poolSID, info, handle, step, beforeURL, out.MayNavigate, approvedMetaOrigin, i, len(steps), dialogs); blocked {
			return deniedOut, lastOut, dialogs, false
		}
		if i+1 < len(steps) {
			if pErr := deskweb.PaceBatchVisualStep(ctx, handle, step.Action, steps[i+1].Action); pErr != nil {
				return agent.ToolOutput{Content: pErr.Error(), IsError: true, Status: "stopped"}, lastOut, dialogs, false
			}
		}
	}
	return agent.ToolOutput{}, lastOut, dialogs, true
}

func executeSingleActStep(ctx context.Context, handle deskweb.BrowserPageHandle, step deskweb.ActRequest) (deskweb.ActOutcome, error) {
	if step.Action == "reload" {
		if cp, ok := handle.(interface {
			IsCrashed() bool
			RecoverCrash()
		}); ok && cp.IsCrashed() {
			cp.RecoverCrash()
			return deskweb.ActOutcome{OK: true, Message: "recovered"}, nil
		}
	}
	if step.Action == "wait_for" {
		return deskweb.RunWaitForCondition(ctx, handle, step)
	}
	return handle.Act(ctx, step)
}

func (t *Toolkit) settleAndCheckStepNav(
	ctx context.Context,
	mgr *deskweb.BrowserManager,
	poolSID string,
	info deskweb.TabInfo,
	handle deskweb.BrowserPageHandle,
	step deskweb.ActRequest,
	beforeURL string,
	mayNavigate bool,
	approvedMetaOrigin string,
	stepIdx, totalSteps int,
	dialogs []deskweb.DialogRecord,
) (agent.ToolOutput, bool) {
	navSnap, _, navErr := deskweb.SettleNavigationAfterAct(ctx, mgr, handle, step.Action, beforeURL, mayNavigate)
	afterURL := cmp.Or(strings.TrimSpace(navSnap.URL), strings.TrimSpace(handle.URL()))
	if navErr != nil || afterURL == "" {
		return agent.ToolOutput{}, false
	}
	if afterURL != beforeURL {
		mgr.ClearPopupLoginResult(poolSID, info.ID)
	}
	if approvedMetaOrigin != "" {
		if _, afterOrigin, _, ok := deskweb.NormalizeOrigin(afterURL); ok && afterOrigin == approvedMetaOrigin {
			return agent.ToolOutput{}, false
		}
	}
	allowed, reason := deskweb.CheckAgentNavigation(beforeURL, afterURL, func(origin string) bool {
		return t.isOriginApprovedForNav(poolSID, origin)
	})
	if allowed {
		return agent.ToolOutput{}, false
	}
	t.recordShortCircuit(poolSID, reason)
	if _, normOrigin, host, ok := deskweb.NormalizeOrigin(afterURL); ok {
		t.recordPendingApproval(poolSID, "navigation", "Approval required: "+normOrigin, reason, normOrigin, "browser:site:"+normOrigin, !browserdata.IsCloudMetadataHost(host))
	}
	payload := map[string]any{
		"tabId":          info.ID,
		"url":            afterURL,
		"action":         step.Action,
		"denied":         true,
		"message":        reason,
		"completedSteps": stepIdx + 1,
		"totalSteps":     totalSteps,
		"dialogs":        dialogs,
	}
	raw, _ := json.Marshal(payload)
	return agent.ToolOutput{Content: string(raw), Details: raw, IsError: true, Status: "denied", Summary: reason}, true
}

func buildFailedActOutput(
	tabID, action string,
	out deskweb.ActOutcome,
	completedSteps, totalSteps int,
	dialogs []deskweb.DialogRecord,
) agent.ToolOutput {
	msg := strings.TrimSpace(out.Message)
	if out.Occluded {
		msg = fmt.Sprintf(
			"click blocked: target element is occluded by %s (%s). Dismiss the covering element or scroll before retrying.",
			out.OccludedBy, out.OccludedSelector,
		)
	}
	if msg == "" {
		msg = fmt.Sprintf("browser_act(%s) failed", action)
	}
	raw, _ := json.Marshal(map[string]any{
		"tabId": tabID, "action": action, "ok": false,
		"occluded": out.Occluded, "occludedBy": out.OccludedBy, "occludedSelector": out.OccludedSelector,
		"completedSteps": completedSteps, "totalSteps": totalSteps, "dialogs": dialogs, "error": msg,
	})
	return agent.ToolOutput{Content: string(raw), Details: raw, IsError: true, Summary: msg}
}

func buildActSteps(in actToolInput) ([]deskweb.ActRequest, error) {
	if len(in.Steps) > 0 {
		if len(in.Steps) > deskweb.MaxActSteps {
			return nil, fmt.Errorf("browser_act steps exceeds limit (%d > %d)", len(in.Steps), deskweb.MaxActSteps)
		}
		steps := make([]deskweb.ActRequest, 0, len(in.Steps))
		for i, s := range in.Steps {
			norm, err := normalizeActStep(s)
			if err != nil {
				return nil, fmt.Errorf("browser_act steps[%d]: %w", i, err)
			}
			steps = append(steps, norm)
		}
		return steps, nil
	}
	single, err := normalizeActStep(actStepInput{
		Action: in.Action, Ref: in.Ref, Selector: in.Selector, Text: in.Text,
		X: in.X, Y: in.Y, ToX: in.ToX, ToY: in.ToY, ToRef: in.ToRef, ToSelector: in.ToSelector,
		DX: in.DX, DY: in.DY, Key: in.Key, Script: in.Script,
		WaitMs: in.WaitMs, TimeoutMs: in.TimeoutMs, State: in.State, Label: in.Label,
	})
	if err != nil {
		return nil, err
	}
	return []deskweb.ActRequest{single}, nil
}

func normalizeActStep(s actStepInput) (deskweb.ActRequest, error) {
	action := strings.ToLower(strings.TrimSpace(s.Action))
	if action == "" {
		return deskweb.ActRequest{}, fmt.Errorf("browser_act requires action or non-empty steps")
	}
	if !slices.Contains(allowedBrowserActions, action) {
		return deskweb.ActRequest{}, fmt.Errorf("unsupported browser_act action %q", action)
	}
	waitMs := min(max(s.WaitMs, 0), deskweb.MaxWaitForTimeoutMs)
	timeoutMs := s.TimeoutMs
	if timeoutMs <= 0 && action == "wait_for" {
		timeoutMs = deskweb.DefaultWaitForTimeoutMs
	}
	timeoutMs = min(max(timeoutMs, 0), deskweb.MaxWaitForTimeoutMs)
	return deskweb.ActRequest{
		Action:     action,
		Ref:        strings.TrimSpace(s.Ref),
		Selector:   strings.TrimSpace(s.Selector),
		Text:       s.Text,
		X:          s.X,
		Y:          s.Y,
		ToX:        s.ToX,
		ToY:        s.ToY,
		ToRef:      strings.TrimSpace(s.ToRef),
		ToSelector: strings.TrimSpace(s.ToSelector),
		DX:         s.DX,
		DY:         s.DY,
		Key:        strings.TrimSpace(s.Key),
		Script:     s.Script,
		WaitMs:     waitMs,
		TimeoutMs:  timeoutMs,
		State:      strings.ToLower(strings.TrimSpace(s.State)),
		Label:      strings.TrimSpace(s.Label),
	}, nil
}
