// tools.go 实现内置浏览器全部 5 个原生工具（browser_open/act/tabs/viewport/screenshot）：
// 按站点/文件审批、正文分页与元素上限、点击遮挡检测、登录/验证墙提示以及同回复遇错短路后续非读调用。
package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

// ToolOptions 配置浏览器工具组的外部回调与数据目录。
type ToolOptions struct {
	DataDir      string
	HomeDir      string
	OnPageOpened func(sessionID, tabID string)
}

// NewTools 构建全套 5 个内置浏览器 Agent 工具及配套短路追踪器。
func NewTools(mgr *Manager, opts ToolOptions) ([]agent.Tool, *BatchShortCircuit) {
	sc := NewBatchShortCircuit()
	tools := []agent.Tool{
		&openTool{mgr: mgr, opts: opts, sc: sc},
		&actTool{mgr: mgr, sc: sc},
		&tabsTool{mgr: mgr, sc: sc},
		&viewportTool{mgr: mgr, sc: sc},
		&screenshotTool{mgr: mgr},
	}
	return tools, sc
}

// --- 1. browser_open ---

type openTool struct {
	mgr  *Manager
	opts ToolOptions
	sc   *BatchShortCircuit
}

func (t *openTool) Definition() llm.ToolDefinition { return openToolDef() }
func (t *openTool) ReadOnly() bool                 { return false }
func (t *openTool) Meta() prompt.ToolMeta          { return browserToolMeta(ToolOpen, prompt.ToolKindCommand) }

func (t *openTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if reason, tripped := t.sc.Check(tc); tripped {
		return shortCircuitOutput(ToolOpen, reason)
	}
	var in openInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return agent.ToolOutput{Content: "invalid browser_open input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	polOpts := PolicyOptions{HomeDir: t.opts.HomeDir, DataDir: t.opts.DataDir}
	if tc != nil {
		polOpts.CWD = tc.Scope.CWD
		polOpts.ExtraRoots = tc.Scope.ExtraRoots
	}
	target, err := ResolveTarget(in.URL, polOpts)
	if err != nil {
		t.sc.RecordFailure(tc, err.Error())
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "browser_open: 地址被策略拦截"}
	}
	if tc != nil {
		ok, aErr := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:    ToolOpen,
			Title:       fmt.Sprintf("在内置浏览器中打开 %s", target.DisplayLabel),
			Summary:     target.URL,
			Detail:      target.URL,
			Subject:     target.ApprovalSubject,
			Plugin:      PluginID,
			AllowAlways: true,
		})
		if aErr != nil {
			t.sc.RecordFailure(tc, aErr.Error())
			return agent.ToolOutput{Content: "approval error: " + aErr.Error(), IsError: true, Status: "stopped"}
		}
		if !ok {
			msg := fmt.Sprintf("用户拒绝在内置浏览器中打开 %s", target.DisplayLabel)
			t.sc.RecordFailure(tc, msg)
			return agent.ToolOutput{Content: msg, IsError: true, Status: "denied", Summary: msg}
		}
	}
	sid := sessionIDFromTC(tc)
	if target.Kind == TargetHTTP {
		t.mgr.ApproveOrigin(sid, target.URL)
	} else if target.Kind == TargetLocalHTML && target.LocalPath != "" {
		t.mgr.ApproveFile(sid, target.LocalPath)
	}
	info, handle, err := t.mgr.OpenTab(ctx, sid, target, in.NewTab, true)
	if err != nil {
		t.sc.RecordFailure(tc, err.Error())
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "browser_open 失败"}
	}
	if t.opts.OnPageOpened != nil {
		t.opts.OnPageOpened(sid, info.ID)
	}
	snap, err := t.mgr.WaitStable(ctx, handle, time.Duration(DefaultStableWaitMs)*time.Millisecond)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.sc.RecordFailure(tc, err.Error())
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	return formatPageSnapshotOutput(info, snap, nil, "已打开 "+target.DisplayLabel)
}

// --- 2. browser_act ---

type actTool struct {
	mgr *Manager
	sc  *BatchShortCircuit
}

func (t *actTool) Definition() llm.ToolDefinition { return actToolDef() }
func (t *actTool) ReadOnly() bool                 { return false }
func (t *actTool) Meta() prompt.ToolMeta          { return browserToolMeta(ToolAct, prompt.ToolKindCommand) }

