// tool.go 实现 preview Agent 工具（展示前检查、不合格时连同截图退回模型、凭 ID 或新源发布、
// StartPaneItem 与活表面实时推送）以及 InterceptModelContext 脏状态变更摘要注入。
package preview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const (
	promptSectionGuideID        = "preview.usage-guide"
	promptSectionStateChangesID = "preview.state-changes"
	previewGuideText            = "Prefer a ```ui block; use the `preview` tool, when it is available, only for content that a ```ui block cannot express or when the user asks for HTML. " +
		"The page is part of the reply, not a website: no page title, no outer card or border, no body background, margin or fixed height. " +
		"Width is the text column (about 760px, sometimes narrower) and height follows the content, so do not size anything by viewport height. " +
		"Colors come from CSS variables that follow the app theme: --plume-page, --plume-text, --plume-muted, --plume-line, --plume-surface, --plume-accent, --plume-on-fill, --plume-good, --plume-bad, " +
		"and --plume-a, --plume-b, --plume-c, --plume-d for the objects being compared (one object keeps one color everywhere). Hard-code colors only when the design itself is what you are showing. " +
		"Headings, buttons, inputs, tables and code already look right, so do not restyle them: mark the chosen button with aria-pressed=\"true\", the main one with class=\"primary\". " +
		"Put a control under its label with <div class=\"field\"><label>…</label>…</div>, a set of buttons in <div class=\"options\">, and side-by-side groups in <div class=\"cols\">. The side panel is about 340px wide, so everything must also fit there. " +
		"The first screen is complete and at rest; motion starts when the user clicks and stays inside the page. At most one primary button. " +
		"When the user wants a page, screen or component designed, or versions to compare, pass `designs` instead of `html`: each one is a complete standalone document with its own colors, fonts and spacing, and the app adds the switcher and the computer/phone toggle around them. " +
		"Give 2-4 clearly different directions unless the user asked for one, fill them with realistic content, make the main controls work, and make each fit both 1280px and 390px. The page rules above (theme colors, no title, no background) do not apply inside a design. " +
		"`window.plume.state` holds JSON (<=16KB, kept, and sent to you with the user's next message); `window.plume.send(text)` posts a message (<=2000 chars, only from a real click)."
)

// CardDetails 描述写入 ToolResult.Details 的交互预览结构化元数据，供宿主原生卡片渲染消费。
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
	ID      string            `json:"id,omitempty"`
	Title   string            `json:"title,omitempty"`
	HTML    string            `json:"html,omitempty"`
	Designs []designInput     `json:"designs,omitempty"`
	Device  string            `json:"device,omitempty"`
	Files   map[string]string `json:"files,omitempty"`
	Path    string            `json:"path,omitempty"`
	Height  int               `json:"height,omitempty"`
	Check   bool              `json:"check,omitempty"`
	State   json.RawMessage   `json:"state,omitempty"`
}

func (p *previewPlugin) handlePreviewTool(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
	if err := p.waitReady(ctx); err != nil {
		return pluginapi.ToolResult{}, err
	}
	targetHost := p.resolveHost(run.Host)
	txt := textsForLocale(p.currentLocale(targetHost))

	var in previewToolInput
	if len(bytes.TrimSpace(run.Call.Input)) > 0 {
		if err := json.Unmarshal(run.Call.Input, &in); err != nil {
			return invalidToolInput("invalid preview input: " + err.Error()), nil
		}
	}

	if len(in.Designs) > 0 {
		if strings.TrimSpace(in.HTML) != "" {
			return invalidToolInput("preview: specify designs or html, not both"), nil
		}
		composed, err := composeDesigns(in.Designs, in.Device, txt)
		if err != nil {
			return invalidToolInput(err.Error()), nil
		}
		in.HTML = composed
	}
	req, err := buildCreateRequest(run.Call.SessionID, in)
	if err != nil {
		return invalidToolInput(err.Error()), nil
	}

	resp, err := run.WebPreview().Create(ctx, req)
	if err != nil {
		return pluginapi.ToolResult{
			Content: err.Error(),
			IsError: true,
			Summary: toolErrorSummary(txt, in.Check, err),
		}, nil
	}

	sid := firstNonEmpty(resp.Artifact.SessionID, run.Call.SessionID)
	p.rememberArtifact(sid, resp.Artifact)

	if in.Check {
		return p.buildCheckToolResult(ctx, targetHost, txt, sid, resp), nil
	}
	return p.buildPublishToolResult(ctx, targetHost, txt, sid, resp), nil
}

// 只有注释或一句话的 html 不是网页，发布出来只会在正文里留下一块空白。
var (
	htmlComment = regexp.MustCompile(`(?s)<!--.*?(-->|$)`)
	htmlTag     = regexp.MustCompile(`<[a-zA-Z]`)
)

