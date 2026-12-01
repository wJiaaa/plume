package assets

import "embed"

//go:embed brands/*.svg
var brandFS embed.FS

//go:embed logo.png
var brandLogoPNG []byte

// BrandLogoPNG 返回透明去底的 Plume M3 品牌 Logo PNG 原字节。
func BrandLogoPNG() []byte {
	return brandLogoPNG
}

// BrandSVG 按厂商键（openai/claude/deepseek 等）返回对应内嵌 SVG 原字节。
func BrandSVG(key string) ([]byte, bool) {
	data, err := brandFS.ReadFile("brands/" + key + ".svg")
	if err != nil {
		return nil, false
	}
	return data, true
}
