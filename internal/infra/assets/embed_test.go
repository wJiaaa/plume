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
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"logo.png", BrandLogoPNG()},
		{"tray.png", TrayPNG()},
		{"tray-template.png", TrayTemplatePNG()},
		{"welcome-mark.png", WelcomeMarkPNG()},
	} {
		if len(tc.raw) == 0 || !bytes.HasPrefix(tc.raw, pngSig) {
			t.Fatalf("内嵌 %s 为空或不是有效的 PNG", tc.name)
		}
	}
}