func buildCreateRequest(sessionID string, in previewToolInput) (pluginapi.WebPreviewCreateRequest, error) {
	id := strings.TrimSpace(in.ID)
	if id != "" && !pluginapi.IsValidWebPreviewSnapshotID(id) {
		return pluginapi.WebPreviewCreateRequest{}, fmt.Errorf("preview: snapshot id must match ^[a-z0-9-]+$ (max %d chars)", pluginapi.MaxWebPreviewSnapshotIDLen)
	}

	hasHTML := strings.TrimSpace(in.HTML) != ""
	hasFiles := len(in.Files) > 0
	hasPath := strings.TrimSpace(in.Path) != ""
	srcCount := 0
	if hasHTML {
		srcCount++
	}
	if hasFiles {
		srcCount++
	}
	if hasPath {
		srcCount++
	}
	if srcCount > 1 {
		return pluginapi.WebPreviewCreateRequest{}, fmt.Errorf("preview: specify only one of html, files, or path")
	}
	if srcCount == 0 && id == "" {
		return pluginapi.WebPreviewCreateRequest{}, fmt.Errorf("preview: specify html, files, path, or a checked id")
	}

	if hasHTML && len(in.HTML) > pluginapi.MaxWebPreviewHTMLBytes {
		return pluginapi.WebPreviewCreateRequest{}, fmt.Errorf("preview: html exceeds %d byte limit", pluginapi.MaxWebPreviewHTMLBytes)
	}

	if hasHTML && !htmlTag.MatchString(htmlComment.ReplaceAllString(in.HTML, "")) {
		return pluginapi.WebPreviewCreateRequest{}, fmt.Errorf("preview: html must be the whole page. A ```ui block needs no tool call; write it directly in the reply")
	}

	var cleanFiles map[string]string
	if hasFiles {
		var err error
		cleanFiles, err = sanitizeVirtualFiles(in.Files)
		if err != nil {
			return pluginapi.WebPreviewCreateRequest{}, err
		}
	}

	cleanPath := strings.TrimSpace(in.Path)
	if hasPath {
		low := strings.ToLower(cleanPath)
		if !strings.HasSuffix(low, ".html") && !strings.HasSuffix(low, ".htm") {
			return pluginapi.WebPreviewCreateRequest{}, fmt.Errorf("preview: only single local .html/.htm files are allowed")
		}
	}

	if in.Height < 0 {
		return pluginapi.WebPreviewCreateRequest{}, fmt.Errorf("preview: height must be non-negative")
	}
	height := 0
	if in.Height > 0 {
		height = clampPreviewHeight(in.Height)
	}

	var normState json.RawMessage
	if trimmed := bytes.TrimSpace(in.State); len(trimmed) > 0 {
		var compact bytes.Buffer
		if !json.Valid(trimmed) || json.Compact(&compact, trimmed) != nil {
			return pluginapi.WebPreviewCreateRequest{}, fmt.Errorf("preview: plume.state must be valid JSON")
		}
		if compact.Len() > pluginapi.MaxWebPreviewStateBytes {
			return pluginapi.WebPreviewCreateRequest{}, fmt.Errorf("preview: plume.state exceeds %d byte limit", pluginapi.MaxWebPreviewStateBytes)
		}
		normState = json.RawMessage(compact.Bytes())
	}

	req := pluginapi.WebPreviewCreateRequest{
		SnapshotID: id,
		SessionID:  strings.TrimSpace(sessionID),
		Title:      strings.TrimSpace(in.Title),
		HTML:       in.HTML,
		Files:      cleanFiles,
		Path:       cleanPath,
		Height:     height,
		Check:      in.Check,
		State:      normState,
	}
	if err := req.Validate(); err != nil {
		return pluginapi.WebPreviewCreateRequest{}, err
	}
	return req, nil
}

func (p *previewPlugin) buildCheckToolResult(
	ctx context.Context,
	host *pluginsdk.Host,
	txt previewTexts,
	sid string,
	resp pluginapi.WebPreviewCreateResponse,
) pluginapi.ToolResult {
	art := resp.Artifact
	height := art.Height
	if height <= 0 {
		height = defaultPreviewHeight
	}
	passed := resp.OK && len(resp.Exceptions)+len(resp.ConsoleErrors) == 0
	result := checkToolResult(txt, resp, height, passed, true)

	// 尽力通知已挂载视图同步最新预检快照；仅发增量字段，严禁附带 mode 以免客户端误作整包状态覆盖。
	_ = p.broadcastSurfaceEvent(ctx, host, sid, eventSurfaceUpdated, map[string]any{
		"reason":     "checked",
		"sessionId":  sid,
		"snapshotId": art.SnapshotID,
		"artifact":   art,
		"ok":         passed,
		"refresh":    true,
	})

	return result
}

