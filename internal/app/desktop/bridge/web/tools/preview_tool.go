// preview_tool.go 实现原生交互网页预览工具 preview（创建/更新、check=true 离屏预检与截图回传、
// 零错误凭 ID 发布门禁以及面板移入/截图辅助方法），直连 *deskweb.PreviewHost，零插件 RPC。
package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

const defaultPreviewHeight = 320

// CardDetails 描述写入 ToolOutput.Details 的交互网页预览结构化元数据，供对话卡片渲染直接消费。
type CardDetails struct {
	SnapshotID    string   `json:"snapshotId"`
	Title         string   `json:"title"`
	SourceKind    string   `json:"sourceKind,omitempty"`
	Height        int      `json:"height"`
	Check         bool     `json:"check,omitempty"`
	CheckedOK     bool     `json:"checkedOk"`
	Published     bool     `json:"published"`
	Exceptions    []string `json:"exceptions,omitempty"`
	ConsoleErrors []string `json:"consoleErrors,omitempty"`
	ScreenshotRef string   `json:"screenshotRef,omitempty"`
}

type previewToolInput struct {
	ID     string            `json:"id,omitempty"`
	Title  string            `json:"title,omitempty"`
	HTML   string            `json:"html,omitempty"`
	Files  map[string]string `json:"files,omitempty"`
	Path   string            `json:"path,omitempty"`
	Height int               `json:"height,omitempty"`
	Check  bool              `json:"check,omitempty"`
	State  json.RawMessage   `json:"state,omitempty"`
}

type previewTool struct{ tk *Toolkit }

func (t *previewTool) ReadOnly() bool { return false }

func (t *previewTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolPreview, Kind: prompt.ToolKindCreate, Plugin: deskweb.PreviewPluginID, Builtin: true}
}

func (t *previewTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolPreview,
		Description: "Render an interactive HTML/JS/CSS preview card inside the reply. Call with check=true first to run an offscreen check (returns screenshot, runtime exceptions, console errors, and height). Once check=true passes with zero errors, call again with only id to publish.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":     map[string]any{"type": "string", "description": "Existing snapshot ID (to update, re-check, or publish after a clean check)."},
				"title":  map[string]any{"type": "string", "description": "Display title of the interactive card."},
				"html":   map[string]any{"type": "string", "description": "Self-contained HTML source."},
				"files":  map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Virtual file map (e.g. index.html, app.js, style.css)."},
				"path":   map[string]any{"type": "string", "description": "Validated path to a single local .html/.htm file."},
				"height": map[string]any{"type": "integer", "minimum": 0, "description": "Preferred card height in pixels (clamped to 120..2400)."},
				"check":  map[string]any{"type": "boolean", "description": "Run offscreen pre-check without publishing."},
				"state":  map[string]any{"type": "object", "description": "Optional initial plume.state JSON (<= 16 KB)."},
			},
		},
	}
}

func (t *previewTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if !t.tk.PreviewEnabled() {
		return agent.ToolOutput{Content: "interactive preview module is disabled", IsError: true}
	}
	svc := t.tk.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return agent.ToolOutput{Content: "preview service unavailable", IsError: true}
	}
	var in previewToolInput
	if len(bytes.TrimSpace(input)) > 0 {
		if err := json.Unmarshal(input, &in); err != nil {
			return agent.ToolOutput{Content: "invalid preview input: " + err.Error(), IsError: true, SkipRepetition: true}
		}
	}
	sid := t.tk.resolveSessionID(ctx, tc)
	req, err := buildPreviewCreateRequest(sid, t.tk.resolveCWD(tc, sid), tc, in)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, SkipRepetition: true}
	}

	lease := t.tk.previewLease()
	svc.RegisterLease(lease)
	snap, checkRes, err := svc.PreviewHost().CreateOrUpdate(ctx, lease, req)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	if t.tk.opts.OnPreviewMutated != nil {
		t.tk.opts.OnPreviewMutated(snap.SessionID, snap.ID)
	}
	if in.Check {
		return t.tk.buildPreviewCheckOutput(tc, snap, checkRes)
	}
	return t.tk.buildPreviewPublishOutput(snap)
}

func buildPreviewCreateRequest(sessionID, cwd string, tc *agent.ToolContext, in previewToolInput) (deskweb.PreviewCreateRequest, error) {
	id := strings.TrimSpace(in.ID)
	if id != "" {
		if err := deskweb.ValidateSnapshotID(id); err != nil {
			return deskweb.PreviewCreateRequest{}, err
		}
	}
	if in.Height < 0 {
		return deskweb.PreviewCreateRequest{}, fmt.Errorf("preview: height must be non-negative")
	}
	var extraRoots []string
	if tc != nil {
		extraRoots = tc.Scope.ExtraRoots
	}
	return deskweb.PreviewCreateRequest{
		ID:         id,
		SessionID:  strings.TrimSpace(sessionID),
		Title:      strings.TrimSpace(in.Title),
		HTML:       in.HTML,
		Files:      in.Files,
		Path:       strings.TrimSpace(in.Path),
		Height:     in.Height,
		Check:      in.Check,
		State:      in.State,
		CWD:        cwd,
		ExtraRoots: extraRoots,
	}, nil
}

