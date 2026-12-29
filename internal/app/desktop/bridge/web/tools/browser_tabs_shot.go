// browser_tabs_shot.go 实现原生 browser_tabs、browser_viewport 与 browser_screenshot 工具；
// 截图保存路径强制经 SaveBrowserScreenshotToFile 校验工作区边界与敏感目录，并返回多模态图片块。
package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"strings"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

type tabsToolInput struct {
	Action     string  `json:"action"`
	TabID      string  `json:"tabId,omitempty"`
	AgentID    string  `json:"agentId,omitempty"`
	AgentLabel string  `json:"agentLabel,omitempty"`
	Preset     string  `json:"preset,omitempty"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	Zoom       float64 `json:"zoom,omitempty"`
}

type viewportToolInput struct {
	TabID      string  `json:"tabId,omitempty"`
	AgentID    string  `json:"agentId,omitempty"`
	AgentLabel string  `json:"agentLabel,omitempty"`
	Preset     string  `json:"preset,omitempty"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	Zoom       float64 `json:"zoom,omitempty"`
}

type screenshotToolInput struct {
	TabID      string `json:"tabId,omitempty"`
	SavePath   string `json:"savePath,omitempty"`
	AgentID    string `json:"agentId,omitempty"`
	AgentLabel string `json:"agentLabel,omitempty"`
}

type browserTabsTool struct{ tk *Toolkit }

var _ agent.InputAwareReadOnlyTool = (*browserTabsTool)(nil)

func (t *browserTabsTool) ReadOnly() bool { return false }

func (t *browserTabsTool) ReadOnlyForInput(input json.RawMessage) bool {
	var in tabsToolInput
	return json.Unmarshal(input, &in) == nil && strings.EqualFold(strings.TrimSpace(in.Action), "list")
}

func (t *browserTabsTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolBrowserTabs, Kind: prompt.ToolKindList, Plugin: webpage.BrowserPluginID, Builtin: true}
}

func (t *browserTabsTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolBrowserTabs,
		Description: "List, switch (Agent target only, without stealing user focus), close built-in browser tabs, or adjust tab viewport in the current session.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":     map[string]any{"type": "string", "enum": []string{"list", "switch", "close", "viewport"}},
				"tabId":      map[string]any{"type": "string"},
				"agentId":    map[string]any{"type": "string"},
				"agentLabel": map[string]any{"type": "string"},
				"preset":     map[string]any{"type": "string", "enum": []string{"responsive", "desktop", "tablet", "mobile", "custom"}},
				"width":      map[string]any{"type": "integer"},
				"height":     map[string]any{"type": "integer"},
				"zoom":       map[string]any{"type": "number"},
			},
			"required": []string{"action"},
		},
	}
}