// checkToolResult 把检查结果连同截图交给模型；这些内容只给模型看，对话里不展示。
func checkToolResult(txt previewTexts, resp pluginapi.WebPreviewCreateResponse, height int, passed, checkOnly bool) pluginapi.ToolResult {
	art := resp.Artifact
	title := firstNonEmpty(art.Title, txt.defaultTitle)
	rawDetails, _ := json.Marshal(CardDetails{
		SnapshotID: art.SnapshotID, Title: title, SourceKind: art.SourceKind, Height: height, Check: true, CheckedOK: passed,
		Exceptions: resp.Exceptions, ConsoleErrors: resp.ConsoleErrors, ScreenshotRef: resp.ScreenshotRef,
	})
	payload := map[string]any{
		"id": art.SnapshotID, "check": checkOnly, "ok": passed, "height": height,
		"problems": resp.Exceptions, "consoleErrors": resp.ConsoleErrors,
	}
	if resp.Width > 0 {
		payload["width"] = resp.Width
	}
	if resp.ScreenshotRef != "" {
		payload["screenshotRef"] = resp.ScreenshotRef
	}
	if passed {
		payload["nextStep"] = "No problems found. Look at the screenshot; if it reads well, call preview with only {\"id\": \"" + art.SnapshotID + "\"} to show it."
	} else {
		payload["nextStep"] = "The user has not seen this page. Fix the problems and call preview again with the full corrected source."
	}
	body, _ := json.Marshal(payload)

	var images []pluginapi.MediaRef
	if ref := strings.TrimSpace(resp.ScreenshotRef); ref != "" && pluginapi.IsSafeMediaRef(ref) {
		images = []pluginapi.MediaRef{{URI: ref, MediaURI: ref, MimeType: "image/png", Alt: title}}
	}
	summary := txt.checkPassedSummary
	if !passed {
		summary = fmt.Sprintf(txt.checkFailedFmt, max(1, len(resp.Exceptions)+len(resp.ConsoleErrors)))
	}
	return pluginapi.ToolResult{Content: string(body), Images: images, IsError: !passed, Details: rawDetails, Summary: summary}
}

func (p *previewPlugin) buildPublishToolResult(
	ctx context.Context,
	host *pluginsdk.Host,
	txt previewTexts,
	sid string,
	resp pluginapi.WebPreviewCreateResponse,
) pluginapi.ToolResult {
	art := resp.Artifact
	if !resp.OK || !art.Published {
		return checkToolResult(txt, resp, max(art.Height, minPreviewHeight), false, false)
	}

	height := art.Height
	if height <= 0 {
		height = defaultPreviewHeight
	}
	title := firstNonEmpty(art.Title, txt.defaultTitle)
	screenshotRef := firstNonEmpty(resp.ScreenshotRef, art.PosterMediaRef)

	details := CardDetails{
		SnapshotID:    art.SnapshotID,
		Title:         title,
		SourceKind:    art.SourceKind,
		Height:        height,
		CheckedOK:     art.CheckedOK,
		Published:     true,
		ScreenshotRef: screenshotRef,
	}
	rawDetails, _ := json.Marshal(details)

	body, _ := json.Marshal(map[string]any{
		"id":         art.SnapshotID,
		"title":      title,
		"sourceKind": art.SourceKind,
		"published":  true,
		"checkedOk":  art.CheckedOK,
		"height":     height,
	})

	// 发布成功后同步刷新当前会话 StartPaneItem 与全部已挂载 web_surface 视图（仅发增量通知字段）。
	_ = p.publishStartPaneArtifact(ctx, host, sid, art)
	_ = p.broadcastSurfaceEvent(ctx, host, sid, eventSurfaceUpdated, map[string]any{
		"reason":     "published",
		"sessionId":  sid,
		"snapshotId": art.SnapshotID,
		"artifact":   art,
		"refresh":    true,
	})

	return pluginapi.ToolResult{
		Content: string(body),
		Details: rawDetails,
		Summary: txt.publishedPrefix + title,
	}
}

