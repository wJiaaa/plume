// bridge_inject_test.go 回归验证预览桥接 InjectBridgeScript 在各类 HTML 标签形态与边界输入下的精确注入位置。
package preview

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestInjectBridgeScriptTagScanCases(t *testing.T) {
	initialState := json.RawMessage(`{"step":1}`)
	scriptMarker := `<script>window.__PLUME_INITIAL_STATE__={"step":1};`

	cases := []struct {
		name          string
		rawHTML       string
		wantSubstring string
		wantPrefix    string
	}{
		{
			name:          "大写 HEAD 标签后直接注入",
			rawHTML:       "<HTML><HEAD><title>Demo</title></HEAD><body>ok</body></HTML>",
			wantSubstring: "<HEAD>" + scriptMarker,
		},
		{
			name:          "带属性 head 标签后直接注入",
			rawHTML:       `<html lang="en"><head lang="en"><meta charset="utf-8"></head><body>ok</body></html>`,
			wantSubstring: `<head lang="en">` + scriptMarker,
		},
		{
			name:          "仅 DOCTYPE 与大写 HTML 时补齐 head 包裹注入",
			rawHTML:       "<!DOCTYPE html><HTML><body>ok</body></HTML>",
			wantSubstring: "<!DOCTYPE html><HTML><head>" + scriptMarker,
		},
		{
			name:       "仅含 header 标签不误匹配而是包裹完整文档",
			rawHTML:    "<header>top</header><main>ok</main>",
			wantPrefix: "<!doctype html><html><head>" + scriptMarker,
		},
		{
			name:          "header 后存在 head 时跳过 header 注入到 head",
			rawHTML:       "<header>top</header><HEAD><title>t</title></HEAD>",
			wantSubstring: "<header>top</header><HEAD>" + scriptMarker,
		},
		{
			name:          "前置 Unicode 变长折叠字符 İ 不产生字节偏移漂移",
			rawHTML:       "<!-- İstanbul İ -->\n<HTML><HEAD lang=\"tr\"><title>İ</title></HEAD><body>ok</body></HTML>",
			wantSubstring: `<HEAD lang="tr">` + scriptMarker,
		},
		{
			name:       "未闭合 head 标签回退为完整文档包裹",
			rawHTML:    `<head lang="en"`,
			wantPrefix: "<!doctype html><html><head>" + scriptMarker,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := InjectBridgeScript(tc.rawHTML, initialState)
			if tc.wantSubstring != "" && !strings.Contains(got, tc.wantSubstring) {
				t.Fatalf("InjectBridgeScript 未在预期位置注入脚本：\nwant substring: %q\ngot prefix:     %q", tc.wantSubstring, got[:min(len(got), 240)])
			}
			if tc.wantPrefix != "" && !strings.HasPrefix(got, tc.wantPrefix) {
				t.Fatalf("InjectBridgeScript 前缀不符：\nwant prefix: %q\ngot prefix:  %q", tc.wantPrefix, got[:min(len(got), 240)])
			}
		})
	}
}