func (t *browserTabsTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !t.tk.BrowserEnabled() {
		return agent.ToolOutput{Content: "built-in browser module is disabled", IsError: true}
	}
	svc := t.tk.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return agent.ToolOutput{Content: "browser service unavailable", IsError: true}
	}
	var in tabsToolInput
	if err := json.Unmarshal(input, &in); err != nil {
		return agent.ToolOutput{Content: "invalid browser_tabs input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	mgr := svc.BrowserManager()
	sid := t.tk.resolveSessionID(ctx, tc)
	poolSID, actor := t.tk.resolveActor(sid, in.AgentID, in.AgentLabel)
	action := strings.ToLower(strings.TrimSpace(in.Action))

	switch action {
	case "list":
		tabs := mgr.ListTabs(poolSID)
		raw, _ := json.Marshal(map[string]any{
			"tabs":      tabs,
			"count":     len(tabs),
			"maxTabs":   deskweb.MaxTabsPerSession,
			"agentLock": mgr.AgentLock(poolSID),
		})
		return agent.ToolOutput{Content: string(raw), Details: raw, Summary: fmt.Sprintf("%d browser tab(s)", len(tabs))}

	case "switch", "close":
		if tc != nil && tc.EffectiveReadOnly {
			return agent.ToolOutput{Content: "browser_tabs " + action + " is disabled in read-only plan mode", IsError: true, Status: "denied"}
		}
		if reason, tripped := t.tk.checkShortCircuit(poolSID); tripped {
			return shortCircuitOutput(ToolBrowserTabs+":"+action, reason)
		}
		tabID := strings.TrimSpace(in.TabID)
		if tabID == "" {
			return agent.ToolOutput{Content: "browser_tabs " + action + " requires tabId", IsError: true, SkipRepetition: true}
		}
		if action == "switch" {
			if _, err := mgr.SwitchTabForActor(poolSID, actor, tabID, true); err != nil {
				t.tk.recordShortCircuit(poolSID, err.Error())
				return agent.ToolOutput{Content: err.Error(), IsError: true}
			}
		} else {
			if err := mgr.CloseTab(poolSID, tabID); err != nil {
				t.tk.recordShortCircuit(poolSID, err.Error())
				return agent.ToolOutput{Content: err.Error(), IsError: true}
			}
			if t.tk.opts.OnStopInspectForAgent != nil {
				t.tk.opts.OnStopInspectForAgent(poolSID)
			}
		}
		if t.tk.opts.OnBrowserMutated != nil {
			t.tk.opts.OnBrowserMutated(poolSID, tabID)
		}
		tabs := mgr.ListTabs(poolSID)
		raw, _ := json.Marshal(map[string]any{"tabs": tabs, "maxTabs": deskweb.MaxTabsPerSession, "tabId": tabID})
		return agent.ToolOutput{Content: string(raw), Details: raw, Summary: fmt.Sprintf("browser_tabs %s %s", action, tabID)}

	case "viewport":
		return t.tk.executeViewport(ctx, tc, viewportToolInput{
			TabID: in.TabID, AgentID: in.AgentID, AgentLabel: in.AgentLabel,
			Preset: in.Preset, Width: in.Width, Height: in.Height, Zoom: in.Zoom,
		})

	default:
		return agent.ToolOutput{Content: fmt.Sprintf("unknown browser_tabs action: %q", in.Action), IsError: true, SkipRepetition: true}
	}
}

type browserViewportTool struct{ tk *Toolkit }

func (t *browserViewportTool) ReadOnly() bool { return false }

func (t *browserViewportTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolBrowserViewport, Kind: prompt.ToolKindModify, Plugin: webpage.BrowserPluginID, Builtin: true}
}

func (t *browserViewportTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolBrowserViewport,
		Description: "Set browser tab zoom factor (0.25..3.0) and viewport preset (responsive, desktop, tablet, mobile) or custom width/height.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":      map[string]any{"type": "string"},
				"agentId":    map[string]any{"type": "string"},
				"agentLabel": map[string]any{"type": "string"},
				"preset":     map[string]any{"type": "string", "enum": []string{"responsive", "desktop", "tablet", "mobile", "custom"}},
				"width":      map[string]any{"type": "integer"},
				"height":     map[string]any{"type": "integer"},
				"zoom":       map[string]any{"type": "number"},
			},
		},
	}
}