func (t *actTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	var in actInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return agent.ToolOutput{Content: "invalid browser_act input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	isReadOnlyAction := action == "read"
	if !isReadOnlyAction {
		if reason, tripped := t.sc.Check(tc); tripped {
			return shortCircuitOutput(ToolAct+":"+action, reason)
		}
	}

	sid := sessionIDFromTC(tc)
	info, handle, err := t.mgr.ResolveHandle(ctx, sid, in.TabID, true)
	if err != nil {
		if !isReadOnlyAction {
			t.sc.RecordFailure(tc, err.Error())
		}
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}

	curURL := firstNonEmpty(handle.URL(), info.URL)
	siteLabel, approved := t.mgr.checkPageApproved(sid, curURL, info.LocalPath)
	if !approved {
		msg := fmt.Sprintf("当前页面 %s 未获审批，请先通过 browser_open 重新向用户审批后再执行 %s。", firstNonEmpty(siteLabel, curURL), action)
		if !isReadOnlyAction {
			t.sc.RecordFailure(tc, msg)
		}
		return denyUnapprovedPage(info, handle, msg, "未获批页面操作已拦截")
	}

	if isReadOnlyAction {
		offset, maxChars := clampReadParams(in.Offset, in.MaxChars)
		snap, rErr := handle.ReadSnapshot(ctx, PageReadRequest{
			Selector: strings.TrimSpace(in.Selector),
			Offset:   offset,
			MaxChars: maxChars,
		})
		if rErr != nil {
			return agent.ToolOutput{Content: rErr.Error(), IsError: true}
		}
		return formatPageSnapshotOutput(info, snap, nil, "已读取页面内容")
	}

	// eval 属于高危任意脚本执行：强制经 tc.Approve 显式高危确认，禁止 AllowAlways 免批或复用其他站点授权；
	// 审批通过后重读页面地址严格复核 origin/localPath 未漂移，彻底堵死审批等待期 TOCTOU。
	if action == "eval" {
		if tc == nil {
			msg := "browser_act(eval) 需要人工高危审批，当前缺少审批上下文已拒绝执行"
			return agent.ToolOutput{Content: msg, IsError: true, Status: "denied", Summary: msg}
		}
		scriptPreview := strings.TrimSpace(in.Script)
		if len([]rune(scriptPreview)) > 160 {
			scriptPreview = string([]rune(scriptPreview)[:160]) + "…"
		}
		ok, aErr := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:    ToolAct,
			Title:       fmt.Sprintf("在 %s 执行页面脚本 (eval)", siteLabel),
			Summary:     scriptPreview,
			Detail:      fmt.Sprintf("目标页面：%s\n\n脚本内容：\n%s", curURL, in.Script),
			Subject:     "browser:eval:" + siteLabel,
			Plugin:      PluginID,
			AllowAlways: false,
		})
		if aErr != nil {
			t.sc.RecordFailure(tc, aErr.Error())
			return agent.ToolOutput{Content: "approval error: " + aErr.Error(), IsError: true, Status: "stopped"}
		}
		if !ok {
			msg := fmt.Sprintf("用户拒绝在 %s 执行页面脚本 (eval)", siteLabel)
			t.sc.RecordFailure(tc, msg)
			return agent.ToolOutput{Content: msg, IsError: true, Status: "denied", Summary: msg}
		}
		afterURL := firstNonEmpty(handle.URL(), info.URL)
		afterLabel, afterApproved := t.mgr.checkPageApproved(sid, afterURL, info.LocalPath)
		if !afterApproved || afterLabel != siteLabel {
			msg := fmt.Sprintf("browser_act(eval) 已中止：审批等待期间页面从 %s 变更为 %s，请通过 browser_open 重新审批。", siteLabel, firstNonEmpty(afterLabel, afterURL))
			t.sc.RecordFailure(tc, msg)
			return agent.ToolOutput{Content: msg, IsError: true, Status: "denied", Summary: "页面站点变更，已中止 eval"}
		}
	}

	waitMs := in.WaitMs
	if waitMs > DefaultStableWaitMs {
		waitMs = DefaultStableWaitMs
	}
	outcome, aErr := handle.Act(ctx, ActRequest{
		Action:   action,
		Selector: strings.TrimSpace(in.Selector),
		Text:     in.Text,
		X:        in.X,
		Y:        in.Y,
		DX:       in.DX,
		DY:       in.DY,
		Key:      strings.TrimSpace(in.Key),
		Script:   in.Script,
		WaitMs:   waitMs,
	})
	if aErr != nil {
		t.sc.RecordFailure(tc, aErr.Error())
		return agent.ToolOutput{Content: aErr.Error(), IsError: true, Summary: fmt.Sprintf("browser_act(%s) 失败", action)}
	}
	if !outcome.OK {
		msg := outcome.Message
		if outcome.Occluded {
			msg = fmt.Sprintf("click blocked: target element is occluded by %s (%s). Dismiss the covering element or scroll before retrying.", outcome.OccludedBy, outcome.OccludedSelector)
		}
		if msg == "" {
			msg = fmt.Sprintf("browser_act(%s) failed", action)
		}
		t.sc.RecordFailure(tc, msg)
		payloadMap := map[string]any{
			"tabId": info.ID, "action": action, "ok": false,
			"occluded": outcome.Occluded, "occludedBy": outcome.OccludedBy,
			"occludedSelector": outcome.OccludedSelector, "error": msg,
		}
		if len(outcome.Dialogs) > 0 {
			payloadMap["dialogs"] = outcome.Dialogs
		}
		payload, _ := json.Marshal(payloadMap)
		return agent.ToolOutput{Content: string(payload), IsError: true, Summary: msg}
	}
	if in.Read {
		offset, maxChars := clampReadParams(in.Offset, in.MaxChars)
		snap, rErr := handle.ReadSnapshot(ctx, PageReadRequest{Offset: offset, MaxChars: maxChars})
		if rErr != nil {
			return agent.ToolOutput{Content: rErr.Error(), IsError: true}
		}
		return formatPageSnapshotOutput(info, snap, &outcome, fmt.Sprintf("已执行 %s 并读取页面", action))
	}
	res := map[string]any{
		"tabId": info.ID, "url": handle.URL(), "title": handle.Title(),
		"action": action, "ok": true, "message": outcome.Message,
	}
	if outcome.Value != nil {
		res["value"] = outcome.Value
	}
	if len(outcome.Dialogs) > 0 {
		res["dialogs"] = outcome.Dialogs
	}
	rawOut, _ := json.Marshal(res)
	return agent.ToolOutput{Content: string(rawOut), Summary: fmt.Sprintf("browser_act(%s)", action)}
}

