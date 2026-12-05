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

// SessionMeta 提供会话标题与父会话 ID（用于画廊按天过滤子会话）。
type SessionMeta struct {
	Title    string
	ParentID string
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

// ToolOutputDetails 是通过 ToolOutput.Details 传给 ChatCardContributor 渲染的结构化载荷。
type ToolOutputDetails struct {
	Prompt      string   `json:"prompt"`
	Model       string   `json:"model"`
	Protocol    string   `json:"protocol,omitempty"`
	AspectRatio string   `json:"aspectRatio,omitempty"`
	Quality     string   `json:"quality,omitempty"`
	Background  string   `json:"background,omitempty"`
	Count       int      `json:"count"`
	Records     []Record `json:"records,omitempty"`
	Error       string   `json:"error,omitempty"`
}

// ProgressPayload 是执行期间通过 EmitOutput 推送给流光占位进度卡的元数据。
type ProgressPayload struct {
	Stage       string `json:"stage"`
	AspectRatio string `json:"aspectRatio,omitempty"`
	Count       int    `json:"count"`
	Prompt      string `json:"prompt,omitempty"`
}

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
		return errorToolOutput(prompt, "", args.AspectRatio, count, errors.New("image generation model resolver unavailable"))
	}
	ep, err := t.host.ResolveModel(ctx, strings.TrimSpace(args.Model))
	if err != nil {
		return errorToolOutput(prompt, strings.TrimSpace(args.Model), args.AspectRatio, count, err)
	}

	inputImgs, parentImgID, denied, refErr := t.resolveInputImages(ctx, tc, refs)
	if denied {
		return agent.ToolOutput{
			Content: "User denied access to image path outside the project workspace.",
			IsError: true,
			Status:  "denied",
			Summary: "Denied outside-workspace image access",
		}
	}
	if refErr != nil {
		return errorToolOutput(prompt, ep.ModelID, args.AspectRatio, count, refErr)
	}

	if tc != nil {
		if prog, mErr := json.Marshal(ProgressPayload{
			Stage:       "generating",
			AspectRatio: strings.TrimSpace(args.AspectRatio),
			Count:       count,
			Prompt:      prompt,
		}); mErr == nil {
			tc.EmitOutput(string(prog))
		}
	}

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
	})
	if genErr != nil {
		return errorToolOutput(prompt, ep.ModelID, args.AspectRatio, count, genErr)
	}

	sessionID, callID := "", ""
	if tc != nil {
		sessionID, callID = tc.SessionID, tc.CallID
	}
	meta := SessionMeta{}
	if t.host.SessionMetaFor != nil && sessionID != "" {
		meta = t.host.SessionMetaFor(sessionID)
	}

	now := time.Now()
	records := make([]Record, 0, len(res.Images))
	outImages := make([]llm.Content, 0, len(res.Images))
	for i, img := range res.Images {
		filename, w, h, mimeType, saveErr := SaveContentAddressed(t.host.DataDir, img.Data, img.MediaType)
		if saveErr != nil {
			return errorToolOutput(prompt, ep.ModelID, args.AspectRatio, count, saveErr)
		}
		rec := Record{
			ID:              newImageRecordID(),
			SessionID:       sessionID,
			ParentSessionID: meta.ParentID,
			SessionTitle:    meta.Title,
			ToolCallID:      callID,
			Prompt:          prompt,
			RevisedPrompt:   img.RevisedPrompt,
			Model:           ep.ModelID,
			Protocol:        string(res.Protocol),
			AspectRatio:     strings.TrimSpace(args.AspectRatio),
			Quality:         string(imgclient.NormalizeQuality(imgclient.Quality(args.Quality))),
			Background:      string(imgclient.NormalizeBackground(imgclient.Background(args.Background))),
			MediaPath:       filename,
			MediaType:       mimeType,
			Width:           w,
			Height:          h,
			ParentImageID:   parentImgID,
			SourceRefs:      refs,
			CreatedAt:       now.Add(time.Duration(i) * time.Millisecond),
		}
		records = append(records, rec)
		outImages = append(outImages, llm.Content{
			Type:      "image",
			Name:      filename,
			MediaType: mimeType,
			Path:      filename,
		})
	}
	if t.host.Store != nil {
		_ = t.host.Store.Add(records...)
	}
	if t.host.OnSaved != nil {
		t.host.OnSaved(records)
	}

	detailsBytes, _ := json.Marshal(ToolOutputDetails{
		Prompt:      prompt,
		Model:       ep.ModelID,
		Protocol:    string(res.Protocol),
		AspectRatio: strings.TrimSpace(args.AspectRatio),
		Quality:     string(imgclient.NormalizeQuality(imgclient.Quality(args.Quality))),
		Background:  string(imgclient.NormalizeBackground(imgclient.Background(args.Background))),
		Count:       len(records),
		Records:     records,
	})
	summary := fmt.Sprintf("Generated %d image(s) with %s", len(records), ep.ModelID)
	return agent.ToolOutput{
		Content: summary,
		Images:  outImages,
		Summary: summary,
		Details: detailsBytes,
	}
}

func errorToolOutput(prompt, model, ratio string, count int, err error) agent.ToolOutput {
	detailsBytes, _ := json.Marshal(ToolOutputDetails{
		Prompt:      prompt,
		Model:       model,
		AspectRatio: strings.TrimSpace(ratio),
		Count:       count,
		Error:       err.Error(),
	})
	return agent.ToolOutput{
		Content: "image_generate failed: " + err.Error(),
		IsError: true,
		Summary: "Image generation failed",
		Details: detailsBytes,
	}
}
