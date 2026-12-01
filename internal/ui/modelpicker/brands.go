package modelpicker

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/assets"
	"plume/internal/ui/design"
)

// Brand 对应 Plume apps/desktop/src/renderer/models/model-brand.ts 认出的厂商键。
type Brand string

const (
	BrandOther    Brand = "other"
	BrandOpenAI   Brand = "openai"
	BrandClaude   Brand = "claude"
	BrandDeepSeek Brand = "deepseek"
	BrandGemini   Brand = "gemini"
	BrandQwen     Brand = "qwen"
	BrandGrok     Brand = "grok"
	BrandMistral  Brand = "mistral"
	BrandHunyuan  Brand = "hunyuan"
	BrandMiniMax  Brand = "minimax"
	BrandStepFun  Brand = "stepfun"
	BrandGLM      Brand = "glm"
)

type brandSpec struct {
	name string
	mono bool
	svg  *ui.SVG
}

func mustLoadBrandSVG(brand Brand) *ui.SVG {
	raw, ok := assets.BrandSVG(string(brand))
	if !ok {
		panic(fmt.Sprintf("modelpicker: missing embedded brand SVG %q", brand))
	}
	return ui.MustParseSVG(raw)
}

// 模型菜单里的厂商标，SVG 字节由 internal/assets 内嵌提供，解析结果在此缓存在包级映射中。
// 单色标（OpenAI、Grok、GLM）用 currentColor，画的时候给满墨色 p.Ink；彩色标自带品牌色或渐变。
var brandMarks = map[Brand]brandSpec{
	BrandOpenAI:   {name: "OpenAI", mono: true, svg: mustLoadBrandSVG(BrandOpenAI)},
	BrandClaude:   {name: "Claude", svg: mustLoadBrandSVG(BrandClaude)},
	BrandDeepSeek: {name: "DeepSeek", svg: mustLoadBrandSVG(BrandDeepSeek)},
	BrandGemini:   {name: "Gemini", svg: mustLoadBrandSVG(BrandGemini)},
	BrandQwen:     {name: "Qwen", svg: mustLoadBrandSVG(BrandQwen)},
	BrandGrok:     {name: "Grok", mono: true, svg: mustLoadBrandSVG(BrandGrok)},
	BrandMistral:  {name: "Mistral", svg: mustLoadBrandSVG(BrandMistral)},
	BrandHunyuan:  {name: "Hunyuan", svg: mustLoadBrandSVG(BrandHunyuan)},
	BrandMiniMax:  {name: "MiniMax", svg: mustLoadBrandSVG(BrandMiniMax)},
	BrandStepFun:  {name: "StepFun", svg: mustLoadBrandSVG(BrandStepFun)},
	BrandGLM:      {name: "GLM", mono: true, svg: mustLoadBrandSVG(BrandGLM)},
}

// brandRules 对齐 Plume model-brand.ts 的匹配顺序与词边界规则。
var brandRules = []struct {
	brand Brand
	re    *regexp.Regexp
}{
	{BrandDeepSeek, regexp.MustCompile(`deepseek`)},
	{BrandClaude, regexp.MustCompile(`claude|anthropic|\bopus\b|\bsonnet\b|\bhaiku\b`)},
	{BrandMiniMax, regexp.MustCompile(`minimax|abab`)},
	{BrandStepFun, regexp.MustCompile(`stepfun|step-|阶跃`)},
	{BrandQwen, regexp.MustCompile(`qwen|qwq|qvq|tongyi|通义|千问`)},
	{BrandGemini, regexp.MustCompile(`gemini|gemma|\bpalm\b`)},
	{BrandGrok, regexp.MustCompile(`\bgrok\b|\bxai\b`)},
	{BrandMistral, regexp.MustCompile(`mistral|mixtral|codestral|devstral|magistral|ministral|pixtral`)},
	{BrandHunyuan, regexp.MustCompile(`hunyuan|混元`)},
	{BrandGLM, regexp.MustCompile(`\bglm|chatglm|zhipu|智谱`)},
	{BrandOpenAI, regexp.MustCompile(`openai|chatgpt|\bgpt|codex|davinci|\bo[1345](?:-[a-z]+)*\b`)},
}

// BrandOfModel 按既定优先级和词边界规则推断模型归属厂商；未命中返回 BrandOther。
func BrandOfModel(modelID, displayName string) Brand {
	haystack := strings.ToLower(strings.TrimSpace(modelID + " " + displayName))
	if haystack == "" {
		return BrandOther
	}
	for _, r := range brandRules {
		if r.re.MatchString(haystack) {
			return r.brand
		}
	}
	return BrandOther
}

// BrandDisplayName 返回厂商展示名，未知厂商返回“其他”。
func BrandDisplayName(brand Brand) string {
	if spec, ok := brandMarks[brand]; ok {
		return spec.name
	}
	return "其他"
}

// BuildBrandIcon 对齐 Plume ModelIcon：单色标用满墨色 p.Ink，彩色标自带颜色，未知厂商退到 Box 图标。
func BuildBrandIcon(c *ui.Context, brand Brand, size float32, p design.Palette) ui.Element {
	spec, ok := brandMarks[brand]
	if !ok || spec.svg == nil {
		return ui.Icon(c, design.IconBox).Size(size, size).TextColor(p.InkFaint).Shrink(0)
	}
	img := ui.Image(c, spec.svg).Size(size, size).Shrink(0)
	if spec.mono {
		img.TextColor(p.Ink)
	}
	return img
}
