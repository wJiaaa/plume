// provider_brands.go 提供模型供应商官方品牌识别（名称/域名/模型列表多数）与零字母矢量徽章渲染。
package kit

import (
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var providerHostRules = []struct {
	brand ModelBrand
	sub   string
}{
	{BrandOpenAI, "openai.com"},
	{BrandClaude, "anthropic.com"},
	{BrandDeepSeek, "deepseek.com"},
	{BrandGemini, "generativelanguage.googleapis.com"},
	{BrandGemini, "googleapis.com"},
	{BrandQwen, "dashscope.aliyuncs.com"},
	{BrandQwen, "aliyuncs.com"},
	{BrandGrok, "api.x.ai"},
	{BrandGrok, "x.ai"},
	{BrandMistral, "mistral.ai"},
	{BrandHunyuan, "hunyuan.cloud.tencent.com"},
	{BrandMiniMax, "minimax"},
	{BrandStepFun, "stepfun.com"},
	{BrandGLM, "bigmodel.cn"},
}

// BrandOfProvider 按「供应商名称 → BaseURL 域名 → 已配置模型列表多数品牌」的优先级识别供应商官方品牌；
// 无法识别的自定义或中转供应商返回 BrandOther，避免把通用兼容接口误标为某单一厂商。
func BrandOfProvider(name, baseURL string, modelIDs []string) ModelBrand {
	if b := BrandOfModel(name, ""); b != BrandOther {
		return b
	}
	if raw := strings.TrimSpace(baseURL); raw != "" {
		if u, err := url.Parse(raw); err == nil {
			host := strings.ToLower(u.Hostname())
			for _, rule := range providerHostRules {
				if strings.Contains(host, rule.sub) {
					return rule.brand
				}
			}
		}
	}
	if len(modelIDs) > 0 {
		counts := make(map[ModelBrand]int, 4)
		var best ModelBrand
		bestN, tied := 0, false
		for _, mid := range modelIDs {
			b := BrandOfModel(mid, "")
			if b == BrandOther {
				continue
			}
			counts[b]++
			if counts[b] > bestN {
				best, bestN, tied = b, counts[b], false
			} else if counts[b] == bestN && b != best {
				tied = true
			}
		}
		if bestN > 0 && !tied {
			return best
		}
	}
	return BrandOther
}

// BuildProviderBrandBadge 渲染供应商圆角图标徽章：命中官方品牌时复用高清矢量标，
// 未知自定义供应商按接口协议回落至精致 Lucide 线形图标（零字母/字符/哈希彩块）。
func BuildProviderBrandBadge(brand ModelBrand, apiFormat llm.APIFormat, size float32, dimmed bool) ui.Element {
	r := theme.Reader()
	iconSize := max(float32(12), size*0.62)
	attrs := []s.Attr{
		s.Width(size), s.Height(size), s.BorderWidth(1),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			rad := cur.RSM
			if size >= 32 {
				rad = cur.RBtn
			}
			return s.Of(
				s.Radius(rad),
				s.Background(cur.SettingsCard),
				s.BorderColor(cur.SettingsCardBorder),
			)
		}),
	}
	if dimmed {
		attrs = append(attrs, s.Opacity(0.55))
	}
	return ui.Box().Style(attrs...).Children(func() {
		if brand != BrandOther {
			if dimmed {
				BuildModelBrandIconMuted(brand, iconSize)
				return
			}
			BuildModelBrandIcon(brand, iconSize)
			return
		}
		fallback := icons.Server
		switch apiFormat {
		case llm.APIAnthropicMessages:
			fallback = icons.Layers
		case llm.APIOpenAIResponses:
			fallback = icons.Cloud
		}
		col := theme.ColorOf(r, func(cur theme.Palette) s.Color {
			if dimmed {
				return cur.InkFaint
			}
			return cur.IconMuted
		})
		ui.Icon(fallback).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(col), s.NoShrink(true))
	})
}

// ModelPickerOption 描述模型选择器中的单个候选模型（由 state/kit/modelpicker.Option 类型别名复用，支持 kit/pane 零跨包依赖统一投影）。
type ModelPickerOption struct {
	ID               string               // 规范模型 ID（如 "<providerID>/<modelID>"）
	ModelID          string               // 原始模型 ID（用于品牌识别与搜索匹配）
	Name             string               // 展示名称
	Provider         string               // 供应商名称（用于分组与搜索匹配）
	Window           string               // 可选上下文窗口标签（如 "400K"）
	SupportsThinking bool                 // 是否支持推理思考（供 ResolveModelThinking 使用）
	ThinkingOptions  []llm.ThinkingOption // 模型自定义思考档位表（空时按标准档位回退）
	IsExternalEngine bool                 // 是否为外部执行引擎模型（NoEngines 模式下过滤）
}
