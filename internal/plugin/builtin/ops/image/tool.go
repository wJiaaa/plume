// tool.go 实现 image_generate Agent 工具定义、生图/改图主流程、进度事件与谱系结果返回。
package image

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	imgclient "plume/internal/core/llm/images"
)

// ModelEndpoint 描述生图工具执行所需的上游模型连接凭据。
type ModelEndpoint struct {
	BaseURL string
	APIKey  string
	ModelID string
	Name    string
	Headers map[string]string
}

// SessionMeta 提供会话标题、项目名与父会话 ID（用于画廊按天过滤子会话与详情元信息展示）。
type SessionMeta struct {
	Title       string
	ProjectName string
	ParentID    string
}

// ToolHost 抽象宿主向 image_generate 提供的模型解析与会话元数据回调（保持零 GUI 依赖）。
type ToolHost struct {
	DataDir        string
	Store          *Store
	Client         *imgclient.Client
	ResolveModel   func(ctx context.Context, requestedModel string) (ModelEndpoint, error)
	SessionMetaFor func(sessionID string) SessionMeta
	OnSaved        func(recs []Record)
}

// ToolOutputDetails 与 ProgressPayload 定义已迁至 types.go，保持单文件职责清晰。

// Tool 实现 agent.Tool 接口，提供 image_generate 生图与改图能力。
type Tool struct {
	host ToolHost
}

// NewTool 构造 image_generate 原生内置工具。
func NewTool(host ToolHost) *Tool {
	if host.Client == nil {
		host.Client = imgclient.NewClient(nil)
	}
	return &Tool{host: host}
}

// Definition 返回暴露给模型的工具 JSON Schema 定义。
func (t *Tool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolName,
		Description: "Generate new images or edit existing images using the configured image generation model. Reference earlier images in the conversation using #1, #2 (1-based order) or local file paths.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"prompt": map[string]any{
					"type":        "string",
					"description": "Detailed visual prompt or edit instruction.",
				},
				"images": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Optional reference/source images for editing: use #1, #2 for images from this conversation, or file paths.",
				},
				"count": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"maximum":     4,
					"description": "Number of images to generate (1-4, default 1).",
				},
				"aspect_ratio": map[string]any{
					"type":        "string",
					"description": "Aspect ratio such as 1:1, 16:9, 9:16, 4:3, 3:4, 3:2, 2:3.",
				},
				"quality": map[string]any{
					"type": "string",
					"enum": []string{"low", "medium", "high", "max"},
				},
				"background": map[string]any{
					"type": "string",
					"enum": []string{"opaque", "transparent"},
				},
				"model": map[string]any{
					"type":        "string",
					"description": "Optional override image model ID.",
				},
			},
			"required": []string{"prompt"},
		},
	}
}

// ReadOnly 返回 false：生图工具会写盘并可能触发项目外文件审批。
func (t *Tool) ReadOnly() bool { return false }

type toolArgs struct {
	Prompt      string   `json:"prompt"`
	Images      []string `json:"images"`
	References  []string `json:"references"`
	Count       int      `json:"count"`
	AspectRatio string   `json:"aspect_ratio"`
	Quality     string   `json:"quality"`
	Background  string   `json:"background"`
	Model       string   `json:"model"`
}