func (t *Toolkit) buildPreviewCheckOutput(
	tc *agent.ToolContext,
	snap deskweb.PreviewSnapshot,
	checkRes *deskweb.PreviewCheckResult,
) agent.ToolOutput {
	height := max(snap.Height, defaultPreviewHeight)
	var exceptions, consoleErrs []string
	var width int
	var shotPNG []byte
	passed := true
	if checkRes != nil {
		exceptions = append([]string(nil), checkRes.Exceptions...)
		consoleErrs = append([]string(nil), checkRes.ConsoleErrors...)
		width = checkRes.Width
		shotPNG = checkRes.ScreenshotPNG
		passed = checkRes.OK()
	}
	allErrs := len(exceptions) + len(consoleErrs)
	passed = passed && allErrs == 0

	var images []llm.Content
	var screenshotRef string
	if len(shotPNG) > 0 {
		imgBlock, relPath := t.buildImageContent(tc, cmp.Or(snap.Title, snap.ID), shotPNG)
		images = []llm.Content{imgBlock}
		screenshotRef = relPath
	}

	details := CardDetails{
		SnapshotID:    snap.ID,
		Title:         cmp.Or(strings.TrimSpace(snap.Title), "Interactive Preview"),
		SourceKind:    string(snap.SourceKind),
		Height:        height,
		Check:         true,
		CheckedOK:     passed,
		Published:     false,
		Exceptions:    exceptions,
		ConsoleErrors: consoleErrs,
		ScreenshotRef: screenshotRef,
	}
	rawDetails, _ := json.Marshal(details)

	payload := map[string]any{
		"id":            snap.ID,
		"check":         true,
		"ok":            passed,
		"height":        height,
		"exceptions":    exceptions,
		"consoleErrors": consoleErrs,
	}
	if width > 0 {
		payload["width"] = width
	}
	if screenshotRef != "" {
		payload["screenshotRef"] = screenshotRef
	}
	if passed {
		payload["nextStep"] = `Check passed with zero errors. Call preview with only {"id": "` + snap.ID + `"} to publish.`
	} else {
		payload["nextStep"] = "Fix the reported exceptions/consoleErrors and call preview with check=true again before publishing."
	}
	rawBody, _ := json.Marshal(payload)

	summary := "pre-check passed; ready to publish by id"
	if !passed {
		summary = fmt.Sprintf("pre-check found %d error(s)", max(1, allErrs))
	}
	return agent.ToolOutput{
		Content: string(rawBody),
		Details: rawDetails,
		Images:  images,
		IsError: !passed,
		Summary: summary,
	}
}

func (t *Toolkit) buildPreviewPublishOutput(snap deskweb.PreviewSnapshot) agent.ToolOutput {
	if !snap.Published {
		msg := "preview publish blocked: snapshot has not passed check=true with zero errors"
		return agent.ToolOutput{Content: msg, IsError: true, Summary: msg}
	}
	height := max(snap.Height, defaultPreviewHeight)
	title := cmp.Or(strings.TrimSpace(snap.Title), "Interactive Preview")
	details := CardDetails{
		SnapshotID: snap.ID,
		Title:      title,
		SourceKind: string(snap.SourceKind),
		Height:     height,
		CheckedOK:  snap.CheckedOK,
		Published:  true,
	}
	rawDetails, _ := json.Marshal(details)
	rawBody, _ := json.Marshal(map[string]any{
		"id":         snap.ID,
		"title":      title,
		"sourceKind": string(snap.SourceKind),
		"published":  true,
		"checkedOk":  snap.CheckedOK,
		"height":     height,
	})
	return agent.ToolOutput{
		Content: string(rawBody),
		Details: rawDetails,
		Summary: "published preview: " + title,
	}
}

// MovePreviewToPanel 将指定交互预览快照移入右侧预览面板并触发面板展开回调。
func (t *Toolkit) MovePreviewToPanel(ctx context.Context, sessionID, surfaceID, snapshotID string) error {
	svc := t.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return deskweb.ErrDriverUnavailable
	}
	lease := t.previewLease()
	svc.RegisterLease(lease)
	surf := cmp.Or(strings.TrimSpace(surfaceID), deskweb.PreviewPanelKind)
	if _, err := svc.PreviewHost().MoveToPanel(ctx, lease, strings.TrimSpace(sessionID), surf, strings.TrimSpace(snapshotID)); err != nil {
		return err
	}
	if t.opts.OnOpenPreviewPanel != nil {
		t.opts.OnOpenPreviewPanel(strings.TrimSpace(sessionID), strings.TrimSpace(snapshotID))
	}
	if t.opts.OnPreviewMutated != nil {
		t.opts.OnPreviewMutated(strings.TrimSpace(sessionID), strings.TrimSpace(snapshotID))
	}
	return nil
}

// CapturePreviewPNG 抓取交互网页预览的整页 PNG 字节。
func (t *Toolkit) CapturePreviewPNG(ctx context.Context, snapshotID string) ([]byte, error) {
	svc := t.Service()
	if svc == nil || svc.PreviewHost() == nil {
		return nil, deskweb.ErrDriverUnavailable
	}
	lease := t.previewLease()
	svc.RegisterLease(lease)
	return svc.PreviewHost().CaptureFullPagePNG(ctx, lease, strings.TrimSpace(snapshotID))
}
