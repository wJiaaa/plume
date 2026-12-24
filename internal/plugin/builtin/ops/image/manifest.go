// manifest.go 定义 plume.image 的 v2.11 按需激活清单、image_generate 工具 Schema、
// 双语进度/摘要文案以及单行/多行/不透明标识符文本清洗辅助。
package image

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	defaultPluginVersion = "1.0.0"
	pluginSlotOrder      = 40
	toolCardSlotID       = "image-card"
	toolLineSlotID       = "image-tool-line"
)

var imageGenerateToolLineJSON = json.RawMessage(`{
	"tool": "image_generate",
	"verb": "Generate image",
	"verbByLang": {
		"zh": "生成图片"
	},
	"targetExpr": "args.prompt"
}`)

var imageGenerateInputSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"prompt": {
			"type": "string",
			"description": "Detailed visual prompt or edit instruction."
		},
		"images": {
			"type": "array",
			"items": {"type": "string"},
			"description": "Optional reference/source images for editing: use #1, #2 for images from this conversation (newest first), media:// refs, or workspace file paths."
		},
		"references": {
			"type": "array",
			"items": {"type": "string"},
			"description": "Alias for images: reference/source images for editing."
		},
		"count": {
			"type": "integer",
			"minimum": 1,
			"maximum": 4,
			"description": "Number of images to generate (1-4, default 1)."
		},
		"aspect_ratio": {
			"type": "string",
			"description": "Aspect ratio such as 1:1, 16:9, 9:16, 4:3, 3:4, 3:2, 2:3."
		},
		"quality": {
			"type": "string",
			"enum": ["low", "medium", "high", "max"]
		},
		"background": {
			"type": "string",
			"enum": ["opaque", "transparent"]
		},
		"model": {
			"type": "string",
			"description": "Optional override image model ID."
		}
	},
	"required": ["prompt"]
}`)

type imageTexts struct {
	pluginName      string
	cardTitle       string
	generatingStage string
	editingStage    string
	savingStage     string
	completedStage  string
	failedSummary   string
	deniedSummary   string
	english         bool
}

func textsForLocale(locale string) imageTexts {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en") {
		return imageTexts{
			pluginName:      "Image Generation",
			cardTitle:       "Image Generation",
			generatingStage: "Generating image...",
			editingStage:    "Editing reference image...",
			savingStage:     "Saving generated images...",
			completedStage:  "Generation completed",
			failedSummary:   "Image generation failed",
			deniedSummary:   "Denied outside-workspace image access",
			english:         true,
		}
	}
	return imageTexts{
		pluginName:      "AI 生图",
		cardTitle:       "AI 生图",
		generatingStage: "正在生成图片…",
		editingStage:    "正在基于参考图改图…",
		savingStage:     "正在保存生成图片…",
		completedStage:  "生图已完成",
		failedSummary:   "图片生成失败",
		deniedSummary:   "已拒绝访问工作区外图片",
		english:         false,
	}
}

func generatedSummaryText(txt imageTexts, count int, model string) string {
	if txt.english {
		if model != "" {
			if count == 1 {
				return fmt.Sprintf("Generated 1 image with %s", model)
			}
			return fmt.Sprintf("Generated %d images with %s", count, model)
		}
		if count == 1 {
			return "Generated 1 image"
		}
		return fmt.Sprintf("Generated %d images", count)
	}
	if model != "" {
		return fmt.Sprintf("已使用 %s 生成 %d 张图片", model, count)
	}
	return fmt.Sprintf("已生成 %d 张图片", count)
}

func normalizeIdentity(id pluginapi.Identity) pluginapi.Identity {
	id.ID = strings.TrimSpace(id.ID)
	if id.ID == "" {
		id.ID = PluginID
	}
	id.Version = strings.TrimSpace(id.Version)
	if id.Version == "" {
		id.Version = defaultPluginVersion
	}
	if id.API == (pluginapi.VersionRange{}) {
		id.API = pluginapi.VersionRange{Major: 2, MinMinor: 11, MaxMinor: 11}
	}
	return id
}

func buildManifest(id pluginapi.Identity) pluginapi.Manifest {
	return pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id.ID,
		Version:         id.Version,
		DisplayName:     "AI 生图",
		Description:     "在对话内通过 image_generate 生成图片，并支持基于对话历史图或工作区参考图的轻量改图。",
		Category:        pluginapi.CategoryWorkspace,
		Icon:            "images",
		API:             id.API,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation: pluginapi.ActivationSpec{
			Mode:   pluginapi.ActivationOnDemand,
			Reason: "Activate on demand when image_generate is invoked in conversation",
		},
		Capabilities: []pluginapi.CapabilityGrant{
			{
				Name:   pluginapi.CapModelImage,
				Reason: "Invoke host image generation pipeline without handling raw API keys",
			},
			{
				Name:   pluginapi.CapMediaRW,
				Reason: "Read, save, list session media metadata, and upsert generated asset metadata and lineage",
			},
			{
				Name:   pluginapi.CapWorkspaceRead,
				Reason: "Read workspace reference image files with strict magic-number validation",
			},
			{
				Name:   pluginapi.CapApprovalRequest,
				Reason: "Request explicit user approval before accessing image paths outside the workspace",
			},
			{
				Name:   pluginapi.CapSessionsRead,
				Reason: "Read session project name and user utterance as title metadata for generated assets",
			},
		},
		Tools: []pluginapi.ToolDef{
			{
				Name:        ToolName,
				Title:       "Generate Image",
				Description: "Generate or edit images via the configured image model. Results render directly in an interactive card with preview, edit, and download buttons—do not upscale, save workspace copies, or emit download links unless explicitly requested. Reference earlier images with #1, #2 (newest first), media:// refs, or workspace paths; media:// refs are managed handles for image_generate or Markdown links (never ls/read/glob/grep).",
				ReadOnly:    false,
				InputSchema: append(json.RawMessage(nil), imageGenerateInputSchema...),
			},
		},
		UISlots: []pluginapi.UISlotDecl{
			{
				Kind:  pluginapi.UISlotToolCard,
				ID:    toolCardSlotID,
				Title: "AI 生图",
				Icon:  "images",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Image Generation"},
				},
				Tools: []string{ToolName},
				Order: pluginSlotOrder,
			},
			{
				Kind:  pluginapi.UISlotToolLine,
				ID:    toolLineSlotID,
				Title: "生成图片",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Generate image"},
				},
				Tools:    []string{ToolName},
				ToolLine: append(json.RawMessage(nil), imageGenerateToolLineJSON...),
			},
		},
	}
}

func sanitizeSingleLine(s string, maxRunes int) string {
	var b strings.Builder
	prevSpace := true
	for _, r := range s {
		if r == 0x7f || (r >= 0x80 && r <= 0x9f) || r < 0x20 || r == ' ' || r == '\t' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" {
		return ""
	}
	return truncateRunes(clean, maxRunes)
}

func sanitizeMultiLine(s string, maxBytes int) string {
	var b strings.Builder
	for _, r := range s {
		if r == 0x7f || (r >= 0x80 && r <= 0x9f) || (r < 0x20 && r != '\n' && r != '\r' && r != '\t') {
			continue
		}
		if b.Len()+len(string(r)) > maxBytes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func sanitizeOpaqueRef(raw string) string {
	s := sanitizeSingleLine(raw, 128)
	if s == "" || len(s) > 128 {
		return ""
	}
	return s
}
