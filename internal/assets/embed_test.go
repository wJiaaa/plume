package assets

import (
	"bytes"
	"testing"
)

func TestEmbeddedBrandAssets(t *testing.T) {
	keys := []string{
		"openai", "claude", "deepseek", "gemini", "qwen",
		"grok", "mistral", "hunyuan", "minimax", "stepfun", "glm",
	}
	for _, key := range keys {
		raw, ok := BrandSVG(key)
		if !ok || len(raw) == 0 {
			t.Fatalf("缺少厂商 SVG：%s", key)
		}
		if !bytes.HasPrefix(raw, []byte("<svg")) || !bytes.HasSuffix(raw, []byte("</svg>")) {
			t.Fatalf("厂商 %s SVG 边界异常", key)
		}
	}
	if _, ok := BrandSVG("unknown-brand"); ok {
		t.Fatal("未知厂商不应命中内嵌 SVG")
	}

	pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if !bytes.HasPrefix(BrandLogoPNG(), pngSig) {
		t.Fatal("内嵌 logo.png 不是有效的 PNG")
	}
}
