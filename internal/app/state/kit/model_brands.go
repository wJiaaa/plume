// model_brands.go 提供模型厂商识别规则、展示名及内嵌矢量图标渲染。
package kit

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// ModelBrand 对应模型菜单识别的厂商键。
type ModelBrand string

const (
	BrandOther    ModelBrand = "other"
	BrandOpenAI   ModelBrand = "openai"
	BrandClaude   ModelBrand = "claude"
	BrandDeepSeek ModelBrand = "deepseek"
	BrandGemini   ModelBrand = "gemini"
	BrandQwen     ModelBrand = "qwen"
	BrandGrok     ModelBrand = "grok"
	BrandMistral  ModelBrand = "mistral"
	BrandHunyuan  ModelBrand = "hunyuan"
	BrandMiniMax  ModelBrand = "minimax"
	BrandStepFun  ModelBrand = "stepfun"
	BrandGLM      ModelBrand = "glm"
)

// BrandSpec 描述单个模型厂商的展示名、单色标记与 SVG 资源。
type BrandSpec struct {
	Name string
	Mono bool
	SVG  *ui.SVG
}

func mustBrandSVG(key string) *ui.SVG {
	raw, ok := assets.BrandSVG(key)
	if !ok {
		panic("missing embedded brand svg: " + key)
	}
	return ui.MustParseSVG(raw)
}

// BrandMarks 映射已知厂商键到对应内嵌图标规格。
var BrandMarks = map[ModelBrand]BrandSpec{
	BrandOpenAI:   {Name: "OpenAI", Mono: true, SVG: mustBrandSVG("openai")},
	BrandClaude:   {Name: "Claude", SVG: mustBrandSVG("claude")},
	BrandDeepSeek: {Name: "DeepSeek", SVG: mustBrandSVG("deepseek")},
	BrandGemini:   {Name: "Gemini", SVG: mustBrandSVG("gemini")},
	BrandQwen:     {Name: "Qwen", SVG: mustBrandSVG("qwen")},
	BrandGrok:     {Name: "Grok", Mono: true, SVG: mustBrandSVG("grok")},
	BrandMistral:  {Name: "Mistral", SVG: mustBrandSVG("mistral")},
	BrandHunyuan:  {Name: "Hunyuan", SVG: mustBrandSVG("hunyuan")},
	BrandMiniMax:  {Name: "MiniMax", SVG: mustBrandSVG("minimax")},
	BrandStepFun:  {Name: "StepFun", SVG: mustBrandSVG("stepfun")},
	BrandGLM:      {Name: "GLM", Mono: true, SVG: mustBrandSVG("glm")},
}

var brandRules = []struct {
	brand ModelBrand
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

// BrandOfModel 根据模型 ID 与展示名识别所属厂商键。
func BrandOfModel(modelID, displayName string) ModelBrand {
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

// BrandDisplayName 返回厂商本地化显示名称。
func BrandDisplayName(m locales.Messages, brand ModelBrand) string {
	if spec, ok := BrandMarks[brand]; ok {
		return spec.Name
	}
	return m.ModelBrandOther()
}

// BuildModelBrandIcon 渲染单色或彩色厂商图标，未知厂商退回通用 Box 图标。
func BuildModelBrandIcon(c *ui.Context, brand ModelBrand, size float32, p theme.Palette) ui.Element {
	spec, ok := BrandMarks[brand]
	if !ok || spec.SVG == nil {
		return ui.Icon(c, icons.Box).Size(size, size).TextColor(p.InkFaint).Shrink(0)
	}
	img := ui.Image(c, spec.SVG).Size(size, size).Shrink(0)
	if spec.Mono {
		img.TextColor(p.Ink)
	}
	return img
}