// Execute 执行生图或改图全流程。
func (t *Tool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args toolArgs
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "invalid image_generate arguments: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	prompt := strings.TrimSpace(args.Prompt)
	if prompt == "" {
		return agent.ToolOutput{Content: "prompt is required for image_generate", IsError: true, SkipRepetition: true}
	}
	count := imgclient.NormalizeCount(args.Count)
	refs := append([]string(nil), args.Images...)
	refs = append(refs, args.References...)

	if t.host.ResolveModel == nil {
		return errorToolOutput(prompt, "", "", args.AspectRatio, count, errors.New("image generation model resolver unavailable"))
	}
	ep, err := t.host.ResolveModel(ctx, strings.TrimSpace(args.Model))
	if err != nil {
		return errorToolOutput(prompt, strings.TrimSpace(args.Model), strings.TrimSpace(args.Model), args.AspectRatio, count, err)
	}
	modelName := strings.TrimSpace(ep.Name)
	if modelName == "" {
		modelName = ep.ModelID
	}

	resolvedRefs, denied, refErr := t.resolveInputImages(ctx, tc, refs)
	if denied {
		return agent.ToolOutput{
			Content: "User denied access to image path outside the project workspace.",
			IsError: true,
			Status:  "denied",
			Summary: "Denied outside-workspace image access",
		}
	}
	if refErr != nil {
		return errorToolOutput(prompt, ep.ModelID, modelName, args.AspectRatio, count, refErr)
	}
	inputImgs := resolvedRefs.Inputs
	parentImgID := resolvedRefs.ParentImageID
	sourceMedias := resolvedRefs.SourceMedias
	shapeHint := 0.0
	if strings.TrimSpace(args.AspectRatio) == "" || strings.EqualFold(strings.TrimSpace(args.AspectRatio), "auto") {
		shapeHint = resolvedRefs.ShapeHint
	}

	startedAt := time.Now()
	baseProgress := ProgressPayload{
		Stage:       "generating",
		Model:       ep.ModelID,
		ModelName:   modelName,
		AspectRatio: strings.TrimSpace(args.AspectRatio),
		Quality:     string(imgclient.NormalizeQuality(imgclient.Quality(args.Quality))),
		Count:       count,
		Edit:        len(inputImgs) > 0,
		StartedAt:   startedAt.UnixMilli(),
		ShapeHint:   shapeHint,
		Prompt:      prompt,
	}
	emitProgress := func(p ProgressPayload) {
		if tc == nil {
			return
		}
		if prog, mErr := json.Marshal(p); mErr == nil {
			tc.EmitOutput(string(prog) + "\n")
		}
	}
	emitProgress(baseProgress)

	var retryTimer *time.Timer
	res, genErr := t.host.Client.Generate(ctx, imgclient.Request{
		BaseURL:     ep.BaseURL,
		APIKey:      ep.APIKey,
		ModelID:     ep.ModelID,
		Prompt:      prompt,
		Count:       count,
		AspectRatio: strings.TrimSpace(args.AspectRatio),
		Quality:     imgclient.Quality(args.Quality),
		Background:  imgclient.Background(args.Background),
		Images:      inputImgs,
		Headers:     ep.Headers,
		OnRetry: func(attempt int, delayMs int64, reason string) {
			if retryTimer != nil {
				retryTimer.Stop()
			}
			withRetry := baseProgress
			withRetry.Retry = &RetryInfo{Attempt: attempt, DelayMs: delayMs, Reason: reason}
			emitProgress(withRetry)
			if delayMs > 0 {
				retryTimer = time.AfterFunc(time.Duration(delayMs)*time.Millisecond, func() {
					emitProgress(baseProgress)
				})
			}
		},
	})
	if retryTimer != nil {
		retryTimer.Stop()
	}
	if genErr != nil {
		return errorToolOutput(prompt, ep.ModelID, modelName, args.AspectRatio, count, genErr)
	}

	sessionID, callID := "", ""
	if tc != nil {
		sessionID, callID = tc.SessionID, tc.CallID
	}
	meta := SessionMeta{}
	if t.host.SessionMetaFor != nil && sessionID != "" {
		meta = t.host.SessionMetaFor(sessionID)
	}
	askText := t.latestUserAskText(ctx, tc)
	durationMs := time.Since(startedAt).Milliseconds()
	if durationMs < 1 {
		durationMs = 1
	}

	// 将非生图产出的参考输入图登记为 given 谱系节点，保障画廊完整追溯来源图与标注图。
	if t.host.Store != nil {
		for _, g := range resolvedRefs.GivenNodes {
			g.SessionID = sessionID
			g.ParentSessionID = meta.ParentID
			g.SessionTitle = meta.Title
			g.ProjectName = meta.ProjectName
			if g.CreatedAt.IsZero() {
				g.CreatedAt = startedAt
			}
			_ = t.host.Store.EnsureGiven(g) // 参考输入登记失败不阻断已生成图片的返回
		}
	}

	now := time.Now()
	records := make([]Record, 0, len(res.Images))
	outImages := make([]llm.Content, 0, len(res.Images))
	paths := make([]string, 0, len(res.Images))
	revisedPrompt := ""
	for i, img := range res.Images {
		filename, w, h, mimeType, saveErr := SaveContentAddressed(t.host.DataDir, img.Data, img.MediaType)
		if saveErr != nil {
			return errorToolOutput(prompt, ep.ModelID, modelName, args.AspectRatio, count, saveErr)
		}
		if revisedPrompt == "" && strings.TrimSpace(img.RevisedPrompt) != "" {
			revisedPrompt = strings.TrimSpace(img.RevisedPrompt)
		}
		rec := Record{
			ID:              newImageRecordID(),
			Kind:            RecordKindDrawn,
			SessionID:       sessionID,
			ParentSessionID: meta.ParentID,
			SessionTitle:    meta.Title,
			ProjectName:     meta.ProjectName,
			ToolCallID:      callID,
			AskText:         askText,
			Prompt:          prompt,
			RevisedPrompt:   img.RevisedPrompt,
			Model:           ep.ModelID,
			ModelName:       modelName,
			Protocol:        string(res.Protocol),
			AspectRatio:     strings.TrimSpace(args.AspectRatio),
			Quality:         string(imgclient.NormalizeQuality(imgclient.Quality(args.Quality))),
			Background:      string(imgclient.NormalizeBackground(imgclient.Background(args.Background))),
			DurationMs:      durationMs,
			BatchIndex:      i,
			BatchCount:      len(res.Images),
			MediaPath:       filename,
			MediaType:       mimeType,
			Width:           w,
			Height:          h,
			ParentImageID:   parentImgID,
			SourceMedia:     excludeSelfMedia(sourceMedias, filename),
			SourceRefs:      refs,
			CreatedAt:       now.Add(time.Duration(i) * time.Millisecond),
		}
		records = append(records, rec)
		paths = append(paths, filename)
		outImages = append(outImages, llm.Content{
			Type:      "image",
			Name:      filename,
			MediaType: mimeType,
			Path:      filename,
		})
	}
	if t.host.Store != nil {
		_ = t.host.Store.Add(records...) // 画廊索引落盘失败不阻断已生成图片的返回
	}
	if t.host.OnSaved != nil {
		t.host.OnSaved(records)
	}

	detailsBytes, _ := json.Marshal(ToolOutputDetails{
		Prompt:         prompt,
		Model:          ep.ModelID,
		ModelName:      modelName,
		Protocol:       string(res.Protocol),
		AspectRatio:    strings.TrimSpace(args.AspectRatio),
		Quality:        string(imgclient.NormalizeQuality(imgclient.Quality(args.Quality))),
		Background:     string(imgclient.NormalizeBackground(imgclient.Background(args.Background))),
		Count:          len(records),
		RequestedCount: count,
		Edit:           len(inputImgs) > 0,
		DurationMs:     durationMs,
		ShapeHint:      shapeHint,
		SourceMedias:   sourceMedias,
		Paths:          paths,
		RevisedPrompt:  revisedPrompt,
		Records:        records,
	})
	summary := fmt.Sprintf("Generated %d image(s) with %s", len(records), modelName)
	return agent.ToolOutput{
		Content: summary,
		Images:  outImages,
		Summary: summary,
		Details: detailsBytes,
	}
}

func errorToolOutput(prompt, model, modelName, ratio string, count int, err error) agent.ToolOutput {
	if strings.TrimSpace(modelName) == "" {
		modelName = model
	}
	detailsBytes, _ := json.Marshal(ToolOutputDetails{
		Prompt:         prompt,
		Model:          model,
		ModelName:      modelName,
		AspectRatio:    strings.TrimSpace(ratio),
		Count:          count,
		RequestedCount: count,
		Error:          err.Error(),
		ErrorInfo:      ClassifyToolError(err),
	})
	return agent.ToolOutput{
		Content: "image_generate failed: " + err.Error(),
		IsError: true,
		Summary: "Image generation failed",
		Details: detailsBytes,
	}
}

func excludeSelfMedia(sources []string, self string) []string {
	if len(sources) == 0 {
		return nil
	}
	out := make([]string, 0, len(sources))
	for _, s := range sources {
		if s == "" || s == self {
			continue
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
