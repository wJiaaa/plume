// preview_tool.go 实现 preview 工具：模型给出网页或几个设计方案，先在看不见的窗口里检查，
// 没有问题才放进回答；有问题就连同截图退回给模型，用户不会看到坏掉的页面。
package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	webprev "plume/internal/app/desktop/bridge/web/preview"
	"plume/internal/app/state/kit/webpage"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

const defaultPreviewHeight = 320

const previewToolDescription = "Draw a self-contained HTML page as part of the reply, at the width of the text. " +
	"Only for a page design, game or layout toy, or when the user asks for HTML; charts, figures, physics animations, diagrams, quizzes, exams, cards and calculators are ```ui blocks. " +
	"The page is checked first: if it is blank, overflows, overlaps or throws, nothing is shown and you get the problems with a screenshot. " +
	"For a complex page call with check=true, look at the screenshot, then publish with only id."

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

type previewTool struct{ tk *Toolkit }

func (t *previewTool) ReadOnly() bool { return false }

func (t *previewTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolPreview, Kind: prompt.ToolKindCreate, Plugin: webprev.PreviewPluginID, Builtin: true}
}

func (t *previewTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolPreview,
		Description: previewToolDescription,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":    map[string]any{"type": "string", "description": "Existing snapshot ID (to update, re-check, or publish after a clean check)."},
				"title": map[string]any{"type": "string", "description": "Short name of the content, in the user's language. It is not shown above the page."},
				"html":  map[string]any{"type": "string", "description": "Self-contained HTML source."},
				"designs": map[string]any{
					"type": "array", "maxItems": maxDesigns,
					"description": "Front-end design proposals to compare, instead of html. The app adds the switcher and the computer/phone width toggle; the chosen design comes back in plume.state.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"name": map[string]any{"type": "string", "description": "Short name shown on the switcher, in the user's language."},
							"note": map[string]any{"type": "string", "description": "One sentence: what this direction is good for."},
							"html": map[string]any{"type": "string", "description": "Complete standalone page with its own styles."},
						},
						"required": []string{"name", "html"},
					},
				},
				"device": map[string]any{
					"type": "string", "enum": []string{deviceComputer, devicePhone},
					"description": "Only with designs, when the design exists for one kind of screen; omit it to offer both widths.",
				},
				"files":  map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Virtual file map (e.g. index.html, app.js, style.css)."},
				"path":   map[string]any{"type": "string", "description": "Validated path to a single local .html/.htm file (workspace directories are never exposed)."},
				"height": map[string]any{"type": "integer", "minimum": 0, "description": "Height in pixels before the page reports its own; usually omit it, the page grows with its content."},
				"check":  map[string]any{"type": "boolean", "description": "Check only, without showing it to the user; returns a screenshot, layout problems, exceptions, console errors, and height."},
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
		out := agent.ToolOutput{Content: err.Error(), IsError: true}
		if errors.Is(err, webprev.ErrPublishUnchecked) {
			out.Summary = locales.PreviewWebToolBlocked()
		}
		return out
	}
	if t.tk.opts.OnPreviewMutated != nil {
		t.tk.opts.OnPreviewMutated(snap.SessionID, snap.ID)
	}
	if in.Check || !snap.Published {
		return t.tk.buildPreviewCheckOutput(tc, snap, checkRes, in.Check)
	}
	return t.tk.buildPreviewPublishOutput(tc, snap, checkRes)
}

// 只有注释或一句话的 html 不是网页，放出来只会在正文里留下一块空白。
var (
	htmlComment = regexp.MustCompile(`(?s)<!--.*?(-->|$)`)
	htmlTag     = regexp.MustCompile(`<[a-zA-Z]`)
)

