package main

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/assets"
	"plume/internal/locales"
)

// modelBrand 对应 Plume apps/desktop/src/renderer/models/model-brand.ts 认出的厂商键。
type modelBrand string

const (
	brandOther    modelBrand = "other"
	brandOpenAI   modelBrand = "openai"
	brandClaude   modelBrand = "claude"
	brandDeepSeek modelBrand = "deepseek"
	brandGemini   modelBrand = "gemini"
	brandQwen     modelBrand = "qwen"
	brandGrok     modelBrand = "grok"
	brandMistral  modelBrand = "mistral"
	brandHunyuan  modelBrand = "hunyuan"
	brandMiniMax  modelBrand = "minimax"
	brandStepFun  modelBrand = "stepfun"
	brandGLM      modelBrand = "glm"
)

type brandSpec struct {
	name string
	mono bool
	svg  *ui.SVG
}

func mustBrandSVG(key string) *ui.SVG {
	raw, ok := assets.BrandSVG(key)
	if !ok {
		panic("missing embedded brand svg: " + key)
	}
	return ui.MustParseSVG(raw)
}

// 模型菜单里的厂商标，统一从 internal/assets 内嵌 SVG 读取。
// 单色标（OpenAI、Grok、GLM）用 currentColor，画的时候给满墨色 p.ink；彩色标自带品牌色或渐变。
var brandMarks = map[modelBrand]brandSpec{
	brandOpenAI:   {name: "OpenAI", mono: true, svg: mustBrandSVG("openai")},
	brandClaude:   {name: "Claude", svg: mustBrandSVG("claude")},
	brandDeepSeek: {name: "DeepSeek", svg: mustBrandSVG("deepseek")},
	brandGemini:   {name: "Gemini", svg: mustBrandSVG("gemini")},
	brandQwen:     {name: "Qwen", svg: mustBrandSVG("qwen")},
	brandGrok:     {name: "Grok", mono: true, svg: mustBrandSVG("grok")},
	brandMistral:  {name: "Mistral", svg: mustBrandSVG("mistral")},
	brandHunyuan:  {name: "Hunyuan", svg: mustBrandSVG("hunyuan")},
	brandMiniMax:  {name: "MiniMax", svg: mustBrandSVG("minimax")},
	brandStepFun:  {name: "StepFun", svg: mustBrandSVG("stepfun")},
	brandGLM:      {name: "GLM", mono: true, svg: mustBrandSVG("glm")},
}

// brandRules 对齐 Plume model-brand.ts 的匹配顺序与词边界规则。
var brandRules = []struct {
	brand modelBrand
	re    *regexp.Regexp
}{
	{brandDeepSeek, regexp.MustCompile(`deepseek`)},
	{brandClaude, regexp.MustCompile(`claude|anthropic|\bopus\b|\bsonnet\b|\bhaiku\b`)},
	{brandMiniMax, regexp.MustCompile(`minimax|abab`)},
	{brandStepFun, regexp.MustCompile(`stepfun|step-|阶跃`)},
	{brandQwen, regexp.MustCompile(`qwen|qwq|qvq|tongyi|通义|千问`)},
	{brandGemini, regexp.MustCompile(`gemini|gemma|\bpalm\b`)},
	{brandGrok, regexp.MustCompile(`\bgrok\b|\bxai\b`)},
	{brandMistral, regexp.MustCompile(`mistral|mixtral|codestral|devstral|magistral|ministral|pixtral`)},
	{brandHunyuan, regexp.MustCompile(`hunyuan|混元`)},
	{brandGLM, regexp.MustCompile(`\bglm|chatglm|zhipu|智谱`)},
	{brandOpenAI, regexp.MustCompile(`openai|chatgpt|\bgpt|codex|davinci|\bo[1345](?:-[a-z]+)*\b`)},
}

func brandOfModel(modelID, displayName string) modelBrand {
	haystack := strings.ToLower(strings.TrimSpace(modelID + " " + displayName))
	if haystack == "" {
		return brandOther
	}
	for _, r := range brandRules {
		if r.re.MatchString(haystack) {
			return r.brand
		}
	}
	return brandOther
}

func brandDisplayName(m locales.Messages, brand modelBrand) string {
	if spec, ok := brandMarks[brand]; ok {
		return spec.name
	}
	return m.ModelBrandOther()
}

// buildModelBrandIcon 对齐 Plume ModelIcon：单色标用满墨色 p.ink，彩色标自带颜色，未知厂商退到 Box 图标。
func buildModelBrandIcon(c *ui.Context, brand modelBrand, size float32, p palette) ui.Element {
	spec, ok := brandMarks[brand]
	if !ok || spec.svg == nil {
		return ui.Icon(c, iconBox).Size(size, size).TextColor(p.inkFaint).Shrink(0)
	}
	img := ui.Image(c, spec.svg).Size(size, size).Shrink(0)
	if spec.mono {
		img.TextColor(p.ink)
	}
	return img
}