func (t *browserViewportTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !t.tk.BrowserEnabled() {
		return agent.ToolOutput{Content: "built-in browser module is disabled", IsError: true}
	}
	var in viewportToolInput
	if err := json.Unmarshal(input, &in); err != nil {
		return agent.ToolOutput{Content: "invalid browser_viewport input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	return t.tk.executeViewport(ctx, tc, in)
}

func (t *Toolkit) executeViewport(ctx context.Context, tc *agent.ToolContext, in viewportToolInput) agent.ToolOutput {
	svc := t.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return agent.ToolOutput{Content: "browser service unavailable", IsError: true}
	}
	mgr := svc.BrowserManager()
	sid := mgr.ResolveSessionForTab(t.resolveSessionID(ctx, tc), in.TabID)
	poolSID, actor := t.resolveActor(sid, in.AgentID, in.AgentLabel)
	if tc != nil && tc.EffectiveReadOnly {
		return agent.ToolOutput{Content: "browser_viewport is disabled in read-only plan mode", IsError: true, Status: "denied"}
	}
	if reason, tripped := t.checkShortCircuit(poolSID); tripped {
		return shortCircuitOutput(ToolBrowserViewport, reason)
	}
	targetID := strings.TrimSpace(in.TabID)
	if targetInfo, ok := mgr.ResolveTargetTabForActor(poolSID, actor, targetID, true); ok {
		targetID = targetInfo.ID
		if _, approved, deniedOut := t.ensureTabPageApproved(ctx, tc, poolSID, targetInfo.URL, targetInfo.LocalPath, true); !approved {
			return deniedOut
		}
	}
	lease := t.browserLease()
	svc.RegisterLease(lease)
	if err := mgr.BindDormantTabLease(poolSID, targetID, lease, t.resolveSurfaceID(poolSID)); err != nil {
		t.recordShortCircuit(poolSID, err.Error())
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	vp := normalizeViewportInput(in.Preset, in.Width, in.Height, in.Zoom)
	info, err := mgr.UpdateViewportForActor(ctx, poolSID, actor, targetID, vp, true)
	if err != nil {
		t.recordShortCircuit(poolSID, err.Error())
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	if t.opts.OnBrowserMutated != nil {
		t.opts.OnBrowserMutated(poolSID, info.ID)
	}
	raw, _ := json.Marshal(map[string]any{"tabId": info.ID, "viewport": info.Viewport})
	return agent.ToolOutput{
		Content: string(raw), Details: raw,
		Summary: fmt.Sprintf("viewport %s %.0f%%", cmp.Or(string(info.Viewport.Preset), "responsive"), info.Viewport.Zoom*100),
	}
}

type browserScreenshotTool struct{ tk *Toolkit }

var _ agent.InputAwareReadOnlyTool = (*browserScreenshotTool)(nil)

func (t *browserScreenshotTool) ReadOnly() bool { return true }

// ReadOnlyForInput 在不写本地磁盘时为只读，指定 savePath 写入工作区文件时视为写操作。
func (t *browserScreenshotTool) ReadOnlyForInput(input json.RawMessage) bool {
	if len(bytes.TrimSpace(input)) == 0 {
		return true
	}
	var in screenshotToolInput
	if json.Unmarshal(input, &in) != nil {
		return true
	}
	return strings.TrimSpace(in.SavePath) == ""
}

func (t *browserScreenshotTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolBrowserScreenshot, Kind: prompt.ToolKindView, Plugin: webpage.BrowserPluginID, Builtin: true}
}

func (t *browserScreenshotTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolBrowserScreenshot,
		Description: "Capture a PNG screenshot of the active or specified built-in browser tab. Optionally pass savePath to save the PNG inside the workspace.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":      map[string]any{"type": "string"},
				"savePath":   map[string]any{"type": "string", "description": "Optional workspace path (within CWD) to save the PNG (e.g. 'output/page.png')."},
				"agentId":    map[string]any{"type": "string"},
				"agentLabel": map[string]any{"type": "string"},
			},
		},
	}
}

func (t *browserScreenshotTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !t.tk.BrowserEnabled() {
		return agent.ToolOutput{Content: "built-in browser module is disabled", IsError: true}
	}
	svc := t.tk.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return agent.ToolOutput{Content: "browser service unavailable", IsError: true}
	}
	var in screenshotToolInput
	if len(bytes.TrimSpace(input)) > 0 {
		if err := json.Unmarshal(input, &in); err != nil {
			return agent.ToolOutput{Content: "invalid browser_screenshot input: " + err.Error(), IsError: true, SkipRepetition: true}
		}
	}
	savePath := strings.TrimSpace(in.SavePath)
	if savePath != "" && tc != nil && tc.EffectiveReadOnly {
		return agent.ToolOutput{
			Content: "saving browser screenshots to local files is disabled in read-only plan mode",
			IsError: true, Status: "denied",
		}
	}
	poolSID, actor, info, handle, errOut := t.resolveApprovedScreenshotTab(ctx, tc, svc, in)
	if errOut != nil {
		return *errOut
	}
	return t.captureAndFormatScreenshot(ctx, tc, svc.BrowserManager(), poolSID, actor, info, handle, savePath)
}

