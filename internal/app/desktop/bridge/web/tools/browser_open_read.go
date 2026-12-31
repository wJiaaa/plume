// browser_open_read.go 实现原生 browser_open 与 browser_read 工具，
// 强制在真实建页与网络加载前执行 CheckAgentNavigation 与审批门控，并输出结构化页面快照与墙信号。
package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

type openToolInput struct {
	URL        string `json:"url"`
	NewTab     bool   `json:"newTab,omitempty"`
	Viewport   string `json:"viewport,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	AgentID    string `json:"agentId,omitempty"`
	AgentLabel string `json:"agentLabel,omitempty"`
	zoom       float64
}

type readToolInput struct {
	TabID      string `json:"tabId,omitempty"`
	Selector   string `json:"selector,omitempty"`
	Offset     int    `json:"offset,omitempty"`
	MaxChars   int    `json:"maxChars,omitempty"`
	AgentID    string `json:"agentId,omitempty"`
	AgentLabel string `json:"agentLabel,omitempty"`
}

type browserOpenTool struct{ tk *Toolkit }

func (t *browserOpenTool) ReadOnly() bool { return false }

func (t *browserOpenTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolBrowserOpen, Kind: prompt.ToolKindCommand, Plugin: webpage.BrowserPluginID, Builtin: true}
}

func (t *browserOpenTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolBrowserOpen,
		Description: "Open an http/https URL or validated local single .html file in Plume's built-in browser (requires per-site/file approval), wait for content stability, and return page text, up to 120 interactive elements, and wall signals.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url":        map[string]any{"type": "string", "description": "Target http/https URL or local .html file path."},
				"newTab":     map[string]any{"type": "boolean", "description": "Open in a new tab instead of reusing the current Agent tab."},
				"viewport":   map[string]any{"type": "string", "enum": []string{"desktop", "tablet", "mobile", "responsive", "custom"}},
				"width":      map[string]any{"type": "integer", "description": "Optional custom CSS viewport width (320-3840)."},
				"height":     map[string]any{"type": "integer", "description": "Optional custom CSS viewport height (240-2160)."},
				"agentId":    map[string]any{"type": "string"},
				"agentLabel": map[string]any{"type": "string"},
			},
			"required": []string{"url"},
		},
	}
}

func (t *browserOpenTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !t.tk.BrowserEnabled() {
		return agent.ToolOutput{Content: "built-in browser module is disabled", IsError: true}
	}
	svc := t.tk.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return agent.ToolOutput{Content: "browser service unavailable", IsError: true}
	}
	var in openToolInput
	if err := json.Unmarshal(input, &in); err != nil {
		return agent.ToolOutput{Content: "invalid browser_open input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	return t.tk.runOpen(ctx, &browserOp{tc: tc}, in)
}

// runOpen 是打开网页的唯一流程：批准站点之后才建页，落地后再核对一次是不是跳去了别的站点。
func (t *Toolkit) runOpen(ctx context.Context, op *browserOp, in openToolInput) agent.ToolOutput {
	poolSID, actor := t.resolveActor(t.opSessionID(ctx, op), in.AgentID, in.AgentLabel)
	if op.readOnly() {
		msg := "browser_open is disabled in read-only plan mode"
		t.tripShortCircuit(op, poolSID, msg)
		return agent.ToolOutput{Content: msg, IsError: true, Status: "denied", Summary: msg}
	}
	if reason, tripped := t.checkShortCircuit(poolSID); tripped && op.plugin == nil {
		return shortCircuitOutput(ToolBrowserOpen, reason)
	}

	polOpts := t.opPolicy(op, poolSID)
	target, err := classifyTarget(in.URL, polOpts)
	if err != nil {
		t.tripShortCircuit(op, poolSID, err.Error())
		out := op.fail(err)
		out.Summary = "browser_open blocked by policy"
		return out
	}

	// 发起任何真实建页或网络导航前必须先完成 CheckAgentNavigation 与审批门控。
	if ok, deniedOut := t.approveNavigationTarget(ctx, op, poolSID, "", target, ""); !ok {
		return deniedOut
	}
	askedOrigins := map[string]bool{target.origin: true}
	return t.openApprovedTarget(ctx, op, poolSID, actor, in, polOpts, target, askedOrigins)
}

func (t *Toolkit) openApprovedTarget(
	ctx context.Context,
	op *browserOp,
	poolSID string,
	actor deskweb.AgentActor,
	in openToolInput,
	polOpts webpage.PolicyOptions,
	target classifiedTarget,
	askedOrigins map[string]bool,
) agent.ToolOutput {
	svc := t.Service()
	mgr := svc.BrowserManager()
	if t.opts.OnStopInspectForAgent != nil {
		t.opts.OnStopInspectForAgent(poolSID)
	}
	mgr.MarkTurnUsingBrowser(poolSID)

	lease, surfID := t.opLease(op, poolSID)
	svc.RegisterLease(lease)
	prep, err := mgr.PrepareOpenTabForActor(lease, poolSID, surfID, actor, target.resolved, in.NewTab, true)
	if err != nil {
		t.tripShortCircuit(op, poolSID, err.Error())
		return op.fail(fmt.Errorf("browser_open failed: %w", err))
	}

	releaseGate, err := mgr.AcquireTabOp(ctx, poolSID, prep.Info.ID, actor, "open page", 1, 1, true)
	if err != nil {
		t.tripShortCircuit(op, poolSID, err.Error())
		return op.fail(fmt.Errorf("browser_open failed: %w", err))
	}
	keepThinking := false
	defer func() {
		releaseGate()
		if keepThinking && op.plugin == nil {
			mgr.SetTabAgentThinking(poolSID, prep.Info.ID, actor)
		} else {
			mgr.ReleaseTabAgentLock(poolSID, prep.Info.ID, actor.ID, "open_done")
		}
	}()
	if t.opts.OnRevealBrowserPanel != nil && op.plugin == nil {
		t.opts.OnRevealBrowserPanel(poolSID)
	}

	info, handle, err := mgr.CompleteOpenTab(ctx, prep)
	if err != nil {
		t.tripShortCircuit(op, poolSID, err.Error())
		return op.fail(fmt.Errorf("browser_open failed: %w", err))
	}
	if strings.TrimSpace(in.Viewport) != "" || in.Width > 0 || in.Height > 0 || in.zoom > 0 {
		vp := normalizeViewportInput(in.Viewport, in.Width, in.Height, in.zoom)
		info, err = mgr.UpdateViewportForActor(ctx, poolSID, actor, info.ID, vp, true)
		if err != nil {
			t.tripShortCircuit(op, poolSID, err.Error())
			return op.fail(fmt.Errorf("browser_open viewport failed: %w", err))
		}
	}

	snap, err := mgr.WaitStable(ctx, handle, waitStableLimit)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.tripShortCircuit(op, poolSID, err.Error())
		return op.fail(fmt.Errorf("browser_open wait failed: %w", err))
	}

	landedURL := cmp.Or(strings.TrimSpace(snap.URL), strings.TrimSpace(handle.URL()), info.URL)
	if redirectedOut, handled := t.checkPostOpenRedirect(ctx, op, poolSID, actor, in, polOpts, target, landedURL, askedOrigins); handled {
		return redirectedOut
	}

	t.clearPendingApprovalsForOrigin(poolSID, targetApprovalKind(target), target.origin)
	if info.LastPopupLogin != nil {
		mgr.ClearPopupLoginResult(poolSID, info.ID)
	}
	if t.opts.OnBrowserMutated != nil {
		t.opts.OnBrowserMutated(poolSID, info.ID)
	}
	wall := browserdata.DetectWall(snap.WallSignals)
	keepThinking = wall.Wall == browserdata.WallNone
	op.result = BrowserResult{Tab: currentTab(info, handle), Page: &snap, Wall: wall, Dialogs: snap.Dialogs}
	return formatPageSnapshotOutput(info, handle, snap, wall, "opened "+cmp.Or(strings.TrimSpace(snap.Title), strings.TrimSpace(info.Title), target.label))
}

func (t *Toolkit) checkPostOpenRedirect(
	ctx context.Context,
	op *browserOp,
	poolSID string,
	actor deskweb.AgentActor,
	in openToolInput,
	polOpts webpage.PolicyOptions,
	target classifiedTarget,
	landedURL string,
	askedOrigins map[string]bool,
) (agent.ToolOutput, bool) {
	if target.resolved.Kind != webpage.TargetHTTP || landedURL == "" {
		return agent.ToolOutput{}, false
	}
	_, landedOrigin, _, landedOK := webpage.NormalizeOrigin(landedURL)
	// 若本次就是人工单次批准的云元数据地址且未跨源跳转，放行当前这一次已批准打开。
	if target.isMetadata && landedOK && landedOrigin == target.origin {
		return agent.ToolOutput{}, false
	}
	allowed, reason := webpage.CheckAgentNavigation(target.resolved.URL, landedURL, func(origin string) bool {
		return t.isOriginApprovedForNav(poolSID, origin)
	})
	if allowed {
		return agent.ToolOutput{}, false
	}
	redirectTarget, err := classifyTarget(landedURL, polOpts)
	if err != nil {
		t.tripShortCircuit(op, poolSID, reason)
		return agent.ToolOutput{Content: reason, IsError: true, Status: "denied"}, true
	}
	if askedOrigins[redirectTarget.origin] {
		t.tripShortCircuit(op, poolSID, reason)
		return agent.ToolOutput{Content: reason, IsError: true, Status: "denied"}, true
	}
	askedOrigins[redirectTarget.origin] = true
	if ok, deniedOut := t.approveNavigationTarget(ctx, op, poolSID, target.resolved.URL, redirectTarget, reason); !ok {
		return deniedOut, true
	}
	nextIn := in
	nextIn.URL = redirectTarget.resolved.URL
	nextIn.NewTab = false
	return t.openApprovedTarget(ctx, op, poolSID, actor, nextIn, polOpts, redirectTarget, askedOrigins), true
}

type browserReadTool struct{ tk *Toolkit }

func (t *browserReadTool) ReadOnly() bool { return true }

func (t *browserReadTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolBrowserRead, Kind: prompt.ToolKindView, Plugin: webpage.BrowserPluginID, Builtin: true}
}

func (t *browserReadTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolBrowserRead,
		Description: "Read paginated text content and up to 120 interactive elements from the active or specified built-in browser tab without mutating page state.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":      map[string]any{"type": "string", "description": "Optional target tab ID; defaults to the active browser tab."},
				"selector":   map[string]any{"type": "string", "description": "Optional CSS selector to scope text extraction; falls back to full page if not found."},
				"offset":     map[string]any{"type": "integer", "minimum": 0},
				"maxChars":   map[string]any{"type": "integer", "minimum": 1, "maximum": deskweb.MaxReadChars},
				"agentId":    map[string]any{"type": "string"},
				"agentLabel": map[string]any{"type": "string"},
			},
		},
	}
}

func (t *browserReadTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !t.tk.BrowserEnabled() {
		return agent.ToolOutput{Content: "built-in browser module is disabled", IsError: true}
	}
	svc := t.tk.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return agent.ToolOutput{Content: "browser service unavailable", IsError: true}
	}
	var in readToolInput
	if len(bytes.TrimSpace(input)) > 0 {
		if err := json.Unmarshal(input, &in); err != nil {
			return agent.ToolOutput{Content: "invalid browser_read input: " + err.Error(), IsError: true, SkipRepetition: true}
		}
	}
	op := &browserOp{tc: tc}
	mgr := svc.BrowserManager()
	sid := mgr.ResolveSessionForTab(t.tk.resolveSessionID(ctx, tc), in.TabID)
	poolSID, actor := t.tk.resolveActor(sid, in.AgentID, in.AgentLabel)
	targetInfo, ok := mgr.ResolveTargetTabForActor(poolSID, actor, in.TabID, true)
	if !ok {
		return agent.ToolOutput{Content: deskweb.ErrTabNotFound.Error(), IsError: true}
	}
	// 休眠标签唤醒前先核对页面审批与云元数据拦截，避免未获批页面提前发出网络请求。
	if _, ok, deniedOut := t.tk.ensureTabPageApproved(ctx, op, poolSID, targetInfo.URL, targetInfo.LocalPath, false); !ok {
		return deniedOut
	}
	lease := t.tk.browserLease()
	svc.RegisterLease(lease)
	if err := mgr.BindDormantTabLease(poolSID, targetInfo.ID, lease, t.tk.resolveSurfaceID(poolSID)); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	info, handle, err := mgr.ResolveHandleForActor(ctx, poolSID, actor, targetInfo.ID, false)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	curURL := cmp.Or(strings.TrimSpace(handle.URL()), info.URL)
	if _, ok, deniedOut := t.tk.ensureTabPageApproved(ctx, op, poolSID, curURL, info.LocalPath, false); !ok {
		return deniedOut
	}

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
		return agent.ToolOutput{Content: "browser_read failed: " + err.Error(), IsError: true}
	}
	if info.LastPopupLogin != nil {
		mgr.ClearPopupLoginResult(poolSID, info.ID)
	}
	wall := browserdata.DetectWall(snap.WallSignals)
	return formatPageSnapshotOutput(info, handle, snap, wall, "read page content")
}

func (t *Toolkit) ensureTabPageApproved(
	ctx context.Context,
	op *browserOp,
	poolSID, curURL, localPath string,
	recordSC bool,
) (string, bool, agent.ToolOutput) {
	trimmed := strings.TrimSpace(curURL)
	if _, origin, host, ok := webpage.NormalizeOrigin(trimmed); ok {
		if browserdata.IsCloudMetadataHost(host) {
			target := classifiedTarget{
				resolved:   webpage.ResolvedTarget{Kind: webpage.TargetHTTP, URL: trimmed, DisplayLabel: origin},
				origin:     origin,
				host:       host,
				subject:    "browser:site:" + origin,
				label:      origin,
				isMetadata: true,
			}
			approved, out := t.requestTargetApproval(ctx, op, poolSID, target, "")
			return origin, approved, out
		}
		if t.isOriginApprovedForNav(poolSID, origin) || t.useOncePermit(op, poolSID, "navigation", origin) {
			return origin, true, agent.ToolOutput{}
		}
		msg := fmt.Sprintf("page origin %s is not approved; the user can approve it in the browser panel and then you retry, or open it with browser_open", origin)
		if recordSC {
			t.tripShortCircuit(op, poolSID, msg)
		}
		t.recordBlockedApproval(op, poolSID, "navigation", "Approval required: "+origin, msg, origin, "browser:site:"+origin, true)
		return origin, false, agent.ToolOutput{Content: msg, IsError: true, Status: "denied", Summary: "unapproved browser page"}
	}
	if svc := t.Service(); svc != nil && svc.BrowserManager() != nil {
		if _, approved := svc.BrowserManager().CheckPageApproved(poolSID, trimmed, localPath); approved {
			return "", true, agent.ToolOutput{}
		}
	}
	msg := "current browser page is blank or unapproved; open an approved URL with browser_open first"
	if recordSC {
		t.tripShortCircuit(op, poolSID, msg)
	}
	return "", false, agent.ToolOutput{Content: msg, IsError: true, Status: "denied", Summary: "unapproved browser page"}
}

func formatPageSnapshotOutput(
	info deskweb.TabInfo,
	handle deskweb.BrowserPageHandle,
	snap deskweb.PageSnapshot,
	wall browserdata.WallResult,
	summary string,
) agent.ToolOutput {
	els := snap.Elements
	if len(els) > deskweb.MaxInteractiveElements {
		els = els[:deskweb.MaxInteractiveElements]
	}
	curURL := cmp.Or(strings.TrimSpace(snap.URL), strings.TrimSpace(handle.URL()), info.URL)
	curTitle := cmp.Or(strings.TrimSpace(snap.Title), strings.TrimSpace(handle.Title()), info.Title)
	payload := map[string]any{
		"tabId":      info.ID,
		"url":        curURL,
		"title":      curTitle,
		"text":       snap.Text,
		"totalChars": snap.TotalChars,
		"offset":     snap.Offset,
		"elements":   els,
	}
	vpOut := map[string]any{"preset": info.Viewport.Preset, "zoom": info.Viewport.Zoom}
	if info.Viewport.Width > 0 {
		vpOut["targetWidth"] = info.Viewport.Width
		vpOut["targetHeight"] = info.Viewport.Height
	}
	if snap.ViewportWidth > 0 && snap.ViewportHeight > 0 {
		vpOut["innerWidth"] = snap.ViewportWidth
		vpOut["innerHeight"] = snap.ViewportHeight
	}
	payload["viewport"] = vpOut
	if snap.NextOffset > 0 {
		payload["nextOffset"] = snap.NextOffset
	}
	if snap.FallbackFullPage {
		payload["fallbackFullPage"] = true
	}
	if len(snap.Dialogs) > 0 {
		payload["dialogs"] = snap.Dialogs
	}
	if wall.Wall != browserdata.WallNone {
		payload["wall"] = wall.Wall
		if wall.Provider != "" {
			payload["wallProvider"] = wall.Provider
		}
		payload["wallReason"] = wall.Reason
		payload["wallHint"] = wall.Hint
	}
	if info.LastPopupLogin != nil {
		payload["popupLogin"] = info.LastPopupLogin
	}
	raw, _ := json.Marshal(payload)
	return agent.ToolOutput{Content: string(raw), Details: raw, Summary: summary}
}
