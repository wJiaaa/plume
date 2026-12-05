// tool.go 实现 preview 原生工具：支持 check:true 离屏预检（返回截图/异常/控制台错误/高度）
// 以及无异常预检通过后仅传 id 发布的强门禁。
package preview

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

// ToolOptions 配置 preview 工具的存储、离屏预检器与发布回调。
type ToolOptions struct {
	DataDir     string
	Checker     OffscreenChecker
	OnPublished func(snap Snapshot)
}

type previewInput struct {
	ID     string            `json:"id,omitempty"`
	Title  string            `json:"title,omitempty"`
	HTML   string            `json:"html,omitempty"`
	Files  map[string]string `json:"files,omitempty"`
	Path   string            `json:"path,omitempty"`
	Height int               `json:"height,omitempty"`
	Check  bool              `json:"check,omitempty"`
	State  json.RawMessage   `json:"state,omitempty"`
}

// CardDetails 是写入 ToolOutput.Details 供 ChatCardContributor 渲染的结构化元数据。
type CardDetails struct {
	SnapshotID    string     `json:"snapshotId"`
	Title         string     `json:"title"`
	SourceKind    SourceKind `json:"sourceKind"`
	Height        int        `json:"height"`
	Check         bool       `json:"check,omitempty"`
	CheckedOK     bool       `json:"checkedOk"`
	Published     bool       `json:"published"`
	Exceptions    []string   `json:"exceptions,omitempty"`
	ConsoleErrors []string   `json:"consoleErrors,omitempty"`
}

type previewTool struct {
	store *Store
	opts  ToolOptions
}

// NewTool 构造 preview Agent 工具实例。
func NewTool(store *Store, opts ToolOptions) agent.Tool {
	if store == nil {
		store = NewStore(opts.DataDir)
	}
	return &previewTool{store: store, opts: opts}
}

func (t *previewTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolName,
		Description: "Render an interactive HTML/JS/CSS preview card inside the reply. Call with check=true first to run an offscreen check (returns screenshot, runtime exceptions, console errors, and height). Once check=true passes with zero errors, call again with only id to publish.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":     map[string]any{"type": "string", "description": "Existing snapshot ID (to update, re-check, or publish after a clean check)."},
				"title":  map[string]any{"type": "string", "description": "Display title of the interactive card."},
				"html":   map[string]any{"type": "string", "description": "Self-contained HTML source."},
				"files":  map[string]any{"type": "object", "description": "Virtual file map (e.g. index.html, app.js, style.css) served under plume-preview://."},
				"path":   map[string]any{"type": "string", "description": "Validated path to a single local .html/.htm file (workspace directories are never exposed)."},
				"height": map[string]any{"type": "integer", "description": "Preferred card height in pixels."},
				"check":  map[string]any{"type": "boolean", "description": "Run offscreen pre-check without publishing; returns screenshot, exceptions, console errors, and height."},
				"state":  map[string]any{"type": "object", "description": "Optional initial plume.state JSON (<= 16 KB)."},
			},
		},
	}
}

func (t *previewTool) ReadOnly() bool { return false }

func (t *previewTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:   ToolName,
		Kind:   prompt.ToolKindCreate,
		Plugin: PluginID,
	}
}

