// bridge_inject_test.go 回归验证插件 UI 桥接 InjectBridgeAndThemeHTML 在各类 HTML 标签形态与边界输入下的精确注入位置。
package pluginui

import (
	"strings"
	"testing"
)

func TestInjectBridgeAndThemeHTMLTagScanCases(t *testing.T) {
	const (
		pluginID  = "com.example.demo"
		surfaceID = "surf-main"
		themeCSS  = ":root{--plume-ink:#222;}"
	)
	injectLead := `<style id="plume-theme-vars">:root{--plume-ink:#222;}</style>` +
		`<script>window.__PLUME_PLUGIN_BOOT__={"pluginId":"com.example.demo","surfaceId":"surf-main"};`

	cases := []struct {
		name          string
		rawHTML       string
		wantSubstring string
		wantPrefix    string
	}{
		{
			name:          "大写 HEAD 标签后直接注入主题与桥接脚本",
			rawHTML:       "<HTML><HEAD><title>Plugin</title></HEAD><body>ok</body></HTML>",
			wantSubstring: "<HEAD>" + injectLead,
		},
		{
			name:          "带属性 head 标签后直接注入",
			rawHTML:       `<html><head lang="en"><meta charset="utf-8"></head><body>ok</body></html>`,
			wantSubstring: `<head lang="en">` + injectLead,
		},
		{
			name:          "仅 DOCTYPE 与大写 HTML 时补齐 head 包裹注入",
			rawHTML:       "<!DOCTYPE html><HTML><body>ok</body></HTML>",
			wantSubstring: "<!DOCTYPE html><HTML><head>" + injectLead,
		},
		{
			name:       "仅含 header 标签不误匹配而是包裹完整文档",
			rawHTML:    "<header>nav</header><section>ok</section>",
			wantPrefix: "<!doctype html><html><head>" + injectLead,
		},
		{
			name:          "header 后存在 head 时跳过 header 注入到 head",
			rawHTML:       "<header>nav</header><head><title>p</title></head>",
			wantSubstring: "<header>nav</header><head>" + injectLead,
		},
		{
			name:          "前置 Unicode 变长折叠字符 İ 不产生字节偏移漂移",
			rawHTML:       "<!-- İstanbul İ -->\n<HTML><HEAD lang=\"tr\"><title>İ</title></HEAD><body>ok</body></HTML>",
			wantSubstring: `<HEAD lang="tr">` + injectLead,
		},
		{
			name:       "未闭合 head 标签回退为完整文档包裹",
			rawHTML:    `<head lang="en"`,
			wantPrefix: "<!doctype html><html><head>" + injectLead,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := InjectBridgeAndThemeHTML(tc.rawHTML, pluginID, surfaceID, themeCSS)
			if tc.wantSubstring != "" && !strings.Contains(got, tc.wantSubstring) {
				t.Fatalf("InjectBridgeAndThemeHTML 未在预期位置注入：\nwant substring: %q\ngot prefix:     %q", tc.wantSubstring, got[:min(len(got), 280)])
			}
			if tc.wantPrefix != "" && !strings.HasPrefix(got, tc.wantPrefix) {
				t.Fatalf("InjectBridgeAndThemeHTML 前缀不符：\nwant prefix: %q\ngot prefix:  %q", tc.wantPrefix, got[:min(len(got), 280)])
			}
		})
	}
}