func (p *previewPlugin) handleModelContextIntercept(
	ctx context.Context,
	req pluginapi.HookInterceptRequest,
	host *pluginsdk.Host,
) (pluginapi.HookInterceptResponse, error) {
	if err := p.waitReady(ctx); err != nil {
		return pluginapi.HookInterceptResponse{}, err
	}
	targetHost := p.resolveHost(host)

	var view pluginapi.ModelContextView
	if raw := bytes.TrimSpace(req.Payload); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if decoded, err := pluginapi.DecodeModelContextView(raw); err == nil {
			view = decoded
		}
	}

	upsert := []pluginapi.ContextContribution{{
		Key:      promptSectionGuideID,
		Lifetime: pluginapi.ContextLifetimeEpoch,
		Text:     previewGuideText,
	}}
	var remove []string

	sid := firstNonEmpty(req.SessionID, view.SessionID)
	if sid != "" && targetHost != nil && p.shouldDrainDirtyForTurn(sid, view.TurnID) {
		if resp, err := targetHost.WebPreview().WithSession(sid).DrainDirty(ctx, pluginapi.WebPreviewDrainDirtyRequest{
			SessionID: sid,
		}); err == nil && len(resp.Changes) > 0 {
			upsert = append(upsert, pluginapi.ContextContribution{
				Key:      promptSectionStateChangesID,
				Lifetime: pluginapi.ContextLifetimeTurn,
				Text:     formatStateChangesBlock(resp.Changes),
			})
		} else {
			remove = append(remove, promptSectionStateChangesID)
		}
	} else {
		remove = append(remove, promptSectionStateChangesID)
	}

	patch := pluginapi.ModelContextPatch{
		Upsert: upsert,
		Remove: remove,
	}
	rawPatch, err := json.Marshal(patch)
	if err != nil {
		return pluginapi.HookInterceptResponse{}, pluginapi.NewError(pluginapi.CodeHandlerError, "marshal model.context patch failed")
	}
	return pluginapi.HookInterceptResponse{Patch: rawPatch}, nil
}

// shouldDrainDirtyForTurn 仅在进入新回合（TurnID 变更或单测未指定 TurnID）时消费脏状态，
// 避免同回合后续工具步重复拉取并保障前缀缓存稳定。
func (p *previewPlugin) shouldDrainDirtyForTurn(sessionID, turnID string) bool {
	tid := strings.TrimSpace(turnID)
	if tid == "" {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.drainedTurnByS[sessionID] == tid {
		return false
	}
	p.drainedTurnByS[sessionID] = tid
	return true
}

func formatStateChangesBlock(changes []pluginapi.PreviewStateChangeView) string {
	const (
		header = "<preview-state-changes>\n"
		footer = "</preview-state-changes>"
		suffix = "...[truncated]\n"
	)
	bodyLimit := pluginapi.MaxContextContributionBytes - len(header) - len(footer)
	var body strings.Builder
	for _, ch := range changes {
		rawState := strings.TrimSpace(string(ch.State))
		if rawState == "" || !json.Valid([]byte(rawState)) {
			rawState = "{}"
		}
		title := firstNonEmpty(ch.Title, ch.SnapshotID)
		line := fmt.Sprintf("- preview %s (%s) v%d state: %s\n", ch.SnapshotID, title, ch.Version, rawState)
		if body.Len()+len(line) <= bodyLimit {
			body.WriteString(line)
			continue
		}
		remain := bodyLimit - body.Len() - len(suffix)
		if remain > 0 {
			body.WriteString(clipUTF8Bytes(line, remain))
			body.WriteString(suffix)
		}
		break
	}
	return header + body.String() + footer
}

func clipUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func sanitizeVirtualFiles(files map[string]string) (map[string]string, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("preview: virtual files map must not be empty")
	}
	if len(files) > pluginapi.MaxWebPreviewVirtualFiles {
		return nil, fmt.Errorf("preview: virtual files exceed limit (%d)", pluginapi.MaxWebPreviewVirtualFiles)
	}
	out := make(map[string]string, len(files))
	totalBytes := 0
	hasEntry := false
	for rawName, body := range files {
		norm := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rawName), "\\", "/"), "./")
		if !pluginapi.IsSafeViewFilePath(norm) {
			return nil, fmt.Errorf("preview: invalid virtual file path %q", rawName)
		}
		totalBytes += len(body)
		if totalBytes > pluginapi.MaxWebPreviewHTMLBytes {
			return nil, fmt.Errorf("preview: virtual files exceed %d byte limit", pluginapi.MaxWebPreviewHTMLBytes)
		}
		out[norm] = body
		low := strings.ToLower(norm)
		if low == "index.html" || low == "index.htm" || strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".htm") {
			hasEntry = true
		}
	}
	if !hasEntry {
		return nil, fmt.Errorf("preview: virtual files must include index.html or an .html entry")
	}
	return out, nil
}

func clampPreviewHeight(h int) int {
	if h < minPreviewHeight {
		return minPreviewHeight
	}
	if h > maxPreviewHeight {
		return maxPreviewHeight
	}
	return h
}

func invalidToolInput(msg string) pluginapi.ToolResult {
	return pluginapi.ToolResult{
		Content:    msg,
		IsError:    true,
		Uneventful: true,
	}
}

func toolErrorSummary(txt previewTexts, isCheck bool, err error) string {
	if !isCheck && err != nil && strings.Contains(strings.ToLower(err.Error()), "check") {
		return txt.publishBlocked
	}
	return ""
}