func (t *previewTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	var in previewInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return agent.ToolOutput{Content: "invalid preview input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	sid := "_default"
	cwd := ""
	var extraRoots []string
	if tc != nil {
		if strings.TrimSpace(tc.SessionID) != "" {
			sid = strings.TrimSpace(tc.SessionID)
		}
		cwd = tc.Scope.CWD
		extraRoots = tc.Scope.ExtraRoots
	}

	hasSource := strings.TrimSpace(in.HTML) != "" || len(in.Files) > 0 || strings.TrimSpace(in.Path) != ""
	id := strings.TrimSpace(in.ID)
	if id != "" {
		if err := ValidateSnapshotID(id); err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, SkipRepetition: true}
		}
	}

	// 1. 仅传 id 发布：强校验快照归属当前会话且已通过无异常 check: true 预检。
	if !in.Check && !hasSource {
		if id == "" {
			return agent.ToolOutput{Content: ErrInvalidSource.Error(), IsError: true, SkipRepetition: true}
		}
		snap, ok := t.store.Get(id)
		if !ok || snap.SessionID != sid {
			return agent.ToolOutput{Content: ErrSnapshotNotFound.Error(), IsError: true}
		}
		if !snap.Checked || !snap.CheckedOK {
			return agent.ToolOutput{
				Content: fmt.Sprintf("%s (lastErrors=%v)", ErrPublishUnchecked.Error(), snap.LastCheckErrors),
				IsError: true,
				Summary: "未通过无异常预检，禁止直接发布",
			}
		}
		if strings.TrimSpace(in.Title) != "" {
			snap.Title = strings.TrimSpace(in.Title)
		}
		if in.Height > 0 {
			snap.Height = clampPreviewHeight(in.Height)
		}
		if len(in.State) > 0 {
			normState, err := ValidateStateJSON(in.State)
			if err != nil {
				return agent.ToolOutput{Content: err.Error(), IsError: true}
			}
			snap.State = normState
		}
		snap.Published = true
		saved, err := t.store.Upsert(snap)
		if err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true}
		}
		if t.opts.OnPublished != nil {
			t.opts.OnPublished(saved)
		}
		return buildPublishOutput(saved)
	}

	// 2. 解析或更新快照来源。
	snap, err := t.buildOrUpdateSnapshot(sid, cwd, extraRoots, id, in, hasSource)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}

	// 3. check: true 离屏预检模式。
	if in.Check {
		snap.Published = false
		var res CheckResult
		if t.opts.Checker != nil {
			res, err = t.opts.Checker.Check(ctx, snap)
			if err != nil {
				return agent.ToolOutput{Content: "offscreen check failed: " + err.Error(), IsError: true}
			}
		} else {
			res = CheckResult{Height: max(snap.Height, 320), Width: 640}
		}
		snap.Checked = true
		snap.CheckedOK = res.OK()
		snap.LastCheckErrors = res.AllErrors()
		if res.Height > 0 {
			snap.Height = clampPreviewHeight(res.Height)
		}
		saved, uErr := t.store.Upsert(snap)
		if uErr != nil {
			return agent.ToolOutput{Content: uErr.Error(), IsError: true}
		}
		return buildCheckOutput(saved, res)
	}

	// 4. 带新源码直接发布模式。
	snap.Published = true
	saved, err := t.store.Upsert(snap)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	if t.opts.OnPublished != nil {
		t.opts.OnPublished(saved)
	}
	return buildPublishOutput(saved)
}