func buildPreviewCreateRequest(sessionID, cwd string, tc *agent.ToolContext, in previewToolInput) (webprev.PreviewCreateRequest, error) {
	id := strings.TrimSpace(in.ID)
	if id != "" {
		if err := webprev.ValidateSnapshotID(id); err != nil {
			return webprev.PreviewCreateRequest{}, err
		}
	}
	if in.Height < 0 {
		return webprev.PreviewCreateRequest{}, errors.New("preview: height must be non-negative")
	}
	if len(in.Designs) > 0 {
		if strings.TrimSpace(in.HTML) != "" {
			return webprev.PreviewCreateRequest{}, errors.New("preview: specify designs or html, not both")
		}
		composed, err := composeDesigns(in.Designs, in.Device)
		if err != nil {
			return webprev.PreviewCreateRequest{}, err
		}
		in.HTML = composed
	}
	if strings.TrimSpace(in.HTML) != "" && !htmlTag.MatchString(htmlComment.ReplaceAllString(in.HTML, "")) {
		return webprev.PreviewCreateRequest{}, errors.New("preview: html must be the whole page. A ```ui block needs no tool call; write it directly in the reply")
	}
	var extraRoots []string
	if tc != nil {
		extraRoots = tc.Scope.ExtraRoots
	}
	return webprev.PreviewCreateRequest{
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

func previewCardDetails(snap webprev.PreviewSnapshot) webpage.CardDetails {
	return webpage.CardDetails{
		SnapshotID: snap.ID,
		Title:      cmp.Or(strings.TrimSpace(snap.Title), locales.PreviewWebPanelTitle()),
		SourceKind: string(snap.SourceKind),
		Height:     cmp.Or(snap.Height, defaultPreviewHeight),
		CheckedOK:  snap.CheckedOK,
		Published:  snap.Published,
	}
}

// buildPreviewCheckOutput 把检查结果连同截图交给模型；这些内容只给模型看，对话里不展示。
func (t *Toolkit) buildPreviewCheckOutput(
	tc *agent.ToolContext,
	snap webprev.PreviewSnapshot,
	checkRes *webprev.PreviewCheckResult,
	checkOnly bool,
) agent.ToolOutput {
	res := webprev.PreviewCheckResult{}
	if checkRes != nil {
		res = *checkRes
	}
	problems := slices.Concat(res.Exceptions, res.LayoutIssues)
	passed := res.OK() && snap.CheckedOK

	details := previewCardDetails(snap)
	details.Check, details.CheckedOK, details.Published = true, passed, false
	details.Exceptions, details.ConsoleErrors = problems, res.ConsoleErrors
	var images []llm.Content
	if len(res.ScreenshotPNG) > 0 {
		image, relPath := t.buildImageContent(tc, details.Title, res.ScreenshotPNG)
		images, details.ScreenshotRef = []llm.Content{image}, relPath
	}

	payload := map[string]any{
		"id": snap.ID, "check": checkOnly, "ok": passed, "height": details.Height,
		"problems": problems, "consoleErrors": res.ConsoleErrors,
	}
	if res.Width > 0 {
		payload["width"] = res.Width
	}
	if details.ScreenshotRef != "" {
		payload["screenshotRef"] = details.ScreenshotRef
	}
	summary := locales.PreviewWebToolChecked()
	if passed {
		payload["nextStep"] = "No problems found. Look at the screenshot; if it reads well, without any text call preview with only {\"id\": \"" + snap.ID + "\"} to show it."
	} else {
		payload["nextStep"] = "The user has not seen this page. Without any text about the problems, call preview again with the full corrected source."
		summary = locales.PreviewWebToolProblems(max(1, len(problems)+len(res.ConsoleErrors)))
	}
	return previewToolOutput(payload, details, agent.ToolOutput{Images: images, IsError: !passed, Summary: summary})
}

func (t *Toolkit) buildPreviewPublishOutput(
	tc *agent.ToolContext,
	snap webprev.PreviewSnapshot,
	checkRes *webprev.PreviewCheckResult,
) agent.ToolOutput {
	details := previewCardDetails(snap)
	// 复制整条回答时要带上网页的样子，所以把检查时的画面一起留下。
	if checkRes != nil && len(checkRes.ScreenshotPNG) > 0 {
		_, details.ScreenshotRef = t.buildImageContent(tc, details.Title, checkRes.ScreenshotPNG)
	}
	return previewToolOutput(map[string]any{
		"id": snap.ID, "title": details.Title, "sourceKind": details.SourceKind,
		"published": true, "checkedOk": snap.CheckedOK, "height": details.Height,
	}, details, agent.ToolOutput{Summary: locales.PreviewWebToolShown(details.Title)})
}

func previewToolOutput(payload map[string]any, details webpage.CardDetails, out agent.ToolOutput) agent.ToolOutput {
	body, err := json.Marshal(payload)
	if err != nil {
		return agent.ToolOutput{Content: "preview: encode result: " + err.Error(), IsError: true}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return agent.ToolOutput{Content: "preview: encode details: " + err.Error(), IsError: true}
	}
	out.Content, out.Details = string(body), raw
	return out
}