// --- 3. browser_tabs ---

type tabsTool struct {
	mgr *Manager
	sc  *BatchShortCircuit
}

func (t *tabsTool) Definition() llm.ToolDefinition { return tabsToolDef() }
func (t *tabsTool) ReadOnly() bool                 { return false }
func (t *tabsTool) Meta() prompt.ToolMeta          { return browserToolMeta(ToolTabs, prompt.ToolKindModify) }

func (t *tabsTool) Execute(_ context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	var in tabsInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return agent.ToolOutput{Content: "invalid browser_tabs input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	sid := sessionIDFromTC(tc)
	switch strings.ToLower(strings.TrimSpace(in.Action)) {
	case "list":
		tabs := t.mgr.ListTabs(sid)
		body, _ := json.Marshal(map[string]any{"tabs": tabs, "count": len(tabs), "maxTabs": MaxTabsPerSession})
		return agent.ToolOutput{Content: string(body), Summary: fmt.Sprintf("共 %d 个标签页", len(tabs))}
	case "switch":
		if reason, tripped := t.sc.Check(tc); tripped {
			return shortCircuitOutput(ToolTabs+":switch", reason)
		}
		info, err := t.mgr.SwitchTab(sid, strings.TrimSpace(in.TabID), true)
		if err != nil {
			t.sc.RecordFailure(tc, err.Error())
			return agent.ToolOutput{Content: err.Error(), IsError: true}
		}
		body, _ := json.Marshal(map[string]any{"tab": info, "stealUserFocus": false})
		return agent.ToolOutput{Content: string(body), Summary: "已切换 Agent 目标页 " + info.ID}
	case "close":
		if reason, tripped := t.sc.Check(tc); tripped {
			return shortCircuitOutput(ToolTabs+":close", reason)
		}
		if err := t.mgr.CloseTab(sid, strings.TrimSpace(in.TabID)); err != nil {
			t.sc.RecordFailure(tc, err.Error())
			return agent.ToolOutput{Content: err.Error(), IsError: true}
		}
		tabs := t.mgr.ListTabs(sid)
		body, _ := json.Marshal(map[string]any{"closed": in.TabID, "remaining": len(tabs)})
		return agent.ToolOutput{Content: string(body), Summary: "已关闭标签页 " + in.TabID}
	default:
		return agent.ToolOutput{Content: fmt.Sprintf("unknown browser_tabs action: %q", in.Action), IsError: true, SkipRepetition: true}
	}
}

// --- 4. browser_viewport ---

type viewportTool struct {
	mgr *Manager
	sc  *BatchShortCircuit
}

func (t *viewportTool) Definition() llm.ToolDefinition { return viewportToolDef() }
func (t *viewportTool) ReadOnly() bool                 { return false }
func (t *viewportTool) Meta() prompt.ToolMeta {
	return browserToolMeta(ToolViewport, prompt.ToolKindModify)
}

func (t *viewportTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if reason, tripped := t.sc.Check(tc); tripped {
		return shortCircuitOutput(ToolViewport, reason)
	}
	var in viewportInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return agent.ToolOutput{Content: "invalid browser_viewport input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	info, err := t.mgr.UpdateViewport(ctx, sessionIDFromTC(tc), in.TabID, ViewportSpec{
		Preset: ViewportPreset(in.Preset),
		Width:  in.Width,
		Height: in.Height,
		Zoom:   in.Zoom,
	}, true)
	if err != nil {
		t.sc.RecordFailure(tc, err.Error())
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	body, _ := json.Marshal(map[string]any{"tabId": info.ID, "viewport": info.Viewport})
	return agent.ToolOutput{Content: string(body), Summary: fmt.Sprintf("视口 %s %.0f%%", info.Viewport.Preset, info.Viewport.Zoom*100)}
}

// --- 5. browser_screenshot（免审批） ---

type screenshotTool struct {
	mgr *Manager
}

func (t *screenshotTool) Definition() llm.ToolDefinition { return screenshotToolDef() }
func (t *screenshotTool) ReadOnly() bool                 { return true }
func (t *screenshotTool) Meta() prompt.ToolMeta {
	return browserToolMeta(ToolScreenshot, prompt.ToolKindView)
}

func (t *screenshotTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	var in screenshotInput
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return agent.ToolOutput{Content: "invalid browser_screenshot input: " + err.Error(), IsError: true, SkipRepetition: true}
		}
	}
	sid := sessionIDFromTC(tc)
	info, handle, err := t.mgr.ResolveHandle(ctx, sid, in.TabID, true)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	curURL := firstNonEmpty(handle.URL(), info.URL)
	if siteLabel, approved := t.mgr.checkPageApproved(sid, curURL, info.LocalPath); !approved {
		msg := fmt.Sprintf("当前页面 %s 未获审批，禁止截图，请先通过 browser_open 向用户审批。", firstNonEmpty(siteLabel, curURL))
		return denyUnapprovedPage(info, handle, msg, "未获批页面截图已拦截")
	}
	shot, err := handle.Screenshot(ctx)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	body, _ := json.Marshal(map[string]any{
		"tabId": info.ID, "url": shot.URL, "title": shot.Title,
		"width": shot.Width, "height": shot.Height, "bytes": len(shot.PNG),
	})
	var imgs []llm.Content
	if len(shot.PNG) > 0 {
		imgs = []llm.Content{{Type: "image", MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(shot.PNG)}}
	}
	return agent.ToolOutput{Content: string(body), Images: imgs, Summary: fmt.Sprintf("页面截图 %dx%d", shot.Width, shot.Height)}
}

func denyUnapprovedPage(info TabInfo, handle PageHandle, msg, summary string) agent.ToolOutput {
	if !info.ActiveForBot && handle != nil {
		handle.SetAgentMode(false)
	}
	return agent.ToolOutput{Content: msg, IsError: true, Status: "denied", Summary: summary}
}