func (t *browserScreenshotTool) resolveApprovedScreenshotTab(
	ctx context.Context,
	tc *agent.ToolContext,
	svc *deskweb.Service,
	in screenshotToolInput,
) (string, deskweb.AgentActor, deskweb.TabInfo, deskweb.BrowserPageHandle, *agent.ToolOutput) {
	mgr := svc.BrowserManager()
	sid := mgr.ResolveSessionForTab(t.tk.resolveSessionID(ctx, tc), in.TabID)
	poolSID, actor := t.tk.resolveActor(sid, in.AgentID, in.AgentLabel)
	targetInfo, ok := mgr.ResolveTargetTabForActor(poolSID, actor, in.TabID, true)
	if !ok {
		out := agent.ToolOutput{Content: deskweb.ErrTabNotFound.Error(), IsError: true}
		return "", deskweb.AgentActor{}, deskweb.TabInfo{}, nil, &out
	}
	// 休眠标签唤醒与截图前先核对页面审批与云元数据拦截，避免未获批页面提前发起网络请求。
	if _, approved, deniedOut := t.tk.ensureTabPageApproved(ctx, tc, poolSID, targetInfo.URL, targetInfo.LocalPath, false); !approved {
		return "", deskweb.AgentActor{}, deskweb.TabInfo{}, nil, &deniedOut
	}
	lease := t.tk.browserLease()
	svc.RegisterLease(lease)
	if err := mgr.BindDormantTabLease(poolSID, targetInfo.ID, lease, t.tk.resolveSurfaceID(poolSID)); err != nil {
		out := agent.ToolOutput{Content: err.Error(), IsError: true}
		return "", deskweb.AgentActor{}, deskweb.TabInfo{}, nil, &out
	}
	info, handle, err := mgr.ResolveHandleForActor(ctx, poolSID, actor, targetInfo.ID, false)
	if err != nil {
		out := agent.ToolOutput{Content: err.Error(), IsError: true}
		return "", deskweb.AgentActor{}, deskweb.TabInfo{}, nil, &out
	}
	liveURL := cmp.Or(strings.TrimSpace(handle.URL()), info.URL)
	if liveURL != targetInfo.URL {
		if _, approved, deniedOut := t.tk.ensureTabPageApproved(ctx, tc, poolSID, liveURL, info.LocalPath, false); !approved {
			return "", deskweb.AgentActor{}, deskweb.TabInfo{}, nil, &deniedOut
		}
	}
	return poolSID, actor, info, handle, nil
}

func (t *browserScreenshotTool) captureAndFormatScreenshot(
	ctx context.Context,
	tc *agent.ToolContext,
	mgr *deskweb.BrowserManager,
	poolSID string,
	actor deskweb.AgentActor,
	info deskweb.TabInfo,
	handle deskweb.BrowserPageHandle,
	savePath string,
) agent.ToolOutput {
	releaseGate, err := mgr.AcquireTabOp(ctx, poolSID, info.ID, actor, "screenshot", 1, 1, false)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	defer releaseGate()

	shot, err := handle.Screenshot(ctx)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	w, h := resolvePNGDimensions(shot.Width, shot.Height, shot.PNG)

	var savedPath string
	if savePath != "" {
		var extraRoots []string
		if tc != nil {
			extraRoots = tc.Scope.ExtraRoots
		}
		savedPath, err = SaveBrowserScreenshotToFile(
			t.tk.resolveCWD(tc, poolSID),
			t.tk.opts.HomeDir,
			t.tk.resolveDataDir(tc),
			savePath,
			shot.PNG,
			extraRoots...,
		)
		if err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true}
		}
	}

	imgBlock, mediaPath := t.tk.buildImageContent(tc, cmp.Or(shot.Title, info.Title, "browser-screenshot"), shot.PNG)
	payload := map[string]any{
		"tabId":  info.ID,
		"url":    cmp.Or(shot.URL, info.URL),
		"title":  cmp.Or(shot.Title, info.Title),
		"mime":   "image/png",
		"width":  w,
		"height": h,
		"bytes":  len(shot.PNG),
	}
	if mediaPath != "" {
		payload["mediaPath"] = mediaPath
	}
	if savedPath != "" {
		payload["savedPath"] = savedPath
	}
	raw, _ := json.Marshal(payload)
	var images []llm.Content
	if len(shot.PNG) > 0 {
		images = []llm.Content{imgBlock}
	}
	return agent.ToolOutput{
		Content: string(raw),
		Details: raw,
		Images:  images,
		Summary: fmt.Sprintf("screenshot %dx%d", w, h),
	}
}

func resolvePNGDimensions(w, h int, data []byte) (int, int) {
	if (w == 0 || h == 0) && len(data) > 0 {
		if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err == nil {
			return cfg.Width, cfg.Height
		}
	}
	return w, h
}