func (t *previewTool) buildOrUpdateSnapshot(sid, cwd string, extraRoots []string, id string, in previewInput, hasSource bool) (Snapshot, error) {
	var snap Snapshot
	if id != "" {
		if err := ValidateSnapshotID(id); err != nil {
			return Snapshot{}, err
		}
		if existing, ok := t.store.Get(id); ok {
			if existing.SessionID != sid {
				return Snapshot{}, ErrSnapshotNotFound
			}
			snap = existing
		} else {
			snap.ID = id
		}
	}
	if snap.SessionID == "" {
		snap.SessionID = sid
	}
	if strings.TrimSpace(in.Title) != "" {
		snap.Title = strings.TrimSpace(in.Title)
	}
	if in.Height > 0 {
		snap.Height = clampPreviewHeight(in.Height)
	}
	if len(in.State) > 0 {
		normState, err := ValidateStateJSON(in.State)
		if err != nil {
			return Snapshot{}, err
		}
		snap.State = normState
	}

	if hasSource {
		sourceCount := 0
		if strings.TrimSpace(in.HTML) != "" {
			sourceCount++
		}
		if len(in.Files) > 0 {
			sourceCount++
		}
		if strings.TrimSpace(in.Path) != "" {
			sourceCount++
		}
		if sourceCount > 1 {
			return Snapshot{}, fmt.Errorf("preview: specify only one of html, files, or path")
		}
		snap.Checked = false
		snap.CheckedOK = false
		snap.LastCheckErrors = nil
		snap.HTML = ""
		snap.Files = nil
		snap.LocalPath = ""
		switch {
		case strings.TrimSpace(in.HTML) != "":
			snap.SourceKind = SourceHTML
			snap.HTML = in.HTML
		case len(in.Files) > 0:
			cleanFiles, err := SanitizeVirtualFiles(in.Files)
			if err != nil {
				return Snapshot{}, err
			}
			snap.SourceKind = SourceFiles
			snap.Files = cleanFiles
		case strings.TrimSpace(in.Path) != "":
			realPath, err := ValidateLocalHTMLPathWithRoots(in.Path, cwd, t.opts.DataDir, extraRoots)
			if err != nil {
				return Snapshot{}, err
			}
			snap.SourceKind = SourceLocalPath
			snap.LocalPath = realPath
			snap.AllowedRoots = collectAllowedRoots(cwd, extraRoots)
		}
	} else if snap.SourceKind == "" {
		return Snapshot{}, ErrInvalidSource
	}
	return snap, nil
}

func buildCheckOutput(snap Snapshot, res CheckResult) agent.ToolOutput {
	details := CardDetails{
		SnapshotID:    snap.ID,
		Title:         snap.Title,
		SourceKind:    snap.SourceKind,
		Height:        snap.Height,
		Check:         true,
		CheckedOK:     res.OK(),
		Published:     false,
		Exceptions:    res.Exceptions,
		ConsoleErrors: res.ConsoleErrors,
	}
	rawDetails, _ := json.Marshal(details)
	payload := map[string]any{
		"id":            snap.ID,
		"check":         true,
		"ok":            res.OK(),
		"height":        snap.Height,
		"exceptions":    res.Exceptions,
		"consoleErrors": res.ConsoleErrors,
	}
	if res.OK() {
		payload["nextStep"] = "Check passed with zero errors. Call preview with only {\"id\": \"" + snap.ID + "\"} to publish."
	} else {
		payload["nextStep"] = "Fix the reported exceptions/consoleErrors and call preview with check=true again before publishing."
	}
	body, _ := json.Marshal(payload)
	var imgs []llm.Content
	if len(res.ScreenshotPNG) > 0 {
		imgs = []llm.Content{{
			Type:      "image",
			MediaType: "image/png",
			Data:      base64.StdEncoding.EncodeToString(res.ScreenshotPNG),
		}}
	}
	summary := "预检通过，可凭 ID 发布"
	if !res.OK() {
		summary = fmt.Sprintf("预检发现 %d 处异常/错误", len(res.AllErrors()))
	}
	return agent.ToolOutput{
		Content: string(body),
		Images:  imgs,
		IsError: !res.OK(),
		Details: rawDetails,
		Summary: summary,
	}
}

func buildPublishOutput(snap Snapshot) agent.ToolOutput {
	details := CardDetails{
		SnapshotID: snap.ID,
		Title:      snap.Title,
		SourceKind: snap.SourceKind,
		Height:     max(snap.Height, 320),
		CheckedOK:  snap.CheckedOK,
		Published:  true,
	}
	rawDetails, _ := json.Marshal(details)
	body, _ := json.Marshal(map[string]any{
		"id":        snap.ID,
		"title":     snap.Title,
		"published": true,
		"height":    details.Height,
	})
	return agent.ToolOutput{
		Content: string(body),
		Details: rawDetails,
		Summary: "已发布交互网页：" + snap.Title,
	}
}

func clampPreviewHeight(h int) int {
	if h < 120 {
		return 120
	}
	if h > 2400 {
		return 2400
	}
	return h
}
